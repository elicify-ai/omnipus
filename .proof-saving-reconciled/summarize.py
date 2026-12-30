import argparse
import collections as C
import json
import math
import os
import re
import statistics
from pathlib import Path

p=argparse.ArgumentParser()
p.add_argument('paths',nargs='+',type=Path)
p.add_argument('--expected',type=int,default=int(os.environ.get('COUNT_REPEATS') or '20'))
p.add_argument('--sizes',default=os.environ.get('COUNT_SIZES') or '0,1,10')
p.add_argument('--calls',default=os.environ.get('COUNT_CALLS') or '1,4,8')
p.add_argument('--agents',default=os.environ.get('COUNT_AGENTS') or '1,4,10')
p.add_argument('--log',action='append',default=[],type=Path)
p.add_argument('--probes',default=os.environ.get('COUNT_PROBES') or '')
p.add_argument('--commit',default=os.environ.get('COUNT_COMMIT') or '?')
p.add_argument('--line-only',action='store_true')
args=p.parse_args()

def ms(ns): return ns/1e6

def quant(xs, missing=False):
    if missing: return 'not there'
    xs=[x for x in xs if x is not None]
    if not xs: return '-'
    xs=sorted(xs)
    return f'{statistics.median(xs):.3f}/{xs[math.ceil(.9*len(xs))-1]:.3f}'

missing_names=set()
if args.probes:
    try:
        probe_data=json.loads(Path(args.probes).read_text())
        missing_names={x['name'] for x in probe_data.get('missing',[])}
    except Exception:
        pass

calls=[]
clients={}
gap_parts=C.defaultdict(list)
gap_values=C.defaultdict(list)
seen=set()
for path in args.paths:
    for line in path.read_text().splitlines():
        rec=json.loads(line)
        if rec.get('kind')=='client':
            clients[rec['key']]=rec
            continue
        _,m,n,a,i,j,k=rec['id'].split('-')
        key=tuple(map(int,(m,n,a,i,j,k)))
        if key in seen:
            continue
        seen.add(key)
        calls.append((key,rec))

cells=C.defaultdict(list)
for key,rec in calls:
    cells[key[:3]].append((key,rec))

def has_marks(rec):
    marks={e['name']:e['start'] for e in rec['events'] if e['kind']=='mark'}
    return marks

def missing_any(*names):
    return any(x in missing_names for x in names)

core_missing='core-call' in missing_names
start_missing='mark-startSaved' in missing_names
result_missing='mark-resultSaved' in missing_names
flush_missing=missing_any('flush-wrap')
tool_missing='span:Tool Execute' in missing_names
lock_missing='lock-archiveBackend.mu' in missing_names
open_missing='open-wrap' in missing_names
bytes_missing='readbytes' in missing_names
client_missing=core_missing or not clients

# Precisely observed optional fixture inputs, verified against release source.
# Retain the read attempts in the timing and open counters. Reject every other error.
OPTIONAL_MISSING = {
    ('os.ReadFile','pkg/skills/install_records.go::RecordsFingerprint','pkg/tools/skill_menu_levels.go::buildSkillMenuView'): {'skill-install-records.json','skill-trust-approvals.json'},
    ('os.ReadFile','pkg/agentstore/state.go::readOptional','pkg/agentstore/state.go::readStateFiles'): {'SOUL.md','AGENT.md'},
    ('os.Open','pkg/workspace/instructions.go::ReadInstructions','pkg/agent/workspace_instructions.go::buildWorkspaceInstructionsNote'): {'AGENT.md'},
    ('os.ReadFile','pkg/workspace/mountstore.go::loadMountStore','pkg/workspace/mount.go::LoadMounts'): {'gateway-test-harness-default.json'},
}

def expected_optional_missing(tool, event):
    if tool != 'get_agent' or event.get('failed') is not True or event.get('kind') != 'open' or event.get('errno') != 'enoent':
        return False
    exact = (event.get('name'), event.get('site'), event.get('owner'))
    return event.get('file') in OPTIONAL_MISSING.get(exact, ())

