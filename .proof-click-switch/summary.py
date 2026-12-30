import collections
import json
from pathlib import Path
import statistics
import sys

OUTCOMES=('arrived_in_time','arrived_late','arrived_twice','not_observed_in_15s','unjudged')


def summarize(path,count):
    found={};invalid=False
    if path.exists():
        for line in path.read_bytes().split(b'\n')[:-1]:
            r=json.loads(line); key=r['version'],r['trial']
            if key in found or key[0] not in ('N','R') or not 1<=key[1]<=count or r['outcome'] not in OUTCOMES:
                invalid=True
            else:found[key]=r
    fault=invalid
    for v in ('N','R'):
        data=[r for k,r in found.items() if k[0]==v]
        numbers=collections.Counter(r['outcome'] for r in data)
        offsets=[r['first_picture_to_press_ms'] for r in data if r.get('first_picture_to_press_ms') is not None]
        matched=collections.Counter(r['outcome'] for r in data if r.get('first_picture_to_press_ms') is not None and 50<=r['first_picture_to_press_ms']<=100)
        missing=count-len(data);fault|=bool(missing or numbers['unjudged'] or any(not r['close_proved'] for r in data))
        print('LATE_FINAL '+json.dumps(dict(version=v,requested=count,recorded=len(data),missing=missing,timing_50_to_100_ms=sum(matched.values()),
            matched_outcomes={o:matched[o] for o in OUTCOMES},min_median_max_ms=[min(offsets),statistics.median(offsets),max(offsets)] if offsets else None,
            **{o:numbers[o] for o in OUTCOMES}),separators=(',',':')))
    return int(fault)


if __name__=='__main__': sys.exit(summarize(Path(sys.argv[1]),int(sys.argv[2])))
