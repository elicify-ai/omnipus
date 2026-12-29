from pathlib import Path
import json
import os
import re
import sys
import time

run, results = map(Path, sys.argv[1:3])
block = sys.argv[3]
flags = {'--mute-audio', '--disable-audio-output', '--headless', '--headless=new',
         '--use-fake-device-for-media-stream', '--disable-background-timer-throttling'}
private = re.compile(r'(token|password|secret|authorization|cookie|credential|api[-_]?key)', re.I)


def tryread(path):
    try:
        return path.read_text().splitlines()
    except (OSError, UnicodeError):
        return None


def protect(args):
    result=[]
    hide=False
    for a in args:
        if hide or '://' in a or private.search(a) or '/preview/' in a:
            result.append(a.partition('=')[0]+'=<redacted>' if a.startswith('--') and '=' in a else '<redacted>')
            hide=a.startswith('--') and '=' not in a and bool(private.search(a))
        else:
            result.append(a)
            hide=False
    return result


def browsers(unix):
    processes={}
    for proc in Path('/proc').iterdir():
        if not proc.name.isdecimal(): continue
        try:
            args=proc.joinpath('cmdline').read_bytes().decode(errors='replace').rstrip('\0').split('\0')
            ppid=int(proc.joinpath('stat').read_text().rsplit(')',1)[1].split()[1])
        except (OSError,ValueError,IndexError): continue
        if not args or Path(args[0]).name not in {'chrome','chromium','chrome-headless-shell'}: continue
        processes[int(proc.name)]=(proc,args,ppid)
    front=[]
    for pid,(proc,args,_) in processes.items():
        if any(a.startswith('--type=') for a in args): continue
        profile=next((x.partition('=')[2] for x in args if x.startswith('--user-data-dir=')), '')
        if not profile.startswith(str(run)+'/'): continue
        name=Path(profile).name
        role='listener' if re.search(r'playwright.*profile',name) else 'managed' if (
              '/omnipus-home/' in profile or name.startswith('omnipus-cdppipe-')) else 'unknown'
        children={pid}
        while True:
            more=children | {i for i,(_,_,parent) in processes.items() if parent in children}
            if more == children: break
            children=more
        endpoints=set()
        for child in children:
            try:
                for fd in processes[child][0].joinpath('fd').iterdir():
                    try: target=os.readlink(fd)
                    except OSError: continue
                    if target.startswith('/dev/snd/'): endpoints.add(target)
                    if target.startswith('socket:[') and target[8:-1] in unix: endpoints.add(unix[target[8:-1]])
            except OSError: continue
        front.append({'pid':pid,'role':role,'argv':protect(args),'audio_flags':sorted(set(args)&flags), 'audio_fds':sorted(endpoints)})
    return front


began=False
with (results/'machine.jsonl').open('x') as out:
    while True:
        snd=Path('/dev/snd')
        unix={}
        for row in tryread(Path('/proc/net/unix')) or []:
            parts=row.split(maxsplit=7)
            if len(parts)==8:
                if 'pipewire-' in parts[-1]: unix[parts[6]]='pipewire-socket'
                elif '/pulse/' in parts[-1]: unix[parts[6]]='pulse-socket'
        sample=dict(station='machine',epochMs=time.time_ns()/1e6,load=tryread(Path('/proc/loadavg')),
            cpu=tryread(Path('/sys/fs/cgroup/cpu.stat')),cpuPressure=tryread(Path('/proc/pressure/cpu')),
            soundNodes=sorted(p.name for p in snd.iterdir()) if snd.is_dir() else [],
            kernelSoundCards=tryread(Path('/proc/asound/cards')),pulseEnvAvailable=bool(os.environ.get('PULSE_SERVER')),
            browsers=browsers(unix))
        print(json.dumps(sample,separators=(',',':')),file=out,flush=True)
        if not began and (run/'measurement.started').exists():
            print('MEASURING block='+block,flush=True)
            began=True
        if (run/'machine.done').exists(): break
        time.sleep(1)
