import hashlib
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path('/workspace/scratch/l4-redirect-end')
OLD = Path('/workspace/scratch/l4-ho3-reaim-old-d161f562')
EVIDENCE = ROOT / '.reaim'
EXPECTED = {
    'current': (ROOT, '099995d80561a659a8a3aa4a4d2aba4a144523b1'),
    'old': (OLD, 'd161f5626966615a64442a36b88e6a5ce3b6f7e1'),
}

def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

if sys.argv[1] == 'make':
    for key, (root, sha) in EXPECTED.items():
        head = subprocess.run(['git', '-C', str(root), 'rev-parse', 'HEAD'], check=True, capture_output=True, text=True).stdout.strip()
        assert head == sha, (key, head, sha)
        paths = subprocess.run(['git', '-C', str(root), 'ls-files', '-z'], check=True, capture_output=True).stdout.decode().rstrip('\0').split('\0')
        binding = {'commit': sha, 'files': {p: digest(root / p) for p in paths}}
        (EVIDENCE / (key + '-binding.json')).write_text(json.dumps(binding, sort_keys=True, indent=2) + '\n')
        print(f'{key}: bound {len(paths)} tracked files at {head}; test SHA256={binding["files"]["pkg/agent/ho3_task_redirect_red_test.go"]}')
elif sys.argv[1] == 'check':
    for key, (root, sha) in EXPECTED.items():
        binding = json.loads((EVIDENCE / (key + '-binding.json')).read_text())
        assert binding['commit'] == sha
        for rel, expected in binding['files'].items():
            actual = digest(root / rel)
            if actual != expected:
                raise SystemExit(f'BINDING MISMATCH {key}: {rel}: {actual} != {expected}')
        print(f'{key}: all {len(binding["files"])} tracked-file hashes match {sha}')
else:
    raise SystemExit('usage: bind-trees.py make|check')
