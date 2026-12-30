#!/usr/bin/env bash
set -euo pipefail
if [[ ${GITHUB_ACTIONS:-} != true || -L node_modules ]]; then
  printf '%s\n' 'Refusing dependency install outside GitHub or with linked node_modules' >&2
  exit 97
fi
mode=$1
case "$2" in
  card) spec=tests/e2e/approval-card-2305.spec.ts ;;
  task) spec=tests/e2e/task-scheduled-approval-2305.spec.ts ;;
  *) exit 64 ;;
esac
out="$PWD/.page-1/evidence-$mode-$2"
mkdir -p "$out"
export PAGE1_EVIDENCE="$out"
sha256sum "$spec" package-lock.json playwright.config.ts src/components/agents/ToolApprovalPanel.tsx src/components/layout/Sidebar.tsx
export NODE_OPTIONS=--max-old-space-size=6144
npm ci --no-audit --no-fund
if [[ $mode = final-look ]]; then
  npm run typecheck
  printf '%s\n' 'TYPECHECK_EXIT=0'
  npx eslint tests/e2e/approval-card-2305.spec.ts tests/e2e/task-scheduled-approval-2305.spec.ts
  printf '%s\n' 'TARGETED_ESLINT_EXIT=0'
fi
npx playwright install chromium
if [[ $2 = task ]]; then
  npx vite build
  test -s dist/spa/index.html
  mkdir -p pkg/gateway/spa
  cp -R dist/spa/. pkg/gateway/spa/
  export OMNIPUS_BINARY="${RUNNER_TEMP:?}/page-1-omnipus"
  CGO_ENABLED=0 go build -p 1 -tags goolm,stdjson -o "$OMNIPUS_BINARY" ./cmd/omnipus
fi
config=$(mktemp --suffix=.ts "$PWD/.page-1/config.XXXXXX")
printf '%s\n' 'import base from "../playwright.config";' 'const {globalSetup, globalTeardown, ...suite} = base;' 'const project = suite.projects!.find(p => p.name === "default")!;' 'export default {...suite, testDir: "../tests/e2e", outputDir: `${process.env.PAGE1_EVIDENCE}/results`, retries: 0, reporter: "list", projects: [project], use: {...suite.use, storageState: {cookies: [], origins: []}, trace: "off", screenshot: "off", video: "off"}};' > "$config"
case "$mode" in
  red)
    spec=$(python3 -I .page-1/diagnostic.py "$2" "$spec")
    if [[ $2 = card ]]; then
      exec npx playwright test --config "$config" --workers=1 "$spec" --grep 'S-83 375x812 finger'
    fi
    ;;
  check)
    if [[ $2 = card ]]; then
      exec npx playwright test --config "$config" --workers=1 "$spec" --grep 'S-83 .* finger'
    fi
    ;;
  look|details|final-look)
    spec=$(python3 -I .page-1/diagnostic.py "$mode-$2" "$spec")
    if [[ $2 = card ]]; then
      exec npx playwright test --config "$config" --workers=1 "$spec" --grep 'S-83 375x812 finger'
    fi
    ;;
  green) exec npx playwright test --config "$config" --repeat-each=3 --workers=1 "$spec" ;;
  *) exit 64 ;;
esac
exec npx playwright test --config "$config" --workers=1 "$spec"
