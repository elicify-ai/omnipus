#!/usr/bin/env bash
# Run several test files in one runner job, one vitest process per file, one at
# a time. Print hashes first. Exit is the first non-zero file exit.
[ "${HEAVY_SLOT:-}" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)" || exit 2
cd "$TREE" || exit 2
if [ "$#" -lt 2 ]; then
  printf 'usage: run-frontend-files.sh receipt-name test-file... (hashes are taken of each)\n' >&2
  exit 2
fi
NAME=$1
shift
OUT="$TREE/job-ta/receipts/$NAME"
if [ -e "$OUT" ]; then
  printf 'receipt already exists: %s\n' "$OUT" >&2
  exit 2
fi
mkdir -p "$OUT" "$TREE/job-ta/tmp/$NAME" || exit 2
export TMPDIR="$TREE/job-ta/tmp/$NAME"
{
  printf 'slot=%s\npwd=%s\n' "$HEAVY_SLOT" "$PWD"
  node --version
  df -h /tmp "$TREE"
  sha256sum "$@"
  printf 'command per file: npx --no-install vitest run <file>\n'
} > "$OUT/meta.log.txt"
while IFS= read -r line; do printf '%s\n' "$line"; done < "$OUT/meta.log.txt"
[ -x "$TREE/node_modules/.bin/vitest" ] || { printf 'vitest missing\n' > "$OUT/setup.log.txt"; exit 2; }
first=0
n=0
for f in "$@"; do
  case "$f" in
    *.test.ts|*.test.tsx) ;;
    *) continue ;;
  esac
  n=$((n+1))
  log="$OUT/$(printf '%02d' "$n")-$(basename "$f").log.txt"
  npx --no-install vitest run "$f" > "$log" 2>&1
  rc=$?
  printf '%s exit=%s\n' "$f" "$rc" >> "$OUT/summary.txt"
  [ "$first" -eq 0 ] && [ "$rc" -ne 0 ] && first=$rc
done
printf 'files=%s first_nonzero=%s receipt=%s\n' "$n" "$first" "$OUT"
exit "$first"
