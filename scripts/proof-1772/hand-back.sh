#!/usr/bin/env bash
# The row about a saved hand-back line that is opened and closed again. First the list of what was found.
set -euo pipefail
row=(npx playwright test tests/e2e/chat-helper-hand-back.spec.ts --config=scripts/proof-1772/hand-back.config.ts --project=default
  --grep "repeatedly opening a saved helper hand-back keeps the chat working\$")
"${row[@]}" --list | sed "s/^/found: /"
export PLAYWRIGHT_LIST_PRINT_STEPS=1
exec "${row[@]}" --reporter=list --workers=1 --retries=0 "$@"
