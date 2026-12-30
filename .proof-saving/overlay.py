import json
import os
import re
import subprocess
import sys
from pathlib import Path

root, out, source = map(lambda x: Path(x).resolve(), sys.argv[1:])
trace = 'github.com/elicify-ai/omnipus/internal/counttrace'
originals = {}
missing = []
applied = []

def miss(name, detail):
    if not any(m['name'] == name for m in missing):
        missing.append({'name': name, 'detail': detail})

def load(f):
    if f not in originals:
        originals[f] = (root / f).read_text()
    return originals[f]

def patch(f, old, new, count=1, probe=None):
    try:
        s = load(f)
    except Exception as exc:
        if probe:
            miss(probe, f'{f}: {exc}')
            return False
        raise
    n = s.count(old)
    if n != count:
        if probe:
            miss(probe, f'{f}: expected {count} anchors, saw {n}: {old!r}')
            return False
        raise RuntimeError(f'{f}: expected {count} anchors, saw {n}: {old!r}')
    originals[f] = s.replace(old, new)
    if probe and probe not in applied:
        applied.append(probe)
    return True

def patch_any(f, old, new, probe=None):
    try:
        s = load(f)
    except Exception as exc:
        if probe:
            miss(probe, f'{f}: {exc}')
        return 0
    n = s.count(old)
    if n == 0:
        if probe:
            miss(probe, f'{f}: anchor not found: {old!r}')
        return 0
    originals[f] = s.replace(old, new)
    if probe and probe not in applied:
        applied.append(probe)
    return n

def entry(f, name, line, probe=None):
    try:
        text = load(f)
    except Exception as exc:
        if probe:
            miss(probe, f'{f}: {exc}')
        return False
    matches = list(re.finditer(r'^func (?:\([^\n]+\) )?' + re.escape(name) + r'\(', text, re.M))
    if len(matches) != 1:
        if probe:
            miss(probe, f'{f}::{name}: expected one definition, found {len(matches)}')
        return False
    # These declaration headers have no inline struct/interface/function body.
    m = re.search(r'\{\n', text[matches[0].end():])
    if not m:
        if probe:
            miss(probe, f'{f}::{name}: function body not found')
        return False
    at = matches[0].end() + m.end()
    originals[f] = text[:at] + '\t' + line + '\n' + text[at:]
    if probe and probe not in applied:
        applied.append(probe)
    return True

def span(f, name, label):
    return entry(f, name, f'defer counttrace.Span({json.dumps(label)})()', probe=f'span:{label}')

def span_any(label, candidates):
    for f, name in candidates:
        if entry(f, name, f'defer counttrace.Span({json.dumps(label)})()', probe=None):
            if f'span:{label}' not in applied:
                applied.append(f'span:{label}')
            return True
    miss(f'span:{label}', '; '.join(f'{f}::{name}: definition not found' for f, name in candidates))
    return False

def patch_optional(f, old, new, count=1):
    try:
        return patch(f, old, new, count=count, probe=None)
    except Exception:
        return False

agent = 'pkg/agent/'
session = 'pkg/session/'
tools = 'pkg/tools/'
loop = agent + 'loop_run_turn_tools.go'

# Core call context: every measured tool call starts here.
core_entry = entry(loop, 'executeToolCalls', 'defer counttrace.End()', probe='core-call')
begin_old = 'for i, tc := range ex.rx.rr.normalizedToolCalls {\n'
if core_entry:
    patch(loop, begin_old, begin_old + '\t\tcounttrace.Begin(tc.ID, tc.Name)\n', probe='core-call')
else:
    miss('core-call', f'{loop}: executeToolCalls anchor missing')

for fun, label in {
    'validateCall': 'Validate call', 'applyQuarantineAndHooks': 'Quarantine and before-tool hook',
    'applyApprovalHook': 'Approval hook', 'enforceExecutionPolicy': 'Policy resolution',
    'resolveAskPolicy': 'Approval decision', 'requestAskApproval': 'Wait for approval',
    'prepareDispatch': 'Prepare dispatch', 'guardAndDispatch': 'Dispatch and registry work',
    'announceStart': 'Show start', 'sendToolFeedback': 'Tool feedback',
    'deliverToolOutput': 'Process tool output', 'recordToolResult': 'Cut and admit model result',
    'persistToolResult': 'Checkpoint and save result', 'emitCompletedToolResult': 'Show end',
    'finishCall': 'Finish call', 'releaseAsyncCallback': 'Release callback gate',
}.items():
    span(loop, fun, label)

