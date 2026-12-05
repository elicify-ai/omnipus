# bac363a91e01b2641fc7f44608b0c90bbe3aed85
tracked=$(git status --porcelain --untracked-files=no) && [ -z "$tracked" ] || { printf 'refusing: tracked source changes or status failure\n'; exit 75; }
set -u
ROOT=/workspace/scratch/2051-ta-next
SHA=bac363a91e01b2641fc7f44608b0c90bbe3aed85
JOB="$ROOT/tests/2051-ta-evidence/receipts-20261205/C"
OUT="$JOB/results"
SAVED=/workspace/scratch/2051-ta-next-node_modules-saved-20261205
[ "$PWD" = "$ROOT" ] || exit 2
[ "$(git rev-parse HEAD)" = "$SHA" ] || exit 3
[ "$HEAVY_SLOT" != remote ] || exit 75
mkdir -p "$OUT/before" "$OUT/after" "$JOB/tmp" "$OUT/native"
export TMPDIR="$JOB/tmp"
export npm_config_cache=/cache/npm
export OMNIPUS_BINARY="$OUT/native/omnipus"
export OMNIPUS_EXPECT_BUILD_SHA="$SHA"
SUMMARY="$OUT/summary.log"
printf '%s\nstarted=%s\nheavy_slot=%s\nmutants=none\nselection=S-68 overlap: (unanchored)\nsaved_dependencies=%s\n' "$SHA" "$(date -u +%FT%TZ)" "$HEAVY_SLOT" "$SAVED" > "$SUMMARY"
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
  printf '%q ' "$@" > "$OUT/$label.command"
  printf '\n' >> "$OUT/$label.command"
  printf '%s\n' "$SHA" > "$OUT/$label.log"
  "$@" >> "$OUT/$label.log" 2>&1
  local rc=$?
  printf '%s\n' "$rc" > "$OUT/$label.exit"
  printf '%s_exit=%s\n' "$label" "$rc" >> "$SUMMARY"
  return "$rc"
}
preserve_dependencies() {
  if [ -e "$SAVED" ] || [ -L "$SAVED" ]; then printf 'refusing to overwrite saved dependencies\n'; return 4; fi
  [ -d "$ROOT/node_modules" ] || return 4
  mv -- "$ROOT/node_modules" "$SAVED" || return $?
  printf 'Moved existing dependencies without deletion to %s\n' "$SAVED"
}
embed_copy() {
  [ -s "$ROOT/dist/spa/index.html" ] || return 4
  mkdir -p "$ROOT/pkg/gateway/spa" || return $?
  cp -a "$ROOT/dist/spa/." "$ROOT/pkg/gateway/spa/" || return $?
  sha256sum "$ROOT/dist/spa/index.html" "$ROOT/pkg/gateway/spa/index.html"
}
binary_hash() {
  sha256sum "$OMNIPUS_BINARY" > "$OUT/native/binary.sha256" || return $?
  node --input-type=module -e "import fs from 'node:fs'; console.log(fs.readFileSync(process.argv[1],'utf8'))" "$OUT/native/binary.sha256"
}
run_all() {
  local failed=0 rc
  phase HEAD git rev-parse HEAD || return $?
  phase INPUTS_BEFORE node "$JOB/verify.mjs" files "$OUT/before" || return $?
  phase PRESERVE_DEPENDENCIES preserve_dependencies || return $?
  phase INSTALL npm ci --ignore-scripts || return $?
  phase TYPECHECK npm run typecheck
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase SPA node node_modules/vite/bin/vite.js build --emptyOutDir=false || return $?
  phase EMBED_COPY embed_copy || return $?
  phase GO_VERSION go version || return $?
  phase NATIVE_BUILD env CGO_ENABLED=0 go build -tags goolm,stdjson -p 1 -ldflags "-X github.com/elicify-ai/omnipus/pkg/config.Version=0.1.1-2051-overlap -X github.com/elicify-ai/omnipus/pkg/config.GitCommit=$SHA -X github.com/elicify-ai/omnipus/pkg/config.Edition=core" -o "$OMNIPUS_BINARY" ./cmd/omnipus/ || return $?
  phase BINARY_HASH binary_hash || return $?
  phase GO_BUILD_INFO go version -m "$OMNIPUS_BINARY" || return $?
  phase VCS_RECEIPT grep vcs "$OUT/GO_BUILD_INFO.log" || return $?
  phase S68_1 node "$JOB/bootstrap.mjs" S68_1 skills-tools.spec.ts 'S-68 overlap:'
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase S68_1_CENSUS node "$JOB/verify.mjs" playwright "$OUT/S68_1" "$rc"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase S68_2 node "$JOB/bootstrap.mjs" S68_2 skills-tools.spec.ts 'S-68 overlap:'
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase S68_2_CENSUS node "$JOB/verify.mjs" playwright "$OUT/S68_2" "$rc"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase BINARY_AFTER sha256sum -c "$OUT/native/binary.sha256"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  phase INPUTS_AFTER node "$JOB/verify.mjs" files "$OUT/after"
  rc=$?; if [ "$rc" -ne 0 ]; then failed=1; fi
  return "$failed"
}
run_all
OVERALL=$?
