import { defineConfig } from '@playwright/test';
export default defineConfig({ testDir: '.', testMatch: 'app-look.ts', outputDir: '.app-results', timeout: 180_000, retries: 0, workers: 1, reporter: 'list', use: { actionTimeout: 20_000, navigationTimeout: 25_000 } });
