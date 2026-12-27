// The saved-chat fixture serves its own synthetic HTTP edge. Hosted general
// end-to-end shards keep the normal root gateway hooks and browser flags.
import { defineConfig } from '@playwright/test'
import shared from '../../playwright.config'
export default defineConfig({
  ...shared,
  testDir: '.',
  testMatch: ['chat-crash-roundtrip.spec.ts'],
  globalSetup: undefined,
  globalTeardown: undefined,
  webServer: undefined,
  workers: 1,
  retries: 0,
  use: { ...shared.use, storageState: { cookies: [], origins: [] } },
})
