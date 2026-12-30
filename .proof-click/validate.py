"""Local static/instrument checks only. Does not launch Chrome, npm, Go, or heavy."""
from pathlib import Path
import gzip
import hashlib
import json
import os
import subprocess as sp
import sys

kit=Path(sys.argv[1]); receipt=Path(sys.argv[2]); here=Path.cwd()
old_r='dbec1bfaf00899cda2df5d41e3399e7003d2d88f'
old_n='be88fd59c1f7d34cda6e719882257cc395fac918'
new_r='c982d971e744510fe154cae03cdd21a68bf5128c'
new_n='4bd8657a918bcc5f5601bbb0ace135e357e209a1'
python=Path(sys.executable)


def run(cmd, *, cwd=here, env=None, data=None, expected=0, log=True):
    p=sp.run(cmd,cwd=cwd,env=env,input=data,capture_output=True,check=False)
    if log:
        print('CHECK',*(str(s) for s in cmd),'exit='+str(p.returncode),flush=True)
        print(p.stdout.decode()+p.stderr.decode(),end='',flush=True)
    if p.returncode!=expected:
        if not log: print(p.stdout,p.stderr)
        raise SystemExit(1)
    return p.stdout+p.stderr


for fn in kit.glob('*.py'):
    compile(fn.read_bytes(),str(fn),'exec')
print('CLICK_PYTHON all kit files parse')
for fn in sorted((*kit.glob('*.mjs'),*kit.glob('*.cjs'),*kit.glob('*.js'),*kit.glob('*.ts'))):
    run(['node','--check',fn])
for script,args in [('check.mjs',[]),('pixel-check.mjs',[]),('pipe-check.py',[kit])]:
    command=[python,'-BI'] if script.endswith('.py') else ['node']
    run([*command,kit/script,*args])
for name,old,new,needle in [
    ('quiet','signals.length?\'not_arrived_with_line\':\'not_arrived_without_line\'','\'not_arrived_without_line\'','capture even a short line'),
    ('duplicate','sourceClick>=2&&firstClickMs!==null','sourceClick>=3&&firstClickMs!==null','positive duplication cannot collapse'),
    ('stale','last.at<clickAt+deadlineMs-500','false','stale receiver cannot prove a miss'),
]:
    target=receipt/f'{name}-mutant.mjs'; source=(kit/'evidence.mjs').read_text()
    assert source.count(old)==1,name
    target.write_text(source.replace(old,new))
    got=run(['node',kit/'check.mjs',target],expected=1,log=False)
    assert needle.encode() in got,got
    print(f'CLICK_PLANTED {name} exit=1 expected_assertion={needle}')

prior=kit.parent/'.proof-return'
scope=(prior/'scope.txt').read_text().splitlines()
for sha,label,patches,metadata in [
    (old_r,'legacy-R',[],prior/'scope.sha256'),
    (old_n,'legacy-N',[prior/f'{old_n}.patch.gz'],prior/'scope.sha256'),
    (new_r,'joined-R',[kit/f'{new_r}.patch.gz'],kit/'joined-scope.sha256'),
    (new_n,'joined-N',[kit/f'{new_r}.patch.gz',kit/f'{new_n}.patch.gz'],kit/'joined-scope.sha256'),
]:
    env={**os.environ,'GIT_INDEX_FILE':str(receipt/f'{label}.index')}
    run(['git','read-tree',old_r],env=env,log=False)
    for patch in patches:
        run(['git','apply','--cached','--whitespace=nowarn','-'],env=env,data=gzip.decompress(patch.read_bytes()),log=False)
    tree=run(['git','write-tree'],env=env,log=False).decode().strip()
    got=hashlib.sha256(run(['git','ls-tree','-r',tree,'--',*scope],log=False)).hexdigest()
    expected=dict(line.split() for line in metadata.read_text().splitlines())[sha]
    assert got==expected,(label,got,expected)
    print(f'CLICK_EXACT_OVERLAY {label} {sha} {got}')

for sha,label in [(old_n,'legacy'),(new_n,'joined')]:
    tree=receipt/label; spec=tree/'tests/e2e/browser-live-video.spec.ts'
    (spec.parent/'fixtures').mkdir(parents=True)
    original=run(['git','show',f'{sha}:tests/e2e/browser-live-video.spec.ts'],log=False)
    spec.write_bytes(original)
    run([python,'-BI',kit/'prepare.py',kit,tree,tree/'assets'])
    assert spec.read_bytes()==original+b'\n'+(kit/'tab-case.ts').read_bytes()
    run(['node','--check',spec])
    print(f'CLICK_APPEND {label} preserves ALL original bytes')

build=receipt/'adapter.sh'
run([python,'-BI',kit/'joined-build.py',kit,build])
for sh in (build,kit/'start.sh'):
    run(['bash','-n',sh])
for sha in (old_n,new_n):
    got=run(['bash','.proof-click/start.sh',sha],cwd=kit.parent,expected=78,env={**os.environ,'HEAVY_SLOT':'no-hosted'})
    assert b'STOP: GitHub-hosted Linux required' in got,got

# No recorded rows must not accidentally score as a completed campaign.
raw=run([python,'-BI',kit/'summary.py',receipt/'absent-rows',receipt/'absent-blocks','0','final'],expected=1,log=False)
records=[json.loads(line.split(b' ',1)[1]) for line in raw.splitlines() if line.startswith(b'CLICK_FINAL ')]
assert [r['version'] for r in records]==['N','R'] and all(r['unjudged']==100 and r['judged']==0 for r in records)
print('CLICK_DENOMINATOR missing campaign exits 1 with 100 unjudged per version')
run(['git','diff','--exit-code','--','.proof-return','.proof-limit','.proof-tabs'],cwd=kit.parent)
print('CLICK_VALIDATION_DONE syntax+overlays+byte relay+oracle+append guard; live browser not run')
