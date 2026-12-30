#!/usr/bin/env bash
set -euo pipefail
umask 077
root=$(pwd -P)
kit=$root/.proof-click-switch
prior=$root/.proof-return
N=4bd8657a918bcc5f5601bbb0ace135e357e209a1
JOINED_PARENT=c982d971e744510fe154cae03cdd21a68bf5128c
[[ -f $kit/start.sh && ! -e $root/docs/internal ]] || exit 78
mode=${1:-}
shard=0; repaired=$N
case "$mode" in
 --repair)
  [[ $# == 3 && $2 =~ ^[0-9a-f]{40}$ && $2 != "$N" && $3 =~ ^[12]$ ]] || exit 78
  repaired=$2; shard=$3 ;;
 --check-repair-source) [[ $# -le 2 && ${2:-$N} =~ ^[0-9a-f]{40}$ ]] || exit 78; repaired=${2:-$N} ;;
 --check-setup) [[ $# == 1 ]] || exit 78 ;;
 *) printf 'REPAIR_STOP retired_or_unknown_launch_mode\n'; exit 78 ;;
esac
if [[ $repaired != "$N" ]]; then
 [[ -f $kit/$repaired.patch.gz && ! -L $kit/$repaired.patch.gz && -f $kit/$repaired.scope.sha256 && ! -L $kit/$repaired.scope.sha256 ]] || { printf 'REPAIR_STOP missing_exact_patch_or_scope_digest\n'; exit 78; }
fi
if [[ $mode != --check-* ]]; then
 [[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
 [[ -x /usr/bin/google-chrome ]] || exit 78
 work=$(mktemp -d "${RUNNER_TEMP:?}/late-click.XXXXXXXX")
else
 work=$(mktemp -d "${LATE_DRY_ROOT:?}/post-build-dry.XXXXXXXX")
fi
python=$(command -v python3)
[[ $python == /* && $python != *[[:space:]]* && -x $python ]]
export CI=1 TZ=UTC OMNIPUS_LOG_LEVEL=info OMNIPUS_BROWSER_INPUT_TIMING=1
export OMNIPUS_E2E_PRIMARY_PROVIDER=lmstudio OMNIPUS_E2E_PRIMARY_MODEL=scripted-browser LMSTUDIO_API_KEY=not-a-key
unset MINIMAX_API_KEY_CI MINIMAX_API_KEY OPENROUTER_API_KEY_CI OPENROUTER_API_KEY OPENAI_API_KEY
unset OMNIPUS_MASTER_KEY OMNIPUS_KEY_FILE OMNIPUS_BEARER_TOKEN LMSTUDIO_API_KEY_CI LV_AUDIO_DIAGNOSTICS
export NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
export LATE_ROWS=$work/rows.jsonl LATE_ASSETS=$work/assets
endpoint=http://127.0.0.1:1234/v1
mkdir "$work/logs"
fixture=$work/N
model_pid= gateway_N= gateway_F=
finish() {
 local rc=$? p verdict=0
 trap - EXIT
 for p in "$gateway_N" "$gateway_F" "$model_pid"; do
   if [[ -n $p ]]; then kill "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; fi
 done
 if [[ $mode == --repair ]]; then "$python" -I "$kit/repair-summary.py" "$LATE_ROWS" "$shard" || verdict=$?; fi
 printf 'LATE_JOB_EXIT raw=%d observation=%d\n' "$rc" "$verdict"
 if ((rc!=0)); then exit "$rc"; fi
 exit "$verdict"
}
trap finish EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

make_config() {
 local v=$1 port=$2 home=$work/$1-home
 mkdir -m 700 "$home"
 printf '#!/usr/bin/env bash\nexec %q -I %q %q %q %q "$@"\n' "$python" "$kit/late-pipe.py" "$work/logs/cdp-$v.jsonl" "$root/.proof-limit/chrome-probe.py" "$root/.proof-click/pipe.py" > "$work/chrome-$v"
 chmod 700 "$work/chrome-$v"
 bash -n "$work/chrome-$v"
 # config.py reads this variable itself. Export it for the writer AND the gateway.
 (cd "$fixture" && OMNIPUS_TOOLS_BROWSER_EXEC_PATH="$work/chrome-$v" "$python" -I "$prior/config.py" "$home/config.json" "$endpoint" "$port")
 jq -n --arg endpoint "$endpoint" --arg model "$OMNIPUS_E2E_PRIMARY_MODEL" --arg provider "$OMNIPUS_E2E_PRIMARY_PROVIDER" --arg placeholder "$LMSTUDIO_API_KEY" \
   '{provider:{id:$provider,auth_method:"api_key",api_key:$placeholder,model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' > "$work/$v-onboarding.json"
 jq -e --arg chrome "$work/chrome-$v" --argjson port "$port" --arg endpoint "$endpoint" \
   '.tools.browser.exec_path==$chrome and .gateway.port==$port and .providers[0].api_base==$endpoint' "$home/config.json" >/dev/null
 jq -e --arg endpoint "$endpoint" '.provider.endpoint==$endpoint and .provider.id=="lmstudio" and .provider.model=="scripted-browser" and .provider.auth_method=="api_key" and (.admin.password|length)>0' "$work/$v-onboarding.json" >/dev/null
 printf 'LATE_CONFIG arm=%s chrome_wrapper_verified=yes onboarding_shape_verified=yes\n' "$v"
}
start_model() {
 local port
 for port in "$@"; do
  if curl -sS --max-time 1 "http://127.0.0.1:$port/" >/dev/null 2>&1; then printf 'STOP: local port %d already in use\n' "$port"; return 78; fi
 done
 "$python" -I -u "$prior/model.py" > "$work/logs/model.log" 2>&1 &
 model_pid=$!
 timeout 12 bash -c 'until curl -fsS --max-time 1 "$1/models" -o "$2"; do sleep .3; done' _ "$endpoint" "$work/model-list.json" 2> "$work/logs/model-probe.log"
 kill -0 "$model_pid"
 jq -e '.data[0].id=="scripted-browser"' "$work/model-list.json" >/dev/null
 printf 'LATE_MODEL ready=scripted-browser local_only=yes\n'
}
boot() {
 local v=$1 port=$2 home=$work/$1-home url=http://localhost:$2
 OMNIPUS_TOOLS_BROWSER_EXEC_PATH="$work/chrome-$v" OMNIPUS_HOME="$home" OMNIPUS_URL="$url" "$work/$v.omnipus" start --allow-empty > "$work/logs/gateway-$v.log" 2>&1 &
 printf -v "gateway_$v" '%d' "$!"
 if ! timeout 35 bash -c 'until curl -fsS --max-time 1 "$1/health" >/dev/null 2>&1; do sleep .3; done' _ "$url"; then
  printf 'LATE_SETUP_FAILURE version=%s gateway_not_ready=true\n' "$v"; return 78
 fi
 if ! curl -fsS --max-time 25 -H 'Content-Type: application/json' --data-binary "@$work/$v-onboarding.json" \
   -o "$work/$v-onboard-response.json" "$url/api/v1/onboarding/complete"; then
  printf 'LATE_SETUP_FAILURE version=%s onboarding_failed=true\n' "$v"; return 78
 fi
 printf 'LATE_GATEWAY version=%s ready=true\n' "$v"
}

if [[ $mode == --check-setup ]]; then
 mkdir -p "$fixture/tests/e2e/fixtures"
 cp "$root/tests/e2e/e2e-model.json" "$fixture/tests/e2e/e2e-model.json"
 make_config N 6060
 make_config F 6061
 start_model 1234
 printf 'LATE_DRY no_binary_go_npm_playwright_or_browser_started=true\n'
 exit 0
fi

for input in "$kit" "$root/.proof-click" "$prior" "$root/.proof-limit"; do (cd "$input" && sha256sum --strict -c inputs.sha256); done
if [[ $mode == --repair ]]; then
 printf 'REPAIR_PLAN baseline=%s repaired=%s shard=%d core_F=50 core_N=16 before=5 double=5 stable_double_each=1 observation_ms=4000\n' "$N" "$repaired" "$shard"
 (cd "$kit" && sha256sum -- "$repaired.patch.gz" "$repaired.scope.sha256")

fi
mkdir "$fixture"
mapfile -t scope < "$prior/scope.txt"
curl -fsSL --retry 3 "https://codeload.github.com/elicify-ai/omnipus/tar.gz/$N" -o "$work/source.tar.gz"
paths=(); for item in "${scope[@]}"; do paths+=("omnipus-$N/$item"); done
tar -xzf "$work/source.tar.gz" --strip-components=1 -C "$fixture" -- "${paths[@]}"
(
 cd "$fixture" || exit 78
 g() { git -c core.filemode=true -c core.autocrlf=false "$@"; }
 g init -q --object-format=sha1
 g add -Af -- "${scope[@]}"
 actual=$(g ls-tree -r "$(g write-tree)" -- "${scope[@]}" | sha256sum | cut -d ' ' -f1)
 expected=$(awk -v sha="$N" '$1==sha{print $2}' "$root/.proof-click/joined-scope.sha256")
 [[ $expected =~ ^[0-9a-f]{64}$ && $actual == "$expected" ]]
 printf 'LATE_TEST_SOURCE head=%s scope_sha256=%s\n' "$N" "$actual"
)
bash "$kit/repair-source.sh" "$fixture" "$work/N-build" "$kit" "$N" "$prior"
bash "$kit/repair-source.sh" "$fixture" "$work/F" "$kit" "$repaired" "$prior"
"$python" -I "$kit/prepare.py" "$kit" "$fixture" "$LATE_ASSETS" repair
cp "$kit/reporter.cjs" "$fixture/first-late-reporter.cjs"
make_config N 6060
make_config F 6061
if [[ $mode == --check-repair-source ]]; then
 start_model 1234
 printf 'REPAIR_DRY validated_source_and_real_configs no_browser_no_build=yes\n'
 exit 0
fi
if [[ $(node -p 'process.versions.node.split(".")[0]') != 24 ]]; then
 npm exec --yes --package=node@24 -- node -p 'process.execPath' > "$work/logs/node24.log" 2>&1
 node24=$(tail -n 1 "$work/logs/node24.log"); [[ $node24 == /* && -x $node24 ]]
 export PATH="${node24%/*}:$PATH"
fi
(cd "$fixture" && npm ci --no-audit --no-fund && bash scripts/ci-retry-once.sh npx --no-install playwright install chromium) > "$work/logs/dependencies.log" 2>&1 || { printf 'LATE_SETUP_FAILURE dependency_install_failed=true\n'; exit 78; }
printf 'LATE_DEPENDENCIES npm_and_playwright_exit=0\n'
mkdir "$work/gotmp" "$work/gocache"
(cd "$work/N-build" || exit 78
 npm ci --no-audit --no-fund || exit
 npm run build || exit
 [[ ! -e pkg/gateway/spa ]] || exit 78
 mkdir pkg/gateway/spa || exit
 cp -al dist/spa/. pkg/gateway/spa/ || exit
 [[ -s pkg/gateway/spa/index.html ]] || exit 78
 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 GOTMPDIR="$work/gotmp" GOCACHE="$work/gocache" go build -tags goolm,stdjson -o "$work/N.omnipus" ./cmd/omnipus/
) > "$work/logs/control-build.log" 2>&1 || { printf 'CONTROL_BUILD exit=1 raw_log_retained_privately\n'; exit 78; }
printf 'CONTROL_BUILD exit=0 '; sha256sum "$work/N.omnipus"
(cd "$work/F" || exit 78
 npm ci --no-audit --no-fund || exit
 npm run build || exit
 [[ ! -e pkg/gateway/spa ]] || exit 78
 mkdir pkg/gateway/spa || exit
 cp -al dist/spa/. pkg/gateway/spa/ || exit
 [[ -s pkg/gateway/spa/index.html ]] || exit 78
 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 GOTMPDIR="$work/gotmp" GOCACHE="$work/gocache" go build -tags goolm,stdjson -o "$work/F.omnipus" ./cmd/omnipus/
) > "$work/logs/repair-build.log" 2>&1 || { printf 'REPAIR_BUILD exit=1 raw_log_retained_privately\n'; exit 78; }
printf 'REPAIR_BUILD exit=0 '; sha256sum "$work/F.omnipus"
start_model 1234 6060 6061
boot N 6060
boot F 6061
/usr/bin/google-chrome --version

repair_block() (
 local v=$1 begin=$2 count=$3 kind=$4 budget=$5 port=6060 place=$work/$1-$2-$4
 local statuses
 if [[ $v == F ]]; then port=6061; fi
 mkdir "$place" || exit 78
 export LATE_VERSION=$v LATE_BEGIN=$begin PROOF_COUNT=$count PROOF_MODE=$kind
 export PROOF_AUDIO=sound; if [[ $shard == 2 ]]; then export PROOF_AUDIO=silent; fi
 export OMNIPUS_HOME=$work/$v-home OMNIPUS_URL=http://localhost:$port OMNIPUS_BINARY=$work/$v.omnipus
 export LATE_GATEWAY_LOG=$OMNIPUS_HOME/logs/gateway.log LATE_CHROME_LOG=$work/logs/cdp-$v.jsonl
 export OMNIPUS_AUTH_FILE=$place/admin.json OMNIPUS_SKIP_MANIFEST_PATH=$place/skip-manifest.json
 export PLAYWRIGHT_JSON_OUTPUT_NAME=$place/playwright.json
 printf 'REPAIR_BLOCK version=%s sound=%s first=%d count=%d mode=%s deadline_seconds=%d\n' "$v" "$PROOF_AUDIO" "$((begin+1))" "$count" "$kind" "$budget"
 cd "$fixture" || exit 78
 set +e
 timeout --signal=INT --kill-after=8 "$budget" npx --no-install playwright test tests/e2e/browser-live-video.spec.ts \
   --project=default -g 'Repair proof: trusted first gesture and wrong-tab guard$' --workers=1 --retries=0 \
   --reporter=./first-late-reporter.cjs,json --output "$place/test-results" 2>&1 | tee "$place/block.log" | grep --line-buffered '^LATE_'
 statuses=("${PIPESTATUS[@]}"); set -e
 printf 'REPAIR_BLOCK_END version=%s first=%d playwright_exit=%d log_write_exit=%d filter_exit=%d\n' "$v" "$((begin+1))" "${statuses[0]}" "${statuses[1]}" "${statuses[2]}"
 if ((statuses[1]!=0 || statuses[2]!=0)); then exit 78; fi
 exit "${statuses[0]}"
)
failed=0
for i in 0 1 2 3; do
 repair_block N "$((i*4))" 4 core 95 || failed=1
 repair_block F "$((i*10))" 10 core 130 || failed=1
done
repair_block F 40 10 core 130 || failed=1
repair_block F 100 5 before 110 || failed=1
repair_block F 110 5 double 145 || failed=1
repair_block N 120 1 stable_double 70 || failed=1
repair_block F 120 1 stable_double 70 || failed=1
exit "$failed"
