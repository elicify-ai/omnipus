#!/usr/bin/env bash
# Adaptation of the Mac's e2e-sound10.sh: same real applications and fixtures,
# but two persistent gateway homes with one serial Playwright worker.
set -euo pipefail
umask 077
root=$(pwd -P)
kit=$root/.proof-return
N=${1:?pass the exact N commit}
mode=${2:-hosted}
[[ $N =~ ^[0-9a-f]{40}$ && -f $kit/$N.patch.gz ]] || { printf 'STOP: supply a frozen exact candidate commit\n'; exit 78; }
[[ ! -e $root/docs/internal ]] || { printf 'STOP: private documentation in stage\n'; exit 78; }
# The staging folder must not ship .heavy. The GitHub service itself adds
# .heavy/run.sh at execution; build.sh's allowlist excludes it from both inputs.
case "$mode" in
 hosted)
  [[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
  work=$(mktemp -d "${RUNNER_TEMP:?}/sound-return.XXXXXXXX")
  chrome=/usr/bin/google-chrome
  ;;
 smoke)
  [[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]] || { printf 'STOP: smoke requires build runner with ALONE=1\n'; exit 78; }
  exec 8>/cache/teamc-e2e.lock
  flock -n 8 || { printf 'STOP: same machine already has a browser job\n'; exit 78; }
  work=$(mktemp -d /cache/sound-return.XXXXXXXX)
  chrome=/usr/bin/google-chrome
  if [[ ! -x $chrome ]]; then chrome=/home/dev/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome; fi
  ;;
 *) printf 'STOP: unknown mode\n'; exit 78;;
