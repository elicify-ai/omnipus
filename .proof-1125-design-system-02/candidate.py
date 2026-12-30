"""Compare Git tree entries, allowing only the launcher's workflow wrapper and this proof kit."""
import argparse
import hashlib
from pathlib import Path
import subprocess


def git(root, *args):
    return subprocess.check_output(['git', '-C', root, *args])


def fingerprint(root, hosted):
    records = []
    entries = git(root, 'ls-tree', '-r', '-z', '--full-tree', 'HEAD')
    for entry in entries.rstrip(b'\0').split(b'\0'):
        metadata, name = entry.split(b'\t', 1)
        if hosted:
            if name in {b'.github/workflows/heavy.yml', b'.heavy/job.json', b'.heavy/run.sh'}:
                continue
            if name.startswith(b'.proof-1125-design-system-02/'):
                continue
            if name.startswith(b'.heavy/workflows/'):
                name = b'.github/' + name[len(b'.heavy/'):]
        records.append(metadata + b'\t' + name)
    return hashlib.sha256(b'\0'.join(sorted(records)) + b'\0').hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode', choices=['record', 'check'])
    parser.add_argument('root')
    parser.add_argument('pin', type=Path)
    parser.add_argument('--hosted', action='store_true')
    args = parser.parse_args()
    digest = fingerprint(args.root, args.hosted)
    if args.mode == 'record':
        commit = git(args.root, 'rev-parse', 'HEAD').decode().strip()
        args.pin.write_text(f'{commit}\n{digest}\n')
        return
    commit, expected = args.pin.read_text().splitlines()
    if digest != expected:
        raise SystemExit(f'Candidate {commit} tree mismatch: expected {expected}, got {digest}')
    print(f'Candidate {commit} tree verified: {digest}')


if __name__ == '__main__':
    main()
