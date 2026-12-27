// chat-hidden-measurement.spec.ts builds and serves its own page from src/ and
// needs no gateway (hidden-watch.spec.ts is a copy that also reports): the settings of chat-scroll-settle.local.config.ts (no global
// setup, no second try), for this file instead.
import { fileURLToPath } from 'node:url'
import { defineConfig } from '@playwright/test'
import shared from '../../tests/e2e/chat-scroll-settle.local.config'

export default defineConfig({
  ...shared,
  testDir: fileURLToPath(new URL('../..', import.meta.url)),
  testMatch: ['tests/e2e/chat-hidden-measurement.spec.ts', 'scripts/proof-1772/hidden-watch.spec.ts'],
})
