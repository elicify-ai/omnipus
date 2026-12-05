import path from 'node:path'
import { defineConfig } from '@playwright/test'

const phase = process.env.RECEIPT_PHASE
if (!phase || !/^S68_[12]$/.test(phase)) throw new Error('Exactly one named S-68 receipt phase is required')
const out = path.resolve('tests/2051-ta-evidence/receipts-20261205/C/results', phase)

export default defineConfig({
  testDir: path.resolve('tests/e2e'),
  testMatch: 'skills-tools.spec.ts',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  retries: 0,
  workers: 1,
  fullyParallel: false,
  outputDir: path.join(out, 'browser'),
  reporter: [
    ['list'],
    ['json', { outputFile: path.join(out, 'playwright.json') }],
  ],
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
