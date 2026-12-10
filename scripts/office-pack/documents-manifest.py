"""Write the packaged manifest of a document runtime component (P8 design §7).

usage: documents-manifest.py <component root> <version> <platform>

  <platform> is "<goos>-<goarch>" (linux-amd64, linux-arm64, darwin-arm64,
  darwin-amd64): the existing manifest form, component.Platform()
  (runtime.GOOS + "-" + runtime.GOARCH), which register.go compares against.
  The release file names keep the underscore (documents_linux_amd64.tar.gz).

Writes <root>/manifest.json in the existing component manifest format
(pkg/preview/component::Manifest, which the gateway parses strictly):
schema 1, component "documents", trust "packaged", executable
"bin/python3", and "files" mapping EVERY regular file in the tree (except
manifest.json itself) to its SHA-256. "file_list_sha256" is the SHA-256 of
the sorted "<path> <sha256>\\n" lines (pkg/preview/component::FileListDigest).

A symbolic link is not fingerprinted (the gateway's HashFile accepts only
regular files) but must resolve to a regular file or folder inside the root;
anything else (a link leaving the root, a dangling link, a socket or device)
stops the build. bin/python3 itself must be a regular file.

Build-time tool of scripts/office-pack/build-components.sh; standard library
only, so the component's own interpreter can run it. It also builds the tiny
test fixture in tests/p8/fixtures/documents/.
"""
import hashlib
import json
import os
import stat
import sys
from pathlib import Path

EXECUTABLE = "bin/python3"
PLATFORMS = {"linux-amd64", "linux-arm64", "darwin-arm64", "darwin-amd64"}


def fail(message):
    print(f"documents-manifest: {message}", file=sys.stderr)
    sys.exit(1)


def sha256_of(path):
    digest = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def stop_scan(error):
    # os.walk ignores os.scandir errors by default, which would publish a
    # partial inventory as if it were the whole component.
    fail(f"cannot inventory {error.filename}: {error}; "
         "check read permissions and rebuild the component")


def fingerprint(root):
    files = {}
    for folder, dirs, names in os.walk(root, followlinks=False, onerror=stop_scan):
        for name in sorted(dirs + names):
            path = Path(folder) / name
            rel = path.relative_to(root).as_posix()
            mode = os.lstat(path).st_mode
            if stat.S_ISLNK(mode):
                try:
                    target = path.resolve(strict=True)
                except (OSError, RuntimeError) as err:
                    fail(f"{rel} is a dangling or looping link: {err}")
                if target != root and root not in target.parents:
                    fail(f"{rel} links outside the component: {os.readlink(path)}")
                continue
            if stat.S_ISDIR(mode):
                continue
            if not stat.S_ISREG(mode):
                fail(f"{rel} is neither a file, a folder nor a link")
            if rel == "manifest.json":
                continue
            if "\\" in rel:
                fail(f"{rel} has a backslash in its name")
            files[rel] = sha256_of(path)
    return files


def file_list_digest(files):
    lines = "".join(f"{name} {files[name]}\n" for name in sorted(files))
    return hashlib.sha256(lines.encode()).hexdigest()


def main(argv):
    if len(argv) != 3:
        fail("usage: documents-manifest.py <component root> <version> <platform>")
    root = Path(argv[0]).resolve(strict=True)
    version, platform = argv[1], argv[2]
    if not version:
        fail("empty version")
    if platform not in PLATFORMS:
        fail(f"unknown platform {platform!r} (want one of {sorted(PLATFORMS)})")
    exe = root / EXECUTABLE
    if not stat.S_ISREG(os.lstat(exe).st_mode):
        fail(f"{EXECUTABLE} must be a regular file, not a link")
    if not os.access(exe, os.X_OK):
        fail(f"{EXECUTABLE} is not executable")
    files = fingerprint(root)
    manifest = {
        "schema": 1,
        "component": "documents",
        "version": version,
        "platform": platform,
        "executable": EXECUTABLE,
        "files": files,
        "file_list_sha256": file_list_digest(files),
        "trust": "packaged",
    }
    out = root / "manifest.json"
    tmp = root / "manifest.json.tmp"
    tmp.write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    os.chmod(tmp, 0o644)
    os.replace(tmp, out)
    print(f"documents-manifest: {len(files)} files fingerprinted, file_list_sha256 {manifest['file_list_sha256']}")


if __name__ == "__main__":
    main(sys.argv[1:])
