from collections import Counter
from pathlib import Path
import re
import sys

out = Path(sys.argv[1])
names = [
    'TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt',
    'TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble',
    'TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive',
]
known = {
    'TestRedirect1931_MainChatTypedInConnectorIsAnsweredThroughItsCapturedRequest',
    'TestStopRedirect2043_NoticeLinesMatchSpecTableL',
}
issues = []

def check(condition, message):
    if not condition:
        issues.append(message)

def read(stage):
    rc = int((out / (stage + '.exit')).read_text().strip())
    raw = (out / (stage + '.log')).read_text()
    text = re.sub(r'\x1b\[[0-9;]*m', '', raw)
    results = re.findall(r'^--- (PASS|FAIL|SKIP): (\S+) \(', text, re.M)
    runs = re.findall(r'^=== RUN\s+(\S+)$', text, re.M)
    print(f'{stage}: raw exit={rc}; top-level results={dict(Counter(status for status, _ in results))}')
    return rc, text, results, runs

# Old product first: every original assertion must reach the new ending,
# which must reject Done in favor of the plain-Stop control's Failed.
rc, text, results, runs = read('old-red-count1')
check(rc == 1, 'old product did not return the expected Go-test exit 1')
check(Counter(results) == Counter(('FAIL', n) for n in names), 'old product did not fail exactly the three re-aimed tests')
check(Counter(runs) == Counter(names), 'old product did not collect exactly the three named tests')
for name in names:
    start = text.find('=== RUN   ' + name + '\n')
    end = text.find('--- FAIL: ' + name + ' (', start)
    block = text[start:end] if start >= 0 and end >= 0 else ''
    check('same status as the plain-Stop control' in block, 'old red was not at the re-aimed ending: ' + name)
    check('expected: "failed"' in block and 'actual  : "done"' in block, 'old red lacked expected Failed/actual Done: ' + name)
    for i, line in enumerate(text.splitlines(), 1):
        if line.startswith('--- FAIL: ' + name + ' ('):
            print(f'OLD RED {name}: old-red-count1.log:{i}: {line}')

rc, text, results, runs = read('green-count3')
check(rc == 0, 'green-count3 did not exit 0')
check(Counter(results) == Counter({('PASS', n): 3 for n in names}), 'green-count3 did not pass each named test exactly three times')
check(Counter(runs) == Counter({n: 3 for n in names}), 'green-count3 did not collect each named test exactly three times')
for i, line in enumerate(text.splitlines(), 1):
    if line.startswith('--- PASS: '):
        print(f'GREEN green-count3.log:{i}: {line}')

rc, text, results, runs = read('wider-count1')
fails = [n for status, n in results if status == 'FAIL']
check(rc == 1, 'wider test result differed from the expected raw exit 1')
check(len(fails) == 2 and set(fails) == known, 'wider unexpected failure set: ' + repr(fails))
for name in names:
    check(results.count(('PASS', name)) == 1, 're-aimed test not green in wider run: ' + name)
check(len(results) > 3, 'wider pattern did not exercise wider tests')
for i, line in enumerate(text.splitlines(), 1):
    if line.startswith('--- FAIL: '):
        print(f'WIDER OPEN wider-count1.log:{i}: {line}')

vet_rc = int((out / 'vet.exit').read_text().strip())
print(f'vet: raw exit={vet_rc}')
check(vet_rc == 0, 'vet did not exit 0')
for issue in issues:
    print('PROOF MISMATCH: ' + issue)
print('Receipt shape matches the requested proof; wider remains RED (two OPEN failures), not a product PASS.' if not issues else 'Receipt shape mismatch; investigate without changing test expectations.')
raise SystemExit(1 if issues else 0)
