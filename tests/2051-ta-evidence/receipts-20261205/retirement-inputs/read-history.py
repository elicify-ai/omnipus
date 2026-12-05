import hashlib, json, pathlib, re, subprocess
ROOT = pathlib.Path('/workspace/scratch/2051-ta-next')
OUT = ROOT / 'tests/2051-ta-evidence/receipts-20261205/retirement-inputs'
inv = json.loads((OUT / 'inventory.json').read_text())
def git(*args):
    p = subprocess.run(['git', *args], cwd=ROOT, capture_output=True, check=True)
    return p.stdout
paths = sorted({item['file'] for item in inv['no_same_name_successor']} | set(inv['all_deleted_files']))
manifest = []
for which in ('base', 'head'):
    ref = inv[which]
    for path in paths:
        present = subprocess.run(['git', 'cat-file', '-e', f'{ref}:{path}'], cwd=ROOT, capture_output=True)
        if present.returncode:
            if which == 'head' and path in inv['all_deleted_files']:
                continue
            raise RuntimeError(f'unexpected missing {ref}:{path}')
        data = git('show', f'{ref}:{path}')
        dest = OUT / 'snapshots' / which / path
        dest.parent.mkdir(parents=True, exist_ok=True)
        if dest.exists():
            raise RuntimeError(f'refusing overwrite {dest}')
        dest.write_bytes(data)
        manifest.append({'revision': ref, 'path': path, 'snapshot': str(dest), 'sha256': hashlib.sha256(data).hexdigest(), 'lines': len(data.splitlines())})
old_blocks = []
for item in inv['no_same_name_successor']:
    text = (OUT / 'snapshots/base' / item['file']).read_text()
    m = re.search(r'^func ' + re.escape(item['name']) + r'\(', text, re.M)
    if not m:
        raise RuntimeError(f"missing old declaration {item}")
    end = re.search(r'^func ', text[m.end():], re.M)
    body = text[m.start():m.end() + end.start()] if end else text[m.start():]
    old_blocks.append(f"\n## {item['file']}::{item['name']}\n\n{body}")
(OUT / 'removed-go-bodies.txt').write_text(''.join(old_blocks))
(OUT / 'snapshots.json').write_text(json.dumps(manifest, indent=2) + '\n')
print(f'base={inv["base"]} head={inv["head"]} snapshots={len(manifest)} removed_names={len(old_blocks)} deleted_paths={len(inv["all_deleted_files"])} direct_test_files={len(inv["deleted_test_support_files"])}')
print('removed-go-bodies lines=' + str(len(''.join(old_blocks).splitlines())))
for entry in manifest:
    if entry['revision'] == inv['base'] and entry['path'] in inv['all_deleted_files']:
        print(f"deleted {entry['lines']:4} lines {entry['path']}")
