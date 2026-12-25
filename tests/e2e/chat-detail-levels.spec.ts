// Detail level, end to end (notifications spec §12, scenarios S-60 to S-64;
// test plan T-35). The model is a process-edge script: the first turn is
// refused with 401 whose body carries a made-up secret and a note that only the
// technical details can show; the next turn answers.

import { expect } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { chooseLevel, expectSelected, levelControl, levelOption } from './fixtures/detail-level';
import { chatInput, waitForConnected } from './fixtures/selectors';
import { freshChat } from './fixtures/session-setup';
import { GatewayProcess } from './fixtures/gateway-process';
import { SCRIPTED_ANSWER_ID, openSignedIn, startScriptedModel } from './fixtures/scripted-model';

test.setTimeout(240_000);

const MODEL = 'mock-model-a';
const SECRET = 'sk-live-1234567890';
const DETAIL_ONLY = 'DETAIL-ONLY-7Q';
const ANSWER = 'The scripted model answered.';

test('T-35: the Detail level replaces the Verbose chat switch and shows each level (S-60 to S-64)', async ({ page }) => {
  const model = await startScriptedModel([MODEL], (_call, index) => index === 0
    ? { status: 401, body: { error: { message: `Incorrect API key provided: ${SECRET}`, api_key: SECRET, note: DETAIL_ONLY } } }
    : { answer: ANSWER });
  let gateway: GatewayProcess | undefined;
  try {
    gateway = await GatewayProcess.start({ apiBase: model.url, model: MODEL, adminPassword: 'admin1234' });
    const turns: { session_id: string; turn_id: string }[] = [];
    page.on('websocket', (ws) => ws.on('framereceived', ({ payload }) => {
      const frame = JSON.parse(String(payload)) as { session_id?: unknown; turn_id?: unknown };
      if (typeof frame.session_id === 'string' && typeof frame.turn_id === 'string' && frame.turn_id !== '') {
        turns.push({ session_id: frame.session_id, turn_id: frame.turn_id });
      }
    }));
    await openSignedIn(page, gateway);
    await expect(chatInput(page)).toBeVisible({ timeout: 15_000 });
    await waitForConnected(page);
    await freshChat(page);
    await chatInput(page).fill('Say hello.');
    await chatInput(page).press('Enter');

    // S-60 L3 at Normal: the failure is shown, without technical details.
    await expect(page.getByText(/API key/).first()).toBeVisible({ timeout: 60_000 });
    await expect(page.getByText('Technical details')).toHaveCount(0);
    expect(turns.length, 'the failed turn must have sent frames naming it').toBeGreaterThan(0);
    const failed = turns[0];

    // S-61: a three-way Detail level, Normal first, and no Verbose chat switch.
    await page.goto(`${gateway.baseURL}/#/settings?tab=chat`);
    await expect(levelControl(page)).toBeVisible({ timeout: 10_000 });
    for (const name of ['Normal', 'Verbose', 'Debug'] as const) await expect(levelOption(page, name)).toBeVisible();
    await expectSelected(levelOption(page, 'Normal'));
    await expect(page.getByRole('switch', { name: /verbose chat/i })).toHaveCount(0);
    await expect(page.getByText(/verbose chat/i)).toHaveCount(0);
    await page.goBack();

    // S-63: details received while at Normal appear at Verbose, collapsed.
    await chooseLevel(page, gateway, 'Verbose');
    await expect(page.getByText('Technical details').first()).toBeVisible({ timeout: 10_000 });
    await expect(page.getByText(DETAIL_ONLY).first()).toBeHidden();

    // S-60 L3 at Debug: open. S-62: secrets masked. S-64: ids shown.
    await chooseLevel(page, gateway, 'Debug');
    await expect(page.getByText(DETAIL_ONLY).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('body')).toContainText('[redacted]');
    await expect(page.locator('body')).not.toContainText(SECRET);
    await expect(page.locator('body')).toContainText(failed.session_id);
    await expect(page.locator('body')).toContainText(failed.turn_id);
    // S-64: the failed reply's Technical details name both ids.
    const failedDetails = page.getByTestId('error-detail-disclosure');
    const chatIdLine = new RegExp(`Chat ID\\W+${failed.session_id}`, 'i');
    const turnIdLine = new RegExp(`Turn ID\\W+${failed.turn_id}`, 'i');
    await expect(failedDetails).toContainText(chatIdLine);
    await expect(failedDetails).toContainText(turnIdLine);

    // S-64: a successful call's raw exchange is never shown.
    await chatInput(page).fill('Say hello again.');
    await chatInput(page).press('Enter');
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 60_000 });
    await expect(page.locator('body')).not.toContainText(SCRIPTED_ANSWER_ID);

    // S-64: after a reload the failed reply has no stored details. At Debug its
    // Technical details still show the chat ID and the turn ID; at Verbose,
    // with no ids to show, the part stays away.
    await page.reload();
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 30_000 });
    await expect(failedDetails).toContainText(chatIdLine, { timeout: 30_000 });
    await expect(failedDetails).toContainText(turnIdLine);
    await chooseLevel(page, gateway, 'Verbose');
    await expect(page.getByText(ANSWER)).toBeVisible({ timeout: 30_000 });
    await expect(failedDetails).toHaveCount(0);
  } finally {
    if (gateway) await gateway.stop();
    await model.close();
  }
});