esac
[[ -x $chrome ]] || { printf 'STOP: required Chrome unavailable\n'; exit 78; }
export RETURN_START_MS=$(date +%s%3N)
export RETURN_ROWS=$work/rows.jsonl
export CI=1 CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5
export OMNIPUS_TOOLS_BROWSER_EXEC_PATH=$chrome
export OMNIPUS_E2E_PRIMARY_PROVIDER=lmstudio OMNIPUS_E2E_PRIMARY_MODEL=scripted-browser LMSTUDIO_API_KEY=not-a-key
# No inherited real model, master key, or CLI credentials.
unset MINIMAX_API_KEY_CI MINIMAX_API_KEY OPENROUTER_API_KEY_CI OPENROUTER_API_KEY OPENAI_API_KEY
unset OMNIPUS_MASTER_KEY OMNIPUS_KEY_FILE OMNIPUS_BEARER_TOKEN LMSTUDIO_API_KEY_CI LV_AUDIO_DIAGNOSTICS
export NO_PROXY=localhost,127.0.0.1 no_proxy=localhost,127.0.0.1
started=$SECONDS
end=$((started + 1995))
model_pid= gateway_R= gateway_N= heartbeat_pid=
cleanup() {
 local rc=$? pid
 trap - EXIT
 for pid in "$heartbeat_pid" "$gateway_R" "$gateway_N" "$model_pid"; do
   if [[ -n $pid ]] && kill -0 "$pid" 2>/dev/null; then kill "$pid" 2>/dev/null || :; fi
 done
 printf 'RETURN_JOB_EXIT %d\n' "$rc"
 exit "$rc"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
printf 'RETURN_MACHINE mode=%s cpu_count=%s os=%s image=%s sound_card=%s load=' "$mode" "$(nproc)" "$(uname -sm)" "${ImageOS:-build-runner}" "$(if [[ -c /dev/snd/controlC0 ]] || compgen -G '/dev/snd/controlC*' >/dev/null; then printf yes; else printf no; fi)"
cut -d ' ' -f1-3 /proc/loadavg
lscpu | grep -m 1 '^Model name:' || :
"$chrome" --version
printf 'RETURN_DIAGNOSTIC thresholds=silent_rms_0.00001,audible_rms_0.01,pitch_0.5_percent picture_gate=decoded_target\n'
(cd "$kit" && sha256sum --strict -c inputs.sha256)
python3 -I -u "$kit/heartbeat.py" "$RETURN_ROWS" "$RETURN_START_MS" interim &
heartbeat_pid=$!
bash "$kit/build.sh" "$mode" "$root" "$work" "$N"
export PATH=$(<"$work/node-path")
export TMPDIR="$work/tmp"
fixture=$work/N
python3 -I "$kit/prepare.py" "$kit" "$fixture"
cp "$kit/reporter.cjs" "$fixture/return-reporter.cjs"
(cd "$fixture" && node -e "const c=require('playwright').chromium; const fs=require('node:fs'); const b=c.executablePath(); console.log('RETURN_VIEWER_BINARY '+b); if(fs.existsSync(b))require('node:child_process').execFileSync(b,['--version'],{stdio:'inherit'})")
sha256sum "$fixture/tests/e2e/browser-live-video.spec.ts" "$fixture/tests/e2e/fixtures/live-sound-pcm-worklet.js"
# Retain the Mac's stock 6060 port for N and the same model endpoint for both.
# Only R's port is changed to keep each gateway alive during the alternating blocks.
endpoint=http://127.0.0.1:1234/v1
for port in 1234 6060 6061; do
 if curl -sS --max-time 1 "http://127.0.0.1:$port/" >/dev/null 2>&1; then printf 'STOP: local port %d already in use\n' "$port"; exit 78; fi
done
python3 -I -u "$kit/model.py" > "$work/logs/model.log" 2>&1 &
model_pid=$!
timeout 20 bash -c 'until curl -fsS "$1/models" >/dev/null 2>&1; do sleep 1; done' _ "$endpoint"
kill -0 "$model_pid"
boot() {
 local branch=$1 port=$2 home=$work/$1-home url=http://localhost:$2 pid
 mkdir -m 700 "$home"
 (cd "$fixture" && python3 -I "$kit/config.py" "$home/config.json" "$endpoint" "$port")
 OMNIPUS_HOME="$home" OMNIPUS_URL="$url" "$work/$branch.omnipus" start --allow-empty > "$work/logs/gateway-$branch.log" 2>&1 &
 pid=$!
 printf -v "gateway_$branch" '%d' "$pid"
 if ! timeout 60 bash -c 'until curl -fsS "$1/health" >/dev/null 2>&1; do sleep 1; done' _ "$url"; then
  printf 'STOP: gateway %s did not become ready; private log retained\n' "$branch"; return 78
 fi
 kill -0 "$pid"
 jq -n --arg endpoint "$endpoint" --arg model "$OMNIPUS_E2E_PRIMARY_MODEL" --arg provider "$OMNIPUS_E2E_PRIMARY_PROVIDER" --arg placeholder "$LMSTUDIO_API_KEY" \
   '{provider:{id:$provider,auth_method:"api_key",api_key:$placeholder,model:$model,endpoint:$endpoint},admin:{username:"admin",password:"admin123"}}' > "$work/$branch-onboarding.json"
 if ! curl -fsS --max-time 50 -H 'Content-Type: application/json' --data-binary "@$work/$branch-onboarding.json" \
    -o "$work/$branch-onboard-response.json" "$url/api/v1/onboarding/complete"; then
  printf 'STOP: gateway %s onboarding failed\n' "$branch"; return 78
 fi
 printf 'RETURN_GATEWAY %s ready\n' "$branch"
}
boot R 6061
boot N 6060

fail=0
block() (
 local version=$1 steps=$2 count=$3 begin=$4 block_id=$5 budget=$6 rc=0 port pattern place
 if [[ $version == R ]]; then port=6061; else port=6060; fi
 case "$steps" in
   S8) pattern='S8: video starts on a silent live tab; unmute once, switch away and back$';;
   S9) pattern='S9: measure old-sound tail and new-sound lead when opening and switching tabs$';;
   lateB) pattern='a newly opened silent tab can start video later and keeps its one unmute across tabs$';;
   *) exit 78;;
 esac
 place=$work/$block_id; mkdir "$place" || exit 78
 export OMNIPUS_HOME=$work/$version-home OMNIPUS_URL=http://localhost:$port OMNIPUS_BINARY=$work/$version.omnipus
 export OMNIPUS_AUTH_FILE=$place/admin.json OMNIPUS_SKIP_MANIFEST_PATH=$place/skip-manifest.json
 export PLAYWRIGHT_JSON_OUTPUT_NAME=$place/playwright.json
 export RETURN_VERSION=$version RETURN_STEP=$steps RETURN_BASE=$begin
 printf 'RETURN_BLOCK id=%s version=%s steps=%s size=%s first=%s deadline_seconds=%s\n' "$block_id" "$version" "$steps" "$count" "$((begin+1))" "$budget"
 cd "$fixture" || exit 78
 # Stock headless Playwright project, Mac's worker and retry settings; no product assertion changes.
 set +e
 timeout --signal=INT --kill-after=12 "$budget" npx --no-install playwright test tests/e2e/browser-live-video.spec.ts \
     --project=default -g "$pattern" --workers=1 --retries=0 --repeat-each="$count" \
     --reporter=./return-reporter.cjs,json --output "$place/test-results" 2>&1 | tee "$place/block.log" | grep --line-buffered '^RETURN_'
 statuses=("${PIPESTATUS[@]}")
 set -e
 rc=${statuses[0]}
 if ((statuses[1] != 0)); then rc=${statuses[1]}; fi
 printf 'RETURN_BLOCK_END id=%s playwright_exit=%d log_write_exit=%d filter_exit=%d\n' "$block_id" "$rc" "${statuses[1]}" "${statuses[2]}"
 python3 -I "$kit/heartbeat.py" "$RETURN_ROWS" "$RETURN_START_MS" fill "$version" "$steps" "$begin" "$count" "$rc" || exit 78
 exit "$rc"
)
if [[ $mode == smoke ]]; then
 for version in R N; do block "$version" S8 1 0 "smoke-$version" 150 || fail=1; done
else
 for steps in S8 S9; do
  i=0
  for version in R N N R; do
   i=$((i+1)); first=0; if ((i>=3)); then first=5; fi
   budget=$((end-SECONDS)); if ((budget<25)); then break 2; fi
   ((budget<=230)) || budget=230
   block "$version" "$steps" 5 "$first" "$steps-$i-$version" "$budget" || fail=1
  done
 done
 # Preserve primary evidence first. Add one late-B per version only if enough time remains.
 if ((end-SECONDS>=160)); then
  for version in R N; do block "$version" lateB 1 0 "lateB-$version" 62 || fail=1; done
 fi
fi
score=0
python3 -I "$kit/heartbeat.py" "$RETURN_ROWS" "$RETURN_START_MS" final "$mode" || score=$?
if ((score!=0)); then exit "$score"; fi
exit "$fail"
