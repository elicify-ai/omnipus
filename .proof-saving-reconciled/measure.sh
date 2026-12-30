#!/usr/bin/env bash
set -euo pipefail
binary=$1
job=$2
shift 2
home=$(mktemp -d "$job/home-XXXXXXXX")
export COUNT_HOME="$home" COUNT_RESULT="$job/events.jsonl"
export HOME="$home/process-home" TMPDIR="$home/process-tmp"
export OMNIPUS_HOME="$HOME/ambient-omnipus" OMNIPUS_BEARER_TOKEN=""
export GOMAXPROCS=2
printf 'binary=%s\nCOUNT_HOME=%s\nCOUNT_RESULT=%s\n' "$binary" "$COUNT_HOME" "$COUNT_RESULT"
mkdir -p "$HOME" "$TMPDIR"
for key in COUNT_SIZES COUNT_AGENTS COUNT_CALLS COUNT_REPEATS COUNT_DIAG; do printf '%s=%s\n' "$key" "${!key-}"; done
printf 'initial load: '; uptime
if command -v ps >/dev/null 2>&1; then
  ps -axo pid,pcpu,comm | python3 -I -c 'import sys; a=sys.stdin.read().splitlines(); print(a[0] if a else "");print("\n".join(sorted(a[1:],key=lambda s: float(s.split()[1]),reverse=True)[:10]))' || true
fi
(
 while :; do
   date -u +%FT%TZ
   uptime
   if command -v ps >/dev/null 2>&1; then
     ps -axo pid,pcpu,comm | python3 -I -c 'import sys; a=sys.stdin.read().splitlines(); print(a[0] if a else "");print("\n".join(sorted(a[1:],key=lambda s: float(s.split()[1]),reverse=True)[:10]))' || true
   fi
   sleep 10
 done
) > "$job/load.log" 2>&1 &
watcher=$!
trap 'kill "$watcher" 2>/dev/null || :; wait "$watcher" 2>/dev/null || :' EXIT
timeout_secs=${CELL_TIMEOUT:-2700}
set +e
if command -v timeout >/dev/null 2>&1; then
  timeout --signal=QUIT --kill-after=30s "${timeout_secs}s" "$binary" -test.run '^TestCountToolPath$' -test.count 1 -test.v -test.timeout 4h "$@"
  rc=$?
else
  "$binary" -test.run '^TestCountToolPath$' -test.count 1 -test.v -test.timeout 4h "$@"
  rc=$?
fi
set -e
printf 'final load: '; uptime
printf 'count.test exit=%s\n' "$rc"
exit "$rc"
