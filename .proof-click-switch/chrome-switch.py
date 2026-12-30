"""Treatment around the owned managed Chrome process; reuse the passive pipe observer."""
import json
import os
from pathlib import Path
import runpy
import signal
import sys
import time

FLAG='--allow-pre-commit-input'


def flags(argv): return [a for a in argv if a==FLAG or a.startswith(FLAG+'=')]


def argv_for(arm,argv):
    if arm not in ('off','on') or flags(argv): raise ValueError('unexpected preexisting switch or arm')
    return [argv[0],*([FLAG] if arm=='on' else []),*argv[1:]]


def actual(argv):
    if '--remote-debugging-pipe' not in argv: raise ValueError('not the managed Chrome parent')
    present=flags(argv)
    if present not in ([],[FLAG]): raise ValueError('unexpected switch syntax or count')
    return bool(present)


def record(path,row):
    fd=os.open(path,os.O_APPEND|os.O_CREAT|os.O_WRONLY|os.O_NOFOLLOW,0o600)
    try: os.write(fd,(json.dumps(row,separators=(',',':'))+'\n').encode())
    finally: os.close(fd)


def checked_spawn(arm,proof,program,argv,*args,**kwargs):
    expected=arm=='on'
    pid=os.posix_spawn(program,argv_for(arm,argv),*args,**kwargs)
    good=False
    try:
        proc=Path('/proc')/str(pid)
        chrome=Path(program).resolve().parent/'chrome'
        limit=time.monotonic()+3
        while time.monotonic()<limit:
            try:
                if (proc/'exe').readlink()==chrome:
                    observed=actual((proc/'cmdline').read_bytes().decode('utf-8','surrogateescape').split('\0'))
                    if observed!=expected: raise ValueError('real Chrome switch state disagrees with arm')
                    record(proof,dict(arm=arm,at=time.time_ns()//1_000_000,verified=True,allow_pre_commit_input=observed))
                    good=True
                    return pid
            except (FileNotFoundError,ProcessLookupError):
                pass
            time.sleep(.005)
        raise ValueError('could not attest real Chrome parent argv')
    finally:
        if not good:
            record(proof,dict(arm=arm,at=time.time_ns()//1_000_000,verified=False))
            try: os.kill(pid,signal.SIGTERM)
            except ProcessLookupError: pass
            os.waitpid(pid,0)


def main(arm,proof,prior_tap,relay,log,argv):
    previous=runpy.run_path(prior_tap)['main']
    class SpawnObserver:
        def __getattr__(self,key): return getattr(os,key)
        def posix_spawn(self,*a,**kw): return checked_spawn(arm,proof,*a,**kw)
    previous.__globals__['os']=SpawnObserver()
    return previous(log,relay,argv)


if __name__=='__main__':
    sys.exit(main(*sys.argv[1:6],sys.argv[6:]))
