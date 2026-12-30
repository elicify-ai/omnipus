import hashlib, os, pathlib, re, runpy, subprocess, sys, tempfile
from pathlib import Path
kit=Path(__file__).resolve().parent
if Path.cwd()!=kit.parent or os.environ.get('GITHUB_ACTIONS')!='true' or os.environ.get('RUNNER_OS')!='Linux' or not os.environ.get('RUNNER_TEMP'):
    sys.exit('STOP: GitHub-hosted Linux required')
sha='f3fb514f8942de5de4a310a9fdaff05f0d765c30'
print('INPUT',sha,flush=True)
subprocess.run(['sha256sum','-c',str(kit/'inputs.sha256')],check=True)
subprocess.run(['sha256sum',str(kit/'inputs.sha256')],check=True)
cat=runpy.run_path(str(kit/'faults.py'))
subprocess.run([sys.executable,'-I',str(kit/'faults.py'),'check'],check=True)
work=Path(tempfile.mkdtemp(prefix='saving-cases-',dir=os.environ['RUNNER_TEMP']))
spa=Path('pkg/gateway/spa/index.html');spa.parent.mkdir(exist_ok=True,parents=True)
if not spa.exists():spa.write_text('<!doctype html>\n')
os.environ.update(CGO_ENABLED='0',GOTOOLCHAIN='go1.27.5',GOTMPDIR=str(work))

def run(pkg,names,label):
    cmd=['go','test','-p','1','-count','1','-tags','goolm,stdjson,s1seams','-timeout','30m','-exec','env -u GOTMPDIR','-run','^('+'|'.join(names)+')$','-v','./pkg/'+pkg]
    print('CASE',label,'command:',cmd,flush=True)
    proc=subprocess.run(cmd,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,errors='replace')
    text=proc.stdout
    (work/(label+'.log')).write_text(sha+'\n'+str(cmd)+'\n'+text+'\nexit='+str(proc.returncode)+'\n')
    passed=set(re.findall(r'^--- PASS: (Test\w+) ',text,re.M)); failed=set(re.findall(r'^--- FAIL: (Test\w+) ',text,re.M))
    bad=bool(re.search(r'no tests to run|--- SKIP:|no space left|signal: killed|test timed out|^panic:|\[build failed\]|\[setup failed\]|^fatal error:',text,re.M))
    result='UNVERIFIED'
    if not bad and (passed|failed)==set(names):
        if proc.returncode==0 and not failed and re.search(r'^ok\s+',text,re.M): result='GREEN'
        elif proc.returncode==1 and failed:result='red'
    print('RECEIPT',label,'exit',proc.returncode,'result',result,'passed',sorted(passed),'failed',sorted(failed),flush=True)
    if result!='GREEN':
        lines=[s.strip()[:240] for s in text.splitlines() if re.search(r'--- (FAIL|SKIP):|\.go:\d+:|^panic:|^fatal error:|Messages:|Error:|^FAIL\s|no space left|no tests to run|signal: killed',s)]
        print('\n'.join(lines[:16]),flush=True)
    return result

open_items=[]
for job in sys.argv[1:]:
    cases=cat['job_faults'](job)
    if not cases:sys.exit('unknown job')
    names=sorted({n for f in cases for n in f['tests']})
    if run(cases[0]['pkg'],names,'baseline-'+job)!='GREEN':
        open_items.append(job);continue
    for f in cases:
        files={Path(p['file']):Path(p['file']).read_bytes() for p in f['patches']}
        try:
            subprocess.run([sys.executable,'-I',str(kit/'faults.py'),'apply',str(f['id'])],check=True)
            for path,prior in files.items():
                if path.read_bytes()==prior:sys.exit('patch did not change file')
                print('PATCH',f['id'],path,hashlib.sha256(path.read_bytes()).hexdigest(),flush=True)
            verdict=run(f['pkg'],f['tests'],'case-'+str(f['id']))
            print('FAULT',f['id'],f['name'],verdict,flush=True)
            if verdict!='red':open_items.append(f['id'])
        finally:
            for path,prior in files.items():path.write_bytes(prior)
            subprocess.run(['sha256sum','--quiet','-c',str(kit/'inputs.sha256')],check=True)
print('OPEN',open_items,flush=True)
sys.exit(int(bool(open_items)))
