import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: '.',
  testMatch: /restart-check\.spec\.ts/,
  timeout: 360_000,
  expect: { timeout: 15_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    headless: true,
    trace: 'off',
    screenshot: 'off',
    video: 'off',
    storageState: { cookies: [], origins: [] },
  },
  outputDir: './test-results',
})
