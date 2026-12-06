"""Static scope preservation check only; not a Go test or independent AUDIT."""
from pathlib import Path
import re
import subprocess

ROOT = Path('/workspace/scratch/l4-redirect-end')
BASE = '6818766383499bc3b3704df3daaf8c95ad9d3b50'
HO = 'pkg/agent/ho3_task_redirect_red_test.go'
TABLE = 'pkg/agent/stop_redirect_table_l_lines_test.go'
NAMES = [
    'TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt',
    'TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble',
    'TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped',
]

def git(*args):
    return subprocess.run(['git', '-C', str(ROOT), *args], check=True, capture_output=True, text=True).stdout

def replace_once(text, old, new):
    assert text.count(old) == 1, (old, text.count(old))
    return text.replace(old, new, 1)

old_ho = git('show', BASE + ':' + HO)
new_ho = (ROOT / HO).read_text()
expected = replace_once(old_ho,
    'judge *b6ScriptedJudge) {\n\tt.Helper()\n\trequire.Eventually',
    'judge *b6ScriptedJudge, roundBefore int) {\n\tt.Helper()\n\trequire.Eventually')
expected = replace_once(expected,
    '\trequire.Zero(t, judge.callCount(), "CA ruling Q1 A: no Judge round after the answering turn")',
    '\t// Inner goal tries have their own counter; unchanged AttemptCount alone\n'
    '\t// cannot catch spendInnerTry. The baseline precedes the run and redirect.\n'
    '\trequire.Equal(t, roundBefore, taskGoalRecordOf(t, tk.ID).Round,\n'
    '\t\t"CA ruling Q1 A: no try used — the goal\'s Round is unchanged after the answering turn")\n'
    '\trequire.Zero(t, judge.callCount(), "CA ruling Q1 A: no Judge round after the answering turn")')
for name in NAMES:
    begin = expected.index('func ' + name + '(')
    next_func = expected.find('\nfunc ', begin + 1)
    end = next_func if next_func >= 0 else len(expected)
    segment = expected[begin:end]
    updated = replace_once(segment,
        '\ttk := newRunLoopTask(t, al, nil)\n',
        '\ttk := newRunLoopTask(t, al, nil)\n'
        '\troundBefore := taskGoalRecordOf(t, tk.ID).Round // snapshot before the run or redirect can spend a try\n')
    updated = replace_once(updated,
        '\tho3RequirePlainStopEnding(t, al, tk, control, judge)',
        '\tho3RequirePlainStopEnding(t, al, tk, control, judge, roundBefore)')
    expected = expected[:begin] + updated + expected[end:]
assert expected == new_ho, 'HO3 edits beyond added Round assertion and three pre-run baselines/calls'
print('HO3 SCOPE: all pre-existing assertions retained; exactly three pre-execution Round snapshots and ending-helper calls; all other content byte-identical')

old_table = git('show', BASE + ':' + TABLE)
new_table = (ROOT / TABLE).read_text()
helper_marker = '// stopRedirectTableLNotice requires'
test_marker = 'func TestStopRedirect2043_NoticeLinesMatchSpecTableL('
assert old_table[:old_table.index(helper_marker)] == new_table[:new_table.index(helper_marker)]
old_tests = old_table[old_table.index(test_marker):]
new_tests = new_table[new_table.index(test_marker):]
old_call = '\t\tr3AwaitRedirectOutcome(t, errCh)\n\n\t\t// Oracle: spec 00a3b7086, table L row L-6 (not the product constant).\n\t\tstopRedirectTableLNotice(t, f, m.ID, lineL6)'
new_call = '\t\tr3AwaitRedirectOutcome(t, errCh)\n\t\tawait1931Requests(t, f.al) // join both instructions\' notice publishers before counting extras\n\n\t\t// Independent oracles: FR-033 owes L-1 for the started instruction;\n\t\t// FR-036/table L owes L-6 for the waiting one. CA 10:20Z: one each.\n\t\tstopRedirectTableLNotice(t, f, m.ID, lineL1, lineL6)'
assert replace_once(old_tests, old_call, new_call) == new_tests, 'Other table-L cases or L6 assertions changed'
helper = new_table[new_table.index(helper_marker):new_table.index(test_marker)]
for assertion in ['want ...string', 'for range want', 'require.ElementsMatch(t, want, gotLines,', 'require.Equal(t, [3]string{connInst, chat1931, mID}', 'require.False(t, more,', '10*time.Second, 20*time.Millisecond']:
    assert assertion in helper, assertion
assert re.findall(r'func (Test\w+)\(', old_ho) == re.findall(r'func (Test\w+)\(', new_ho)
assert re.findall(r't.Run\("([^"]+)"', old_table) == re.findall(r't.Run\("([^"]+)"', new_table)
print('TABLE-L SCOPE: all four case names and exact constants retained; other three case bodies byte-identical; exact multiset, route and no-extra assertions present')
changed = git('diff', '--name-only', BASE, '--').splitlines()
assert sorted(changed) == sorted([HO, TABLE]), changed
subprocess.run(['git', '-C', str(ROOT), 'diff', '--check', BASE, '--'], check=True)
for rel in [HO, TABLE]:
    lines = len((ROOT / rel).read_text().splitlines())
    assert lines < 3000, (rel, lines)
    print(f'{rel}: {lines} lines, below file ceiling')
print('SCOPE OK: exactly two tests, no production changes; static preservation only, runtime results remain OPEN')
