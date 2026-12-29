#!/usr/bin/env bash
set -euo pipefail
K=zz-job
P=pkg/tools/browser/passkey_prompt_test.go
[[ $PWD == /workspace/scratch/passkey-live-view-vet && -f $P ]]
sha256sum "$P" "$K/passkey_prompt_test.go"
go version
export CGO_ENABLED=0
export GOTMPDIR=$(mktemp -d "${RUNNER_TEMP:-/tmp}/frame-vet.XXXXXX")
O=$(mktemp "${RUNNER_TEMP:-/tmp}/frame-vet-overlay.XXXXXX.json")
python3 -I -c 'from pathlib import Path; import json,sys; p,old,new=sys.argv[1:]; Path(p).write_text(json.dumps({"Replace":{str(Path(old).resolve()):str(Path(new).resolve())}}))' "$O" "$P" "$K/passkey_prompt_test.go"
args=(go vet -p 1 -tags goolm,stdjson,s1seams -overlay "$O" ./pkg/tools/browser)
printf 'COMMAND'; printf ' %q' "${args[@]}"; printf '\n'
set +e
"${args[@]}"
rc=$?
set -e
printf 'VET exit=%d\n' "$rc"
exit "$rc"
