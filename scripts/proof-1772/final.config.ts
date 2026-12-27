// Four browser tests that build and serve their own page from src/ and need no
// gateway, with the settings the pull request workflow gives them (time limits,
// browser flags), but without the shared gateway sign-in and without a second try.
import { fileURLToPath } from 'node:url'
import { defineConfig } from '@playwright/test'
import shared from '../../playwright.config'

export default defineConfig({
  ...shared,
  testDir: fileURLToPath(new URL('../../tests/e2e', import.meta.url)),
  globalSetup: undefined,
  globalTeardown: undefined,
  webServer: undefined,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: { ...shared.use, storageState: { cookies: [], origins: [] } },
  projects: shared.projects!.filter(project => project.name === 'default'),
})