def cell_values(cell):
    recs=cells.get(cell,[])
    m,n,a=cell
    vals={}
    full=[]; saved=[]; tool=[]; disk=[]; syncs=[]; lock=[]; opens=[]; aopens=[]; rbytes=[]
    failed_events=0
    expected_missing=0
    valid_marks=True
    for key,rec in recs:
        marks=has_marks(rec)
        ev=rec['events']
        for e in ev:
            if expected_optional_missing(rec.get('tool'), e):
                expected_missing+=1
            elif e.get('failed',False):
                failed_events+=1
        if 'begin' in marks and 'end' in marks:
            full.append(ms(marks['end']-marks['begin']))
        if 'startSaved' in marks and 'resultSaved' in marks:
            saved.append(ms(marks['resultSaved']-marks['startSaved']))
        else:
            valid_marks=False
        if not tool_missing:
            spans=[e for e in ev if e['kind']=='span' and e['name']=='Tool Execute']
            tool.append(sum(ms(e['end']-e['start']) for e in spans) if spans else None)
        if not flush_missing:
            fl=[e for e in ev if e['kind']=='flush']
            disk.append(sum(ms(e['end']-e['start']) for e in fl))
            syncs.append(len(fl))
        if not lock_missing:
            lk=[e for e in ev if e['kind']=='lock' and e['name'].startswith('archiveBackend.')]
            lock.append(sum(ms(e['end']-e['start']) for e in lk))
        if not open_missing:
            op=[e for e in ev if e['kind']=='open']
            opens.append(len(op))
            aopens.append(sum(1 for e in op if e.get('file','')=='transcript.jsonl' or re.fullmatch(r'\d{4}-\d{2}-\d{2}\.jsonl', e.get('file',''))))
        if not bytes_missing:
            rbytes.append(sum(e.get('bytes',0) for e in ev if e['kind']=='bytes'))
    # gaps within the same reply (same repeat i, same agent j): k -> k+1
    if n>1 and not (start_missing or result_missing or core_missing):
        groups=C.defaultdict(list)
        for key,rec in recs:
            groups[key[:5]].append((key[5],rec))
        for g,items in groups.items():
            items.sort(key=lambda x:x[0])
            for (k0,r0),(k1,r1) in zip(items,items[1:]):
                m0=has_marks(r0); m1=has_marks(r1)
                if 'resultSaved' in m0 and 'startSaved' in m1:
                    if m1['startSaved'] >= m0['resultSaved']:
                        gap_values[cell].append(ms(m1['startSaved']-m0['resultSaved']))
                        gap_parts[cell].append((ms(m0.get('end',m0['resultSaved'])-m0['resultSaved']),
                                                ms(m1.get('begin',m1['startSaved'])-m0.get('end',m0['resultSaved'])),
                                                ms(m1['startSaved']-m1.get('begin',m1['startSaved']))))
    # send -> done per reply
    client_vals=[]
    if not client_missing:
        for k,c in clients.items():
            parts=k.split('-')
            if len(parts)==6 and parts[0]=='count':
                try: cm,cn,ca,ci,cj=map(int,parts[1:])
                except ValueError: continue
                if (cm,cn,ca)==cell and 'sent' in c and 'done' in c and c['done']>=c['sent']:
                    client_vals.append(ms(c['done']-c['sent']))
    vals['full']=full
    vals['saved']=saved
    vals['tool']=tool
    vals['disk']=disk
    vals['syncs']=syncs
    vals['lock']=lock
    vals['opens']=opens
    vals['aopens']=aopens
    vals['rbytes']=rbytes
    vals['gap']=gap_values.get(cell,[])
    vals['send_done']=client_vals
    vals['failed_events']=failed_events
    vals['expected_missing_events']=expected_missing
    vals['valid_marks']=valid_marks
    return vals

