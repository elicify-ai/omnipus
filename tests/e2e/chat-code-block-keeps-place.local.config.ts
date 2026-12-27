// The spec builds and serves the actual list with synthetic history; no gateway is needed.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'chat-code-block-keeps-place.spec.ts',
  timeout: 45_000,
  expect: { timeout: 15_000 },
  workers: 1,
  retries: 0,
  reporter: [['list']],
  outputDir: process.env.HARNESS_RESULTS_DIR || 'test-results',
  use: { browserName: 'chromium', headless: true },
})
