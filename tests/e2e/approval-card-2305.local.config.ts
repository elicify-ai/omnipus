// Local runner for tests/e2e/approval-card-2305.spec.ts.
// The spec serves its own Vite-built harness page, so this config needs no
// gateway, global setup or auth state.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'approval-card-2305.spec.ts',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  retries: 0,
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  outputDir: process.env.HARNESS_RESULTS_DIR || 'test-results',
  use: {
    browserName: 'chromium',
    headless: true,
    launchOptions: { args: [] },
  },
})
