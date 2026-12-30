#!/usr/bin/env bash
set -euo pipefail
umask 077
root=$(pwd -P)
kit=$root/.proof-click
prior=$root/.proof-return
limit=$root/.proof-limit
N=be88fd59c1f7d34cda6e719882257cc395fac918
R=dbec1bfaf00899cda2df5d41e3399e7003d2d88f
arm=silent; count=25; allow_delayed=1
if [[ ${1:-} == 4bd8657a918bcc5f5601bbb0ace135e357e209a1 ]]; then
 N=$1; R=c982d971e744510fe154cae03cdd21a68bf5128c
 arm=playing; count=10; allow_delayed=0
fi
[[ $# == 1 && ${1:-} == "$N" && ! -e $root/docs/internal ]] || { printf 'STOP: supply exact staged candidate\n'; exit 78; }
if [[ $arm == playing ]]; then
 [[ -f $kit/$N.patch.gz && -f $kit/$R.patch.gz ]] || exit 78
else
 [[ -f $prior/$N.patch.gz ]] || exit 78
fi
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
[[ -x /usr/bin/google-chrome ]] || { printf 'STOP: required Chrome unavailable\n'; exit 78; }
work=$(mktemp -d "${RUNNER_TEMP:?}/first-click.XXXXXXXX")
started=$SECONDS
end=$((started+3500))
export CLICK_ROWS=$work/rows.jsonl CLICK_ASSETS=$work/assets CLICK_ARM=$arm CLICK_COUNT=$count
schedule=$work/blocks.jsonl
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 TZ=UTC
export OMNIPUS_LOG_LEVEL=info OMNIPUS_BROWSER_INPUT_TIMING=1
export OMNIPUS_E2E_PRIMARY_PROVIDER=lmstudio OMNIPUS_E2E_PRIMARY_MODEL=scripted-browser LMSTUDIO_API_KEY=not-a-key
unset MINIMAX_API_KEY_CI MINIMAX_API_KEY OPENROUTER_API_KEY_CI OPENROUTER_API_KEY OPENAI_API_KEY
unset OMNIPUS_MASTER_KEY OMNIPUS_KEY_FILE OMNIPUS_BEARER_TOKEN LMSTUDIO_API_KEY_CI LV_AUDIO_DIAGNOSTICS
export NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
heartbeat_pid= model_pid= gateway_R= gateway_N=
finish() {
 local rc=$? p verdict=0
 trap - EXIT
 for p in "$heartbeat_pid" "$gateway_R" "$gateway_N" "$model_pid"; do
   if [[ -n $p ]] && kill -0 "$p" 2>/dev/null; then kill "$p" 2>/dev/null || :; fi
 done
 python3 -I "$kit/summary.py" "$CLICK_ROWS" "$schedule" "$summary_start" final || verdict=$?
 printf 'CLICK_JOB_EXIT raw=%d observation=%d\n' "$rc" "$verdict"
 if ((rc!=0)); then exit "$rc"; fi
 exit "$verdict"
}
summary_start=$(python3 -I -c 'import time; print(int(time.monotonic()))')
trap finish EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
printf 'CLICK_MACHINE mode=github cpu_count=%s os=%s image=%s\n' "$(nproc)" "$(uname -sm)" "${ImageOS:-unknown}"
/usr/bin/google-chrome --version
for manifest in "$prior" "$limit" "$kit"; do (cd "$manifest" && sha256sum --strict -c inputs.sha256); done
printf 'CLICK_PLAN N=%s R=%s arm=%s blocks=%d size=%d delay_ms=0 optional_delayed_pair=%d\n' "$N" "$R" "$arm" "$((200/count))" "$count" "$allow_delayed"
python3 -I -u "$kit/summary.py" "$CLICK_ROWS" "$schedule" "$summary_start" interim &
heartbeat_pid=$!
available=$((end-SECONDS-25))
((available>=1)) || exit 78
builder=$prior/build.sh
if [[ $arm == playing ]]; then
 builder=$work/build-joined.sh
 python3 -I "$kit/joined-build.py" "$kit" "$builder"
fi
timeout --signal=INT --kill-after=8 "$available" bash "$builder" hosted "$root" "$work" "$N"
export PATH=$(<"$work/node-path") TMPDIR=$work/tmp
fixture=$work/N
python3 -I "$kit/prepare.py" "$kit" "$fixture" "$CLICK_ASSETS"
cp "$kit/reporter.cjs" "$fixture/first-click-reporter.cjs"
sha256sum "$fixture/tests/e2e/browser-live-video.spec.ts" "$fixture/tests/e2e/fixtures/first-click-"*.mjs
endpoint=http://127.0.0.1:1234/v1
for port in 1234 6060 6061; do
 if curl -sS --max-time 1 "http://127.0.0.1:$port/" >/dev/null 2>&1; then printf 'STOP: local port %d already in use\n' "$port"; exit 78; fi
done
python=$(command -v python3)
[[ $python == /* && $python != *[[:space:]]* && -x $python ]]
"$python" -I -u "$prior/model.py" > "$work/logs/model.log" 2>&1 &
model_pid=$!
timeout 20 bash -c 'until curl -fsS --max-time 1 "$1/models" >/dev/null 2>&1; do sleep 0.3; done' _ "$endpoint"
kill -0 "$model_pid"
boot() {
 local v=$1 port=$2 home=$work/$1-home url=http://localhost:$2
 mkdir -m 700 "$home"
 printf '#!/usr/bin/env bash\nexec %q -I %q %q %q "$@"\n' "$python" "$kit/pipe.py" "$work/logs/cdp-$v.jsonl" "$limit/chrome-probe.py" > "$work/chrome-$v"
 chmod 700 "$work/chrome-$v"
 (cd "$fixture" && OMNIPUS_TOOLS_BROWSER_EXEC_PATH="$work/chrome-$v" "$python" -I "$prior/config.py" "$home/config.json" "$endpoint" "$port")
 OMNIPUS_TOOLS_BROWSER_EXEC_PATH="$work/chrome-$v" OMNIPUS_HOME="$home" OMNIPUS_URL="$url" "$work/$v.omnipus" start --allow-empty > "$work/logs/gateway-$v.log" 2>&1 &
 printf -v "gateway_$v" '%d' "$!"
 if ! timeout 35 bash -c 'until curl -fsS --max-time 1 "$1/health" >/dev/null 2>&1; do sleep 0.3; done' _ "$url"; then
  printf 'CLICK_SETUP_FAILURE version=%s gateway_not_ready=true\n' "$v"; return 78
 fi
 jq -n --arg endpoint "$endpoint" --arg model "$OMNIPUS_E2E_PRIMARY_MODEL" --arg provider "$OMNIPUS_E2E_PRIMARY_PROVIDER" --arg placeholder "$LMSTUDIO_API_KEY" \
   '{provider:{id:$provider,auth_method:"api_key",api_key:$placeholder,model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' > "$work/$v-onboarding.json"
 if ! curl -fsS --max-time 25 -H 'Content-Type: application/json' --data-binary "@$work/$v-onboarding.json" \
    -o "$work/$v-onboard-response.json" "$url/api/v1/onboarding/complete"; then
  printf 'CLICK_SETUP_FAILURE version=%s onboarding_failed=true\n' "$v"; return 78
 fi
 printf 'CLICK_GATEWAY version=%s ready=true\n' "$v"
}
boot N 6060
boot R 6061

record_block() {
 printf '{"version":"%s","delay_ms":%d,"begin":%d,"count":%d,"reason":"%s"}\n' "$1" "$2" "$3" "$4" "$5" >> "$schedule"
}
block() (
 local v=$1 begin=$2 delay=$3 number=$4 budget=$5 port=6060
 local place=$work/block-$number
 local statuses
 if [[ $v == R ]]; then port=6061; fi
 mkdir "$place" || exit 78
 export CLICK_VERSION=$v CLICK_BEGIN=$begin CLICK_DELAY=$delay
 export OMNIPUS_HOME=$work/$v-home OMNIPUS_URL=http://localhost:$port OMNIPUS_BINARY=$work/$v.omnipus
 export CLICK_GATEWAY_LOG=$OMNIPUS_HOME/logs/gateway.log CLICK_CHROME_LOG=$work/logs/cdp-$v.jsonl
 export OMNIPUS_AUTH_FILE=$place/admin.json OMNIPUS_SKIP_MANIFEST_PATH=$place/skip-manifest.json
 export PLAYWRIGHT_JSON_OUTPUT_NAME=$place/playwright.json
 printf 'CLICK_BLOCK id=%d version=%s first=%d delay_ms=%d deadline_seconds=%d\n' "$number" "$v" "$((begin+1))" "$delay" "$budget"
 cd "$fixture" || exit 78
 set +e
 timeout --signal=INT --kill-after=8 "$budget" npx --no-install playwright test tests/e2e/browser-live-video.spec.ts \
   --project=default -g 'First trusted click after a real tab and decoded picture$' --workers=1 --retries=0 \
   --reporter=./first-click-reporter.cjs,json --output "$place/test-results" 2>&1 | tee "$place/block.log" | grep --line-buffered '^CLICK_'
 statuses=("${PIPESTATUS[@]}")
 set -e
 printf 'CLICK_BLOCK_END id=%d version=%s playwright_exit=%d log_write_exit=%d filter_exit=%d\n' "$number" "$v" "${statuses[0]}" "${statuses[1]}" "${statuses[2]}"
 if ((statuses[1]!=0 || statuses[2]!=0)); then exit 78; fi
 exit "${statuses[0]}"
)

failed=0; number=0; worst=0
for ((begin=0;begin<100;begin+=count)); do
 for version in N R; do
  number=$((number+1))
  available=$((end-SECONDS-15))
  remaining=$((200/count+1-number))
  # Give early blocks room to produce the first matched pair; later ones share what remains.
  budget=$((available/remaining+10))
  if ((budget>available)); then budget=$available; fi
  if ((budget<25)); then
   record_block "$version" 0 "$begin" "$count" 'insufficient_primary_budget'; failed=1; continue
  fi
  record_block "$version" 0 "$begin" "$count" 'playwright_block_ended_before_row'
  block_start=$SECONDS
  if block "$version" "$begin" 0 "$number" "$budget"; then
   spent=$((SECONDS-block_start))
   if ((spent>worst)); then worst=$spent; fi
  else failed=1; fi
 done
done
# Only attempt the extra whole pair if the elapsed primary observations support it.
extra_budget=$((worst+25+12))
if ((allow_delayed==1 && failed==0 && worst>0 && end-SECONDS>=2*extra_budget+30)); then
 for version in N R; do
  number=$((number+1)); record_block "$version" 1000 100 25 'delayed_block_ended_before_row'
  block "$version" 100 1000 "$number" "$extra_budget" || failed=1
 done
else
 printf 'CLICK_DELAYED_NOT_RUN reason=primary_block_failed_or_insufficient_paired_budget remaining_seconds=%d\n' "$((end-SECONDS))"
fi
exit "$failed"
