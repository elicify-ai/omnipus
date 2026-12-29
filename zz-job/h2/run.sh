#!/bin/bash
set -uo pipefail
PART=${1:?part: green|faults-a|faults-b}
H=$PWD/zz-job/h2
[ -d "$H" ] || { echo "missing $H (pwd=$PWD)"; exit 98; }
[ -f pkg/tools/browser/page_change.go ] || { echo "wrong cwd: $PWD"; exit 97; }
echo "slot=${HEAVY_SLOT-unknown} pwd=$PWD"
[ "${HEAVY_SLOT-}" = github ] || { echo "not a GitHub job; exiting without running"; exit 96; }
echo "== disk before =="
df -h /tmp 2>/dev/null | tail -4 || true
TMPROOT=$(mktemp -d "${RUNNER_TEMP:-/tmp}/h2-build.XXXXXX")
export GOTMPDIR="$TMPROOT/gotmp"
mkdir -p "$GOTMPDIR" pkg/gateway/spa
touch pkg/gateway/spa/index.html
pick_chrome() {
  local n p c
  for n in google-chrome google-chrome-stable chromium-browser chromium; do
    p=$(command -v "$n" 2>/dev/null || true)
    if [ -n "$p" ] && "$p" --version >/dev/null 2>&1; then echo "$p"; return 0; fi
  done
  c=$(ls -d /cache/teamb-pw/chromium-*/chrome-linux*/chrome 2>/dev/null | tail -1)
  if [ -n "${c:-}" ] && "$c" --version >/dev/null 2>&1; then echo "$c"; return 0; fi
  return 1
}
C=$(pick_chrome || true)
if [ -z "${C:-}" ]; then
  PLAYWRIGHT_BROWSERS_PATH="$TMPROOT/pw" npx --yes playwright install chromium >/dev/null 2>&1 || true
  C=$(pick_chrome || true)
fi
[ -n "${C:-}" ] && [ -x "$C" ] || { echo "no chrome found"; exit 96; }
B=$(mktemp -d "$TMPROOT/bin.XXXXXX")
ln -s "$C" "$B/google-chrome"
unset OMNIPUS_BROWSER_TEST_CHROME CI
export PATH="$B:$PATH" OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0
go version
echo "chrome: $C"
"$C" --version
git rev-parse HEAD 2>/dev/null || echo "no git metadata on runner (tree content 61d4346dbd pkg/tests; worktree commit 109e3f33a8d1)"
SRC="page_change.go tool_click.go tools_steps.go form_fill.go pointer.go manager_live_commands.go key.go manager_tabs.go"
echo "== tree hashes before =="
for src in $SRC; do sha256sum pkg/tools/browser/$src; done > "$TMPROOT/before.sha"
cat "$TMPROOT/before.sha"
echo "== fault files hashes =="
( cd "$H" && sha256sum run.sh fault-*.go )
O=$(mktemp -d "$TMPROOT/ov.XXXXXX")
mk(){ local name=$1 src=$2; printf '{"Replace":{"%s/pkg/tools/browser/%s":"%s/fault-%s.go"}}\n' "$PWD" "$src" "$H" "$name" > "$O/$name.json"; }
mk newpage-takeover page_change.go
mk newtab-url tool_click.go
mk steps-stop tools_steps.go
mk typed-count form_fill.go
mk drag-letgo pointer.go
mk stop-wait manager_live_commands.go
mk chat-tabset key.go
mk open-close manager_tabs.go
echo "== overlays =="
cat "$O"/*.json
f=0
t(){ local n=$1 want=$2; shift 2; echo "BEGIN $n"; "$@"; local rc=$?; echo "END $n exit=$rc want=$want"; { [ $want = 0 ] && [ $rc != 0 ]; } && f=1; { [ $want = 1 ] && [ $rc != 1 ]; } && f=1; return 0; }
A=(go test -p 1 -tags goolm,stdjson,s1seams -timeout=30m -exec 'env -u GOTMPDIR' -v -count=1)
ALL='^(TestNewPage_14_S050_44_TakingWheelDoesNotNameReceipt|TestNewPage_11_S050_41_NewTabKeepsItsOwnFields|TestParity_S049_6_StepsStopBetweenSteps|TestParity_S049_1_TypingStopsBetweenLetters|TestParity_S049_2_DragStopsAndLetsGo|TestStopWhileBrowserStarts_EveryToolEndsWithinASecond|TestParity_S017_16_TwoChatsSameAgentIsolated|TestOpenTab_AddressOfTheOpenedPage)$'
mf(){ local tag=$1 test=$2; t "vet-$tag" 0 go vet -p 1 -tags goolm,stdjson,s1seams -overlay "$O/$tag.json" ./pkg/tools/browser/; t "fault-$tag" 1 "${A[@]}" -overlay "$O/$tag.json" -run "^($test)$" ./pkg/tools/browser/; }
case "$PART" in
green)
  t vet 0 go vet -p 1 -tags goolm,stdjson,s1seams ./pkg/tools/browser/
  t green 0 "${A[@]}" -run "$ALL" ./pkg/tools/browser/
  ;;
faults-a)
  mf newpage-takeover TestNewPage_14_S050_44_TakingWheelDoesNotNameReceipt
  mf newtab-url TestNewPage_11_S050_41_NewTabKeepsItsOwnFields
  mf steps-stop TestParity_S049_6_StepsStopBetweenSteps
  mf typed-count TestParity_S049_1_TypingStopsBetweenLetters
  ;;
faults-b)
  mf drag-letgo TestParity_S049_2_DragStopsAndLetsGo
  mf stop-wait TestStopWhileBrowserStarts_EveryToolEndsWithinASecond
  mf chat-tabset TestParity_S017_16_TwoChatsSameAgentIsolated
  mf open-close TestOpenTab_AddressOfTheOpenedPage
  ;;
*) echo "unknown part $PART"; exit 95;;
esac
echo "== tree hashes after =="
for src in $SRC; do sha256sum pkg/tools/browser/$src; done > "$TMPROOT/after.sha"
diff "$TMPROOT/before.sha" "$TMPROOT/after.sha" && echo "tree unchanged" || f=1
echo "== disk after =="
df -h /tmp 2>/dev/null | tail -4 || true
echo "FINAL failed=$f"
exit $f
