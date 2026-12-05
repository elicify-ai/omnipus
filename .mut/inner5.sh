#!/bin/bash
# Round 6 (cr R5-A): RED run of markAskWorkspace.test.ts on production as at HEAD, plus types and lint.
cd "$(dirname "$0")/.." || exit 9
O=.mut/logs5
mkdir -p $O
MA_T=src/components/library/mark-ask/markAskWorkspace.test.ts
export npm_config_cache=/cache/npm
npm ci --ignore-scripts >/dev/null 2>&1 || echo npm-ci-failed > $O/npm-ci.failed
hdr() { { echo "$MUT_HEAD"; echo "HEAVY_SLOT=$HEAVY_SLOT run=$1 started=$(date -u +%FT%TZ)"; echo "production: $2"; } > $O/$1.log; }
run() { local id=$1; shift; local t0=$(date +%s); "$@" >> $O/$id.log 2>&1; echo "exit=$?  wall=$(( $(date +%s) - t0 ))s" >> $O/$id.log; }
hdr red "production as at HEAD (b1afb361c production, no R5-A fix)"
run red npx vitest run $MA_T --reporter=verbose
hdr typecheck-lint "production as at HEAD"
run typecheck-lint npx tsc -p tsconfig.app.json --noEmit
run typecheck-lint npx eslint $MA_T
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
exit 0
