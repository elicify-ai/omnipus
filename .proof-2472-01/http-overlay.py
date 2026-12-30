"""Instrument first write and completion for API GETs; leave WS/stream endpoints alone."""
from pathlib import Path
import json
import sys

source, scratch, kit = (Path(s).resolve() for s in sys.argv[1:])
rel='pkg/channels/manager.go'
file=(source/rel).read_text()
anchor='Handler:      m.mux,'
if file.count(anchor)!=1:
    raise SystemExit('Exact server handler anchor not found')
server=scratch/'timed-server.go'
server.write_text(file.replace(anchor,'Handler:      proof2472HTTP(m.mux),'))
writer=scratch/'timed-writer.go'
writer.write_bytes((kit/'writer.go.txt').read_bytes())
(scratch/'overlay.json').write_text(json.dumps({'Replace':{str(source/rel):str(server),str(source/'pkg/channels/zz_quiet2472_writer.go'):str(writer)}}))
