import collections
import json
from pathlib import Path
import sys


def run(path,shard):
    wanted={('F','core'):set(range(1,51)),('N','core'):set(range(1,17)),
            ('F','before'):set(range(101,106)),('F','double'):set(range(111,116)),
            ('N','stable_double'):{121},('F','stable_double'):{121}}
    groups=collections.defaultdict(dict); fault=False
    if path.exists():
        records=path.read_bytes()
        if records and not records.endswith(b'\n'):
            print('REPAIR_INTEGRITY incomplete_row');fault=True
        for raw in records.splitlines():
            r=json.loads(raw); key=r['version'],r['mode']; n=r['trial']
            if (key not in wanted or type(n) is not int or n not in wanted[key] or n in groups[key]
                or r['audio']!=('sound' if shard==1 else 'silent') or type(r['closed']) is not bool
                or r['outcome'] not in {'passed','failed','unjudged'}
                or (r['prior_panel_gate_reproduced'] is True and r['outcome']!='failed')):
                print('REPAIR_INTEGRITY invalid_or_duplicate_row');fault=True
            else: groups[key][n]=r
    for k,target in wanted.items():
        seen=groups[k]; samples=list(seen.values()); outcomes=collections.Counter(r['outcome'] for r in samples)
        loss=sum(r['prior_panel_gate_reproduced'] is True for r in samples)
        opened_too_late=sum(r.get('first_B_picture_to_press_ms') is not None and r['first_B_picture_to_press_ms']>125 for r in samples)
        fault|=bool(target-seen.keys() or outcomes['unjudged'] or any(not r['closed'] for r in samples))
        gated_delivered=sum(r['outcome']=='passed' and (r.get('panel_at_click') or {}).get('blocked')=='new-tab-not-shown' for r in samples)
        if k[1]=='stable_double':
            # Receiving two ordered singles is diagnostic; it cannot pass a measured switch double.
            fault|=any(r.get('B_order') not in ([1,2,3,1,2,3],[1,2,3,1,2,3,4])
                       or not r.get('A_unchanged') for r in samples)
        elif k[0]=='F':fault|=bool(outcomes['failed']) or (k[1]=='core' and not gated_delivered)
        else:fault|=not loss
        print('REPAIR_FINAL '+json.dumps(dict(shard=shard,version=k[0],mode=k[1],target=len(target),
            measured=len(seen),missing=len(target-seen.keys()),passed=outcomes['passed'],failed=outcomes['failed'],
            unjudged=outcomes['unjudged'],control_losses=loss,gated_delivered=gated_delivered,late_viewer_pulses=opened_too_late,
            page_clicks=sum(r.get('B_clicks') or 0 for r in samples),
            native_double_clicks=sum(r.get('B_double_clicks') or 0 for r in samples)),separators=(',',':')))
    return int(fault)


if __name__=='__main__':sys.exit(run(Path(sys.argv[1]),int(sys.argv[2])))
