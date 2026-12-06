from pathlib import Path
import subprocess

root = Path('/workspace/scratch/l4-redirect-end')
rel = 'pkg/agent/ho3_task_redirect_red_test.go'
base = subprocess.run(['git', '-C', str(root), 'show', '904581b6b13afdf347085065c530fcff4d92656d:' + rel], check=True, capture_output=True, text=True).stdout
current = (root / rel).read_text()
names = [
    'TestHO3_RedirectOfATaskChatRunsTheInstructionAsTheRevivedRunsFirstPrompt',
    'TestHO3_TaskChatRedirectShowsTheSavedInstructionLiveAsThePersonsBubble',
    'TestHO3_ScheduledRunRedirectKeepsTheTaskInProgressWithItsGoalActive',
]

def body(text, name):
    start = text.index('func ' + name + '(')
    end = text.index('\n}\n', start) + len('\n}\n')
    return text[start:end]

for name in names:
    old = body(base, name)
    new = body(current, name)
    old_prefix = old[:old.index('\t// Fixture guard: the continuation finishes cleanly')]
    new_prefix = new[:new.index('\t// Q1 A:')]
    new_prefix = new_prefix.replace('\tcontrol := ho3PlainStopEndingControl(t)\n', '', 1)
    if name == names[2]:
        new_prefix = new_prefix.replace('\tworker := newHO3Worker().holdContinuationFrom(2) // original assertions observe the answering turn still running\n\tdefer worker.letContinueRun()\n', '\tworker := newHO3Worker()\n', 1)
        new_prefix = new_prefix.replace('\tworker.letContinueRun() // only the ending step may finish the answering turn\n', '', 1)
    assert old_prefix == new_prefix, f'Non-ending statements changed: {name}'
    print(f'PRESERVED byte-identical pre-ending statements/assertions: {name}')

# Protect all pre-existing helpers and the other three tests in this file.
helper_start = base.index('// T1 — HO-3, task chat:')
assert current.startswith(base[:helper_start]), 'Existing provider/fixture helper changed'
other_start = base.index('// T7 — GUARD')
assert current[current.index('// T7 — GUARD'):] == base[other_start:], 'Other HO-3 tests changed'
assert set(__import__('re').findall(r'^func (Test\w+)\(', base, flags=__import__('re').M)) == set(__import__('re').findall(r'^func (Test\w+)\(', current, flags=__import__('re').M)), 'Test discovery names changed'
changed = subprocess.run(['git', '-C', str(root), 'diff', '--name-only', '904581b6b13afdf347085065c530fcff4d92656d', '--'], check=True, capture_output=True, text=True).stdout.splitlines()
assert changed == [rel], f'Unexpected tracked changes: {changed}'
print('SCOPE OK: one test file, same six discovered tests, existing helpers and other tests byte-identical')
