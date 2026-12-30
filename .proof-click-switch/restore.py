"""Verify already-published Linux binaries; materialize only into the GitHub job's private scratch."""
import gzip
import hashlib
import json
from pathlib import Path
import sys

PINS={
 'N':('4bd8657a918bcc5f5601bbb0ace135e357e209a1','aa6fa3803aaf5ba73a9180d4615e1719e29872de','148d92894a326ed249c50f939c7cb70d4b9ef734','52690443543'),
 'R':('c982d971e744510fe154cae03cdd21a68bf5128c','c982d971e744510fe154cae03cdd21a68bf5128c','a9d8fd7e86e9e1fa74ec9f44ce9fb6e3234e2bef','52685736989'),
}


def restore(kit,work,arm):
    head,built,tree,run=PINS[arm]
    m=json.loads((kit/f'{arm}-manifest.json').read_text())
    assert m['built_commit_sha']==built and m['creation_context']['pull_request_head_sha']==(head if head!=built else None)
    assert m['creation_context']['run_id']==run and m['cgo_enabled']=='0' and set(m['build_tags'])=={'goolm','stdjson'}
    [entry]=[x for x in m['binaries'] if x['filename']=='omnipus-linux-amd64' and x['platform']=='linux/amd64']
    expected=entry['size_bytes']; assert 60_000_000<expected<260_000_000
    sha=hashlib.sha256(); size=0; dest=work/f'{arm}.omnipus'
    with gzip.open(kit/f'{arm}-linux.gz','rb') as src, dest.open('xb') as out:
        while data:=src.read(4*1024*1024):
            size+=len(data)
            if size>expected:raise ValueError('candidate too large')
            sha.update(data); out.write(data)
    assert size==expected and sha.hexdigest()==entry['sha256']
    dest.chmod(0o700)
    print(f'LATE_BINARY arm={arm} head={head} built={built} same_tree={tree} prior_run={run} sha256={sha.hexdigest()}')


if __name__=='__main__':
    restore(Path(sys.argv[1]),Path(sys.argv[2]),sys.argv[3])
