#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd -P)
kit=$root/.proof-ways-a-01
out=$root/.proof-ways-a-output-01
[[ ! -e $root/docs/internal && ! -e $out ]] || { printf 'STOP: unsafe inputs or existing receipts\n'; exit 78; }
mkdir "$out"
exec > >(tee "$out/run.log") 2>&1
trap 'rc=$?; printf "WAYS_JOB_EXIT %d\n" "$rc"' EXIT
started=$SECONDS
work=$(mktemp -d "${RUNNER_TEMP:?}/live-stall-ways-a.XXXXXXXX")
bash "$kit/build.sh" hosted "$root" "$work"
export OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0 TMPDIR="$work/tmp"
OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
export OMNIPUS_BROWSER_TEST_CHROME
"$OMNIPUS_BROWSER_TEST_CHROME" --version
budget=$((started + 18*60 - SECONDS))
(( budget >= 10 )) || { printf 'STOP: build left no measurement time\n'; exit 78; }
rc=0
(
 cd "$work/base/pkg/tools/browser"
 env -u GOTMPDIR WAYS_SECONDS="$budget" "$work/ways.test" -test.v -test.timeout="$((budget+65))s" -test.run '^TestLiveViewChromeHeldTabWaysOut$'
) > "$out/chrome-01.log" 2>&1 || rc=$?
printf 'WAYS_TEST_EXIT %s\n' "$rc"
grep -E '^CAUSE_WAYS_|^--- (PASS|FAIL|SKIP):|^panic:' "$out/chrome-01.log" || true
score=0
python3 -I "$kit/score-ways.py" "$out/chrome-01.log" > "$out/result.json" || score=$?
printf 'WAYS_RESULT '; python3 -I -m json.tool --compact "$out/result.json"
if (( rc != 0 )); then exit "$rc"; fi
exit "$score"
