#!/usr/bin/env bash
# BE2 #1094 CA ruling 37: the peak-memory measurement alone (copied in, vet,
# run, removed; never committed). Logs in .lj-run/ev13/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev16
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
step copy-in cp .lj-run/measure/zz_lj_measure_internal_test.go.txt $O/zz_lj_measure_internal_test.go
step vet go vet -tags goolm,stdjson ./$O/
step measure go test -p 1 -tags goolm,stdjson -count=1 -v -timeout 40m -run '^TestLJMeasureSlotWorstCase$' ./$O/
step remove rm -f $O/zz_lj_measure_internal_test.go
step measure-removed test ! -e $O/zz_lj_measure_internal_test.go
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL STEPS PASSED"
