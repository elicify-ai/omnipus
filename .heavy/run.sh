set -euo pipefail
[ -x /usr/bin/google-chrome ]
node --version
npm ci
NODE_OPTIONS=--max-old-space-size=4096 npx vite build
test -d dist/spa/assets
mkdir -p pkg/gateway/spa
cp -R dist/spa/. pkg/gateway/spa/
export OMNIPUS_BINARY="$RUNNER_TEMP/omnipus-activity-focus"
CGO_ENABLED=0 go build -tags goolm,stdjson -o "$OMNIPUS_BINARY" ./cmd/omnipus/
# This spec starts and authenticates its own isolated gateway.
cat > .heavy/activity-focus.config.ts <<'CONFIG'
import { defineConfig } from '@playwright/test';
import base from '../playwright.config';
const project = base.projects?.find(({ name }) => name === 'default');
if (!project) throw new Error('Default Chromium project is unavailable');
export default defineConfig({
  ...base,
  testDir: '../tests/e2e',
  globalSetup: undefined,
  globalTeardown: undefined,
  reporter: 'list',
  retries: 0,
  workers: 1,
  use: { ...base.use, video: 'off' },
  projects: [{ ...project, use: { ...project.use, launchOptions: {
    ...project.use?.launchOptions, executablePath: '/usr/bin/google-chrome',
  } } }],
});
CONFIG
node_modules/.bin/playwright test tests/e2e/chat-activity-close-focus.spec.ts --config .heavy/activity-focus.config.ts --project default
