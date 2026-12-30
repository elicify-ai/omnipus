"""Report measured outcomes, original assertion status and missing coverage separately."""
from collections import Counter
from pathlib import Path
import json
import sys
import time

CLASSES = ('right_pitch', 'wrong_pitch', 'no_sound', 'faint_rest', 'not_switched', 'silent_before_return', 'unjudged')
ARMS = ('N', 'C', 'F')


def load(path):
    p = Path(path)
    if not p.exists():
        return []
    # Concurrent reporter may not have written the final newline yet.
    return [json.loads(line) for line in p.read_text().split('\n')[:-1] if line]


def emit(marker, body):
    print(marker + ' ' + json.dumps(body, separators=(',', ':')), flush=True)


def summarize(rows, finish):
    result = {}
    for arm in ARMS:
        group = [r for r in rows if r['version'] == arm]
        assertions = [r for r in finish if r['version'] == arm]
        categories = Counter(r['class'] for r in group)
        result[arm] = {'total': len(group), 'classes': {c: categories[c] for c in CLASSES},
                       'census': sum(r.get('managed_open') is not None for r in group),
                       'assertions': dict(Counter(r['assertion'] for r in assertions))}
        if arm == 'C':
            result[arm]['proven_cleanup'] = sum((r.get('cleanup') or {}).get('proven') is True for r in assertions)
    return result


def main(rows_path, finish_path, start, mode, *args):
    start = int(start) / 1000
    elapsed = lambda: max(0, round(time.time() - start))
    if mode == 'interim':
        while True:
            time.sleep(180)
            with open('/proc/loadavg') as fp:
                loadavg = fp.read().split()[:3]
            emit('RETURN_INTERIM', {'seconds':elapsed(), 'counts':summarize(load(rows_path), load(finish_path)), 'load':loadavg})
    rows, finish = load(rows_path), load(finish_path)
    keys = [(r['version'], r['return']) for r in rows]
    if mode == 'fill':
        arm, count, raw_status = args
        with Path(rows_path).open('a') as out:
            for i in range(1, int(count)+1):
                if (arm, i) in keys:
                    continue
                why = ('arm deadline before Playwright emitted a trial result' if raw_status in ('124','137') else
                       'Playwright did not emit a trial result; see arm/setup status')
                row = {'version':arm, 'steps':'S9', 'return':i, 'seconds':elapsed(), 'class':'unjudged', 'reason':why,
                       'switched':None, 'frequency_hz':None, 'rms':None, 'wanted_dbfs':None, 'other_dbfs':None,
                       'managed_open':None, 'managed_audible':None, 'native_limit_count':None}
                out.write(json.dumps(row,separators=(',', ':'))+'\n')
                emit('RETURN_ROW', row)
        return 0
    if mode != 'final' or len(args) != 2 or args[1] not in ('NC','NCF'):
        raise SystemExit('usage: heartbeat.py ROWS FINISH START_MS interim|fill|final ...')
    count, plan = int(args[0]), args[1]
    actual_ends = [(r['version'],r['return']) for r in finish]
    planned = {(arm,i) for arm in plan for i in range(1,count+1)}
    duplicates = len(set(keys)) != len(keys) or len(set(actual_ends)) != len(actual_ends)
    missing = sorted(planned - set(keys), key=lambda k:(plan.index(k[0]),k[1]))
    incomplete = sorted(planned - set(actual_ends), key=lambda k:(plan.index(k[0]),k[1]))
    unjudged = [k for k,r in zip(keys,rows) if k in planned and r['class']=='unjudged']
    no_census = [k for k,r in zip(keys,rows) if k in planned and r.get('managed_open') is None]
    bad_cleanup = [r['return'] for r in finish if r['version']=='C' and not (r.get('cleanup') or {}).get('proven')]
    invalid = duplicates or bool((set(keys) | set(actual_ends)) - planned)
    verdict = ('invalid' if invalid else 'short' if missing or incomplete else
               'observability_gap' if unjudged or no_census or bad_cleanup else 'complete')
    emit('RETURN_RESULT', {'seconds':elapsed(), 'plan':plan, 'per_arm':count, 'counts':summarize(rows,finish),
                           'coverage':verdict,'missing':missing,'unfinished':incomplete,'unjudged':unjudged,
                           'census_missing':no_census,'cleanup_not_proven':bad_cleanup})
    return 3 if invalid else 2 if verdict != 'complete' else 0


if __name__ == '__main__':
    raise SystemExit(main(*sys.argv[1:]))
