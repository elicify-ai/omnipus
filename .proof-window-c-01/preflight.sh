#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]] || { printf 'STOP: a remote build slot with ALONE=1 is required\n'; exit 78; }
root=$(pwd -P)
exec 8>/cache/teamc-e2e.lock
flock -n 8 || { printf 'STOP: same machine already has a browser job\n'; exit 78; }
work=$(mktemp -d /cache/lv-window-c-compile.XXXXXXXX)
kit=$root/.proof-window-c-01
bash "$kit/build.sh" preflight "$root" "$work" "$@"
if [[ -x $work/base.test ]]; then
  chrome=/home/dev/.cache/ms-playwright/chromium-1259/chrome-linux64/chrome
  if [[ ! -x $chrome ]]; then printf 'WINDOW_PROOF unavailable: pinned Chrome absent on the build runner\n'; exit 0; fi
  "$chrome" --version
  report=$work/window-proof.log
  rc=0
  (cd "$work/base/pkg/tools/browser" && env OMNIPUS_BROWSER_E2E=1 OMNIPUS_BROWSER_TEST_CHROME="$chrome" TMPDIR="$work/tmp" WINDOW_ARM=base WINDOW_PHASE=proof WINDOW_SECONDS=110 \
   "$work/base.test" -test.v -test.timeout=120s -test.run '^TestLiveViewChromeCaptureCommitWindow$') > "$report" 2>&1 || rc=$?
  grep -E '^CAUSE_WINDOW_|^CAUSE_WAYS_(INVALID|RESET)|^--- (PASS|FAIL|SKIP):|^panic:|Error:|Error Trace:' "$report" || true
  printf 'WINDOW_PROOF_BROWSER_EXIT %s\n' "$rc"
  python3 -I "$kit/score-window.py" "$report" proof
fi
