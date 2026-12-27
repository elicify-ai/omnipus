#!/usr/bin/env bash
# Types, lint and test list for the crash test. Runs all of them; red if one is.
bad=0
check() {
  echo "\$ $*"
  "$@"
  local code=$?
  echo "exit=$code"
  [ "$code" -eq 0 ] || bad=1
}
spec=tests/e2e/chat-crash-roundtrip
harness=tests/e2e/fixtures/chat-crash-roundtrip-harness
check npm run typecheck
check npx eslint "$spec.spec.ts" "$spec.local.config.ts" "$harness"/{main.tsx,record-order.ts,rest.ts,vite.config.ts}
check bash scripts/e2e-shards.sh check
check npm run lint:design-system-locks
check npx playwright test "$spec.spec.ts" --config "$spec.local.config.ts" --project default --list
exit "$bad"
