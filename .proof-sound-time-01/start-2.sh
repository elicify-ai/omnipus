#!/usr/bin/env bash
set -uo pipefail
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT

if [[ ${HEAVY_SLOT:-} != github || ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted || ${RUNNER_OS:-} != Linux ]]; then
  printf 'STOP: Chrome proof requires GitHub-hosted Linux\n'
  exit 78
fi
root=$(pwd -P)
proof=$root/.proof-sound-time-01
files=(tests/e2e/fixtures/live-sound-trace.js pkg/tools/browser/live_view_sound_order_linux_test.go tests/e2e/browser-live-video.spec.ts)
git rev-parse HEAD || exit 78
sha256sum "${files[@]}" && sha256sum --check "$proof/three.sha256" || exit 78
for f in arithmetic.mjs score.py plant.py; do
  [[ -f $proof/$f ]] || { printf 'STOP: missing proof helper %s\n' "$f"; exit 78; }
done

if [[ -w /cache ]]; then
  work=$(mktemp -d /cache/sound-time.XXXXXXXX) || exit 78
else
  sudo mkdir -p /cache || exit 78
  work=$(sudo mktemp -d /cache/sound-time.XXXXXXXX) || exit 78
  sudo chown "$(id -u):$(id -g)" "$work" || exit 78
fi
printf 'Receipts: %s\n' "$work"
mkdir -p "$work/tmp" "$work/gotmp" "$work/gocache" || exit 78
export TMPDIR=$work/tmp GOTMPDIR=$work/gotmp GOCACHE=$work/gocache
export GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 OMNIPUS_BROWSER_E2E=1
if [[ -z ${OMNIPUS_BROWSER_TEST_CHROME:-} ]]; then
  OMNIPUS_BROWSER_TEST_CHROME=$(command -v google-chrome || command -v google-chrome-stable || command -v chromium) || OMNIPUS_BROWSER_TEST_CHROME=
fi
export OMNIPUS_BROWSER_TEST_CHROME
printf 'Chrome: %s\n' "$OMNIPUS_BROWSER_TEST_CHROME"
if [[ $OMNIPUS_BROWSER_TEST_CHROME != /* || ! -x $OMNIPUS_BROWSER_TEST_CHROME ]] || ! "$OMNIPUS_BROWSER_TEST_CHROME" --version; then
  printf 'STOP: no pinned/installed Chrome executable; no trial ran\n'
  exit 78
fi
go version || exit 78
df -h /cache

# Archive tracked paths from the actual checked-out files, not a second Git revision.
while IFS= read -r -d '' f; do
  if [[ -e $f || -L $f ]]; then printf '%s\0' "$f"; else printf 'not uploaded: %s\n' "$f" >&2; fi
done < <(git ls-files -z) > "$work/files" 2> "$work/missing"
if grep -vE '^not uploaded: \.(github|heavy)/' "$work/missing"; then
  printf 'STOP: a file outside the workflow folders is missing\n'
  exit 78
fi
if ! tar --null -T "$work/files" -cf "$work/input.tar"; then
  printf 'STOP: could not freeze checked-out files\n'
  exit 78
fi

run_case() (
  local label=$1 count=$2 delay=$3
  local tree=$work/$label rc=0 outcome=0 patch=0
  local gate=pkg/tools/browser/webrtc/sound_gate.go
  printf '\n=== TRIAL %s count=%s relay_probe_ms=%s ===\n' "$label" "$count" "$delay"
  mkdir "$tree" && tar -C "$tree" -xf "$work/input.tar" && cd "$tree" || exit 78
  if [[ ! -e pkg/gateway/spa/index.html ]]; then mkdir -p pkg/gateway/spa && printf "<!doctype html>\n" > pkg/gateway/spa/index.html || exit 78; fi
  sha256sum --check "$proof/three.sha256" || exit 78
  if (( delay )); then
    cp "$gate" "$work/$label.original.go" || exit 78
    python3 -I "$proof/plant.py" "$gate" "$delay" && gofmt -w "$gate" || exit 78
    diff -u --label "original/$gate" --label "planted/$gate" "$work/$label.original.go" "$gate" || patch=$?
    (( patch == 1 )) || { printf 'STOP: plant did not produce exactly one file diff\n'; exit 78; }
    printf 'Plant extends the old target after the relay sends the new picture. It cannot see when Chrome presents that picture or keep a retired feed alive.\n'
  fi
  local cmd=(go test -tags goolm,stdjson -count="$count" -p 1 -v -timeout=0 -exec 'env -u GOTMPDIR' -run '^TestLiveViewChromeSoundChangesWithPicture$' ./pkg/tools/browser)
  printf 'command:'; printf ' %q' "${cmd[@]}"; printf '\n'
  "${cmd[@]}" > "$work/$label.go.log" 2>&1 || rc=$?
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$work/$label.go.log"
  python3 -I "$proof/score.py" "$work/$label.go.log" "$count" "$delay" "$rc" > "$work/$label.score.log" 2>&1 || outcome=$?
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$work/$label.score.log"
  printf 'TRIAL_END %s go_test_exit=%s measurement_exit=%s\n' "$label" "$rc" "$outcome"
  exit "$outcome"
)

overall=0
arithmetic_rc=0
node "$proof/arithmetic.mjs" > "$work/arithmetic.log" 2>&1 || arithmetic_rc=$?
while IFS= read -r line; do printf '%s\n' "$line"; done < "$work/arithmetic.log"
printf 'ARITHMETIC exit=%s\n' "$arithmetic_rc"
if (( arithmetic_rc != 0 )); then overall=1; fi
run_case A-real 20 0 || overall=1
run_case B-100 3 100 || overall=1
run_case B-150 3 150 || overall=1
printf '\n=== C ===\n'
printf 'A relay deadline is relative to successful send, not actual Chrome presentation. Only an old-tone failure measured in Chrome at or above the target plus a matching old-packet admission proves a measured plant; otherwise it is OPEN.\n'
df -h /cache
exit "$overall"
