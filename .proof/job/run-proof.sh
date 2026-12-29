#!/usr/bin/env bash
set -euo pipefail
job=$1
inputs=$2
mode=$3
fixed_commit=${4:-none}
old_target=${5:-20}
old_commit=9d0f2ab32acbc626195f74133ef09bac0f37cde1
if [[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]]; then
  place=github-hosted
  [[ -n ${RUNNER_TEMP:-} && $RUNNER_TEMP == /* && -d $RUNNER_TEMP ]] || { printf "STOP: hosted runner temporary folder unavailable\n" >&2; exit 78; }
  volume=$RUNNER_TEMP
elif [[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]]; then
  place=remote
  volume=/cache
  exec 9>/cache/teamc-e2e.lock
  flock 9
else
  printf "STOP: exclusive build machine or GitHub-hosted Linux required; never fall back to the pod\n" >&2
  exit 78
fi
[[ $mode == trial || $mode == full ]] || { printf "STOP: choose trial or full\n" >&2; exit 78; }
if [[ $mode == full ]]; then
  [[ $fixed_commit =~ ^[0-9a-f]{40}$ && $fixed_commit != "$old_commit" ]] || { printf "STOP: supply the exact repaired commit\n" >&2; exit 78; }
  [[ $old_target == 10 || $old_target == 20 ]] || { printf "STOP: old baseline target must be 10 or 20\n" >&2; exit 78; }
else
  old_target=1
fi
job=$(realpath -e "$job")
inputs=$(realpath -e "$inputs")
root=$(pwd -P)
if [[ $place == github-hosted ]]; then
  [[ $job == "$root"/* && $inputs == "$root"/* ]] || { printf "STOP: both job and inputs must live in the initial hosted job folder\n" >&2; exit 78; }
fi
umask 077
check_disk() {
  df -h "$volume"
  local free_kib
  free_kib=$(df --output=avail -k "$volume" | (read -r _; read -r n; printf "%s\n" "$n"))
  if (( free_kib < $1 * 1024 * 1024 )); then printf "STOP: scratch volume has less than %s GiB free\n" "$1"; exit 78; fi
}
check_disk 11
if [[ $place == remote ]]; then
  mkdir -p /cache/gotmp /cache/teamc-e2e
  build=$(mktemp -d /cache/teamc-e2e/fc.XXXXXXXX)
  GOTMPDIR=/cache/gotmp
  LV_CHROME=/home/dev/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome
else
  build=$(mktemp -d "$volume/fc.XXXXXXXX")
  mkdir "$build/go"
  GOTMPDIR=$build/go
  LV_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium || command -v chromium-browser) || { printf "STOP: Chrome executable not on the hosted runner PATH\n" >&2; exit 78; }
  publish_dir=$(mktemp -d "$root/proof-receipt.XXXXXXXX")
  printf "PROOF_RECEIPT_DIR %s\n" "$publish_dir"
fi
printf "RUN=%s slot=%s mode=%s repaired=%s old=%s old_target=%s\n" "$build" "$place" "$mode" "$fixed_commit" "$old_commit" "$old_target"
printf "HOST name=%s image=%s os=%s arch=%s cpus=%s load=%s\n" "$(hostname)" "${ImageOS:-OPEN}" "${RUNNER_OS:-Linux}" "${RUNNER_ARCH:-$(uname -m)}" "$(nproc)" "$(< /proc/loadavg)"
export LV_CHROME OMNIPUS_BROWSER_E2E=1
export TMPDIR=$build GOTMPDIR GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 NO_COLOR=1 LV_JOB=$job
unset LV_DIAG_FILE LV_DIAG_HOLD_FILE LV_DIAG_WRONG_TAB
"$LV_CHROME" --version
go version
sha256sum "$job"/* "$inputs/old.tar.gz" "$inputs/old/"*.patch
if [[ $mode == full ]]; then sha256sum "$inputs/fixed.tar.gz" "$inputs/fixed/"*.patch; fi
prepare_variant() (
  local variant=$1 commit=$2 tree=$build/$1
  check_disk 6
  python3 -I "$job/require-archive.py" "$inputs/$variant.tar.gz" "$commit" || exit 78
  mkdir "$tree"
  tar -xf "$inputs/$variant.tar.gz" -C "$tree"
  cd "$tree" || exit 78
  [[ ! -e node_modules && ! -e pkg/gateway/spa ]]
  if [[ $variant == fixed || $mode == trial ]]; then
    sha256sum package.json package-lock.json > "$build/lockfiles.sha256"
    npm ci --prefer-offline --no-audit --fund=false
  else
    sha256sum --check "$build/lockfiles.sha256"
    ln -s "$build/fixed/node_modules" node_modules
  fi
  check_disk 6
  ./node_modules/.bin/vite build --outDir "$tree/pkg/gateway/spa"
  [[ -s pkg/gateway/spa/index.html && -d pkg/gateway/spa/assets ]]
  local patch
  local -a patches=(stations.patch)
  if [[ $variant == old ]]; then patches+=(cap-1h.patch); fi
  for patch in "${patches[@]}"; do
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
if [[ $mode == full ]]; then prepare_variant fixed "$fixed_commit"; fi
prepare_variant old "$old_commit"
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
  if [[ $place == remote ]]; then
    python3 -I "$job/stream-jsonl.py" "$LV_RUN" "$block" "$variant" &
    stream_pub=$!
    "${test_cmd[@]}" || rc=$?
    printf "complete\n" > "$LV_RUN/stream.done"
    wait "$stream_pub" || stream_rc=$?
  else
    "${test_cmd[@]}" > "$LV_RUN/playwright.log" 2>&1 || rc=$?
    python3 -I "$job/publish-proof-row.py" "$LV_RUN" "$block" "$variant" "$publish_dir/evidence.jsonl" || stream_rc=$?
  fi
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
if [[ $mode == trial ]]; then
  measure_group old old-early L 1 1
else
  measure_group fixed fixed-early E 20 30
  measure_group fixed fixed-after C 5 5
  measure_group old old-early L "$old_target" "$((old_target+10))"
fi
df -h "$volume"
exit "$overall"
