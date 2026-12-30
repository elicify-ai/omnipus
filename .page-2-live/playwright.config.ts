import { defineConfig } from '@playwright/test';
export default defineConfig({ testDir: '.', testMatch: 'visual.ts', timeout: 240_000, retries: 0, workers: 1, reporter: 'list' });
