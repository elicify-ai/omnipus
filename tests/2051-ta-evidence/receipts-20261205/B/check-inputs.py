import hashlib
import json
from pathlib import Path
import sys

ROOT = Path('/workspace/scratch/2051-ta-next')
JOB = ROOT / 'tests/2051-ta-evidence/receipts-20261205/B'
manifest = JOB / 'source.sha256'
expected_manifest = 'b44c566cf7576171e758e419c1bc6bf15c32d214fe56d6c838cef10d3ccdf8db'
assert hashlib.sha256(manifest.read_bytes()).hexdigest() == expected_manifest
lines = manifest.read_text().splitlines()
assert len(lines) == 15676
mismatches = []
for line in lines:
    expected, relative = line.split('  ', 1)
    actual = hashlib.sha256((ROOT / relative).read_bytes()).hexdigest()
    if actual != expected:
        mismatches.append(relative)
assert not mismatches, repr(mismatches)
result = {'source_sha': '35e934e791295239c6095ad899e677d1ffe169f0',
          'files_checked': len(lines), 'mismatches': mismatches,
          'manifest_sha256': expected_manifest, 'runner_git_commands': 0}
Path(sys.argv[1]).write_text(json.dumps(result, indent=2) + '\n')
print(json.dumps(result))
