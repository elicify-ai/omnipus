"""Summarize recovery without treating an unpoisoned tab as a denominator."""
from collections import Counter
import json
from pathlib import Path
import statistics
import sys

ACTIONS = ('retry', 'close_open', 'reload', 'panel_reload', 'other_address', 'switch_back')
rows = {}
for line in Path(sys.argv[1]).read_text(errors='replace').splitlines():
    if line.startswith('CAUSE_WAYS_'):
        prefix, payload = line.split(' ', 1)
        rows.setdefault(prefix.removeprefix('CAUSE_WAYS_'), []).append(json.loads(payload))


def ms(numbers):
    if not numbers:
        return None
    return {'min': min(numbers), 'median': statistics.median(numbers), 'max': max(numbers)}


attempts = rows.get('ATTEMPT', [])
poisoned = [r for r in attempts if r['poisoned']]
assert len({r['trial'] for r in attempts}) == len(attempts), 'duplicate attempt'
assert [r['action'] for r in poisoned] == [ACTIONS[i % len(ACTIONS)] for i in range(len(poisoned))], 'recovery not rotated'
observed = rows.get('RECOVERY', [])
assert len({r['trial'] for r in observed}) == len(observed), 'duplicate recovery'
assigned = {r['trial']: r['action'] for r in poisoned}
assert all(r['trial'] in assigned and r['action'] == assigned[r['trial']] for r in observed), 'recovery without qualifying poison'
assert all(bool(r['success']) == (r['picture_ms'] is not None) for r in observed), 'picture proof mismatch'
per_action = {}
for label in ACTIONS:
    group = [r for r in observed if r['action'] == label]
    pictures = [r['picture_ms'] for r in group if r['success']]
    errors = Counter(s for r in group for s in r['errors'])
    per_action[label] = {'attempted': len(group), 'restored': len(pictures), 'picture_ms': ms(pictures), 'errors': errors}

coverage = all(x['attempted'] >= 12 for x in per_action.values())
print(json.dumps({'coverage_12_each': coverage, 'attempts': len(attempts), 'qualified': len(poisoned),
 'offsets': {o: {'attempted': sum(r['offset_ms'] == o for r in attempts), 'qualified': sum(r['offset_ms'] == o for r in poisoned)} for o in (0, 2, 5, 10)},
 'commit_minus_gum_ms': ms([r['commit_minus_gum_ms'] for r in poisoned]), 'actions': per_action,
 'unmeasured_assigned': len(poisoned)-len(observed), 'fixture_failures': rows.get('INVALID', []) + rows.get('RESET', []), 'terminal': rows.get('END', [])}, indent=2))
if not coverage or len(poisoned) != len(observed) or len(rows.get('END', [])) != 1:
    sys.exit(2)
