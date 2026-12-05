import path from 'node:path'
import { defineConfig } from '@playwright/test'
const JOB = '/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/B'
export default defineConfig({
  testDir: JOB,
  testMatch: 'cold-heading.spec.mjs',
  timeout: 240_000,
  expect: { timeout: 15_000 },
  retries: 0, workers: 1, fullyParallel: false,
  outputDir: path.join(JOB, 'results/probes/browser'),
  reporter: [['list'], ['json', { outputFile: path.join(JOB, 'results/probes/playwright.json') }]],
  use: { browserName: 'chromium', storageState: { cookies: [], origins: [] }, trace: 'off', screenshot: 'only-on-failure',
    launchOptions: { args: ['--autoplay-policy=no-user-gesture-required', '--disable-renderer-backgrounding',
      '--disable-backgrounding-occluded-windows', '--disable-background-timer-throttling'] } },
})
