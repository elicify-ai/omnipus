#!/usr/bin/env bash
set -euo pipefail
src=$1 run=$2 jobs=$3 binary=$4
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/none} && -d $PROOF_RESULTS && -x $binary ]]
cd "$src" || exit 78
[[ $PWD == "$run/src" && $run == "$RUNNER_TEMP"/old-uat-proof.* ]]
spec=tests/e2e/uat-browser-panel.spec.ts
pristine="$run/pristine-spec.ts"
cp "$spec" "$pristine"
restore() { cp "$pristine" "$spec"; }
trap restore EXIT

failed=0
for fault in freeze-1s-middle fps-below click-off-12; do
  selector=UAT-13
  if [[ $fault == click-off-12 ]]; then selector=UAT-14; fi
  restore
  sha256sum --strict -c "$jobs/manifest.sha256"
  printf '\n=== FAULT %s selector=%s\n' "$fault" "$selector"
  python3 -I "$jobs/apply-fault.py" "$selector" "$fault" "$PROOF_RESULTS/$fault.patch"
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$PROOF_RESULTS/$fault.patch"
  sha256sum "$spec" tests/e2e/fixtures/old-live-panel.ts
  export PLAYWRIGHT_JSON_OUTPUT_NAME="$PROOF_RESULTS/$fault.json"
  args=(test "$spec" --config tests/e2e/fixtures/old-live-panel.config.ts --project chromium
    --workers 1 --retries 0 --repeat-each 1 --grep "$selector —" --output "$run/$fault" --reporter=list,json)
  printf 'command:'; printf ' %q' ./node_modules/.bin/playwright "${args[@]}"; printf '\n'
  rc=0
  ./node_modules/.bin/playwright "${args[@]}" || rc=$?
  printf '%s playwright_exit=%s\n' "$fault" "$rc"
  proof_rc=0
  python3 -I "$jobs/check-fault.py" "$fault" "$rc" "$PLAYWRIGHT_JSON_OUTPUT_NAME" || proof_rc=$?
  printf '%s proof_exit=%s\n' "$fault" "$proof_rc"
  if [[ $proof_rc -ne 0 ]]; then failed=1; fi
done
restore
sha256sum --strict -c "$jobs/manifest.sha256"
exit "$failed"
