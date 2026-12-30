#!/usr/bin/env bash
set -euo pipefail
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT
printf 'source_base=b4213d6c4777d92585f3707fc87c6b9e94644612\n'
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/nonexistent} ]] || {
  printf 'STOP: a GitHub Actions runner with RUNNER_TEMP is required; no Go command was run.\n' >&2
  exit 78
}
cd "$(dirname "$0")/.." || exit 78
proof=.proof-1125-fast-fail
sha256sum -c "$proof/source.sha256"
run=$(mktemp -d "$RUNNER_TEMP/1125-fast-fail.XXXXXXXX")
mkdir -p "$run/go-tmp" pkg/gateway/spa
if [[ ! -f pkg/gateway/spa/index.html ]]; then
  printf '<!doctype html>\n' > pkg/gateway/spa/index.html
fi
export GOTOOLCHAIN=go1.27.5 GOTMPDIR="$run/go-tmp"
name=TestPackageLongOpBodyCeilingCutsSlowReaderAndFreesSlot
python3 -I "$proof/probe.py" prepare "$run"

run_case() {
  local kind=$1 count=$2 cgo=$3 limit=$4 rc=0 log
  shift 4
  log=$(mktemp "$proof/$kind.XXXXXXXX.log") || return
  local cmd=(go test -p 1 -run "^${name}$" -tags goolm,stdjson,s1seams -count "$count" -timeout "$limit" -exec 'env -u GOTMPDIR' -v "$@" ./pkg/gateway)
  {
    printf 'source_base=b4213d6c4777d92585f3707fc87c6b9e94644612\ncase=%s CGO_ENABLED=%s\n' "$kind" "$cgo"
    printf 'command:'; printf ' %q' "${cmd[@]}"; printf '\n'
    sha256sum -c "$proof/source.sha256"
  } > "$log" || return
  CGO_ENABLED="$cgo" "${cmd[@]}" >> "$log" 2>&1 || rc=$?
  printf 'exit=%s\n' "$rc" >> "$log"
  python3 -I "$proof/probe.py" verify "$kind" "$log" "$name"
}

# Continue through the matrix to preserve independent results; any failed check
# fails the job wrapper. Expected reds still carry raw Go exit 1 in their logs.
failed=0
run_case slot-leak 1 0 25s -overlay "$run/slot-leak.json" || failed=1
run_case half-ceiling 1 0 25s -overlay "$run/half-ceiling.json" || failed=1
run_case normal 20 0 5m || failed=1
run_case race 10 1 5m -race || failed=1
exit "$failed"
