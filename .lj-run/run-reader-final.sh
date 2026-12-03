#!/usr/bin/env bash
# BE2 #1094 reader part 1 gate in the main worktree (implementation already
# applied; RED is in /workspace/logs/1094/be2/reader/run2/red.log): vet x3,
# targeted GREEN, the omnpkg package tests, lint x2, mutation proofs.
# Any failing step fails the job. Logs in .lj-run/ev6/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev6
mkdir -p "$out"
failed=""
step() {
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
  [ "$code" -ne 0 ] && failed="$failed $name"
  return 0
}
export CGO_ENABLED=0
pat='^(TestLJ(CapForElement|CapsEntryLookup|CapForPackagePath|ExtractCapByListingElement|ExtractCapFromTestKind|ExtractListedTwice|ExtractRefusalOrder|ExtractEntryTypeAndCap|VerifyFile|CaptureFileKindCodeAndCap)|TestArchive_SizeCaps|TestB2ReaderCaps)'
step vet-linux go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./pkg/omnpkg/
step green go test -p 1 -tags goolm,stdjson -count=1 -v -run "$pat" ./pkg/omnpkg/
step green-package go test -p 1 -tags goolm,stdjson -count=1 ./pkg/omnpkg/
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step lint-windows env GOOS=windows golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step mutations python3 .lj-run/mutate-reader.py
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL STEPS PASSED"
