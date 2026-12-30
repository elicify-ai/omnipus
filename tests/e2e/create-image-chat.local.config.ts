// The spec builds and serves the real chat screen with synthetic frames; no
// gateway is needed.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'create-image-chat.browser.spec.ts',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  workers: 1,
  retries: 0,
  reporter: [['list']],
  outputDir: process.env.HARNESS_RESULTS_DIR || 'test-results',
  use: { browserName: 'chromium', headless: true },
})
