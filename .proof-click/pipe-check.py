"""Exercise the parser using synthetic protocol messages and the actual byte relay."""
from pathlib import Path
import json
import os
import runpy
import sys

kit=Path(sys.argv[1])
Tap=runpy.run_path(str(kit/'pipe.py'))['Tap']
relay=runpy.run_path(str(kit.parent/'.proof-limit/chrome-probe.py'))['relay']
rows=[]
tap=Tap(lambda k,n,**v: rows.append((k,n,v)))

def check(forward, messages):
    a,b=os.pipe(); c,d=os.pipe()
    frames=b''.join(json.dumps(m).encode()+b'\0' for m in messages)
    os.write(b,frames); os.close(b)
    relay(a,d,forward);os.close(d)
    actual=os.read(c,65536);os.close(a);os.close(c)
    assert actual==frames, 'observer edited/dropped real transport bytes'

url='http://redaction.invalid/preview/a/?clickTrial=21&token=not-real'
check(tap.to_chrome,[{'id':1,'sessionId':'s','method':'Page.navigate','params':{'url':url}},
                    {'id':2,'sessionId':'s','method':'Input.dispatchMouseEvent','params':{'type':'mousePressed','x':42}},
                    {'id':3,'sessionId':'s','method':'Input.dispatchMouseEvent','params':{'type':'mouseReleased','x':42}}])
check(tap.from_chrome,[{'sessionId':'s','method':'Page.frameNavigated','params':{'frame':{'url':url}}},
                       {'sessionId':'s','method':'Page.frameNavigated','params':{'frame':{'url':url,'parentId':'p'}}},
                       {'id':2,'sessionId':'s','result':{}},
                       {'id':3,'sessionId':'s','error':{'code':-32000,'message':url}}])
assert rows==[('navigate',21,{'fixture':True}),('mouse',21,{'action':'mousePressed'}),
              ('mouse',21,{'action':'mouseReleased'}),('commit',21,{'fixture':True}),
              ('mouse_reply',21,{'action':'mousePressed','error_code':None}),
              ('mouse_reply',21,{'action':'mouseReleased','error_code':-32000})],rows
assert 'redaction.invalid' not in json.dumps(rows)
print('CLICK_PIPE exact_bytes top_frame_only selected_numeric_events redaction=ok')
