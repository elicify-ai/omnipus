# feabfb56d4e9f4063fcb15b7495afe45614151d5
if [ "$HEAVY_SLOT" != remote ]; then echo "refusing: pod-slot fallback"; exit 75; fi
trap 'if [ "$HEAVY_SLOT" = remote ]; then rm -rf node_modules dist; fi' EXIT
set -u
root=/workspace/scratch/1519-join3
out=/workspace/logs/settings-1519/merge-out-1
cd "$root" || exit 70
mkdir -p "$out"
if mkdir -p /data/tmp 2>/dev/null && [ -w /data/tmp ]; then export TMPDIR=/data/tmp; else export TMPDIR=/tmp; fi
export npm_config_cache=/cache/npm
export CGO_ENABLED=0
{
  echo "head=feabfb56d4e9f4063fcb15b7495afe45614151d5 HEAVY_SLOT=$HEAVY_SLOT TMPDIR=$TMPDIR started=$(date -u +%FT%TZ)"
  echo "marker: config.UpdateConfigFile lines in b2 boot helper (release side, expect 1): $(grep -c 'config.UpdateConfigFile' pkg/gateway/packages_b2_recovery_boot_helpers_test.go)"
  echo "spa stub: $(ls pkg/gateway/spa/index.html 2>&1)"
  go version
} > "$out/runner-start.txt" 2>&1
go build -tags goolm,stdjson ./pkg/gateway/ ./pkg/session/ ./cmd/... > "$out/go-build.log" 2>&1; b=$?; echo "$b" > "$out/go-build.exit"
go vet -tags goolm,stdjson ./pkg/gateway/ ./pkg/session/ ./cmd/... > "$out/go-vet.log" 2>&1; v=$?; echo "$v" > "$out/go-vet.exit"
npm ci > "$out/npm-ci.log" 2>&1; c=$?; echo "$c" > "$out/npm-ci.exit"
if [ "$c" -eq 0 ]; then npm run typecheck > "$out/typecheck.log" 2>&1; t=$?; else t=$c; echo "skipped: npm ci failed" > "$out/typecheck.log"; fi
echo "$t" > "$out/typecheck.exit"
echo "build=$b vet=$v npmci=$c typecheck=$t finished=$(date -u +%FT%TZ)" > "$out/summary.txt"
rc=0
for x in "$b" "$v" "$c" "$t"; do if [ "$x" -ne 0 ]; then rc=$x; break; fi; done
exit "$rc"
