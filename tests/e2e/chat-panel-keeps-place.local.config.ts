// Local runner for tests/e2e/chat-panel-keeps-place.spec.ts.
//
// The spec starts its own isolated gateway and saved chat, so this config has no
// global setup, no shared auth state and no retries: one run is one honest run.
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  testMatch: 'chat-panel-keeps-place.spec.ts',
  timeout: 240_000,
  expect: { timeout: 20_000 },
  retries: 0,
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  outputDir: process.env.PANEL_RESULTS_DIR || 'test-results-panel',
  use: {
    browserName: 'chromium',
    headless: true,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
  },
});
