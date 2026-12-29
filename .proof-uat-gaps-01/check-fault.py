#!/usr/bin/env python3
"""Require one real failure at the new assertion, with its measurement."""
import json
from pathlib import Path
import re
import sys

GAP = "scroll presentation longest pause must be at most 500 ms"
RATE = "scroll presentation rate must be at least 13.5 shown fps"
POSITION = "target click X error exceeds 2 page pixels"
CASES = {
    "freeze-1s-middle": ("UAT-13 —", GAP, ">", 500),
    "fps-below": ("UAT-13 —", RATE, "<", 13.5),
    "click-off-12": ("UAT-14 —", POSITION, ">", 2),
}
NUMBER = r"-?\d+(?:\.\d+)?"
ANSI = re.compile(r"\x1b\[[0-9;]*m")


def require(condition, reason):
    if not condition:
        raise SystemExit(f"FAULT_PROOF_FAILED: {reason}")


def rows(suites):
    for suite in suites:
        for spec in suite.get("specs", []):
            yield from ((spec["title"], test) for test in spec.get("tests", []))
        yield from rows(suite.get("suites", []))


def main():
    fault, exit_code, report = sys.argv[1:]
    prefix, assertion, comparison, boundary = CASES[fault]
    require(exit_code == "1", f"{fault}: wanted raw Playwright exit 1, got {exit_code}")
    data = json.loads(Path(report).read_text())
    require(not data.get("errors"), f"{fault}: global Playwright errors: {data.get('errors')}")
    stats = data.get("stats", {})
    expected_stats = {"unexpected": 1, "expected": 0, "skipped": 0, "flaky": 0}
    require(all(stats.get(k) == v for k, v in expected_stats.items()), f"{fault}: wrong totals: {stats}")
    selected = list(rows(data.get("suites", [])))
    require(len(selected) == 1, f"{fault}: wrong row count: {len(selected)}")
    title, test = selected[0]
    require(title.startswith(prefix) and test.get("status") == "unexpected" and test.get("expectedStatus") == "passed", f"{fault}: wrong row or result: {title}")
    attempts = test.get("results", [])
    require(len(attempts) == 1, f"{fault}: wrong attempt count: {len(attempts)}")
    result = attempts[0]
    require(result.get("status") == "failed" and result.get("retry") == 0, f"{fault}: not a single assertion failure")
    errors = result.get("errors", [])
    require(len(errors) == 1, f"{fault}: wanted exactly one error, got {len(errors)}")
    error = ANSI.sub("", errors[0].get("message", ""))
    require(error.splitlines()[0:1] == [f"Error: {assertion}"], f"{fault}: wrong assertion: {error}")
    received = re.search(rf"(?m)^Received:\s*({NUMBER})\s*$", error)
    require(received, f"{fault}: no numeric received value: {error}")
    value = float(received[1])
    require(value > boundary if comparison == ">" else value < boundary, f"{fault}: {value} does not violate {boundary}")
    stdout = ANSI.sub("", "".join(entry.get("text", "") for entry in result.get("stdout", [])))
    if fault == "click-off-12":
        receipt = re.search(rf"target-click-position: aimed \([^)]+\), received \([^)]+\), dx=({NUMBER}), dy=({NUMBER}) page pixels", stdout)
        require(receipt and abs(float(receipt[1])) == value, f"{fault}: no matching printed click differences")
    else:
        receipt = re.search(rf"scroll-presentation: ({NUMBER}) shown fps, longest pause ({NUMBER}) ms", stdout)
        metric = 2 if fault == "freeze-1s-middle" else 1
        require(receipt and abs(float(receipt[metric]) - value) < 0.006, f"{fault}: no matching printed presentation measurements")
    print(f"FAULT_PROOF_OK {fault}: {assertion}; received={value}; {receipt[0]}")


if __name__ == "__main__":
    main()
