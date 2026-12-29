#!/usr/bin/env bash
set -euo pipefail
mode=${1:?preflight or hosted}
root=${2:?staging root}
work=${3:?new build work directory}
kit=$root/.proof-timing-b-01
paths=(pkg cmd contracts packages tests/browserpages tests/officepreview tests/l1_red tests/helpers tests/testutil go.mod go.sum)
case "$mode" in
 preflight) [[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]] || { printf 'STOP: a remote build slot with ALONE=1 is required\n'; exit 78; } ;;
 hosted) [[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || exit 78 ;;
 *) exit 2;;
esac
mkdir -p "$work/gotmp" "$work/tmp"
export GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 GOTMPDIR="$work/gotmp" TMPDIR="$work/tmp"
(cd "$kit" && sha256sum --check inputs-timing-b-02.sha256)
if [[ $mode == hosted ]]; then export GOCACHE="$work/gocache"; mkdir "$GOCACHE"; fi
free() {
  df -h "$work"
  local n
  n=$(df -k --output=avail "$work" | tail -n 1)
  (( n >= 7*1024*1024 )) || { printf 'STOP: less than 7 GiB free\n'; exit 78; }
}
free
(cd "$root" && tar --exclude=pkg/gateway/spa -cf "$work/transport.tar" -- "${paths[@]}")
# Verify the complete scoped tree including modes before applying and after
# applying the exact local-only source delta. Release is transport only.
mkdir "$work/source-check"
(
  cd "$work/source-check"
  tar -xf "$work/transport.tar"
  g() { git -c core.filemode=true -c core.autocrlf=false "$@"; }
  check_scope() {
    local tree actual expected
    tree=$(g write-tree)
    g ls-tree -r "$tree" -- "${paths[@]}" > "$work/observed-tree.txt"
    actual=$(sha256sum "$work/observed-tree.txt")
    read -r expected _ < "$2"
    if [[ ${actual%% *} != "$expected" ]]; then
      diff -u "$3" "$work/observed-tree.txt" | head -n 40 || true
      printf 'STOP: source mismatch %s %s\n' "$1" "$actual"
      exit 78
    fi
    printf 'CAUSE_SOURCE %s %s\n' "$1" "$expected"
  }
  g init -q --object-format=sha1
  g add -Af -- "${paths[@]}"
  check_scope 0f08c1b993f142c83073a7b780cd2bd06260c8eb "$kit/transport-scoped-tree.sha256" "$kit/transport-scoped-tree.txt"
  g apply --index --whitespace=nowarn "$kit/base-78a.patch"
  check_scope 78a2337fb74a9ffa2aa66466a5a678d6b72448ad "$kit/base-scoped-tree.sha256" "$kit/base-scoped-tree.txt"
  tar -cf "$work/input.tar" -- "${paths[@]}"
)
arms=("$@")
if (( ${#arms[@]} > 3 )); then arms=("${arms[@]:3}"); else arms=(base grace300 pending); fi
for arm in "${arms[@]}"; do
  free
  mkdir "$work/$arm"
  (
    cd "$work/$arm"
    tar -xf "$work/input.tar"
    sha256sum --check "$kit/base-core.sha256"
    python3 -I "$kit/prepare-timing.py" "$kit" "$PWD" "$arm"
    node --check pkg/tools/browser/captureext/embedded/encoder.js
    if [[ $arm != grace300 ]]; then
      python3 -I -c 'import json,sys; p=json.load(open(sys.argv[1])); assert p["permissions"]==["tabCapture","tabs","debugger"]' pkg/tools/browser/captureext/embedded/manifest.json
    fi
    gofmt -w pkg/tools/browser/stall_*_linux_test.go
    sha256sum pkg/tools/browser/captureext/embedded/{encoder.js,manifest.json} pkg/tools/browser/stall_*_linux_test.go
    go test -c -p 1 -tags goolm,stdjson -o "$work/$arm.test" ./pkg/tools/browser
  )
  [[ -x $work/$arm.test ]]
  printf 'TIMING_BUILD arm=%s exit=0\n' "$arm"
done
if [[ $mode == preflight && -x $work/base.test ]]; then (cd "$work/base/pkg/tools/browser" && "$work/base.test" -test.v -test.run '^TestTimingHeldResponseInstrument$' -test.timeout=15s); fi
