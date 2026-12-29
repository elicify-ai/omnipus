#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == remote && ${ALONE:-} == 1 ]] || { printf 'STOP: remote compile slot required\n'; exit 78; }
root=$(pwd -P)
exec 8>/cache/teamc-e2e.lock
flock -n 8 || { printf 'STOP: same machine already has a browser job\n'; exit 78; }
work=$(mktemp -d /cache/lv-cause-compile.XXXXXXXX)
exec bash "$root/.proof-cause-01/build.sh" preflight "$root" "$work"
