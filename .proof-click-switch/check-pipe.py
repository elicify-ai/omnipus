import json
from pathlib import Path
import runpy
import sys

kit=Path(sys.argv[1]); prior=runpy.run_path(str(kit.parent/'.proof-click/pipe.py'))
rows=[]
tap=runpy.run_path(str(kit/'late-pipe.py'))['LinkedTap'](lambda k,n,**v:rows.append((k,n,v)),prior['trial'])
url='http://secret.invalid/preview/ref/?clickTrial=44&token=dont_print'

def x(to,method,**fields):
    m=dict(fields);m['method']=method
    assert to(json.dumps(m).encode()) is False

x(tap.from_chrome,'Target.attachedToTarget',params={'sessionId':'session-not-for-output','targetInfo':{'targetId':'target-not-for-output','url':url}})
x(tap.from_chrome,'Page.frameNavigated',sessionId='session-not-for-output',params={'frame':{'url':url}})
x(tap.to_chrome,'Input.dispatchMouseEvent',id=28,sessionId='session-not-for-output',params={'type':'mousePressed'})
assert tap.from_chrome(b'{"id":28,"result":{}}') is False
x(tap.from_chrome,'Target.targetCrashed',params={'targetId':'target-not-for-output'})
x(tap.from_chrome,'Target.detachedFromTarget',params={'sessionId':'session-not-for-output'})
assert [r[0] for r in rows]==['attach','commit','mouse','mouse_reply','target_crashed','detach'],rows
assert all(r[1]==44 and r[2]['session']==1 and r[2]['target']==1 for r in rows),rows
assert rows[2][2]['command']==rows[3][2]['command']==1
assert not any(k in json.dumps(rows) for k in ('secret.invalid','not-for-output','dont_print'))
print('LATE_PIPE session/target aliasing; exact request pairing; commit/crash/detach; no raw identifiers=ok')
