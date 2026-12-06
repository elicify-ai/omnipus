"""Preparation only: static checks and refusal/receipt instruments, never a Go test/build."""
import ast
import difflib
import json
from pathlib import Path
import runpy
import subprocess

ROOT = Path('/workspace/scratch/l4-redirect-end')
P = ROOT / '.reaim'
SHA = '7788c035b702de29d1e24d23ed5ae65ce1449c22'
head = subprocess.run(['git', '-C', str(ROOT), 'rev-parse', 'HEAD'], check=True, text=True, capture_output=True).stdout.strip()
assert head == SHA
subprocess.run(['git', '-C', str(ROOT), 'diff', '--exit-code', 'HEAD', '--', 'pkg/agent'], check=True)
assert not (P / 'out-3').exists(), 'Runner output already exists: preparation must not launch/reuse it'
assert (P / 'l4-r7-commit-trailers.log').read_text() == ''
identity = (P / 'l4-r7-commit-identity.log').read_text()
assert identity.count('Daniel Piatkowski <10800669+daniel-piatkowski-ai@users.noreply.github.com>') == 2
assert 'dist/' in (ROOT / '.heavyignore').read_text().splitlines()
assert 'node_modules/' in (ROOT / '.heavyignore').read_text().splitlines()
run = (P / 'l4-r7-run.sh').read_text().splitlines()
assert run[0] == '# ' + SHA
assert run[1] == 'if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi'
assert run[2] == "trap 'if [ \"$HEAVY_SLOT\" = remote ]; then rm -rf node_modules dist; fi' EXIT"
assert '[ -w /data/tmp ] && echo W' in '\n'.join(run)
assert '  export TMPDIR=/data/tmp' in run and '  export TMPDIR=/tmp' in run
assert run[-1] == 'exit "$job_rc"'
launch = (P / 'l4-r7-launch.sh').read_text()
assert launch.count('HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped') == 1
assert '--timeout 6h --output "$O" bash "$T/.reaim/l4-r7-run.sh"' in launch
assert int((P / 'l4-r7-remote-refusal.exit').read_text()) == 75
assert int((P / 'l4-r7-go-refusal.exit').read_text()) == 64
print('Preparation guards: exact head/header/trap; output absent; no-GO refusal 64, non-remote refusal 75; no heavy client submitted')

ns = runpy.run_path(str(P / 'l4-r7-proof.py'), run_name='r7_static_preparation')
data = json.loads((P / 'l4-r7-input.json').read_text())
assert data['commit'] == SHA
print(ns['verify_tree'](ROOT, data, True).strip())
ns['selftest']()

# Read the exact planned mutation tuples as data from the trusted harness AST;
# only mutate in-memory text here. The original source files are never written.
parsed = ast.parse((P / 'l4-r7-proof.py').read_text())
spec = [node for node in ast.walk(parsed) if isinstance(node, ast.Assign) and any(isinstance(target, ast.Name) and target.id == 'specifications' for target in node.targets)]
assert len(spec) == 1
mutations = eval(compile(ast.Expression(spec[0].value), '<prepared-mutant-data>', 'eval'), ns)
for name, rel, old, new, selection, names, messages in mutations:
    source = (ROOT / rel).read_text()
    assert source.count(old) == 1, (name, source.count(old))
    replacement = source.replace(old, new, 1)
    formatting = subprocess.run(['gofmt'], input=replacement, capture_output=True, text=True)
    assert formatting.returncode == 0, (name, formatting.stderr)
    assert formatting.stdout == replacement, name + ' preview is not gofmt-stable'
    preview = ''.join(difflib.unified_diff(source.splitlines(True), replacement.splitlines(True), fromfile='unmodified/' + rel, tofile='PLANNED-ONLY/' + rel))
    path = P / (name + '.r7-preview.diff')
    if path.exists():
        assert path.read_text() == preview, 'Existing preview differs; preserve it and use a new filename'
    else:
        path.write_text(preview)
    print(f'{name}: unique anchor, in-memory Go syntax valid, target={rel}, intended assertion={messages}; preview only, not applied')

old = P / 'out-2/attempt-2'
assert int((old / 'green-count3.exit').read_text()) == 1
raw = (old / 'green-count3.log').read_text()
assert raw.count('exactly one line-message reaches the chat: {Channel:telegram.a ChatID:tg-chat-42 SessionID:main-session-ws-1+mia AgentID: WorkspaceID: Content:Your instruction was stopped.') == 3
assert raw.count('    --- FAIL: TestStopRedirect2043_NoticeLinesMatchSpecTableL/L-6:_a_second_Stop_before_the_instruction_started ') == 3
print('Saved pre-change RED confirmed: raw exit 1, three L-6 failures at the old one-notice assertion')

report = Path('/workspace/logs/chat-effort-lane/ho-tests/REPORT-l6-mattempt.md').read_text()
assert report.splitlines()[0] == f'Lane: Feature  Author model: glm-5.1 then gpt-6.1-sol  Checker model: (lead fills)  Commit: {SHA}'
assert '1579078698722926593' in report
assert '> **FR-033' in report and '> When a Stop for the redirected chat is accepted' in report
assert 'exactly one L-1 notice plus exactly one L-6 notice, no extras.' in report
assert 'OPEN' in report and 'PREPARED' in report
assert report.splitlines()[-1].startswith('| **Self-check** |')
print('Report contract: final-head models header, both independent spec quotes, old/new/ruling mapping, OPEN results and final Self-check present')
print('READY ONLY: no l4-r7 Go test, vet, mutation or runner launched; no product PASS or independent AUDIT claimed')
