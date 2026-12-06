# fda3061fe2e6c5387ec163666dfccddd43c64dbc
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'rc=$?; python3 -I /workspace/scratch/1519-join3/.join-1519-r66/restore.py "${attempt_out:-/workspace/logs/settings-1519/r66/out-20261206-fda3061f/trap-unstarted}" trap-restore; restore_rc=$?; if [ "$rc" -eq 0 ] && [ "$restore_rc" -ne 0 ]; then rc="$restore_rc"; fi; if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules dist; fi; exit "$rc"' EXIT
set -u
root=/workspace/scratch/1519-join3
outbase=/workspace/logs/settings-1519/r66/out-20261206-fda3061f
cd "$root" || exit 70
mkdir -p "$outbase"
attempt_out="$outbase/attempt-$(date -u +%Y%m%dT%H%M%S.%N)-$(hostname)-$$"
mkdir "$attempt_out" || exit 70
if [ -d /data/tmp ] && [ -w /data/tmp ]; then export TMPDIR=/data/tmp; else export TMPDIR=/tmp; fi
export CGO_ENABLED=0 GOTOOLCHAIN=go1.27.4 NO_COLOR=1
{
  printf "TMPDIR=%s\n" "$TMPDIR"
  printf "hostname="; hostname
  printf "nproc="; nproc
  free -m
  printf "head=fda3061fe2e6c5387ec163666dfccddd43c64dbc HEAVY_SLOT=%s started=%s\n" "$HEAVY_SLOT" "$(date -u +%FT%TZ)"
} > "$attempt_out/summary.txt" 2>&1
python3 -I /workspace/scratch/1519-join3/.join-1519-r66/proof.py "$attempt_out" > "$attempt_out/driver.log" 2>&1
job_rc=$?
printf "%s\n" "$job_rc" > "$attempt_out/script.exit"
exit "$job_rc"
