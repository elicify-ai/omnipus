// The settings of this repository for the hand-back row, without the shared server (the row
// starts its own) and without retries, so every try counts.
import { defineConfig } from '@playwright/test'
import base from '../../playwright.config'

export default defineConfig({
  ...base,
  testDir: '../../tests/e2e',
  globalSetup: undefined,
  globalTeardown: undefined,
  retries: 0,
  reporter: [['list']],
})
