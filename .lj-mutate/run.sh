#!/usr/bin/env bash
# BE2 #1094 evidence run: GREEN, vet (3 OS), lint, mutation proofs, GREEN again.
# Each step writes its own log under .lj-mutate/out/ with its exit code.
set -u
cd "$(dirname "$0")/.."
out=.lj-mutate/out
mkdir -p "$out"
step() { # name, command...
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
}
export CGO_ENABLED=0
step green-agentstore go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestLJCaptureForExport' ./pkg/agentstore/
step green-omnpkg go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestLJ' ./pkg/omnpkg/
step vet-linux go vet -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/agentstore/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./pkg/omnpkg/
if command -v golangci-lint >/dev/null; then
  step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/ ./pkg/agentstore/
else
  echo "golangci-lint not installed" > "$out/lint.log"; echo "lint exit=127 (not installed)"
fi
step mutations python3 .lj-mutate/mutate.py
step green-omnpkg-after go test -p 1 -tags goolm,stdjson -count=1 -run '^TestLJ' ./pkg/omnpkg/
step green-agentstore-after go test -p 1 -tags goolm,stdjson -count=1 -run '^TestLJCaptureForExport' ./pkg/agentstore/
