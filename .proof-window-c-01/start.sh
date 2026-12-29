#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == github && ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ${RUNNER_OS:-} == Linux ]] || { printf 'STOP: GitHub-hosted Linux required\n'; exit 78; }
root=$(pwd -P)
kit=$root/.proof-window-c-01
out=$root/.proof-window-c-output-01
[[ ! -e $root/docs/internal && ! -e $out ]] || { printf 'STOP: unsafe inputs or existing receipts\n'; exit 78; }
mkdir "$out"
exec > >(tee "$out/run.log") 2>&1
trap 'rc=$?; printf "WINDOW_JOB_EXIT %d\n" "$rc"' EXIT
started=$SECONDS
work=$(mktemp -d "${RUNNER_TEMP:?}/live-stall-window-c.XXXXXXXX")
bash "$kit/build.sh" hosted "$root" "$work"
export OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0 TMPDIR="$work/tmp"
OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium)
export OMNIPUS_BROWSER_TEST_CHROME
"$OMNIPUS_BROWSER_TEST_CHROME" --version
budget=$((started + 18*60 - SECONDS))
(( budget >= 15 )) || { printf 'STOP: build left no measurement time\n'; exit 78; }
set +e
(
 cd "$work/base/pkg/tools/browser" || exit 78
 env WINDOW_ARM=base WINDOW_PHASE=recover WINDOW_SECONDS="$budget" "$work/base.test" \
   -test.v -test.timeout="$((budget+40))s" -test.run '^TestLiveViewChromeCaptureCommitWindow$'
) 2>&1 | tee "$out/chrome-01.log" | grep --line-buffered -E '^CAUSE_(WINDOW|WAYS)_(ROW|RECOVERY|CALIBRATION|INTERIM|END|INVALID|RESET)|^--- (PASS|FAIL|SKIP):|^panic:|Error:|Error Trace:'
status=("${PIPESTATUS[@]}")
set -e
printf 'WINDOW_TEST_EXIT %s (log_write=%s stream_filter=%s)\n' "${status[@]}"
score=0
python3 -I "$kit/score-window.py" "$out/chrome-01.log" recover > "$out/result.json" || score=$?
if [[ -s $out/result.json ]]; then printf 'WINDOW_RESULT '; python3 -I -m json.tool --compact "$out/result.json"; fi
for rc in "${status[@]}"; do if ((rc != 0)); then exit "$rc"; fi; done
exit "$score"
