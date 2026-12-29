#!/usr/bin/env python3
"""Strict five-repeat gate for the four restored browser-panel rows."""
import json
import sys

EXPECTED = [
    "UAT-13 \u2014",
    "UAT-14 \u2014",
    "UAT-15 (human half) \u2014",
    "UAT-15 (agent half) \u2014",
]

def main() -> int:
    path = sys.argv[1]
    with open(path, encoding="utf-8") as handle:
        data = json.load(handle)
    rows = []
    def walk(suites):
        for suite in suites:
            for spec in suite.get("specs", []) or []:
                title = spec.get("title", "")
                for test in spec.get("tests", []) or []:
                    rows.append((title, test))
            walk(suite.get("suites", []) or [])
    walk(data.get("suites", []) or [])
    groups = {}
    for title, test in rows:
        groups.setdefault(title, []).append(test)
    errors = []
    if len(groups) != 4:
        errors.append(f"expected 4 distinct titles, got {len(groups)}: {sorted(groups)}")
    for prefix in EXPECTED:
        matches = [title for title in groups if title.startswith(prefix)]
        if len(matches) != 1:
            errors.append(f"expected one title starting {prefix!r}, got {matches}")
    for title, tests in sorted(groups.items()):
        if len(tests) != 5:
            errors.append(f"{title}: expected 5 repeats, got {len(tests)}")
        for index, test in enumerate(tests):
            status = test.get("status")
            expected_status = test.get("expectedStatus")
            results = test.get("results", []) or []
            compact = [{"status": r.get("status"), "retry": r.get("retry")} for r in results]
            if status != "expected" or expected_status != "passed":
                errors.append(f"{title}[{index}]: status={status} expectedStatus={expected_status}")
            if compact != [{"status": "passed", "retry": 0}]:
                errors.append(f"{title}[{index}]: results={compact}")
    stats = data.get("stats", {}) or {}
    for key, want in (("expected", 20), ("unexpected", 0), ("flaky", 0), ("skipped", 0)):
        if stats.get(key) != want:
            errors.append(f"stats.{key}={stats.get(key)!r}, expected {want}")
    for title, tests in sorted(groups.items()):
        statuses = [t.get("status") for t in tests]
        print(f"CHECK {title}: repeats={len(tests)} statuses={statuses}")
    print(f"CHECK stats={json.dumps(stats, sort_keys=True)}")
    if errors:
        for error in errors:
            print(f"CHECK_FAIL {error}")
        return 1
    print("CHECK_PASS: 4 rows x 5 repeats, expected=20, unexpected=0, flaky=0, skipped=0, retry=0")
    return 0

if __name__ == "__main__":
    raise SystemExit(main())
