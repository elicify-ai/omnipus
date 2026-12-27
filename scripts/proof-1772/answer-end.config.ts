// For the tests in this folder: they start their own server, so there is no global setup.
import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: ['answer-end.spec.ts', 'expand.spec.ts', 'long-chat.spec.ts', 'browser-panel.spec.ts'],
  expect: { timeout: 20_000 },
  retries: 0,
  workers: 1,
  reporter: [['list']],
  outputDir: 'test-results-answer-end',
  use: { browserName: 'chromium', headless: true, trace: 'off', screenshot: 'off', video: 'off' },
})
