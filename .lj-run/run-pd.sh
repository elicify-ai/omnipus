#!/usr/bin/env bash
# BE2 #1094 payload_disk.go (DLJ-18, DLJ-7): RED on stubs with a check that
# every new test failed, then the implementation, vet x3, GREEN, the omnpkg
# package tests, lint x2, mutation proofs. Any non-RED failing step fails the
# job. Logs in .lj-run/ev7/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev7
r1=.lj-run/r1
mkdir -p "$out"
failed=""
step() {
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
  [ "$name" != red ] && [ "$code" -ne 0 ] && failed="$failed $name"
  return 0
}
redcheck() { # every new test must show --- FAIL in the RED log
  local missing=""
  for t in TestLJDiskPayloadReadsListedFiles TestLJDiskPayloadVerifyAllCatchesChange \
    TestLJDiskPayloadSameSizeChange TestLJDiskPayloadGrownFileFailsEarly \
    TestLJDiskPayloadPrefixReaderCannotPass TestLJDiskPayloadMissingOrReplaced \
    TestLJDiskPayloadVerifyAllCancelled TestLJVerifyChecksKindsOnDisk; do
    if grep -q -- "--- FAIL: $t " "$out/red.log"; then echo "RED $t"; else echo "NOT RED $t"; missing=1; fi
  done
  [ -z "$missing" ]
}
export CGO_ENABLED=0
pdpat='^TestLJ(DiskPayload|VerifyChecksKindsOnDisk|VerifyFile)'
cp $r1/large_payload_disk_test.go $r1/large_payload_disk_internal_test.go pkg/omnpkg/
cp $r1/pd_stubs.go.txt pkg/omnpkg/pd_stubs.go
step red go test -p 1 -tags goolm,stdjson -count=1 -v -run "$pdpat" ./pkg/omnpkg/
step red-check redcheck
step apply bash -c "rm -f pkg/omnpkg/pd_stubs.go && python3 $r1/apply_pd.py pkg/omnpkg/ $r1/ && gofmt -w pkg/omnpkg/reader.go pkg/omnpkg/payload_disk.go && test -z \"\$(gofmt -l pkg/omnpkg/)\""
step vet-linux go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./pkg/omnpkg/
step green go test -p 1 -tags goolm,stdjson -count=1 -v -run "$pdpat" ./pkg/omnpkg/
step green-package go test -p 1 -tags goolm,stdjson -count=1 ./pkg/omnpkg/
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step lint-windows env GOOS=windows golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step mutations python3 .lj-run/mutate-pd.py
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL NON-RED STEPS PASSED"
