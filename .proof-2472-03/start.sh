#!/usr/bin/env bash
set -euo pipefail
kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
usage() { printf 'Usage: start.sh cache PIN | cache-smoke PIN\n' >&2; exit 64; }
inner=0
if [[ ${1:-} == _hosted ]]; then inner=1; shift; fi
[[ $# == 2 ]] || usage
mode=$1; pin=$2; rate=1
[[ ( $mode == cache || $mode == cache-smoke ) && $pin =~ ^[0-9a-f]{40}$ ]] || usage
if [[ $mode == cache-smoke ]]; then
  [[ $inner == 0 && ${HEAVY_SLOT:-} == remote ]] || { printf 'Smoke requires a build runner\n' >&2; exit 75; }
  disk=/cache
  scratch=/cache/teamc-openspeed
  mkdir -p "$scratch"
else
  [[ ${GITHUB_ACTIONS:-} == true ]] || { printf 'Use heavy --github on the released upload branch\n' >&2; exit 75; }
  if [[ $inner == 0 ]]; then
    exec timeout --kill-after=20s 2310s bash "$kit/start.sh" _hosted "$mode" "$pin"
  fi
  printf 'PROOF_2472_UPLOAD %s\n' "$(git rev-parse HEAD)"
  disk=${RUNNER_TEMP:?}
  scratch=$disk
fi
mapfile -t capacity < <(df --output=avail -B1 "$disk")
read -r free <<< "${capacity[1]:-0}"
needed=15
# Runner C had roughly 18 GiB before the prior single-pin compile and
# 14.2 GiB after it. Use 12 GiB for the short smoke only; hosted stays at 15.
if [[ $mode == cache-smoke ]]; then needed=12; fi
if [[ ! $free =~ ^[0-9]+$ ]] || (( free < needed*1024*1024*1024 )); then
  printf 'PROOF_2472_DISK_REFUSED %s free=%s bytes; need %s GiB before build\n' "$(hostname)" "$free" "$needed" >&2
  exit 92
fi
work=$(mktemp -d "$scratch/quiet2472-v3.XXXXXXXX")
export PROOF_2472_BEGIN_EPOCH=$(date +%s)
printf 'PROOF_2472_JOB %s %s %s %s\n' "$mode" "$rate" "$(hostname)" "$pin"
sha256sum "$kit"/*.sh "$kit"/*.py "$kit"/*.cjs "$kit"/*.go.txt
mkdir "$work/tmp" "$work/go-tmp"
export TMPDIR="$work/tmp" GOTMPDIR="$work/go-tmp" CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5
if [[ $mode == cache-smoke ]]; then
  export PROOF_CHROME=${PROOF_CHROME:-"$HOME/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome"}
  if [[ ! -x $PROOF_CHROME ]]; then export PROOF_CHROME=/usr/bin/google-chrome; fi
else
  export PROOF_CHROME=${PROOF_CHROME:-/usr/bin/google-chrome}
fi
[[ -x $PROOF_CHROME ]] || { printf 'Headed Chromium not provisioned: %s\n' "$PROOF_CHROME" >&2; exit 75; }
command -v Xvfb
Xvfb -screen 0 1440x1000x24 -nolisten tcp -noreset -displayfd 3 3>"$work/display" >"$work/xvfb.log" 2>&1 &
xvfb=$!
trap 'kill "$xvfb" 2>/dev/null || true' EXIT
for _ in {1..100}; do test -s "$work/display" && break; kill -0 "$xvfb"; sleep .1; done
read -r display < "$work/display"
export DISPLAY=":$display"

build_one() (
  local pin=$1 build="$work/$1"
  mkdir -p "$build/src"
  printf 'PROOF_2472_BUILD %s %s %s\n' "$pin" "$mode" "$(hostname)"
  git init -q "$build/repo"
  GIT_TERMINAL_PROMPT=0 git -C "$build/repo" -c credential.helper= fetch -q --depth 1 https://github.com/elicify-ai/omnipus.git "$pin"
  [[ $(git -C "$build/repo" rev-parse FETCH_HEAD) == "$pin" ]]
  git -C "$build/repo" archive "$pin" -- . ':(exclude)docs/internal' | tar -xf - -C "$build/src"
  [[ ! -e "$build/src/docs/internal" ]]
  cd "$build/src" || exit 66
  node --version; go version; df -h "$work"
  printf 'PROOF_2472_STAGE %s install\n' "$pin"
  npm ci --no-audit --no-fund > "$build/npm.log" 2>&1 || { tail -n 50 "$build/npm.log"; exit 1; }
  printf 'PROOF_2472_STAGE %s spa\n' "$pin"
  NODE_OPTIONS=--max-old-space-size=4096 npm run build > "$build/spa.log" 2>&1 || { tail -n 50 "$build/spa.log"; exit 1; }
  mkdir -p pkg/gateway/spa
  cp -a dist/spa/. pkg/gateway/spa/
  python3 -I "$kit/http-overlay.py" "$build/src" "$build" "$kit"
  printf 'PROOF_2472_STAGE %s go-build\n' "$pin"
  go build -overlay "$build/overlay.json" -p 2 -tags goolm,stdjson -o "$build/omnipus" ./cmd/omnipus
  printf 'PROOF_2472_STAGE %s fixture-compile\n' "$pin"
  test ! -e pkg/session/zz_quiet2472_fixture_test.go
  cp "$kit/fixture.go.txt" pkg/session/zz_quiet2472_fixture_test.go
  go test -c -p 1 -tags goolm,stdjson -o "$build/fixture" ./pkg/session
  printf 'PROOF_2472_COMPILED %s\n' "$pin"
)
build_one "$pin"
if [[ $mode == cache-smoke ]]; then
  df -h /cache
  mapfile -t remaining < <(df --output=avail -B1 "$disk")
  read -r keep <<< "${remaining[1]:-0}"
  if [[ ! $keep =~ ^[0-9]+$ ]] || (( keep < 7*1024*1024*1024 )); then
    printf 'PROOF_2472_DISK_REFUSED before fixture, free=%s bytes; need 7 GiB\n' "$keep" >&2
    exit 92
  fi
fi
env -u GOTMPDIR node "$kit/quiet.cjs" "$work" "$mode" "$rate" "$pin"
