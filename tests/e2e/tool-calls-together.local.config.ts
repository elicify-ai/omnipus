// Local-only runner for tests/e2e/tool-calls-together.spec.ts.
//
// The shard plan (tests/e2e/shards.json, group stubs-2) runs the spec in CI
// under the shared playwright.config.ts, whose global setup boots the shared
// gateway and checks live model keys. This spec needs neither: it starts its
// own GatewayProcess and its own scripted local model provider, so local runs
// use this minimal config with no global setup/teardown, no auth state and no
// retries — a red here is one honest run of the test, which is what the red
// proof log records.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'tool-calls-together.spec.ts',
  timeout: 240_000,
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
