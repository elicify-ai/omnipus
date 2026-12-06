"""Author-requested narrow proof harness. No AUDIT verdict; no source mutation on the pod."""
from collections import Counter
from datetime import datetime, timezone
import difflib
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
import traceback

ROOT = Path('/workspace/scratch/l4-redirect-end')
OUT = ROOT / '.reaim/out-3'
MANIFEST = ROOT / '.reaim/l4-r7-input.json'
HO3 = [
    'TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt',
    'TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble',
    'TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped',
]
TABLE = 'TestStopRedirect2043_NoticeLinesMatchSpecTableL'
L6 = TABLE + '/L-6:_a_second_Stop_before_the_instruction_started'
PARENTS = HO3 + [TABLE]
SELECT = '^(' + '|'.join(PARENTS) + ')$'
L6_SELECT = '^' + TABLE + '$/^L-6:'
HO3_SELECT = '^(' + '|'.join(HO3) + ')$'
TABLE_CASES = [
    "L-1:_a_person's_Stop_says_the_stop_line,_byte-exact",
    'L-1_with_W:_a_failed_withdrawal_says_so_in_the_same_line,_byte-exact',
    'L-2:_a_shutdown_while_the_turn_runs_says_the_shutdown_line,_byte-exact',
    'L-6:_a_second_Stop_before_the_instruction_started',
]
ROOT_FILE = 'pkg/agent/stop_redirect_root.go'
END_FILE = 'pkg/agent/stop_redirect_turn_end.go'
TASK_FILE = 'pkg/agent/task_run_loop.go'
ROUND_MESSAGE = "CA ruling Q1 A: no try used — the goal's Round is unchanged after the answering turn"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def make_manifest():
    head = subprocess.run(['git', '-C', str(ROOT), 'rev-parse', 'HEAD'], check=True, capture_output=True, text=True).stdout.strip()
    tracked = subprocess.run(['git', '-C', str(ROOT), 'ls-files', '-z'], check=True, capture_output=True).stdout.decode().rstrip('\0').split('\0')
    harness = ['.heavyignore', '.reaim/l4-r7-proof.py', '.reaim/l4-r7-run.sh']
    data = {'commit': head, 'files': {p: digest(ROOT / p) for p in tracked}, 'harness': {p: digest(ROOT / p) for p in harness}}
    with MANIFEST.open('x') as handle:
        json.dump(data, handle, sort_keys=True, indent=2)
        handle.write('\n')
    print(f'Bound {len(tracked)} tracked files and {len(harness)} harness inputs to {head}')


def verify_tree(tree, data, include_harness=False):
    for rel, expected in data['files'].items():
        require(digest(tree / rel) == expected, f'BINDING MISMATCH {tree / rel}')
    if include_harness:
        for rel, expected in data['harness'].items():
            require(digest(tree / rel) == expected, f'HARNESS MISMATCH {tree / rel}')
    return f'{tree}: all {len(data["files"])} tracked hashes match {data["commit"]}; harness={include_harness}\n'


def green(log, names, count, table=False, l6=False):
    passes = Counter(re.findall(r'^--- PASS: (\S+)', log, re.M))
    wanted = Counter({name: count for name in names})
    require(passes == wanted, f'Wrong top-level PASS collection: {passes} != {wanted}')
    require(not re.search(r'^\s*--- (FAIL|SKIP):', log, re.M), 'Unexpected FAIL/SKIP in green stage')
    for name in names:
        require(len(re.findall(r'^=== RUN   ' + re.escape(name) + r'$', log, re.M)) == count, 'Missing RUN: ' + name)
    if table:
        for case in TABLE_CASES:
            name = TABLE + '/' + case
            require(len(re.findall(r'^    --- PASS: ' + re.escape(name) + r' ', log, re.M)) == count, 'Missing table subtest PASS: ' + name)
            require(len(re.findall(r'^=== RUN   ' + re.escape(name) + r'$', log, re.M)) == count, 'Missing table subtest RUN: ' + name)
    if l6:
        require(len(re.findall(r'^    --- PASS: ' + re.escape(L6) + r' ', log, re.M)) == count, 'Missing narrow L-6 PASS')
    return f'Exact RUN/PASS counts verified: {names}, count={count}; no FAIL/SKIP\n'


