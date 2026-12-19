#!/usr/bin/env bash
# Run one exact, named package selection. The caller captures heavy's receipt.
set -u
package=$1
names=$2
printf 'command: CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -v -run %q %q\n' "$names" "$package"
printf 'platform: '
go env GOOS GOARCH
CGO_ENABLED=0 go test -tags goolm,stdjson -p 1 -count=1 -v -run "$names" "$package"
status=$?
printf 'test_exit=%s\n' "$status"
exit "$status"
