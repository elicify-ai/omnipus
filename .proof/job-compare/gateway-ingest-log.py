"""Read private gateway output and emit only redacted capture-ingest records."""
from datetime import datetime
from pathlib import Path
import json
import re
import sys

path, block = Path(sys.argv[1]), sys.argv[2]
ansi = re.compile(r'\x1b\[[0-?]*[ -/]*[@-~]')
time_iso = re.compile(r'\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})')
fields = ('generation','target_id','epoch','wall_ms','reason','error')
secret = re.compile(r'(?i)\b(?:browsing_key|token|password|authorization|cookie|secret)\s*[:=]\s*(?:"(?:\\.|[^"\\])*"|\S+)')
url = re.compile(r'(?i)\b(?:https?|wss?)://[^\s"\']+')


def clean(s):
    return url.sub('[URL]',secret.sub('[redacted]',str(s))).replace('\r',' ').replace('\n',' ')[:1000]


def milliseconds(s):
    m=time_iso.search(s)
    return int(1000*datetime.fromisoformat(m.group()).timestamp()) if m else None


if not path.is_file():
    print(f'CAPTURE_INGEST_OPEN {block} gateway log missing',flush=True)
    raise SystemExit(2)
count=0
for line in path.open(errors='replace'):
    if 'capture-ingest:' not in line:
        continue
    line = ansi.sub('',line.strip())
    try:
        raw = json.loads(line)
    except json.JSONDecodeError:
        msg = re.search(r'capture-ingest: [^=]+?(?=\s+\w+=|$)',line)
        if not msg:
            continue
        keys = re.findall(r'\b(\w+)=((?:"(?:\\.|[^"\\])*")|[^\s]+)',line[msg.end():])
        raw={**dict(keys),'message':msg.group(),'fallback_ms':milliseconds(line)}
    msg=raw.get('message',raw.get('msg',''))
    if not isinstance(msg,str) or not msg.startswith('capture-ingest:'):
        continue
    kept={k:clean(raw[k]) for k in fields if k in raw and raw[k] is not None}
    stamp=kept.get('wall_ms','').strip('"')
    epoch=int(stamp) if stamp.isdigit() else raw.get('fallback_ms') or milliseconds(str(raw.get('time','')))
    print(json.dumps(dict(station='server',event='capture_ingest_log',block=block,version='fixed',wall_ms=epoch,
                          message=clean(msg),fields=kept),separators=(',',':')),flush=True)
    count+=1
print(f'CAPTURE_INGEST_LOG {block} filtered_rows={count}',flush=True)
if not count:
    raise SystemExit(2)
