#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]] || { printf 'STOP: a remote build slot with ALONE=1 is required\n'; exit 78; }
root=$(pwd -P)
exec 8>/cache/teamc-e2e.lock
flock -n 8 || { printf 'STOP: same machine already has a browser job\n'; exit 78; }
work=$(mktemp -d /cache/lv-timing-b-compile.XXXXXXXX)
exec bash "$root/.proof-timing-b-01/build.sh" preflight "$root" "$work" "$@"
