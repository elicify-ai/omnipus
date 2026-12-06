# cedaf7df1778dd6d047b7dc9b064cec1601a863f
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules dist; fi' EXIT
set -u
root=/workspace/scratch/1519-join3
out=/workspace/logs/settings-1519/merge-out-2
cd "$root" || exit 70
mkdir -p "$out"
if mkdir -p /data/tmp 2>/dev/null && [ -w /data/tmp ]; then export TMPDIR=/data/tmp; else export TMPDIR=/tmp; fi
export CGO_ENABLED=0
{
  echo "head=cedaf7df1778dd6d047b7dc9b064cec1601a863f HEAVY_SLOT=$HEAVY_SLOT TMPDIR=$TMPDIR started=$(date -u +%FT%TZ)"
  echo "marker: browser_sessions test files in pkg/gateway (expect 16): $(ls pkg/gateway/browser_sessions_*_test.go | wc -l)"
  echo "spa stub: $(ls pkg/gateway/spa/index.html 2>&1)"
  go version
} > "$out/runner-start.txt" 2>&1
go vet -tags goolm,stdjson ./pkg/gateway/ > "$out/go-vet.log" 2>&1; v=$?; echo "$v" > "$out/go-vet.exit"
echo "vet=$v finished=$(date -u +%FT%TZ)" > "$out/summary.txt"
exit "$v"
