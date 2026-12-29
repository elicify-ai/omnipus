// Shared steps for the Detail level control of Settings → Chat (notifications
// spec §12). The level is changed through the real control, and the page goes
// back to where it was without reloading.

import { expect, type Locator, type Page } from '@playwright/test';
import { chatInput } from './selectors';
import type { GatewayProcess } from './gateway-process';

export type Level = 'Normal' | 'Verbose' | 'Debug';

/** The three-way control, whichever of the two group roles it uses. */
export function levelControl(page: Page): Locator {
  return page.getByRole('group', { name: 'Detail level' })
    .or(page.getByRole('radiogroup', { name: 'Detail level' }));
}

export function levelOption(page: Page, name: Level): Locator {
  const control = levelControl(page);
  return control.getByRole('button', { name, exact: true }).or(control.getByRole('radio', { name, exact: true }));
}

export async function expectSelected(option: Locator): Promise<void> {
  await expect.poll(() => option.evaluate(
    (el) => el.getAttribute('aria-pressed') ?? el.getAttribute('aria-checked'),
  )).toBe('true');
}

/** Change the level in Settings and come back, without reloading the page. */
export async function chooseLevel(page: Page, gateway: GatewayProcess, level: Level): Promise<void> {
  await page.goto(`${gateway.baseURL}/#/settings?tab=chat`);
  const option = levelOption(page, level);
  await expect(option, `Settings → Chat must offer the Detail level "${level}" (§12)`).toBeVisible({ timeout: 10_000 });
  await option.click();
  await expectSelected(option);
  await page.goBack();
  await expect(chatInput(page)).toBeVisible({ timeout: 15_000 });
}
