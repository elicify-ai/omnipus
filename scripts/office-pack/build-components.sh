#!/usr/bin/env bash
# Builds the PDF renderer component for one platform and packs it as the
# separate release download the installer fetches (office-preview spec §10,
# founder decisions 2026-11-19):
#
#   pdfium_<os>_<arch>.tar.gz   the renderer folder's contents
#   pdfium_windows_amd64.zip    a pdfium/ folder, for `omnipus pdf-renderer
#                               register` (Windows registers, AD-12)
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
# (native/omnipus-pdfium/build.sh, which verifies its own pins) and started
# once here, so a broken build stops the release instead of reaching a user.
#
# Output:
#   <out-dir>/stage/pdfium/   the unpacked component folder
#   <out-dir>/release/        the release files, nothing else
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"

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

rm -rf "$out"
mkdir -p "$out/stage" "$out/release" "$dl"
out="$(cd "$out" && pwd)"
dl="$(cd "$dl" && pwd)"
stage="$out/stage"
release="$out/release"

# ── PDF renderer ─────────────────────────────────────────────────────────────
bash "$repo/native/omnipus-pdfium/build.sh" "$platform" "$stage/pdfium" "$dl"
"$(python_cmd)" "$here/renderer-smoke.py" "$stage/pdfium"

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

echo "office-pack: release files for $platform:"
for f in "$release"/*; do
  printf '  %s  %s bytes  sha256=%s\n' "$(basename "$f")" "$(wc -c < "$f" | tr -d ' ')" "$(sha256 "$f")"
done
