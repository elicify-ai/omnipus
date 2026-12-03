#!/usr/bin/env python3
"""BE2 #1094 RunContext.Private switch mutation proofs (scratch harness)."""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
M = [
    ("P01", O + "capture.go", "func EndRunCaptures(rc *RunContext) { runCaptures.Delete(rc) }", "func EndRunCaptures(rc *RunContext) { _ = rc }", "TestLJCaptureRunPrivateAndEnd"),
    ("P02", O + "capture.go", "\tif rc == nil || rc.Private == nil {", "\tif rc == nil {", "TestLJCaptureRunPrivateAndEnd"),
    ("P03", O + "capture.go", "runCaptures.LoadOrStore(rc, newCaptureRun(rc.Private))", "runCaptures.LoadOrStore(new(int), newCaptureRun(rc.Private))", "TestLJCaptureMemoryBudget"),
]


def main():
    bad = 0
    for mid, f, old, new, test in M:
        path = os.path.join(ROOT, f)
        orig = open(path).read()
        if orig.count(old) != 1:
            print(f"{mid} SETUP-ERROR: pattern occurs {orig.count(old)} times", flush=True)
            bad += 1
            continue
        try:
            open(path, "w").write(orig.replace(old, new))
            p = subprocess.run(["go", "test", "-p", "1", "-tags", "goolm,stdjson", "-count=1", "-run", "^" + test + "$", "./" + O],
                               cwd=ROOT, capture_output=True, text=True)
        finally:
            open(path, "w").write(orig)
        out = p.stdout + p.stderr
        killed = p.returncode != 0 and ("--- FAIL: " + test) in out
        if not killed:
            bad += 1
            print(out[-1500:], flush=True)
        print(f"{mid} {test}: exit={p.returncode} {'KILLED' if killed else 'NOT KILLED'}", flush=True)
    print(f"not killed: {bad}", flush=True)
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
