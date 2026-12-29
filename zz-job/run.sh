#!/bin/bash
# Runs on the GitHub runner: build the release program, then run the restart check spec.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd) || exit 94
ROOT=$(cd "$HERE/.." && pwd) || exit 94
cd "$ROOT" || { echo "NO_ROOT $ROOT"; exit 94; }

if [ -d /opt/hostedtoolcache/node ]; then
  best=$(ls -d /opt/hostedtoolcache/node/22.* 2>/dev/null | sort -V | tail -1)
  if [ -n "$best" ] && [ -d "$best/x64/bin" ]; then export PATH="$best/x64/bin:$PATH"; fi
fi

echo "RUN_START $(date -u +%FT%TZ)"
echo "PWD $(pwd)"
echo "HOST $(hostname 2>&1)"
echo "HEAVY_SLOT=${HEAVY_SLOT-}"
echo "NODE $(node --version 2>&1) NPM $(npm --version 2>&1)"
echo "GO $(go version 2>&1)"
echo "RELEASE_EXPECTED 0f08c1b993f142c83073a7b780cd2bd06260c8eb"
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "RUNNER_HEAD $(git rev-parse HEAD 2>&1)"
  echo "RUNNER_BRANCH $(git rev-parse --abbrev-ref HEAD 2>&1)"
  echo "DIFF_FROM_RELEASE_NON_JOB $(git diff --name-only 0f08c1b993f142c83073a7b780cd2bd06260c8eb..HEAD -- . ':!zz-job' 2>&1 | tr '\n' ' ')"
else
  echo "RUNNER_GIT absent"
fi
echo "--- sha256 zz-job files (before build) ---"
sha256sum "$HERE"/* 2>&1 | sed "s#$ROOT/##"
echo "--- expected program file hashes ---"
sha256sum -c "$HERE/expected-sha256.txt" 2>&1
echo "EXPECTED_HASHES_EXIT=$?"
df -h /tmp 2>&1
[ -d /cache ] && df -h /cache 2>&1 || true

echo "STEP npm_ci start $(date -u +%FT%TZ)"
npm ci
RC=$?
echo "END npm_ci exit=$RC want=0"
[ "$RC" -eq 0 ] || exit "$RC"

echo "STEP npm_build start $(date -u +%FT%TZ)"
npm run build
RC=$?
echo "END npm_build exit=$RC want=0"
[ "$RC" -eq 0 ] || exit "$RC"
[ -f dist/spa/index.html ] || { echo NO_DIST_SPA; exit 93; }
mkdir -p pkg/gateway/spa
cp -a dist/spa/. pkg/gateway/spa/ || { echo SPA_COPY_FAILED; exit 93; }
[ -f pkg/gateway/spa/index.html ] || { echo NO_EMBED_INDEX; exit 92; }
echo "SPA_EMBED bytes=$(wc -c < pkg/gateway/spa/index.html)"

BIN="/tmp/omnipus-restart-$$"
echo "STEP go_build start $(date -u +%FT%TZ) out=$BIN"
CGO_ENABLED=0 go build -tags goolm,stdjson -o "$BIN" ./cmd/omnipus
RC=$?
echo "END go_build exit=$RC want=0"
[ "$RC" -eq 0 ] || exit "$RC"
[ -x "$BIN" ] || { echo NO_BINARY; exit 91; }
export OMNIPUS_BINARY="$BIN"
echo "BINARY $BIN"

if ls "$HOME/.cache/ms-playwright"/chromium-*/chrome-linux*/chrome >/dev/null 2>&1 \
  || ls "$HOME/.cache/ms-playwright"/chromium_headless_shell-*/chrome-*/headless_shell >/dev/null 2>&1; then
  echo "BROWSER cached"
else
  echo "STEP playwright_install start $(date -u +%FT%TZ)"
  npx playwright install --with-deps chromium || npx playwright install chromium
  echo "END playwright_install exit=$?"
fi

echo "STEP playwright_test start $(date -u +%FT%TZ)"
npx playwright test --config=zz-job/playwright.config.ts
RC=$?
echo "END playwright_test exit=$RC want=0"
echo "RUN_END $(date -u +%FT%TZ) exit=$RC"
exit "$RC"
