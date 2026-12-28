#!/usr/bin/env python3
"""Run the real-Chrome tests outside pkg/tools/browser and judge each by name.

Usage: python3 scripts/chrome-tests-outside-browser.py must-pass|may-skip [--log FILE]

Without a Chrome these tests fail, except on linux/arm64, where Chrome for
Testing has no build and they skip. So a green arm64 job says nothing about
them, and another job has to:

  must-pass  the amd64 job: every listed test passes, no part of one skips.
  may-skip   the arm64 job: every listed test passes, or skips because the
             machine has no Chrome. The skipped ones are counted and named.

The names are in chrome-tests-outside-browser.txt;
check-browser-tests-gated.sh keeps that list equal to the code.
--log FILE judges a saved `go test -v` output and runs nothing.
"""

import argparse
from pathlib import Path
import re
import subprocess
import sys

LIST = Path(__file__).with_suffix('.txt')
# browserpages.NoChromeOnLinuxArm64 begins with this.
REASON = 'no Chrome on linux/arm64: '
COMMAND = ['go', 'test', '-v', '-tags', 'goolm,stdjson,s1seams', '-count=1', '-p', '1', '-timeout', '20m']


def listed():
    tests = {}
    for line in LIST.read_text(encoding='utf-8').splitlines():
        if line and not line.startswith('#'):
            package, name = line.split()
            if name in tests:
                raise SystemExit(f'{LIST.name}: {name} is there twice')
            tests[name] = package
    if not tests:
        raise SystemExit(f'{LIST.name} names no test')
    return tests


def run(tests):
    packages = [f'./{package}' for package in sorted(set(tests.values()))]
    command = [*COMMAND, '-run', '^(' + '|'.join(sorted(tests)) + ')$', *packages]
    process = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors='replace')
    lines = []
    for line in process.stdout:
        sys.stdout.write(line)
        lines.append(line)
    return process.wait(), ''.join(lines)


def judge(tests, log, may_skip):
    """Return (passed, skipped, problems). A skipped part counts as a skip of its test."""
    passed, failed, skipped, reasoned = set(), set(), set(), set()
    current = ''
    for line in log.splitlines():
        if started := re.match(r'=== (?:RUN|NAME|CONT)\s+(\S+)', line):
            current = started[1]
        elif result := re.match(r'\s*--- (PASS|FAIL|SKIP): (\S+) \(', line):
            top = result[2].split('/')[0]
            if result[1] == 'SKIP':
                skipped.add(result[2])
            elif result[1] == 'FAIL':
                failed.add(top)
            elif result[2] == top:
                passed.add(top)
        elif REASON in line:
            reasoned.add(current)
    tops = {part.split('/')[0] for part in skipped}
    problems = []
    for name in sorted(tests):
        if name in failed:
            problems.append(f'{tests[name]} {name}: failed')
        elif name in tops:
            if not may_skip:
                problems.append(f'{tests[name]} {name}: skipped, and this job must run it')
            elif other := sorted(p for p in skipped if p.split('/')[0] == name and p not in reasoned):
                problems.append(f'{tests[name]} {name}: skipped for another reason than a missing Chrome ({", ".join(other)})')
        elif name not in passed:
            problems.append(f'{tests[name]} {name}: no result, it did not run to its end')
    return sorted(passed & tests.keys() - tops - failed), sorted(tops & tests.keys()), problems


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('mode', choices=('must-pass', 'may-skip'))
    parser.add_argument('--log', type=Path)
    args = parser.parse_args()
    tests = listed()
    code, log = (0, args.log.read_text(encoding='utf-8', errors='replace')) if args.log else run(tests)
    passed, skipped, problems = judge(tests, log, args.mode == 'may-skip')
    print(f'\nReal-Chrome tests outside pkg/tools/browser: {len(tests)} listed, '
          f'{len(passed)} passed, {len(skipped)} skipped, {len(problems)} not in order')
    for name in skipped:
        print(f'  skipped: {tests[name]} {name}')
    for problem in problems:
        print(f'::error::{problem}')
    if code and not problems:
        print(f'::error::go test ended with {code} although every listed test is in order')
    return 1 if code or problems else 0


if __name__ == '__main__':
    sys.exit(main())
