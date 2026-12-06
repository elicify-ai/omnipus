#!/usr/bin/env bash
# Prepared only. Run inside detached tmux -c /workspace/scratch/l4-redirect-end
# ONLY after the lead has actually issued GO l4-r7; this argument is not approval.
set -u
T=/workspace/scratch/l4-redirect-end
O=$T/.reaim/out-3
SHA=7788c035b702de29d1e24d23ed5ae65ce1449c22
if [ "${1:-}" != 'GO l4-r7' ]; then printf 'refusing: lead GO l4-r7 required\n'; exit 64; fi
cd "$T" || exit 98
HEAD=$(git rev-parse HEAD) || exit 98
if [ "$HEAD" != "$SHA" ]; then printf 'refusing: prepared head changed: %s\n' "$HEAD"; exit 98; fi
if [ -e "$O" ]; then printf 'refusing to reuse existing output folder %s\n' "$O"; exit 98; fi
mkdir -p "$O" || exit 98
START=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h --output "$O" bash "$T/.reaim/l4-r7-run.sh" > "$O/heavy.log" 2>&1 &
HPID=$!
printf 'start %s heavy_capped_pid=%s\n' "$START" "$HPID" > "$O/start.txt"
wait "$HPID"
code=$?
printf '%s\n' "$code" > "$O/heavy.exit"
exit "$code"
