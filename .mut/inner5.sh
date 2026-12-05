#!/bin/bash
# Round 5: the new rows as they stand (no production change), then one mutation at a time.
cd "$(dirname "$0")/.." || exit 9
mkdir -p .mut/logs5 .mut/orig5
MA=src/components/library/mark-ask/markAskWorkspace.test.ts
CS=src/components/chat/ChatScreen.markAskRefusalNoRetry.test.tsx
PROD="src/lib/bound-send.ts src/components/chat/ChatScreen.tsx"
for f in $PROD; do cp "$f" ".mut/orig5/$(basename $f)"; done
restore() { for f in $PROD; do cp ".mut/orig5/$(basename $f)" "$f"; done; }
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > .mut/logs5/npm-ci.failed
run() { # id tests...
  local m=$1; shift
  local L=.mut/logs5/$m.log
  echo "$MUT_HEAD" > "$L"
  echo "HEAVY_SLOT=$HEAVY_SLOT  run=$m  started=$(date -u +%FT%TZ)  (test files uncommitted on this head)" >> "$L"
  if [ "$m" = red ]; then echo "no production change" >> "$L"
  else python3 -I .mut/mutate.py "$m" >> "$L" 2>&1 || { echo "exit=apply-failed" >> "$L"; restore; return; }
  fi
  for f in $PROD; do diff -u ".mut/orig5/$(basename $f)" "$f" --label "a/$f" --label "b/$f"; done >> "$L"
  timeout 900 npx vitest run "$@" --reporter=verbose >> "$L" 2>&1
  echo "exit=$?" >> "$L"
  restore
}
run red $MA $CS
run c2 $MA
run q $MA
run r $CS
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