patch(loop, '\tex.emitCompletedToolResult(projection)\n',
      '\tcounttrace.Mark("resultSaved")\n\tex.emitCompletedToolResult(projection)\n',
      probe='mark-resultSaved')

# After-tool hook span pair.
if patch(loop, '\t\ttoolResp, decision := ex.rx.rr.rq.ri.rf.rt.al.hooks.AfterTool(',
         '\t\tendHook := counttrace.Span("After-tool hook")\n\t\ttoolResp, decision := ex.rx.rr.rq.ri.rf.rt.al.hooks.AfterTool(',
         probe='span:After-tool hook'):
    patch(loop, '\t\tswitch decision.normalizedAction() {\n\t\tcase HookActionContinue, HookActionModify:\n\t\t\tif toolResp',
          '\t\tendHook()\n\t\tswitch decision.normalizedAction() {\n\t\tcase HookActionContinue, HookActionModify:\n\t\t\tif toolResp',
          probe='span:After-tool hook')

# Running receipt saved mark; optional on later commits.
patch(agent + 'browser_steps.go', '\to.writeStartedReceipt()\n',
      '\to.writeStartedReceipt()\n\tcounttrace.Mark("startSaved")\n', probe='mark-startSaved')
span(agent + 'started_tool_outcome.go', 'writeStartedReceipt', 'Save running receipt')
span(agent + 'loop_run_turn_steering.go', 'dequeueSteeringForContinuation', 'Poll new messages')
span(agent + 'tool_result_checkpoint.go', 'checkpointRecordedResult', 'Check and checkpoint model window')
span(agent + 'midturn_budget.go', 'midTurnWindowCheck', 'Recheck model window budget')
span(agent + 'tool_result_admit.go', 'admitToolResult', 'Admit model result')
found_transcript = False
for f in (root / agent).glob('*.go'):
    if f.name.endswith('_test.go'):
        continue
    try:
        text = f.read_text()
    except OSError:
        continue
    if re.search(r'^func .*\brecordAdmittedTranscript\(', text, re.M):
        wid = f.relative_to(root).as_posix()
        if span(wid, 'recordAdmittedTranscript', 'Save completed receipt'):
            found_transcript = True
if not found_transcript:
    miss('span:Save completed receipt', f'{agent} recordAdmittedTranscript not found')

for name, label in {
    'historyAccepted': 'Page index update', 'historyDispositionAccepted': 'Page index disposition',
}.items():
    line = f'defer counttrace.Span({json.dumps(label)})()'
    if entry(session + 'chat_history_index.go', name, line, probe=None):
        if f'span:{label}' not in applied:
            applied.append(f'span:{label}')
    elif entry(session + 'chat_history_reconcile.go', 'reconcileHistoryOwned', line, probe=f'span:{label}'):
        # b31b: page index updates moved from per-append callbacks to the
        # background chat saver's reconcileHistoryOwned (called by publishOnePage).
        pass
    else:
        span_any(label, [(session + 'chat_save_pages.go', 'publishOnePage')])
span(session + 'chat_history_storage.go', 'historyPublish', 'Publish page index')
span(session + 'archive_backend.go', 'commitWindow', 'Write model window checkpoint')
span(session + 'archive_backend.go', 'appendModelLocked', 'Append model result')
span(session + 'archive_day_store.go', 'appendLineLocked', 'Append canonical archive')
span(session + 'ordinal_index.go', 'appendOrdinalRowLocked', 'Append ordinal index')
span('pkg/gateway/websocket_forward_hub.go', 'hubSyncTap', 'Gateway event listener')
span('pkg/audit/audit.go', 'Log', 'Audit log')
span(tools + 'normalization.go', 'normalizeToolResult', 'Registry result normalization')

registry = tools + 'registry.go'
patch(registry, '\t\t\tresult = tool.Execute(ctx, args)\n',
      '\t\t\tdoneExecute := counttrace.Span("Tool Execute")\n\t\t\tdefer doneExecute()\n\t\t\tresult = tool.Execute(ctx, args)\n',
      probe='span:Tool Execute')

patch(session + 'unified_lock.go', '\tsessionLockAcquireFn(shard, mu)\n',
      '\tcounttrace.ShardLock(shard, mu, sessionLockAcquireFn)\n',
      probe='lock-UnifiedStore.sessionLocks')
