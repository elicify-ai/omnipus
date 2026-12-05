#!/bin/bash
# Inside one heavy job: baseline, then one timing mutation at a time (apply, run its test file, restore).
cd "$(dirname "$0")/.." || exit 9
mkdir -p .mut/logs .mut/orig
FF_T=src/components/library/preview/xlsxFormulaFill.test.ts
PR_T=src/components/library/preview/xlsxPrepare.test.ts
PROD="src/components/library/preview/xlsxFormulaFill.ts src/components/library/preview/xlsxPrepare.ts"
for f in $PROD; do cp "$f" ".mut/orig/$(basename $f)"; done
restore() { for f in $PROD; do cp ".mut/orig/$(basename $f)" "$f"; done; }
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > .mut/logs/npm-ci.failed
run() { # id tests...
  local m=$1; shift
  local L=.mut/logs/$m.log
  echo "$MUT_HEAD" > "$L"
  echo "HEAVY_SLOT=$HEAVY_SLOT  mutation=$m  started=$(date -u +%FT%TZ)" >> "$L"
  if [ "$m" = baseline ]; then echo "mutation baseline: no change" >> "$L"
  else python3 -I .mut/mutate.py "$m" >> "$L" 2>&1 || { echo "exit=apply-failed" >> "$L"; restore; return; }
  fi
  for f in $PROD; do diff -u ".mut/orig/$(basename $f)" "$f" --label "a/$f" --label "b/$f"; done >> "$L"
  local t0=$(date +%s)
  timeout 900 npx vitest run "$@" --reporter=verbose >> "$L" 2>&1
  echo "exit=$?  wall=$(( $(date +%s) - t0 ))s" >> "$L"
  restore
}
run baseline $FF_T $PR_T
run F-noclamp $FF_T
run P-rectangle $PR_T
run P-nocap $PR_T
run P-nocap-keepnotice $PR_T
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
