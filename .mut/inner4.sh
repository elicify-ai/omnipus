#!/bin/bash
# Round r5-read fixes: proofs for the reworked refusal guard, the cleaned identical row,
# the tightened counting row. One production variant at a time, restored after each run.
cd "$(dirname "$0")/.." || exit 9
O=.mut/logs4
mkdir -p $O .mut/orig4
CS=src/components/chat/ChatScreen.tsx
DR=src/store/chat/drafts.ts
PR=src/components/library/preview/xlsxPrepare.ts
cp $CS $DR $PR .mut/orig4/
REF_T=src/components/chat/ChatScreen.markAskRefusalNoRetry.test.tsx
MA_T=src/components/library/mark-ask/markAskWorkspace.test.ts
XP_T=src/components/library/preview/xlsxPrepare.test.ts
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > $O/npm-ci.failed
restore() { cp .mut/orig4/ChatScreen.tsx $CS; cp .mut/orig4/drafts.ts $DR; cp .mut/orig4/xlsxPrepare.ts $PR; }
hdr() { { echo "$MUT_HEAD"; echo "HEAVY_SLOT=$HEAVY_SLOT run=$1 started=$(date -u +%FT%TZ)"; echo "production: $2"; } > $O/$1.log; }
run() { # id cmd...
  local id=$1; shift
  local t0=$(date +%s)
  "$@" >> $O/$id.log 2>&1
  echo "exit=$?  wall=$(( $(date +%s) - t0 ))s" >> $O/$id.log
}

# 1. With XD's fix 2f914557a (ChatScreen.tsx + drafts.ts): every row green.
hdr fixed "ChatScreen.tsx and src/store/chat/drafts.ts from 2f914557a (Retry button deleted, identical asks refused); tests from HEAD"
cp .mut/fix/ChatScreen.tsx $CS; cp .mut/fix/drafts.ts $DR
run fixed npx vitest run $REF_T $MA_T --reporter=verbose
restore

# 2. BLOCKER mutation: fix drafts.ts, but ChatScreen.tsx as at 455a52db3 (the ORIGINAL
#    AssistantMessageRetryButton and its mount inside AssistantMessage's action bar).
hdr mut-retry-restored "drafts.ts from 2f914557a; ChatScreen.tsx = git show 455a52db3 (original AssistantMessageRetryButton + its mount in AssistantMessage)"
cp .mut/fix/drafts.ts $DR; cp .mut/fix/ChatScreen.455a52db3.tsx $CS
diff -u .mut/fix/ChatScreen.tsx $CS --label a/$CS@2f914557a --label b/$CS@455a52db3 >> $O/mut-retry-restored.log
run mut-retry-restored npx vitest run $REF_T --reporter=verbose
restore

# 3. Red today: production exactly as at HEAD (= 4ddb15c2f, no 2f914557a).
hdr head-prod "production files as at HEAD (4ddb15c2f production, 2f914557a absent)"
run head-prod npx vitest run $MA_T $REF_T --reporter=verbose
restore

# 4. Counting row and the rest of xlsxPrepare.test.ts green on HEAD production.
hdr xlsx-green "production as at HEAD"
run xlsx-green npx vitest run $XP_T --reporter=verbose
restore

# 5. P-rectangle: the counting row must be red (READ_LIMIT 200).
hdr xlsx-P-rectangle "xlsxPrepare.ts with mutation P-rectangle"
python3 -I .mut/mutate.py P-rectangle >> $O/xlsx-P-rectangle.log 2>&1
diff -u .mut/orig4/xlsxPrepare.ts $PR --label a/$PR --label b/$PR >> $O/xlsx-P-rectangle.log
run xlsx-P-rectangle timeout 300 npx vitest run $XP_T -t 'visiting about its used cells' --reporter=verbose
restore

# 6. Types and lint for the three test files.
hdr typecheck-lint "production as at HEAD"
run typecheck-lint npx tsc -p tsconfig.app.json --noEmit
run typecheck-lint npx eslint $REF_T $MA_T $XP_T

restore
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
