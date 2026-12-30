#!/usr/bin/env bash
set -euo pipefail
[[ ${HEAVY_SLOT:-} == remote ]] || { printf 'UNMEASURED replay requires a Fly build runner\n' >&2; exit 2; }
kit=$(cd -- "$(dirname -- "$0")" && pwd -P)
prior=$1
[[ $prior =~ ^/cache/1125-webkit-smoke\.[[:alnum:]]+$ && -O $prior && ! -L $prior ]] || exit 2
printf 'PRIOR-ATTEMPT separate from the new smoke sample\n'
previous_rc=0
python3 -I "$kit/report.py" repeat 1.61.1 1 "$prior/run/r01-1.61.1" "$prior/base" 1 || previous_rc=$?
printf 'PRIOR-ATTEMPT classifier_exit=%d\n' "$previous_rc"
exec bash "$kit/run.sh" smoke "$prior"
