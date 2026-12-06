#!/usr/bin/env bash
set -u
T=/workspace/scratch/l4-redirect-end
OLD=/workspace/scratch/l4-ho3-reaim-old-d161f562
O=$T/.reaim/out-1
mkdir -p "$O"
cd "$T" || exit 98
START=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h \
  --output "$O" --sync "$OLD" bash "$T/.reaim/run-proof.sh" \
  > "$O/heavy.log" 2>&1 &
HPID=$!
printf 'start %s heavy_capped_pid=%s\n' "$START" "$HPID" > "$O/start.txt"
wait "$HPID"
code=$?
printf '%s\n' "$code" > "$O/heavy.exit"
