#!/usr/bin/env python3
"""Restore only the commissioned test source; never delete or touch product code."""
from pathlib import Path
import datetime, hashlib, json, os, subprocess, sys
ASSETS=Path(__file__).resolve().parent
CFG=json.loads((ASSETS/'config.json').read_text())
out=Path(sys.argv[1]); label=sys.argv[2]
out.mkdir(parents=True,exist_ok=True)
source=Path(CFG['root'])/CFG['test_file']
baseline=(ASSETS/'head-source.txt').read_bytes()
assert hashlib.sha256(baseline).hexdigest()==CFG['head_test_sha256']
before=source.read_bytes()
mutant=(ASSETS/'mutant-source.txt').read_bytes()
assert hashlib.sha256(mutant).hexdigest()==CFG['mutant_test_sha256']
assert before in (baseline,mutant),'refuse to overwrite unknown test source'
if before!=baseline:
    # This is the one explicitly authorized test-file restoration, not product repair.
    source.write_bytes(baseline)
p=subprocess.run(['diff','-u',str(ASSETS/'head-source.txt'),str(source)],stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
with (out/(label+'.diff.log')).open('xb') as f: f.write(p.stdout)
with (out/(label+'.exit')).open('x') as f: f.write(str(p.returncode)+'\n')
after=hashlib.sha256(source.read_bytes()).hexdigest()
receipt={'head':CFG['head'],'at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'source':str(source),'restored_bytes':before!=baseline,'before_sha256':hashlib.sha256(before).hexdigest(),'after_sha256':after,'expected_sha256':CFG['head_test_sha256'],'diff_command':['diff','-u',str(ASSETS/'head-source.txt'),str(source)],'diff_exit':p.returncode,'diff_bytes':len(p.stdout),'mode':oct(source.stat().st_mode & 0o777)}
with (out/(label+'.json')).open('x') as f: json.dump(receipt,f,indent=2); f.write('\n')
code=p.returncode if p.returncode else (0 if after==CFG['head_test_sha256'] else 70)
print('R66_RESTORE '+label+' exit='+str(code)+' sha256='+after+' diff_bytes='+str(len(p.stdout)),flush=True)
sys.exit(code)
