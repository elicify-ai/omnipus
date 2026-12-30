#!/usr/bin/env bash
set -euo pipefail
mode=${1:?stage, build or build-F}
root=${2:?stage root}
work=${3:?new build directory}
N=be88fd59c1f7d34cda6e719882257cc395fac918
prior=$root/.proof-return
mapfile -t scope < "$prior/scope.txt"
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 NODE_OPTIONS=--max-old-space-size=4096

step() {
 local name=$1 rc=0; shift
 "$@" > "$work/logs/$name.log" 2>&1 || rc=$?
 printf 'RETURN_SETUP %s exit=%d\n' "$name" "$rc"
 if ((rc != 0)); then tail -30 "$work/logs/$name.log"; fi
 return "$rc"
}

stage() (
 local dst=$work/N expected actual tree
 mkdir "$dst"
 (cd "$root" && tar --exclude=pkg/gateway/spa -cf - -- "${scope[@]}") | tar -xf - -C "$dst"
 cd "$dst"
 g() { git -c core.filemode=true -c core.autocrlf=false "$@"; }
 g init -q --object-format=sha1
 g add -Af -- "${scope[@]}"
 gzip -dc "$prior/$N.patch.gz" | g apply --index --whitespace=nowarn -
 expected=$(awk -v sha="$N" '$1==sha{print $2}' "$prior/scope.sha256")
 tree=$(g write-tree)
 actual=$(g ls-tree -r "$tree" -- "${scope[@]}" | sha256sum | cut -d ' ' -f1)
 [[ $expected =~ ^[0-9a-f]{64}$ && $actual == "$expected" ]] || { printf 'STOP: exact N scope mismatch %s\n' "$actual"; exit 78; }
 printf 'RETURN_SOURCE commit=%s scope_sha256=%s\n' "$N" "$actual"
)

if [[ $mode == stage ]]; then stage; exit; fi
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required for builds\n'; exit 78; }
export GOTMPDIR="$work/gotmp" TMPDIR="$work/tmp" GOCACHE="$work/gocache"

check_floor() {
 local available
 available=$(df -k --output=avail "$work" | tail -n 1)
 printf 'RETURN_DISK available_kib=%d\n' "$available"
 ((available >= 7*1024*1024)) || { printf 'STOP: under 7 GiB free before build\n'; return 78; }
}

if [[ $mode == build-F ]]; then
 check_floor
 cd "$work/N"
 # Only the one flag line may differ from N in production files. Keep the
 # original and generated diagnostic variant in receipts; no source is deleted.
 python3 -I - "$work" <<'PY'
from pathlib import Path
import sys
work = Path(sys.argv[1])
file = Path('pkg/tools/browser/exec_resolver.go')
old = file.read_bytes()
flag = b'\t\t"--disable-audio-output",\n'
if old.count(flag) != 1:
    raise SystemExit('STOP: expected exactly one original Chrome flag')
with (work / 'exec-resolver-N.go.receipt').open('xb') as receipt:
    receipt.write(old)
file.write_bytes(old.replace(flag, b'', 1))
PY
 [[ $(git diff --name-only -- pkg cmd src) == pkg/tools/browser/exec_resolver.go ]]
 [[ $(git diff --numstat -- pkg) == $'0\t1\tpkg/tools/browser/exec_resolver.go' ]]
 git diff -- pkg/tools/browser/exec_resolver.go
 step go-F go build -tags goolm,stdjson -o "$work/F.omnipus" ./cmd/omnipus/
 [[ -x $work/F.omnipus ]]
 sha256sum "$work/F.omnipus"
 exit
fi
[[ $mode == build ]] || exit 78
mkdir "$work/gotmp" "$work/tmp" "$work/logs" "$GOCACHE"
check_floor
stage
if ! command -v ffmpeg >/dev/null; then
 step apt-update sudo apt-get update
 step ffmpeg-install sudo apt-get install -y --no-remove ffmpeg
fi
if [[ $(node -p 'process.versions.node.split(".")[0]') != 24 ]]; then
 step node24 npm exec --yes --package=node@24 -- node -p 'process.execPath'
 node24=$(tail -n 1 "$work/logs/node24.log")
 [[ $node24 == /* && -x $node24 ]]
 export PATH="${node24%/*}:$PATH"
fi
node --version
go version
printf '%s\n' "$PATH" > "$work/node-path"
cd "$work/N"
step npm-N npm ci --no-audit --no-fund
check_floor
step spa-N npm run build
[[ ! -e pkg/gateway/spa ]]
mkdir pkg/gateway/spa
cp -al dist/spa/. pkg/gateway/spa/
[[ -n $(ls -A pkg/gateway/spa/assets) ]]
step go-N go build -tags goolm,stdjson -o "$work/N.omnipus" ./cmd/omnipus/
[[ -x $work/N.omnipus ]]
step playwright-install bash scripts/ci-retry-once.sh npx --no-install playwright install chromium
node -e "const c=require('playwright').chromium; const fs=require('node:fs'); const b=c.executablePath(); if(!fs.existsSync(b))process.exit(1); require('node:child_process').execFileSync(b,['--version'],{stdio:'inherit'})"
sha256sum "$work/N.omnipus"
printf 'RETURN_BUILD_COMPLETE\n'
