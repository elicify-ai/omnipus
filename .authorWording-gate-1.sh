#!/usr/bin/env bash
# #1094 TESTS ONLY, authorWording, immutable remote gate 1.
[ "${HEAVY_SLOT:-}" = remote ] || { printf 'STOP: remote required; HEAVY_SLOT=%s\n' "${HEAVY_SLOT:-unset}"; exit 97; }
set -u
set -o noclobber
cd /workspace/wt/a-1094-authorWording || exit 98
G="$PWD/.authorWording-gate-1"
[ ! -e "$G" ] || { printf 'STOP: evidence directory already exists\n'; exit 98; }
mkdir -p "$G"
export CGO_ENABLED=0
printf 'HEAVY_SLOT=%s\nstart=%s\n' "$HEAVY_SLOT" "$(date -u +%FT%TZ)"
go version
node --version
npm --version
# The remote-only embed fixture explicitly required by the brief. Do not overwrite an existing file.
mkdir -p pkg/gateway/spa/assets
if [ ! -e pkg/gateway/spa/index.html ]; then printf '<!doctype html>\n' > pkg/gateway/spa/index.html; fi
if [ ! -e pkg/gateway/spa/assets/.keep ]; then touch pkg/gateway/spa/assets/.keep; fi
sha256sum src/lib/api/packageErrorText.test.ts src/components/export-import/__tests__/fe1-import-no-reauth.test.tsx src/components/export-import/ImportFileStep.test.tsx pkg/omnpkg/kind_label_parity_red_test.go pkg/omnpkg/kind_result_label_parity_red_test.go src/lib/api/packages.ts src/components/export-import/ImportConfirmStep.tsx src/components/export-import/ImportFileStep.tsx src/components/export-import/ExportReviewStep.tsx src/components/export-import/ImportWizard.tsx src/components/export-import/shared.tsx pkg/omnpkg/kind_work_overwrite.go pkg/omnpkg/kind_work_files.go pkg/omnpkg/kind_knowledge.go package.json package-lock.json vite.config.ts eslint.config.js go.mod go.sum .heavyignore .authorWording-gate-1.sh > "$G/source-sha256.txt"
fail=0
run() {
  local name=$1
  shift
  printf 'COMMAND %s:' "$name"
  printf ' %q' "$@"
  printf '\n'
  "$@" > "$G/$name.log" 2>&1
  local code=$?
  printf '%s\n' "$code" > "$G/$name.exit"
  printf 'EXIT %s=%s\n' "$name" "$code"
  if [ "$code" -ne 0 ]; then fail=1; fi
}
run gofmt gofmt -l pkg/omnpkg/kind_result_label_parity_red_test.go
if [ -s "$G/gofmt.log" ]; then printf 'STOP: gofmt output is not empty\n'; fail=1; fi
run vet go vet -tags goolm,stdjson -p 1 ./pkg/omnpkg/
run go-lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./pkg/omnpkg/
run go-tests go test -tags goolm,stdjson -p 1 -count=1 -v -coverprofile="$G/go-coverage.out" -run 'TestRuling134|TestRuling150' ./pkg/omnpkg/
if [ -f "$G/go-coverage.out" ]; then run go-coverage go tool cover -func="$G/go-coverage.out"; fi
# npm ci only on a fresh directory, never delete an existing dependency tree.
if [ ! -x node_modules/.bin/vitest ] || [ ! -x node_modules/.bin/eslint ]; then
  if [ -e node_modules ]; then printf 'STOP: incomplete dependency directory; no deletion allowed\n'; exit 98; fi
  run dependencies npm ci --ignore-scripts
  if [ "$(<"$G/dependencies.exit")" != 0 ]; then exit 98; fi
fi
run frontend-lint npx --no-install eslint src/lib/api/packageErrorText.test.ts src/components/export-import/__tests__/fe1-import-no-reauth.test.tsx
run frontend-help npx --no-install vitest run --help --coverage
run frontend-tests npx --no-install vitest run src/lib/api/packageErrorText.test.ts src/components/export-import/__tests__/fe1-import-no-reauth.test.tsx src/components/export-import/ImportFileStep.test.tsx --maxWorkers=4 --reporter=verbose --coverage --coverage.include=src/lib/api/packages.ts --coverage.include=src/components/export-import/ImportFileStep.tsx --coverage.include=src/components/export-import/ImportConfirmStep.tsx --coverage.include=src/components/export-import/ExportReviewStep.tsx --coverage.include=src/components/export-import/ImportWizard.tsx --coverage.reporter=json-summary --coverage.reporter=text-summary --coverage.reportsDirectory="$G/frontend-coverage"
printf 'end=%s\nRAW_GATE_EXIT=%s\n' "$(date -u +%FT%TZ)" "$fail"
exit "$fail"
