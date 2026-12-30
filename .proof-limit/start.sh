#!/usr/bin/env bash
# GitHub only: N and C run consecutively, one gateway/browser per arm and one worker.
set -euo pipefail
umask 077
root=$(pwd -P)
kit=$root/.proof-limit
prior=$root/.proof-return
N=be88fd59c1f7d34cda6e719882257cc395fac918
[[ ${1:-} == "$N" && $# == 1 && -f $prior/$N.patch.gz && ! -e $root/docs/internal ]] || { printf 'STOP: supply the exact staged N commit\n'; exit 78; }
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
[[ -x /usr/bin/google-chrome ]] || { printf 'STOP: required Chrome unavailable\n'; exit 78; }
work=$(mktemp -d "${RUNNER_TEMP:?}/sound-limit.XXXXXXXX")
export RETURN_START_MS=$(date +%s%3N) RETURN_ROWS=$work/rows.jsonl LIMIT_FINISHES=$work/finishes.jsonl LIMIT_PRIOR_KIT=$prior
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5 TZ=UTC
export OMNIPUS_E2E_PRIMARY_PROVIDER=lmstudio OMNIPUS_E2E_PRIMARY_MODEL=scripted-browser LMSTUDIO_API_KEY=not-a-key
unset MINIMAX_API_KEY_CI MINIMAX_API_KEY OPENROUTER_API_KEY_CI OPENROUTER_API_KEY OPENAI_API_KEY
unset OMNIPUS_MASTER_KEY OMNIPUS_KEY_FILE OMNIPUS_BEARER_TOKEN LMSTUDIO_API_KEY_CI LV_AUDIO_DIAGNOSTICS
export NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
started=$SECONDS
end=$((started + 1935))
model_pid= gateway_pid= heartbeat_pid=
stop_gateway() {
 local p=$gateway_pid i
 [[ -n $p ]] || return 0
 if kill -0 "$p" 2>/dev/null; then
  kill "$p" 2>/dev/null || :
  for ((i=0;i<30;i++)); do
   if ! kill -0 "$p" 2>/dev/null; then break; fi
   sleep 0.2
  done
  if kill -0 "$p" 2>/dev/null; then kill -KILL "$p" 2>/dev/null || :; fi
 fi
 wait "$p" 2>/dev/null || :
 gateway_pid=
}
cleanup() {
 local rc=$? p
 trap - EXIT
 stop_gateway
 for p in "$heartbeat_pid" "$model_pid"; do
  if [[ -n $p ]]; then kill "$p" 2>/dev/null || :; wait "$p" 2>/dev/null || :; fi
 done
 printf 'RETURN_JOB_EXIT %d\n' "$rc"
 exit "$rc"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
printf 'RETURN_MACHINE mode=github cpu_count=%s os=%s image=%s sound_card=%s load=' "$(nproc)" "$(uname -sm)" "${ImageOS:-unknown}" "$(if compgen -G '/dev/snd/controlC*' >/dev/null; then printf yes; else printf no; fi)"
cut -d ' ' -f1-3 /proc/loadavg
lscpu | grep -m 1 '^Model name:' || :
/usr/bin/google-chrome --version
(cd "$kit" && sha256sum --strict -c inputs.sha256)
(cd "$prior" && sha256sum --strict -c inputs.sha256)
printf 'RETURN_LIMIT_METHOD page_tabs=existing_capture_extension_tabs_query audible=chrome_tabs_audible_flag not_native_stream_count=true managed_pipe=retained diagnostics=off\n'
python3 -I -u "$kit/heartbeat.py" "$RETURN_ROWS" "$LIMIT_FINISHES" "$RETURN_START_MS" interim &
heartbeat_pid=$!
bash "$kit/build.sh" build "$root" "$work"
export PATH=$(<"$work/node-path") TMPDIR=$work/tmp
fixture=$work/N
python3 -I "$prior/prepare.py" "$prior" "$fixture"
python3 -I "$kit/prepare.py" "$fixture"
cp "$kit/reporter.cjs" "$kit/telemetry.cjs" "$fixture/"
sha256sum "$fixture/tests/e2e/browser-live-video.spec.ts" "$fixture/tests/e2e/fixtures/live-sound-pcm-worklet.js"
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
 local arm=$1 binary=$2 home=$work/$1-home python
 if curl -sS --max-time 1 "$url/" >/dev/null 2>&1; then printf 'STOP: gateway port not freed before arm %s\n' "$arm"; return 78; fi
 mkdir -m 700 "$home" || return
 python=$(command -v python3) || return
 [[ $python == /* && $python != *[[:space:]]* && -x $python ]] || return 78
 { printf '#!%s -I\n' "$python" && tail -n +2 "$kit/chrome-probe.py"; } > "$work/chrome-$arm" || return
 chmod 700 "$work/chrome-$arm" || return
 export OMNIPUS_TOOLS_BROWSER_EXEC_PATH=$work/chrome-$arm
 (cd "$fixture" && python3 -I "$prior/config.py" "$home/config.json" "$endpoint" 6060) || return
 OMNIPUS_HOME="$home" OMNIPUS_URL="$url" "$binary" start --allow-empty > "$work/logs/gateway-$arm.log" 2>&1 &
 gateway_pid=$!
 if ! timeout 35 bash -c 'until curl -fsS "$1/health" >/dev/null 2>&1; do sleep 1; done' _ "$url"; then
  printf 'STOP: gateway %s not ready; private log retained\n' "$arm"; return 78
 fi
 kill -0 "$gateway_pid" || return
 jq -n --arg endpoint "$endpoint" --arg model "$OMNIPUS_E2E_PRIMARY_MODEL" --arg provider "$OMNIPUS_E2E_PRIMARY_PROVIDER" --arg placeholder "$LMSTUDIO_API_KEY" \
   '{provider:{id:$provider,auth_method:"api_key",api_key:$placeholder,model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' > "$work/$arm-onboarding.json" || return
 if ! curl -fsS --max-time 25 -H 'Content-Type: application/json' --data-binary "@$work/$arm-onboarding.json" \
     -o "$work/$arm-onboard-response.json" "$url/api/v1/onboarding/complete"; then
  printf 'STOP: gateway %s onboarding failed\n' "$arm"; return 78
 fi
 printf 'RETURN_GATEWAY %s ready binary=%s\n' "$arm" "${binary##*/}"
}

block() (
 local arm=$1 binary=$2 count=$3 budget=$4 rc=0 place=$work/arm-$1
 local statuses
 mkdir "$place" || exit 78
 export OMNIPUS_HOME=$work/$arm-home OMNIPUS_URL=$url OMNIPUS_BINARY=$binary
 export OMNIPUS_AUTH_FILE=$place/admin.json OMNIPUS_SKIP_MANIFEST_PATH=$place/skip-manifest.json
 export PLAYWRIGHT_JSON_OUTPUT_NAME=$place/playwright.json RETURN_VERSION=$arm RETURN_STEP=S9 RETURN_BASE=0
 export LIMIT_CHROME_LOG=$work/chrome-$arm.stderr
 printf 'RETURN_BLOCK id=%s version=%s steps=S9 size=%s first=1 deadline_seconds=%s\n' "$arm" "$arm" "$count" "$budget"
 cd "$fixture" || exit 78
 set +e
 timeout --signal=INT --kill-after=12 "$budget" npx --no-install playwright test tests/e2e/browser-live-video.spec.ts \
   --project=default -g 'S9: measure old-sound tail and new-sound lead when opening and switching tabs$' \
   --workers=1 --retries=0 --repeat-each="$count" --reporter=./reporter.cjs,json --output "$place/test-results" \
   2>&1 | tee "$place/block.log" | grep --line-buffered '^RETURN_'
 statuses=("${PIPESTATUS[@]}")
 set -e
 rc=${statuses[0]}
 printf 'RETURN_BLOCK_END id=%s playwright_exit=%d log_write_exit=%d filter_exit=%d\n' "$arm" "$rc" "${statuses[1]}" "${statuses[2]}"
 python3 -I "$kit/heartbeat.py" "$RETURN_ROWS" "$LIMIT_FINISHES" "$RETURN_START_MS" fill "$arm" "$count" "$rc" || exit 78
 if ((statuses[1] != 0)); then exit 78; fi
 exit "$rc"
)

report_chrome() {
 node - "$kit/telemetry.cjs" "$work/chrome-$1.stderr" "$1" <<'JS'
const {read,snapshot} = require(process.argv[2]);
const now=Date.now(), source=read(process.argv[3], now), version=process.argv[4];
console.log('RETURN_NATIVE_ARM '+JSON.stringify({version, census_samples:source.census.length,
  ...snapshot(source,null,0,now)}));
for(const event of source.refusals) console.log('RETURN_NATIVE_REFUSAL '+JSON.stringify({version,
  utc:new Date(event.epoch_ms).toISOString(), native_outputs:event.opened, cap:event.limit}));
JS
}

remaining=$((end-SECONDS))
count=12
# Prior actual S9s took ~31–38s each. Reserve 40s each plus boot/drain.
if ((remaining < 2*(12*40+45))); then count=10; fi
printf 'RETURN_LIMIT_PLAN required=N,C optional=F count=%d remaining_after_setup_seconds=%d\n' "$count" "$remaining"
fail=0 expected=NC
for arm in N C; do
 if boot "$arm" "$work/N.omnipus"; then
  remaining=$((end-SECONDS))
  budget=$((count*41+25))
  if [[ $arm == N ]]; then reserved=$((count*40+40)); else reserved=20; fi
  ((budget <= remaining-reserved)) || budget=$((remaining-reserved))
  if ((budget >= 30)); then block "$arm" "$work/N.omnipus" "$count" "$budget" || fail=1
  else printf 'RETURN_ARM_NOT_RUN arm=%s reason=insufficient_time\n' "$arm"; fail=1
  fi
 else
  printf 'RETURN_ARM_NOT_RUN arm=%s reason=boot_failure\n' "$arm"; fail=1
 fi
 stop_gateway
 report_chrome "$arm"
done
if ((end-SECONDS >= count*40+145)); then
 printf 'RETURN_F_DECISION attempt=true remaining_seconds=%d\n' "$((end-SECONDS))"
 build_budget=$((end-SECONDS-count*40-45))
 if timeout --signal=INT --kill-after=8 "$build_budget" bash "$kit/build.sh" build-F "$root" "$work"; then
  expected=NCF
  if boot F "$work/F.omnipus"; then
   budget=$((end-SECONDS-20))
   if ((budget >= 30)); then block F "$work/F.omnipus" "$count" "$budget" || fail=1; else fail=1; fi
  else fail=1
  fi
  stop_gateway
  report_chrome F
 else printf 'RETURN_F_DECISION built=false reason=optional_build_failed_or_timed_out\n'; fi
else printf 'RETURN_F_DECISION attempt=false reason=protect_required_arms remaining_seconds=%d\n' "$((end-SECONDS))"; fi
score=0
python3 -I "$kit/heartbeat.py" "$RETURN_ROWS" "$LIMIT_FINISHES" "$RETURN_START_MS" final "$count" "$expected" || score=$?
if ((score!=0)); then exit "$score"; fi
exit "$fail"
