#!/bin/sh
# Run inside each unmodified Noble image as UID 1001, before the Node overlay.
set -eu
required=${1:?}
printf 'PYTHON3 command -v: '
if command -v python3; then
  printf 'PYTHON3 version: '
  python3 --version
else
  printf 'MISSING\nPYTHON3 version: unavailable\n'
fi
printf 'NATIVE NODE: '; node --version
printf 'NATIVE NPM: '; npm --version
missing=0
for program in sh bash tar gzip git node npm npx env mkdir cp mv; do
  if found=$(command -v "$program"); then
    printf 'TOOL required %-12s %s\n' "$program" "$found"
  else
    printf 'TOOL required %-12s MISSING\n' "$program"
    missing=1
  fi
done
# Python is used by the old Playwright server; Go/history Python calls are
# outside these images. The remaining probes are diagnostics, not new gates.
for program in python python3 xz ls find sort xargs sed grep curl jq zstd ldd fc-list Xvfb xvfb-run make gcc g++ pkg-config; do
  if found=$(command -v "$program"); then
    printf 'TOOL diagnostic %-12s %s\n' "$program" "$found"
  else
    printf 'TOOL diagnostic %-12s MISSING\n' "$program"
  fi
done
if [ "$required" = new ] && [ "$missing" = 1 ]; then exit 1; fi
