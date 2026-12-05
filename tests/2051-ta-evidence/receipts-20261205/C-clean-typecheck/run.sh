# bac363a91e01b2641fc7f44608b0c90bbe3aed85
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
set -u
ROOT=/workspace/scratch/2051-ta-next
SHA=bac363a91e01b2641fc7f44608b0c90bbe3aed85
JOB="$ROOT/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck"
OUT="$JOB/results"
[ "$PWD" = "$ROOT" ] || exit 2
[ ! -e "$ROOT/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/snapshots" ] || exit 3
[ ! -e "$ROOT/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/successors-at-head" ] || exit 3
mkdir -p "$OUT/before" "$OUT/after" "$JOB/tmp"
export TMPDIR="$JOB/tmp"
export npm_config_cache=/cache/npm
SUMMARY="$OUT/summary.log"
printf '%s\nstarted=%s\nheavy_slot=%s\nmutants=none\nrunner_git_commands=none\nold_snapshot_roots_absent=true\n' "$SHA" "$(date -u +%FT%TZ)" "$HEAVY_SLOT" > "$SUMMARY"
OVERALL=1
finish() {
  local cleanup_rc=$?
  trap - EXIT
  local result=$OVERALL
  if [ "$cleanup_rc" -ne 0 ]; then result=1; fi
  printf 'dependency_cleanup_exit=%s\nfinished=%s\njob_exit=%s\n' "$cleanup_rc" "$(date -u +%FT%TZ)" "$result" >> "$SUMMARY"
  printf '%s\n' "$result" > "$OUT/job.exit"
  exit "$result"
}
trap finish EXIT
phase() {
  local label=$1; shift
  printf '%s %s\n' "$(date -u +%FT%TZ)" "$label" >> "$SUMMARY"
  printf '%q ' "$@" > "$OUT/$label.command"
  printf '\n' >> "$OUT/$label.command"
  printf '%s\n' "$SHA" > "$OUT/$label.log"
  "$@" >> "$OUT/$label.log" 2>&1
  local rc=$?
  printf '%s\n' "$rc" > "$OUT/$label.exit"
  printf '%s_exit=%s\n' "$label" "$rc" >> "$SUMMARY"
  return "$rc"
}
run_all() {
  local failed=0 rc
  phase INPUTS_BEFORE node "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/verify.mjs" files "$OUT/before" || return $?
  phase INSTALL npm ci --ignore-scripts || return $?
  phase TYPECHECK npm run typecheck
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase INPUTS_AFTER node "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/verify.mjs" files "$OUT/after"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  return "$failed"
}
run_all
OVERALL=$?
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
