#!/usr/bin/env bash
set -euo pipefail
base=629853241228f5dc2ee0e55cd0261bdb19601438
printf '%s\n' "$base"
trap 'rc=$?; printf "exit=%s\n" "$rc"' EXIT
[[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 && -d /cache ]] || { printf 'STOP: a build-machine slot is required\n'; exit 78; }
root=$(pwd -P)
proof=$root/.proof-sound-time-02
out=$1
mkdir -p "$out"
sha256sum --check "$proof/three.sha256"
sha256sum "$proof"/{apply.py,relay.go.in,relay_test.go.in,opus-frames.json}
df -h /cache
free=$(df -B1 --output=avail /cache | tail -n 1)
(( free >= 6 * 1024 * 1024 * 1024 )) || { printf 'STOP: /cache below 6 GiB free\n'; exit 78; }
work=$(mktemp -d /cache/sound-time-peer.XXXXXXXX)
mkdir -p "$work/tmp" /cache/gotmp
export TMPDIR=$work/tmp GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 GOTMPDIR=/cache/gotmp
unset OMNIPUS_BROWSER_E2E OMNIPUS_BROWSER_TEST_CHROME
printf 'Receipts: %s\n' "$work"
go version
# The build worker has the checked-out files but no git index.
tar -C "$root" --exclude=./.git --exclude=./node_modules --exclude=./dist --exclude=./playwright-report --exclude=./test-results --exclude=./.proof-sound-time-01 --exclude=./.proof-sound-time-02 -cf "$work/input.tar" .
prepare() (
  local tree=$work/$1 variant=$2
  mkdir "$tree" && tar -C "$tree" -xf "$work/input.tar" && cd "$tree" || exit 78
  sha256sum --check "$proof/three.sha256" || exit 78
  if [[ ! -e pkg/gateway/spa/index.html ]]; then mkdir -p pkg/gateway/spa && printf '<!doctype html>\n' > pkg/gateway/spa/index.html || exit 78; fi
  python3 -I "$proof/apply.py" "$tree" "$variant" || exit 78
  gofmt -w pkg/tools/browser/webrtc/{sound_proof_scratch.go,sound_proof_scratch_test.go,session.go,ingest.go} pkg/tools/browser/live_view_tab_audio_linux_test.go || exit 78
  sha256sum --check "$proof/three.sha256"
)
run() (
  local tree=$work/$1 log=$out/$2.log rc=0
  shift 2
  cd "$tree" || exit 78
  printf '%s\ncommand:' "$base" > "$log"
  printf ' %q' "$@" >> "$log"
  printf '\n' >> "$log"
  "$@" >> "$log" 2>&1 || rc=$?
  printf 'exit=%s\n' "$rc" >> "$log"
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$log"
  exit "$rc"
)
cmd=(go test -tags goolm,stdjson -p 1 -v -count=1 -exec 'env -u GOTMPDIR')
prepare red silent-control
red=0
run red disabled-source "${cmd[@]}" -run '^TestSoundProofSendsOpusAfterIngestRetires$/^old_100$' ./pkg/tools/browser/webrtc || red=$?
[[ $red == 1 ]] && grep -q 'actual receiver RTP packets for 100 ms' "$out/disabled-source.log" && grep -q -- '--- FAIL: TestSoundProofSendsOpusAfterIngestRetires/old_100' "$out/disabled-source.log" || { printf 'STOP: disabled source did not fail on missing RTP\n'; exit 1; }
prepare live live
run live wire-proof "${cmd[@]}" -run '^TestSoundProofSendsOpusAfterIngestRetires$' ./pkg/tools/browser/webrtc
[[ $(grep -c 'PROOF_PEER mode=' "$out/wire-proof.log") == 4 ]] || exit 1
run live browser-compile "${cmd[@]}" -run '^$' ./pkg/tools/browser
df -h /cache
