from pathlib import Path
import sys
import tarfile

path, commit = Path(sys.argv[1]), sys.argv[2]
with tarfile.open(path, 'r:gz') as archive:
    if archive.pax_headers.get('comment') != commit:
        raise SystemExit(f'STOP archive does not name expected Git commit: {path.name}')
print(f'ARCHIVE {path.name} exact commit {commit}')
