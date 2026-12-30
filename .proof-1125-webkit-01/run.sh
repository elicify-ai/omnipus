#!/usr/bin/env bash
set -Eeuo pipefail

kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
pin=dbec1bfaf00899cda2df5d41e3399e7003d2d88f
versions=(1.61.1 1.66.1)
spec=tests/e2e/preview-isolation-webserve.spec.ts
sha256sum "$kit/run.sh" "$kit/report.py" "$kit/shared-provider.cjs" "$kit/pinned.sha256" "$kit/source-paths.nul"

fail() { printf 'UNMEASURED %s\n' "$*" >&2; exit 2; }
step() {
  local name=$1 rc=0
  shift
  printf 'STEP %s begin\n' "$name"
  "$@" >"$out/$name.log" 2>&1 || rc=$?
  printf 'STEP %s exit=%d log=%s\n' "$name" "$rc" "$out/$name.log"
  if ((rc)); then
    python3 -I -c 'from collections import deque; import sys; print("".join(deque((s for s in open(sys.argv[1], errors="replace") if any(k in s.lower() for k in ("error", "fail", "cannot", "missing", "sudo", "permission", "requires", "unavailable"))), maxlen=15)))' "$out/$name.log"
    exit "$rc"
  fi
}

mode=${1:-}
reuse_build=
# This guard is before npm, build, apt, and creation of any working directories.
if [[ $mode == smoke ]]; then
  [[ ${HEAVY_SLOT:-} == remote && -d /cache && -w /cache ]] \
    || fail 'smoke requires a Fly build runner with a writable /cache; refusing pod or GitHub fallback'
  [[ $# -le 2 ]] || fail 'usage: run.sh smoke [prior smoke work directory on this runner]'
  if [[ $# == 2 ]]; then
    [[ $2 =~ ^/cache/1125-webkit-smoke\.[[:alnum:]]+$ && -O $2 && ! -L $2 ]] || fail 'invalid prior smoke directory'
    reuse_build=$2/build
  fi
  if [[ $(node -p 'process.versions.node.split(".")[0]') != 24 ]]; then
    export npm_config_cache=/cache/npm-1125-node
    export TMPDIR=/cache
    exec npm exec --yes --package=node@24 -- bash "$kit/run.sh" "$@"
  fi
  # Smoke setup may install system packages only when the build runner allows it.
  src=$PWD
  root=$(mktemp -d /cache/1125-webkit-smoke.XXXXXXXX)
  build=$root/build
  out=$root/run
  first=1 last=2
elif [[ $mode == build || $mode == part ]]; then
  [[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux ]] || fail 'build/part mode is for the hosted Linux workflow'
  [[ $# == 4 || ( $mode == part && $# == 5 ) ]] || fail 'usage: run.sh build SOURCE SCRATCH BUILD | part SOURCE SCRATCH BUILD PART'
  src=$2 root=$3 build=$4
  if [[ $mode == part ]]; then
    [[ ${5:-} =~ ^([1-9]|10)$ ]] || fail 'part must be 1 through 10'
    part=$5
    first=$(( (part-1)*4+1 )) last=$(( part*4 ))
  fi
  out=$root/output
  mkdir -p -- "$root"
else
  fail 'choose build, part or smoke'
fi
[[ $(node -p 'process.versions.node.split(".")[0]') == 24 ]] || fail 'Node 24 is required (same as pr.yml)'
mkdir -- "$out"
mkdir -- "$root/tmp"
export TMPDIR=$root/tmp
export npm_config_cache=$root/npm-cache
export CI=true
. /etc/os-release
go_version=prebuilt
if [[ $mode != part ]]; then go_version=$(cd "$src" && go env GOVERSION); fi
printf 'ENV os=%s arch=%s node=%s npm=%s go=%s\n' "$PRETTY_NAME" "$(uname -m)" "$(node -v)" "$(npm -v)" "$go_version"
printf 'SOURCE expected_sha=%s mode=%s scratch=%s\n' "$pin" "$mode" "$root"
if [[ -e $src/.git ]]; then
  [[ $(git -C "$src" rev-parse HEAD) == "$pin" ]] || fail 'wrong source commit'
  git -C "$src" diff --exit-code HEAD -- || fail 'source checkout has tracked modifications'
fi
(cd "$src" && sha256sum --strict -c "$kit/pinned.sha256")
with_deps=(--with-deps)
if [[ $mode != build && $EUID != 0 ]] && ! sudo -n true; then
  [[ $mode == smoke ]] || fail 'version-specific Playwright system dependencies require passwordless sudo'
  printf '%s\n' 'SMOKE: no passwordless sudo; leave host packages unchanged and check whether WebKit launches with installed libraries.'
  with_deps=()
fi

# Never copy node_modules, untracked data, the other proof folders, or an SPA stub.
base=$root/base
mkdir "$base"
rsync -ar --from0 --files-from="$kit/source-paths.nul" "$src/" "$base/"
(cd "$base" && step npm-ci npm ci)

if [[ -n $reuse_build ]]; then
  mkdir "$build"
  cp -- "$reuse_build/omnipus-ci" "$reuse_build/source.sha" "$reuse_build/binary.sha256" "$build/"
  printf 'REUSE prior compiled binary from %s\n' "$reuse_build"
elif [[ $mode == build || $mode == smoke ]]; then
  mkdir "$build"
  (
    cd "$base"
    step build-spa env NODE_OPTIONS=--max-old-space-size=4096 npm run build
    [[ ! -e pkg/gateway/spa ]] || fail 'expected a fresh SPA embed directory'
    cp -R dist/spa pkg/gateway/spa
    [[ -s pkg/gateway/spa/index.html && -n $(find pkg/gateway/spa/assets -type f -print -quit) ]] || fail 'missing built SPA assets'
    step build-gateway env CGO_ENABLED=0 go build -tags goolm,stdjson -o "$build/omnipus-ci" ./cmd/omnipus/
  )
  printf '%s\n' "$pin" >"$build/source.sha"
fi
[[ "$(<"$build/source.sha")" == "$pin" ]] || fail 'binary receipt is for the wrong commit'
if [[ -n $reuse_build ]]; then (cd "$build" && sha256sum --strict -c binary.sha256); fi
if [[ $mode != part ]]; then
  # pr.yml's history-e2e-fixtures job supplies both binaries. WebKit S-8.1
  # follows session-setup -> seedTranscript -> TestChatHistoryFixtureDriver.
  (cd "$base" && step build-history-fixtures env -u GITHUB_ENV CGO_ENABLED=0 GOFLAGS=-p=1 \
    python3 -I deploy/ci-worker/chat-history-ci.py fixtures)
  cp -- "$base/build/tools/chat-history-fixture.test" "$base/build/tools/chat-history-seed" "$build/"
  (cd "$build" && sha256sum omnipus-ci chat-history-fixture.test chat-history-seed > binary.sha256)
fi
(cd "$build" && sha256sum --strict -c binary.sha256)
[[ $mode != build ]] || exit 0
export OMNIPUS_BINARY=$build/omnipus-ci
export OMNIPUS_CHAT_HISTORY_FIXTURE_BINARY=$build/chat-history-fixture.test
export OMNIPUS_CHAT_HISTORY_SEED_BINARY=$build/chat-history-seed
[[ -x $OMNIPUS_CHAT_HISTORY_FIXTURE_BINARY && -x $OMNIPUS_CHAT_HISTORY_SEED_BINARY ]] || fail 'missing executable history fixture tools'

# Keep the entire version-specific Node graphs and browser caches separate.
candidate=$root/candidate
new_npm=$root/npm-1.66.1
mkdir "$candidate" "$new_npm" "$candidate/node_modules"
rsync -ar --from0 --files-from="$kit/source-paths.nul" "$src/" "$candidate/"
step install-pw-1.66.1 npm install --prefix "$new_npm" --no-save --no-audit --no-fund @playwright/test@1.66.1
for module in "$base"/node_modules/*; do
  case ${module##*/} in @playwright|playwright|playwright-core) continue;; esac
  ln -s "$module" "$candidate/node_modules/"
done
for module in @playwright playwright playwright-core; do
  ln -s "$new_npm/node_modules/$module" "$candidate/node_modules/"
done

for version in "${versions[@]}"; do
  tree=$base
  expected=2311
  if [[ $version == 1.66.1 ]]; then tree=$candidate; expected=2413; fi
  manifest=$tree/node_modules/playwright-core/browsers.json
  cli=$tree/node_modules/@playwright/test/cli.js
  export PLAYWRIGHT_BROWSERS_PATH=$root/browsers-$version
  actual=$(node "$cli" --version)
  [[ $actual == "Version $version" ]] || fail "wrong CLI version: $actual"
  [[ $(jq -er '.browsers[] | select(.name == "webkit") | .revision' "$manifest") == "$expected" ]] || fail "wrong WebKit manifest revision for $version"
  step "install-webkit-$version" bash "$base/scripts/ci-retry-once.sh" node "$cli" install "${with_deps[@]}" webkit
  webkit=$PLAYWRIGHT_BROWSERS_PATH/webkit-$expected
  [[ -x $webkit/pw_run.sh ]] || fail "missing executable $webkit/pw_run.sh"
  # The upstream bug is in the *bundled* copy, not Ubuntu's apt copy.
  mapfile -t libs < <(find "$webkit" -type f -name 'libsoup-3.0.so.*' | sort)
  if ((${#libs[@]} == 0)); then
    # Playwright ships no own copy for this system: WebKit loads the machine's library.
    printf 'BROWSER version=%s webkit=%s bundled=none system=%s\n' "$version" "$expected" \
      "$(dpkg-query -W -f='${Package}/${Version} ' 'libsoup-3.0-0' 2>&1)"
  fi
  for lib in "${libs[@]}"; do
    soup=$(strings -a "$lib" | awk '/^libsoup\/[0-9]+\.[0-9]+\.[0-9]+$/ {print}' | sort -u)
    [[ $soup =~ ^libsoup/[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "cannot determine libsoup from $lib"
    printf 'BROWSER version=%s webkit=%s bundled=%s library=%s\n' "$version" "$expected" "$soup" "${lib#"$webkit"/}"
  done
  sha256sum "$webkit/pw_run.sh"
  step "launch-webkit-$version" node -e 'const { webkit } = require(process.argv[1]);
    (async () => { const browser = await webkit.launch(); console.log(browser.version()); await browser.close(); })()
      .catch(error => { console.error(error); process.exitCode = 1; });' "$tree/node_modules/playwright"
  read -r browser_version <"$out/launch-webkit-$version.log"
  printf 'LAUNCH version=%s webkit_runtime=%s\n' "$version" "$browser_version"
done
printf 'HOST-LIBSOUP after both apt installs\n'
dpkg-query -W -f='${binary:Package} ${Version}\n' 'libsoup-3.0-*'

# pr.yml provisions the gateway's own managed Chrome (not Playwright Chrome).
# Do it once here; share the installed bytes read-only across new shared homes.
shared=$root/shared
mkdir "$shared"
master_key=0000000000000000000000000000000000000000000000000000000000000001
unset OMNIPUS_MASTER_KEY
step managed-chrome env OMNIPUS_HOME="$shared" OMNIPUS_MASTER_KEY="$master_key" "$OMNIPUS_BINARY" browser provision
[[ -s $shared/browser/chromium/chrome.sha256 ]] || fail 'managed-Chrome manifest missing'

# Preserve the pinned global setup and real login. Only the unused shared
# gateway's provider is loopback, so no external model key/request is needed.
provider=$(jq -er '.fallback.provider' "$base/tests/e2e/e2e-model.json")
model=$(jq -er '.fallback.model' "$base/tests/e2e/e2e-model.json")
export OMNIPUS_E2E_PRIMARY_PROVIDER=$provider OMNIPUS_E2E_PRIMARY_MODEL=$model
export OPENROUTER_API_KEY_CI=1125-offline-placeholder OPENROUTER_API_KEY=1125-offline-placeholder
export MINIMAX_API_KEY_CI=1125-offline-placeholder MINIMAX_API_KEY=1125-offline-placeholder
unset OMNIPUS_BEARER_TOKEN
node "$kit/shared-provider.cjs" "$model" >"$out/provider.log" 2>&1 &
provider_pid=$!
gateway_pid=
stop() { kill "$1" 2>/dev/null || true; wait "$1" 2>/dev/null || true; }
trap 'if [[ -n "$gateway_pid" ]]; then stop "$gateway_pid"; fi; stop "$provider_pid"' EXIT
for ((i=0; i<100; ++i)); do
  [[ ! -s $out/provider.log ]] || break
  sleep 0.1
 done
read -r endpoint <"$out/provider.log" || fail 'loopback provider did not start'
[[ $endpoint =~ ^http://127\.0\.0\.1:[0-9]+/v1$ ]] || fail 'unexpected loopback provider endpoint'

run_repeat() {
  local version=$1 number=$2 tree=$base run rc=0 port code
  if [[ $version == 1.66.1 ]]; then tree=$candidate; fi
  run=$(printf '%s/r%02d-%s' "$out" "$number" "$version")
  mkdir "$run" "$run/home"
  ln -s "$shared/browser" "$run/home/browser"
  export OMNIPUS_HOME=$run/home OMNIPUS_AUTH_FILE=$run/admin.json
  export PLAYWRIGHT_BROWSERS_PATH=$root/browsers-$version
  port=$(node -e 'const s=require("node:net").createServer().listen(0, "localhost", () => { console.log(s.address().port); s.close() })')
  export OMNIPUS_URL=http://localhost:$port
  (cd "$base" && bash scripts/e2e-model.sh seed-config "$port" --route fallback) |
    jq --arg endpoint "$endpoint" '.sandbox.tool_policies={delegate:"allow"}
      | .sandbox.ssrf.allow_internal=["127.0.0.1","::1","localhost"]
      | .channels={whatsapp:{type:"whatsapp",enabled:false}}
      | .providers |= map(.api_base=$endpoint)' >"$OMNIPUS_HOME/config.json"
  OMNIPUS_MASTER_KEY=$master_key "$OMNIPUS_BINARY" start --allow-empty >"$run/gateway.log" 2>&1 &
  gateway_pid=$!
  timeout 60 bash -c 'until curl -fsS --noproxy localhost "$OMNIPUS_URL/health" >/dev/null 2>&1; do sleep 1; done' \
    || fail "shared gateway was not healthy ($run/gateway.log)"
  code=$(jq -n --arg id "$provider" --arg model "$model" --arg endpoint "$endpoint" \
    '{provider:{id:$id,auth_method:"api_key",api_key:"1125-offline-placeholder",model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' |
    curl --noproxy localhost -sS -o "$run/onboard.json" -w '%{http_code}' -H 'Content-Type: application/json' --data-binary @- "$OMNIPUS_URL/api/v1/onboarding/complete")
  [[ $code == 200 || $code == 204 ]] || fail "shared gateway onboarding HTTP $code ($run/onboard.json)"
  printf 'REPEAT version=%s number=%02d start=%s\n' "$version" "$number" "$(date -u +%FT%TZ)"
  (cd "$tree" && PLAYWRIGHT_JSON_OUTPUT_NAME="$run/playwright.json" PLAYWRIGHT_HTML_OPEN=never \
    PLAYWRIGHT_HTML_OUTPUT_DIR="$run/html" OMNIPUS_SKIP_MANIFEST_PATH="$run/skip-manifest.json" \
    node node_modules/@playwright/test/cli.js test "$spec" --project=isolation-webkit \
      --workers=1 --retries=0 --trace=on --reporter=html,list,json --output="$run/test-results") \
    >"$run/console.log" 2>&1 || rc=$?
  stop "$gateway_pid"
  gateway_pid=
  printf 'REPEAT version=%s number=%02d playwright_exit=%d finish=%s\n' "$version" "$number" "$rc" "$(date -u +%FT%TZ)"
  python3 -I "$kit/report.py" repeat "$version" "$number" "$run" "$tree" "$rc"
}

for ((i=first; i<=last; ++i)); do
  for version in "${versions[@]}"; do
    # The repeat loop collects measured test reds. Runner/setup errors stop it.
    run_repeat "$version" "$i"
  done
done
python3 -I "$kit/report.py" summary "$out" "$first" "$last"
