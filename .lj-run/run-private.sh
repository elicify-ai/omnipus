#!/usr/bin/env bash
# BE2 #1094: after the merge of BE1 4b7d4f512, captures use RunContext.Private.
# vet x3, GREEN (all TestLJ and TestBaseInterface), lint x2 (only BE1's findings
# (interfacebloat on Host/ItemKind, prealloc in its examples test) are allowed), two mutation proofs. Logs .lj-run/ev4/.
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev5
mkdir -p "$out"
failed=""
step() { # name, command... ; any failing step fails the job
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
  [ "$code" -ne 0 ] && failed="$failed $name"
  return 0
}
lintonly() { # lint, then pass only if every finding is BE1's interfacebloat on Host/ItemKind
  "$@"
  local code=$?
  [ "$code" -eq 0 ] && return 0
  local other
  other=$("$@" 2>/dev/null | grep -E '^pkg/' | grep -vE '^pkg/omnpkg/(host|kinds)\.go:[0-9]+:[0-9]+: the interface has more than 10 methods|^pkg/omnpkg/base_interface_examples_test\.go:[0-9]+:[0-9]+: Consider preallocating' || true)
  [ -z "$other" ]
}
export CGO_ENABLED=0
step vet-linux go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./pkg/omnpkg/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./pkg/omnpkg/
step green go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestLJ|^TestBaseInterface' ./pkg/omnpkg/
# BE1's own base tests: recorded, not a gate of this change (2 known BE1 failures, colon vs drive_letter).
go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestBase' ./pkg/omnpkg/ > "$out/be1-base.log" 2>&1; echo "exit=$?" >> "$out/be1-base.log"
step lint lintonly golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step lint-windows lintonly env GOOS=windows golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
step mutations python3 .lj-run/mutate-private.py
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL STEPS PASSED"
