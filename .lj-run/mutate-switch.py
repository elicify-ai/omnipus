#!/usr/bin/env python3
"""BE2 #1094 format-3 switch, BASE-02 ref rules, export check and exports folder: mutation proofs (scratch
harness, not committed). M09 (requires defaulted to an empty list) is left
out until BE1 drops omitempty on Requires: until then an empty list and nil
both encode as no key, so the mutant is equivalent."""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
R = O + "manifest_refs.go"
E = O + "export.go"
C = O + "export_check.go"
W = O + "exports_dir.go"
M = [
    ("M01", O + "reader.go", "if m.FormatVersion > FormatVersionItems {", "if m.FormatVersion > FormatVersionItems+1 {", "TestBE2RefRules"),
    ("M02", R, "if m.FormatVersion < FormatVersionItems {", "if m.FormatVersion < FormatVersionItems+1 {", "TestBE2RefRules"),
    ("M03", R, "if el.Ref != \"\" && seen[el.Ref] {", "if false && seen[el.Ref] {", "TestBE2RefRules"),
    ("M04", R, "if want := elementRef(el); el.Ref != want {", "if want := elementRef(el); false && el.Ref != want {", "TestBE2RefRules"),
    ("M05", R, "\t\tif len(allowed) > 0 {", "\t\tif false {", "TestBE2RefRules"),
    ("M06", R, "if t == ownerType {", "if t == ownerType || true {", "TestBE2RefRules"),
    ("M07", R, "if _, ok := typeOf[req]; !ok {", "if _, ok := typeOf[req]; false && !ok {", "TestBE2RefRules"),
    ("M08", R, "\tif !known {\n\t\treturn nil\n\t}\n", "", "TestBE2RefRules"),
    ("M10", E, "\t\t\tif f.Mode&0o111 != 0 {\n\t\t\t\tel.Executable", "\t\t\tif false {\n\t\t\t\tel.Executable", "TestBE2WriterFormat3"),
    ("M11", E, "extra > 0 {", "extra > 1 {", "TestBE2WriterRefusals"),
    ("M12", E, "\tcase checkHash && hex.EncodeToString(hash.Sum(nil)) != f.SHA256:", "\tcase false:", "TestBE2WriterRefusals"),
    # M13 (size check of a short read) removed: equivalent for data files,
    # whose short read also fails the hash check (same code); the size check
    # stays for the manifest entry, which is written without a hash.
    ("M14", E, "if err := checkManifestRefs(m); err != nil {", "if err := checkManifestRefs(m); false && err != nil {", "TestBE2WriterRefusals"),
    ("M15", E, "\t\tFormatVersion: FormatVersionItems,", "\t\tFormatVersion: FormatVersion,", "TestBE2WriterFormat3"),
    ("M16", E, "\t\tel.Ref = ref\n", "", "TestBE2WriterFormat3"),
    ("M17", E, "\tif f.Mode&0o111 != 0 {\n\t\tmode = 0o755", "\tif false {\n\t\tmode = 0o755", "TestBE2WriterFormat3"),
    ("C02", C, "\t\treturn asExportRefusal(err)", "\t\treturn err", "TestLJExportCheck"),
    ("C03", C, "if err = checkCapturedRecordIdentity(rep.Manifest, src); err != nil {", "if err = checkCapturedRecordIdentity(rep.Manifest, src); false && err != nil {", "TestLJExportCheck"),
    ("C04", C, "if err = k.Check(el, rep.Manifest, src); err != nil {", "if err = k.Check(el, rep.Manifest, src); false && err != nil {", "TestLJExportCheck"),
    ("C05", C, "if !ok || f.Size != m.Files[p].Size || f.SHA256 != m.Files[p].SHA256 {", "if (!ok || f.Size != m.Files[p].Size || f.SHA256 != m.Files[p].SHA256) && false {", "TestLJExportCheck"),
    ("C06", C, "if !errors.As(err, &pe) || pe.Code != CodePackageTooLarge {", "if !errors.As(err, &pe) || pe.Code != CodePackageTooLarge || true {", "TestLJExportRefusalMapping"),
    ("W01", W, "\tif errors.Is(err, os.ErrNotExist) {\n\t\treturn nil", "\tif false {\n\t\treturn nil", "TestLJWipeExports"),
    ("W02", W, "os.RemoveAll(filepath.Join(root, e.Name()))", "os.Remove(filepath.Join(root, e.Name()))", "TestLJWipeExports"),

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
