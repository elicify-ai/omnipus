#!/usr/bin/env bash
# Run the four restored rows unchanged, five repeats each, in the hosted work area.
set -euo pipefail
src=$1 run=$2 jobs=$3 binary=$4
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/none} ]] || { printf 'STOP: hosted runner required\n' >&2; exit 78; }
[[ -d $src && -x $binary ]] || { printf 'STOP: missing work area or binary\n' >&2; exit 78; }
cd "$src" || exit 78
[[ $PWD == "$run/src" ]] || { printf 'STOP: not in the hosted work area: %s\n' "$PWD" >&2; exit 78; }
export OMNIPUS_BINARY="$binary"
spec=tests/e2e/uat-browser-panel.spec.ts
grep='UAT-(13|14|15 \((human|agent) half\)) —'
out="$run/five"
mkdir -p "$run" "$jobs/results"
printf 'pre-test hashes:\n'
sha256sum "$spec" tests/e2e/fixtures/old-live-panel.ts tests/e2e/fixtures/old-live-panel.config.ts tests/e2e/fixtures/skip-tracking.ts package-lock.json go.mod
printf 'selection check (--list):\n'
list_rc=0
./node_modules/.bin/playwright test "$spec" --config tests/e2e/fixtures/old-live-panel.config.ts --project chromium --grep "$grep" --list || list_rc=$?
printf 'list_exit=%s\n' "$list_rc"
export PLAYWRIGHT_JSON_OUTPUT_NAME="$out.json"
args=(test "$spec" --config tests/e2e/fixtures/old-live-panel.config.ts --project chromium --workers 1 --retries 0 --repeat-each 5 --grep "$grep" --output "$out" --reporter=list,json)
printf 'command:'
printf ' %q' ./node_modules/.bin/playwright "${args[@]}"
printf '\n'
rc=0
./node_modules/.bin/playwright "${args[@]}" || rc=$?
printf 'five_playwright_exit=%s\n' "$rc"
check_rc=1
if [[ -f $out.json ]]; then
  cp "$out.json" "$jobs/results/five.json"
  jq -c '.stats' "$out.json" || true
  jq -r '[.suites[] | recurse(.suites[]?) | .specs[]? | .title as $t | .tests[] | {title:$t, status, expectedStatus, results:[.results[] | {status, retry}]}] | map(select((.status != "expected") or (.expectedStatus != "passed"))) | .[] | "ROW \(.title) status=\(.status) expected=\(.expectedStatus) results=\(.results|tostring)"' "$out.json" 2>/dev/null || true
  jq -r '[.suites[] | recurse(.suites[]?) | .specs[]? | .title as $t | .tests[] | .results[] | .error?.message? | strings | "ERROR \($t): \(. | gsub("\n"; " ") | .[0:600])"] | .[]' "$out.json" 2>/dev/null || true
  jq -r '.. | objects | select(.name? == "local-fixture-receipt") | .body? | select(type == "string") | @base64d | "RECEIPT " + .' "$out.json" 2>/dev/null || true
  check_rc=0
  python3 -I "$jobs/check-five.py" "$out.json" || check_rc=$?
else
  printf 'no json report at %s\n' "$out.json"
fi
printf 'five_check_exit=%s\n' "$check_rc"
printf 'post-test source hashes:\n'
post_rc=0
sha256sum --strict -c "$jobs/manifest.sha256" || post_rc=$?
printf 'manifest_post_exit=%s\n' "$post_rc"
df -h "$RUNNER_TEMP"
if [[ $rc -ne 0 || $check_rc -ne 0 || $post_rc -ne 0 || $list_rc -ne 0 ]]; then
  exit 1
fi
printf 'FIVE_CLEAN_PASS\n'
