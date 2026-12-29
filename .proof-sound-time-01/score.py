"""Count case-level verdicts and validate the captured measurements."""
from collections import Counter
from pathlib import Path
import math
import re
import statistics
import sys

TEST = 'TestLiveViewChromeSoundChangesWithPicture'
CASES = ('switch', 'new_tab')
FIELDS = ('OldLastWindowEndMs', 'OldUntilMs', 'NewFirstWindowStartMs', 'NewFromMs', 'OldAfterNew', 'NewBeforePicture')
LIMIT = 70
RUN = re.compile(r'^=== RUN\s+' + TEST + r'(?:/(switch|new_tab))?$')
STATUS = re.compile(r'^\s*--- (PASS|FAIL|SKIP): ' + TEST + r'(?:/(switch|new_tab))? \(')
OLD_FAILURE = re.compile(r'T9: old tab tone lasted ([\d.]+) ms after the tab picture changed, limit 70 ms')


def assess(log, repetitions, plant, process_exit):
    groups, current, bad = [], None, []
    for line in log.read_text().splitlines():
        run = RUN.fullmatch(line)
        status = STATUS.match(line)
        if run:
            if run[1] is None:
                current = None
                groups.append({'cases': {}})
            elif not groups or run[1] in groups[-1]['cases']:
                bad.append('orphan or duplicate case start')
            else:
                current = run[1]
                groups[-1]['cases'][current] = {'traces': [], 'old_errors': [], 'other_errors': [], 'plant_admits': 0}
        if status:
            if not groups:
                bad.append('orphan test result')
                continue
            entry = groups[-1] if status[2] is None else groups[-1]['cases'].get(status[2])
            if entry is None or 'status' in entry:
                bad.append('orphan or duplicate test result')
            else:
                entry['status'] = status[1]
        if current and groups and current in groups[-1]['cases']:
            case = groups[-1]['cases'][current]
            if 'T9 audio / picture trace: ' in line:
                kv = dict(re.findall(r'(\w+):([^\s}]+)', line.split('T9 audio / picture trace: ', 1)[1]))
                try:
                    trace = {key: float(kv[key]) for key in FIELDS}
                    if not all(math.isfinite(value) and value >= 0 for value in trace.values()):
                        raise ValueError('invalid timing/count')
                except (ValueError, KeyError) as err:
                    bad.append(f'invalid trace in {current}: {err}')
                else:
                    case['traces'].append(trace)
            if line.startswith('SOUND_PLANT old audio admitted '):
                case['plant_admits'] += 1
            error = OLD_FAILURE.search(line)
            if error:
                case['old_errors'].append(float(error[1]))
            if re.search(r'Error Trace:|Error:|T9: new tab tone started|S9c(?: instrument)?:', line):
                case['other_errors'].append(line.strip())
    verdicts = Counter(g.get('status', 'MISSING') for g in groups)
    expected_parent = 'FAIL' if plant else 'PASS'
    print(f'parent lines={dict(verdicts)} expected={repetitions}x{expected_parent} process_exit={process_exit}')
    if len(groups) != repetitions or verdicts != Counter({expected_parent: repetitions}):
        bad.append('wrong number of parent verdicts or nonmatching PASS/FAIL/SKIP')
    if process_exit != (1 if plant else 0):
        bad.append('go test exit disagrees with the expected outcome')
    readings, witnessed = {k: [] for k in CASES}, 0
    for i, group in enumerate(groups, 1):
        saw_plant = False
        for name in CASES:
            case = group['cases'].get(name)
            if not case or case.get('status') not in ('PASS', 'FAIL') or len(case['traces']) != 1:
                bad.append(f'run {i} / {name}: missing result or unique timing trace')
                continue
            trace, = case['traces']
            readings[name].append(trace)
            result = case['status']
            old = trace['OldUntilMs']
            if not plant:
                if result != 'PASS' or old > LIMIT or (name == 'switch' and trace['NewFromMs'] > LIMIT):
                    bad.append(f'run {i} / {name}: not a clean timing pass')
                continue
            if result == 'FAIL':
                matching_error = any(abs(old - x) <= 0.000001 for x in case['old_errors'])
                if not matching_error or case['other_errors']:
                    bad.append(f'run {i} / {name}: failure not isolated to old-tone time')
                elif old < plant:
                    bad.append(f'run {i} / {name}: old tone {old:g} ms below planted target {plant} ms')
                elif case['plant_admits'] == 0:
                    bad.append(f'run {i} / {name}: no old packet matched the relay plant in this case')
                else:
                    saw_plant = True
        witnessed += saw_plant
        if plant and not saw_plant:
            bad.append(f'run {i}: OPEN, no old-tone time failure at or above {plant} ms')
    print('case    measure                  n  median_ms  largest_ms  above_70  old_zero_rule')
    for name in CASES:
        rows = readings[name]
        case_verdicts = Counter(g['cases'].get(name, {}).get('status', 'MISSING') for g in groups)
        old_rule = sum(x['OldAfterNew'] > 0 or (name == 'switch' and x['NewBeforePicture'] > 0) for x in rows)
        print(f'{name} verdicts={dict(case_verdicts)} old_zero_rule_would_fail={old_rule}/{len(rows)}')
        if not rows:
            continue
        for field in FIELDS[:4]:
            values = [x[field] for x in rows]
            predecessor = (-1 if field == 'NewFromMs' and name != 'switch' else
                           sum(row['NewBeforePicture' if field == 'NewFromMs' else 'OldAfterNew'] > 0 for row in rows))
            previous = str(predecessor) if field in ('OldUntilMs', 'NewFromMs') and predecessor >= 0 else '-'
            print(f'{name:7} {field:24} {len(values):2} {statistics.median(values):10g} {max(values):11g} '
                  f'{sum(x > LIMIT for x in values):9} {previous:>14}')
    if plant:
        admitted = sum('SOUND_PLANT old audio admitted ' in line for line in log.read_text().splitlines())
        print(f'plant target {plant} ms: measured qualifying failures={witnessed}/{repetitions}; relay admitted old packets after relay picture={admitted}')
        if admitted == 0:
            bad.append('OPEN, no old packet reached the plant after the relay sent the new picture')
    for reason in bad:
        print(f'UNVERIFIED {reason}')
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(assess(Path(sys.argv[1]), *(int(x) for x in sys.argv[2:])))
