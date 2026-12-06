from collections import Counter
from pathlib import Path
import re
import sys

out = Path(sys.argv[1])
renamed = 'TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped'
parent = 'TestStopRedirect2043_NoticeLinesMatchSpecTableL'
l6 = parent + '/L-6:_a_second_Stop_before_the_instruction_started'
known = 'TestRedirect1931_MainChatTypedInConnectorIsAnsweredThroughItsCapturedRequest'
issues = []

def check(condition, message):
    if not condition:
        issues.append(message)

def read(stage):
    rc = int((out / (stage + '.exit')).read_text().strip())
    text = re.sub(r'\x1b\[[0-9;]*m', '', (out / (stage + '.log')).read_text())
    top = re.findall(r'^--- (PASS|FAIL|SKIP): (\S+) \(', text, re.M)
    all_results = re.findall(r'^ *--- (PASS|FAIL|SKIP): (\S+) \(', text, re.M)
    runs = re.findall(r'^=== RUN\s+(\S+)$', text, re.M)
    print(f'{stage}: raw exit={rc}; top-level={dict(Counter(status for status, _ in top))}; L-6 RUN count={runs.count(l6)}')
    return rc, text, top, all_results, runs

rc, text, top, results, runs = read('M-L6')
check(rc == 1, 'M-L6 must return raw Go-test exit 1')
check(Counter(top) == Counter([('FAIL', parent)]), 'M-L6 failed outside the specified parent')
check(Counter(runs) == Counter([parent, l6]), 'M-L6 did not collect exactly the L-6 subtest')
check(results.count(('FAIL', l6)) == 1, 'M-L6 did not fail the L-6 subtest')
check('table L: the line is sent as one message, byte-exact' in text, 'M-L6 failed before the exact notice assertion')
check('expected: "Stopped. Your instruction was not run."' in text, 'M-L6 expected line is not the independent spec literal')
check('actual  : "Stopped. Your instruction was run."' in text, 'M-L6 did not expose the altered product text')
for i, line in enumerate(text.splitlines(), 1):
    if '--- FAIL:' in line or 'Messages:' in line:
        print(f'MUTANT RED M-L6.log:{i}: {line}')

restored = int((out / 'restore-file.exit').read_text().strip())
check(restored == 0, 'Product text was not restored byte-identically')
print(f'Product restore cmp exit={restored}')
rc, text, top, results, runs = read('restored-l6')
check(rc == 0, 'Restored L-6 must return raw exit 0')
check(Counter(runs) == Counter([parent, l6]), 'Restored L-6 collection mismatch')
check(Counter(results) == Counter([('PASS', parent), ('PASS', l6)]), 'Restored L-6 not green')

rc, text, top, results, runs = read('green-count3')
check(rc == 0, 'green-count3 must return raw exit 0')
check(Counter(top) == Counter({('PASS', renamed): 3, ('PASS', parent): 3}), 'Named tests did not each pass all three executions')
check(runs.count(l6) == 3, 'L-6 did not actually RUN in all three repetitions')
check(results.count(('PASS', l6)) == 3, 'L-6 did not PASS all three repetitions')
check(not any(status != 'PASS' for status, _ in results), 'green-count3 has a failure or skip')
for i, line in enumerate(text.splitlines(), 1):
    if line.startswith('--- PASS: ') or line.startswith('=== RUN   ' + l6) or ('--- PASS: ' + l6) in line:
        print(f'GREEN green-count3.log:{i}: {line}')

rc, text, top, results, runs = read('wider-count1')
fails = [name for status, name in top if status == 'FAIL']
check(rc == 1, 'Wider must retain the known 1931 raw failure exit 1')
check(fails == [known], 'Wider has an unexpected failure set: ' + repr(fails))
check(top.count(('PASS', renamed)) == 1 and top.count(('PASS', parent)) == 1, 'Renamed/table-L tests not green in wider run')
check(results.count(('PASS', l6)) == 1, 'L-6 not green in wider run')
check(len(top) > 2, 'Wider pattern collected too few tests')
for i, line in enumerate(text.splitlines(), 1):
    if line.startswith('--- FAIL: '):
        print(f'WIDER OPEN wider-count1.log:{i}: {line}')

vet_rc = int((out / 'vet.exit').read_text().strip())
check(vet_rc == 0, 'vet must exit 0')
print(f'vet raw exit={vet_rc}')
for message in issues:
    print('PROOF MISMATCH: ' + message)
print('Receipt shape matches requested proof; wider remains RED, not a feature PASS.' if not issues else 'Receipt mismatch: investigate without weakening the spec oracle.')
raise SystemExit(1 if issues else 0)
