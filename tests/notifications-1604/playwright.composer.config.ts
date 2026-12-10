// Narrow offline local runner for the #1604 pop-up/dialog cover specs,
// following tests/e2e/providers-toast.config.ts (which follows
// t8-private.config.ts): each spec owns a disposable Go gateway and scripts
// all API/WS fixture edges, so the shared global setup — which requires and
// probes live-model credentials — is correctly avoided. The gate script
// passes the per-head binary via OMNIPUS_BINARY (tests/e2e/setup.ts picks it
// up; default /tmp/omnipus-ci).
//
//   OMNIPUS_BINARY=/tmp/omnipus-ci-ta1604-base \
//   npx playwright test --config tests/notifications-1604/playwright.config.ts
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: 'popup-composer-cover.spec.ts',
  // Own output dir: the gate script also runs tests/e2e/providers-toast with
  // its own config afterwards, and each Playwright run wipes its outputDir at
  // start — sharing the default would destroy this spec's failure artifacts
  // before they are collected.
  outputDir: 'test-results-1604-h5',
  workers: 1,
  fullyParallel: false,
  // No retries: the covering defect is deterministic geometry, not a race
  // (same reasoning as playwright.touch-in-context.config.ts's retries: 0).
  retries: 0,
  timeout: 120_000,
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
