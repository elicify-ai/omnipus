from pathlib import Path
import re
import subprocess

root = Path('/workspace/scratch/l4-redirect-end')
base = '099995d80561a659a8a3aa4a4d2aba4a144523b1'
ho3 = 'pkg/agent/ho3_task_redirect_red_test.go'
table = 'pkg/agent/stop_redirect_table_l_lines_test.go'
old_name = 'TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive'
new_name = 'TestHO3_ScheduledRunRedirectKeepsTaskAndGoalActiveWhileAnsweringThenEndsAsStopped'

def old(rel):
    return subprocess.run(['git', '-C', str(root), 'show', base + ':' + rel], check=True, text=True, capture_output=True).stdout

old_ho3, new_ho3 = old(ho3), (root / ho3).read_text()
assert old_ho3.count('func ' + old_name + '(') == 1
assert new_ho3 == old_ho3.replace('func ' + old_name + '(', 'func ' + new_name + '(', 1), 'HO-3 changed beyond the authorized rename'
print('RENAME ONLY: old -> new; entire test body and all other HO-3 content byte-identical')

old_table, new_table = old(table), (root / table).read_text()
start = 'import ('
case = '\tt.Run("L-6: a second Stop before the instruction started", func(t *testing.T) {'
assert old_table[old_table.index(start):old_table.index(case)] == new_table[new_table.index(start):new_table.index(case)], 'Table-L imports, constants, helper or other subtests changed'
assert re.findall(r'\bt\.Run\("([^"]+)"', old_table) == re.findall(r'\bt\.Run\("([^"]+)"', new_table), 'Table-L subtest discovery names changed'
assert 'lineL6  = "Stopped. Your instruction was not run."' in old_table
assert 'lineL6  = "Stopped. Your instruction was not run."' in new_table
assert 'stopRedirectTableLNotice(t, f, m.ID, lineL6)' in new_table[new_table.index(case):]
assert 'BLOCKED:' not in new_table[new_table.index(case):]
print('TABLE-L SCOPE: same four subtest names, helper/constants/other subtests unchanged; L-6 placeholder now uses existing exact-line helper')
changed = subprocess.run(['git', '-C', str(root), 'diff', '--name-only', base, '--'], check=True, text=True, capture_output=True).stdout.splitlines()
assert sorted(changed) == sorted([ho3, table]), changed
print('SCOPE OK: exactly two test files; no production changes')
