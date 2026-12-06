# Build/test only the remote scratch candidate; run.sh owns permitted EXIT cleanup.
set -euo pipefail
current_step=setup
trap 'rc=$?; if [ "$rc" -ne 0 ] && [ ! -e "$UAT1142_OUT/stopped-step.txt" ]; then printf "%s\n" "$current_step" > "$UAT1142_OUT/stopped-step.txt"; fi' EXIT
run_step() {
  local label="$1"; shift
  current_step="$label"
  printf 'command=' > "$UAT1142_OUT/$label.log"
  printf '%q ' "$@" >> "$UAT1142_OUT/$label.log"
  printf '\n' >> "$UAT1142_OUT/$label.log"
  set +e
  "$@" >> "$UAT1142_OUT/$label.log" 2>&1
  local rc=$?
  set -e
  printf '%s\n' "$rc" > "$UAT1142_OUT/$label.exit"
  printf '%s exit=%s log=%s\n' "$label" "$rc" "$UAT1142_OUT/$label.log"
  return "$rc"
}
run_step npm-ci npm ci --ignore-scripts
run_step eslint npx eslint tests/e2e/uat-browser-panel.spec.ts tests/e2e/fixtures/browser-panel-local.ts
run_step typecheck npm run typecheck
run_step spa-build npm run build
mkdir -p pkg/gateway/spa
run_step spa-embed cp -R dist/spa/. pkg/gateway/spa/
run_step gateway-build env CGO_ENABLED=0 go build -tags goolm,stdjson -o "$UAT1142_REAL_BINARY" ./cmd/omnipus/
sha256sum "$UAT1142_REAL_BINARY" > "$UAT1142_OUT/gateway-binary-sha256.log"
current_step=bootstrap-config
mkdir -p "$OMNIPUS_HOME" "$(dirname "$OMNIPUS_AUTH_FILE")"
if [ -z "${OPENROUTER_API_KEY:-}" ]; then printf 'BLOCKED: allowed fallback credential missing\n'; exit 1; fi
printf 'primary credential cannot be forwarded by the installed allowlist; using the central fallback route\n' > "$UAT1142_OUT/model-route.log"
export OMNIPUS_E2E_PRIMARY_PROVIDER
OMNIPUS_E2E_PRIMARY_PROVIDER=$(node -p "JSON.parse(require('fs').readFileSync('tests/e2e/e2e-model.json','utf8')).fallback.provider")
export OMNIPUS_E2E_PRIMARY_MODEL
OMNIPUS_E2E_PRIMARY_MODEL=$(node -p "JSON.parse(require('fs').readFileSync('tests/e2e/e2e-model.json','utf8')).fallback.model")
printf 'provider=%s\nmodel=%s\nCost=UNVERIFIED; requires usage/billing receipt, never inferred zero\n' "$OMNIPUS_E2E_PRIMARY_PROVIDER" "$OMNIPUS_E2E_PRIMARY_MODEL" >> "$UAT1142_OUT/model-route.log"
port=$(node --input-type=module -e "import net from 'node:net'; const server=net.createServer(); server.listen(0,'127.0.0.1',()=>{console.log(server.address().port);server.close()})")
export OMNIPUS_URL="http://localhost:$port"
bash scripts/e2e-model.sh seed-config "$port" --route fallback > "$OMNIPUS_HOME/config.json"
node --input-type=module -e "import fs from 'node:fs'; const p=process.env.OMNIPUS_HOME+'/config.json'; const c=JSON.parse(fs.readFileSync(p,'utf8')); c.gateway.host='127.0.0.1'; c.sandbox.tool_policies.delegate='allow'; c.channels={whatsapp:{type:'whatsapp',enabled:false}};fs.writeFileSync(p,JSON.stringify(c,null,2),{mode:0o600});"
printf '0\n' > "$UAT1142_OUT/bootstrap-config.exit"
run_step browser-provision "$OMNIPUS_BINARY" browser provision
current_step=browser-path
export OMNIPUS_TOOLS_BROWSER_EXEC_PATH
OMNIPUS_TOOLS_BROWSER_EXEC_PATH=$(node -e "const t=require('fs').readFileSync(process.env.UAT1142_OUT+'/browser-provision.log','utf8');const m=/^exec_path=(.+)$/m.exec(t);if(!m)process.exit(1);process.stdout.write(m[1].trim());")
if [ ! -f "$OMNIPUS_TOOLS_BROWSER_EXEC_PATH" ]; then printf 'BLOCKED: provisioned browser path absent\n'; exit 1; fi
printf '0\n' > "$UAT1142_OUT/browser-path.exit"
run_step viewer-install npx playwright install chromium
run_step proof node "$UAT1142_JOB/proof-driver.mjs"
printf 'completed\n' > "$UAT1142_OUT/completed-step.txt"
