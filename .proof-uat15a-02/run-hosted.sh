#!/usr/bin/env bash
# Run the UAT-15 agent fault probes in the hosted work-area copy; never edits the checkout.
set -euo pipefail
src=$1 run=$2 jobs=$3 batchfile=$4 binary=$5
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/none} ]] || { printf 'STOP: hosted runner required\n' >&2; exit 78; }
[[ -d $src && -x $binary ]] || { printf 'STOP: missing work area or binary\n' >&2; exit 78; }
cd "$src" || exit 78
[[ $PWD == "$run/src" ]] || { printf 'STOP: not in the hosted work area: %s\n' "$PWD" >&2; exit 78; }
export OMNIPUS_BINARY="$binary"
spec=tests/e2e/uat-browser-panel.spec.ts
fixture=tests/e2e/fixtures/old-live-panel.ts
mkdir -p "$run/pristine" "$jobs/results"
cp "$spec" "$run/pristine/spec.ts"
cp "$fixture" "$run/pristine/fixture.ts"
restore() {
  cp "$run/pristine/spec.ts" "$spec"
  cp "$run/pristine/fixture.ts" "$fixture"
}
trap restore EXIT
print_hashes() {
  printf 'pre-test hashes:\n'
  sha256sum "$spec" "$fixture" tests/e2e/fixtures/old-live-panel.config.ts tests/e2e/fixtures/skip-tracking.ts package-lock.json go.mod
}
while IFS=';' read -r selector fault; do
  [[ -z $selector || ${selector:0:1} == "#" ]] && continue
  restore
  python3 -I "$jobs/audit-faults.py" "$selector" "$fault" "$run/$fault.patch"
  cp "$run/$fault.patch" "$jobs/results/$fault.patch"
  printf '\n=== FAULT %s selector=%s\n' "$fault" "$selector"
  printf 'execution-only diff:\n'
  cat "$run/$fault.patch"
  print_hashes
  esc=$(printf '%s —' "$selector" | sed -e 's/(/\\(/g' -e 's/)/\\)/g')
  out="$run/$fault"
  export PLAYWRIGHT_JSON_OUTPUT_NAME="$out.json"
  args=(test "$spec" --config tests/e2e/fixtures/old-live-panel.config.ts --project chromium --workers 1 --retries 0 --repeat-each 1 --grep "$esc" --output "$out" --reporter=list,json)
  printf 'command:'
  printf ' %q' ./node_modules/.bin/playwright "${args[@]}"
  printf '\n'
  rc=0
  ./node_modules/.bin/playwright "${args[@]}" || rc=$?
  printf '%s playwright_exit=%s\n' "$fault" "$rc"
  if [[ -f $out.json ]]; then
    cp "$out.json" "$jobs/results/$fault.json"
    jq -c '.stats' "$out.json" || true
    jq -r '[.suites[] | recurse(.suites[]?) | .specs[]? | .title as $t | .tests[] | {title:$t, status, expectedStatus, results:[.results[] | {status, retry}]}] | map(select((.status != "expected") or (.expectedStatus != "passed"))) | .[] | "ROW \(.title) status=\(.status) expected=\(.expectedStatus) results=\(.results|tostring)"' "$out.json" 2>/dev/null || true
    jq -r '[.suites[] | recurse(.suites[]?) | .specs[]? | .title as $t | .tests[] | .results[] | .error?.message? | strings | "ERROR \($t): \(. | gsub("\n"; " ") | .[0:600])"] | .[]' "$out.json" 2>/dev/null || true
    jq -r '.. | objects | select(.name? == "local-fixture-receipt") | .body? | select(type == "string") | @base64d | "RECEIPT " + .' "$out.json" 2>/dev/null || true
  else
    printf 'no json report at %s\n' "$out.json"
  fi
done < "$batchfile"
restore
printf 'post-test restored hashes:\n'
sha256sum "$spec" "$fixture"
printf 'results copied under %s/results\n' "$jobs"
ls -la "$jobs/results"
df -h "$RUNNER_TEMP"
