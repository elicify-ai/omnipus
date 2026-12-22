#!/usr/bin/env bash
# Builds the PDF renderer component and the document runtime for one
# platform and packs them as the separate release downloads the installer
# fetches (office-preview spec §10, founder decisions 2026-11-19; P8 design
# §3.1 and §7, founder 2026-12-05):
#
#   pdfium_<os>_<arch>.tar.gz     the renderer folder's contents
#   documents_<os>_<arch>.tar.gz  the document runtime: Python, the document
#                                 libraries, one font family and their
#                                 licences (Linux, macOS)
#   pdfium_windows_amd64.zip      a pdfium/ folder, for `omnipus pdf-renderer
#                                 register` (Windows registers, AD-12)
#
# <os>_<arch> are Go's names: linux_amd64, linux_arm64, darwin_arm64,
# darwin_amd64 (the names install.sh and check-release-contents.sh expect).
# A tarball holds the folder's contents at its top level: install.sh unpacks
# it straight into the §10 folder.
#
# usage: build-components.sh <platform> <out-dir> <download-dir>
#   platform: linux-amd64 linux-arm64 darwin-arm64 darwin-amd64 windows-amd64
#
# Runs on the platform's own runner: the renderer is compiled natively
# (native/omnipus-pdfium/build.sh, which verifies its own pins) and both
# components are started once here, so a broken build stops the release
# instead of reaching a user.
#
# Output:
#   <out-dir>/stage/{pdfium,documents}/   the unpacked component folders
#   <out-dir>/release/                    the release files, nothing else
#
# The document runtime is a pinned relocatable CPython (pins.env, SHA-256
# checked) with the libraries from documents-requirements.lock installed into
# its own site-packages (pip --require-hashes --only-binary=:all:), DejaVu
# Sans (pins.env, SHA-256 checked) and the licences (including those of the
# libraries compiled into CPython, copied from the pinned "full" archive's
# python/licenses/ and nothing else from it), fingerprinted by
# documents-manifest.py. Before packing, tests/p8/test_native_packaging.py
# runs against the folder made read-only: exact versions import, one .docx,
# .xlsx, .pptx and .pdf are written, the manifest covers every file. Its
# version is OMNIPUS_COMPONENT_VERSION (the release workflow passes the ref
# it builds) or, when unset, `git describe` of this checkout.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
# shellcheck source=pins.env
. "$here/pins.env"

platform="${1:?platform}"
out="${2:?out dir}"
dl="${3:?download dir}"

die() {
  echo "office-pack: $*" >&2
  exit 1
}

case "$platform" in
  linux-amd64|linux-arm64) os=Linux ;;
  darwin-arm64|darwin-amd64) os=Darwin ;;
  windows-amd64) os=Windows ;;
  *) die "unknown platform $platform" ;;
esac
key="${platform/-/_}"

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi
}

python_cmd() {
  if [ "$os" = Windows ]; then echo python; else echo python3; fi
}

# A previous run's document runtime is left read-only only if that run
# failed mid-check; make it removable.
if [ -d "$out/stage/documents" ]; then chmod -R u+w "$out/stage/documents"; fi
rm -rf "$out"
mkdir -p "$out/stage" "$out/release" "$dl"
out="$(cd "$out" && pwd)"
dl="$(cd "$dl" && pwd)"
stage="$out/stage"
release="$out/release"
work="$(mktemp -d)"
cleanup() {
  if [ -d "$stage/documents" ]; then chmod -R u+w "$stage/documents"; fi
  rm -rf "$work"
}
trap cleanup EXIT

# ── PDF renderer ─────────────────────────────────────────────────────────────
bash "$repo/native/omnipus-pdfium/build.sh" "$platform" "$stage/pdfium" "$dl"
"$(python_cmd)" "$here/renderer-smoke.py" "$stage/pdfium"
# ── Document runtime (P8 design §3.1, §7) ────────────────────────────────────
# fetch_pinned <url> <file name> <sha256>: download once into $dl, refuse any
# file whose SHA-256 differs from the pin.
fetch_pinned() {
  local url="$1" name="$2" want="$3"
  local file="$dl/$name"
  if [ ! -f "$file" ]; then
    curl -sSLf --retry 3 --retry-all-errors "$url" -o "$file.part"
    mv "$file.part" "$file"
  fi
  local got
  got="$(sha256 "$file")"
  if [ "$got" != "$want" ]; then
    rm -f "$file"
    die "checksum mismatch for $name: got $got want $want"
  fi
  echo "office-pack: verified $name sha256=$got" >&2
  printf '%s\n' "$file"
}

