import { defineConfig } from '@playwright/test';
export default defineConfig({ testDir: '.', testMatch: 'visual.ts', outputDir: '.run-2-results', timeout: 240_000, retries: 0, workers: 1, reporter: 'list', use: { actionTimeout: 20_000, navigationTimeout: 25_000 } });