for f, needle, name in [
    (session + 'archive_backend.go', 'b.mu.Lock()', 'archiveBackend.mu'),
    (session + 'archive_day_store.go', 's.mu.Lock()', 'ArchiveDayStore.mu'),
    (session + 'ordinal_index.go', 's.mu.Lock()', 'ArchiveDayStore.mu'),
    (session + 'bounded_window.go', 's.mu.Lock()', 'ArchiveDayStore.mu'),
    (session + 'chat_history_storage.go', 'us.historyMu.Lock()', 'UnifiedStore.historyMu'),
    ('pkg/gateway/websocket_forward_hub.go', 'h.mu.Lock()', 'WSHandler.mu'),
    ('pkg/audit/audit.go', 'l.mu.Lock()', 'audit.Logger.mu'),
]:
    target = needle.split('.Lock()')[0]
    if name == 'archiveBackend.mu':
        # Pair lock + unlock for hold tracking; only apply the pair if both exist.
        try:
            s = load(f)
        except Exception as exc:
            miss(f'lock-{name}', f'{f}: {exc}')
            continue
        nl = s.count(needle)
        nu = s.count(target + '.Unlock()')
        if nl > 0 and nu > 0:
            originals[f] = s.replace(needle, f'counttrace.Lock("{name}", &{target})')
            originals[f] = originals[f].replace(target + '.Unlock()', f'counttrace.Unlock("{name}", &{target})')
            if f'lock-{name}' not in applied:
                applied.append(f'lock-{name}')
        else:
            # b31b: archiveBackend.mu became per-chat gates (archiveBackend.chatGate)
            # plus the short registry mutex; instrument both under the same metric.
            ngl, ngu = s.count('gate.Lock()'), s.count('gate.Unlock()')
            nrl, nru = s.count('b.registry.Lock()'), s.count('b.registry.Unlock()')
            if ngl and ngu:
                s2 = s.replace('gate.Lock()', 'counttrace.Lock("archiveBackend.chatGate", gate)')
                s2 = s2.replace('gate.Unlock()', 'counttrace.Unlock("archiveBackend.chatGate", gate)')
                originals[f] = s2
            if nrl and nru:
                s2 = originals.get(f, s)
                s2 = s2.replace('b.registry.Lock()', 'counttrace.Lock("archiveBackend.registry", &b.registry)')
                s2 = s2.replace('b.registry.Unlock()', 'counttrace.Unlock("archiveBackend.registry", &b.registry)')
                originals[f] = s2
            if (ngl and ngu) or (nrl and nru):
                if f'lock-{name}' not in applied:
                    applied.append(f'lock-{name}')
            else:
                miss(f'lock-{name}', f'{f}: lock anchors={nl}, unlock anchors={nu}; b31b chatGate anchors={ngl}/{ngu}, registry={nrl}/{nru}')
    elif name == 'audit.Logger.mu':
        try:
            s = load(f)
        except Exception as exc:
            miss(f'lock-{name}', f'{f}: {exc}')
            continue
        nl = s.count(needle)
        nu = s.count(target + '.Unlock()')
        if nl == 0 or nu == 0:
            miss(f'lock-{name}', f'{f}: lock anchors={nl}, unlock anchors={nu}')
            continue
        originals[f] = s.replace(needle, f'counttrace.Lock("{name}", &{target})')
        originals[f] = originals[f].replace(target + '.Unlock()', f'counttrace.Unlock("{name}", &{target})')
        if f'lock-{name}' not in applied:
            applied.append(f'lock-{name}')
    else:
        patch_any(f, needle, f'counttrace.Lock("{name}", &{target})', probe=f'lock-{name}')

# b31b chatSaver.mu is the shared scheduler lock across chats; count its waits too.
for f in (session + 'chat_saver.go', session + 'chat_save_pages.go'):
    try:
        s = load(f)
    except Exception:
        continue
    s2 = s.replace('s.mu.Lock()', 'counttrace.Lock("archiveBackend.chatSaver.mu", &s.mu)')
    s2 = s2.replace('s.mu.Unlock()', 'counttrace.Unlock("archiveBackend.chatSaver.mu", &s.mu)')
    s2 = s2.replace('r.saver.mu.Lock()', 'counttrace.Lock("archiveBackend.chatSaver.mu", &r.saver.mu)')
    s2 = s2.replace('r.saver.mu.Unlock()', 'counttrace.Unlock("archiveBackend.chatSaver.mu", &r.saver.mu)')
    if s2 != s:
        originals[f] = s2

