#!/usr/bin/env bash
# Lists the Back rows and checks the types of the tests.
failed=0
npx playwright test tests/e2e/chat-panel-keeps-place.spec.ts --config=tests/e2e/chat-panel-keeps-place.local.config.ts -g "back button" --list
code=$?; echo "list exit=$code"; [ "$code" -eq 0 ] || failed=1
npx tsc -p tsconfig.tests.json --noEmit
code=$?; echo "types exit=$code"; [ "$code" -eq 0 ] || failed=1
npx eslint tests/e2e/chat-panel-keeps-place.spec.ts
code=$?; echo "lint exit=$code"; [ "$code" -eq 0 ] || failed=1
exit "$failed"
