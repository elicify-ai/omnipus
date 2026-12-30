#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} = true && ! -L node_modules ]] || { printf '%s\n' 'Refusing dependency install outside GitHub or with linked node_modules'; exit 97; }
sha256sum src/components/agents/{approvalFacts.ts,ApprovalCard.tsx,ToolApprovalPanel.tsx,ToolApprovalModal.tsx} docs/{calendar,tools}.md
npm ci --no-audit --no-fund
npx playwright install chromium
npx vite build
mkdir -p pkg/gateway/spa
cp -R dist/spa/. pkg/gateway/spa/
export OMNIPUS_BINARY="${RUNNER_TEMP:?}/page-3-omnipus"
CGO_ENABLED=0 go build -p 1 -tags goolm,stdjson -o "$OMNIPUS_BINARY" ./cmd/omnipus
exec npx playwright test --config .page-3/app.config.ts
