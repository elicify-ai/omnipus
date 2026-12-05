import path from 'node:path'
import { defineConfig } from '@playwright/test'
const JOB = '/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic'
export default defineConfig({
  testDir: JOB,
  testMatch: 'heading.spec.mjs',
  timeout: 240_000, // Matches the actual skills-tools.spec.ts file override.
  expect: { timeout: 15_000 },
  retries: 0,
  workers: 1,
  fullyParallel: false,
  outputDir: path.join(JOB, 'results/browser'),
  reporter: [['list'], ['json', { outputFile: path.join(JOB, 'results/playwright.json') }]],
  use: {
    browserName: 'chromium',
    storageState: { cookies: [], origins: [] },
    trace: 'off',
    screenshot: 'only-on-failure',
    launchOptions: { args: [
      '--autoplay-policy=no-user-gesture-required',
      '--disable-renderer-backgrounding',
      '--disable-backgrounding-occluded-windows',
      '--disable-background-timer-throttling',
    ] },
  },
})
