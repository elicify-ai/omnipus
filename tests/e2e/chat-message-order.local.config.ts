// Local-only runner for tests/e2e/chat-message-order.late-pages.spec.ts.
//
// Like chat-scroll-settle.local.config.ts: the shard plan (tests/e2e/shards.json)
// runs the spec in CI under the shared playwright.config.ts whose global setup
// needs the booted gateway, while this harness spec needs no gateway (it serves
// its own page and fakes only window.fetch inside the page). Local runs use this
// minimal config: no global setup/teardown, no auth state, no retries — a red
// here is one honest run of the test, which is what the red-proof logs must show.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'chat-message-order.late-pages.spec.ts',
  timeout: 300_000,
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
