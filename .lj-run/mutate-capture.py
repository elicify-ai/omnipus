#!/usr/bin/env python3
"""BE2 #1094 capture mutation proofs: apply one mutation, run the named test, expect
FAIL, restore the file. Every file is restored before the next mutation and
on any exit. Not committed (scratch harness for the lane's evidence)."""
import subprocess, sys, os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
A = "pkg/agentstore/"
O = "pkg/omnpkg/"
M = [
 ("C01", O+"capture.go", "\tif c.used+n > CaptureMemoryBudget {", "\tif c.used+n >= CaptureMemoryBudget {", O, "TestLJCaptureMemoryBudget"),
 ("C02", O+"capture.go", "\tif int64(len(head)) <= CaptureMemoryFileMax && c.reserve(", "\tif int64(len(head)) < CaptureMemoryFileMax && c.reserve(", O, "TestLJCaptureFileOverOneMiBSpills"),
 ("C03", O+"capture.go", "\t\tif err := drop(); err != nil {\n\t\t\treturn err\n\t\t}\n\t\theld, err", "\t\theld, err", O, "TestLJCaptureRetryKeepsOnlySecondCopy"),
 ("C04", O+"capture.go", "\t\tif derr := drop(); derr != nil {", "\t\tif derr := error(nil); derr != nil {", O, "TestLJCaptureFailureLeavesNothing"),
 ("C05", O+"capture.go", "\tw, err := c.store.Create(name)\n\tif err != nil {\n\t\treturn nil, storeErr(err)", "\tw, err := c.store.Create(name)\n\tif err != nil {\n\t\treturn nil, err", O, "TestLJCaptureStoreRefuses"),
 ("C06", O+"capture.go", "\t\treturn n, storeErr(err)\n", "\t\treturn n, err\n", O, "TestLJCaptureStoreWriteFails"),
 ("C07", O+"capture.go", "\tif mode != 0o644 && mode != 0o755 {", "\tif mode != 0o644 && mode != 0o755 && mode != 0o600 {", O, "TestLJCaptureRefusals"),
 ("C08", O+"capture.go", "\tif ok, reason := safePackagePath(pkgPath); !ok {", "\tif ok, reason := true, \"\"; !ok {", O, "TestLJCaptureRefusals"),
 ("C09", O+"capture.go", "\tif o.MaxBytes == 0 {", "\tif o.MaxBytes == -1 {", O, "TestLJCaptureFileKindCodeAndCap"),
 ("C10", O+"capture.go", "\tif o.File == \"\" {", "\tif o.File == \"-\" {", O, "TestLJCaptureRefusals"),
 ("C11", O+"capture.go", "\tif err == nil && cur == nil {", "\tif err == nil && cur == nil && false {", O, "TestLJCaptureFailureLeavesNothing"),
 ("C12", O+"capture.go", [("func newCaptureRun(s privateStore) *captureRun { return &captureRun{store: s} }", "func newCaptureRun(s privateStore) *captureRun { globalRun.store = s; return &globalRun }"), ("func hexSum(", "var globalRun captureRun\n\nfunc hexSum(")], None, O, "TestLJCaptureBudgetPerRun"),
 ("C13", O+"capture.go", "\t\tmem := bytes.Clone(head)", "\t\tmem := head[:len(head):len(head)]", O, "TestLJCaptureBytesImmutable"),
 ("C14", O+"capture.go", "\tif rc := h.Run(); rc != nil {", "\tif rc := h.Run(); rc == nil {", O, "TestLJCaptureFileSmallStaysInMemory"),
 ("C15", O+"private_store.go", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600", "os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600", O, "TestLJPrivateStoreWriteReopenRemove"),
 ("C16", O+"private_store.go", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644", O, "TestLJPrivateStoreWriteReopenRemove"),
 ("C17", O+"private_store.go", "\tif err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {", "\tif err := s.root.Remove(name); err != nil {\n\t\t_ = fs.ErrNotExist", O, "TestLJPrivateStoreWriteReopenRemove"),
 ("C18", O+"private_store.go", "\t\tif strings.HasPrefix(n, prefix) {", "\t\tif strings.HasPrefix(n, \"\") {", O, "TestLJPrivateStoreWriteReopenRemove"),
 ("C19", O+"private_store.go", "\tif ok, reason := safeFileName(name); !ok {", "\tif ok, reason := name != \"\", \"x\"; !ok {", O, "TestLJPrivateStoreNames"),
 ("C20", O+"private_store.go", "\tif err := os.MkdirAll(dir, 0o700); err != nil {", "\tif err := os.MkdirAll(dir, 0o755); err != nil {", O, "TestLJPrivateStoreWriteReopenRemove"),
 ("C21", O+"caps.go", "\tUndoPartsPerItem   = 5000", "\tUndoPartsPerItem   = 5001", O, "TestLJCapsBundleWide"),
 ("C22", O+"caps.go", "\tCaptureMemoryBudget  = 8 << 20", "\tCaptureMemoryBudget  = 9 << 20", O, "TestLJCapsBundleWide"),
]

def run(pkg, name):
    cmd = ["go", "test", "-p", "1", "-tags", "goolm,stdjson", "-count=1", "-run", "^" + name + "$", "./" + pkg]
    p = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True)
    return p.returncode, p.stdout + p.stderr

def main():
    only = set(sys.argv[1:])
    results = []
    for mid, f, old, new, pkg, test in M:
        if only and mid not in only:
            continue
        path = os.path.join(ROOT, f)
        orig = open(path).read()
        pairs = old if isinstance(old, list) else [(old, new)]
        mutated = orig
        bad_setup = False
        for o_, n_ in pairs:
            if mutated.count(o_) != 1:
                print(f"{mid} SETUP-ERROR: pattern occurs {mutated.count(o_)} times in {f}", flush=True)
                bad_setup = True
                break
            mutated = mutated.replace(o_, n_)
        if bad_setup:
            results.append((mid, "setup-error"))
            continue
        if mid == "M21":
            mutated = mutated.replace("import (\n", "import (\n\t\"runtime\"\n", 1) + "\nfunc runtimeGosched() { runtime.Gosched() }\n"
        try:
            open(path, "w").write(mutated)
            code, out = run(pkg, test)
        finally:
            open(path, "w").write(orig)
        killed = code != 0 and ("--- FAIL: " + test) in out
        verdict = "KILLED" if killed else ("BUILD-FAIL" if code != 0 else "SURVIVED")
        print(f"{mid} {test} {f}: exit={code} {verdict}", flush=True)
        if verdict != "KILLED":
            print(out[-3000:], flush=True)
        results.append((mid, verdict))
    bad = [r for r in results if r[1] != "KILLED"]
    print(f"mutations: {len(results)} run, {len(results)-len(bad)} killed, {len(bad)} not killed: {bad}", flush=True)
    sys.exit(1 if bad else 0)

main()
