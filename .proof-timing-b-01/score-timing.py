"""Score explicit timing cohorts; a missing observation cannot clear 3a."""
from collections import Counter, defaultdict
import json
from pathlib import Path
import statistics
import sys

ARMS=('base','grace300','pending')
DELAYS=(0,10,20,30,40,50,60,80,100,150,300,350)
root=Path(sys.argv[1]); mode=sys.argv[2]; assert mode in ('final','interim')
allrows=[]; failed=[]; resets=[]
for exitpath in sorted(root.glob('block-*.exit')):
    seen=0
    for line in exitpath.with_suffix('.log').read_text(errors='replace').splitlines():
        if line.startswith('CAUSE_TIMING_ROW '):
            value=json.loads(line.split(' ',1)[1]); seen+=1; allrows.append(value)
        elif line.startswith('CAUSE_TIMING_RESET '):
            resets.append(json.loads(line.split(' ',1)[1]))
    rc=int(exitpath.read_text())
    if rc!=0 or seen==0: failed.append([exitpath.stem, rc, seen])
assert len({(r['section'],r['n']) for r in allrows})==len(allrows),'duplicate trial ID'


def stats(values):
    v=sorted(n for n in values if n is not None)
    if not v: return None
    return {'n':len(v),'min':v[0],'median':statistics.median(v),'p95':v[(95*len(v)+99)//100-1],'max':v[-1]}


def events(row):
    observer=row['capture_page']; tab=observer['tabId']
    return [e for e in observer.get('events') or [] if e['tabId'] in (tab,-1)]


def digest(rows):
    errors=Counter()
    for r in rows:
        for field in ('action_error','observer_error','sample_error'):
            if r.get(field):errors[(field,'',r[field])]+=1
        for e in events(r):
            if e['stage'] in ('capture_api_error','registry_read_error'):
                errors[(e.get('api',''),e.get('name',''),e.get('message',''))]+=1
    return {'total':len(rows),'status':dict(Counter(r['status'] for r in rows)),
            'open_to_picture_ms':stats(r['picture_ms'] for r in rows if r['status']=='new_picture'),
            'commit_minus_gum_ms':stats(r.get('commit_observed_minus_gum_ms') for r in rows),
            'last_receiver_colour':dict(Counter(str(r['last_test_receiver_colour']) for r in rows)),
            'errors':[[*k,n] for k,n in errors.most_common()]}


def includes(row,stage):return any(e['stage']==stage for e in events(row))


def planned_hold(row):
    if row['status']=='invalid' or not includes(row,'held_pending_before_gate'):
        return False
    gate=row['gate']; result=gate['release_kind']
    if row['arm'] in ('base','grace300'):
        if result!='acquisition_signal' or not gate['signal_matches_target']: return False
        if row['arm']=='grace300' and (row['grace_enter_to_gum_ms'] or 0)<300: return False
        return True
    if result=='acquisition_signal':
        # A failed closing arm that acquired early must not disappear from the denominator.
        return gate['signal_matches_target']
    return result=='independent_late_answer' and includes(row,'pending_gate_observed')


arms={}
critical=[]
for arm in ARMS:
    held=[r for r in allrows if r['phase']=='forced' and r['arm']==arm]
    valid=[r for r in held if planned_hold(r)]
    late_before_gum=[r for r in valid if r['gate']['release_kind']=='independent_late_answer' and (r['gate']['acquisition_signal_us'] or 0)>r['gate']['server_release_us']]
    for r in valid:
        if r['status']=='registry_refusal_no_picture':
            critical.append({'arm':arm,'section':r['section'],'n':r['n'],'grace_enter_to_gum_ms':r['grace_enter_to_gum_ms'],
              'commit_observed_minus_gum_ms':r['commit_observed_minus_gum_ms'],'server_hold_us':r['gate']['server_hold_us']})
    arms[arm]={'forced_all':digest(held),'forced_qualified':digest(valid),
               'forced_release_kind':dict(Counter(r['gate']['release_kind'] for r in valid)),
               'forced_server_hold_us':stats(r['gate']['server_hold_us'] for r in valid),
               'independent_release_then_acquired':len(late_before_gum),
               'normal':digest([r for r in allrows if r['phase']=='normal' and r['arm']==arm]),
               'edge':{label:digest([r for r in allrows if r['phase']=='edge' and r['arm']==arm and r['mode']==label]) for label in ('panel_blank','never')}}

sweep={}
for route in ('agent','link'):
    sweep[route]={}
    for delay in DELAYS:
        cell=[r for r in allrows if r['arm']=='base' and r['phase']=='sweep' and r['mode']==route and r['answer_delay_ms']==delay]
        sweep[route][delay]=digest(cell)

def valid(d):return d['total']-d['status'].get('invalid',0)

coverage={'forced_40_each':all(arms[a]['forced_qualified']['total']>=40 for a in ARMS),
          'normal_40_each':all(valid(arms[a]['normal'])>=40 for a in ARMS),
          'sweep_10_each':all(valid(sweep[x][d])>=10 for x in sweep for d in DELAYS),
          'edge_3_each':all(valid(e)>=3 for a in ARMS for e in arms[a]['edge'].values())}
print(json.dumps({'coverage':coverage,'grace_counterexamples':[r for r in critical if r['arm']=='grace300'],
                  'other_forced_stalls':[r for r in critical if r['arm']!='grace300'],
                  'arms':arms,'sweep':sweep,'failed_blocks':failed,'fixture_reset_errors':resets},indent=2))
if mode=='final' and (not all(coverage.values()) or failed or resets):sys.exit(2)
