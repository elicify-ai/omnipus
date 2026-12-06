"""Check saved RED receipts and report consistency; this does not run tests or audit them."""
from collections import Counter
from pathlib import Path
import re
import subprocess

root = Path('/workspace/scratch/l4-redirect-end')
out = root / '.reaim/out-2/attempt-2'
sha = '6818766383499bc3b3704df3daaf8c95ad9d3b50'
report = Path('/workspace/logs/chat-effort-lane/ho-tests/REPORT-l6-rename.md').read_text()
ledger = Path('/workspace/logs/chat-effort-lane/ho-tests/REAIM-ho3.md').read_text()
head = subprocess.run(['git', '-C', str(root), 'rev-parse', 'HEAD'], check=True, text=True, capture_output=True).stdout.strip()
assert head == sha
assert report.splitlines()[0] == f'Lane: Feature  Author model: glm-5.1 then gpt-6.1-sol  Checker model: (lead fills)  Commit: {sha}'
pretable = report.split('| Claim | Evidence | Certainty |', 1)[0].splitlines()
assert len(pretable) < 14, len(pretable)
assert report.splitlines()[-1].startswith('| **Self-check** |')
assert ledger.splitlines()[-1].startswith('| **Self-check** |')
assert 'OPEN' in report and 'Correction:' in report
print(f'Report format: {len(pretable)} lines before evidence table; required model/head header and final Self-check rows present')

for name, expected in [('M-L6', 1), ('restore-file', 0), ('restored-l6', 1), ('green-count3', 1), ('wider-count1', 1), ('vet', 0), ('heavy', 1)]:
    actual = int((out / (name + '.exit')).read_text().strip())
    assert actual == expected, (name, actual, expected)
    print(f'Saved result {name}: exit {actual} (recorded evidence, not a new test execution)')

renamed = 'TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped'
parent = 'TestStopRedirect2043_NoticeLinesMatchSpecTableL'
sub = parent + '/L-6:_a_second_Stop_before_the_instruction_started'
green = (out / 'green-count3.log').read_text()
assert len(re.findall(r'^--- PASS: ' + renamed + r' ', green, re.M)) == 3
assert len(re.findall(r'^--- FAIL: ' + parent + r' ', green, re.M)) == 3
assert len(re.findall(r'^=== RUN   ' + re.escape(sub) + r'$', green, re.M)) == 3
assert len(re.findall(r'^    --- FAIL: ' + re.escape(sub) + r' ', green, re.M)) == 3
assert green.count('exactly one line-message reaches the chat: {Channel:telegram.a ChatID:tg-chat-42 SessionID:main-session-ws-1+mia AgentID: WorkspaceID: Content:Your instruction was stopped.') == 3
print('Named receipts: renamed PASS x3; actual L-6 RUN x3 and FAIL x3 at the no-extra L-1 assertion')

wider = (out / 'wider-count1.log').read_text()
counts = Counter(re.findall(r'^--- (PASS|FAIL):', wider, re.M))
assert counts == {'PASS': 318, 'FAIL': 2}, counts
failed = re.findall(r'^--- FAIL: (\S+)', wider, re.M)
assert sorted(failed) == sorted(['TestRedirect1931_MainChatTypedInConnectorIsAnsweredThroughItsCapturedRequest', parent]), failed
print(f'Wider receipts: {dict(counts)}; exact two failing names match OPEN report')

restored = (out / 'restored-l6.log').read_text()
assert 'expected:' not in restored
assert 'Should be false' in restored
assert 'Content:Your instruction was stopped.' in restored
request_ids = re.findall(r'Processing message from .*Request ([a-f0-9-]+)', restored)
assert len(request_ids) == 1, request_ids
assert 'request_id=\x1b[0m' + request_ids[0] in restored
print(f'Clean failure: one admitted request {request_ids[0]} later withdrawn; exact L-6 comparison precedes failing no-extra assertion')
mutant = (out / 'M-L6.log').read_text()
assert 'expected: "Stopped. Your instruction was not run."' in mutant
assert 'actual  : "Stopped. Your instruction was run."' in mutant
assert 'table L: the line is sent as one message, byte-exact' in mutant
print('Mutant intended exact-text assertion observed; baseline still RED, so full mutation proof remains OPEN')

assert 'l6-r2-current: all 15280 tracked-file hashes match ' + sha in (root / '.reaim/l6-binding-diagnosed.log').read_text()
assert 'l6-r2-copy: all 15280 tracked-file hashes match ' + sha in (root / '.reaim/l6-binding-diagnosed.log').read_text()
assert (root / '.reaim/l6-trailers-diagnosed.log').read_text() == ''
assert 'Rename**, not delete/add' in ledger
assert '| L-6 | 6, Stop before the start | `Stopped. Your instruction was not run.` | n/a (nothing was captured or written) |' in ledger
print('Static consistency checks complete: reports correctly say OPEN; this exit code is not a product PASS or an independent CHECK')
