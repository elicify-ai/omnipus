#!/bin/bash
set -uo pipefail
part=${1:?part required}
root=$PWD
echo "== pwd =="; pwd
echo "== disk before =="; df -h /tmp 2>/dev/null | tail -4 || true

TMPROOT=$(mktemp -d "${RUNNER_TEMP:-/tmp}/h3-build.XXXXXX")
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
  PLAYWRIGHT_BROWSERS_PATH=/cache/teamb-pw npx --yes playwright install chromium >/dev/null 2>&1 || true
  C=$(pick_chrome || true)
fi
[ -n "${C:-}" ] && [ -x "$C" ] || { echo "no chrome found"; exit 96; }
B=$(mktemp -d "$TMPROOT/bin.XXXXXX")
ln -s "$C" "$B/google-chrome"
unset OMNIPUS_BROWSER_TEST_CHROME CI
export PATH="$B:$PATH" OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0
echo "== toolchain =="
go version
echo "chrome: $C"
"$C" --version
echo "tree-pwd: $root"
echo "git-head: $(git rev-parse HEAD 2>/dev/null || echo no-git-metadata)"

find pkg/tools/browser -maxdepth 1 -type f -name '*.go' -print0 | sort -z | xargs -0 sha256sum > /tmp/tree-before-h3.sha
echo "== fault copy hashes =="
( cd zz-job/h3 && sha256sum f*.go run.sh )
echo "== original file hashes (subset) =="
sha256sum pkg/tools/browser/manager_lifecycle_fencing.go pkg/tools/browser/manager_tabs.go \
  pkg/tools/browser/manager_click_tabs.go pkg/tools/browser/manager_tab_return_guard_test.go \
  pkg/tools/browser/audit.go pkg/tools/browser/tabs.go pkg/tools/browser/tool_texts.go

f=0
t() {
  local n=$1 want=$2; shift 2
  local lf; lf=$(mktemp /tmp/h3-run.XXXXXX.log)
  echo "BEGIN $n"
  "$@" >"$lf" 2>&1
  local rc=$?
  cat "$lf"
  local sk; sk=$(grep -c -- '--- SKIP' "$lf" || true)
  echo "SKIPCOUNT $n=$sk"
  echo "END $n exit=$rc want=$want"
  if [ "$want" = 0 ] && [ "$rc" != 0 ]; then f=1; fi
  if [ "$want" = 1 ] && [ "$rc" != 1 ]; then f=1; fi
  return 0
}

A=(go test -p 1 -tags goolm,stdjson,s1seams -timeout=20m -exec 'env -u GOTMPDIR' -v -count=1)

mkoverlay() {
  local out; out=$(mktemp /tmp/h3-ovl.XXXXXX.json)
  python3 -I -c 'from pathlib import Path; import json,sys; out,old,new=sys.argv[1:]; Path(out).write_text(json.dumps({"Replace":{str(Path(old).resolve()):str(Path(new).resolve())}}))' \
    "$out" "$root/$1" "zz-job/h3/$2"
  echo "$out"
}

run_fault() {
  local n=$1 orig=$2 copy=$3 testname=$4
  local ov; ov=$(mkoverlay "$orig" "$copy")
  echo "OVERLAY $n: $(cat "$ov")"
  t "fault-$n" 1 "${A[@]}" -overlay "$ov" -run "^(${testname})$" ./pkg/tools/browser/
}

t vet 0 go vet -p 1 -tags goolm,stdjson,s1seams ./pkg/tools/browser/

case "$part" in
  green)
    names='^(TestLifecycleReaperSkipsBusyTargetWithoutBlocking|TestClickTabsPreservesFreshAndMixedAdoptionReporting|TestClickTabsReportsCompletedPassiveAdoption|TestExecute_OpenTab_RealChromium_OpensBlankTab|TestListTabs_DelegatesAndNeverReturnsSilentEmpty|TestListTabs_SourceGuardRecognizesOnlySilentEmptyResult|TestAudit_WriteClassSetMatchesLeaseAndAuditCallSites|TestOperatorTakeover_ListingOnlyNamesDrivableTabs|TestToolDescriptions_NoFalseSharedClaim)$'
    t green 0 "${A[@]}" -run "$names" ./pkg/tools/browser/
    ;;
  half1)
    run_fault f01 pkg/tools/browser/manager_lifecycle_fencing.go f01-lifecycle-fencing.go TestLifecycleReaperSkipsBusyTargetWithoutBlocking
    run_fault f02 pkg/tools/browser/manager_tabs.go f02-reconcile-listed.go TestClickTabsPreservesFreshAndMixedAdoptionReporting
    run_fault f03 pkg/tools/browser/manager_click_tabs.go f03-click-tabs.go TestClickTabsReportsCompletedPassiveAdoption
    run_fault f04 pkg/tools/browser/manager_tabs.go f04-manager-tabs-open.go TestExecute_OpenTab_RealChromium_OpensBlankTab
    run_fault f05 pkg/tools/browser/manager_tabs.go f05-manager-tabs-list.go TestListTabs_DelegatesAndNeverReturnsSilentEmpty
    ;;
  half2)
    run_fault f06 pkg/tools/browser/manager_tab_return_guard_test.go f06-tab-return-guard.go TestListTabs_SourceGuardRecognizesOnlySilentEmptyResult
    run_fault f07 pkg/tools/browser/audit.go f07-audit.go TestAudit_WriteClassSetMatchesLeaseAndAuditCallSites
    run_fault f08 pkg/tools/browser/tabs.go f08-tabs-wire.go TestOperatorTakeover_ListingOnlyNamesDrivableTabs
    run_fault f09 pkg/tools/browser/tool_texts.go f09-tool-texts.go TestToolDescriptions_NoFalseSharedClaim
    ;;
  *) echo "invalid part: $part" >&2; exit 64 ;;
esac

find pkg/tools/browser -maxdepth 1 -type f -name '*.go' -print0 | sort -z | xargs -0 sha256sum > /tmp/tree-after-h3.sha
if cmp -s /tmp/tree-before-h3.sha /tmp/tree-after-h3.sha; then echo "tree unchanged"; else echo "tree CHANGED"; f=1; fi
echo "== disk after =="; df -h /tmp 2>/dev/null | tail -4 || true
echo "FINAL failed=$f"
exit $f
