#!/usr/bin/env bash
# Hosted-Linux entry for the two open UAT-15 agent fault probes.
# Runs at the top of the checkout that contains this folder; work area below RUNNER_TEMP.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
root=$(pwd -P)
[[ -f $root/go.mod && -f $root/tests/e2e/uat-browser-panel.spec.ts ]] || {
  printf 'STOP: run from the repository root that contains this folder (root=%s)\n' "$root" >&2
  exit 78
}
[[ ${GITHUB_ACTIONS:-} == true && -d ${RUNNER_TEMP:-/none} ]] || {
  printf 'STOP: this job expects the GitHub-hosted Linux runner with RUNNER_TEMP set\n' >&2
  exit 78
}
umask 077
run=$(mktemp -d "$RUNNER_TEMP/old-uat-gh.XXXXXXXX")
mkdir -p "$run/src" "$run/tmp" "$run/go-tmp" "$run/go-cache" "$run/gopath"
printf 'RUN=%s\n' "$run"
printf 'HOST name=%s image=%s os=%s arch=%s cpus=%s load=%s\n' \
  "$(hostname)" "${ImageOS:-OPEN}" "${RUNNER_OS:-Linux}" "${RUNNER_ARCH:-$(uname -m)}" "$(nproc)" "$(< /proc/loadavg)"
df -h "$RUNNER_TEMP"
printf 'job folder hashes:\n'
sha256sum "$here/audit-faults.py" "$here/batch-uat15a-02.txt" "$here/manifest.sha256" "$here/run-hosted.sh" "$here/start.sh"
printf 'expected audit-faults.py: d1edcb0100af75cf31cc5ddb4a301e9271f1f9aac0dd514854c3278b2dd5f1e5\n'
printf 'expected batch:            5ef333fdd836c0e4817a58159548b1d68c172a6ff238020fa762861373040848\n'
printf 'copying source to work area\n'
tar -cf - --exclude=./.git --exclude=./node_modules --exclude=./dist \
  --exclude=./test-results --exclude=./playwright-report --exclude=./pkg/gateway/spa \
  --exclude=./.proof --exclude=./.proof-uat15a-02 \
  --exclude=./pkg/tools/browser/s6_message_helper_test.go . | tar -xf - -C "$run/src"
cd "$run/src"
printf 'source hashes:\n'
sha256sum --strict -c "$here/manifest.sha256"
[[ ! -e pkg/tools/browser/s6_message_helper_test.go ]] || { printf 'STOP: excluded file reached work area\n' >&2; exit 78; }
[[ ! -e pkg/gateway/spa ]] || { printf 'STOP: pkg/gateway/spa must be absent before build\n' >&2; exit 78; }
export TMPDIR="$run/tmp" GOTMPDIR="$run/go-tmp" GOCACHE="$run/go-cache" GOPATH="$run/gopath"
export GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 NO_COLOR=1
export NODE_OPTIONS="${NODE_OPTIONS:---max-old-space-size=4096}"
printf 'node=%s\n' "$(node --version)"
printf 'go=%s\n' "$(go version)"
printf 'command: npm ci --prefer-offline --no-audit --fund=false\n'
npm ci --prefer-offline --no-audit --fund=false
printf 'command: ./node_modules/.bin/vite build --outDir %s/spa-build\n' "$run"
./node_modules/.bin/vite build --outDir "$run/spa-build"
mkdir -p pkg/gateway/spa
cp -a "$run/spa-build/." pkg/gateway/spa/
[[ -s pkg/gateway/spa/index.html && -d pkg/gateway/spa/assets ]]
printf 'command: go build -p 1 -tags goolm,stdjson -o %s/omnipus ./cmd/omnipus\n' "$run"
go build -p 1 -tags goolm,stdjson -o "$run/omnipus" ./cmd/omnipus
chmod +x "$run/omnipus"
printf 'binary sha256 and build info:\n'
sha256sum "$run/omnipus"
go version -m "$run/omnipus" | sed -n 1,20p
stat -c 'binary_mtime=%y binary_size=%s' "$run/omnipus"
chrome=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium || command -v chromium-browser || true)
[[ -n $chrome && -x $chrome ]] || { printf 'STOP: no Chrome on PATH\n' >&2; exit 78; }
export OLD_PANEL_CAPTURE_CHROME="$chrome"
export OLD_PANEL_VIEWER_CHROME="$chrome"
export OMNIPUS_BROWSER_E2E=1
"$chrome" --version
export OMNIPUS_BINARY="$run/omnipus"
bash "$here/run-hosted.sh" "$run/src" "$run" "$here" "$here/batch-uat15a-02.txt" "$run/omnipus"
printf 'HOSTED_DONE\n'
df -h "$RUNNER_TEMP"
