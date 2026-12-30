#!/usr/bin/env bash
set -euo pipefail
mode=${1:?hosted or smoke}
root=${2:?absolute stage}
work=${3:?new build directory}
N=${4:?exact N commit}
R=dbec1bfaf00899cda2df5d41e3399e7003d2d88f
kit=$root/.proof-return
mapfile -t scope < "$kit/scope.txt"
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 NODE_OPTIONS=--max-old-space-size=4096
mkdir "$work/gotmp" "$work/tmp" "$work/logs"
export GOTMPDIR="$work/gotmp" TMPDIR="$work/tmp"
if [[ $mode == hosted ]]; then export GOCACHE="$work/gocache"; mkdir "$GOCACHE"; fi

step() {
 local name=$1 rc=0; shift
 "$@" > "$work/logs/$name.log" 2>&1 || rc=$?
 printf 'RETURN_SETUP %s exit=%d\n' "$name" "$rc"
 # Build diagnostics are from an uncredentialed source checkout, never app/model logs.
 if ((rc != 0)); then tail -30 "$work/logs/$name.log"; fi
 return "$rc"
}
check_floor() {
 local available
 available=$(df -k --output=avail "$work" | tail -n 1)
 printf 'RETURN_DISK available_kib=%d\n' "$available"
 ((available >= 7*1024*1024)) || { printf 'STOP: under 7 GiB free before build\n'; return 78; }
}
check_floor
stage() (
 local version=$1 sha=$2 expected tree actual
 local dst=$work/$version
 mkdir "$dst"
 (cd "$root" && tar --exclude=pkg/gateway/spa -cf - -- "${scope[@]}") | tar -xf - -C "$dst"
 cd "$dst"
 g() { git -c core.filemode=true -c core.autocrlf=false "$@"; }
 g init -q --object-format=sha1
 g add -Af -- "${scope[@]}"
 if [[ $version == N ]]; then gzip -dc "$kit/$sha.patch.gz" | g apply --index --whitespace=nowarn -; fi
 expected=$(awk -v sha="$sha" '$1==sha{print $2}' "$kit/scope.sha256")
 tree=$(g write-tree)
 actual=$(g ls-tree -r "$tree" -- "${scope[@]}" | sha256sum | cut -d ' ' -f1)
 [[ $expected =~ ^[0-9a-f]{64}$ && $actual == "$expected" ]] || { printf 'STOP: scope mismatch %s %s\n' "$sha" "$actual"; exit 78; }
 printf 'RETURN_SOURCE version=%s commit=%s scope_sha256=%s\n' "$version" "$sha" "$actual"
)
stage R "$R"
stage N "$N"
if ! command -v ffmpeg >/dev/null; then
 if [[ $mode != hosted ]]; then printf 'RETURN_TOOL ffmpeg absent on smoke runner; this generated-video path uses Chrome\n';
 else
  step apt-update sudo apt-get update
  step ffmpeg-install sudo apt-get install -y --no-remove ffmpeg
 fi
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
# Copy the installed dependency tree by hard link only if both manifests match.
# Each tree has its own build info, generated dirs, SPA and gateway executable.
if cmp -s "$work/R/package-lock.json" "$work/N/package-lock.json" && cmp -s "$work/R/package.json" "$work/N/package.json"; then
 (cd "$work/N" && step npm-N npm ci --no-audit --no-fund)
 cp -al "$work/N/node_modules" "$work/R/node_modules"
 printf 'RETURN_NPM identical lock and manifest; one install, separate directory trees\n'
else
 for v in R N; do (cd "$work/$v" && step "npm-$v" npm ci --no-audit --no-fund); done
fi
for v in R N; do
 check_floor
 (
  cd "$work/$v"
  step "spa-$v" npm run build
  [[ ! -e pkg/gateway/spa ]]
  mkdir pkg/gateway/spa
  cp -al dist/spa/. pkg/gateway/spa/
  [[ -n $(ls -A pkg/gateway/spa/assets) ]]
  step "go-$v" go build -tags goolm,stdjson -o "$work/$v.omnipus" ./cmd/omnipus/
  [[ -x $work/$v.omnipus ]]
 )
done
(cd "$work/N" && step playwright-install bash scripts/ci-retry-once.sh npx --no-install playwright install chromium)
(cd "$work/N" && node -e "const c=require('playwright').chromium; console.log('RETURN_VIEWER_EXECUTABLE '+c.executablePath()); const fs=require('node:fs'); if(!fs.existsSync(c.executablePath()))process.exit(1)")
sha256sum "$work/R.omnipus" "$work/N.omnipus"
printf 'RETURN_BUILD_COMPLETE\n'
