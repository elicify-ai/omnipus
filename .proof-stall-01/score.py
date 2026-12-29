"""Score scored opens; infrastructure and incomplete evidence stay separate."""
from collections import Counter
from pathlib import Path
import json
import statistics
import sys

root = Path(sys.argv[1])
mode = sys.argv[2]
assert mode in ('final', 'interim')
versions = {v: [] for v in ('R', 'A')}
notes = []
for exitfile in sorted(root.glob('pair-*.exit')):
    block, v = exitfile.stem.split('-')[1:]
    result = int(exitfile.read_text())
    n = 0
    for line in exitfile.with_suffix('.log').read_text(errors='replace').splitlines():
        if line.startswith('STALL_ROW '):
            row = json.loads(line.removeprefix('STALL_ROW '))
            n += 1
            assert row['version'] == v and row['block'] == block and row['repeat'] == n
            status = row['status']
            if status == 'ok':
                assert row['offers'] and row['blue_ms'] is not None
            elif status == 'no_offer_no_picture':
                assert not row['offers'] and row['blue_ms'] is None and row['blank_ms'] is None
                assert row['observed_ms'] >= 34_000
            else:
                assert status in ('no_unique_picture', 'instrument_missing_offer')
            versions[v].append(row)
    if n == 0 or result != 0:
        notes.append({'version': v, 'block': block, 'exit': result, 'rows': n})

summary = {}
for v, rows in versions.items():
    count = dict(Counter(row['status'] for row in rows))
    ok = [r for r in rows if r['status'] == 'ok']
    summary[v] = dict(scored=len(rows)-count.get('instrument_missing_offer', 0), statuses=count,
                      median_offer_ms=statistics.median(r['offers'][0][0] for r in ok) if ok else None,
                      median_blue_ms=statistics.median(r['blue_ms'] for r in ok) if ok else None,
                      stalled=[r for r in rows if r['status'] != 'ok'])
complete = all(s['scored'] >= 60 and s['statuses'].get('ok', 0) > 0 and not s['statuses'].get('instrument_missing_offer', 0) for s in summary.values())
print(json.dumps({'coverage_qualified': complete, 'versions': summary, 'harness_errors': notes}, indent=2))
if mode == 'final' and (not complete or notes):
    sys.exit(2)
