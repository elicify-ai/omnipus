#!/usr/bin/env bash
set -euo pipefail
base=629853241228f5dc2ee0e55cd0261bdb19601438
printf '%s\n' "$base"
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT

if [[ ${HEAVY_SLOT:-} != github || ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted || ${RUNNER_OS:-} != Linux ]]; then
  printf 'STOP: Chrome proof requires GitHub-hosted Linux\n'
  exit 78
fi
root=$(pwd -P)
proof=$root/.proof-sound-time-02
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
  sha256sum --check "$proof/three.sha256"
)
run_case() (
  local tree=$work/$1 mode=$2 ms=$3 label=$2-$3 rc=0 outcome=0
  cd "$tree" || exit 78
  unset SOUND_PROOF_MODE SOUND_PROOF_MS
  if [[ $mode != clean ]]; then export SOUND_PROOF_MODE=$mode SOUND_PROOF_MS=$ms; fi
  printf '\n=== TRIAL %s count=3 ===\n' "$label"
  local cmd=(go test -tags goolm,stdjson -count=3 -p 1 -v -timeout=0 -exec 'env -u GOTMPDIR' -run '^TestLiveViewChromeSoundChangesWithPicture$' ./pkg/tools/browser)
  local raw=$work/$label.go.log scored=$work/$label.score.log
  printf '%s\ncommand:' "$base" > "$raw"
  printf ' %q' "${cmd[@]}" >> "$raw"
  printf '\n' >> "$raw"
  "${cmd[@]}" >> "$raw" 2>&1 || rc=$?
  printf 'exit=%s\n' "$rc" >> "$raw"
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$raw"
  python3 -I "$proof/score.py" "$raw" "$mode" "$ms" "$rc" > "$scored" 2>&1 || outcome=$?
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$scored"
  printf 'TRIAL_END %s go_test_exit=%s measurement_exit=%s\n' "$label" "$rc" "$outcome"
  exit "$outcome"
)

node "$proof/arithmetic.mjs" || exit 1
printf 'Playwright excluded: the spec requires an authenticated workspace and an agent turn; its shared arithmetic was checked above.\n'
prepare clean || exit 78
run_case clean clean 0 || { printf 'STOP: unmodified Chrome controls did not qualify; no plant ran\n'; exit 1; }
prepare planted || exit 78
python3 -I "$proof/apply.py" "$work/planted" || exit 78
(
  cd "$work/planted" || exit 78
  gofmt -w pkg/tools/browser/webrtc/{sound_proof_scratch.go,sound_proof_scratch_test.go,session.go,ingest.go} pkg/tools/browser/live_view_tab_audio_linux_test.go && sha256sum --check "$proof/three.sha256"
) || exit 78

overall=0
run_case planted old 100 || overall=1
run_case planted old 150 || overall=1
run_case planted early 100 || overall=1
run_case planted early 150 || overall=1
df -h /cache
exit "$overall"
