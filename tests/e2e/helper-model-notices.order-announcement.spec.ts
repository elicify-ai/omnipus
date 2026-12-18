// #1537 order 7. Approved spec BDD/FR oracle. Only the model HTTP edge is
// scripted; real delegate, turn engine, tools, hub, schemas, store and SPA.
// #1124 F3: split from the original helper-model-notices.spec.ts by describe block
// (3 files, one per E2E shard); every test and assertion is unchanged.
import { setTimeout as delay } from 'node:timers/promises';
import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { createNoticeScene, expectNamed } from './fixtures/helper-notices-harness';
import { runLaterAOrderCase, runCR1OrderCase } from './fixtures/helper-notices-order';

// T14: trace/video are worker-scoped in Playwright, so disable them at file scope.
// Page-side paint JSON, passive frame receipts and explicit screenshots remain.
test.use({ storageState: { cookies: [], origins: [] }, trace: 'off', video: 'off' });
test.describe.configure({ retries: 0 });
test.setTimeout(150_000);

for (const later of ['second retry', 'silence then retry'] as const) {
  test(`Q11 first-notice A/B/C trio survives A ${later} and full snapshot reload`, async ({ page }, info) => {
    await runLaterAOrderCase(page, info, later);
  });
}

test('CR1 first-silent A stays before B/C after responding, retry and full snapshot reload', async ({ page }, info) => {
  await runCR1OrderCase(page, info);
});

test('named announcement has one polite owner and frozen countdown text', async ({ page }, info) => {
  const scene = await createNoticeScene(page, info, { script: 'retry', helperScripts: ['retry', 'silence'], wait: 60, count: 2 });
  try {
    await scene.releaseFailures(); await expectNamed(scene);
    const live = page.locator('[aria-live="polite"]').filter({ hasText: /^(Researcher|Writer):/ });
    await expect(live).toHaveCount(1);
    await expect(live).toHaveText(/^Researcher:/);
    const frozen = await live.innerText();
    await delay(1100);
    await expect(live).toHaveText(frozen);
    await expect(live.locator('[aria-live], [role="status"]')).toHaveCount(0);
    const area = page.getByTestId('provider-helper-rows');
    const announcementNodes = '[aria-live], [role="status"], [role="alert"], [role="log"]';
    await expect(area, 'FR-010: inspect all named rows, not only descendants of the announcement owner').toHaveCount(1);
    await expect(area.locator(announcementNodes), 'FR-010: retry row has no indicator-owned live region').toHaveCount(0);
    await expect.poll(() => scene.link.frames.some(f => f.type === 'provider_status' && f.state === 'waiting' && f.child_session_id === scene.children[1].id), { timeout: 35_000 }).toBe(true);
    await expect(live).toHaveCount(1); await expect(live).toHaveText(/^Writer:/);
    await expect(area.locator(announcementNodes), 'FR-010: waiting row has no indicator-owned live region either').toHaveCount(0);
    const writerText = await live.innerText(); await delay(1100);
    await expect(live).toHaveText(writerText);
  } finally { await scene.close(); }
});
