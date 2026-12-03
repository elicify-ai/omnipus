#!/usr/bin/env bash
# BE2 #1094 capture part 2 (rooted no-follow): RED on stubs, then the
# implementation from .lj-run/impl2, vet on three systems, GREEN, lint,
# mutation proofs, GREEN after. Logs in .lj-run/ev2/ with exit codes.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev2
mkdir -p "$out"
step() { # name, command...
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
}
export CGO_ENABLED=0
pat='^TestLJ(Rooted|CaptureFileIn|StableReadInRoot|ListDirIn)'
step red go test -p 1 -tags goolm,stdjson -count=1 -v -run "$pat" ./pkg/omnpkg/
cp .lj-run/impl2/capture.go .lj-run/impl2/stable_read.go .lj-run/impl2/stable_open_unix.go .lj-run/impl2/stable_open_windows.go pkg/omnpkg/
step vet-linux go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./pkg/omnpkg/
step green go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestLJ|^TestBaseInterface' ./pkg/omnpkg/
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step lint-windows env GOOS=windows golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step mutations python3 .lj-run/mutate-rooted.py
step green-after go test -p 1 -tags goolm,stdjson -count=1 -run '^TestLJ|^TestBaseInterface' ./pkg/omnpkg/
