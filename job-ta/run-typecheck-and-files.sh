#!/usr/bin/env bash
# One runner job: print hashes, run the project typecheck, then run each given
# test file in its own vitest process, one at a time. Exit is the first non-zero
# step (typecheck first).
[ "${HEAVY_SLOT:-}" = remote ] || exit 75
set -u
TREE="$(cd "$(dirname "$0")/.." && pwd)" || exit 2
cd "$TREE" || exit 2
if [ "$#" -lt 3 ]; then
  printf 'usage: run-typecheck-and-files.sh receipt-name hash-list-file test-file...\n' >&2
  exit 2
fi
NAME=$1
HASHLIST=$2
shift 2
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
  while IFS= read -r f; do [ -n "$f" ] && sha256sum "$f"; done < "$HASHLIST"
  printf 'commands: npm run typecheck; then npx --no-install vitest run <file> per file\n'
} > "$OUT/meta.log.txt"
while IFS= read -r line; do printf '%s\n' "$line"; done < "$OUT/meta.log.txt"
[ -x "$TREE/node_modules/.bin/vitest" ] || { printf 'vitest missing\n' > "$OUT/setup.log.txt"; exit 2; }
[ -x "$TREE/node_modules/.bin/tsc" ] || { printf 'tsc missing\n' > "$OUT/setup.log.txt"; exit 2; }
npm run typecheck > "$OUT/typecheck.log.txt" 2>&1
tsc=$?
printf 'typecheck exit=%s\n' "$tsc" >> "$OUT/summary.txt"
first=$tsc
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
printf 'files=%s typecheck=%s first_nonzero=%s receipt=%s\n' "$n" "$tsc" "$first" "$OUT"
exit "$first"
