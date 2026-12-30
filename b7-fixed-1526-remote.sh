#!/usr/bin/env bash
set -u
printf 'ADMISSION slot=%s ALONE=%s\n' "${HEAVY_SLOT:-unset}" "${ALONE:-unset}"
[[ ${HEAVY_SLOT:-} == remote ]] || exit 77
manifest=b7-fixed-1526.sha256
printf '%s\n' 'RUNNER PRETEST SHA256'
sha256sum "$manifest" && sha256sum --check "$manifest" || exit 78
go version && df -h /tmp /cache && mkdir -p /cache/gotmp || exit 79
printf '%s\n' 'STEP exact fixed Stop first proof'
export GOTMPDIR=/cache/gotmp
env CGO_ENABLED=1 go test -p 1 -race -count=1 -tags goolm,stdjson -exec 'env -u GOTMPDIR' -v -run '^TestWSStopExpiry_(ArchiveAlreadyHeld_StillEscalatesAndEndsOldTurn|StopArmedBeforeArchiveHold_EndsOldTurn)$' ./pkg/gateway/
code=$?
printf 'GO_EXIT=%s\nRUNNER POSTTEST SHA256\n' "$code"
sha256sum --check "$manifest"
post=$?
printf 'RUNNER_POST_EXIT=%s\n' "$post"
df -h /tmp /cache
(( post == 0 )) || exit 78
exit "$code"
