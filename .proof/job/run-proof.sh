#!/usr/bin/env bash
set -euo pipefail
job=$1
inputs=$2
fixed_commit=$3
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/none} ]] || exit 78
[[ $fixed_commit == d282edd7e38a811f9ee5c47b0cce874c99c632f6 ]] || { printf "STOP: exact instrumented commit mismatch\n" >&2; exit 78; }
volume=$RUNNER_TEMP
job=$(realpath -e "$job")
inputs=$(realpath -e "$inputs")
umask 077
check_disk() {
  df -h "$volume"
  local free_kib
  free_kib=$(df --output=avail -k "$volume" | (read -r _; read -r n; printf "%s\n" "$n"))
  if (( free_kib < $1 * 1024 * 1024 )); then printf "STOP: scratch volume has less than %s GiB free\n" "$1"; exit 78; fi
}
check_disk 11
build=$(mktemp -d "$volume/fr.XXXXXXXX")
mkdir "$build/go"
GOTMPDIR=$build/go
LV_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
printf "RUN=%s slot=remote mode=capture-reconnect repaired=%s target=10\n" "$build" "$fixed_commit"
printf "HOST name=%s image=%s os=%s arch=%s cpus=%s load=%s\n" "$(hostname)" "${ImageOS:-OPEN}" "${RUNNER_OS:-Linux}" "${RUNNER_ARCH:-$(uname -m)}" "$(nproc)" "$(< /proc/loadavg)"
export LV_CHROME OMNIPUS_BROWSER_E2E=1
export TMPDIR=$build GOTMPDIR GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 NO_COLOR=1 LV_JOB=$job
unset LV_DIAG_FILE LV_DIAG_HOLD_FILE LV_DIAG_WRONG_TAB
"$LV_CHROME" --version
go version
sha256sum "$job"/* "$inputs/fixed.tar.gz" "$inputs/fixed/"*.patch
prepare_variant() (
  local variant=$1 commit=$2 tree=$build/$1
  check_disk 6
  python3 -I "$job/require-archive.py" "$inputs/$variant.tar.gz" "$commit" || exit 78
  mkdir "$tree"
  tar -xf "$inputs/$variant.tar.gz" -C "$tree"
  cd "$tree" || exit 78
  [[ ! -e node_modules && ! -e pkg/gateway/spa ]]
  sha256sum package.json package-lock.json > "$build/lockfiles.sha256"
  npm ci --prefer-offline --no-audit --fund=false
  check_disk 6
  ./node_modules/.bin/vite build --outDir "$tree/pkg/gateway/spa"
  [[ -s pkg/gateway/spa/index.html && -d pkg/gateway/spa/assets ]]
  local patch
  for patch in stations.patch capture-trace.patch; do
    printf "BUILD_OVERLAY %s %s\n" "$variant" "$patch"
    git apply --check "$inputs/$variant/$patch"
    git apply "$inputs/$variant/$patch"
  done
  check_disk 6
  go build -p 1 -tags goolm,stdjson,s1seams -o "$build/omnipus-$variant" ./cmd/omnipus
  mkdir "$build/setup-$variant"
  python3 -I "$job/prepare-diagnostic.py" "$job" "$build/setup-$variant" "$tree"
  sha256sum "$build/omnipus-$variant" tests/e2e/browser-silent-tab-diagnostic.spec.ts
)
prepare_variant fixed "$fixed_commit"
unset GOTMPDIR
run_row() (
  local variant=$1 group=$2 block=$3 id=$4
  local tree=$build/$variant
  cd "$tree" || exit 78
  export LV_MODE=campaign LV_VARIANT=$variant LV_BLOCK=$block LV_FRESH_ID=$id LV_PROOF_GROUP=$group
  export LV_SOURCE=$tree LV_RUN=$build/$block
  (( ${#LV_RUN} < 45 )) || { printf "STOP: Chrome scratch path too long: %s\n" "$LV_RUN" >&2; exit 78; }
  export TMPDIR=$LV_RUN OMNIPUS_HOME=$LV_RUN/omnipus-home LV_DIAG_FILE=$LV_RUN/stations.jsonl
  mkdir -p "$OMNIPUS_HOME" || exit 78
  cp "$build/setup-$variant/"{round6-e2e.config.mjs,round6-e2e-setup.mjs,fixture-proxy.mjs} "$LV_RUN/" || exit 78
  ln -s "$tree/node_modules" "$LV_RUN/node_modules" || exit 78
  ln -s "$build/omnipus-$variant" "$LV_RUN/omnipus" || exit 78
  local port internal ports
  ports=$(node -e "const n=require(\"node:net\"); const a=n.createServer(),b=n.createServer(); a.listen(0,\"127.0.0.1\",()=>b.listen(0,\"127.0.0.1\",()=>{console.log(a.address().port,b.address().port);a.close();b.close()}))") || exit 78
  read -r port internal <<< "$ports"
  export OMNIPUS_URL="http://127.0.0.1:$port" LV_INTERNAL_PORT=$internal
  printf "BLOCK %s version=%s group=%s id=%s fresh_gateway=1 load=%s\n" "$block" "$variant" "$group" "$id" "$(< /proc/loadavg)"
  local rc=0 stream_rc=0 stream_pub
  local -a test_cmd=(node node_modules/playwright/cli.js test tests/e2e/browser-silent-tab-diagnostic.spec.ts --config "$LV_RUN/round6-e2e.config.mjs" --project chromium --grep "LV timed viewport and first gesture proof$")
  python3 -I "$job/stream-jsonl.py" "$LV_RUN" "$block" "$variant" &
  stream_pub=$!
  "${test_cmd[@]}" || rc=$?
  printf "complete\n" > "$LV_RUN/stream.done"
  wait "$stream_pub" || stream_rc=$?
  python3 -I "$job/gateway-ingest-log.py" "$LV_RUN/gateway.log" "$block" || stream_rc=$?
  printf "BLOCK_END %s playwright_exit=%s stream_exit=%s\n" "$block" "$rc" "$stream_rc"
  if (( rc != 0 )); then exit "$rc"; fi
  exit "$stream_rc"
)
overall=0 id=0
measure_group() {
  local variant=$1 group=$2 prefix=$3 target=$4 max_attempts=$5
  local attempt=0 count=0 block receipt
  while (( attempt < max_attempts && count < target )); do
    check_disk 6
    attempt=$((attempt+1)); id=$((id+1))
    printf -v block "%s%02d" "$prefix" "$attempt"
    run_row "$variant" "$group" "$block" "$id" || overall=$?
    receipt=$(python3 -I "$job/row-qualification.py" "$build/$block/observations.jsonl")
    printf "QUALIFY block=%s group=%s %s\n" "$block" "$group" "$receipt"
    if [[ $receipt == qualified=1\ * ]]; then count=$((count+1)); fi
  done
  printf "GROUP_END %s attempted=%s qualified=%s target=%s\n" "$group" "$attempt" "$count" "$target"
  if (( count != target )); then overall=1; fi
}
measure_group fixed fixed-early D 10 20
df -h "$volume"
exit "$overall"
