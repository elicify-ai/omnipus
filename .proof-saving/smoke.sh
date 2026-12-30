#!/usr/bin/env bash
set -euo pipefail
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
commit=${1:-}
if [[ -z "$commit" ]]; then
  printf 'usage: bash .proof-saving/smoke.sh <commit>\n' >&2
  exit 2
fi
export CELL_TIMEOUT=${CELL_TIMEOUT:-600}
exec bash "$script_dir/run.sh" "$commit" smoke