def red(log, names, messages, l6=False):
    fails = Counter(re.findall(r'^--- FAIL: (\S+)', log, re.M))
    require(fails == Counter({name: 1 for name in names}), f'Wrong mutant FAIL collection: {fails}')
    require(not re.search(r'^--- PASS:|^\s*--- SKIP:', log, re.M), 'Unexpected top-level PASS or SKIP on mutant')
    for name in names:
        require(len(re.findall(r'^=== RUN   ' + re.escape(name) + r'$', log, re.M)) == 1, 'Missing mutant RUN: ' + name)
    require(any(message in log for message in messages), 'Mutant did not die at its intended assertion')
    if l6:
        require(len(re.findall(r'^    --- FAIL: ' + re.escape(L6) + r' ', log, re.M)) == 1, 'L-6 did not actually FAIL')
    else:
        require(log.count(ROUND_MESSAGE) == len(HO3), 'Every HO3 test must fail at the new Round assertion')
    return 'Mutant has exact named FAIL collection and intended assertion, not a compile/collection failure\n'


def selftest():
    sample = ''
    for _ in range(3):
        for name in PARENTS:
            sample += f'=== RUN   {name}\n--- PASS: {name} (0.01s)\n'
        for case in TABLE_CASES:
            sample += f'=== RUN   {TABLE}/{case}\n    --- PASS: {TABLE}/{case} (0.01s)\n'
    green(sample, PARENTS, 3, table=True)
    bad = [('', lambda text: green(text, PARENTS, 3, table=True)),
           (sample.replace('--- PASS: ' + HO3[0], '--- FAIL: ' + HO3[0], 1), lambda text: green(text, PARENTS, 3, table=True)),
           ('FAIL: compile error\n', lambda text: red(text, [TABLE], ['owed'], l6=True))]
    for text, check in bad:
        try:
            check(text)
        except RuntimeError:
            continue
        raise RuntimeError('Receipt instrument accepted an invalid green/red sample')
    for messages in [['table L: every owed notice must arrive as one message'], ['table L: no notices beyond the exact owed set']]:
        sample_red = f'=== RUN   {TABLE}\n=== RUN   {L6}\n--- FAIL: {TABLE} (0.01s)\n    --- FAIL: {L6} (0.01s)\n' + messages[0]
        red(sample_red, [TABLE], messages, l6=True)
    sample_round = ''.join(f'=== RUN   {name}\n--- FAIL: {name} (0.01s)\n{ROUND_MESSAGE}\n' for name in HO3)
    red(sample_round, HO3, [ROUND_MESSAGE])
    print('Receipt instrument self-test: valid green and all three mutant shapes accepted; empty, failing-green and compile-only samples rejected. No Go command executed.')


