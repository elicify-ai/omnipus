#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd -P)
kit=$root/.proof-timing-b-01
out=$root/.proof-timing-b-output-01
[[ ! -e $root/docs/internal && ! -e $out ]] || { printf 'STOP: unsafe inputs or existing receipts\n'; exit 78; }
mkdir "$out"
exec > >(tee "$out/run.log") 2>&1
trap 'rc=$?; printf "TIMING_JOB_EXIT %d\n" "$rc"' EXIT
started=$SECONDS
end=$((started + 38*60))
work=$(mktemp -d "${RUNNER_TEMP:?}/live-stall-timing-b.XXXXXXXX")
bash "$kit/build.sh" hosted "$root" "$work"
export OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0 TMPDIR="$work/tmp"
OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
export OMNIPUS_BROWSER_TEST_CHROME
"$OMNIPUS_BROWSER_TEST_CHROME" --version
one() (
  local arm=$1 phase=$2 section=$3 count=$4 rc=0 prefix=$out/block-$3-$1-$2
  cd "$work/$arm/pkg/tools/browser"
  printf 'TIMING_BEGIN arm=%s phase=%s section=%s count=%s\n' "$arm" "$phase" "$section" "$count"
  env -u GOTMPDIR TIMING_ARM="$arm" TIMING_PHASE="$phase" TIMING_SECTION="$section" TIMING_COUNT="$count" \
   "$work/$arm.test" -test.v -test.timeout=80s -test.run '^TestLiveViewChromeTabResponseTiming$' > "$prefix.log" 2>&1 || rc=$?
  printf '%d\n' "$rc" > "$prefix.exit"
  grep -E '^CAUSE_TIMING_|^--- (PASS|FAIL|SKIP):|^panic:' "$prefix.log" || true
  printf 'TIMING_END arm=%s phase=%s section=%s exit=%s\n' "$arm" "$phase" "$section" "$rc"
)
interim() {
  python3 -I "$kit/score-timing.py" "$out" interim > "$out/progress-$section.json"
  printf 'TIMING_INTERIM '; python3 -I -m json.tool --compact "$out/progress-$section.json"
}
section=0
arms=(base grace300 pending)
# The decisive 300 ms-hole contrast (four matched, rotated blocks per arm) runs
# first. Follow it with normal timing and the blank/no-answer contrast; the
# less important full delay sweep starts only after that evidence is written.
for phase in forced normal edge; do
  rounds=4; count=12
  if [[ $phase == edge ]]; then rounds=1; count=6; fi
  for ((round=0;round<rounds && SECONDS<end;round++)); do
    for ((slot=0;slot<3 && SECONDS<end;slot++)); do
      section=$((section+1))
      one "${arms[(round+slot)%3]}" "$phase" "$section" "$count"
    done
    interim
  done
done
for ((round=0;round<10 && SECONDS<end;round++)); do
  section=$((section+1))
  one base sweep "$section" 24
  interim
done
rc=0
python3 -I "$kit/score-timing.py" "$out" final > "$out/result.json" || rc=$?
printf 'TIMING_RESULT '; python3 -I -m json.tool --compact "$out/result.json"
exit "$rc"
