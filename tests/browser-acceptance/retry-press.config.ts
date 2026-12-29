import { defineConfig } from '@playwright/test'

// Real-Chromium check for the Retry button under "The live view isn't
// connected." (#2334). The spec builds its own small harness page into a
// unique temp folder and serves it locally, so no gateway or built SPA is
// needed. Runs exactly this file; use:
//   npx playwright test --config=tests/browser-acceptance/retry-press.config.ts
export default defineConfig({
  testDir: '.',
  testMatch: 'retry-press.spec.ts',
  forbidOnly: !!process.env.CI,
  workers: 1,
  retries: 0,
  timeout: 120_000,
  reporter: [['list']],
  use: {
    browserName: 'chromium',
    viewport: { width: 1280, height: 900 },
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    launchOptions: {
      args: [
        '--no-sandbox',
        '--autoplay-policy=no-user-gesture-required',
        '--disable-renderer-backgrounding',
        '--disable-backgrounding-occluded-windows',
        '--disable-background-timer-throttling',
      ],
    },
  },
})
