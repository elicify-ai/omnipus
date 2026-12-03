#!/usr/bin/env bash
# BE2 #1094 founder Q3 A: CapEntries 250,000 with its tests, plus the CA's
# peak-memory measurement of a 250,000-entry manifest (measurement file is
# copied in, run and removed; never committed). Logs in .lj-run/ev11/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev11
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
O=pkg/omnpkg
step vet-linux go vet -tags goolm,stdjson ./$O/
step caps go test -p 1 -tags goolm,stdjson -count=1 -v -run '^(TestLJCapsBundleWide|TestArchive_SizeCaps|TestB2ReaderCaps)$' ./$O/
step measure bash -c "cp .lj-run/measure/zz_lj_measure_internal_test.go.txt $O/zz_lj_measure_internal_test.go && go test -p 1 -tags goolm,stdjson -count=1 -v -timeout 30m -run '^TestLJMeasureManifest250k$' ./$O/; code=\$?; rm -f $O/zz_lj_measure_internal_test.go; exit \$code"
step measure-removed test ! -e $O/zz_lj_measure_internal_test.go
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL STEPS PASSED"
