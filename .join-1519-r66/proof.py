#!/usr/bin/env python3
"""One serial, runner-only r66 evidence job. Never alter product source."""
from pathlib import Path
from collections import Counter
import datetime, difflib, hashlib, json, os, subprocess, sys, time, traceback
A=Path(__file__).resolve().parent
C=json.loads((A/'config.json').read_text())
ROOT=Path(C['root']); OUT=Path(sys.argv[1]); TEST=ROOT/C['test_file']
MANIFEST=json.loads((A/'source-manifest.json').read_text())
ROWS=[]; facts={}; exception=None; job_exit=70
PARENT='TestBrowserSessions_ConfigWritersCannotRestore'
CRITICAL=PARENT+'/struct-based_save:_read_before_the_end,_write_after_it_—_the_end_sticks'
REVERSE=PARENT+'/struct-based_save,_reverse_order:_write_first,_then_the_end'
EXPECTED={CRITICAL,REVERSE}
BASELINE=(A/'head-source.txt').read_bytes(); MUTANT=(A/'mutant-source.txt').read_bytes()
assert os.environ.get('HEAVY_SLOT')=='remote','refuse pod execution'
assert os.environ.get('CGO_ENABLED')=='0'
assert hashlib.sha256(BASELINE).hexdigest()==C['head_test_sha256']
assert hashlib.sha256(MUTANT).hexdigest()==C['mutant_test_sha256']
def now(): return datetime.datetime.now(datetime.timezone.utc).isoformat()
def save(name,value):
    with (OUT/name).open('x') as f: json.dump(value,f,indent=2); f.write('\n')
def run(label,argv):
    start=now(); tick=time.monotonic()
    save(label+'.command.json',{'head':C['head'],'cwd':str(ROOT),'command':argv,'started':start,'CGO_ENABLED':os.environ.get('CGO_ENABLED'),'TMPDIR':os.environ.get('TMPDIR')})
    with (OUT/(label+'.log')).open('x') as f:
        f.write('# '+C['head']+'\nstarted='+start+'\ncommand='+json.dumps(argv)+'\n'); f.flush()
        try:
            p=subprocess.Popen(argv,cwd=ROOT,stdout=f,stderr=subprocess.STDOUT)
            save(label+'.process.json',{'pid':p.pid,'command':argv,'started':start})
            code=p.wait()
        except OSError as err:
            f.write(repr(err)+'\n'); code=127
    with (OUT/(label+'.exit')).open('x') as f: f.write(str(code)+'\n')
    row={'label':label,'exit':code,'seconds':time.monotonic()-tick,'command':argv}
    ROWS.append(row)
    with (OUT/'commands.jsonl').open('a') as f: f.write(json.dumps(row)+'\n')
    print(label+' exit='+str(code),flush=True)
    return code

def blob(data):
    return hashlib.sha1(b'blob '+str(len(data)).encode()+b'\0'+data).hexdigest()
def source_guard(label,mutant=False):
    bad=[]
    for rel,item in MANIFEST['files'].items():
        p=ROOT/rel
        try:
            data=os.readlink(p).encode() if item['mode']=='120000' else p.read_bytes()
            expected=blob(MUTANT) if mutant and rel==C['test_file'] else item['oid']
            if blob(data)!=expected: bad.append(rel)
        except OSError as err: bad.append(rel+': '+str(err))
    ignore=(ROOT/'.heavyignore').read_text().splitlines()
    if not {'node_modules/','dist/'}<=set(ignore): bad.append('.heavyignore missing required exclusions')
    receipt={'head':C['head'],'checked_files':len(MANIFEST['files']),'excluded_transport_files':MANIFEST.get('excluded_transport_files',{}),'scope':'transportable tracked blobs only; documented env exclusions remain UNVERIFIED','test_input_mutant':mutant,'errors':bad,'exit':0 if not bad else 70}
    save(label+'.json',receipt)
    with (OUT/(label+'.exit')).open('x') as f: f.write(str(receipt['exit'])+'\n')
    assert not bad,receipt
    return receipt

def parse_go(label):
    events=[]; non_json=[]
    for line in (OUT/(label+'.log')).read_text(errors='replace').splitlines():
        try:
            e=json.loads(line)
            if isinstance(e,dict) and 'Action' in e: events.append(e)
            else: non_json.append(line)
        except json.JSONDecodeError: non_json.append(line)
    terminal={name:[e['Action'] for e in events if e.get('Test')==name and e['Action'] in {'pass','fail','skip'}] for name in EXPECTED}
    child_names={e['Test'] for e in events if e['Action']=='run' and e.get('Test','').startswith(PARENT+'/')}
    failures={name:''.join(e.get('Output','') for e in events if e.get('Test')==name) for name in EXPECTED if 'fail' in terminal[name]}
    return {'terminal':terminal,'started_child_names':sorted(child_names),'top_terminal':[e['Action'] for e in events if e.get('Test')==PARENT and e['Action'] in {'pass','fail','skip'}],'package_terminal':[e['Action'] for e in events if not e.get('Test') and e['Action'] in {'pass','fail','skip'}],'failure_output':failures,'non_json':non_json}

def green(parsed,count,code):
    return code==0 and set(parsed['started_child_names'])==EXPECTED and parsed['top_terminal']==['pass']*count and all(parsed['terminal'][name]==['pass']*count for name in EXPECTED) and parsed['package_terminal']==['pass']

