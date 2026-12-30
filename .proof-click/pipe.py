#!/usr/bin/env python3
"""Equal passive tap for both real Chrome pipes; never inject or expose packets."""
import json
import os
import re
import runpy
import signal
import sys
import threading
import time

CHROME='/usr/bin/google-chrome'
TRIAL=re.compile(r'[?&]clickTrial=([1-9]\d{0,3})(?:[&#]|$)')


def trial(url):
    m=TRIAL.search(url) if isinstance(url,str) and '/preview/' in url else None
    if not m:
        return None
    n=int(m[1])
    return n if 1<=n<=1023 else None


class Tap:
    def __init__(self,emit):
        self.emit=emit
        self.sessions={}
        self.targets={}
        self.waiting={}

    def to_chrome(self,frame):
        if b'Input.dispatchMouseEvent' not in frame and b'Page.navigate' not in frame:
            return False
        m=json.loads(frame)
        method,params,session=m.get('method'),m.get('params',{}),m.get('sessionId')
        if method=='Page.navigate' and session:
            n=trial(params.get('url'))
            previous=self.sessions.get(session)
            if n is not None:
                self.sessions[session]=n
            if n is not None or previous is not None:
                self.emit('navigate',n if n is not None else previous,fixture=n is not None)
        if method=='Input.dispatchMouseEvent' and params.get('type') in ('mousePressed','mouseReleased'):
            # Keep the association only in memory. Publish a local ordinal, never
            # a CDP ID, target ID, coordinates, URL or native error message.
            n=self.sessions.get(session)
            command=(session,m.get('id'))
            self.waiting[command]=(n,params['type'])
            self.emit('mouse',n,action=params['type'])
        return False

    def from_chrome(self,frame):
        if not any(x in frame for x in (b'"id"',b'Page.frameNavigated',b'Target.attachedToTarget',b'Target.detachedFromTarget',b'Target.targetInfoChanged')):
            return False
        m=json.loads(frame)
        method,params,session=m.get('method'),m.get('params',{}),m.get('sessionId')
        if method=='Target.attachedToTarget':
            info=params.get('targetInfo',{})
            attached=params.get('sessionId')
            if info.get('targetId') and attached:
                self.targets[info['targetId']]=attached
                n=trial(info.get('url'))
                if n is not None:
                    self.sessions[attached]=n
        elif method=='Target.targetInfoChanged':
            info=params.get('targetInfo',{})
            attached=self.targets.get(info.get('targetId'))
            n=trial(info.get('url'))
            if n is not None and attached:
                self.sessions[attached]=n
        elif method=='Target.detachedFromTarget':
            self.sessions.pop(params.get('sessionId'),None)
            self.targets.pop(params.get('targetId'),None)
        elif method=='Page.frameNavigated' and session:
            info=params.get('frame',{})
            if not info.get('parentId'):
                n=trial(info.get('url'))
                previous=self.sessions.get(session)
                if n is not None:
                    self.sessions[session]=n
                if n is not None or previous is not None:
                    self.emit('commit',n if n is not None else previous,fixture=n is not None)
        if m.get('id') is not None:
            command=(session,m['id'])
            saved=self.waiting.pop(command,None)
            if saved is not None:
                n,action=saved
                error=m.get('error',{}).get('code')
                self.emit('mouse_reply',n,action=action,error_code=error if type(error) is int else None)
        return False


def main(log,base,argv):
    if '--remote-debugging-pipe' not in argv:
        os.execv(CHROME,[CHROME,*argv])
    if any(arg.startswith('--remote-debugging-port') for arg in argv):
        return 78
    relay=runpy.run_path(base)['relay']
    fd=os.open(log,os.O_APPEND|os.O_CREAT|os.O_WRONLY|os.O_NOFOLLOW,0o600)

    def emit(kind,n,**extra):
        data=dict(kind=kind,at=time.time_ns()//1_000_000,trial=n,**extra)
        os.write(fd,(json.dumps(data,separators=(',',':'))+'\n').encode())

    inbound,send=os.pipe()
    receive,outbound=os.pipe()
    dup,close=os.POSIX_SPAWN_DUP2,os.POSIX_SPAWN_CLOSE
    actions=[(dup,inbound,3),(dup,outbound,4),*((close,f) for f in (fd,inbound,send,receive,outbound))]
    child=os.posix_spawn(CHROME,[CHROME,*argv],os.environ,file_actions=actions)
    os.close(inbound); os.close(outbound)
    finished=threading.Event()
    tap=Tap(emit)
    emit('observer_ready',None)

    def observe(what):
        def safe(frame):
            try:
                what(frame)
            except (ValueError,TypeError,AttributeError,KeyError):
                emit('observer_decode_gap',None)
            return False
        return safe

    def bridge(src,dst,fn):
        try: relay(src,dst,observe(fn))
        except (OSError,ValueError): emit('observer_closed',None)
        finally: finished.set()

    signal.signal(signal.SIGTERM,lambda *_:finished.set())
    signal.signal(signal.SIGINT,lambda *_:finished.set())
    threading.Thread(target=bridge,args=(3,send,tap.to_chrome),daemon=True).start()
    threading.Thread(target=bridge,args=(receive,4,tap.from_chrome),daemon=True).start()
    finished.wait()
    try: os.kill(child,signal.SIGTERM)
    except ProcessLookupError: pass
    for _ in range(25):
        if os.waitpid(child,os.WNOHANG)[0]:
            return 0
        time.sleep(0.1)
    os.kill(child,signal.SIGKILL)
    os.waitpid(child,0)
    return 1


if __name__=='__main__':
    sys.exit(main(sys.argv[1],sys.argv[2],sys.argv[3:]))
