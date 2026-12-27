// The crash test's own config, plus one browser flag that writes the page's
// console to the browser log (shown with DEBUG=pw:browser). The test itself only
// keeps console errors; both-undone.patch reports every average change with
// console.log. Used for all versions alike.
import { fileURLToPath } from 'node:url'
import { defineConfig } from '@playwright/test'
import shared from '../../tests/e2e/chat-crash-roundtrip.local.config'

export default defineConfig({
  ...shared,
  testDir: fileURLToPath(new URL('../../tests/e2e', import.meta.url)),
  projects: shared.projects!
    .filter(project => project.name === 'default')
    .map(project => ({
      ...project,
      use: {
        ...project.use,
        launchOptions: {
          ...project.use?.launchOptions,
          args: [...(project.use?.launchOptions?.args ?? []), '--enable-logging=stderr'],
        },
      },
    })),
})
