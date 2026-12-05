import collections
import datetime
import hashlib
import json
import pathlib
import re
import subprocess

root = pathlib.Path('/workspace/scratch/2051-ta-next')
folder = root / 'tests/2051-ta-evidence/receipts-20261205/retirement-inputs'
report_path = folder.parent / 'RETIRED-TESTS-2051.md'
report = report_path.read_text()
inventory = json.loads((folder / 'inventory.json').read_text())
dispositions = json.loads((folder / 'dispositions.json').read_text())
base, head = inventory['base'], inventory['head']
commands = []

def git(*args, expected=0):
    p = subprocess.run(['git', *args], cwd=root, capture_output=True)
    commands.append({'command': ['git', *args], 'exit': p.returncode})
    assert p.returncode == expected, p.stderr.decode()
    return p.stdout

patch = git('diff', '--no-renames', '--unified=0', base, head, '--', '*_test.go').decode()
removed = []
file = None
for line in patch.splitlines():
    if line.startswith('--- a/'):
        file = line[len('--- a/'):]
    m = re.match(r'^-func (Test[A-Za-z0-9_]+)\(', line)
    if m:
        removed.append((file, m.group(1)))
assert len(removed) == 103
head_declarations = git('grep', '-n', '-E', r'^func Test[A-Za-z0-9_]+\(', head, '--', '*_test.go').decode()
head_names = set(re.findall(r':func (Test[A-Za-z0-9_]+)\(', head_declarations))
missing = {(file, name) for file, name in removed if name not in head_names}
actual_names = [(x['file'], x['name']) for x in dispositions['go_tests']]
assert len(actual_names) == len(set(actual_names)) == len(missing) == 102
assert set(actual_names) == missing
all_deleted = git('diff', '--no-renames', '--diff-filter=D', '--name-only', base, head).decode().splitlines()
path_rows = dispositions['deleted_paths']
assert len(path_rows) == len({x['file'] for x in path_rows}) == len(all_deleted) == 29
assert {x['file'] for x in path_rows} == set(all_deleted)
assert collections.Counter(x['kind'] for x in path_rows) == {'test': 16, 'production/contract support': 13}
assert sum('LOSS' in x['disposition'] for x in dispositions['go_tests']) == 1
assert sum('LOSS' in x['disposition'] for x in path_rows) == 3

# Independently compare saved source against git, not only against its manifest.
snapshot_count = 0
for manifest_name in ['snapshots.json', 'successors-at-head.json']:
    for entry in json.loads((folder / manifest_name).read_text()):
        data = pathlib.Path(entry['snapshot']).read_bytes()
        assert hashlib.sha256(data).hexdigest() == entry['sha256'], entry['snapshot']
        revision = entry.get('revision', entry.get('head'))
        assert data == git('show', revision + ':' + entry['path']), entry['path']
        snapshot_count += 1

# Each explicitly named Go successor must be declared in its cited HEAD file.
checked_successors = set()
for item in dispositions['go_tests']:
    text = item['successor']
    if '::' not in text:
        continue
    matches = list(re.finditer(re.escape(str(root)) + r'/([^;]+?\.go)::', text))
    assert matches, item['name']
    for n, match in enumerate(matches):
        end = matches[n + 1].start() if n + 1 < len(matches) else len(text)
        names = re.findall(r'\bTest[A-Za-z0-9_]+\b', text[match.end():end])
        content = git('show', head + ':' + match.group(1)).decode()
        for name in names:
            assert re.search(r'^func ' + re.escape(name) + r'\(', content, re.M), (item['name'], match.group(1), name)
            checked_successors.add((match.group(1), name))

baseline = 'tests/default-tools/system-policy-baseline-c90310f1f.json'
before = json.loads(git('show', base + ':' + baseline))
after = json.loads(git('show', head + ':' + baseline))
changes = []
for agent in sorted(set(before) | set(after)):
    for tool in sorted(set(before.get(agent, {})) | set(after.get(agent, {}))):
        old, new = before.get(agent, {}).get(tool), after.get(agent, {}).get(tool)
        if old != new:
            changes.append({'agent': agent, 'tool': tool, 'before': old, 'after': new})
assert changes == [
    {'agent': 'judge', 'tool': 'Skill', 'before': 'allow', 'after': None},
    {'agent': 'plansupervisor', 'tool': 'Skill', 'before': 'allow', 'after': None},
]
section_names = report.split('## 2. One row per removed Go name\n', 1)[1].split('## 3.', 1)[0]
section_files = report.split('## 3. Every deleted path', 1)[1].split('## 4.', 1)[0]
assert len(re.findall(r'^\| \d+ \|', section_names, re.M)) == 102
assert len(re.findall(r'^\| \d+ \|', section_files, re.M)) == 29
for item in dispositions['go_tests']:
    assert section_names.count('`' + item['name'] + '`') == 1, item['name']
    assert item['reason'] in section_names
for item in path_rows:
    assert section_files.count('`' + str(root / item['file']) + '`') == 1
    assert item['reason'] in section_files
assert '| Self-check |' in report.split('## Evidence', 1)[1]
assert git('status', '--porcelain', '--untracked-files=no') == b''
result = {
    'time': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'exit': 0,
    'historical_base': base,
    'historical_head': head,
    'worktree_head': git('rev-parse', 'HEAD').decode().strip(),
    'go_rows_exact': 102,
    'deleted_path_rows_exact': 29,
    'direct_test_file_rows': 16,
    'production_contract_rows': 13,
    'loss_go_rows': 1,
    'loss_file_rows': 3,
    'historical_snapshot_hashes_verified': snapshot_count,
    'distinct_go_successors_in_cited_historical_files': len(checked_successors),
    'baseline_exact_changes': changes,
    'report_sha256': hashlib.sha256(report_path.read_bytes()).hexdigest(),
    'tracked_clean': True,
    'product_tests_run_for_inventory': 0,
    'commands': commands,
}
(folder / 'disposition-self-check.json').write_text(json.dumps(result, indent=2) + '\n')
print('exit=0 go_rows=102 deleted_rows=29 test_files=16 support_files=13 partial_losses=4')
print('historical_snapshots=' + str(snapshot_count) + ' distinct_named_successors=' + str(len(checked_successors)))
print('report_sha256=' + result['report_sha256'])
print('tracked_clean=true product_tests_run=0')
