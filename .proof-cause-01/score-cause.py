"""Score current-arm openings and exact Chrome registry failures, without hiding invalid rows."""
from collections import Counter, defaultdict
import json
from pathlib import Path
import statistics
import sys

root = Path(sys.argv[1])
mode = sys.argv[2]
assert mode in ('final', 'interim')
data = defaultdict(list)
recovery = defaultdict(list)
block_errors = []
for exitpath in sorted(root.glob('block-*.exit')):
    n = 0
    for line in exitpath.with_suffix('.log').read_text(errors='replace').splitlines():
        if line.startswith('CAUSE_ROW '):
            row = json.loads(line[10:])
            n += 1
            assert row['repeat'] == n and str(row['block']) == exitpath.stem.split('-')[1]
            data[row['arm']].append(row)
        elif line.startswith('CAUSE_RECOVERY '):
            row = json.loads(line[15:])
            recovery[row['action']].append(row)
    code = int(exitpath.read_text())
    if n == 0 or code != 0:
        block_errors.append([exitpath.stem, code, n])


def timing(seq):
    if not seq:
        return None
    ordered = sorted(seq)
    return {'min': ordered[0], 'median': statistics.median(seq), 'p95_nearest_rank': ordered[(95*len(seq)+99)//100-1], 'max': ordered[-1]}


def digest(rows):
    status = Counter(row['status'] for row in rows)
    successes = [r for r in rows if r['status'] == 'ok']
    nav_start, nav_commit, abort_then_success, registry = [], [], 0, Counter()
    error_messages = Counter()
    for r in rows:
        tab = r['capture_page']['tabId']
        events = [e for e in r['capture_page'].get('events') or [] if e['tabId'] == tab]
        start = next((e['t'] for e in events if e['stage'] == 'get_user_media_start'), None)
        begin = next((e['t'] for e in events if e['stage'] == 'main_navigation_start' and not e.get('blank')), None)
        commit = next((e['t'] for e in events if e['stage'] == 'main_navigation_commit' and not e.get('blank')), None)
        if start is not None and begin is not None:
            nav_start.append(begin-start)
        if start is not None and commit is not None:
            nav_commit.append(commit-start)
        abort = next((e for e in events if e.get('name') == 'AbortError' and e.get('message') == 'Failed due to shutdown'), None)
        if abort and r['status'] == 'ok' and any(e['ticket'] == abort['ticket']+1 and e['stage'] == 'media_stream_received' for e in events):
            abort_then_success += 1
        for e in events:
            if e['stage'] == 'capture_api_error':
                error_messages[(e.get('api',''), e.get('name',''), e.get('message',''))] += 1
            if e['stage'] == 'registry_after_error':
                active = next((entry['status'] for entry in e.get('rows', []) if entry['tabId'] == tab), 'not_listed')
                registry[(e.get('api',''),active)] += 1
    return {'total': len(rows), 'status': dict(status), 'picture_ms': timing([r['picture_ms'] for r in successes]),
            'picture_below_700': sum(r['picture_ms'] < 700 for r in successes), 'abort_then_second_acquisition_ok': abort_then_success,
            'nav_start_minus_acquire_ms': timing(nav_start), 'nav_commit_minus_acquire_ms': timing(nav_commit),
            'nav_start_offsets_N': len(nav_start), 'nav_commit_offsets_N': len(nav_commit),
            'nav_started_within_200ms_of_acquire': sum(abs(v) <= 200 for v in nav_start),
            'error_messages': [[*key, n] for key, n in error_messages.most_common()],
            'registry': [[*key, n] for key, n in registry.most_common()]}

summary = {}
for arm, rows in sorted(data.items()):
    paired = [r for r in rows if int(r['block']) > 9]
    summary[arm] = {'all': digest(rows), 'alternating': digest(paired),
                    'first_open': digest([r for r in paired if r['repeat'] == 1]),
                    'warm_opens': digest([r for r in paired if r['repeat'] > 1]),
                    'alternating_by_mode': {m: digest([r for r in paired if r['mode'] == m]) for m in sorted(set(r['mode'] for r in paired))}}
recoveries = {k: {'n': len(v), 'ok': sum(r['success'] for r in v), 'success_ms': timing([r['elapsed_ms'] for r in v if r['success']])} for k,v in sorted(recovery.items())}
coverage = all(sum(int(r['block']) > 9 and r['status'] != 'observer_incomplete' for r in data[arm]) >= 150 for arm in ('base','commit','retry500'))
recovery_covered = sum(v['n'] for v in recoveries.values()) >= 15 and all(a in recovery for a in ('retry','close_open','reload'))
print(json.dumps({'coverage_150_each': coverage, 'recovery_coverage': recovery_covered,
                  'arms': summary, 'recovery': recoveries, 'block_errors': block_errors}, indent=2))
if mode == 'final' and (not coverage or not recovery_covered or block_errors):
    sys.exit(2)
