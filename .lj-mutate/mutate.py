#!/usr/bin/env python3
"""BE2 #1094 mutation proofs: apply one mutation, run the named test, expect
FAIL, restore the file. Every file is restored before the next mutation and
on any exit. Not committed (scratch harness for the lane's evidence)."""
import subprocess, sys, os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
A = "pkg/agentstore/"
M = [
 ("M01", O+"canonical.go", "return norm.NFC.String(cases.Fold().String(norm.NFC.String(p)))", "_ = cases.Fold\n\treturn norm.NFC.String(p)", O, "TestLJCanonicalKeyPairs"),
 ("M02", O+"canonical.go", "\tif _, ok := c.dirs[key]; ok {\n\t\treturn unsafePath(name, ReasonFileDirectoryConflict)", "\tif _, ok := c.dirs[key+\"#\"]; ok {\n\t\treturn unsafePath(name, ReasonFileDirectoryConflict)", O, "TestLJCanonicalClashSet"),
 ("M03", O+"extract.go", "\t\treturn false, \"reserved_name\"", "\t\treturn true, \"\"", O, "TestLJNamesRefusedWithReason"),
 ("M04", O+"extract.go", "if seg == \"\" || seg == \".\" || seg == \"..\" {", "if seg == \"\" || seg[0] == '.' {", O, "TestLJNamesAcceptedControls"),
 ("M05", O+"extract.go", "\tif ok, reason := checkEntryName(hdr.Name, isDir); !ok {", "\tif ok, reason := true, \"\"; !ok {", O, "TestLJNamesThroughExtract"),
 ("M06", O+"extract.go", "\tif !isDir && strings.HasSuffix(name, \"/\") {", "\tif false {", O, "TestLJNamesThroughExtractTrailingSlash"),
 ("M07", O+"extract.go", "\t\tif x.firstUnlisted == \"\" {\n\t\t\tx.firstUnlisted = hdr.Name\n\t\t}", "\t\treturn newErr(CodeManifestMismatch, \"file\", hdr.Name)", O, "TestLJExtractUnlistedDeferred"),
 ("M08", O+"extract.go", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600", "os.O_CREATE|os.O_WRONLY, 0o600", O, "TestLJExclusiveCreate"),
 ("M09", O+"extract.go", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600", "os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644", O, "TestLJExtractWritesListedFiles"),
 ("M10", O+"extract.go", "if n != fi.Size || hex.EncodeToString(sum.Sum(nil)) != fi.SHA256 {", "if n != fi.Size || hex.EncodeToString(sum.Sum(nil)) == \"\" {", O, "TestLJExtractHashAndSkip"),
 ("M11", O+"extract.go", "\tif err := x.clash.Add(hdr.Name, isDir); err != nil {", "\tif err := error(nil); err != nil {", O, "TestLJExtractClashBeforeListing"),
 ("M12", O+"extract.go", "\t\tif size < 0 {", "\t\tif size < -1 {", O, "TestLJExtractManifestTotalChecked"),
 ("M13", O+"extract.go", "\t\t\tif err = o.Reservation.Grow(total); err != nil {", "\t\t\tif err = error(nil); err != nil || total < 0 {", O, "TestLJExtractReservesManifestTotal"),
 ("M14", O+"extract.go", [("\t\tif err := ctx.Err(); err != nil {\n\t\t\treturn err\n\t\t}", ""), ("\tif err := ctx.Err(); err != nil {\n\t\treturn nil, err\n\t}\n\ts, err", "\ts, err")], None, O, "TestLJExtractCancelled"),
 ("M15", O+"extract.go", "\tif o.PayloadDir != \"\" {", "\tif true {", O, "TestLJExtractVerifyModeWritesNothing"),
 ("M16", O+"caps.go", "return newErr(CodePackageTooLarge, \"limit\", c.Limit, \"type\", c.Type)", "return newErr(CodePackageTooLarge, \"limit\", c.Limit)", O, "TestLJExtractEntryTypeAndCap"),
 ("M17", O+"caps.go", "if len(name) > len(r.Prefix) &&", "if len(name) >= len(r.Prefix) &&", O, "TestLJCapsEntryLookup"),
 ("M18", O+"caps.go", "CapEntries             = 50000", "CapEntries             = 50001", O, "TestLJCapsBundleWide"),
 ("M19", O+"ledger.go", "\tneeded := n + LedgerMarginBytes", "\tneeded := n", O, "TestLJLedgerAdmissionBoundary"),
 ("M20", O+"ledger.go", "\tl.reserved += n\n\treturn &Reservation{", "\treturn &Reservation{", O, "TestLJLedgerTwoAdmissionsSameFreeSpace"),
 ("M21", O+"ledger.go", "\tl.reserved += n\n\treturn &Reservation{", "\tl.mu.Unlock()\n\truntimeGosched()\n\tl.mu.Lock()\n\tl.reserved += n\n\treturn &Reservation{", O, "TestLJLedgerConcurrentAdmissions"),
 ("M22", O+"ledger.go", "\tavail := free - l.reserved - l.retainedLocked()", "\tavail := free - l.reserved", O, "TestLJLedgerRetainedRowAndSweep"),
 ("M23", O+"ledger.go", "\tif n > math.MaxInt64-LedgerMarginBytes {", "\tif false {", O, "TestLJLedgerOverflowAndErrors"),
 ("M24", O+"ledger.go", "\tl.reserved += n\n\tr.bytes += n", "\tr.bytes += n", O, "TestLJLedgerGrow"),
 ("M25", O+"freebytes.go", "\tfreeBytesFn = fn\n", "", O, "TestLJFreeBytesSeam"),
 ("M26", O+"freebytes_unix.go", "\treturn int64(free), nil", "\treturn 0, nil", O, "TestLJFreeBytesReal"),
 ("M27", O+"stable_read.go", "for attempt := 0; attempt < 2; attempt++ {", "for attempt := 0; attempt < 1; attempt++ {", O, "TestLJStableReadChangedOnceThenCopiedAgain"),
 ("M28", O+"stable_read.go", "for attempt := 0; attempt < 2; attempt++ {", "for attempt := 0; attempt < 3; attempt++ {", O, "TestLJStableReadChangedTwiceRefused"),
 ("M29", O+"stable_read.go", "return a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime())", "return a.Size() != b.Size()", O, "TestLJStableReadSameSizeEditSeenByModTime"),
 ("M30", O+"stable_read.go", "max: maxBytes}", "max: maxBytes + 1}", O, "TestLJStableReadGrowsPastCapDuringCopy"),
 ("M31", O+"stable_read.go", "\tcase fi.Mode()&fs.ModeSymlink != 0:\n\t\treturn refuse(CheckLink)\n", "", O, "TestLJStableReadOwnCodeAndRules"),
 ("M32", O+"stable_read.go", "\treturn readStable(root, name, o, consume)", "\treturn readStable(osSource{}, name, o, consume)", O, "TestLJStableReadInRoot"),
 ("M33", O+"stable_read.go", "\tif stable {\n\t\t\treturn true, nil\n\t\t}", "\tif stable && attempt == 1 {\n\t\t\treturn true, nil\n\t\t}", O, "TestLJStableReadUnchanged"),
 ("M34", O+"shape_digest.go", "\t\tsort.Strings(items)\n", "\t\t_ = sort.Strings\n", O, "TestLJShapeDigestPinnedCanonicalForm"),
 ("M35", O+"shape_digest.go", "SourceID: e.SourceID, Owner: e.Owner,", "SourceID: e.SourceID,", O, "TestLJShapeDigestSensitivity"),
 ("M36", A+"capture_export.go", "\terr := s.inner.WithLock(id, func(recordPath string) error {", "\terr := s.inner.WithLock(\"unlocked\"+id, func(string) error {\n\t\trecordPath := s.Dir() + string(os.PathSeparator) + id + \".json\"", A, "TestLJCaptureForExport_HoldsEntityLock"),
 ("M37", A+"capture_export.go", "\t\treturn read(recordPath)", "\t\t_ = read(recordPath)\n\t\treturn nil", A, "TestLJCaptureForExport_PassesRecordPathAndError"),
 ("M38", A+"capture_export.go", "\t\t\tif errors.Is(statErr, fs.ErrNotExist) {\n\t\t\t\treturn entity.ErrNotFound\n\t\t\t}\n\t\t\treturn statErr", "\t\t\t_ = entity.ErrNotFound\n\t\t\t_ = fs.ErrNotExist\n\t\t\t_ = errors.Is", A, "TestLJCaptureForExport_Refusals"),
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
