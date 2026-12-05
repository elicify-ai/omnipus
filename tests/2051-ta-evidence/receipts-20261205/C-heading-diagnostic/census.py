import base64
import json
from pathlib import Path
import sys

job = Path('/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic')
out = job / 'results'
mode, raw = sys.argv[1:]
raw = int(raw)
report = json.loads((out / ('collection.json' if mode == 'collection' else 'playwright.json')).read_text())

def flatten(suites):
    for suite in suites:
        yield from suite.get('specs', [])
        yield from flatten(suite.get('suites', []))

specs = list(flatten(report.get('suites', [])))
assert len(specs) == 1 and not report.get('errors'), 'not exactly one successfully collected diagnostic'
assert specs[0]['title'] == 'C diagnostic: unchanged openPage then default, root12 and root14 heading evidence'
tests = specs[0]['tests']
assert len(tests) == 1 and tests[0]['expectedStatus'] == 'passed'
result = {'mode': mode, 'raw_exit': raw, 'collected': 1, 'product_pass_claimed': False}
if mode == 'collection':
    assert raw == 0
else:
    attempts = tests[0]['results']
    assert len(attempts) == 1 and attempts[0]['retry'] == 0
    status = attempts[0]['status']
    assert status in ('passed', 'failed'), 'skip/timeout/interruption is not a complete diagnostic'
    assert (raw == 0 and status == 'passed') or (raw == 1 and status == 'failed')
    attachments = attempts[0].get('attachments', [])
    versions = [a for a in attachments if a['name'] == 'F24-exact-version-setup-only']
    assert len(versions) == 1
    receipt = json.loads(base64.b64decode(versions[0]['body'])) if versions[0].get('body') else json.loads(Path(versions[0]['path']).read_text())
    assert receipt['candidate'] == receipt['served']['build_sha'] == 'bac363a91e01b2641fc7f44608b0c90bbe3aed85'
    assert receipt['binary_sha256'] == '1266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266'
    diagnostic = json.loads((out / 'diagnostic.json').read_text())
    assert [r['label'] for r in diagnostic['captures']] == ['default-root', 'root-12', 'root-14', 'default-restored']
    for label in ('default-root', 'root-12', 'root-14', 'default-restored'):
        for suffix in ('.dom.json', '.aria.yml', '.png'):
            assert (out / (label + suffix)).is_file(), label + suffix
    assert diagnostic['originalAssertionChanged'] is False
    assert diagnostic['productPassClaimed'] is False
    if diagnostic['originalOpenPage']['outcome'] == 'failed':
        assert raw == 1 and 'native page required' in diagnostic['originalOpenPage']['message']
    else:
        assert raw == 0
    result.update({'executed': 1, 'status': status, 'retry': 0, 'version': receipt, 'diagnostic': diagnostic})
(out / (mode + '-census.json')).write_text(json.dumps(result, indent=2) + '\n')
print(json.dumps(result))
