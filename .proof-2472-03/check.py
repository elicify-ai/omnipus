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
                        'CONTROL2472', 'CACHE_CONTROL2472', 'NETWORK2472', 'NETWORK2472_SELECTED', 'NETWORK2472_UNAVAILABLE'}:
                records[kind].append(json.loads(blob))
    require(len(exits) == 1 and exits[0] in {'exit=0', 'EXIT 0'}, f'raw terminal exit absent, duplicated or nonzero: {exits}')
    return records, compiled, jobs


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


def verify_cache_control(rows):
    require(len(rows) == 1, 'cache instrument controls missing')
    row = rows[0]
    require(row['origin'] == {'immutable': [200], 'etag': [200, 304], 'no-store': [200, 200]}, 'cache control origin calls differ')
    require(all(v['wireStatus'] == 200 and not v['cache'] and v['bytes'] > 0 for v in row['cold'].values()), 'cache control cold visits missing wire HTTP 200')
    require(row['warm']['immutable'] == {'wireStatus': None, 'cache': True, 'bytes': 0}, 'cache control immutable visit was not served from cache')
    require(row['warm']['etag']['wireStatus'] == 304 and row['warm']['no-store']['wireStatus'] == 200, 'cache control did not distinguish 304 and 200')


def by_path(rows):
    return {r['path']: r for r in rows if r['type'] == 'Script' and r['path'].startswith('/assets/') and r.get('end') is not None}


def summarize_pair(cold, warm, cold_http, warm_http):
    before, after = by_path(cold_http), by_path(warm_http)
    same = set(before) & set(after)
    counts = collections.Counter()
    policies = collections.Counter()
    for key in same:
        a, b = before[key], after[key]
        counts['cold200'] += a['wireStatus'] == 200
        outcome = 'warm304' if b['wireStatus'] == 304 else 'warm200' if b['wireStatus'] == 200 else 'warmCache' if b['servedFromCache'] else 'warmUnknown'
        counts[outcome] += 1
        policies[(b['cachePolicy'] or {}).get('cache-control', '<none>')] += 1
    return dict(chat=cold['chat'], route=cold['how'], rep=cold['rep'], coldBothMs=cold['bothMs'], warmBothMs=warm['bothMs'],
                gainBothMs=round(cold['bothMs']-warm['bothMs'], 3), gainReadableMs=round(cold['readableMs']-warm['readableMs'], 3),
                matchingScripts=len(same), coldOnlyScripts=len(set(before)-same), warmOnlyScripts=len(set(after)-same),
                coldMatchingWireBytes=sum(before[k].get('wireBytes') or 0 for k in same),
                warmMatchingWireBytes=sum(after[k].get('wireBytes') or 0 for k in same), statuses=dict(counts), policies=dict(policies))


