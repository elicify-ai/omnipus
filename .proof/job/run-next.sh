#!/usr/bin/env bash
set -euo pipefail
umask 077
if (( $# != 6 )); then
  printf "usage: run-next.sh JOB FIXED_SHA FIXED_ARCHIVE RELEASE_SHA RELEASE_ARCHIVE FIXED_STATIONS_PATCH\n" >&2
  exit 78
fi
job=$(realpath -e "$1"); fixed_commit=$2; fixed_archive=$(realpath -e "$3")
release_commit=$4; release_archive=$(realpath -e "$5"); fixed_patch=$(realpath -e "$6")
exact_release=0f08c1b993f142c83073a7b780cd2bd06260c8eb
[[ $fixed_commit =~ ^[0-9a-f]{40}$ && $fixed_commit != "$exact_release" && $release_commit == "$exact_release" ]] || { printf "STOP: exact repaired SHA and pinned release SHA required\n" >&2; exit 78; }
root=$(pwd -P)
if [[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]]; then
  place=github-hosted
  [[ -n ${RUNNER_TEMP:-} && $RUNNER_TEMP == /* && -w $RUNNER_TEMP ]] || { printf "STOP: writable private RUNNER_TEMP required\n" >&2; exit 78; }
  volume=$RUNNER_TEMP
  for path in "$job" "$fixed_archive" "$release_archive" "$fixed_patch"; do
    [[ $path == "$root"/* ]] || { printf "STOP: stage all inputs inside the authorized checkout\n" >&2; exit 78; }
  done
elif [[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]]; then
  place=remote
  volume=/cache
  exec 9>/cache/teamc-e2e.lock
  flock 9
else
  printf "STOP: exclusive build machine or GitHub-hosted Linux required; never fall back to the pod\n" >&2
  exit 78
fi
printf "COMMIT repaired=%s release=%s machine=%s\n" "$fixed_commit" "$release_commit" "$place"
check_disk() {
  local free_kib
  free_kib=$(df --output=avail -k "$volume" | (read -r _; read -r n; printf "%s\n" "$n"))
  printf "DISK free_kib=%s required_gib=%s\n" "$free_kib" "$1"
  if (( free_kib < $1*1024*1024 )); then printf "STOP: scratch volume has less than %s GiB free\n" "$1"; exit 78; fi
}
check_disk 11
if [[ $place == remote ]]; then
  mkdir -p /cache/gotmp /cache/teamc-e2e
  build=$(mktemp -d /cache/teamc-e2e/nx.XXXXXXXX)
  GOTMPDIR=/cache/gotmp
  LV_CHROME=/home/dev/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome
else
  build=$(mktemp -d "$volume/nx.XXXXXXXX")
  mkdir "$build/go"
  GOTMPDIR=$build/go
  LV_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium || command -v chromium-browser) || { printf "STOP: Chrome executable not on hosted runner PATH\n" >&2; exit 78; }
fi
if [[ $place == remote && -n ${LV_SAFE_OUT:-} ]]; then
  [[ $LV_SAFE_OUT == "$(dirname "$fixed_archive")"/out && -d $LV_SAFE_OUT ]] || { printf "STOP: invalid safe receipt output folder\n" >&2; exit 78; }
  publish_dir=$LV_SAFE_OUT
  [[ ! -e $publish_dir/evidence.jsonl ]] || { printf "STOP: receipt already exists; use a new input folder\n" >&2; exit 78; }
else
  publish_dir=$(mktemp -d "$build/safe.XXXXXXXX")
fi
evidence=$publish_dir/evidence.jsonl
: > "$evidence"
printf "SAFE_RECEIPT=%s RAW_PRIVATE_RUN=%s\n" "$evidence" "$build"
printf "HOST name=%s image=%s arch=%s cpus=%s load=%s\n" "$(hostname)" "${ImageOS:-unknown}" "$(uname -m)" "$(nproc)" "$(< /proc/loadavg)"
export LV_CHROME OMNIPUS_BROWSER_E2E=1 TMPDIR=$build GOTMPDIR GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 NO_COLOR=1 LV_JOB=$job
unset LV_DIAG_FILE LV_DIAG_HOLD_FILE LV_DIAG_WRONG_TAB
"$LV_CHROME" --version
node --version
go version
sha256sum "$job"/* "$fixed_archive" "$release_archive" "$fixed_patch"
python3 -I "$job/require-archive.py" "$fixed_archive" "$fixed_commit"
python3 -I "$job/require-archive.py" "$release_archive" "$release_commit"
prepare_variant() (
  local variant=$1 archive=$2 tree=$build/$1
  check_disk 6
  mkdir "$tree"
  tar -xf "$archive" -C "$tree"
  cd "$tree" || exit 78
  [[ ! -e node_modules && ! -e pkg/gateway/spa ]]
  if [[ $variant == fixed ]]; then
    sha256sum package.json package-lock.json > "$build/lockfiles.sha256"
    npm ci --prefer-offline --no-audit --fund=false
  elif sha256sum --check "$build/lockfiles.sha256"; then
    ln -s "$build/fixed/node_modules" node_modules
  else
    printf "LOCKFILES differ: independent npm ci, require 9 GiB before installing\n"
    check_disk 9
    npm ci --prefer-offline --no-audit --fund=false
  fi
  check_disk 6
  ./node_modules/.bin/vite build --outDir "$tree/pkg/gateway/spa" > "$build/$variant-spa.log" 2>&1 || { printf "STOP: SPA build failed; see private per-variant log\n" >&2; exit 1; }
  [[ -s pkg/gateway/spa/index.html && -d pkg/gateway/spa/assets ]]
  if [[ $variant == fixed ]]; then
    printf "DIAGNOSTIC_OVERLAY fixed stations-only\n"
    git apply --check "$fixed_patch"
    git apply "$fixed_patch"
    mkdir "$build/measure"
    python3 -I "$job/make-next-overlay.py" tree "$build/measure"
    node --check "$build/measure/instrumented-encoder.js"
    sha256sum "$build/measure/capture-trace.patch"
    git apply --check "$build/measure/capture-trace.patch"
    git apply "$build/measure/capture-trace.patch"
  else
    printf "DIAGNOSTIC_OVERLAY release none\n"
  fi
  check_disk 6
  go build -p 1 -tags goolm,stdjson,s1seams -o "$build/omnipus-$variant" ./cmd/omnipus
  mkdir "$build/setup-$variant"
  python3 -I "$job/prepare-next.py" "$job" "$build/setup-$variant" "$tree"
  sha256sum "$build/omnipus-$variant" tests/e2e/browser-next-proof.spec.ts
)
prepare_variant fixed "$fixed_archive"
prepare_variant release "$release_archive"
unset GOTMPDIR
run_row() (
  local variant=$1 group=$2 block=$3 id=$4 repeat=$5 test_variant=$1
  if [[ $variant == sound ]]; then test_variant=fixed; fi
  local tree=$build/$test_variant
  cd "$tree" || exit 78
  export LV_MODE=campaign LV_VARIANT=$variant LV_BLOCK=$block LV_FRESH_ID=$id LV_PROOF_GROUP=$group LV_REPEAT=$repeat
  export LV_SOURCE=$tree LV_RUN=$build/$block
  (( ${#LV_RUN} < 45 )) || { printf "STOP: Chrome scratch path too long\n" >&2; exit 78; }
  export TMPDIR=$LV_RUN OMNIPUS_HOME=$LV_RUN/omnipus-home
  unset LV_DIAG_FILE LV_GAP_SCHEDULE LV_PACE_MS
  if [[ $variant == fixed ]]; then export LV_DIAG_FILE=$LV_RUN/stations.jsonl; fi
  mkdir -p "$OMNIPUS_HOME" || exit 78
  cp "$build/setup-$test_variant/"{round6-e2e.config.mjs,round6-e2e-setup.mjs,fixture-proxy.mjs} "$LV_RUN/" || exit 78
  ln -s "$tree/node_modules" "$LV_RUN/node_modules" || exit 78
  ln -s "$build/omnipus-$test_variant" "$LV_RUN/omnipus" || exit 78
  local port internal ports grep rc=0 score=0 provider=0
  ports=$(node -e "const n=require(\"node:net\"); const a=n.createServer(),b=n.createServer(); a.listen(0,\"127.0.0.1\",()=>b.listen(0,\"127.0.0.1\",()=>{console.log(a.address().port,b.address().port);a.close();b.close()}))") || exit 78
  read -r port internal <<< "$ports"
  export OMNIPUS_URL="http://127.0.0.1:$port" LV_INTERNAL_PORT=$internal
  if [[ $variant == sound ]]; then
    grep="LV next candidate short sound comparison$"
    export LV_OPENS=5 LV_SWITCHES=5
  else
    grep="LV next candidate fresh and repeated gestures$"
  fi
  printf "BLOCK %s version=%s group=%s id=%s repeat=%s\n" "$block" "$variant" "$group" "$id" "$repeat"
  node node_modules/playwright/cli.js test tests/e2e/browser-next-proof.spec.ts --config "$LV_RUN/round6-e2e.config.mjs" --project chromium --grep "$grep" > "$LV_RUN/playwright.log" 2>&1 || rc=$?
  if grep -Fxq "E2E_PROVIDER_RECEIPT completed=1 errors=0 real_model_calls=0" "$LV_RUN/playwright.log"; then
    printf "E2E_PROVIDER_RECEIPT completed=1 errors=0 real_model_calls=0\n"
  else provider=2; fi
  python3 -I "$job/score-next.py" row "$LV_RUN" "$block" "$variant" "$evidence" > "$LV_RUN/projection.log" || score=$?
  while IFS= read -r line; do printf "%s\n" "$line"; done < "$LV_RUN/projection.log"
  printf "BLOCK_END %s playwright_exit=%s score_exit=%s provider_receipt_exit=%s\n" "$block" "$rc" "$score" "$provider"
  if (( rc != 0 )); then exit "$rc"; fi
  if (( score != 0 )); then exit "$score"; fi
  exit "$provider"
)
overall=0 id=0
measure_group() {
  local variant=$1 group=$2 prefix=$3 target=$4 max_attempts=$5 repeat_target=$6
  local attempt=0 count=0 chosen=0 block repeat
  while (( attempt<max_attempts && count<target )); do
    check_disk 6
    attempt=$((attempt+1)); id=$((id+1)); repeat=0
    printf -v block "%s%02d" "$prefix" "$attempt"
    if (( chosen<repeat_target )); then repeat=1; fi
    run_row "$variant" "$group" "$block" "$id" "$repeat" || overall=$?
    if [[ -f $build/$block/projection.log ]] && grep -q "^ROW qualified=1 " "$build/$block/projection.log"; then
      count=$((count+1))
      if (( repeat )); then chosen=$((chosen+1)); fi
    fi
  done
  printf "GROUP_END %s attempted=%s qualified=%s target=%s selected_repeat=%s repeat_target=%s\n" "$group" "$attempt" "$count" "$target" "$chosen" "$repeat_target"
  if (( count!=target || chosen!=repeat_target )); then overall=2; fi
}
measure_group fixed fixed-late L 20 26 5
measure_group fixed fixed-early E 20 30 0
measure_group release release-late R 10 14 3
check_disk 6
run_row sound sound A01 "$((id+1))" 0 || overall=$?
summary=0
python3 -I "$job/score-next.py" summary "$evidence" || summary=$?
check_disk 6
if (( summary==1 )); then exit 1; fi
if (( overall!=0 )); then exit "$overall"; fi
exit "$summary"
