import type { Page } from '@playwright/test';
import { AppState } from '../../../src/lib/api/generated/schemas';

const stateWithoutDevModeBypass = AppState.parse({
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: true },
  dev_mode_bypass: false,
});

export async function stubAppStateWithoutDevModeBypass(page: Page): Promise<void> {
  await page.route('**/api/v1/state', async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ json: stateWithoutDevModeBypass });
    } else {
      await route.fallback();
    }
  });
}
