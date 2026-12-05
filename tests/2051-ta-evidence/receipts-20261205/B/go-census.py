"""Receipt integrity only; none of these expected names is a product oracle."""
import collections
import json
from pathlib import Path
import sys

ROOT = 'TestLockedSystemAgents_SkillOverridesReadOnlyAndNoSkillToolPolicy'
CHILDREN = [
    'instrument raw record reader sees a stored Skill allow',
    'editable control accepts the same skills-only envelope',
    'judge has no Skill override and refuses a skill-permission write',
    'plansupervisor has no Skill override and refuses a skill-permission write',
]
EXPECTED = [ROOT] + [ROOT + '/' + name.replace(' ', '_') for name in CHILDREN]


def inspect(text, raw):
    events, errors = [], []
    for line in text.splitlines():
        if line.startswith('{'):
            try:
                event = json.loads(line)
                assert isinstance(event, dict) and isinstance(event.get('Action'), str)
                events.append(event)
            except (ValueError, AssertionError):
                errors.append('malformed Go JSON event')
        elif line.strip() and not (len(line.strip()) == 40 and all(c in '0123456789abcdef' for c in line.strip())):
            errors.append('unexpected non-JSON test output: ' + line[:120])
    names = lambda action: [e['Test'] for e in events if e['Action'] == action and 'Test' in e]
    starts, passes, failures, skips = [names(action) for action in ('run', 'pass', 'fail', 'skip')]
    package_passes = sum(e['Action'] == 'pass' and 'Test' not in e for e in events)
    package_failures = sum(e['Action'] == 'fail' and 'Test' not in e for e in events)
    if int(raw) != 0:
        errors.append('raw go test exit is not zero')
    if collections.Counter(starts) != collections.Counter(EXPECTED):
        errors.append('not exactly the intended one root and four children, once each')
    if collections.Counter(passes) != collections.Counter(EXPECTED):
        errors.append('each required root/child did not pass exactly once')
    if failures or skips or package_failures:
        errors.append('failure/skip/package failure event exists')
    if package_passes != 1:
        errors.append('not exactly one package pass')
    return {'raw_exit': int(raw), 'valid': not errors, 'expected': EXPECTED, 'started': starts,
            'passed': passes, 'failed': failures, 'skipped': skips, 'package_passes': package_passes,
            'package_failures': package_failures, 'errors': errors}


def instrument():
    good = ([{'Action': 'run', 'Test': n} for n in EXPECTED] +
            [{'Action': 'pass', 'Test': n} for n in EXPECTED] + [{'Action': 'pass'}])
    render = lambda rows: '\n'.join(json.dumps(e) for e in rows)
    assert inspect(render(good), 0)['valid'], 'positive witness rejected'
    probes = [
        ('zero-collection', [{'Action': 'pass'}], 0),
        ('missing-child', [e for e in good if e.get('Test') != EXPECTED[-1]], 0),
        ('skipped-child', good + [{'Action': 'skip', 'Test': EXPECTED[-1]}], 0),
        ('extra-root', good + [{'Action': 'run', 'Test': 'TestOther'}, {'Action': 'pass', 'Test': 'TestOther'}], 0),
        ('masked-nonzero', good, 1), ('failed-child', good + [{'Action': 'fail', 'Test': EXPECTED[-1]}], 0),
        ('duplicate', good + good, 0), ('no-package-result', good[:-1], 0),
    ]
    for label, rows, raw in probes:
        assert not inspect(render(rows), raw)['valid'], 'false-green receipt accepted: ' + label
    return {'positive_witness_accepted': True, 'negative_receipts_rejected': [p[0] for p in probes], 'product_mutants': 0}


if sys.argv[1:] == ['--instrument']:
    print(json.dumps(instrument(), indent=2))
else:
    log, raw, output = sys.argv[1:]
    result = inspect(Path(log).read_text(), raw)
    result['log'] = log
    Path(output).write_text(json.dumps(result, indent=2) + '\n')
    print(json.dumps(result))
    sys.exit(0 if result['valid'] else 1)
