#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} = true && ! -L node_modules ]] || { printf '%s\n' 'Refusing dependency install outside GitHub or with linked node_modules'; exit 97; }
phase=$1
sha256sum src/components/agents/{approvalFacts.ts,ApprovalCard.tsx,ToolApprovalPanel.tsx,ToolApprovalModal.tsx} docs/{calendar,tools}.md
export NODE_OPTIONS=--max-old-space-size=6144
npm ci --no-audit --no-fund
npx playwright install chromium
run() {
  label=$1; shift
  printf '[%s] ' "$label"; printf '%q ' "$@"; printf '\n'
  if "$@"; then code=0; else code=$?; fi
  printf '%s_EXIT=%s\n' "$label" "$code"
  return "$code"
}
status=0
run BROWSER node .page-3/probe.mjs "$phase" || status=1
if [[ $phase = after ]]; then
  run TYPECHECK npm run typecheck || status=1
  run DESIGN_LOCKS npm run lint:design-system-locks || status=1
  run ESLINT npx eslint src/components/agents/{approvalFacts.ts,ApprovalCard.tsx,ToolApprovalPanel.tsx,ToolApprovalModal.tsx} || status=1
  run APPROVAL_TESTS npx vitest run src/components/agents/{ApprovalCard,ToolApproval}*.test.tsx || status=1
  run BUILD npm run build || status=1
fi
exit "$status"
