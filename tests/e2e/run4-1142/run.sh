# d28e66022f11e842a9298b3c244d5e108cdab450
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules dist; fi' EXIT
set -euo pipefail
umask 077
export UAT1142_SOURCE=/workspace/scratch/1142-local-page
export UAT1142_JOB="$UAT1142_SOURCE/tests/e2e/run4-1142"
export UAT1142_OUT=/workspace/logs/e2e-quarantine/1142/out-4
if [ -d /data/tmp ] && [ -w /data/tmp ]; then export TMPDIR=/data/tmp; else export TMPDIR=/tmp; fi
mkdir -p "$UAT1142_OUT"
if [ -e "$UAT1142_OUT/summary.log" ]; then printf 'refusing: out-4 already has runner receipts\n'; exit 1; fi
{
  printf 'TMPDIR=%s\nhostname=' "$TMPDIR"
  hostname
  printf 'nproc='
  nproc
  printf 'free -m:\n'
  free -m
  printf 'commit=d28e66022f11e842a9298b3c244d5e108cdab450\nHEAVY_SLOT=%s\n' "$HEAVY_SLOT"
  date -u
} > "$UAT1142_OUT/summary.log"
# All large or sensitive state stays outside both transport copy-back roots.
if [ -d /cache ] && [ -w /cache ]; then scratch_base=/cache; else scratch_base="$TMPDIR"; fi
export UAT1142_SCRATCH
UAT1142_SCRATCH=$(mktemp -d "$scratch_base/1142-run4.XXXXXXXX")
export UAT1142_SRC="$UAT1142_SCRATCH/source"
export npm_config_cache=/cache/npm
export CI=1
export OMNIPUS_LOG_LEVEL=debug
export OMNIPUS_LOG_FILE=''
set +e
node "$UAT1142_JOB/prepare.mjs" > "$UAT1142_OUT/prepare.log" 2>&1
rc=$?
set -e
printf '%s\n' "$rc" > "$UAT1142_OUT/prepare.exit"
if [ "$rc" -eq 0 ]; then
  cd "$UAT1142_SRC"
  set +e
  node "$UAT1142_JOB/main.mjs" > "$UAT1142_OUT/orchestrator.log" 2>&1
  rc=$?
  set -e
else
  printf 'prepare\n' > "$UAT1142_OUT/stopped-step.txt"
fi
printf '%s\n' "$rc" > "$UAT1142_OUT/job.exit"
printf 'job real exit=%s\n' "$rc" >> "$UAT1142_OUT/summary.log"
exit "$rc"
