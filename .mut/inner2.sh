#!/bin/bash
# F-noclamp again, ONE row at a time (the whole file hung >900 s under this mutation: a synchronous
# grind is not interrupted by vitest's testTimeout). Row A: the replacement row. Row B: the old
# stopwatch row's test (value semantics, where the old 2000 ms line used to sit).
cd "$(dirname "$0")/.." || exit 9
mkdir -p .mut/logs2 .mut/orig2
FF_T=src/components/library/preview/xlsxFormulaFill.test.ts
P=src/components/library/preview/xlsxFormulaFill.ts
cp $P .mut/orig2/
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > .mut/logs2/npm-ci.failed
one() { # id title-filter
  local L=.mut/logs2/$1.log
  { echo "$MUT_HEAD"; echo "HEAVY_SLOT=$HEAVY_SLOT run=$1 filter=$2 started=$(date -u +%FT%TZ)"; } > $L
  python3 -I .mut/mutate.py F-noclamp >> $L 2>&1
  diff -u .mut/orig2/xlsxFormulaFill.ts $P --label a/$P --label b/$P >> $L
  local t0=$(date +%s)
  timeout 300 npx vitest run $FF_T -t "$2" --reporter=verbose >> $L 2>&1
  echo "exit=$?  wall=$(( $(date +%s) - t0 ))s" >> $L
  cp .mut/orig2/xlsxFormulaFill.ts $P
}
one F-noclamp-newrow 'whole-column SUMs over a sheet used to the row limit finish'
one F-noclamp-oldrow 'SUM\(B:B\) evaluates over the used range only'
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
