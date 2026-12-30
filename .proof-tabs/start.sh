#!/usr/bin/env bash
set -euo pipefail
umask 077
root=$(pwd -P)
kit=$root/.proof-tabs
limit=$root/.proof-limit
prior=$root/.proof-return
N=be88fd59c1f7d34cda6e719882257cc395fac918
[[ ${1:-} == "$N" && $# == 1 && -f $prior/$N.patch.gz && ! -e $root/docs/internal ]] || { printf 'STOP: supply the exact staged N commit\n'; exit 78; }
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
[[ -x /usr/bin/google-chrome ]] || { printf 'STOP: required Chrome unavailable\n'; exit 78; }
work=$(mktemp -d "${RUNNER_TEMP:?}/tab-retention.XXXXXXXX")
export TABS_STARTED=$(date +%s%3N) TABS_ROWS=$work/rows.jsonl TABS_EXITS=$work/exits.jsonl TABS_ASSETS=$work/assets
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 TZ=UTC
export OMNIPUS_E2E_PRIMARY_PROVIDER=lmstudio OMNIPUS_E2E_PRIMARY_MODEL=scripted-browser LMSTUDIO_API_KEY=not-a-key
unset MINIMAX_API_KEY_CI MINIMAX_API_KEY OPENROUTER_API_KEY_CI OPENROUTER_API_KEY OPENAI_API_KEY
unset OMNIPUS_MASTER_KEY OMNIPUS_KEY_FILE OMNIPUS_BEARER_TOKEN LMSTUDIO_API_KEY_CI LV_AUDIO_DIAGNOSTICS
export NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
started=$SECONDS
end=$((started+1925))
gateway_pid= model_pid= heartbeat_pid=
stop_gateway() {
 local p=$gateway_pid i
 [[ -n $p ]] || return 0
 if kill -0 "$p" 2>/dev/null; then
  kill "$p" 2>/dev/null || :
  for ((i=0;i<35;i++)); do
   if ! kill -0 "$p" 2>/dev/null; then break; fi
   sleep 0.2
  done
  if kill -0 "$p" 2>/dev/null; then kill -KILL "$p" 2>/dev/null || :; fi
 fi
 wait "$p" 2>/dev/null || :
 gateway_pid=
}
finish() {
 local rc=$? p
 trap - EXIT
 stop_gateway
 for p in "$heartbeat_pid" "$model_pid"; do
  if [[ -n $p ]]; then kill "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; fi
 done
 printf 'TABS_JOB_EXIT %d\n' "$rc"
 exit "$rc"
}
trap finish EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
printf 'TABS_MACHINE mode=github cpu_count=%s os=%s image=%s sound_card=%s load=' "$(nproc)" "$(uname -sm)" "${ImageOS:-unknown}" "$(if compgen -G '/dev/snd/controlC*' >/dev/null; then printf yes; else printf no; fi)"
cut -d ' ' -f1-3 /proc/loadavg
lscpu | grep -m 1 '^Model name:' || :
/usr/bin/google-chrome --version
for manifest in "$prior" "$limit" "$kit"; do (cd "$manifest" && sha256sum --strict -c inputs.sha256); done
printf 'TABS_PLAN arms=K,P,O then_Q_if_time=true per_required_arm=1 desired_primers=20 LV_AUDIO_DIAGNOSTICS=off product_flag=unchanged\n'
python3 -I -u "$kit/summary.py" "$TABS_ROWS" "$TABS_EXITS" "$TABS_STARTED" interim &
heartbeat_pid=$!
bash "$limit/build.sh" build "$root" "$work"
export PATH=$(<"$work/node-path") TMPDIR=$work/tmp
fixture=$work/N
python3 -I "$kit/prepare.py" "$kit" "$fixture" "$TABS_ASSETS"
cp "$kit/reporter.cjs" "$fixture/tab-limit-reporter.cjs"
sha256sum "$work/N.omnipus" "$fixture/tests/e2e/browser-live-video.spec.ts" "$fixture/tests/e2e/fixtures/live-sound-pcm-worklet.js"
endpoint=http://127.0.0.1:1234/v1
url=http://localhost:6060
for port in 1234 6060; do
 if curl -sS --max-time 1 "http://127.0.0.1:$port/" >/dev/null 2>&1; then printf 'STOP: local port %d already in use\n' "$port"; exit 78; fi
done
python3 -I -u "$prior/model.py" > "$work/logs/model.log" 2>&1 &
model_pid=$!
timeout 20 bash -c 'until curl -fsS "$1/models" >/dev/null 2>&1; do sleep 1; done' _ "$endpoint"
kill -0 "$model_pid"
boot() {
 local arm=$1 home=$work/$1-home python
 if curl -sS --max-time 1 "$url/" >/dev/null 2>&1; then printf 'STOP: gateway port not freed before arm %s\n' "$arm"; return 78; fi
 mkdir -m 700 "$home" || return
 python=$(command -v python3) || return
 [[ $python == /* && $python != *[[:space:]]* && -x $python ]] || return 78
 { printf '#!%s -I\n' "$python" && tail -n +2 "$limit/chrome-probe.py"; } > "$work/chrome-$arm" || return
 chmod 700 "$work/chrome-$arm" || return
 export OMNIPUS_TOOLS_BROWSER_EXEC_PATH=$work/chrome-$arm
 (cd "$fixture" && python3 -I "$prior/config.py" "$home/config.json" "$endpoint" 6060) || return
 OMNIPUS_HOME="$home" OMNIPUS_URL="$url" "$work/N.omnipus" start --allow-empty > "$work/logs/gateway-$arm.log" 2>&1 &
 gateway_pid=$!
 if ! timeout 35 bash -c 'until curl -fsS "$1/health" >/dev/null 2>&1; do sleep 1; done' _ "$url"; then
  printf 'TABS_SETUP_FAILURE arm=%s gateway_not_ready=true\n' "$arm"; return 78
 fi
 kill -0 "$gateway_pid" || return
 jq -n --arg endpoint "$endpoint" --arg model "$OMNIPUS_E2E_PRIMARY_MODEL" --arg provider "$OMNIPUS_E2E_PRIMARY_PROVIDER" --arg placeholder "$LMSTUDIO_API_KEY" \
   '{provider:{id:$provider,auth_method:"api_key",api_key:$placeholder,model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' > "$work/$arm-onboarding.json" || return
 if ! curl -fsS --max-time 25 -H 'Content-Type: application/json' --data-binary "@$work/$arm-onboarding.json" \
    -o "$work/$arm-onboard-response.json" "$url/api/v1/onboarding/complete"; then
  printf 'TABS_SETUP_FAILURE arm=%s onboarding_failed=true\n' "$arm"; return 78
 fi
 printf 'TABS_GATEWAY arm=%s ready=true binary=N.omnipus\n' "$arm"
}

block() (
 local arm=$1 budget=$2 place=$work/arm-$1
 local statuses
 mkdir "$place" || exit 78
 export TABS_ARM=$arm TABS_CHROME_LOG=$work/chrome-$arm.stderr
 export OMNIPUS_HOME=$work/$arm-home OMNIPUS_URL=$url OMNIPUS_BINARY=$work/N.omnipus
 export OMNIPUS_AUTH_FILE=$place/admin.json OMNIPUS_SKIP_MANIFEST_PATH=$place/skip-manifest.json
 export PLAYWRIGHT_JSON_OUTPUT_NAME=$place/playwright.json
 printf 'TABS_BLOCK arm=%s deadline_seconds=%s\n' "$arm" "$budget"
 cd "$fixture" || exit 78
 set +e
 timeout --signal=INT --kill-after=12 "$budget" npx --no-install playwright test tests/e2e/browser-live-video.spec.ts \
  --project=default -g 'Tab output retention: real close, pause and retained-playing control$' --workers=1 --retries=0 \
  --reporter=./tab-limit-reporter.cjs,json --output "$place/test-results" 2>&1 | tee "$place/block.log" | grep --line-buffered '^TABS_'
 statuses=("${PIPESTATUS[@]}")
 set -e
 printf '{"arm":"%s","playwright_exit":%d,"tee_exit":%d,"filter_exit":%d}\n' "$arm" "${statuses[0]}" "${statuses[1]}" "${statuses[2]}" >> "$TABS_EXITS"
 printf 'TABS_BLOCK_END arm=%s playwright_exit=%d log_write_exit=%d filter_exit=%d\n' "$arm" "${statuses[0]}" "${statuses[1]}" "${statuses[2]}"
 if ((statuses[1] != 0)); then exit 78; fi
 exit "${statuses[0]}"
)

report_chrome() {
 node - "$limit/telemetry.cjs" "$work/chrome-$1.stderr" "$1" <<'JS'
const {read,snapshot}=require(process.argv[2]);
const now=Date.now(), source=read(process.argv[3],now), arm=process.argv[4];
console.log('TABS_NATIVE '+JSON.stringify({arm,census_samples:source.census.length,...snapshot(source,null,0,now)}));
for(const event of source.refusals) console.log('TABS_NATIVE_REFUSAL '+JSON.stringify({arm,utc:new Date(event.epoch_ms).toISOString(),native_outputs:event.opened,cap:event.limit}));
JS
}

run_arm() {
 local arm=$1 reserve=$2 budget rc=0
 if boot "$arm"; then
  budget=$((end-SECONDS-reserve))
  ((budget<=365)) || budget=365
  if ((budget>=40)); then block "$arm" "$budget" || rc=$?
  else printf 'TABS_ARM_NOT_RUN arm=%s reason=insufficient_time\n' "$arm"; rc=78; fi
 else rc=78
 fi
 stop_gateway
 report_chrome "$arm" || rc=78
 return "$rc"
}
failed=0
run_arm K 510 || failed=1
run_arm P 255 || failed=1
run_arm O 20 || failed=1
if ((end-SECONDS>=495)); then
 run_arm Q-run 240 || failed=1
 run_arm Q-suspend 20 || failed=1
else
 printf 'TABS_Q_NOT_RUN reason=insufficient_time_for_paired_conditions remaining_seconds=%d\n' "$((end-SECONDS))"
fi
score=0
python3 -I "$kit/summary.py" "$TABS_ROWS" "$TABS_EXITS" "$TABS_STARTED" final || score=$?
if ((score!=0)); then exit "$score"; fi
exit "$failed"
