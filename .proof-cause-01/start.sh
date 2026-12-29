#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd -P)
kit=$root/.proof-cause-01
out=$root/.proof-cause-output-01
[[ ! -e $root/docs/internal && ! -e $out ]] || { printf 'STOP: unsafe inputs or existing receipts\n'; exit 78; }
mkdir "$out"
exec > >(tee "$out/run.log") 2>&1
trap 'rc=$?; printf "CAUSE_JOB_EXIT %d\n" "$rc"' EXIT
start=$SECONDS
work=$(mktemp -d "${RUNNER_TEMP:?}/live-stall-cause.XXXXXXXX")
bash "$kit/build.sh" hosted "$root" "$work"
export OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0 TMPDIR="$work/tmp"
OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
export OMNIPUS_BROWSER_TEST_CHROME
"$OMNIPUS_BROWSER_TEST_CHROME" --version
one() (
  local arm=$1 block=$2 count=$3 mode=$4 action=$5 rc=0 prefix=$out/block-$2-$1
  cd "$work/$arm/pkg/tools/browser" || exit 78
  printf 'CAUSE_BLOCK_START arm=%s block=%d mode=%s action=%s\n' "$arm" "$block" "$mode" "$action"
  env -u GOTMPDIR CAUSE_ARM="$arm" STALL_BLOCK="$block" STALL_COUNT="$count" CAUSE_MODE="$mode" CAUSE_RECOVERY="$action" "$work/$arm.test" \
   -test.v -test.timeout=90s -test.run '^TestLiveViewChromeNewTabStallCause$' > "$prefix.log" 2>&1 || rc=$?
  printf '%d\n' "$rc" > "$prefix.exit"
  grep -E '^CAUSE_(ROW|RECOVERY) |^--- (PASS|FAIL|SKIP):' "$prefix.log" || true
  printf 'CAUSE_BLOCK_END arm=%s block=%d exit=%d\n' "$arm" "$block" "$rc"
)
# The hard hosted time is 45 minutes from script entry. Stop admitting blocks
# early enough for the final 90s focused test and the receipt writer.
end=$((start + 43*60))
block=0
recovery=(retry close_open reload)
# Early work: diagnose exact refusals and start testing the three recovery arms
# before spending time on treatment controls. Each action gets its own tab.
for ((i=0;i<9 && SECONDS<end;i++)); do
  block=$((block+1))
  one base "$block" 18 race "${recovery[i%3]}"
done
# Rotate order to avoid allocating a hot/cold position to one treatment.
for ((cycle=0;SECONDS<end;cycle++)); do
  arms=(base commit retry500)
  for ((j=0;j<3 && SECONDS<end;j++)); do
    block=$((block+1))
    arm=${arms[(cycle+j)%3]}
    actions=(retry close_open reload switch_back)
    one "$arm" "$block" 12 '' "${actions[cycle%4]}"
  done
  if (( cycle % 4 == 0 )); then
    python3 -I "$kit/score-cause.py" "$out" interim > "$out/progress-$block.json"
    printf 'CAUSE_INTERIM '; python3 -I -m json.tool --compact "$out/progress-$block.json"
  fi
done
rc=0
python3 -I "$kit/score-cause.py" "$out" final > "$out/result.json" || rc=$?
printf 'CAUSE_RESULT '; python3 -I -m json.tool --compact "$out/result.json"
exit "$rc"
