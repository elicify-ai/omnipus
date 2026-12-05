# 35e934e791295239c6095ad899e677d1ffe169f0
set -u
JOB=/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B
printf '35e934e791295239c6095ad899e677d1ffe169f0\nretry_of=remote-admission-only attempt1 (zero product commands)\n' > "$JOB/client-attempt2.log"
date -u +%FT%TZ > "$JOB/client-attempt2.started"
/workspace/logs/bin/heavy-capped --timeout 6h bash "$JOB/run.sh" >> "$JOB/client-attempt2.log" 2>&1
rc=$?
printf '%s\n' "$rc" > "$JOB/client-attempt2.exit"
date -u +%FT%TZ > "$JOB/client-attempt2.finished"
exit "$rc"