def parse_log(log_path):
    info={'pass':False,'exit':False,'bursts':[],'guard':False,'machine':None,'text':''}
    if not log_path: return info
    text=log_path.read_text()
    info['text']=text
    info['pass']=bool(re.search(r'^--- PASS: TestCountToolPath \(.*\)$',text,re.M))
    info['exit']='count.test exit=0' in text
    info['guard']='GUARD FAILURE:' in text
    info['bursts']=[tuple(map(int,x)) for x in re.findall(r'^COUNT BURST history_mib=(\d+) calls=(\d+) agents=(\d+) repeat=(\d+) finished=',text,re.M)]
    m=re.search(r'^COUNT MACHINE_SYNC n=(\d+) bytes=(\d+) median_ms=([\d.]+) p90_ms=([\d.]+)$',text,re.M)
    if m: info['machine']=m.groups()
    return info

def expected_cells():
    def ints(s): return [int(x) for x in s.split(',') if x!='']
    return {(m,n,a) for m in ints(args.sizes) for n in ints(args.calls) for a in ints(args.agents)}

def validate_cell(cell, log_path, vals, log_info):
    m,n,a=cell
    errors=[]
    if log_path:
        if not (log_info['pass'] and log_info['exit']) or log_info['guard']:
            errors.append('run log not PASS/exit 0')
        bursts=log_info['bursts']
        want={(m,n,a,r) for r in range(args.expected)}
        if len(bursts)!=args.expected or set(bursts)!=want:
            errors.append(f'burst lines mismatch: got {len(bursts)} want {args.expected}')
    if not core_missing:
        recs=cells.get(cell,[])
        if len(recs)!=args.expected*n*a:
            errors.append(f'call count {len(recs)} != {args.expected*n*a}')
        rounds=C.Counter(k[3] for k,_ in recs)
        if set(rounds)!=set(range(args.expected)):
            errors.append(f'repeats mismatch {sorted(set(range(args.expected))-set(rounds))}')
        if any(v!=n*a for v in rounds.values()):
            errors.append('calls per repeat mismatch')
    if vals['failed_events']:
        errors.append(f'{vals["failed_events"]} failed events')
    return errors

def unit(v):
    if v in ('not there','-') or v is None: return v
    return v+'ms'

def compact_line(cell, vals, log_info, errors):
    m,n,a=cell
    recs=cells.get(cell,[])
    calls_n=len(recs) if not core_missing else 'not there'
    marks_bad=start_missing or result_missing or core_missing or not vals['valid_marks']
    tool_bad=tool_missing or core_missing or not vals['tool'] or any(x is None for x in vals['tool'])
    saved=quant(vals['saved'], missing=marks_bad)
    full=quant(vals['full'], missing=core_missing)
    tool=quant(vals['tool'], missing=tool_bad)
    disk=quant(vals['disk'], missing=flush_missing or core_missing)
    syncs=quant(vals['syncs'], missing=flush_missing or core_missing)
    lock=quant(vals['lock'], missing=lock_missing or core_missing)
    gap=quant(vals['gap'], missing=marks_bad or (n>1 and not vals['gap']))
    if n==1: gap='-'
    send=quant(vals['send_done'], missing=client_missing or not vals['send_done'])
    opens=quant(vals['opens'], missing=open_missing or core_missing)
    aopens=quant(vals['aopens'], missing=open_missing or core_missing)
    rbytes=quant(vals['rbytes'], missing=bytes_missing or core_missing)
    machine='not there'
    if log_info.get('machine'):
        n1,b1,med,p90=log_info['machine']
        machine=f'{med}/{p90}ms'
    status='ok' if not errors else 'FAIL'
    line=(f'COUNT CELL commit={args.commit} mib={m} calls_per_reply={n} agents={a} repeats={args.expected} '
          f'calls={calls_n} status={status} '
          f'full_wall={unit(full)} saved_start_to_saved_result={unit(saved)} tool={unit(tool)} '
          f'disk_wait={unit(disk)} syncs={syncs} lock_wait={unit(lock)} gap_next_call={unit(gap)} '
          f'send_to_done={unit(send)} opens={opens} archive_opens={aopens} old_chat_bytes={rbytes} '
          f'machine_sync={machine} expected_optional_missing={vals["expected_missing_events"]} unexpected_file_errors={vals["failed_events"]}')
    if errors:
        line+=f' errors={"; ".join(errors)}'
    return line