fileutil = 'pkg/fileutil/'
for f, n, label, path, kind in [
    ('file.go', 'WriteFileAtomic', 'WriteFileAtomic', 'path', 'atomic'),
    ('atomic_sync_dir.go', 'WriteFileAtomicSyncDir', 'WriteFileAtomicSyncDir', 'path', 'atomic'),
    ('atomic_sync_dir.go', 'SyncDir', 'SyncDir', 'dir', 'directory'),
    ('atomic_rename_unix.go', 'syncParentDir', 'syncParentDir', 'dir', 'directory'),
    (None, 'historySyncDirectory', 'historySyncDirectory', 'dir', 'directory'),
]:
    ff = fileutil + f if f else session + 'chat_history_durability_unix.go'
    entry(ff, n, f'defer counttrace.FileOp("{kind}","{label}",{path})()', probe=f'fileop:{label}')

temp_sync_ok = patch_optional(fileutil + 'file.go', 'tmpFile.Sync()', 'counttrace.TempSync(tmpFile, path)')
if not temp_sync_ok:
    temp_sync_ok = patch_optional(fileutil + 'atomic_sync_dir.go', 'tmpFile.Sync()', 'counttrace.TempSync(tmpFile, path)')
if temp_sync_ok:
    if 'temp-sync' not in applied:
        applied.append('temp-sync')
else:
    miss('temp-sync', f'{fileutil}tmpFile.Sync() anchor missing')
dir_sync_ok = patch_optional(fileutil + 'file.go', 'dirFile.Sync()', 'counttrace.DirSync(dirFile)')
if not dir_sync_ok:
    dir_sync_ok = patch_optional(fileutil + 'atomic_rename_unix.go', 'dirFile.Sync()', 'counttrace.DirSync(dirFile)')
if not dir_sync_ok:
    dir_sync_ok = patch_optional(session + 'chat_history_durability_unix.go', 'f.Sync()', 'counttrace.DirSync(f)')
if dir_sync_ok:
    if 'dir-sync' not in applied:
        applied.append('dir-sync')
else:
    miss('dir-sync', 'dirFile.Sync() / chat_history_durability f.Sync() anchor missing')

# b31b routes fsync through a confirm func(*os.File) error callback. Its
# default callbacks are the method value (*os.File).Sync (chatSaver/page
# callbacks contain f.Sync() and are wrapped by the generic Sync pass below).
sync_method = fileutil + 'atomic_sync_dir.go'
if sync_method in originals or (root / sync_method).exists():
    try:
        code = load(sync_method)
        if '(*os.File).Sync' in code:
            originals[sync_method] = code.replace('(*os.File).Sync', 'counttrace.FileSync')
    except Exception:
        pass

# Wrap every production os.File.Sync call site in pkg (not tests, not dependencies).
syncCount = 0
for f in (root / 'pkg').rglob('*.go'):
    if f.name.endswith('_test.go'):
        continue
    rel = str(f.relative_to(root))
    code = originals.get(rel)
    if code is None:
        try:
            code = f.read_text()
        except OSError:
            continue
    new, n = re.subn(r'^(?!\s*//)([^\n]*?)(\b[a-zA-Z_]\w*(?:\.\w+)*?)\.Sync\(\)',
                     r'\1counttrace.Sync(\2)', code, flags=re.M)
    if n:
        originals[rel] = new
        syncCount += n
if syncCount == 0:
    miss('flush-wrap', 'no production .Sync() site wrapped')
else:
    applied.append('flush-wrap')

# File opens and archive reads, recorded only while a measured call is active.
openCount = 0
def wrap_opens(code):
    out_lines = []
    n_total = 0
    pat = re.compile(r'\bos\.(OpenFile|Open|ReadFile)\(')
    for line in code.splitlines(keepends=True):
        stripped = line.lstrip()
        if stripped.startswith('//'):
            out_lines.append(line)
            continue
        new, n = pat.subn(lambda m: 'counttrace.' + m.group(1) + '(', line)
        if n:
            n_total += n
        out_lines.append(new)
    res = ''.join(out_lines)
    return res, n_total

for f in (root / 'pkg').rglob('*.go'):
    if f.name.endswith('_test.go'):
        continue
    rel = str(f.relative_to(root))
    code = originals.get(rel)
    if code is None:
        try:
            code = f.read_text()
        except OSError:
            continue
    new, n = wrap_opens(code)
    if n:
        originals[rel] = new
        openCount += n
if openCount == 0:
    miss('open-wrap', 'no production os.Open/os.OpenFile/os.ReadFile site wrapped')
else:
    applied.append('open-wrap')

