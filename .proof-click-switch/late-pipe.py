"""Passive Chrome pipe trace with run-local aliases. No CDP command is added."""
import json
import os
from pathlib import Path
import runpy
import time
import sys
import threading


class LinkedTap:
    def __init__(self,emit,trial):
        self.emit=emit; self.trial=trial; self.lock=threading.Lock()
        self.sessions={};self.targets={};self.links={};self.pictures={};self.pending={};self.serial=0

    @staticmethod
    def alias(table,key):
        if not isinstance(key,str) or not key:return None
        if key not in table:table[key]=len(table)+1
        return table[key]

    def log(self,kind,s,t=None,n=None,**extra):
        t=t or self.links.get(s)
        n=n if n is not None else self.pictures.get(s)
        self.emit(kind,n,session=self.alias(self.sessions,s),target=self.alias(self.targets,t),**extra)

    def to_chrome(self,frame):
        if b'Input.dispatchMouseEvent' not in frame and b'Page.navigate' not in frame:return False
        m=json.loads(frame);method=m.get('method');p=m.get('params',{});s=m.get('sessionId')
        with self.lock:
            if method=='Page.navigate':
                n=self.trial(p.get('url'))
                if n is not None:self.pictures[s]=n
                self.log('navigate',s,n=n,fixture=n is not None)
            if method=='Input.dispatchMouseEvent' and p.get('type') in ('mousePressed','mouseReleased'):
                self.serial+=1
                row=(self.serial,p['type'],s,self.links.get(s),self.pictures.get(s))
                self.pending[(s,m.get('id'))]=row
                self.log('mouse',s,command=row[0],action=row[1])
        return False

    def from_chrome(self,frame):
        if not any(k in frame for k in (b'"id"',b'Page.frameNavigated',b'Target.',b'Inspector.',b'Page.lifecycleEvent')):return False
        m=json.loads(frame);method=m.get('method');p=m.get('params',{});s=m.get('sessionId')
        with self.lock:
            if 'id' in m:
                key=(s,m['id']); row=self.pending.pop(key,None)
                if row is None and not s:
                    hits=[k for k in self.pending if k[1]==m['id']]
                    if len(hits)==1:row=self.pending.pop(hits[0])
                if row:
                    command,action,session,t,n=row
                    error=m.get('error',{}).get('code')
                    self.log('mouse_reply',session,t,n,command=command,action=action,error_code=error if type(error) is int else None)
            if method=='Target.attachedToTarget':
                info=p.get('targetInfo',{});attached=p.get('sessionId');t=info.get('targetId');n=self.trial(info.get('url'))
                if attached and t:
                    self.links[attached]=t
                    if n is not None:self.pictures[attached]=n
                    self.log('attach',attached,t,n,fixture=n is not None)
            elif method in ('Target.targetCreated','Target.targetInfoChanged'):
                info=p.get('targetInfo',{});t=info.get('targetId');n=self.trial(info.get('url'))
                found=next((k for k,v in self.links.items() if v==t),None) if t else None
                if found and n is not None:self.pictures[found]=n
                if n is not None or found:
                    self.log('target_created' if method.endswith('Created') else 'target_changed',found,t,n,fixture=n is not None)
            elif method in ('Target.detachedFromTarget','Target.targetDestroyed','Target.targetCrashed'):
                t=p.get('targetId');attached=p.get('sessionId') or (next((k for k,v in self.links.items() if v==t),None) if t else None)
                self.log({'Target.detachedFromTarget':'detach','Target.targetDestroyed':'target_destroyed','Target.targetCrashed':'target_crashed'}[method],attached,t)
            elif method in ('Inspector.targetCrashed','Inspector.targetReloadedAfterCrash','Inspector.detached',
                            'Inspector.targetUnresponsive','Inspector.targetResponsive','Page.unresponsive','Page.responsive'):
                self.log(method.split('.')[-1],s)
            elif method=='Page.frameNavigated':
                f=p.get('frame',{})
                if not f.get('parentId'):
                    n=self.trial(f.get('url'))
                    if n is not None:self.pictures[s]=n
                    self.log('commit',s,n=n,fixture=n is not None)
            elif method=='Page.lifecycleEvent' and p.get('name') in ('firstPaint','firstContentfulPaint'):
                self.log('chrome_paint',s,paint=p['name'])
        return False


def attest(pid,program,log):
    chrome=Path(program).resolve().parent/'chrome'; proc=Path('/proc')/str(pid)
    expected=(chrome,Path(program).resolve())
    until=time.monotonic()+3
    while time.monotonic()<until:
        try:
            if (proc/'exe').readlink() not in expected:
                time.sleep(.005);continue
            args=(proc/'cmdline').read_bytes().split(b'\0')
            if b'--remote-debugging-pipe' not in args: return
            flag=any(a==b'--disable-audio-output' or a.startswith(b'--disable-audio-output=') for a in args)
            row=dict(kind='chrome_argv',at=time.time_ns()//1_000_000,trial=None,disable_audio_output=flag)
            fd=os.open(log,os.O_APPEND|os.O_CREAT|os.O_WRONLY|os.O_NOFOLLOW,0o600)
            try:os.write(fd,(json.dumps(row,separators=(',',':'))+'\n').encode())
            finally:os.close(fd)
            return
        except (FileNotFoundError,ProcessLookupError):
            time.sleep(.005)


def main(log,base,original,argv):
    p=runpy.run_path(original)['main'];g=p.__globals__; parse=g['trial']
    g['Tap']=lambda emit:LinkedTap(emit,parse)
    class SpawnObserver:
        def __getattr__(self,key):return getattr(os,key)
        def posix_spawn(self,program,args,*rest,**kw):
            pid=os.posix_spawn(program,args,*rest,**kw)
            threading.Thread(target=attest,args=(pid,program,log),daemon=True).start()
            return pid
    g['os']=SpawnObserver()
    return p(log,base,argv)


if __name__=='__main__':
    sys.exit(main(*sys.argv[1:4],sys.argv[4:]))
