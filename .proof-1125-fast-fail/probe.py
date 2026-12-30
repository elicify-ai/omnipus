"""Prepare two independent Go overlays and verify the exact test receipts."""

import json
from pathlib import Path
import re
import sys


SLOT = "CA F1: the first export must release the package-operation slot before the second export"
EARLY = "moving slow reader was cut before the route ceiling"


def prepare(out):
    faults = (
        ("slot-leak", "rest_packages_export.go", "\tdefer release()\n", "\t_ = release\n"),
        (
            "half-ceiling",
            "rest_packages_longop.go",
            "context.WithTimeout(r.Context(), o.Ceiling)",
            "context.WithTimeout(r.Context(), o.Ceiling/2)",
        ),
    )
    for name, leaf, old, new in faults:
        source = (Path("pkg/gateway") / leaf).resolve()
        original = source.read_text()
        if original.count(old) != 1:
            raise SystemExit(f"{name}: expected exactly one matching line")
        replacement = out / f"{name}-{leaf}"
        replacement.write_text(original.replace(old, new, 1))
        (out / f"{name}.json").write_text(json.dumps({"Replace": {str(source): str(replacement)}}))


def verify(kind, log, name):
    text = log.read_text(errors="replace")
    rows = re.findall(r"^--- (PASS|FAIL|SKIP): (\S+) \(([0-9.]+)s\)", text, re.M)
    expected = {
        "normal": (0, "PASS", 20, None),
        "race": (0, "PASS", 10, None),
        "slot-leak": (1, "FAIL", 1, SLOT),
        "half-ceiling": (1, "FAIL", 1, EARLY),
    }
    code, verdict, count, assertion = expected[kind]
    actual = [(result, test) for result, test, _ in rows]
    ok = (
        text.rstrip().endswith(f"\nexit={code}")
        and actual == [(verdict, name)] * count
        and "WARNING: DATA RACE" not in text
        and "panic:" not in text
    )
    if assertion is not None:
        ok = ok and assertion in text and float(rows[0][2]) < 30
        wrong_assertion = EARLY if kind == "slot-leak" else SLOT
        ok = ok and wrong_assertion not in text
    if not ok:
        print(f"{kind}: BAD receipt {log}", file=sys.stderr)
        print(text, file=sys.stderr)
        raise SystemExit(1)
    print(f"{kind}: {count} {verdict} / 0 SKIP; raw_go_exit={code}; max_test_seconds={max(float(row[2]) for row in rows):.2f}")
    if assertion is not None:
        print(next(line.strip() for line in text.splitlines() if assertion in line))


if sys.argv[1] == "prepare" and len(sys.argv) == 3:
    prepare(Path(sys.argv[2]))
elif sys.argv[1] == "verify" and len(sys.argv) == 5:
    verify(sys.argv[2], Path(sys.argv[3]), sys.argv[4])
else:
    raise SystemExit("expected prepare DIR or verify CASE LOG NAME")
