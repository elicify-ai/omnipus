#!/usr/bin/env bash
# BE2 #1094 capture evidence: lint, mutation proofs, GREEN after.
# Each step writes its own log under .lj-run/ev/ with its exit code.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev
mkdir -p "$out"
step() { # name, command...
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
}
export CGO_ENABLED=0
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step mutations python3 .lj-run/mutate-capture.py
step green-after go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestLJ|^TestBaseInterface' ./pkg/omnpkg/
