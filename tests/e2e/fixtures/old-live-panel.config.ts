import { defineConfig } from '@playwright/test';

// The four panel rows each start a real isolated gateway with a scripted
// upstream. Do not run the shared suite's paid-model global setup for them.
export default defineConfig({
  testDir: '..',
  testMatch: '**/uat-browser-panel.spec.ts',
  workers: 1,
  retries: 0,
  projects: [{
    name: 'chromium',
    use: {
      browserName: 'chromium',
      viewport: { width: 1440, height: 900 },
      screenshot: 'only-on-failure',
      trace: 'retain-on-failure',
      launchOptions: {
        executablePath: process.env.OLD_PANEL_VIEWER_CHROME,
        args: [
          '--autoplay-policy=no-user-gesture-required',
          '--disable-background-timer-throttling',
          '--disable-backgrounding-occluded-windows',
          '--disable-renderer-backgrounding',
        ],
      },
    },
  }],
});
