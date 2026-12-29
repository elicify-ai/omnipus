#!/usr/bin/env bash
set -euo pipefail
source_file=pkg/tools/browser/passkey_prompt_test.go
[[ -f $source_file && -f zz-job/frame.go ]]
mode=${1:?job mode required}
chrome=$(command -v chromium-browser || command -v google-chrome)
"$chrome" --version
go version
sha256sum "$source_file"
export OMNIPUS_BROWSER_TEST_CHROME="$chrome" OMNIPUS_BROWSER_E2E=1 CGO_ENABLED=0
export GOTMPDIR=$(mktemp -d "${RUNNER_TEMP:-/tmp}/frame-build.XXXXXX")
filter='^TestBrowserPasskeyPrompt$/^cross_site_frame$'
args=(go test -p 1 -tags goolm,stdjson,s1seams -v -timeout=22m -exec 'env -u GOTMPDIR' -run "$filter")
if [[ $mode == repeat ]]; then
  args+=(-count=20)
else
  case $mode in
    raw) export FRAME_RECEIPT_MODE=raw; rounds=40; replacement=frame.go; original=$source_file ;;
    agent-early|agent-ready) export FRAME_RECEIPT_MODE="$mode"; rounds=20; replacement=frame.go; original=$source_file ;;
    without) rounds=20; replacement=tabs.go; original=pkg/tools/browser/manager_tabs.go ;;
    *) printf 'invalid mode %s\n' "$mode" >&2; exit 64 ;;
  esac
  sha256sum "zz-job/$replacement"
  overlay=$(mktemp "${RUNNER_TEMP:-/tmp}/frame-overlay.XXXXXX.json")
  python3 -I -c 'from pathlib import Path; import json,sys; p,old,new=sys.argv[1:]; Path(p).write_text(json.dumps({"Replace":{str(Path(old).resolve()):str(Path(new).resolve())}}))' "$overlay" "$original" "zz-job/$replacement"
  args+=(-overlay "$overlay" -count="$rounds")
fi
args+=(./pkg/tools/browser)
printf 'COMMAND'; printf ' %q' "${args[@]}"; printf '\n'
set +e
"${args[@]}"
rc=$?
set -e
printf 'TEST exit=%d\n' "$rc"
exit "$rc"