def check(file, mode, pin):
    records, compiled, jobs = receipt(file)
    require(compiled == [pin], f'compile pin differs from request: {compiled}')
    browsers = records['BROWSER2472']
    require(len(browsers) == 1 and browsers[0]['machine'] and browsers[0]['browser'], 'single-machine headed-browser marker missing')
    require(jobs == [[mode, '1', browsers[0]['machine'], pin]], 'single-machine job identity differs')
    require((browsers[0]['mode'], browsers[0]['rate'], browsers[0]['pins']) == (mode, 1, [pin]), 'browser profile or pin differs')
    fixtures = records['FIXTURE2472']
    require(len(fixtures)==1 and fixtures[0]['pin']==pin and fixtures[0]['data']=='L' and [r['Prefix'] for r in fixtures[0]['chats']]==CHATS, 'wrong fixture pin or chat set')
    method = verify_network(records)
    verify_cache_control(records['CACHE_CONTROL2472'])
    require(records['CONTROL2472'] == [dict(pin=pin, profile='cache', **CONTROL)], 'opening controls missing or invalid')
    reps = 1 if mode == 'cache-smoke' else 5
    cells = [(chat, how) for chat in CHATS[:2] for how in ('app','link')]
    cases = []
    for rep in range(1,reps+1):
        for j in range(len(cells)):
            chat, how = cells[(j+rep-1)%len(cells)]
            cases.extend([(rep,chat,how,'cold'),(rep,chat,how,'warm')])
    rows = records['OPEN2472']
    n = len(cases)
    require(records['COMPLETE2472'] == [dict(pins=[pin],mode=mode,profile='cache',rate=1,completed=n,errors=0,expected=n)], 'wrong completion count/rate/pin')
    require([(r['rep'],r['chat'],r['how'],r['cacheState']) for r in rows] == cases, 'missing, repeated or misordered cold/warm opening')

    detail = {}
    for kind in ('HTTP2472','WS2472'):
        detail[kind] = collections.defaultdict(list)
        for part in records[kind]:
            pieces = detail[kind][part['key']]
            require(part['items'] and part['offset']==len(pieces), f'{kind} detail chunks are missing or duplicated')
            pieces.extend(part['items'])
    keys = {r['key'] for r in rows}
    require(len(keys)==n and all(set(trace)<=keys for trace in detail.values()), 'duplicate row key or orphan detail key')
    for r in rows:
        key = r['key']
        cold_app = r['cacheState']=='cold' and r['how']=='app'
        require(key == f'{pin}:cache:1:{r["chat"]}:{r["how"]}:{r["rep"]}:{r["cacheState"]}' and
                (r['pin'],r['profile'],r['rate'],r['network']) == (pin,'cache',1,method), 'wrong case identifier or link/CPU profile')
        require(r['cacheCleared'] == cold_app and r['navigation']['type'] == ('reload' if cold_app else 'navigate'), 'cache clear or fresh document behavior differs')
        a, b = r['readableMs'], r['trustedClickMs']
        require(0 < r['firstTextHitTestMs'] <= a <= b == r['bothMs'], 'milestones missing or unordered')
        for parts, elapsed in [(r['untilReadable'],a),(r['afterReadable'],b-a)]:
            require(all(v >= 0 for v in parts.values()) and abs(sum(parts.values())-elapsed) < .02, 'wall time not conserved')
        h,w = detail['HTTP2472'][key],detail['WS2472'][key]
        require(len(h)==r['requestCount'] and len(w)==r['socketEventCount'], 'incomplete per-opening trace')
        chat_socket = [e for e in w if e['path']=='/api/v1/chat/ws']
        require(any(e.get('status')==101 for e in chat_socket) and {e.get('direction') for e in chat_socket}>={'in','out'}, 'fresh visit lacks active product WebSocket')
        assets = by_path(h)
        require(assets and all({'wireStatus','cachePolicy','servedFromCache'}<=e.keys() and isinstance(e.get('wireBytes'), (float,int)) for e in assets.values()), 'missing script cache headers or network-status/byte fields')
        if r['cacheState']=='cold':
            require(any(e['wireStatus']==200 and e['wireBytes']>0 for e in assets.values()), 'cold visit has no measured network HTTP 200 script')
    print(f'CHECK2472 {mode} {n} exact openings in {n//2} cold/warm pairs; lookup, link, cache controls and exit verified')
    groups = collections.defaultdict(list)
    for i, (cold, warm) in enumerate(zip(rows[::2],rows[1::2]),1):
        require(cold['contextSerial']==warm['contextSerial']==i and 0<cold['documentOrigin']<warm['documentOrigin'], 'cold/warm visits did not share one context and distinct fresh documents')
        result=summarize_pair(cold,warm,detail['HTTP2472'][cold['key']],detail['HTTP2472'][warm['key']])
        require(result['matchingScripts']>0,'cold/warm visits have no completed script URLs in common')
        groups[(cold['chat'],cold['how'])].append(result)
        print('CACHE_PAIR2472 '+json.dumps(result,separators=(',',':')))
    for (chat,how), pairs in sorted(groups.items()):
        cols=('coldBothMs','warmBothMs','gainBothMs','gainReadableMs','coldMatchingWireBytes','warmMatchingWireBytes')
        data={c:round(statistics.median(r[c] for r in pairs),2) for c in cols}
        print('CACHE_MEDIAN2472 '+json.dumps(dict(chat=chat,how=how,pairs=len(pairs),**data),separators=(',',':')))


if __name__ == '__main__':
    try:
        path, mode, pin = sys.argv[1:]
        require(mode in {'cache','cache-smoke'} and re.fullmatch(r'[0-9a-f]{40}',pin), 'usage: check.py LOG cache|cache-smoke PIN')
        check(Path(path),mode,pin)
    except (OSError,ValueError,KeyError,TypeError) as exc:
        print(f'CHECK2472_FAILED {exc}',file=sys.stderr)
        sys.exit(1)
