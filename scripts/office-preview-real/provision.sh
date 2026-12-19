#!/usr/bin/env bash
# Puts a freshly built PDF renderer on this Linux amd64 runner and exports
# its folder for the tests.
# usage: provision.sh <output dir> <download cache dir>
#
# Renderer: native/omnipus-pdfium/build.sh, which verifies its own pins.
#
# It lands in Omnipus's own-folder layout under <output dir>/prefix:
# prefix/share/omnipus/pdfium. On Linux a component is registered and used
# only strictly inside dir(E)/../share/omnipus (office-preview spec §3.9
# OF-3, OF-4), so the tests take the program path
# E = <output dir>/prefix/bin/omnipus from this folder.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"

out="${1:?output dir}"
dl="${2:?download dir}"

if [ "$(uname -s)-$(uname -m)" != "Linux-x86_64" ]; then
  echo "office-real: this job builds the renderer for Linux x86_64 only" >&2
  exit 2
fi

rm -rf "$out"
mkdir -p "$out" "$dl"
out="$(cd "$out" && pwd)"
dl="$(cd "$dl" && pwd)"

own="$out/prefix/share/omnipus"
mkdir -p "$own"

renderer="$own/pdfium"
bash "$repo/native/omnipus-pdfium/build.sh" linux-amd64 "$renderer" "$dl"
for f in omnipus-pdfium libpdfium.so manifest.json; do
  [ -f "$renderer/$f" ] || { echo "office-real: $f missing from the renderer build" >&2; exit 6; }
done

if [ -n "${GITHUB_ENV:-}" ]; then
  echo "OMNIPUS_TEST_RENDERER_ROOT=$renderer" >> "$GITHUB_ENV"
fi
echo "office-real: renderer=$renderer"
