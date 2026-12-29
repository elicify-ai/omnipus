#!/usr/bin/env bash
# Run only on an approved GitHub-hosted Linux snapshot of the exact R source.
set -euo pipefail
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd -P)
kit=$root/.proof-stall-01
out=$root/.proof-stall-output-02
[[ ! -e $root/docs/internal ]] || { printf 'STOP: private internal docs were included in the snapshot\n'; exit 78; }
[[ ! -e $out ]] || { printf 'STOP: use a new output folder\n'; exit 78; }
mkdir "$out"
exec > >(tee "$out/run.log") 2>&1
trap 'rc=$?; printf "STALL_JOB_EXIT %d\n" "$rc"' EXIT
(cd "$kit" && sha256sum --check inputs-3.sha256)
work=$(mktemp -d "${RUNNER_TEMP:?}/live-stall.XXXXXXXX")
paths=(pkg cmd contracts internal packages go.mod go.sum)
inputs=(pkg cmd contracts packages tests/browserpages tests/officepreview tests/l1_red tests/helpers tests/testutil go.mod go.sum)
[[ ! -d $root/internal ]] || inputs+=(internal)
R=0f08c1b993f142c83073a7b780cd2bd06260c8eb
A=629853241228f5dc2ee0e55cd0261bdb19601438
g() { git -c core.autocrlf=false -c core.filemode=true "$@"; }
free() {
  local available blocks reserve
  available=$(df --output=avail -k "$work")
  blocks=${available##*$'\n'}
  reserve=$((7 * 1024 * 1024))
  printf 'FREE_KIB %s floor_kib=%d\n' "$blocks" "$reserve"
  (( blocks >= reserve )) || { printf 'STOP: less than 7 GiB free\n'; exit 78; }
}
content() { g ls-tree -r "$(g write-tree)" -- "${paths[@]}" | sha256sum | cut -d ' ' -f1; }
check() {
  local expected actual
  expected=$(awk -v v="$1" '$1==v{print $2}' "$kit/trees.txt")
  actual=$(content)
  [[ -n $expected && $actual == "$expected" ]] || { printf 'STOP: bad source %s %s\n' "$1" "$actual"; exit 78; }
  printf 'SOURCE %s %s\n' "$1" "$actual"
}
freeze() (
  cd "$root" || exit 78
  tar --exclude=./pkg/gateway/spa --exclude=pkg/gateway/spa -cf "$work/input.tar" -- "${inputs[@]}"
)
prepare() (
  local version=$1 sha=$2
  mkdir "$work/$version"
  cd "$work/$version" || exit 78
  tar -xf "$work/input.tar"
  g init -q
  g add -Af -- "${inputs[@]}"
  check "$R"
  if [[ $version == A ]]; then
    g apply --index --whitespace=nowarn "$kit/candidate.patch"
    check "$sha"
  fi
  python3 -I "$kit/prepare.py" "$kit" "$PWD" "$version"
  gofmt -w pkg/tools/browser/stall_*_linux_test.go
  sha256sum pkg/tools/browser/stall_*_linux_test.go
)
free
freeze
prepare R "$R"
prepare A "$A"
export GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 OMNIPUS_BROWSER_E2E=1
OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
export OMNIPUS_BROWSER_TEST_CHROME
"$OMNIPUS_BROWSER_TEST_CHROME" --version
go version
mkdir "$work/gocache" "$work/gotmp" "$work/tmp"
export GOCACHE=$work/gocache GOTMPDIR=$work/gotmp TMPDIR=$work/tmp
for v in R A; do
  free
  code=0
  (cd "$work/$v" && go test -c -p 1 -tags goolm,stdjson -o "$work/$v.test" ./pkg/tools/browser) > "$out/build-$v.log" 2>&1 || code=$?
  printf 'STALL_BUILD version=%s exit=%d\n' "$v" "$code"
  if (( code != 0 )); then exit "$code"; fi
  [[ -x $work/$v.test ]]
done
one() (
  local v=$1 pair=$2 rc=0 prefix=$out/pair-$2-$1
  cd "$work/$v/pkg/tools/browser" || exit 78
  printf 'STALL_BLOCK_START version=%s block=%s\n' "$v" "$pair"
  env -u GOTMPDIR STALL_VERSION="$v" STALL_BLOCK="$pair" STALL_COUNT=10 \
    "$work/$v.test" -test.v -test.timeout=0 -test.run '^TestLiveViewChromeNewTabStallDiagnostic$' > "$prefix.log" 2>&1 || rc=$?
  printf '%d\n' "$rc" > "$prefix.exit"
  # Return complete per-repeat data even where the hosting client returns logs only.
  grep -E '^STALL_(BEGIN|ROW|RELAY) |^--- (PASS|FAIL|SKIP):' "$prefix.log" || true
  printf 'STALL_BLOCK_END version=%s block=%s exit=%d\n' "$v" "$pair" "$rc"
)
# Soft campaign budget, not an external kill: leave completed evidence intact.
# Once a pair starts, give both versions identical access to the machine.
ends=$((SECONDS + 40*60))
for ((i=1; ; i++)); do
  if (( SECONDS >= ends )); then break; fi
  free
  printf 'MACHINE_LOAD '; uptime
  if (( i % 2 )); then one R "$i"; one A "$i"; else one A "$i"; one R "$i"; fi
  if (( i > 1 )); then
    python3 -I "$kit/score.py" "$out" interim > "$out/progress-$i.json"
    printf 'STALL_INTERIM '; python3 -I -m json.tool --compact "$out/progress-$i.json"
  fi
done
rc=0
python3 -I "$kit/score.py" "$out" final > "$out/result.json" || rc=$?
printf 'STALL_RESULT '; python3 -I -m json.tool --compact "$out/result.json"
exit "$rc"
