# bac363a91e01b2641fc7f44608b0c90bbe3aed85
tracked=$(git status --porcelain --untracked-files=no) && [ -z "$tracked" ] || { printf 'refusing: tracked source changes or status failure\n'; exit 75; }
set -u
ROOT=/workspace/scratch/2051-ta-next
SHA=bac363a91e01b2641fc7f44608b0c90bbe3aed85
JOB="$ROOT/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic"
OUT="$JOB/results"
[ "$PWD" = "$ROOT" ] || exit 2
[ "$(git rev-parse HEAD)" = "$SHA" ] || exit 3
[ "$HEAVY_SLOT" != remote ] || exit 75
[ "$(<"$ROOT/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/client.exit")" = 0 ] || exit 4
mkdir -p "$OUT/before" "$OUT/after" "$JOB/tmp"
export TMPDIR="$JOB/tmp"
export OMNIPUS_BINARY="$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/omnipus"
export OMNIPUS_EXPECT_BUILD_SHA="$SHA"
SUMMARY="$OUT/summary.log"
printf '%s\nstarted=%s\nheavy_slot=%s\nmutants=none\nselection=one heading diagnostic\nclean_typecheck_client_exit=0\n' "$SHA" "$(date -u +%FT%TZ)" "$HEAVY_SLOT" > "$SUMMARY"
OVERALL=1
finish() {
  local final_rc=$?
  trap - EXIT
  local result=$OVERALL
  if [ "$final_rc" -ne 0 ]; then result=1; fi
  printf 'dependency_cleanup=not performed (pod NO-DELETE)\nfinished=%s\njob_exit=%s\n' "$(date -u +%FT%TZ)" "$result" >> "$SUMMARY"
  printf '%s\n' "$result" > "$OUT/job.exit"
  exit "$result"
}
trap finish EXIT
phase() {
  local label=$1; shift
  printf '%s %s\n' "$(date -u +%FT%TZ)" "$label" >> "$SUMMARY"
  printf '%q ' "$@" > "$OUT/$label.command"; printf '\n' >> "$OUT/$label.command"
  printf '%s\n' "$SHA" > "$OUT/$label.log"
  "$@" >> "$OUT/$label.log" 2>&1
  local rc=$?
  printf '%s\n' "$rc" > "$OUT/$label.exit"
  printf '%s_exit=%s\n' "$label" "$rc" >> "$SUMMARY"
  return "$rc"
}
collect() {
  node node_modules/@playwright/test/cli.js test "$JOB/heading.spec.mjs" --config="$JOB/playwright.config.mjs" --list --reporter=json --workers=1 --retries=0 > "$OUT/collection.json" 2> "$OUT/collection.stderr.log"
}
run_all() {
  local failed=0 rc
  phase INPUTS_BEFORE node "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/verify.mjs" files "$OUT/before" || return $?
  phase BINARY_BEFORE sha256sum -c "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/binary.sha256" || return $?
  phase COLLECTION collect
  rc=$?; phase COLLECTION_CENSUS python3 -I "$JOB/census.py" collection "$rc" || return $?
  phase DIAGNOSTIC node node_modules/@playwright/test/cli.js test "$JOB/heading.spec.mjs" --config="$JOB/playwright.config.mjs" --workers=1 --retries=0
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase DIAGNOSTIC_CENSUS python3 -I "$JOB/census.py" execution "$rc"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase BINARY_AFTER sha256sum -c "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/binary.sha256"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase INPUTS_AFTER node "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/verify.mjs" files "$OUT/after"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  return "$failed"
}
run_all
OVERALL=$?
