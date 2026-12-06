#!/usr/bin/env bash
set -u
T=/workspace/scratch/l4-redirect-end
COPY=/workspace/scratch/l6-mutant-681876638-r2
O=$T/.reaim/out-2/attempt-2
if [ -e "$O" ]; then printf 'refusing to reuse existing output folder %s\n' "$O"; exit 98; fi
mkdir -p "$O"
cd "$T" || exit 98
START=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h \
  --output "$O" --sync "$COPY" bash "$T/.reaim/l6-r2-run-proof.sh" \
  > "$O/heavy.log" 2>&1 &
HPID=$!
printf 'start %s heavy_capped_pid=%s\n' "$START" "$HPID" > "$O/start.txt"
wait "$HPID"
code=$?
printf '%s\n' "$code" > "$O/heavy.exit"
