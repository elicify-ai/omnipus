#!/usr/bin/env bash
set -euo pipefail
base=1333e7c193cdc4f71a6486a16efb4570ae0f5113
printf '%s\n' "$base"
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT

if [[ ${HEAVY_SLOT:-} != github || ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted || ${RUNNER_OS:-} != Linux ]]; then
  printf 'STOP: Chrome proof requires GitHub-hosted Linux\n'
  exit 78
fi
root=$(pwd -P)
proof=$root/.proof-sound-time-03
# The launcher makes a snapshot commit; it is not the worktree base SHA.
printf 'HOSTED_HEAD '
git rev-parse HEAD || exit 78
sha256sum --check "$proof/three.sha256" && sha256sum --check "$proof/inputs.sha256" || exit 78

if [[ -w /cache ]]; then
  work=$(mktemp -d /cache/sound-time.XXXXXXXX) || exit 78
else
  sudo mkdir -p /cache || exit 78
  work=$(sudo mktemp -d /cache/sound-time.XXXXXXXX) || exit 78
  sudo chown "$(id -u):$(id -g)" "$work" || exit 78
fi
printf 'Receipts: %s\n' "$work"
df -h /cache
free=$(df -B1 --output=avail /cache | tail -n 1)
(( free >= 6 * 1024 * 1024 * 1024 )) || { printf 'STOP: /cache below 6 GiB free\n'; exit 78; }
mkdir -p "$work/tmp" "$work/gotmp" "$work/gocache" || exit 78
export TMPDIR=$work/tmp GOTMPDIR=$work/gotmp GOCACHE=$work/gocache GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 OMNIPUS_BROWSER_E2E=1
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

# Freeze tracked paths from the actual checked-out files including the three test edits.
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
prepare() (
  local tree=$work/$1
  mkdir "$tree" && tar -C "$tree" -xf "$work/input.tar" && cd "$tree" || exit 78
  if [[ ! -e pkg/gateway/spa/index.html ]]; then mkdir -p pkg/gateway/spa && printf '<!doctype html>\n' > pkg/gateway/spa/index.html || exit 78; fi
  sha256sum --check "$proof/three.sha256" && sha256sum --check "$proof/relay-base.sha256"
)
run_case() (
  local tree=$work/$1 mode=$2 ms=$3 label=$4 repeats=$5 rc=0 outcome=0
  cd "$tree" || exit 78
  unset SOUND_PROOF_MODE SOUND_PROOF_MS
  if [[ $mode != clean ]]; then export SOUND_PROOF_MODE=$mode SOUND_PROOF_MS=$ms; fi
  printf '\n=== TRIAL %s count=%s ===\n' "$label" "$repeats"
  local cmd=(go test -tags goolm,stdjson,s1seams -count="$repeats" -p 1 -v -timeout 30m -exec 'env -u GOTMPDIR' -run '^TestLiveViewChromeSoundChangesWithPicture$' ./pkg/tools/browser)
  local raw=$work/$label.go.log scored=$work/$label.score.log
  printf '%s\ncommand:' "$base" > "$raw"
  printf ' %q' "${cmd[@]}" >> "$raw"
  printf '\n' >> "$raw"
  "${cmd[@]}" >> "$raw" 2>&1 || rc=$?
  printf 'exit=%s\n' "$rc" >> "$raw"
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$raw"
  python3 -I "$proof/score.py" "$raw" "$mode" "$ms" "$rc" "$repeats" > "$scored" 2>&1 || outcome=$?
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$scored"
  printf 'TRIAL_END %s go_test_exit=%s measurement_exit=%s\n' "$label" "$rc" "$outcome"
  exit "$outcome"
)

clean_controls() {
  local repeat attempt label result qualified=0
  for repeat in 1 2 3; do
    for attempt in 1 2 3 4; do
      label=clean-$repeat-attempt-$attempt
      result=0
      run_case clean clean 0 "$label" 1 || result=$?
      if (( result == 0 )); then
        printf 'CLEAN_QUALIFIED repeat=%s attempt=%s\n' "$repeat" "$attempt"
        ((qualified += 1))
        break
      fi
      if (( result != 2 )) || ! grep -q '^STALL:' "$work/$label.score.log"; then
        printf 'STOP: clean repeat %s attempt %s did not qualify; no plant ran\n' "$repeat" "$attempt"
        return 1
      fi
      if (( attempt == 4 )); then
        printf 'OPEN: clean repeat %s stalled on the first attempt and all three retries\n' "$repeat"
      else
        printf 'CLEAN_RETRY repeat=%s after_attempt=%s reason=STALL\n' "$repeat" "$attempt"
      fi
    done
  done
  printf 'CLEAN_TOTAL qualified=%s/3\n' "$qualified"
  if (( qualified != 3 )); then return 2; fi
  return 0
}

node "$proof/arithmetic.mjs" tests/e2e/fixtures/live-sound-trace.js || exit 1
printf 'This lane runs the Go Chrome cases, not authenticated Playwright S9.\n'
prepare clean || exit 78
clean_result=0
overall=0
clean_controls || clean_result=$?
case "$clean_result" in
  0) ;;
  2) overall=1; printf 'OPEN: incomplete clean controls; plants are diagnostic only\n' ;;
  *) exit 1 ;;
esac
prepare planted || exit 78
python3 -I "$proof/apply.py" "$work/planted" || exit 78
(
  cd "$work/planted" || exit 78
  gofmt -w pkg/tools/browser/webrtc/{sound_proof_scratch.go,sound_proof_scratch_test.go,session.go,ingest.go} pkg/tools/browser/live_view_tab_audio_linux_test.go && sha256sum --check "$proof/three.sha256"
) || exit 78

run_case planted old 100 old-100 3 || overall=1
run_case planted old 150 old-150 3 || overall=1
run_case planted early 120 early-120 3 || overall=1
run_case planted early 150 early-150 3 || overall=1
df -h /cache
exit "$overall"
