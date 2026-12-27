#!/usr/bin/env bash
# The rows about the Back button of the browser; ROWS picks some of them by title.
exec npx playwright test tests/e2e/chat-panel-keeps-place.spec.ts --config=tests/e2e/chat-panel-keeps-place.local.config.ts -g "$ROWS" "$@"