# The lock's five direct pins must equal ProvisionFirstParty's
# PythonRequirements (P8 design §7: one source of truth for the versions).
check_documents_lock() {
  python3 - "$repo/pkg/documentruntime/provision.go" "$here/documents-requirements.lock" <<'PY'
import re, sys
go, lock = (open(p).read() for p in sys.argv[1:])
norm = lambda n: re.sub(r"[-_.]+", "-", n).lower()
want = {}
for m in re.finditer(r'\{Import: "([^"]+)"(?:, Distribution: "([^"]+)")?, Version: "([^"]+)"\}', go):
    want[norm(m.group(2) or m.group(1))] = m.group(3)
if len(want) != 5:
    sys.exit(f"office-pack: expected 5 requirements in provision.go, found {sorted(want)}")
pins = {}
for line in lock.replace("\\\n", " ").splitlines():
    line = line.split("#", 1)[0].strip()
    m = re.match(r"^([A-Za-z0-9_.-]+)==([^\s;]+)", line)
    if m:
        pins[norm(m.group(1))] = m.group(2)
bad = {name: (version, pins.get(name)) for name, version in want.items() if pins.get(name) != version}
if bad:
    sys.exit(f"office-pack: documents-requirements.lock differs from ProvisionFirstParty (want, lock): {bad}")
print(f"office-pack: lock pins equal ProvisionFirstParty: {sorted(want.items())}")
PY
}

# copy_bundled_licenses <full archive> <dest>: unpack ONLY python/licenses/
# from a python-build-standalone "full" archive (zstd tar) and copy its
# files to <dest>. Refuses an empty folder and anything but regular files.
copy_bundled_licenses() {
  local archive="$1" dest="$2" src="$work/full-licenses"
  command -v zstd >/dev/null 2>&1 || die "zstd is needed to unpack $(basename "$archive")"
  rm -rf "$src"
  mkdir -p "$src" "$dest"
  zstd -dc "$archive" | tar -xf - -C "$src" python/licenses \
    || die "cannot unpack python/licenses from $(basename "$archive")"
  [ -d "$src/python/licenses" ] || die "$(basename "$archive") has no python/licenses folder"
  local odd
  odd="$(find "$src/python/licenses" -mindepth 1 ! -type f)" || die "cannot list the bundled licences"
  [ -z "$odd" ] || die "python/licenses holds something other than files: $odd"
  local n
  n="$(find "$src/python/licenses" -type f | wc -l | tr -d ' ')"
  [ "$n" -gt 0 ] || die "$(basename "$archive") has an empty python/licenses folder"
  cp -R "$src/python/licenses/." "$dest/" || die "cannot copy the bundled licences"
  echo "office-pack: $n licence file(s) of the libraries compiled into CPython"
}

