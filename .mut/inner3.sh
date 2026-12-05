#!/bin/bash
# Counting-clock row: green on the head, red under P-rectangle, and a probe that prints the real read count.
cd "$(dirname "$0")/.." || exit 9
mkdir -p .mut/logs3 .mut/orig3
FF_T=src/components/library/preview/xlsxFormulaFill.test.ts
PR_T=src/components/library/preview/xlsxPrepare.test.ts
PR=src/components/library/preview/xlsxPrepare.ts
cp $PR $PR_T .mut/orig3/
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > .mut/logs3/npm-ci.failed
hdr() { { echo "$MUT_HEAD"; echo "HEAVY_SLOT=$HEAVY_SLOT run=$1 started=$(date -u +%FT%TZ) (test edits uncommitted on this head)"; } > .mut/logs3/$1.log; }
L=.mut/logs3
hdr green
npx vitest run $FF_T $PR_T --reporter=verbose >> $L/green.log 2>&1; echo "exit=$?" >> $L/green.log
hdr P-rectangle
python3 -I .mut/mutate.py P-rectangle >> $L/P-rectangle.log 2>&1
diff -u .mut/orig3/xlsxPrepare.ts $PR --label a/$PR --label b/$PR >> $L/P-rectangle.log
t0=$(date +%s); timeout 600 npx vitest run $PR_T --reporter=verbose >> $L/P-rectangle.log 2>&1; echo "exit=$?  wall=$(( $(date +%s) - t0 ))s" >> $L/P-rectangle.log
cp .mut/orig3/xlsxPrepare.ts $PR
hdr probe-read-count
echo "probe: the count assertion is forced to fail (limit -1) so its message prints the real read count on the unmutated head" >> $L/probe-read-count.log
sed -i 's/).toBeLessThanOrEqual(READ_LIMIT)/).toBeLessThanOrEqual(-1)/' $PR_T
npx vitest run $PR_T -t 'visiting about its used cells' --reporter=verbose >> $L/probe-read-count.log 2>&1; echo "exit=$?" >> $L/probe-read-count.log
cp .mut/orig3/xlsxPrepare.test.ts $PR_T
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
