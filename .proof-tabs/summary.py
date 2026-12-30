"""Summarize characterization and control separately; native evidence cannot fake validation."""
from collections import Counter
import json
from pathlib import Path
import sys
import time

REQUIRED=('K','P','O')
OPTIONAL=('Q-run','Q-suspend')


def load(path):
    p=Path(path)
    if not p.exists():
        return []
    return [json.loads(line) for line in p.read_text().split('\n')[:-1] if line]


def summarize(rows, exits):
    output={}
    for arm in REQUIRED+OPTIONAL:
        data=[r for r in rows if r['arm']==arm]
        reads=[r for r in data if r['kind']=='READING']
        traces=[r for r in data if r['kind']=='TRACE']
        finishes=[r for r in exits if r['arm']==arm]
        report=dict(traces[0]) if len(traces)==1 else {}
        report.pop('kind',None)
        codes=[r['playwright_exit'] for r in finishes]
        report.update(readings=len(reads), outcome_counts=dict(Counter(r['outcome'] for r in reads)),
                      playwright_exit=codes[0] if len(codes)==1 else None)
        trace_valid=(len(traces)==1 and len(codes)==1 and
                     [r['ordinal'] for r in reads]==list(range(1,len(reads)+1)))
        report['trace_valid']=trace_valid
        if trace_valid:
            probe=[r for r in reads if r['phase']=='probe']
            report['probe_observed']=(len(probe)==1 and probe[0]['outcome']==report.get('probe_outcome')
                                      and probe[0]['ordinal']==report.get('probe_ordinal'))
        output[arm]=report
    return output


def decision(data):
    def complete(arm):
        a=data[arm]
        return (a['trace_valid'] and a.get('probe_observed') is True and a['playwright_exit']==0
                and a.get('primed')==20 and a.get('checked')==20 and a.get('probe_ordinal')==21
                and a.get('memory_refused_at') is None and a.get('unproved_prime_at') is None)
    o=data['O']
    if complete('O') and o.get('probe_outcome')=='silent' and (o.get('retained') or {}).get('playing')==20:
        positive='confirmed_at_twenty_playing_sources'
    elif o.get('native_limit_count',0) and o.get('first_new_silent_ordinal') is not None:
        positive='native_refusal_and_silence_observed_but_full_positive_control_not_proved'
    elif o.get('probe_observed') and o.get('probe_outcome')=='audible':
        positive='failed_probe_still_audible'
    else:
        positive='not_proved'
    if not all(complete(a) for a in REQUIRED):
        verdict='required_coverage_incomplete'
    elif positive!='confirmed_at_twenty_playing_sources':
        verdict='positive_control_not_proved'
    else:
        verdict='measured_required_arms'
    return verdict,positive


def emit(marker, body):
    print(marker+' '+json.dumps(body,separators=(',',':')),flush=True)


def main(rows, exits, started, action):
    since=lambda:max(0,round(time.time()-int(started)/1000))
    if action=='interim':
        while True:
            time.sleep(180)
            with open('/proc/loadavg') as fp:
                loadavg=fp.read().split()[:3]
            data=summarize(load(rows),load(exits))
            emit('TABS_INTERIM',{'seconds':since(),'load':loadavg,'arms':{a:{'readings':v['readings'],
              'outcomes':v['outcome_counts'],'exit':v['playwright_exit']} for a,v in data.items()}})
    if action!='final':
        raise ValueError('unknown summary command')
    data=summarize(load(rows),load(exits))
    verdict,positive=decision(data)
    emit('TABS_RESULT',{'seconds':since(),'coverage':verdict,'o_control':positive,'arms':data})
    return 0 if verdict=='measured_required_arms' else 2


if __name__=='__main__':
    raise SystemExit(main(*sys.argv[1:]))
