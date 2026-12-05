#!/bin/bash
# Runs inside one heavy job: baseline, then each mutation one at a time (apply, run both test files, restore).
# MUT_HEAD is the worktree HEAD, passed in because .git is not copied to a runner.
cd "$(dirname "$0")/.." || exit 9
mkdir -p .mut/logs
TESTS="src/components/library/mark-ask/markAskWorkspace.test.ts src/lib/bound-send.asserted-workspace.test.ts"
PROD="src/components/library/mark-ask/submitMarkAsk.ts src/store/chat/slices/outbound-lifecycle.ts src/lib/bound-send.ts src/store/chat/drafts.ts"
mkdir -p .mut/orig
for f in $PROD; do cp "$f" ".mut/orig/$(echo $f | tr / _)"; done
restore() { for f in $PROD; do cp ".mut/orig/$(echo $f | tr / _)" "$f"; done; }
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > .mut/logs/npm-ci.failed
for m in baseline $(python3 -I .mut/mutate.py list); do
  L=.mut/logs/$m.log
  echo "$MUT_HEAD" > "$L"
  echo "HEAVY_SLOT=$HEAVY_SLOT  mutation=$m  started=$(date -u +%FT%TZ)" >> "$L"
  if [ "$m" = baseline ]; then echo "mutation baseline: no change (gate head as committed)" >> "$L"
  else python3 -I .mut/mutate.py "$m" >> "$L" 2>&1 || { echo "exit=apply-failed" >> "$L"; restore; continue; }
  fi
  for f in $PROD; do diff -u ".mut/orig/$(echo $f | tr / _)" "$f" --label "a/$f" --label "b/$f"; done >> "$L"
  npx vitest run $TESTS --reporter=verbose >> "$L" 2>&1
  echo "exit=$?" >> "$L"
  restore
done
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
