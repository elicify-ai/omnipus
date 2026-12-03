#!/usr/bin/env python3
"""BE2 #1094 reader part 1 mutation proofs: apply one mutation, run the named
test, expect FAIL, restore the file. Scratch harness, not committed."""
import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
M = [
    ("P01", O + "extract.go",
     "\tif !SafeEntryType(hdr.Typeflag) {\n\t\treturn newErr(CodeUnsafeEntryType, \"file\", hdr.Name)\n\t}\n\tif isSparse(hdr) {\n\t\treturn newErr(CodeUnsafeEntryType, \"file\", hdr.Name, \"reason\", \"sparse entry\")\n\t}\n\tif ok, reason := checkEntryName(hdr.Name, isDir); !ok {\n\t\treturn unsafePath(hdr.Name, reason)\n\t}\n",
     "\tif ok, reason := checkEntryName(hdr.Name, isDir); !ok {\n\t\treturn unsafePath(hdr.Name, reason)\n\t}\n\tif !SafeEntryType(hdr.Typeflag) {\n\t\treturn newErr(CodeUnsafeEntryType, \"file\", hdr.Name)\n\t}\n\tif isSparse(hdr) {\n\t\treturn newErr(CodeUnsafeEntryType, \"file\", hdr.Name, \"reason\", \"sparse entry\")\n\t}\n",
     "TestLJExtractRefusalOrder"),
    ("P02", O + "extract.go", "\t\treturn CapForElement(typ)\n\t}\n\treturn decodedCap", "\t\t_ = typ\n\t}\n\treturn decodedCap", "TestLJExtractCapFromTestKind"),
    ("P03", O + "extract.go", "\tif typ, ok := x.owners[name]; ok {\n\t\treturn CapForElement(typ)\n\t}\n\treturn decodedCap", "\tif typ, ok := x.owners[name]; ok {\n\t\treturn CapForElement(typ)\n\t}\n\treturn CapForElement(ElementTypeAgent)", "TestLJExtractCapByListingElement"),
    ("P04", O + "reader.go", "\t\t\tif _, dup := owners[f]; dup {", "\t\t\tif _, dup := owners[f]; dup && false {", "TestLJExtractListedTwice"),
    ("P05", O + "reader.go", "\tif _, err = fileOwners(m); err != nil {\n\t\treturn nil, nil, err\n\t}\n", "", "TestLJExtractListedTwice"),
    ("P06", O + "reader.go", "\t\tif rerr := os.RemoveAll(payloadDir); rerr != nil {", "\t\tif rerr := error(nil); rerr != nil {", "TestLJVerifyFile"),
    ("P07", O + "reader.go", "\tif err = checkRecordIdentityOnDisk(x.Manifest, payloadDir); err != nil {", "\tif err = error(nil); err != nil {", "TestLJVerifyFileDeferredChecks"),
    ("P08", O + "reader.go", "\tif err = os.Mkdir(payloadDir, 0o700); err != nil {", "\tif err = os.MkdirAll(payloadDir, 0o700); err != nil {", "TestLJVerifyFileRefusesBusyWorkFolder"),
    ("P09", O + "caps.go", "\t\tif mb := k.Info().MaxFileBytes; mb > 0 {", "\t\tif mb := k.Info().MaxFileBytes; mb > 0 && false {", "TestLJCapForElementKindInfo"),
    ("P10", O + "caps.go", "\t\tif r.typ == typ {", "\t\tif r.typ == typ && false {", "TestLJCapsEntryLookup"),
    ("P11", O + "caps.go", "\t\t\tbest, bestLen = c, len(prefix)\n", "\t\t\tbest, bestLen = c, 0\n", "TestLJCapForPackagePath"),
    ("P12", O + "caps.go", "\t\tif prefix != \"\" && len(pkgPath) > len(prefix) &&", "\t\tif prefix != \"\" && len(pkgPath) >= len(prefix) &&", "TestLJCapForPackagePath"),
    ("P13", O + "reader.go", "\tif hdr.Size > CapManifestBytes {", "\tif hdr.Size > MaxManifestBytes {", "TestArchive_SizeCaps"),
    ("P14", O + "reader.go", "\t\tif entries > CapEntries {", "\t\tif entries > MaxEntries {", "TestArchive_SizeCaps"),
]


def run(name):
    cmd = ["go", "test", "-p", "1", "-tags", "goolm,stdjson", "-count=1", "-run", "^" + name + "$", "./" + O]
    p = subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True)
    return p.returncode, p.stdout + p.stderr


def main():
    only = set(sys.argv[1:])
    survived = 0
    for mid, f, old, new, test in M:
        if only and mid not in only:
            continue
        path = os.path.join(ROOT, f)
        orig = open(path).read()
        if orig.count(old) != 1:
            print(f"{mid} SETUP-ERROR: pattern occurs {orig.count(old)} times in {f}", flush=True)
            survived += 1
            continue
        try:
            open(path, "w").write(orig.replace(old, new))
            code, out = run(test)
        finally:
            open(path, "w").write(orig)
        killed = code != 0 and ("--- FAIL: " + test) in out
        verdict = "KILLED" if killed else ("BUILD-FAIL" if code != 0 else "SURVIVED")
        if not killed:
            survived += 1
            print(out[-1500:], flush=True)
        print(f"{mid} {test} {f}: exit={code} {verdict}", flush=True)
    print(f"not killed: {survived}", flush=True)
    sys.exit(1 if survived else 0)


if __name__ == "__main__":
    main()
