import path from 'node:path'
import { defineConfig } from '@playwright/test'
const ROOT = '/workspace/scratch/2051-ta-next'
const JOB = path.join(ROOT, 'tests/2051-ta-evidence/receipts-20261205/B')
export default defineConfig({
  testDir: path.join(ROOT, 'tests/e2e'), testMatch: 'skills-tools.spec.ts',
  grep: /UXH-1 US-1 AC1 and FR-103:/,
  timeout: 240_000, expect: { timeout: 15_000 }, retries: 0, workers: 1, fullyParallel: false,
  outputDir: path.join(JOB, 'results/sc101/browser'),
  reporter: [['list'], ['json', { outputFile: path.join(JOB, 'results/sc101/playwright.json') }]],
  use: { browserName: 'chromium', storageState: { cookies: [], origins: [] }, trace: 'off', screenshot: 'only-on-failure',
    launchOptions: { args: ['--autoplay-policy=no-user-gesture-required', '--disable-renderer-backgrounding',
      '--disable-backgrounding-occluded-windows', '--disable-background-timer-throttling'] } },
})