# Bytes of archive lines read back (ReadAtRaw/readArchiveRecordBounded path).
patch(session + 'archive_day_store.go',
      '\tif err := json.Unmarshal(line, &rec); err != nil {\n\t\treturn nil, ArchiveRecord{}, fmt.Errorf("decode record: %w", err)\n\t}\n\treturn line, rec, nil\n',
      '\tif err := json.Unmarshal(line, &rec); err != nil {\n\t\treturn nil, ArchiveRecord{}, fmt.Errorf("decode record: %w", err)\n\t}\n\tcounttrace.ReadBytes("archive-line", int64(len(line)))\n\treturn line, rec, nil\n',
      probe='readbytes')

# Diagnostic markers printed only with COUNT_DIAG=1.
if patch('pkg/gateway/websocket_chat.go',
         '\tif err := hcm.h.msgBus.PublishInbound(pubCtx, hcm.msg); err != nil {\n',
         '\tcounttrace.Diag("gateway_publish_start", hcm.msg.Content, hcm.msg.SessionID)\n\tif err := hcm.h.msgBus.PublishInbound(pubCtx, hcm.msg); err != nil {\n',
         probe='diag-gateway'):
    patch('pkg/gateway/websocket_chat.go',
          '\thcm.admitted = true\n\thcm.markWorkingIfTurnAlreadyActive()\n',
          '\tcounttrace.Diag("gateway_publish_done", hcm.msg.Content, hcm.msg.SessionID)\n\thcm.admitted = true\n\thcm.markWorkingIfTurnAlreadyActive()\n',
          probe='diag-gateway')

worker = agent + 'session_worker.go'
entry(worker, 'enqueueOrRetry', 'counttrace.Diag("worker_enqueue", msg.Content, msg.SessionID)', probe='diag-worker-enqueue')
patch(worker, '\tw.parent.markRequestDelivered(msg.SessionID, msg.TranscriptEntryID)\n\treturn true\n',
      '\tcounttrace.Diag("worker_steer", msg.Content, msg.SessionID)\n\tw.parent.markRequestDelivered(msg.SessionID, msg.TranscriptEntryID)\n\treturn true\n',
      probe='diag-worker-steer')
entry(worker, 'pushInbox', 'counttrace.Diag("worker_push_inbox", msg.Content, msg.SessionID)', probe='diag-worker-push')
entry(worker, 'processTurn', 'counttrace.Diag("worker_processTurn", msg.Content, msg.SessionID)', probe='diag-worker-process')

# TestMain otherwise removes its guard-only process-home at test completion.
patch('pkg/gateway/testmain_test.go', '\thome.Remove()\n', '', probe='testmain-retain-home')

replace = {}
for rel, code in sorted(originals.items()):
    path = out / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    if 'counttrace.' in code:
        code = re.sub(r'(?m)^(package \w+\n)', r'\1\nimport "' + trace + '"\n', code, count=1)
    path.write_text(code)
    replace[str(root / rel)] = str(path)
for virtual, filename in {
    'internal/counttrace/counttrace.go': 'trace.go.txt',
    'pkg/gateway/count_measurement_test.go': 'fixture.go.txt',
    'pkg/gateway/spa/count-overlay-stub.html': 'embed.txt',
}.items():
    path = out / virtual
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text((source / filename).read_text())
    replace[str(root / virtual)] = str(path)
(out / 'overlay.json').write_text(json.dumps({'Replace': replace}, indent=2) + '\n')

# Remove imports the overlay made unused and report missing imports, by AST.
helper = source / 'importfix.go'
helper_run = subprocess.run(
    ['go', 'run', str(helper), '-root', str(root), '-out', str(out)],
    cwd=str(out), text=True, capture_output=True,
)
(out / 'importfix.log').write_text(helper_run.stdout + helper_run.stderr)
sys.stdout.write(helper_run.stdout)
sys.stderr.write(helper_run.stderr)
if helper_run.returncode != 0:
    print(f'IMPORTFIX FAILED exit={helper_run.returncode}', flush=True)
    sys.exit(helper_run.returncode)

(out / 'probes.json').write_text(json.dumps({
    'applied': sorted(set(applied)),
    'missing': missing,
    'sync_sites': syncCount,
    'open_sites': openCount,
}, indent=2) + '\n')
print(f'overlay: {len(replace)} files, {syncCount} repository os.File.Sync call sites, {openCount} open/readfile call sites, source={root}, missing_probes={len(missing)}', flush=True)
for m in missing:
    print(f'PROBE not there: {m["name"]} — {m["detail"]}', flush=True)
