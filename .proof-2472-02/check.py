"""Validate a saved #2472 measurement and print exact case medians."""
import collections
import json
from pathlib import Path
import re
import statistics
import sys

CHATS = ['BENCH-SHORT-ROW', 'BENCH-LONG-ROW', 'BENCH-SECOND-ROW', 'BENCH-THIRD-ROW', 'BENCH-FOURTH-ROW']
ROUTES = ['app', 'link', 'sidebar']
CONTROL = dict(serverJoin=True, phantomTextRejected=True, untrustedClickRejected=True,
               intervalUnion={'first': 6, 'second': 3, 'notAttributed': 1})


def require(condition, message):
    if not condition:
        raise ValueError(message)


def receipt(file):
    records = collections.defaultdict(list)
    compiled, exits, jobs = [], [], []
    with file.open() as stream:
        for raw in stream:
            text = raw.strip()
            if re.fullmatch(r'(?:EXIT |exit=)\d+', text):
                exits.append(text)
            if text.startswith('PROOF_2472_COMPILED '):
                compiled.append(text.split()[1])
            if text.startswith('PROOF_2472_JOB '):
                jobs.append(text.split()[1:])
            kind, _, blob = text.partition(' ')
            require(kind not in {'ERROR2472', 'PROOF2472_FAILED'}, f'failure marker: {text}')
            if kind in {'BROWSER2472', 'COMPLETE2472', 'OPEN2472', 'HTTP2472', 'WS2472', 'DIAG2472', 'FIXTURE2472',
                        'CONTROL2472', 'NETWORK2472', 'NETWORK2472_SELECTED', 'NETWORK2472_UNAVAILABLE'}:
                records[kind].append(json.loads(blob))
    require(len(exits) == 1 and exits[0] in {'exit=0', 'EXIT 0'}, f'raw terminal exit absent, duplicated or nonzero: {exits}')
    return records, compiled, jobs


def expected(profile, pins, reps):
    cells = [(c, h) for c in (CHATS if profile in {'matrix', 'legacy'} else CHATS[:2]) for h in ROUTES]
    for rep in range(1, reps+1):
        builds = pins if rep % 2 else pins[::-1]
        for j in range(len(cells)):
            c, h = cells[(j+(rep-1)*4) % len(cells)]
            for pin in builds:
                yield pin, c, h, rep


def verify_network(records):
    selected = records['NETWORK2472_SELECTED']
    require(len(selected) == 1 and selected[0]['method'] in {'browser', 'tcp-overlay'}, 'slow link method absent or unknown')
    method = selected[0]['method']
    probes = {r['method']: r for r in records['NETWORK2472']}
    options = ['direct', 'browser'] if method == 'browser' or 'browser' in probes else ['direct']
    if method == 'tcp-overlay':
        options.append('tcp-overlay')
    require([r['method'] for r in records['NETWORK2472']] == options, 'missing, repeated or out-of-order network probes')
    if 'browser' not in probes:
        require(len(records['NETWORK2472_UNAVAILABLE']) == 1 and records['NETWORK2472_UNAVAILABLE'][0]['method'] == 'browser', 'missing browser impairment attempt')
    else:
        require(not records['NETWORK2472_UNAVAILABLE'], 'browser impairment is both measured and unavailable')
    for probe in probes.values():
        require((probe['targetRttMs'], probe['targetMbit'], probe['probeBytes'], probe['limits']) ==
                (80, 20, 2**20, {'rtt': [65, 115], 'mbit': [16, 24]}), 'wrong link target or tolerance')
        require(set(probe['samples']) == {'http', 'ws', 'download', 'upload'}, 'incomplete link measurement')
        for k, values in probe['samples'].items():
            require(len(values) == (7 if k in {'http', 'ws'} else 3) and all(0 <= v < 6000 for v in values), f'wrong raw link samples: {k}')
    base, slow = probes['direct']['samples'], probes[method]['samples']
    for key, field in [('http', 'addedHttpMs'), ('ws', 'addedWsMs')]:
        delta = statistics.median(slow[key])-statistics.median(base[key])
        require(65 <= delta <= 115 and abs(delta-probes[method][field]) < .03, f'actual {key} round-trip increment outside proof: {delta:.2f} ms')
    for key, field in [('download', 'downloadMbit'), ('upload', 'uploadMbit')]:
        speed = 8*2**20/(1000*max(1, statistics.median(slow[key])-statistics.median(slow['http'])))
        require(16 <= speed <= 24 and abs(speed-probes[method][field]) < .03, f'actual {key} throughput outside proof: {speed:.2f} Mbit/s')
    require(probes[method]['rttOK'] is True and probes[method]['speedOK'] is True, 'selected network did not report both proofs')
    if method == 'tcp-overlay' and 'browser' in probes:
        require(not (probes['browser']['rttOK'] and probes['browser']['speedOK']), 'shaped twice or selected fallback despite working browser impairment')
    return method


