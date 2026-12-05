"""Check actual selected execution/version receipts; diagnostics are not C passes."""
import base64
import json
from pathlib import Path
import sys

JOB = Path('/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B')
BINARY_SHA = 'bac363a91e01b2641fc7f44608b0c90bbe3aed85'
BINARY_HASH = '1266738394366fd1bdd388c19828fc6bcce32b955d969ad8b5488ed872143266'
TITLES = {
    'probes': ['heading timing diagnostic: external-first', 'heading timing diagnostic: skills-tools-external'],
    'sc101': ['UXH-1 US-1 AC1 and FR-103: Omnipus tools lists every tool exactly once and no group is named by a raw core or system key'],
}


def flatten(suites):
    return [spec for suite in suites for spec in (suite.get('specs', []) + flatten(suite.get('suites', [])))]


def check(report, kind, mode, raw):
    errors = []
    specs = flatten(report.get('suites', []))
    tests = [test for spec in specs for test in spec.get('tests', [])]
    results = [r for t in tests for r in t.get('results', [])]
    titles = [s.get('title') for s in specs]
    if sorted(titles) != sorted(TITLES[kind]) or len(tests) != len(TITLES[kind]):
        errors.append('not the exact selected nonempty test census')
    if report.get('errors') or any(t.get('expectedStatus') != 'passed' for t in tests):
        errors.append('collection/report errors or unexpected expected-status')
    receipt = {'kind': kind, 'mode': mode, 'raw_exit': int(raw), 'titles': titles,
               'collected': len(specs), 'executed': len(results), 'errors': errors,
               'product_C_pass_claimed': False}
    if mode == 'collection':
        if int(raw) != 0:
            errors.append('collection raw exit nonzero')
        receipt['valid'] = not errors
        return receipt
    statuses = [r.get('status') for r in results]
    versions = []
    for r in results:
        for a in r.get('attachments', []):
            if a.get('name') == 'F24-exact-version-setup-only':
                value = json.loads(base64.b64decode(a['body'])) if a.get('body') else json.loads(Path(a['path']).read_text())
                versions.append(value)
                if (value.get('candidate') != BINARY_SHA or value.get('served', {}).get('build_sha') != BINARY_SHA or
                        value.get('binary_sha256') != BINARY_HASH):
                    errors.append('actual native version/binary differs from the honest old-C-binary pin')
    if int(raw) != 0 or statuses != ['passed'] * len(TITLES[kind]):
        errors.append('selected execution not green')
    if len(results) != len(TITLES[kind]) or any(r.get('retry') != 0 for r in results):
        errors.append('missing/extra/retried execution')
    if len(versions) != len(TITLES[kind]):
        errors.append('missing exact native version receipt')
    receipt.update({'statuses': statuses, 'versions': versions,
                    'execution_errors': [e for r in results for e in r.get('errors', [])]})
    if kind == 'probes':
        timings = []
        for key, tabs in [('external-first', ['External tools']),
                          ('skills-tools-external', ['Skills', 'Omnipus tools', 'External tools'])]:
            file = JOB / 'results/probes' / key / 'timing.json'
            if not file.is_file():
                errors.append('missing timing file: ' + key)
                continue
            timing = json.loads(file.read_text())
            timings.append(timing)
            if timing.get('requestedTabOrder') != tabs or len(timing.get('navigations', [])) != len(tabs):
                errors.append('not the commissioned complete tab sequence: ' + key)
            for i, navigation in enumerate(timing.get('navigations', [])):
                if navigation.get('cold') != (i == 0) or not navigation.get('tabSelected'):
                    errors.append('cold flag or actual tab selection missing: ' + key)
                if not navigation.get('samples') or navigation.get('timeToH1Ms') is None or navigation.get('navigationError'):
                    errors.append('incomplete timed observation: ' + key)
                for suffix in ('.dom.json', '.aria.yml', '.png'):
                    if not (file.parent / ('nav-' + str(i) + suffix)).is_file():
                        errors.append('missing actual capture: ' + key + suffix)
        receipt['timings'] = timings
    receipt['valid'] = not errors
    return receipt


def instrument():
    kind = 'sc101'
    good = {'suites': [{'specs': [{'title': TITLES[kind][0], 'tests': [{'expectedStatus': 'passed', 'results': []}]}]}]}
    assert check(good, kind, 'collection', 0)['valid']
    assert not check({'suites': []}, kind, 'collection', 0)['valid']
    assert not check(good, kind, 'execution', 0)['valid']
    assert not check(good, kind, 'collection', 1)['valid']
    print(json.dumps({'positive_collection_witness': True,
                      'rejected': ['zero-collection', 'no-execution-or-version', 'masked-nonzero'], 'product_mutants': 0}))


if sys.argv[1:] == ['--instrument']:
    instrument()
else:
    kind, mode, raw = sys.argv[1:]
    directory = JOB / 'results' / kind
    report = json.loads((directory / ('collection.json' if mode == 'collection' else 'playwright.json')).read_text())
    receipt = check(report, kind, mode, raw)
    (directory / (mode + '-census.json')).write_text(json.dumps(receipt, indent=2) + '\n')
    print(json.dumps(receipt))
    sys.exit(0 if receipt['valid'] else 1)
