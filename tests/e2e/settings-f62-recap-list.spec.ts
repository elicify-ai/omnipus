/**
 * settings-f62-recap-list.spec.ts — the Memory recap model list never opens
 * over its own labels (settings visual audit F62, real-browser check).
 *
 * Oracle sources (never the implementation):
 *   - audit2.txt F62 (Verified): at 1280 the Memory model list opens upward
 *     over "Primary model", the card heading and part of the subtitle.
 *   - Main decision 2026-12-04 (3), option (b): the outcome is pinned with a
 *     real-browser check at 1280, 768 and 375 — the open list does not cover
 *     the "Primary model" label or the card heading — plus the jsdom pin of
 *     the list-room spacer (src/components/settings/Finding-F62.audit.test.tsx).
 *
 * Harness follows settings-memory.spec.ts (person session, real SPA). CI
 * alone executes this journey; it runs inside the settings e2e shards.
 */

import { expect, type Page, type Locator } from '@playwright/test';
import { test } from './fixtures/settings-person-session';

test.use({ settingsPersonSession: true });

const VIEWPORTS = [
  { name: 'desktop-1280', width: 1280, height: 800 },
  { name: 'tablet-768', width: 768, height: 1024 },
  { name: 'phone-375', width: 375, height: 667 },
] as const;

/** Audit F62's own words: the labels the list must never cover. */
const LABEL_TEXT = 'Primary model';

async function openMemoryTab(page: Page): Promise<Locator> {
  await page.goto('/#/settings');
  const sections = page.getByRole('navigation', { name: 'Settings sections' });
  await expect(sections).toBeVisible({ timeout: 15_000 });
  const memoryTab = sections.getByRole('link', { name: 'Memory & recaps', exact: true });
  await expect(memoryTab).toBeVisible({ timeout: 10_000 });
  await memoryTab.click();
  const panel = page.locator('#settings-content');
  await expect(panel.getByRole('heading', { name: 'Memory & recaps', exact: true, level: 2 })).toBeVisible();
  return panel;
}

for (const vp of VIEWPORTS) {
  test(`F62 (${vp.name}): the open recap model list stays below its trigger — never over the "${LABEL_TEXT}" label or the card heading`, async ({ page }) => {
    await page.setViewportSize({ width: vp.width, height: vp.height });
    const panel = await openMemoryTab(page);

    const trigger = panel.getByTestId('recap-model-trigger');
    await expect(trigger).toBeVisible({ timeout: 15_000 });
    await trigger.click();

    const list = page.locator('[role="dialog"][data-side]');
    await expect(list).toBeVisible({ timeout: 10_000 });

    // The list room the section renders while the list is open (the shipped
    // half of the scroll-plus-spacer outcome, jsdom-pinned separately).
    await expect(page.getByTestId('recap-model-list-room')).toBeAttached();

    const triggerBox = await trigger.boundingBox();
    const listBox = await list.boundingBox();
    expect(triggerBox, 'recap trigger rendered').not.toBeNull();
    expect(listBox, 'open list rendered').not.toBeNull();

    // Audit F62: the list opened upward over the label, the card heading and
    // the subtitle. The decided outcome: the list opens downward — its top
    // edge stays below the trigger's bottom edge, so nothing above the
    // trigger (the "Primary model" label, the card heading) can be covered.
    expect(
      listBox!.y,
      `F62 at ${vp.width}px: the open list must stay below its trigger (list top ${listBox!.y} must not sit above the trigger bottom ${triggerBox!.y + triggerBox!.height}) — it must never flip upward over its own labels`,
    ).toBeGreaterThanOrEqual(triggerBox!.y + triggerBox!.height - 1);

    const label = panel.getByText(LABEL_TEXT, { exact: true }).first();
    await expect(label).toBeVisible();
    const labelBox = await label.boundingBox();
    expect(labelBox, 'label rendered').not.toBeNull();
    expect(
      listBox!.y,
      `F62 at ${vp.width}px: the open list must not cover the "${LABEL_TEXT}" label`,
    ).toBeGreaterThanOrEqual(labelBox!.y + labelBox!.height - 1);

    await trigger.click(); // close
    await expect(page.getByTestId('recap-model-list-room')).not.toBeAttached();
  });
}
