// Local-only runner for tests/e2e/chat-scroll-settle.spec.ts.
//
// The shard plan (tests/e2e/shards.json, group ui-chat-links) runs the spec in CI
// under the shared playwright.config.ts, whose global setup needs the booted
// gateway. This harness spec itself needs no gateway (it serves its own page and
// fakes only window.fetch inside the page), so local runs use this minimal config:
// no global setup/teardown, no auth state, no retries — a red here is one honest
// run of the test, which is what the red-proof logs must show.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'chat-scroll-settle.spec.ts',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  retries: 0,
  workers: 1,
  fullyParallel: false,
  reporter: [['list']],
  // Two concurrent proof runs (the one-folder-per-run check) point this at two
  // different folders so their result bookkeeping never collides either.
  outputDir: process.env.HARNESS_RESULTS_DIR || 'test-results',
  use: {
    browserName: 'chromium',
    headless: true,
    launchOptions: { args: [] },
  },
})
