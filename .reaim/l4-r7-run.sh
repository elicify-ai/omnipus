# 7788c035b702de29d1e24d23ed5ae65ce1449c22
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules dist; fi' EXIT
set -u
L4_R7_TMP_PROBE=$([ -w /data/tmp ] && echo W)
if [ "$L4_R7_TMP_PROBE" = W ]; then
  export TMPDIR=/data/tmp
else
  export TMPDIR=/tmp
  L4_R7_TMP_PROBE='/data/tmp not writable; fallback /tmp'
fi
export L4_R7_TMP_PROBE
printf '%s\n' "$L4_R7_TMP_PROBE"
export CGO_ENABLED=0
python3 -I /workspace/scratch/l4-redirect-end/.reaim/l4-r7-proof.py 7788c035b702de29d1e24d23ed5ae65ce1449c22
job_rc=$?
exit "$job_rc"