def run_job(sha):
    require(os.environ.get('HEAVY_SLOT') == 'remote', 'Refusing non-remote proof execution')
    data = json.loads(MANIFEST.read_text())
    require(data['commit'] == sha, 'Script SHA and input manifest differ')
    OUT.mkdir(parents=True, exist_ok=True)
    summary = (OUT / 'summary.txt').open('x')
    commands = (OUT / 'commands.txt').open('x')
    summary.write(os.environ['L4_R7_TMP_PROBE'] + '\n')
    summary.flush()

    def receipt(name, code):
        (OUT / (name + '.exit')).write_text(str(code) + '\n')
        summary.write(f'{name} exit={code}\n')
        summary.flush()

    def stage(name, args, cwd=ROOT):
        commands.write(f'{name}: cwd={cwd}; CGO_ENABLED={os.environ.get("CGO_ENABLED")} TMPDIR={os.environ.get("TMPDIR")} {shlex.join(args)}\n')
        commands.flush()
        started = time.monotonic()
        with (OUT / (name + '.log')).open('x') as output:
            result = subprocess.run(args, cwd=cwd, stdout=output, stderr=subprocess.STDOUT)
        receipt(name, result.returncode)
        summary.write(f'{name} duration_seconds={time.monotonic() - started:.3f}\n')
        summary.flush()
        return result.returncode, (OUT / (name + '.log')).read_text(errors='replace')

    def verification(name, callback):
        try:
            message = callback()
        except Exception:
            (OUT / (name + '.log')).write_text(traceback.format_exc())
            receipt(name, 1)
            return False
        (OUT / (name + '.log')).write_text(message)
        receipt(name, 0)
        return True

    def test_args(selection, count):
        return ['go', 'test', '-tags', 'goolm,stdjson', '-p', '1', '-timeout', '60m', '-run', selection, f'-count={count}', '-v', './pkg/agent/']

    copy = None
    job_code = 98
    try:
        for name, args in [('hostname', ['hostname']), ('nproc', ['nproc']), ('free-m', ['free', '-m'])]:
            code, text = stage(name, args)
            summary.write(f'{name}:\n{text}')
            summary.flush()
            if code != 0:
                return code
        summary.write(f'commit {sha}; slot={os.environ["HEAVY_SLOT"]}; TMPDIR={os.environ["TMPDIR"]}; started={datetime.now(timezone.utc).isoformat()}\n')
        summary.flush()
        require(verification('binding-before', lambda: verify_tree(ROOT, data, True)), 'Root input binding failed')
        code, _ = stage('toolchain', ['go', 'version'])
        if code != 0:
            return code
        code, _ = stage('vet', ['go', 'vet', '-tags', 'goolm,stdjson', '-p', '1', './pkg/agent/'])
        if code != 0:
            return code
        code, text = stage('head-count3', test_args(SELECT, 3))
        if code != 0:
            return code
        require(verification('head-collection', lambda: green(text, PARENTS, 3, table=True)), 'Head collection mismatch')

        scratch = Path(tempfile.mkdtemp(prefix='l4-r7-' + sha[:9] + '-', dir=os.environ['TMPDIR']))
        copy, originals = scratch / 'payload', scratch / 'originals'
        originals.mkdir()
        for rel in data['files']:
            destination = copy / rel
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / rel, destination)
        # A fresh payload needs the documented gitignored SPA embed stub; it is
        # not a feature oracle, and no tracked source or build config is changed.
        spa = copy / 'pkg/gateway/spa'
        (spa / 'assets').mkdir(parents=True, exist_ok=True)
        (spa / 'index.html').write_text('<!doctype html>\n')
        (spa / 'assets/.keep').touch()
        summary.write(f'isolated payload {copy}; documented SPA embed stub added; runner scratch retained, never copied back\n')
        summary.flush()
        require(verification('copy-binding-before', lambda: verify_tree(copy, data)), 'Isolated input binding failed')

        specifications = [
            ('M1', ROOT_FILE,
             '\t\tal.tellRedirectChat(msg, redirectStoppedBeforeRunLine)\n\t\treturn\n',
             '\t\treturn\n', L6_SELECT, [TABLE], ['table L: every owed notice must arrive as one message']),
            ('M2', END_FILE,
             '\t\tal.endMainRedirect(msg, mainID, requestID, mainRedirectStoppedLine, "")\n',
             '\t\tal.endMainRedirect(msg, mainID, requestID, mainRedirectStoppedLine, "")\n\t\tal.tellRedirectChat(msg, mainRedirectStoppedLine)\n',
             L6_SELECT, [TABLE], ['table L: exact owed notices, byte-exact and one each', 'table L: no notices beyond the exact owed set']),
            ('M-ATTEMPT', TASK_FILE,
             '\tte.endTaskWithoutAttempt(t, taskSessionID, reason, run)\n}\n\n// endTaskWithoutAttempt ends',
             '\tif _, _, err := te.spendInnerTry(t, taskSessionID, "M-ATTEMPT unexpected goal try", state); err != nil {\n\t\tpanic(err)\n\t}\n\tte.endTaskWithoutAttempt(t, taskSessionID, reason, run)\n}\n\n// endTaskWithoutAttempt ends',
             HO3_SELECT, HO3, [ROUND_MESSAGE]),
        ]
        all_probes_ok = True
        for name, rel, old, new, selection, names, messages in specifications:
            target = copy / rel
            original = originals / (name + '.original')
            source = target.read_text()
            require(source.count(old) == 1, name + ' mutation anchor is not unique')
            original.write_bytes(target.read_bytes())
            replacement = source.replace(old, new, 1)
            diff = ''.join(difflib.unified_diff(source.splitlines(True), replacement.splitlines(True), fromfile=str(original), tofile=str(target)))
            require(bool(diff), name + ' empty applied diff')
            (OUT / (name + '.applied.diff')).write_text(diff)
            try:
                target.write_text(replacement)
                require(target.read_text() == replacement, name + ' mutant not applied')
                receipt(name + '-apply', 0)
                code, text = stage(name, test_args(selection, 1), copy)
            finally:
                # Immediate restoration in the isolated copy, before validation
                # or any other test. Never mutate the author's worktree.
                shutil.copyfile(original, target)
                restore_code, _ = stage(name + '-restore-cmp', ['cmp', str(original), str(target)])
                require(restore_code == 0, name + ' restoration failed')
                require(digest(target) == data['files'][rel], name + ' restored hash differs from head')
            if code != 1:
                receipt(name + '-proof', 1)
                (OUT / (name + '-proof.log')).write_text(f'OPEN: expected assertion-red exit 1, actual {code}; no kill claimed\n')
                all_probes_ok = False
            elif not verification(name + '-proof', lambda text=text, names=names, messages=messages: red(text, names, messages, l6=(name != 'M-ATTEMPT'))):
                all_probes_ok = False
            restore_code, restore_text = stage(name + '-restored-green', test_args(selection, 1), copy)
            if restore_code != 0:
                return restore_code
            require(verification(name + '-restored-collection', lambda text=restore_text, names=names: green(text, names, 1, l6=(name != 'M-ATTEMPT'))), name + ' restored collection mismatch')

        require(verification('copy-binding-after', lambda: verify_tree(copy, data)), 'Final isolated source binding failed')
        code, text = stage('final-count3', test_args(SELECT, 3))
        if code != 0:
            return code
        require(verification('final-collection', lambda: green(text, PARENTS, 3, table=True)), 'Final collection mismatch')
        job_code = 0 if all_probes_ok else 1
        return job_code
    except Exception:
        (OUT / 'error.log').write_text(traceback.format_exc())
        summary.write('OPEN: proof harness exception; see error.log; no product PASS claimed\n')
        summary.flush()
        return 98
    finally:
        # Binding failures must fail the real process even after passing stages.
        final_binding_ok = verification('binding-after', lambda: verify_tree(ROOT, data, True))
        summary.write(f'finished={datetime.now(timezone.utc).isoformat()}; no mutation committed; independent CHECK remains separate\n')
        summary.flush()
        commands.close()
        summary.close()
        if not final_binding_ok:
            raise RuntimeError('Final author payload binding failed')


if __name__ == '__main__':
    if sys.argv[1:] == ['bind']:
        make_manifest()
    elif sys.argv[1:] == ['selftest']:
        selftest()
    else:
        require(len(sys.argv) == 2, 'usage: l4-r7-proof.py bind|selftest|<full SHA>')
        result = run_job(sys.argv[1])
        (OUT / 'job.exit').write_text(str(result) + '\n')
        print(f'l4-r7 proof job exit={result}; raw Go stage exits remain separate; not a full-suite or independent AUDIT verdict')
        sys.exit(result)
