import { defineConfig } from '@playwright/test'

// Narrow offline local runner for the notifications landing-1 journeys,
// following the root-config pattern of playwright.design-system.config.ts
// (repo root, explicit testDir) rather than the in-dir *-private.config.ts
// pattern: on Playwright 1.61 in this pod the in-dir configs fail at
// collection ("test.use() called here" + "No tests found") for every spec —
// including the known-good providers-toast.spec.ts — while root-level
// configs load cleanly. The three journeys each own a disposable Go gateway
// and all API/WS fixture edges; shared global setup would unnecessarily
// require/probe live-model credentials. CI still runs the same specs via the
// regular default project and its shard assignment.
export default defineConfig({
  testDir: './tests/e2e',
  testMatch: [
    'notifications-centre.spec.ts',
    'notifications-popups.spec.ts',
    'notifications-preferences.spec.ts',
  ],
  workers: 1,
  fullyParallel: false,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 15_000 },
  reporter: [['list']],
  use: {
    browserName: 'chromium',
    storageState: { cookies: [], origins: [] },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    video: 'retain-on-failure',
  },
})
