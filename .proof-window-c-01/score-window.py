"""Summarize measured trials; missing examples do not count as successes."""
import collections
import json
import statistics
import sys

ACTIONS = ('retry', 'close_open', 'reload', 'panel_reload', 'other_address', 'switch_back')
REFUSAL = 'Cannot capture a tab with an active stream.'


def event_sequence(row):
    page = row['capture_page']
    return [e for e in page.get('events', []) if e['tabId'] == page['tabId']]


def triggered(row):
    if not row['valid'] or not row['gate']['release_target_matched']:
        return False
    cursor = iter(event_sequence(row))
    return all(any(e['stage'] == marker for e in cursor) for marker in (
        'window_release_signal', 'window_gum_delay_elapsed', 'get_user_media_start'))


def genuinely_stuck(row):
    if not triggered(row) or row['picture_ms'] is not None:
        return False
    abort = False
    refusals = 0
    for e in event_sequence(row):
        if (e.get('api'), e.get('name'), e.get('message')) == (
            'getUserMedia', 'AbortError', 'Failed due to shutdown'):
            abort = True
        if abort and e.get('api') == 'getMediaStreamId' and e.get('message') == REFUSAL:
            refusals += 1
    return refusals >= 2


def ms(values):
    return {'min': min(values), 'median': statistics.median(values), 'max': max(values)} if values else None


def timing(rows):
    measured = [r for r in rows if triggered(r)]
    in_window = [r for r in measured if 3 <= r['commit_minus_gum_ms'] <= 5]
    return {'rows': len(rows), 'measured': len(measured), 'in_3_to_5ms': len(in_window),
            'stuck': sum(map(genuinely_stuck, measured)), 'stuck_in_3_to_5ms': sum(map(genuinely_stuck, in_window)),
            'commit_minus_gum_ms': ms([r['commit_minus_gum_ms'] for r in measured]),
            'actual_delay_ms': ms([e['holdMs'] for r in measured for e in event_sequence(r)
                                   if e['stage'] == 'window_gum_delay_elapsed' and 'holdMs' in e]),
            'picture_ms': ms([r['picture_ms'] for r in measured if r['picture_ms'] is not None])}


def main(log, phase):
    rows, recoveries = {}, {}
    ends, invalid = [], []
    errors = []
    with open(log, encoding='utf-8') as stream:
        for line in stream:
            marker, _, body = line.rstrip().partition(' ')
            if marker == 'CAUSE_WINDOW_END':
                ends.append(json.loads(body))
            elif marker in ('CAUSE_WINDOW_ROW', 'CAUSE_WINDOW_RECOVERY'):
                r = json.loads(body)
                data = rows if marker.endswith('_ROW') else recoveries
                if r['trial'] in data:
                    errors.append(f"duplicate {marker} trial {r['trial']}")
                data[r['trial']] = r
            elif marker in ('CAUSE_WINDOW_INVALID', 'CAUSE_WAYS_INVALID', 'CAUSE_WAYS_RESET'):
                invalid.append(json.loads(body))
    if len(ends) != 1 or ends[0]['phase'] != phase:
        errors.append('missing or wrong terminal measurement')
    else:
        accounted = set(rows) | {r['trial'] for r in invalid if 'trial' in r}
        if accounted != set(range(1, ends[0]['tries'] + 1)):
            errors.append('attempt rows do not account for terminal tries')
    totals = timing(list(rows.values()))
    by_delay = collections.defaultdict(list)
    for r in rows.values():
        by_delay[r['delay_ms']].append(r)
        if bool(r['poisoned']) != genuinely_stuck(r):
            errors.append(f"native signature disagrees at trial {r['trial']}")
        if r['action'] and r['trial'] not in recoveries:
            errors.append(f"assigned action missing a result at trial {r['trial']}")
    actions = {a: [] for a in ACTIONS}
    for i, r in recoveries.items():
        original = rows.get(i)
        if original is None or not genuinely_stuck(original) or original['action'] != r['action']:
            errors.append(f'recovery without a matching poisoned tab at trial {i}')
            continue
        if r['success'] != (r['picture_ms'] is not None) or (r['action'] == 'close_open' and r['success'] and not r['replacement_target']):
            errors.append(f'unqualified recovery picture at trial {i}')
            continue
        actions[r['action']].append(r)
    details = {a: {'tested': len(group), 'pictures': sum(r['success'] for r in group),
                   'picture_ms': ms([r['picture_ms'] for r in group if r['success']]),
                   'errors': dict(collections.Counter(e for r in group for e in r['errors']))}
               for a, group in actions.items()}
    covered = totals['stuck'] >= 5 if phase == 'proof' else all(len(group) == 12 for group in actions.values())
    if phase == 'proof' and recoveries:
        errors.append('proof unexpectedly contains recovery actions')
    verdict = 'INVALID' if errors else 'COVERED' if covered else 'SHORTFALL'
    print(json.dumps({'phase': phase, 'verdict': verdict, 'tries': ends[0]['tries'] if len(ends) == 1 else None,
                      'timing': totals, 'by_delay': {d: timing(g) for d, g in sorted(by_delay.items())},
                      'recovery': details, 'invalid': invalid, 'errors': errors}, separators=(',', ':')))
    return 3 if errors else 0 if covered else 2


if __name__ == '__main__':
    if len(sys.argv) != 3 or sys.argv[2] not in ('proof', 'recover'):
        raise SystemExit('usage: score-window.py RAW_LOG proof|recover')
    raise SystemExit(main(*sys.argv[1:]))
