"""Count a proved stimulus independently of whether that attempt delivered a click."""
from pathlib import Path
import json
import sys

path = Path(sys.argv[1])
found = []
if path.is_file():
    with path.open() as stream:
        for line in stream:
            r = json.loads(line)
            if r.get('station') in ('click-result','click-proof-open'):
                found.append(r)
if len(found) != 1:
    print(f'qualified=0 evidence=OPEN-result-count-{len(found)}')
else:
    row, = found
    proof = row['proof']
    print(f'qualified={int(proof["qualifies"] is True)} elapsed_ms={proof["elapsed"]} '
          f'prior_size_ack={proof["alreadyAnswered"]} outcome={row["outcome"]} '
          f'open_ack={proof["openAnswered"]} size_ack={proof["sizeAnswered"]} stage={row.get("stage","scored")}')