logs=[parse_log(x) for x in args.log] if args.log else [parse_log(None) for _ in args.paths]
all_errors=[]
per_path=[]
if not calls:
    # Missing core probe: still emit lines for expected cells with 'not there' metrics.
    exp=expected_cells()
    if len(exp)==1:
        cell=next(iter(exp))
    else:
        cell=(int(args.sizes.split(',')[0]),int(args.calls.split(',')[0]),int(args.agents.split(',')[0]))
    vals=cell_values(cell)
    li=logs[0] if logs else parse_log(None)
    errs=validate_cell(cell, args.log[0] if args.log else None, vals, li)
    print(compact_line(cell,vals,li,errs))
    raise SystemExit(1 if errs else 0)
else:
    for cell in sorted(cells):
        vals=cell_values(cell)
        idx=0
        li=logs[0] if logs else parse_log(None)
        log_path=args.log[0] if args.log else None
        exp=expected_cells()
        if cell not in exp:
            errs=[f'unexpected cell {cell}; expected {sorted(exp)}']
        else:
            errs=validate_cell(cell, log_path, vals, li)
        all_errors.extend(errs)
        per_path.append((cell,vals,li,errs))

if args.line_only:
    for cell,vals,li,errs in per_path:
        print(compact_line(cell,vals,li,errs))
    raise SystemExit(1 if all_errors else 0)

# Markdown output (one or more cells in one trace)
print(f'Commit: `{args.commit}`; probe anchors missing: {sorted(missing_names) if missing_names else "none"}')
print('\n| History MiB | Calls/reply | Agents | Trials | Calls | Full call wall ms med/p90 | Saved start→saved result ms med/p90 | Tool ms med/p90 | Disk wait ms med/p90 | Syncs med/p90 | Shared backend lock wait ms med/p90 | Gap previous result saved→next start saved ms med/p90 | Send→done ms med/p90 | Opens med/p90 | Archive opens med/p90 | Old chat bytes med/p90 |')
print('|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|')
for cell,vals,li,errs in per_path:
    m,n,a=cell
    gap=quant(vals['gap'], missing=(start_missing or result_missing or core_missing or not vals['valid_marks']))
    if n==1: gap='-'
    print(f'| {m} | {n} | {a} | {args.expected} | {len(cells[cell])} | '
          f'{quant(vals["full"], missing=core_missing)} | {quant(vals["saved"], missing=start_missing or result_missing or core_missing or not vals["valid_marks"])} | '
          f'{quant(vals["tool"], missing=tool_missing or core_missing or not vals["tool"] or any(x is None for x in vals["tool"]))} | {quant(vals["disk"], missing=flush_missing or core_missing)} | {quant(vals["syncs"], missing=flush_missing or core_missing)} | '
          f'{quant(vals["lock"], missing=lock_missing or core_missing)} | {gap} | {quant(vals["send_done"], missing=client_missing or not vals["send_done"])} | '
          f'{quant(vals["opens"], missing=open_missing or core_missing)} | {quant(vals["aopens"], missing=open_missing or core_missing)} | {quant(vals["rbytes"], missing=bytes_missing or core_missing)} |')
print('\nMetrics are per tool call except Send→done (per reply), Gap (per pair of calls in one reply), and machine sync (once per process).')
if missing_names:
    print('Probe not there: ' + ', '.join(sorted(missing_names)))
if all_errors:
    print('VALIDATION ERRORS: ' + '; '.join(all_errors))
raise SystemExit(1 if all_errors else 0)
