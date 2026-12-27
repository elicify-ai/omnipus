#!/usr/bin/env bash
# Side panel tests: row 2 only when a number of tries is given, else all rows.
rows=()
[ "$#" -eq 0 ] || rows=(-g 'row 2 Library|row 2 Browser')
echo "+ rows: ${rows[*]:-all} $*"
exec npx playwright test tests/e2e/chat-panel-keeps-place.spec.ts --config=tests/e2e/chat-panel-keeps-place.local.config.ts "${rows[@]}" "$@"