build_documents() {
  local py_name_var="DOCUMENTS_PYTHON_ARCHIVE_$key" py_sha_var="DOCUMENTS_PYTHON_SHA256_$key"
  local py_name="${!py_name_var:-}" py_sha="${!py_sha_var:-}"
  [ -n "$py_name" ] && [ -n "$py_sha" ] || die "pins.env has no document Python for $key"
  local full_name_var="DOCUMENTS_PYTHON_FULL_ARCHIVE_$key" full_sha_var="DOCUMENTS_PYTHON_FULL_SHA256_$key"
  local full_name="${!full_name_var:-}" full_sha="${!full_sha_var:-}"
  [ -n "$full_name" ] && [ -n "$full_sha" ] || die "pins.env has no full Python archive (licences) for $key"
  check_documents_lock

  local py_archive full_archive font_archive
  py_archive="$(fetch_pinned "$DOCUMENTS_PYTHON_BASE_URL/${py_name//+/%2B}" "$py_name" "$py_sha")"
  full_archive="$(fetch_pinned "$DOCUMENTS_PYTHON_BASE_URL/${full_name//+/%2B}" "$full_name" "$full_sha")"
  font_archive="$(fetch_pinned "$DOCUMENTS_FONT_URL" "$(basename "$DOCUMENTS_FONT_URL")" "$DOCUMENTS_FONT_SHA256")"

  local docs="$stage/documents" unpack="$work/documents-unpack"
  mkdir -p "$unpack"
  tar -xzf "$py_archive" -C "$unpack"
  [ -d "$unpack/python" ] || die "$py_name has no python/ folder"
  mv "$unpack/python" "$docs"

  # bin/python3 is the manifest's executable, and the gateway fingerprints
  # only regular files: make it the real interpreter and point the
  # versioned name and bin/python at it (links inside the folder).
  local versioned="python${DOCUMENTS_PYTHON_VERSION%.*}"
  [ -f "$docs/bin/$versioned" ] && [ ! -L "$docs/bin/$versioned" ] \
    || die "$py_name has no interpreter file bin/$versioned"
  rm -f "$docs/bin/python3" "$docs/bin/python"
  mv "$docs/bin/$versioned" "$docs/bin/python3"
  ln -s python3 "$docs/bin/$versioned"
  ln -s python3 "$docs/bin/python"
  local py="$docs/bin/python3" got
  got="$("$py" -I -c 'import platform; print(platform.python_version())')" \
    || die "the document Python does not start"
  [ "$got" = "$DOCUMENTS_PYTHON_VERSION" ] || die "the document Python is $got, want $DOCUMENTS_PYTHON_VERSION"

  # The libraries: exactly the lock, hashed, wheels only, from PyPI (the
  # isolated pip ignores any PIP_* setting or pip.conf on the runner).
  # --no-compile: pip would byte-compile every .py it installs, including
  # scripts it puts in bin/ (XlsxWriter's vba_extract.py), leaving
  # bin/__pycache__ files that record this build folder. The compileall
  # step below compiles lib/ once instead.
  "$py" -I -m pip --isolated install --disable-pip-version-check --no-cache-dir --no-input \
    --require-hashes --only-binary=:all: --no-warn-script-location --no-compile \
    -r "$here/documents-requirements.lock" \
    || die "pip could not install documents-requirements.lock"
  "$py" -I -m pip --isolated check || die "the installed document libraries have unmet dependencies"

  # pip writes console scripts whose first line names this build folder's
  # absolute path, which does not exist on a user's machine. The skills do
  # not use them: remove them, then refuse anything in bin/ that still
  # names the build folder.
  local f head2 leftover rc
  for f in "$docs"/bin/*; do
    [ -f "$f" ] && [ ! -L "$f" ] || continue
    [ "$(head -c 2 "$f")" = "#!" ] || continue
    head2="$(head -n 2 "$f")"
    case "$head2" in
      *"$docs"*)
        echo "office-pack: removing console script $(basename "$f") (absolute build path)"
        rm -f "$f"
        ;;
    esac
  done
  rc=0
  leftover="$(grep -rlF -- "$docs" "$docs/bin")" || rc=$?
  case "$rc" in
    0) die "files in the document runtime's bin/ name the build folder: $leftover" ;;
    1) ;;
    *) die "cannot scan the document runtime's bin/ (grep exit $rc)" ;;
  esac

  # Compile once with hash-checked bytecode that is never rewritten: the
  # installed folder is read-only for agents, and the manifest below
  # fingerprints the result. -f replaces the bytecode Python cached while
  # pip ran; -s strips this build folder from the source path recorded in
  # each file (Python substitutes the real path when it loads one).
  "$py" -I -m compileall -q -j 0 -f --invalidation-mode unchecked-hash -s "$docs" "$docs/lib/$versioned" \
    || die "compileall failed in the document runtime"

  # One font family (regular, bold, italic) and its licence.
  mkdir -p "$docs/fonts" "$docs/licenses" "$work/font"
  tar -xjf "$font_archive" -C "$work/font"
  for f in $DOCUMENTS_FONT_FILES; do
    [ -f "$work/font/$DOCUMENTS_FONT_DIR/ttf/$f" ] || die "$f missing from $(basename "$DOCUMENTS_FONT_URL")"
    cp "$work/font/$DOCUMENTS_FONT_DIR/ttf/$f" "$docs/fonts/$f"
  done
  cp "$work/font/$DOCUMENTS_FONT_DIR/LICENSE" "$docs/licenses/font-DejaVu-LICENSE.txt"

  # Licence evidence: the interpreter's and every installed distribution's
  # own licence files (pip and its vendored packages included). A
  # distribution without one stops the build.
  cp "$docs/lib/$versioned/LICENSE.txt" "$docs/licenses/python-$DOCUMENTS_PYTHON_VERSION-LICENSE.txt"
  copy_bundled_licenses "$full_archive" "$docs/licenses/python-bundled"
  "$py" -I - "$docs/licenses" <<'PY' || die "licence collection failed"
import importlib.metadata as md, pathlib, re, shutil, sys
out = pathlib.Path(sys.argv[1])
pattern = re.compile(r"(?i)^(licen[cs]e|copying|notice|authors)")
missing = []
for dist in md.distributions():
    name, version = dist.metadata["Name"], dist.version
    found = 0
    for rel in dist.files or []:
        parts = rel.parts
        if not parts or not parts[0].endswith(".dist-info") or not pattern.match(parts[-1]):
            continue
        src = pathlib.Path(dist.locate_file(rel))
        dest = out / f"{re.sub(r'[-_.]+', '-', name).lower()}-{version}" / pathlib.Path(*parts[1:])
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src, dest)
        found += 1
    print(f"office-pack: {name} {version}: {found} licence file(s)")
    if not found:
        missing.append(f"{name} {version}")
if missing:
    sys.exit(f"office-pack: no licence file shipped by: {', '.join(missing)}")
PY

  # Nothing that ships may name this build folder, which does not exist on
  # a user's machine (the bin/ check above stays as the early stop).
  rc=0
  leftover="$(grep -rlF -- "$docs" "$docs")" || rc=$?
  case "$rc" in
    0) die "files in the document runtime name the build folder: $leftover" ;;
    1) ;;
    *) die "cannot scan the document runtime (grep exit $rc)" ;;
  esac

  local version="${OMNIPUS_COMPONENT_VERSION:-}"
  if [ -z "$version" ]; then
    version="$(git -C "$repo" describe --tags --always --dirty)" || die "cannot name the component version"
  fi
  # The manifest's platform is the existing hyphen form (component.Platform),
  # e.g. linux-amd64; the release file name keeps the underscore $key.
  "$py" -I "$here/documents-manifest.py" "$docs" "$version" "$platform" \
    || die "the documents manifest was not written"

  # Smoke on the folder exactly as it ships, read-only so nothing it runs
  # can add or change a file after the manifest.
  chmod -R a-w "$docs"
  OMNIPUS_P8_DOCUMENTS_ROOT="$docs" python3 "$repo/tests/p8/test_native_packaging.py" \
    || die "the document runtime smoke (tests/p8/test_native_packaging.py) failed"
  chmod -R u+w "$docs"
}

if [ "$os" != Windows ]; then
  build_documents
fi

# ── Release files ────────────────────────────────────────────────────────────
# COPYFILE_DISABLE keeps macOS tar from adding AppleDouble (._*) entries.
pack_tar() { # <name> <folder>
  COPYFILE_DISABLE=1 tar -czf "$release/$1" -C "$stage/$2" .
}
if [ "$os" = Windows ]; then
  (cd "$stage" && python -m zipfile -c "$release/pdfium_$key.zip" pdfium)
else
  pack_tar "pdfium_$key.tar.gz" pdfium
fi
if [ "$os" != Windows ]; then
  pack_tar "documents_$key.tar.gz" documents
fi

echo "office-pack: release files for $platform:"
for f in "$release"/*; do
  printf '  %s  %s bytes  sha256=%s\n' "$(basename "$f")" "$(wc -c < "$f" | tr -d ' ')" "$(sha256 "$f")"
done
