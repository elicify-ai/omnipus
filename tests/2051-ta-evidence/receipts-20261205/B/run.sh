# 35e934e791295239c6095ad899e677d1ffe169f0
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
set -u
ROOT=/workspace/scratch/2051-ta-next
SHA=35e934e791295239c6095ad899e677d1ffe169f0
JOB="$ROOT/tests/2051-ta-evidence/receipts-20261205/B"
OUT="$JOB/results"
[ "$PWD" = "$ROOT" ] || exit 2
mkdir -p "$OUT/probes" "$OUT/sc101" "$JOB/tmp"
export TMPDIR="$JOB/tmp"
export npm_config_cache=/cache/npm
export OMNIPUS_BINARY="$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/omnipus"
export OMNIPUS_EXPECT_BUILD_SHA=bac363a91e01b2641fc7f44608b0c90bbe3aed85
SUMMARY="$OUT/summary.log"
printf '%s\nstarted=%s\nheavy_slot=%s\nmutants=none\nrunner_git_commands=none\nselection=one exact Go root twice; two heading probes; one UXH-1\nnative_binary_sha=bac363a91e01b2641fc7f44608b0c90bbe3aed85 (not the test-only source head)\n' "$SHA" "$(date -u +%FT%TZ)" "$HEAVY_SLOT" > "$SUMMARY"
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
  printf '%q ' "$@" > "$OUT/$label.command"; printf '\n' >> "$OUT/$label.command"
  printf '%s\n' "$SHA" > "$OUT/$label.log"
  "$@" >> "$OUT/$label.log" 2>&1
  local rc=$?
  printf '%s\n' "$rc" > "$OUT/$label.exit"
  printf '%s_exit=%s\n' "$label" "$rc" >> "$SUMMARY"
  return "$rc"
}
collect() {
  local kind=$1 config=$2 file=$3
  node node_modules/@playwright/test/cli.js test "$file" --config="$config" --list --reporter=json --workers=1 --retries=0 > "$OUT/$kind/collection.json" 2> "$OUT/$kind/collection.stderr.log"
}
snapshot_prerequisite() {
  [ ! -e "$ROOT/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/snapshots" ] || return 1
  [ ! -e "$ROOT/tests/2051-ta-evidence/receipts-20261205/retirement-inputs/successors-at-head" ] || return 1
  printf 'Historical TypeScript snapshot roots absent; no tsconfig or assertion change.\n'
}
run_all() {
  local failed=0 rc repetition kind config file
  phase INPUTS_BEFORE python3 -I "$JOB/check-inputs.py" "$OUT/files-before.json" || return $?
  phase HARNESS_BEFORE sha256sum -c "$JOB/harness.sha256" || return $?
  phase BINARY_BEFORE sha256sum -c "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/binary.sha256" || return $?
  phase GO_VERSION go version || return $?
  phase GO_CENSUS_INSTRUMENT python3 -I "$JOB/go-census.py" --instrument || return $?
  phase BROWSER_CENSUS_INSTRUMENT python3 -I "$JOB/browser-census.py" --instrument || return $?
  for repetition in 1 2; do
    phase "GO_$repetition" env CGO_ENABLED=0 go test -p 1 -count=1 -tags goolm,stdjson -run '^TestLockedSystemAgents_SkillOverridesReadOnlyAndNoSkillToolPolicy$' -json ./pkg/gateway/
    rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
    phase "GO_${repetition}_CENSUS" python3 -I "$JOB/go-census.py" "$OUT/GO_$repetition.log" "$rc" "$OUT/GO_$repetition.census.json"
    rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  done
  phase SNAPSHOT_PREREQUISITE snapshot_prerequisite || return $?
  phase INSTALL npm ci --ignore-scripts || return $?
  phase TYPECHECK npm run typecheck || return $?
  for kind in probes sc101; do
    if [ "$kind" = probes ]; then config="$JOB/probes.config.mjs"; file="$JOB/cold-heading.spec.mjs";
    else config="$JOB/sc101.config.mjs"; file="$ROOT/tests/e2e/skills-tools.spec.ts"; fi
    phase "${kind}_COLLECTION" collect "$kind" "$config" "$file"
    rc=$?; phase "${kind}_COLLECTION_CENSUS" python3 -I "$JOB/browser-census.py" "$kind" collection "$rc" || return $?
    phase "$kind" node node_modules/@playwright/test/cli.js test "$file" --config="$config" --workers=1 --retries=0
    rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
    phase "${kind}_CENSUS" python3 -I "$JOB/browser-census.py" "$kind" execution "$rc"
    rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  done
  phase BINARY_AFTER sha256sum -c "$ROOT/tests/2051-ta-evidence/receipts-20261205/C/results/native/binary.sha256"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase INPUTS_AFTER python3 -I "$JOB/check-inputs.py" "$OUT/files-after.json"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase HARNESS_AFTER sha256sum -c "$JOB/harness.sha256"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  return "$failed"
}
run_all
OVERALL=$?
if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules; fi