# Negative controls test the evidence instrument, not product code.
control={'started_child_names':sorted(EXPECTED),'top_terminal':['pass'],'terminal':{name:['pass'] for name in EXPECTED},'package_terminal':['pass']}
assert green(control,1,0)
control_bad={**control,'terminal':{CRITICAL:['fail'],REVERSE:['pass']}}
assert not green(control_bad,1,0)
assert not green({**control,'started_child_names':[CRITICAL]},1,0)
assert not green(control,1,1)
save('instrument-control.json',{'synthetic_failed_case_rejected':True,'missing_case_rejected':True,'nonzero_raw_exit_rejected':True,'not_a_product_test':True})

try:
    source_guard('source-before')
    save('boundary.json',{'head':C['head'],'root':str(ROOT),'test_file':str(TEST),'head_test_sha256':C['head_test_sha256'],'mutant_test_sha256':C['mutant_test_sha256'],'mutation':'only test callback restores real PRE-End browser_sessions.json bytes including B; no product mutation','unchanged_assertions':True,'CHECK':'deferred to fresh different-model instance','later_blocked_rows':'not in this narrow authorized filter'})
    run('go-version',['go','version'])
    vet=run('vet',['go','vet','-tags','goolm,stdjson','./pkg/gateway/'])
    facts['vet_raw_exit']=vet
    head_command=['go','test','-tags','goolm,stdjson','-p','1','-run','^'+PARENT+'$/^struct-based','-count=3','-json','./pkg/gateway/']
    head=run('head',head_command)
    head_result=parse_go('head'); save('head.results.json',head_result)
    facts['head_raw_exit']=head
    facts['head_three_repeats_qualified']=green(head_result,3,head)
    assert TEST.read_bytes()==BASELINE,'head test source changed before mutation'
    with (OUT/'head-source.log').open('xb') as f: f.write(BASELINE)
    with (OUT/'mutant-source.log').open('xb') as f: f.write(MUTANT)
    delta=''.join(difflib.unified_diff(BASELINE.decode().splitlines(True),MUTANT.decode().splitlines(True),fromfile='committed-head/'+C['test_file'],tofile='test-input-mutant/'+C['test_file']))
    with (OUT/'mutant.diff.log').open('x') as f: f.write(delta)
    TEST.write_bytes(MUTANT)
    try:
        source_guard('source-mutant',mutant=True)
        mutant_command=['go','test','-tags','goolm,stdjson','-p','1','-run','^'+PARENT+'$/^struct-based','-count=1','-json','./pkg/gateway/']
        mutant=run('mutant',mutant_command)
        mutant_result=parse_go('mutant'); save('mutant.results.json',mutant_result)
        text=mutant_result['failure_output'].get(CRITICAL,'')
        scenario_assertion=("B's old cookie answers 401 — the config writer could not bring it back" in text and 'expected: 401' in text and ('actual  : 200' in text or 'actual: 200' in text)) or ('browser_sessions.json does not hold B' in text and 'should not contain' in text)
        facts['mutant_raw_exit']=mutant
        facts['critical_mutant_failure_observed']=mutant!=0 and mutant_result['terminal'][CRITICAL]==['fail']
        facts['mutant_failed_on_unchanged_no_resurrection_assertion']=bool(scenario_assertion)
        facts['mutant_qualified']=facts['head_three_repeats_qualified'] and facts['critical_mutant_failure_observed'] and scenario_assertion and set(mutant_result['started_child_names'])==EXPECTED
    finally:
        restored=run('restore-source',[sys.executable,'-I',str(A/'restore.py'),str(OUT),'restore'])
        facts['restore_source_exit']=restored
    restore=run('restored',['go','test','-tags','goolm,stdjson','-p','1','-run','^'+PARENT+'$/^struct-based','-count=1','-json','./pkg/gateway/'])
    restore_result=parse_go('restored'); save('restored.results.json',restore_result)
    facts['restored_raw_exit']=restore
    facts['restored_green_qualified']=green(restore_result,1,restore)
    after=source_guard('source-after')
    facts['exact_source_restored']=TEST.read_bytes()==BASELINE and facts['restore_source_exit']==0
    facts['proof_completed']=vet==0 and facts['head_three_repeats_qualified'] and facts['mutant_qualified'] and facts['restored_green_qualified'] and facts['exact_source_restored']
    # Expected mutant RED is kept as raw mutant.exit!=0; success here means
    # the complete explicitly requested negative-control proof, not suite PASS.
    job_exit=0 if facts['proof_completed'] else 1
except Exception as err:
    exception=repr(err)
    with (OUT/'exception.log').open('x') as f: traceback.print_exc(file=f)
    job_exit=70
finally:
    # The shell's EXIT trap independently restores the same single test file
    # on normal and abnormal exits; no product source is ever changed.
    receipt={'head':C['head'],'finished':now(),'facts':facts,'commands':ROWS,'exception':exception,'job_exit':job_exit,'independent_CHECK':'deferred; author does not audit own work','three_implementation_mutations':'deferred to CHECK; this is one commissioned test-input counterfactual','feature_PASS':False}
    save('result.json',receipt)
    with (OUT/'job.exit').open('x') as f: f.write(str(job_exit)+'\n')
    with (OUT/'summary.txt').open('a') as f: f.write('\nR66_RESULT '+json.dumps(receipt)+'\n')
    print('R66_RESULT '+json.dumps({'head':C['head'],'facts':facts,'job_exit':job_exit,'feature_PASS':False}),flush=True)
sys.exit(job_exit)
