#!/usr/bin/env bash
# B5-19 gateway half, authorH2. One remote heavy job; no local retry.
[ "${HEAVY_SLOT:-}" = remote ] || { printf 'STOP: remote required; HEAVY_SLOT=%s\n' "${HEAVY_SLOT:-unset}"; exit 97; }
cd /workspace/wt/a-1094-authorH2 || exit 98
set -u
set -o noclobber
G=/workspace/wt/a-1094-authorH2/.b519-gate-1
mkdir -p "$G"
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64
printf 'HEAVY_SLOT=%s\nstart=%s\n' "$HEAVY_SLOT" "$(date -u +%FT%TZ)"
go version
hostname
# The authorized SPA compile stub, matching /workspace/logs/1094/begfix/gate-1.sh.
mkdir -p pkg/gateway/spa/assets
if [ ! -e pkg/gateway/spa/index.html ]; then printf '<!doctype html>\n' > pkg/gateway/spa/index.html; fi
if [ ! -e pkg/gateway/spa/assets/.keep ]; then touch pkg/gateway/spa/assets/.keep; fi
fail=0
run() {
  local name=$1
  shift
  printf 'COMMAND %s:' "$name"
  printf ' %q' "$@"
  printf '\n'
  "$@" > "$G/$name.log" 2>&1
  local code=$?
  printf '%s\n' "$code" > "$G/$name.exit"
  printf 'EXIT %s=%s\n' "$name" "$code"
  if [ "$code" -ne 0 ]; then fail=1; fi
}
run gofmt gofmt -w pkg/gateway/packages_b519_harness_test.go pkg/gateway/packages_b519_channels_test.go pkg/gateway/packages_b519_routes_test.go pkg/omnpkg/kind_memory_sidechannel_linux_test.go
sha256sum pkg/gateway/packages_b519_harness_test.go pkg/gateway/packages_b519_channels_test.go pkg/gateway/packages_b519_routes_test.go pkg/omnpkg/kind_memory_sidechannel_linux_test.go > "$G/source-sha256.txt"
run vet-linux go vet -tags goolm,stdjson -p 1 ./pkg/gateway/ ./pkg/omnpkg/
run lint-version golangci-lint version
run lint-own-files golangci-lint run --build-tags=goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 --new-from-patch=.b519-gate-1/test-files-1.patch ./pkg/gateway/ ./pkg/omnpkg/
run gateway-tests go test -tags goolm,stdjson -p 1 -count=1 -v -run '^TestB519(GatewayMemorySideChannels|CanaryScannerPositiveControl)$' ./pkg/gateway/
run replaced-placeholder-parent go test -tags goolm,stdjson -p 1 -count=1 -v -run '^TestB5H(MemorySideChannels|CanaryScannerPositiveControl)$' ./pkg/omnpkg/
sha256sum pkg/gateway/packages_b519_harness_test.go pkg/gateway/packages_b519_channels_test.go pkg/gateway/packages_b519_routes_test.go pkg/omnpkg/kind_memory_sidechannel_linux_test.go > "$G/final-source-sha256.txt"
printf 'end=%s\nRAW_GATE_EXIT=%s\n' "$(date -u +%FT%TZ)" "$fail"
exit "$fail"
