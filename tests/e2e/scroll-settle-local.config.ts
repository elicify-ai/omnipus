// Local runner for the scroll-settle harness specs (room-scroll-settle.spec.ts,
// chat-scroll-settle.spec.ts). Each spec builds and serves its own harness
// bundle and needs no gateway, so this config never starts or reseeds the
// shared gateway and never onboards via its API — the same shape as
// programs-s1.config.ts. CI runs the same files under the shared config;
// the shared projects carry their own testMatch, so pass the spec file path.
import { defineConfig } from '@playwright/test';
import shared from '../../playwright.config';

export default defineConfig({
  ...shared,
  testDir: '.',
  testMatch: ['room-scroll-settle.spec.ts', 'chat-scroll-settle.spec.ts'],
  globalSetup: undefined,
  globalTeardown: undefined,
  webServer: undefined,
  workers: 1,
  retries: 0,
  use: { ...shared.use, storageState: { cookies: [], origins: [] } },
});
