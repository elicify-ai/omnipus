#!/usr/bin/env bash
# BE2 #1094 CA ruling 38: op_slot.go and its tests, plus the compile check
# after merging BE1 86ffed7cf (ResolveSelection). Short job. Logs in
# .lj-run/ev15/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev15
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
step spa-stub bash -c "mkdir -p pkg/gateway/spa/assets && { [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html; } && touch pkg/gateway/spa/assets/.keep"
step vet-linux go vet -tags goolm,stdjson ./$O/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./$O/
step vet-gateway go vet -tags goolm,stdjson ./pkg/gateway/
step slot go test -p 1 -tags goolm,stdjson -count=3 -v -run '^TestLJOpSlot$' ./$O/
step slot-mutant bash -c "cp $O/op_slot.go .lj-run/op_slot.go.keep && sed -i 's/make(chan struct{}, 1)/make(chan struct{}, 2)/' $O/op_slot.go && ! grep -q 'struct{}, 1)' $O/op_slot.go; go test -p 1 -tags goolm,stdjson -count=1 -run '^TestLJOpSlot$' ./$O/ > $out/slot-mutant-run.log 2>&1; code=\$?; cp .lj-run/op_slot.go.keep $O/op_slot.go; cmp $O/op_slot.go .lj-run/op_slot.go.keep || exit 9; [ \$code -ne 0 ]"
step package go test -p 1 -tags goolm,stdjson -count=1 ./$O/
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./$O/
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL STEPS PASSED"
