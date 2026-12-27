#!/usr/bin/env bash
# unit.sh NAME: one unit test of the drawn-row average, without a browser; prints the hash of every file it uses
set -uo pipefail
dir=scratch-d5-20261227
case "$1" in
  average-above-reader) pattern='keeps above-reader estimates through a split change' ;;
  average-only) pattern='holds composite estimates while reading' ;;
  measurement-lifecycle) pattern='holds ordinary estimates through an 80→40 change' ;;
  *) echo "INVALID: unknown test $1"; exit 1 ;;
esac
sha256sum "$dir"/* tests/chat-history-paging/average-reading.ts
sha256sum -c --quiet scripts/proof-1772/unit-files.sha256 || { echo "INVALID: files differ from the list"; exit 1; }
npx vitest run "$dir/141-$1-observed.test.tsx" --config "$dir/141-diagnostic-180.vite.config.ts" -t "$pattern" --reporter verbose
