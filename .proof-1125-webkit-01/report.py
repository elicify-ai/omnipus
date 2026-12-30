"""Read only Playwright reports and retained trace events, never raw log dumps."""
import base64
import json
from pathlib import Path
import sys
import zipfile

SIGNATURE = 'WebKit encountered an internal error'
PROJECT = 'isolation-webkit'
SPEC = 'tests/e2e/preview-isolation-webserve.spec.ts'
SKIPS = ('S-2.1: Mode 1 (Chromium/Firefox)', 'S-2.2: Mode 1 (Chromium/Firefox)',
         'S-8.1 (Chromium/Firefox):')
VERSIONS = ('1.61.1', '1.66.1')


def cases(suites, parents=()):
    for suite in suites:
        path = (*parents, suite['title'])
        for spec in suite.get('specs', []):
            if spec['file'] not in (SPEC, Path(SPEC).name) or len(spec['tests']) != 1:
                raise ValueError(f'unexpected collection: {spec["file"]} {spec["title"]}')
            yield ' › '.join((*path, spec['title'])), spec['title'], spec['tests'][0]
        yield from cases(suite.get('suites', []), path)


def trace_hit(path):
    with zipfile.ZipFile(path) as trace:
        for name in trace.namelist():
            if not name.endswith(('.network', '.trace')):
                continue
            with trace.open(name) as stream:
                for line in stream:
                    if SIGNATURE.encode() in line:
                        # Only trace event streams, never resource payloads/source files.
                        return True
    return False


def stdio(row):
    for entry in row.get('stdout', []) + row.get('stderr', []):
        yield entry['text'] if 'text' in entry else base64.b64decode(entry['buffer']).decode(errors='replace')


def assess(report, rc, launch):
    errors = report['errors']
    if errors:
        raise ValueError('Playwright runner: ' + json.dumps(errors, ensure_ascii=False))
    if report['config']['workers'] != 1:
        raise ValueError('Playwright did not use one worker')
    rows = []
    existing_skips = set()
    spec_names = set()
    for title, short, test in cases(report['suites']):
        if title in spec_names or test['projectName'] != PROJECT or len(test['results']) != 1:
            raise ValueError(f'not one WebKit result per title: {title}')
        spec_names.add(title)
        result, = test['results']
        status = result['status']
        if result['retry'] != 0:
            raise ValueError(f'unexpected retry: {title}')
        skip = next((prefix for prefix in SKIPS if short.startswith(prefix)), None)
        if status == 'skipped' and skip and skip not in existing_skips:
            existing_skips.add(skip)
        elif status not in ('passed', 'failed', 'timedOut') or skip:
            raise ValueError(f'unexpected status {status}: {title}')
        texts = [e.get('message') or e.get('value') or e.get('stack') or str(e)
                 for e in result.get('errors', [])]
        hit = any(SIGNATURE in text for text in (*texts, *stdio(result)))
        sources = []
        if hit:
            sources.append('test-log')
        traces = [launch / a['path'] for a in result.get('attachments', []) if a['name'] == 'trace']
        if status == 'passed' and not traces:
            raise ValueError(f'no retained trace for passed test: {title}')
        if any(trace_hit(path) for path in traces):
            sources.append('trace')
        outcome = 'failed' if status == 'timedOut' else status
        rows.append(dict(title=title, result=outcome, crash=bool(sources), sources=sources,
                         trace='retained' if traces else 'none',
                         error=('\n'.join(texts) or status) if outcome == 'failed' else None))
    stats = report['stats']
    passed = sum(row['result'] == 'passed' for row in rows)
    failed = sum(row['result'] == 'failed' for row in rows)
    if (len(rows) != 12 or existing_skips != set(SKIPS) or
            (stats['expected'], stats['unexpected'], stats['skipped'], stats['flaky']) !=
            (passed, failed, len(SKIPS), 0) or rc != (1 if failed else 0)):
        raise ValueError(f'incomplete or inconsistent WebKit result: {stats}, exit={rc}, rows={len(rows)}')
    return rows


def repeat(version, number, run, launch, rc):
    try:
        report = json.loads((run / 'playwright.json').read_text())
        rows = assess(report, rc, launch)
    except (OSError, KeyError, TypeError, ValueError, zipfile.BadZipFile) as exc:
        if not (run / 'playwright.json').exists():
            # Surface only diagnostic lines (with a bounded number), not the raw log.
            with (run / 'console.log').open(errors='replace') as log:
                for line in [line.rstrip() for line in log if any(key in line.lower() for key in
                             ('error:', 'error [', 'failed', 'cannot', 'missing', 'blocked:'))][-10:]:
                    print(f'DIAGNOSTIC {line}', flush=True)
        print(f'UNMEASURED version={version} repeat={number:02} exit={rc}: {exc}', flush=True)
        return 2
    for row in rows:
        print(f'CASE version={version} repeat={number:02} result={row["result"]} '
              f'crash={"yes" if row["crash"] else "no"} sources={",".join(row["sources"]) or "-"} '
              f'title={json.dumps(row["title"], ensure_ascii=False)}')
        if row['result'] == 'failed' and not row['crash']:
            print(f'OTHER-FAIL version={version} repeat={number:02} '
                  f'title={json.dumps(row["title"], ensure_ascii=False)} '
                  f'error={json.dumps(row["error"], ensure_ascii=False)}')
    with (run / 'classified.json').open('x') as out:
        json.dump(dict(version=version, repeat=number, rows=rows), out)
    return 0


def summary(root, first, last):
    results = {}
    for path in root.rglob('r*-*/classified.json'):
        data = json.loads(path.read_text())
        key = data['version'], data['repeat']
        if key in results:
            raise ValueError(f'duplicate repeat: {key}')
        results[key] = data['rows']
    complete = True
    red = False
    for version in VERSIONS:
        measured = [results[(version, i)] for i in range(first, last+1) if (version, i) in results]
        cases_flat = [row for rows in measured for row in rows]
        missing = last-first+1-len(measured)
        crashes = sum(any(row['crash'] for row in rows) for rows in measured)
        failed_without_hit = sum(row['result'] == 'failed' and not row['crash'] for row in cases_flat)
        failed = sum(row['result'] == 'failed' for row in cases_flat)
        print(f'SUMMARY version={version} measured_repeats={len(measured)}/{last-first+1} '
              f'unmeasured={missing} crash_repeats={crashes} '
              f'crash_cases={sum(row["crash"] for row in cases_flat)} '
              f'other_failed_cases={failed_without_hit} failed_cases={failed} '
              f'passed_cases={sum(row["result"] == "passed" for row in cases_flat)} '
              f'existing_skips={sum(row["result"] == "skipped" for row in cases_flat)}', flush=True)
        complete &= not missing
        red |= bool(crashes or failed)
    return 2 if not complete else int(red)


if __name__ == '__main__':
    cmd, *args = sys.argv[1:]
    if cmd == 'repeat':
        version, number, run, launch, rc = args
        sys.exit(repeat(version, int(number), Path(run), Path(launch), int(rc)))
    if cmd == 'summary':
        root, first, last = args
        sys.exit(summary(Path(root), int(first), int(last)))
    raise SystemExit(f'unknown command: {cmd}')
