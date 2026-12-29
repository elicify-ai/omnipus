"""Private log decoder. Publish only validated fields, never an original log line."""
from datetime import datetime
import json
from pathlib import Path
import re

ANSI = re.compile(r'\x1b\[[0-?]*[ -/]*[@-~]')
ISO = re.compile(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)')
FIELDS = re.compile(r'\b(\w+)=((?:"(?:\\.|[^"\\])*")|[^\s]+)')
TARGET = re.compile(r'[0-9a-fA-F]{32}')


def number(x):
    if type(x) is int:
        return x
    if isinstance(x,str) and x.strip('"').isdigit():
        return int(x.strip('"'))
    return None


def boolean(x):
    if type(x) is bool:
        return x
    return {'true':True,'false':False}.get(x.strip('"').lower()) if isinstance(x,str) else None


def target(x):
    return x.strip('"') if isinstance(x,str) and TARGET.fullmatch(x.strip('"')) else None


def parse(path):
    if not Path(path).is_file():
        return []
    result=[]
    with Path(path).open(errors='replace') as stream:
        for original in stream:
            if 'capture-ingest: recapture write' not in original and 'window_kept' not in original:
                continue
            line=ANSI.sub('',original.strip())
            try:
                fields=json.loads(line)
                if 'fields' in fields and isinstance(fields['fields'],dict):
                    fields=fields|fields['fields']
            except json.JSONDecodeError:
                fields=dict(FIELDS.findall(line))
            if not isinstance(fields,dict):
                continue
            request='capture-ingest: recapture write' in line
            wall=number(fields.get('wall_ms' if request else 'diag_wall_ms'))
            if wall is None:
                stamp=ISO.search(line)
                wall=int(1000*datetime.fromisoformat(stamp.group()).timestamp()) if stamp else None
            ident=target(fields.get('target_id' if request else 'diag_target_id'))
            if wall is None:
                continue
            if request:
                result.append({'kind':'recording','wall':wall,'target':ident,'generation':number(fields.get('generation')),
                               'width':number(fields.get('width')),'height':number(fields.get('height')),'sent':boolean(fields.get('sent'))})
            else:
                result.append({'kind':'viewport','wall':wall,'target':ident,'kept':boolean(fields.get('window_kept')),
                               **{k:number(fields.get(k)) for k in ('requested_width','requested_height','actual_width','actual_height')}})
    return result
