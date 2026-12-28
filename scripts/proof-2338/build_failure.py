#!/usr/bin/env python3
"""Allowlist the metadata that may leave a failed heavy-image build log."""

import re
import sys

STEP = re.compile(r"#([1-9][0-9]{0,3}) \[(spa-builder|go-builder|stage-[0-9]{1,2}) "
                  r"([1-9][0-9]{0,2})/([1-9][0-9]{0,2})\] "
                  r"(ADD|ARG|COPY|ENV|EXPOSE|FROM|HEALTHCHECK|LABEL|RUN|USER|VOLUME|WORKDIR)(?: .*)?")
FAILURE = re.compile(r"#([1-9][0-9]{0,3}) ERROR: (.*)")
LOCATION = re.compile(r"Dockerfile\.heavy(?:\.before)?:([1-9][0-9]{0,3})")
EXIT = re.compile(r"did not complete successfully: exit code: ([1-9][0-9]{0,2})$")
UNKNOWN = "unknown"


def diagnostic(log):
    steps = {}
    failures = set()
    locations = set()
    for line in log.splitlines():
        if m := STEP.fullmatch(line):
            number, stage, index, total, instruction = m.groups()
            if int(index) <= int(total):
                steps.setdefault(number, set()).add(f"[{stage} {index}/{total}] {instruction}")
        elif m := FAILURE.fullmatch(line):
            failures.add(m.groups())
        elif m := LOCATION.fullmatch(line):
            locations.add(m[1])
    step = location = code = UNKNOWN
    if len(failures) == 1:
        number, detail = next(iter(failures))
        if len(steps.get(number, ())) == 1:
            step = next(iter(steps[number]))
            if len(locations) == 1:
                location = next(iter(locations))
            if (m := EXIT.search(detail)) and int(m[1]) <= 255:
                code = m[1]
    return f"Image build FAIL step={step} line={location} exit={code}"


if __name__ == '__main__':
    print(diagnostic(sys.stdin.read()))
