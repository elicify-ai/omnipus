"""Maintain denominators through setup failure, absent rows and raw test exit."""
from collections import Counter
from pathlib import Path
import json
import sys
import time

CLASSES=('arrived','not_arrived_with_line','not_arrived_without_line','arrived_twice','unjudged')


def emit(kind, row):
    print('CLICK_'+kind+' '+json.dumps(row,separators=(',',':')),flush=True)


def lines(path):
    if not path.exists():
        return []
    parts=path.read_bytes().split(b'\n')[:-1]  # trailing line may be in flight
    return [json.loads(p) for p in parts if p]


def summarize(rows, scheduled, started, mode):
    actual={}
    fault=False
    blocks=lines(scheduled)
    for row in lines(rows):
        if row.get('kind')!='ROW':
            continue
        key=(row['version'],row['delay_ms'],row['trial'])
        if key in actual or row['classification'] not in CLASSES:
            fault=True
            emit('INTEGRITY',{'trial':key,'reason':'duplicate_or_unknown_result'})
            continue
        actual[key]=row
    targets={(v,0,n):'required_block_not_reached' for v in ('N','R') for n in range(1,101)}
    for block in blocks:
        v,delay,begin,count=(block[k] for k in ('version','delay_ms','begin','count'))
        for n in range(begin+1,begin+count+1):
            targets[v,delay,n]=block.get('reason') or 'playwright_block_ended_before_row'
    if actual.keys()-targets.keys():
        fault=True
        emit('INTEGRITY',{'reason':'unscheduled_result','count':len(actual.keys()-targets.keys())})
    if mode=='final':
        for (v,delay,n),reason in sorted(targets.items()):
            if (v,delay,n) not in actual:
                emit('ROW',dict(kind='ROW',version=v,delay_ms=delay,trial=n,attempted=None,
                    classification='unjudged',reason=reason,no_row_recorded=True,last_stage='unobserved'))
    for v,delay in sorted({k[:2] for k in targets}):
        section=[k for k in targets if k[:2]==(v,delay)]
        observed=[actual[k] for k in section if k in actual]
        count=Counter(r['classification'] for r in observed)
        missing=len(section)-len(observed)
        complete=count['arrived']+count['arrived_twice']+count['not_arrived_with_line']+count['not_arrived_without_line']
        counts={k:count[k] for k in CLASSES}
        if mode=='final': counts['unjudged']+=missing
        emit(mode.upper(),dict(version=v,delay_ms=delay,elapsed_s=int(time.monotonic())-started,
            scheduled=len(section),recorded=len(observed),awaiting=missing,attempted=sum(r['attempted'] is True for r in observed),
            judged=complete,closes_verified=sum(r['close']=='verified' for r in observed),**counts))
        fault|=bool(mode=='final' and (missing or count['unjudged'] or any(r['close']!='verified' for r in observed)))
    return int(fault)


if __name__=='__main__':
    rows,scheduled=map(Path,sys.argv[1:3]);started=int(sys.argv[3]); mode=sys.argv[4]
    if mode=='interim':
        while True:
            time.sleep(180)
            if summarize(rows,scheduled,started,mode):
                sys.exit(1)
    elif mode=='final':
        sys.exit(summarize(rows,scheduled,started,mode))
    else:
        sys.exit(78)