def check(file, mode, rate, pins):
    records, compiled, jobs = receipt(file)
    require(compiled == pins, f'compile pins differ from request: {compiled}')
    browsers = records['BROWSER2472']
    require(len(browsers) == 1 and browsers[0]['machine'] and browsers[0]['browser'], 'single-machine headed-browser marker missing')
    legacy = mode == 'legacy'
    if legacy:
        require(browsers[0]['pin'] == pins[0] and browsers[0]['mode'] == str(rate), 'legacy browser profile or pin mismatch')
    else:
        require(jobs == [[mode, str(rate), browsers[0]['machine'], *pins]], 'single-machine job identity differs')
        require((browsers[0]['mode'], browsers[0]['rate'], browsers[0]['pins']) == (mode, rate, pins), 'browser profiles or pins differ')
        fixtures = records['FIXTURE2472']
        require([f['pin'] for f in fixtures] == pins, 'wrong fixture pin/order')
        require(all(f['data'] == 'L' and [c['Prefix'] for c in f['chats']] == CHATS for f in fixtures), 'wrong dataset or chat set')
        shape = lambda f: [[c[k] for k in ('Prefix', 'Bytes', 'Lines', 'Steps', 'Helpers')] for c in f['chats']]
        require(all(shape(f) == shape(fixtures[0]) for f in fixtures), 'compared transcript fixture shapes differ')
    method = verify_network(records) if mode in {'slow', 'smoke'} else 'direct'
    batches = [('pair', pins, 2), ('slow', pins[-1:], 1)] if mode == 'smoke' else [(mode, pins, 5)]
    all_expected, done, controls = [], [], []
    for profile, builds, reps in batches:
        keys = list(expected(profile, builds, reps))
        all_expected.extend((profile, *key) for key in keys)
        n = len(keys)
        base = dict(rate=rate, completed=n, errors=0, expected=n)
        done.append(dict(pin=builds[0], mode=str(rate), **base) if legacy else dict(pins=builds, mode=mode, profile=profile, **base))
        controls.extend(dict(pin=pin, profile=profile, **CONTROL) for pin in builds)
    require(records['COMPLETE2472'] == done, 'wrong completion count/rate/pin')
    if not legacy:
        require(records['CONTROL2472'] == controls, 'positive or negative controls absent, repeated or failed')
    rows = records['OPEN2472']
    keys = [(r.get('profile', 'legacy'), r['pin'], r['chat'], r['how'], r['rep']) for r in rows]
    require(keys == all_expected, 'missing, repeated or misordered case (adjacent before/after order flips each repeat)')
    detail = {}
    for kind in ('HTTP2472', 'WS2472'):
        detail[kind] = collections.defaultdict(list)
        for part in records[kind]:
            pieces = detail[kind][part['key']]
            require(part['items'] and part['offset'] == len(pieces), f'{kind} detail chunks are missing or duplicated')
            pieces.extend(part['items'])
    groups = collections.defaultdict(list)
    all_rows = rows+records['DIAG2472']
    require(len({r['key'] for r in all_rows}) == len(all_rows), 'duplicate detail key')
    require(all(set(trace) <= {r['key'] for r in all_rows} for trace in detail.values()), 'detail key without corresponding opening')
    for r in all_rows:
        profile = r.get('profile', 'legacy')
        for kind, field in [('HTTP2472', 'requestCount'), ('WS2472', 'socketEventCount')]:
            require(len(detail[kind][r['key']]) == r[field], f'{kind} detail count mismatch for {r["key"]}')
        require(r['rate'] == rate and r['pin'] in pins, 'wrong row pin or CPU speed')
        if not legacy:
            hold = r.get('hold') or {'group': 'base', 'requestedMs': 0}
            expect_key = f'{r["pin"]}:{profile}:{rate}:{r["chat"]}:{r["how"]}:{r["rep"]}:{hold["group"]}:{hold["requestedMs"]}'
            require(r['key'] == expect_key and r['network'] == (method if profile == 'slow' else 'direct'), 'wrong row identity or network setting')
        a, b = r['readableMs'], r['trustedClickMs']
        require(0 < r['firstTextHitTestMs'] <= a <= b == r['bothMs'], f'milestones missing or unordered: {r["chat"]} {r["how"]}')
        for parts, elapsed in [(r['untilReadable'], a), (r['afterReadable'], b-a)]:
            require(all(v >= 0 for v in parts.values()) and abs(sum(parts.values())-elapsed) < .02, 'wall time not conserved')
        if r['how'] == 'sidebar':
            want = 'agent-row' if r['chat'] in CHATS[:2] else 'sidebar-search-result'
            require(r['sidebar'] == want, f'wrong warm selection mechanism: {r["chat"]}')
        if profile == 'slow':
            ws = [e for e in detail['WS2472'][r['key']] if e['path'] == '/api/v1/chat/ws']
            require((r['warmSockets'] or any(e.get('status') == 101 for e in ws)) and
                    {e.get('direction') for e in ws} >= {'in', 'out'}, 'slow case lacks active product WebSocket evidence')
        if 'hold' not in r:
            groups[(profile, r['pin'], r['chat'], r['how'])].append((a, b))
    print(f'CHECK2472 {mode} {len(rows)} exact opening rows, split and exit verified')
    for (profile, pin, chat, route), pair in sorted(groups.items()):
        a, b = zip(*pair)
        print(f'MEDIAN2472 {profile} {pin} {rate}x {chat} {route} N={len(pair)} readable={statistics.median(a):.0f}ms click={statistics.median(b):.0f}ms')


if __name__ == '__main__':
    try:
        path, mode, *args = sys.argv[1:]
        rate = 1
        if mode in {'legacy', 'matrix', 'pair'}:
            require(args and args[0] in {'1', '4'}, 'explicit CPU speed must be 1 or 4')
            rate, *args = int(args[0]), *args[1:]
        require(mode in {'legacy', 'matrix', 'pair', 'slow', 'smoke'} and
                len(args) == (2 if mode in {'pair', 'smoke'} else 1) and len(set(args)) == len(args) and
                all(re.fullmatch(r'[0-9a-f]{40}', pin) for pin in args),
                'usage: check.py LOG legacy|matrix RATE PIN | pair RATE OLD NEW | slow NEW | smoke OLD NEW')
        check(Path(path), mode, rate, args)
    except (OSError, ValueError, KeyError, TypeError) as exc:
        print(f'CHECK2472_FAILED {exc}', file=sys.stderr)
        sys.exit(1)
