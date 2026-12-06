#!/usr/bin/env bash
set -u
out=/workspace/logs/settings-1519/r66/out-20261206-fda3061f
root=/workspace/scratch/1519-join3
if [ "${R66_GO_1519:-}" != 1 ]; then printf "HELD: require actual GO 1519-r66, not a preflight\n" >&2; exit 78; fi
test "$(git -C "$root" rev-parse HEAD)" = fda3061fe2e6c5387ec163666dfccddd43c64dbc || exit 70
test -z "$(git -C "$root" status --porcelain --untracked-files=no)" || exit 70
test ! -e "$out/start.txt" && test ! -e "$out/heavy.exit" || exit 70
cd "$root" || exit 70
sha256sum -c /workspace/scratch/1519-join3/.join-1519-r66/inputs.sha256 > "$out/input-check.log" 2>&1
input_rc=$?; printf "%s\n" "$input_rc" > "$out/input-check.exit"
if [ "$input_rc" -ne 0 ]; then exit "$input_rc"; fi
HEAVY_RETRY75=20 /workspace/logs/bin/heavy-capped --timeout 6h --output "$out" bash /workspace/scratch/1519-join3/.join-1519-r66/run.sh > "$out/heavy.log" 2>&1 &
pid=$!
printf "%s heavy-capped_pid=%s head=fda3061fe2e6c5387ec163666dfccddd43c64dbc\n" "$(date -u +%FT%TZ)" "$pid" > "$out/start.txt"
wait "$pid"; rc=$?
printf "%s\n" "$rc" > "$out/heavy.exit"
printf "finished=%s wrapper_exit=%s\n" "$(date -u +%FT%TZ)" "$rc" > "$out/finished.txt"
exit "$rc"
