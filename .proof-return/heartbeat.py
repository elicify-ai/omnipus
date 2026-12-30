"""Stream safe per-version coverage even when builds or trials have not finished."""
from collections import Counter
from pathlib import Path
import json
import sys
import time

CLASSES = ('right_pitch', 'wrong_pitch', 'no_sound', 'faint_rest', 'not_switched', 'unjudged')
V = ('R', 'N')


def load(path):
    if not path.exists():
        return []
    raw = path.read_text()
    return [json.loads(line) for line in raw.split('\n')[:-1] if line]


def summary(rows):
    outcome = {}
    for v in V:
        group = [r for r in rows if r['version'] == v]
        count = Counter(r['class'] for r in group)
        outlet = Counter('yes' if r.get('switched') is True else 'no' if r.get('switched') is False else 'unknown' for r in group)
        outcome[v] = {'total': len(group), 'classes': {c: count[c] for c in CLASSES},
                      'switch': {k: outlet[k] for k in ('yes', 'no', 'unknown')},
                      'steps': {s: sum(r['steps'] == s for r in group) for s in ('S8', 'S9', 'lateB')}}
    return outcome


def publish(marker, start, rows, **extra):
    data = {'seconds': max(0, round(time.time()-start)), 'counts': summary(rows), **extra}
    print(marker + ' ' + json.dumps(data, separators=(',', ':')), flush=True)


def main(path, start, mode, *args):
    path, start = Path(path), int(start)/1000
    if mode == 'interim':
        while True:
            time.sleep(180)
            with open('/proc/loadavg') as fp:
                loadavg = fp.read().split()[:3]
            publish('RETURN_INTERIM', start, load(path), load=loadavg)
    rows = load(path)
    if mode == 'fill':
        v, step, begin, count, rc = args
        existing = {r['return'] for r in rows if r['version'] == v and r['steps'] == step}
        with path.open('a') as out:
            for i in range(int(begin)+1, int(begin)+int(count)+1):
                if i in existing:
                    continue
                why = ('block deadline before a test completed' if rc in ('124','137') else
                       'Playwright did not emit a trial result; see block/setup status')
                row = dict(version=v, steps=step, **{'return':i}, seconds=max(0,round(time.time()-start)),
                           switched=None, class_='unjudged', reason=why, frequency_hz=None, rms=None,
                           wanted_dbfs=None, other_dbfs=None)
                row['class'] = row.pop('class_')
                body = json.dumps(row,separators=(',', ':'))
                out.write(body+'\n')
                print('RETURN_ROW '+body,flush=True)
        return 0
    if mode != 'final' or args not in (('hosted',), ('smoke',)):
        raise SystemExit('usage: heartbeat.py ROWS START_MS interim|fill|final ...')
    keys = [(r['version'], r['steps'], r['return']) for r in rows]
    if len(set(keys)) != len(keys):
        publish('RETURN_RESULT',start,rows,coverage='invalid',reason='duplicate row keys')
        return 3
    spec = {'S8': 1} if args[0] == 'smoke' else {'S8': 10, 'S9': 10}
    missing = [(v,s,i) for v in V for s,n in spec.items() for i in range(1,n+1) if (v,s,i) not in keys]
    uncovered = [k for k,r in zip(keys,rows) if r['class']=='unjudged' and r['steps'] in spec]
    verdict = 'short' if missing else 'observability_gap' if uncovered else 'complete'
    publish('RETURN_RESULT',start,rows,coverage=verdict,missing=missing,unjudged=uncovered)
    return 2 if missing or uncovered else 0


if __name__ == '__main__':
    raise SystemExit(main(*sys.argv[1:]))
