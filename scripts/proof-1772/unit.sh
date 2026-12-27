#!/usr/bin/env bash
# unit.sh real|observed NAME: unit tests of the drawn-row average, without a browser.
# real: the whole test file with the project's own settings and time limits.
# observed: the copy that prints what the page draws and measures, one test, 180 seconds.
# Prints the hash of every file that is used.
set -uo pipefail
dir=scratch-d5-20261227
case "$2" in
  average-above-reader) pattern='keeps above-reader estimates through a split change' ;;
  average-only) pattern='holds composite estimates while reading' ;;
  measurement-lifecycle) pattern='holds ordinary estimates through an 80→40 change' ;;
  *) echo "INVALID: unknown test $2"; exit 1 ;;
esac
cut -d' ' -f3- scripts/proof-1772/unit-files.sha256 | xargs sha256sum
sha256sum -c --quiet scripts/proof-1772/unit-files.sha256 || { echo "INVALID: files differ from the list"; exit 1; }
case "$1" in
  real) npx vitest run "src/components/chat/ChatScreen.history-$2.test.tsx" --reporter verbose ;;
  observed) npx vitest run "$dir/141-$2-observed-repaired.test.tsx" --config "$dir/141-diagnostic-repaired.vite.config.ts" -t "$pattern" --reporter verbose ;;
  *) echo "INVALID: unknown kind $1"; exit 1 ;;
esac
