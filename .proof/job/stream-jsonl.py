from pathlib import Path
import json
import sys
import time

run = Path(sys.argv[1])
files = [run / name for name in ('source.jsonl', 'observations.jsonl', 'stations.jsonl')]
expected = {'source','source-error','server','capture','machine','click-source','click-panel','click-picture','click-audio-picture','click-video-health','click-wire','click-instrument-error','click-ws','click-server-tabs','click-client-log','click-block','click-control','click-result','click-summary','click-proof-open'}
block, variant = sys.argv[2:4]
stop = run / 'stream.done'
handles = {}
invalid = False
last_load = 0
while True:
    if time.monotonic() - last_load>=1:
        last_load = time.monotonic()
        job_cpu = Path('/sys/fs/cgroup/cpu.stat')
        data = dict(station='machine', block=block, version=variant, epochMs=time.time_ns()//1_000_000,
            loadavg=Path('/proc/loadavg').read_text().split()[:4],
            cgroupCpu=job_cpu.read_text().splitlines() if job_cpu.is_file() else None)
        print(json.dumps(data,separators=(',',':')),flush=True)
    for path in files:
        if path not in handles:
            if not path.is_file():
                continue
            handles[path] = path.open('rb')
        handle = handles[path]
        while True:
            offset = handle.tell()
            ln = handle.readline()
            if not ln.endswith(b'\n'):
                handle.seek(offset)
                break
            try:
                row = json.loads(ln)
                if row.get('station') not in expected:
                    raise ValueError('station')
            except (ValueError, AttributeError) as error:
                invalid = True
                print(f'STREAM invalid {path.name} offset={offset} class={type(error).__name__}', flush=True)
            else:
                row.update(block=block, version=variant)
                print(json.dumps(row, separators=(',', ':')), flush=True)
    if stop.is_file():
        break
    time.sleep(.15)
for handle in handles.values():
    handle.close()
if invalid:
    raise SystemExit(1)
