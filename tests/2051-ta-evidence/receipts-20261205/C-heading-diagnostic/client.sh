# bac363a91e01b2641fc7f44608b0c90bbe3aed85
set -u
JOB=/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic
printf 'bac363a91e01b2641fc7f44608b0c90bbe3aed85\n' > "$JOB/client.log"
date -u +%FT%TZ > "$JOB/client.started"
/workspace/logs/bin/heavy-capped --local --timeout 6h bash "$JOB/run.sh" >> "$JOB/client.log" 2>&1
rc=$?
printf '%s\n' "$rc" > "$JOB/client.exit"
date -u +%FT%TZ > "$JOB/client.finished"
exit "$rc"
