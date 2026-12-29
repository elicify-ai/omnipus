#!/usr/bin/env bash
# This script is a long-only synthetic diagnosis. It neither uploads nor dispatches jobs.
set -euo pipefail
umask 077
set +x

stop() { printf "STOP: %s\n" "$1" >&2; exit "${2:-78}"; }
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux && $(uname -s) == Linux ]] || stop "GitHub-hosted Linux runner required"
[[ $# == 3 ]] || stop "usage: run-pitch-github.sh release-0f08c1b993.tar.gz current-9d0f2ab32a.tar.gz new-receipt-folder"
[[ ${RUNNER_TEMP:-} == /* && ${GITHUB_WORKSPACE:-} == /* ]] || stop "missing hosted runner directories"
runner_temp=$(realpath -e -- "$RUNNER_TEMP" 2>/dev/null) || stop "invalid runner temporary directory"
workspace=$(realpath -e -- "$GITHUB_WORKSPACE" 2>/dev/null) || stop "invalid runner workspace"
[[ -d $runner_temp && $runner_temp != / && -d $workspace && $workspace != / ]] || stop "unsafe runner directories"
job=$(realpath -e -- "$(dirname -- "$0")" 2>/dev/null) || stop "missing diagnostic harness"
release_archive=$(realpath -e -- "$1" 2>/dev/null) || stop "missing release archive"
current_archive=$(realpath -e -- "$2" 2>/dev/null) || stop "missing current archive"
receipts=$(realpath -m -- "$3" 2>/dev/null) || stop "invalid receipt directory"
[[ $receipts == "$workspace/"* && $receipts != "$runner_temp/"* && $receipts != "$job/"* && ! -e $receipts ]] || stop "receipt folder must be new and inside job workspace"
[[ $job == "$workspace/"* ]] || stop "diagnostic harness must be in job workspace"
[[ $runner_temp != "$receipts" && $runner_temp != "$receipts/"* ]] || stop "receipt and diagnostic work areas must be separate"

chrome=""
for candidate in google-chrome google-chrome-stable chromium chromium-browser chrome; do
  if found=$(command -v "$candidate") && [[ -x $found ]]; then chrome=$found; break; fi
done
[[ -n $chrome ]] || stop "Chrome not found on PATH"
chrome_version=$("$chrome" --version 2>/dev/null) || stop "cannot read Chrome version"
[[ $chrome_version =~ [0-9]+\.[0-9]+\.[0-9]+\.[0-9]+ ]] || stop "unrecognized Chrome version"
version=${BASH_REMATCH[0]}
check_space() {
  local available
  available=$(df --output=avail -k -- "$runner_temp" 2>/dev/null | (read -r _; read -r n; printf "%s" "$n")) || stop "cannot read runner disk space"
  [[ $available =~ ^[0-9]+$ ]] || stop "invalid runner disk space reading"
  (( available >= 11*1024*1024 )) || stop "less than 11 GiB free under RUNNER_TEMP"
  printf "SPACE_KIB %s\n" "$available"
}
check_space
private=$(mktemp -d -- "$runner_temp/lv-pitch-long.XXXXXXXX") || stop "cannot create private runner work directory"
mkdir -- "$private/blocks" "$private/go-tmp" "$private/build-tmp" || stop "cannot initialize private runner work directory"
python3 -I "$job/verify-archives.py" "$release_archive" "$current_archive" >"$private/archive.log" 2>&1 || stop "archive commit, digest or member validation failed"
grep -oE "^ARCHIVE_OK commit=[0-9a-f]{40} sha256=[0-9a-f]{64}$" "$private/archive.log"
cap_hash=$(sha256sum -- "$job/cap-1h.patch" 2>/dev/null) || stop "cannot read cap patch"
cap_hash=${cap_hash%% *}
[[ $cap_hash == 2058ade09953b07fff46f5a13d8c4d904dc489b347f2a993552121c1fec80591 ]] || stop "wrong one-hour cap patch digest"
mkdir -- "$receipts" || stop "cannot create clean receipt directory"
read -r load1 _ < /proc/loadavg
[[ $load1 =~ ^[0-9]+\.[0-9]+$ ]] || stop "invalid startup load measurement"
printf "HOST runner=github-hosted-linux cpu=%s load1=%s chrome=%s\n" "$(nproc)" "$load1" "$version" | tee "$receipts/runner.txt"
if [[ $version != 160.0.8195.19 ]]; then printf "CHROME_VERSION_DIFFERS_FROM_SHORT_CAMPAIGN\n"; fi

export CI=1 NO_COLOR=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5
export LV_CHROME=$chrome OMNIPUS_BROWSER_E2E=1 LV_JOB=$job
unset LV_DIAG_FILE LV_DIAG_WRONG_TAB LV_DIAG_HOLD_FILE LV_TRACE_STOP DEBUG PWDEBUG
export GOTMPDIR="$private/go-tmp" TMPDIR="$private/build-tmp"

build_one() (
  local variant=$1 archive=$2 tree="$private/tree-$1"
  local setup="$private/setup-$1"
  check_space
  printf "BUILD %s\n" "$variant"
  mkdir -- "$tree" "$setup" || exit "$?"
  tar -xf "$archive" -C "$tree" --no-same-owner --no-same-permissions || exit "$?"
  cd "$tree" || exit 78
  [[ ! -e node_modules && ! -L node_modules && ! -e pkg/gateway/spa ]] || exit 78
  if [[ $variant == R ]]; then
    npm ci --prefer-offline --no-audit --fund=false || exit "$?"
  else
    cmp -s package.json "$private/tree-R/package.json" || exit "$?"
    cmp -s package-lock.json "$private/tree-R/package-lock.json" || exit "$?"
    ln -s -- "$private/tree-R/node_modules" node_modules || exit "$?"
    git apply --check "$job/cap-1h.patch" || exit "$?"
    git apply "$job/cap-1h.patch" || exit "$?"
  fi
  check_space
  ./node_modules/.bin/vite build --outDir "$tree/pkg/gateway/spa" || exit "$?"
  [[ -s pkg/gateway/spa/index.html && -d pkg/gateway/spa/assets ]] || exit 78
  python3 -I "$job/instrument.py" "$job" "$tree" "$variant" || exit "$?"
  gofmt -w pkg/tools/browser/{capture_session,lv_pitch_trace_linux}.go pkg/tools/browser/webrtc/{ingest,lv_pitch_observe}.go || exit "$?"
  node --check pkg/tools/browser/captureext/embedded/encoder.js || exit "$?"
  check_space
  sha256sum pkg/tools/browser/capture_session.go pkg/tools/browser/webrtc/{ingest,lv_pitch_observe}.go pkg/tools/browser/captureext/embedded/encoder.js || exit "$?"
  go build -p 1 -tags goolm,stdjson,s1seams -o "$private/omnipus-$variant" ./cmd/omnipus || exit "$?"
  if [[ $variant == L ]]; then python3 -I "$job/prepare-diagnostic.py" "$job" "$setup" "$tree" || exit "$?"; fi
)
# The private build logs are never copied or printed.
build_r=0; build_one R "$release_archive" >"$private/build-R.log" 2>&1 || build_r=$?
(( build_r == 0 )) || stop "R build failed with exit $build_r" "$build_r"
printf "BUILD_OK R\n"
build_l=0; build_one L "$current_archive" >"$private/build-L.log" 2>&1 || build_l=$?
(( build_l == 0 )) || stop "L build failed with exit $build_l" "$build_l"
printf "BUILD_OK L\n"
unset GOTMPDIR

run_block() (
  set -euo pipefail
  local variant=$1 block=$2 ports port internal sampler verdict=0 machine_error=0
  check_space
  # Use the same fixture and Playwright helpers for both binaries, as on the build runner.
  export LV_VARIANT=$variant LV_BLOCK=$block LV_SOURCE="$private/tree-L" LV_RUN="$private/blocks/$block"
  export LV_LONG=1 LV_TRACE_CONTROL=1 LV_REPEAT=1 TMPDIR="$LV_RUN" OMNIPUS_HOME="$LV_RUN/omnipus-home" LV_DIAG_FILE="$LV_RUN/stations.jsonl"
  mkdir -p -- "$OMNIPUS_HOME" "$LV_RUN/machine" || exit 78
  cp -- "$private/setup-L/"{round6-e2e.config.mjs,round6-e2e-setup.mjs,fixture-proxy.mjs} "$LV_RUN/" || exit 78
  cp -- "$job/pitch-worklet.js" "$LV_RUN/" || exit 78
  ln -s -- "$LV_SOURCE/node_modules" "$LV_RUN/node_modules" || exit 78
  ln -s -- "$private/omnipus-$variant" "$LV_RUN/omnipus" || exit 78
  cd "$LV_SOURCE" || exit 78
  ports=$(node -e "const n=require(\"node:net\"); const a=n.createServer(),b=n.createServer(); a.listen(0,\"127.0.0.1\",()=>b.listen(0,\"127.0.0.1\",()=>{console.log(a.address().port,b.address().port);a.close();b.close()}))" 2>"$LV_RUN/port.log") || exit 78
  read -r port internal <<< "$ports"
  [[ $port =~ ^[0-9]+$ && $internal =~ ^[0-9]+$ && $port != "$internal" ]] || exit 78
  export OMNIPUS_URL="http://127.0.0.1:$port" LV_INTERNAL_PORT=$internal
  printf "BLOCK_START %s\n" "$block"
  python3 -I "$job/machine.py" "$LV_RUN" "$LV_RUN/machine" "$block" 2>"$LV_RUN/machine.log" &
  sampler=$!
  node node_modules/playwright/cli.js test tests/e2e/browser-silent-tab-diagnostic.spec.ts --config "$LV_RUN/round6-e2e.config.mjs" --project chromium --grep "LV pitch diagnostic campaign$" >"$LV_RUN/playwright.log" 2>&1 || verdict=$?
  printf "complete\n" >"$LV_RUN/machine.done" || exit 78
  wait "$sampler" || machine_error=$?
  printf "BLOCK_END %s playwright_exit=%s machine_exit=%s\n" "$block" "$verdict" "$machine_error"
  (( verdict == 0 )) || exit "$verdict"
  (( machine_error == 0 )) || exit "$machine_error"
  grep -qE "^E2E_PROVIDER_RECEIPT completed=1 errors=0 real_model_calls=0$" "$LV_RUN/playwright.log" || exit 79
)
run_block R 01-R || stop "R block incomplete" "$?"
run_block L 02-L || stop "L block incomplete" "$?"
python3 -I "$job/long-receipt-01.py" "$private/blocks" >"$private/counts.jsonl" 2>"$private/counts.log" || stop "could not read both long blocks" 79
python3 -I "$job/clean-receipt.py" "$private/blocks" "$private/counts.jsonl" "$receipts" 2>"$private/receipt.log" || stop "clean receipt validation failed" 79
