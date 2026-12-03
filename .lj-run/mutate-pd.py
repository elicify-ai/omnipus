#!/usr/bin/env python3
"""BE2 #1094 payload_disk mutation proofs (scratch harness, not committed).

Equivalent mutants left out: D07 (VerifyAll reads one byte instead of the
whole file) and D11 (a read error not mapped to payload_changed). Both are
caught anyway: Close drains and verifies the rest (DLJ-18 (3)), and a failed
read leaves the size short, which the size check reports as payload_changed.
"""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
P = O + "payload_disk.go"
M = [
    ("D01", P, "\tif r.n > r.want.Size {\n\t\tr.finish(nil)\n\t\treturn n, r.err\n\t}\n", "", "TestLJDiskPayloadGrownFileFailsEarly"),
    ("D02", P, "r.n != r.want.Size || hex.EncodeToString(r.h.Sum(nil)) != r.want.SHA256", "r.n != r.want.Size || (hex.EncodeToString(r.h.Sum(nil)) != r.want.SHA256 && false)", "TestLJDiskPayloadSameSizeChange"),
    ("D03", P, "\tif !r.done {\n\t\tbuf := make([]byte, 32<<10)", "\tif false {\n\t\tbuf := make([]byte, 32<<10)", "TestLJDiskPayloadPrefixReaderCannotPass"),
    ("D04", P, "\tif d.firstErr == nil {\n\t\td.firstErr = err\n\t}", "\t_ = err", "TestLJDiskPayloadPrefixReaderCannotPass"),
    ("D05", P, "\tif !st.Mode().IsRegular() {", "\tif !st.Mode().IsRegular() && false {", "TestLJDiskPayloadMissingOrReplaced"),
    ("D06", P, "\t\tif err := ctx.Err(); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tr, err := d.Open(p)", "\t\tr, err := d.Open(p)", "TestLJDiskPayloadVerifyAllCancelled"),
    # ("D... removed: equivalent mutant, see the equivalence note in the commit evidence
    ("D08", P, "\t\treturn nil, fmt.Errorf(\"omnpkg: %s is not in the payload: %w\", path, fs.ErrNotExist)", "\t\treturn nil, fmt.Errorf(\"omnpkg: %s is not in the payload: %w\", path, fs.ErrPermission)", "TestLJDiskPayloadReadsListedFiles"),
    ("D09", O + "reader.go", "\t\tif err = src.IntegrityErr(); err != nil {\n\t\t\treturn err\n\t\t}\n", "", "TestLJVerifyChecksKindsOnDisk"),
    ("D10", O + "reader.go", "\t\tif err = k.Check(el, m, src); err != nil {", "\t\tif err = k.Check(el, m, src); err != nil && false {", "TestLJVerifyChecksKindsOnDisk"),
    # ("D... removed: equivalent mutant, see the equivalence note in the commit evidence
]


def run(name):
    cmd = ["go", "test", "-p", "1", "-tags", "goolm,stdjson", "-count=1", "-run", "^" + name + "$", "./" + O]
    p = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True)
    return p.returncode, p.stdout + p.stderr


def main():
    only = set(sys.argv[1:])
    bad = 0
    for mid, f, old, new, test in M:
        if only and mid not in only:
            continue
        path = os.path.join(ROOT, f)
        orig = open(path).read()
        if orig.count(old) != 1:
            print(f"{mid} SETUP-ERROR: pattern occurs {orig.count(old)} times in {f}", flush=True)
            bad += 1
            continue
        try:
            open(path, "w").write(orig.replace(old, new))
            code, out = run(test)
        finally:
            open(path, "w").write(orig)
        killed = code != 0 and ("--- FAIL: " + test) in out
        verdict = "KILLED" if killed else ("BUILD-FAIL" if code != 0 else "SURVIVED")
        if not killed:
            bad += 1
            print(out[-1500:], flush=True)
        print(f"{mid} {test} {f}: exit={code} {verdict}", flush=True)
    print(f"not killed: {bad}", flush=True)
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
