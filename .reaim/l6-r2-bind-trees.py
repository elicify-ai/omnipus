import hashlib
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path('/workspace/scratch/l4-redirect-end')
COPY = Path('/workspace/scratch/l6-mutant-681876638-r2')
EVIDENCE = ROOT / '.reaim'
SHA = '6818766383499bc3b3704df3daaf8c95ad9d3b50'

def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

for key, root in [('l6-r2-current', ROOT), ('l6-r2-copy', COPY)]:
    manifest = EVIDENCE / (key + '-binding.json')
    if sys.argv[1] == 'make':
        head = subprocess.run(['git', '-C', str(root), 'rev-parse', 'HEAD'], check=True, capture_output=True, text=True).stdout.strip()
        assert head == SHA, (key, head, SHA)
        paths = subprocess.run(['git', '-C', str(root), 'ls-files', '-z'], check=True, capture_output=True).stdout.decode().rstrip('\0').split('\0')
        data = {'commit': SHA, 'files': {p: digest(root / p) for p in paths}}
        manifest.write_text(json.dumps(data, sort_keys=True, indent=2) + '\n')
        print(f'{key}: bound {len(paths)} tracked files at {head}')
    elif sys.argv[1] == 'check':
        data = json.loads(manifest.read_text())
        assert data['commit'] == SHA
        for rel, expected in data['files'].items():
            actual = digest(root / rel)
            if actual != expected:
                raise SystemExit(f'BINDING MISMATCH {key}: {rel}: {actual} != {expected}')
        print(f'{key}: all {len(data["files"])} tracked-file hashes match {SHA}')
    else:
        raise SystemExit('usage: l6-r2-bind-trees.py make|check')
