#!/usr/bin/env python3
"""BE2 #1094 rooted capture mutation proofs: apply one mutation, run the named test, expect
FAIL, restore the file. Every file is restored before the next mutation and
on any exit. Not committed (scratch harness for the lane's evidence)."""
import subprocess, sys, os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
O = "pkg/omnpkg/"
A = "pkg/agentstore/"
O = "pkg/omnpkg/"
M = [
 ("R01", O+"stable_open_unix.go", "unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC", "unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC", O, "TestLJRootedSwapNeverOpensTarget"),
 ("R02", O+"stable_open_unix.go", "for _, p := range parts[:len(parts)-1] {\n\t\tnfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)", "for _, p := range parts[:len(parts)-1] {\n\t\tnfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)", O, "TestLJRootedFolderLinkRefused"),
 ("R03", O+"stable_open_unix.go", "unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC", "unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC", O, "TestLJRootedFIFOSwappedBeforeOpen"),
 ("R05", O+"stable_read.go", "if p == \"\" || p == \".\" || p == \"..\" || strings.ContainsRune(p, '\\\\') {", "if p == \"\" || p == \".\" || strings.ContainsRune(p, '\\\\') {", O, "TestLJRootedBadNames"),
 ("R06", O+"stable_open_unix.go", "\tif errors.As(err, &le) {\n\t\treturn linkInfo(le), nil\n\t}", "\t_ = le", O, "TestLJRootedFolderLinkRefused"),
 ("R07", O+"stable_read.go", "\treturn readStable(noFollowSource{dir: dir}, rel, o, consume)", "\treturn readStable(root, rel, o, consume)", O, "TestLJRootedFolderLinkRefused"),
 ("R08", O+"capture.go", "\t\tpresent, err := ReadStableIn(root, rel, o, consume)", "\t\tpresent, err := ReadStableIn(root, rel, captureOpts(StableReadOptions{}, pkgPath), consume)", O, "TestLJCaptureFileIn"),
 ("R09", O+"stable_open_unix.go", "\tif testHookBeforeLeafOpen != nil {", "\tif testHookBeforeLeafOpen != nil && false {", O, "TestLJRootedSwapBeforeOpen"),
 ("L01", O+"stable_open_unix.go", [("\t\tnfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)\n\t\tif err != nil {\n\t\t\tvar st unix.Stat_t\n\t\t\tif serr := unix.Fstatat(fd, p, &st, unix.AT_SYMLINK_NOFOLLOW); serr == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {\n\t\t\t\treturn nil, linkError{p}", "\t\tnfd, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)\n\t\tif err != nil {\n\t\t\tvar st unix.Stat_t\n\t\t\tif serr := unix.Fstatat(fd, p, &st, unix.AT_SYMLINK_NOFOLLOW); serr == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {\n\t\t\t\treturn nil, linkError{p}")], None, O, "TestLJListDirInFolderLinkRefused"),
 ("L02", O+"stable_open_unix.go", "\t\tif err := unix.Fstatat(fd, n, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {", "\t\tif err := unix.Fstatat(fd, n, &st, 0); err != nil {", O, "TestLJListDirInLinkEntryDescribedAsItself"),
 ("L03", O+"stable_read.go", "\tsort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })", "\t_ = sort.Slice", O, "TestLJListDirInPlain"),
 ("R10", O+"stable_open_unix.go", "serr == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {\n\t\t\t\tcloseAll()\n\t\t\t\treturn -1", "serr == nil && false {\n\t\t\t\tcloseAll()\n\t\t\t\treturn -1", O, "TestLJRootedFolderLinkRefused"),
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

if __name__ == "__main__":
    main()
