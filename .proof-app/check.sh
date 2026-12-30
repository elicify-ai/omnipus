#!/bin/bash
# Quick check of the joined version before the full run.
set -uo pipefail
echo "HEAD ad7c7a6e7fa398cfca4a6e0d37fa16ebcc5f1e9c"; bad=0
s() { local n=$1; shift; "$@" > "/tmp/$n.log" 2>&1; local rc=$?; echo "== $n exit=$rc $(date -u +%T)"; tail -n 6 "/tmp/$n.log" | cut -c1-300; [ $rc = 0 ] || { bad=1; grep -E "FAIL|error|Error" "/tmp/$n.log" | head -40 | cut -c1-300; }; }
s install npm ci --no-audit --no-fund
s types npm run typecheck
s shards bash scripts/e2e-shards.sh check
s eslint npx eslint src/components/chat tests/e2e/chat-scrollbar-hold.spec.ts tests/e2e/chat-scroll-settle.spec.ts tests/e2e/chat-code-block-keeps-place.spec.ts tests/chat-history-paging
s units npx vitest run src/components/chat/useHistoryViewport src/components/chat/ChatScreen
s guides go test -tags goolm,stdjson -count=1 -run "Copies|Docs|Guide" ./pkg/gateway
echo "== done bad=$bad"; exit $bad
