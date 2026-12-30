#!/usr/bin/env bash
set -euo pipefail
pin=315385c2ad6334eb094c2b81b4abfd51cf2682f4
kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
mode=${1:-1}
case "$mode" in 1|4|dry) shift "$#";; _run) shift; mode=$1; inner=1;; *) printf 'Use 1, 4, or dry\n' >&2; exit 64;; esac
if [[ ${inner:-0} == 0 ]]; then exec timeout --kill-after=20s 39m bash "$kit/start.sh" _run "$mode"; fi
export PROOF_2472_BEGIN_EPOCH=$(date +%s)
if [[ $mode == dry ]]; then
  [[ ${HEAVY_SLOT:-} == remote ]] || { printf 'Dry run requires a build runner\n' >&2; exit 75; }
  disk=/cache
  mkdir -p /cache/teamc-openspeed
  scratch=/cache/teamc-openspeed
else
  [[ ${GITHUB_ACTIONS:-} == true ]] || { printf 'Start the full matrix with heavy --github on the released branch\n' >&2; exit 75; }
  printf 'PROOF_2472_UPLOAD %s\n' "$(git rev-parse HEAD)"
  disk=${RUNNER_TEMP:?}
  scratch=$disk
fi
mapfile -t capacity < <(df --output=avail -B1 "$disk")
read -r free <<< "${capacity[1]:-0}"
if [[ ! $free =~ ^[0-9]+$ ]] || (( free < 15*1024*1024*1024 )); then
  printf 'PROOF_2472_DISK_REFUSED %s free=%s bytes; need 15 GiB before build\n' "$(hostname)" "$free" >&2
  exit 92
fi
work=$(mktemp -d "$scratch/quiet2472.XXXXXXXX")
mkdir "$work/src" "$work/tmp" "$work/go-tmp" "$work/home"
export TMPDIR="$work/tmp" GOTMPDIR="$work/go-tmp" CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5
printf 'PROOF_2472_BUILD %s %s %s\n' "$pin" "$mode" "$(hostname)"
sha256sum "$kit"/*.sh "$kit"/*.py "$kit"/*.cjs "$kit"/*.go.txt
if true; then
  git init -q "$work/repo"
  GIT_TERMINAL_PROMPT=0 git -C "$work/repo" -c credential.helper= fetch -q --depth 1 https://github.com/elicify-ai/omnipus.git "$pin"
  [[ $(git -C "$work/repo" rev-parse FETCH_HEAD) == "$pin" ]]
  git -C "$work/repo" archive "$pin" -- . ':(exclude)docs/internal' | tar -xf - -C "$work/src"
else
  git archive "$pin" -- . ':(exclude)docs/internal' | tar -xf - -C "$work/src"
fi
[[ ! -e "$work/src/docs/internal" ]]
cd "$work/src" || exit 66
node --version; go version; df -h "$work"
npm ci --no-audit --no-fund > "$work/npm.log" 2>&1 || { tail -n 50 "$work/npm.log"; exit 1; }
npm run build > "$work/spa.log" 2>&1 || { tail -n 50 "$work/spa.log"; exit 1; }
mkdir -p pkg/gateway/spa
cp -a dist/spa/. pkg/gateway/spa/
python3 -I "$kit/http-overlay.py" "$work/src" "$work" "$kit"
go build -overlay "$work/overlay.json" -p 2 -tags goolm,stdjson -o "$work/omnipus" ./cmd/omnipus
cp --no-clobber "$kit/fixture.go.txt" pkg/session/zz_quiet2472_fixture_test.go
go test -c -p 1 -tags goolm,stdjson -o "$work/fixture" ./pkg/session
printf 'PROOF_2472_COMPILED %s\n' "$pin"
if [[ $mode == dry ]]; then
  export PROOF_CHROME=${PROOF_CHROME:-"$HOME/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome"}
  if [[ ! -x $PROOF_CHROME ]]; then export PROOF_CHROME=/usr/bin/google-chrome; fi
else
  export PROOF_CHROME=${PROOF_CHROME:-/usr/bin/google-chrome}
fi
[[ -x $PROOF_CHROME ]] || { printf 'Headed Chromium not provisioned: %s\n' "$PROOF_CHROME" >&2; exit 75; }
command -v Xvfb
# Own display and fresh browser profiles. The browser/test processes are serial.
Xvfb -screen 0 1440x1000x24 -nolisten tcp -noreset -displayfd 3 3>"$work/display" >"$work/xvfb.log" 2>&1 &
xvfb=$!
trap 'kill "$xvfb" 2>/dev/null || true' EXIT
for _ in {1..100}; do test -s "$work/display" && break; kill -0 "$xvfb"; sleep .1; done
read -r display < "$work/display"
export DISPLAY=":$display"
env -u GOTMPDIR node "$kit/quiet.cjs" "$work" "$mode"
