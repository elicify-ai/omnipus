import { defineConfig } from '@playwright/test';
import path from 'node:path';

export default defineConfig({
  testDir: path.join(process.env.LV_SOURCE, 'tests/e2e'),
  testMatch: '**/browser-live-video.spec.ts',
  outputDir: path.join(process.env.LV_RUN, 'playwright-output'),
  globalSetup: new URL('./round6-e2e-setup.mjs', import.meta.url).pathname,
  workers: 1,
  retries: 0,
  reporter: 'list',
  projects: [{
    name: 'chromium',
    use: {
      browserName: 'chromium',
      baseURL: process.env.OMNIPUS_URL,
      storageState: path.join(process.env.LV_RUN, 'person-auth.json'),
      trace: 'retain-on-failure',
      launchOptions: {
        executablePath: process.env.LV_CHROME,
        args: ['--autoplay-policy=no-user-gesture-required', '--disable-background-timer-throttling',
          '--disable-backgrounding-occluded-windows', '--disable-renderer-backgrounding'],
      },
    },
  }],
});
