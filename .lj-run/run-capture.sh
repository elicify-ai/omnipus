#!/usr/bin/env bash
# RED on the stubs, then GREEN with the implementation from .lj-run/impl.
# Logs go to .lj-run/out (copied back by heavy).
cd "$(dirname "$0")/.." || exit 1
out=.lj-run/out
mkdir -p "$out"
export CGO_ENABLED=0
pat='^TestLJ(Capture|PrivateStore|CapsBundleWide)'

go test -tags goolm,stdjson -count=1 -p 1 -v -run "$pat" ./pkg/omnpkg/ > "$out/red-test.log" 2>&1
echo "red test exit=$?" >> "$out/red-test.log"

cp .lj-run/impl/capture.go .lj-run/impl/private_store.go .lj-run/impl/caps.go .lj-run/impl/stable_read.go pkg/omnpkg/

go vet -tags goolm,stdjson ./pkg/omnpkg/ > "$out/green-vet.log" 2>&1
echo "vet exit=$?" >> "$out/green-vet.log"
for os in windows darwin; do
	GOOS=$os go vet -tags goolm,stdjson ./pkg/omnpkg/ > "$out/green-vet-$os.log" 2>&1
	echo "vet $os exit=$?" >> "$out/green-vet-$os.log"
done
go test -tags goolm,stdjson -count=1 -p 1 -v -run "$pat|^TestLJ|^TestBaseInterface" ./pkg/omnpkg/ > "$out/green-test.log" 2>&1
echo "green test exit=$?" >> "$out/green-test.log"
