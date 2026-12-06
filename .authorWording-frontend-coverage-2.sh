#!/usr/bin/env bash
# Second immutable receipt: same three files, unchanged tests, export coverage on RED.
[ "${HEAVY_SLOT:-}" = remote ] || { printf 'STOP: remote required; HEAVY_SLOT=%s\n' "${HEAVY_SLOT:-unset}"; exit 97; }
set -u
set -o noclobber
cd /workspace/wt/a-1094-authorWording || exit 98
G="$PWD/.authorWording-frontend-coverage-2"
[ ! -e "$G" ] || exit 98
mkdir -p "$G"
export CGO_ENABLED=0
printf 'HEAVY_SLOT=%s\nstart=%s\n' "$HEAVY_SLOT" "$(date -u +%FT%TZ)"
sha256sum src/lib/api/packageErrorText.test.ts src/components/export-import/__tests__/fe1-import-no-reauth.test.tsx src/components/export-import/ImportFileStep.test.tsx src/lib/api/packages.ts src/components/export-import/ImportFileStep.tsx src/components/export-import/ImportConfirmStep.tsx src/components/export-import/ExportReviewStep.tsx src/components/export-import/ImportWizard.tsx package.json package-lock.json vite.config.ts .authorWording-frontend-coverage-2.sh > "$G/source-sha256.txt"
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
}
if [ ! -x node_modules/.bin/vitest ]; then
  if [ -e node_modules ]; then printf 'STOP: incomplete dependency directory; no deletion allowed\n'; exit 98; fi
  run dependencies npm ci --ignore-scripts
  if [ "$(<"$G/dependencies.exit")" != 0 ]; then exit 98; fi
fi
# --coverage.reportOnFailure verified in gate-1/frontend-help.log line 16.
# No test/source/config change; no attempt to turn RED green.
run frontend-tests npx --no-install vitest run src/lib/api/packageErrorText.test.ts src/components/export-import/__tests__/fe1-import-no-reauth.test.tsx src/components/export-import/ImportFileStep.test.tsx --maxWorkers=4 --reporter=verbose --coverage --coverage.reportOnFailure --coverage.include=src/lib/api/packages.ts --coverage.include=src/components/export-import/ImportFileStep.tsx --coverage.include=src/components/export-import/ImportConfirmStep.tsx --coverage.include=src/components/export-import/ExportReviewStep.tsx --coverage.include=src/components/export-import/ImportWizard.tsx --coverage.reporter=json-summary --coverage.reporter=text-summary --coverage.reportsDirectory="$G/frontend-coverage"
code=$(<"$G/frontend-tests.exit")
printf 'end=%s\nRAW_GATE_EXIT=%s\n' "$(date -u +%FT%TZ)" "$code"
exit "$code"
