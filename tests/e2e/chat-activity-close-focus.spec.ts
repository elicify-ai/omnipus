import { expect, type Locator, type Page } from '@playwright/test';
import { activityFocusTest as test, type Traffic } from './fixtures/chat-history-paging/harness';
import { ACTIVITY_HELPERS, ACTIVITY_PARENT_PARTIAL, ACTIVITY_PARENT_SUFFIX } from './fixtures/parent-wake-provider';
import { openSessionByDeepLink } from './fixtures/session-setup';

// #2313, helper-plan-activity-2313-spec: close returns to the exact opening
// button if it survives, else to the message box of the chat that opened it.
test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 1000 } });
test.describe.configure({ retries: 0 });
test.setTimeout(120_000);

const [first, second] = ACTIVITY_HELPERS;
const chat = (page: Page, id: string) => page.locator(`[data-active-session-id="${id}"]`);
const sheet = (page: Page) => page.getByRole('dialog', { name: 'Activity', exact: true });
const idleButton = (page: Page, id: string) => chat(page, id).getByRole('button', { name: 'Open Activity', exact: true });
const pill = (page: Page, id: string) => chat(page, id).getByTestId('activity-bar');

async function openChat(page: Page, id: string, origin: string, traffic: Traffic) {
  await openSessionByDeepLink(page, id, origin);
  await expect.poll(() => traffic.frames.some((frame) => frame.type === 'catch_up_complete' && frame.session_id === id),
    { message: 'this browser is attached to chat A and caught up' }).toBe(true);
}

async function send(page: Page, id: string, prompt: string) {
  const input = chat(page, id).getByTestId('chat-input');
  await expect(input).toBeEnabled();
  await expect(chat(page, id).getByTestId('stop-btn')).toBeHidden();
  await input.fill(prompt);
  await page.keyboard.press('Enter');
}

async function started(traffic: Traffic, sessionId: string, label: string, from: number) {
  const starts = () => traffic.frames.slice(from).flatMap((frame) =>
    frame.type === 'subagent_start' && frame.session_id === sessionId && frame.task_label === label ? [frame] : []);
  await expect.poll(() => starts().length, { message: `${label} starts in the observed chat` }).toBe(1);
  const [start] = starts();
  expect(start.child_session_id, 'launch has a real child session').toBeDefined();
  return start;
}

async function openWithKeyboard(page: Page, trigger: Locator) {
  await expect(trigger).toBeVisible();
  await expect(trigger).toBeEnabled();
  const opener = await trigger.elementHandle();
  if (!opener) throw new Error('Activity opener detached before keyboard activation');
  // Use the browser's actual tab order, not locator.press() (which focuses the
  // target for you) or an injected focus call. Stop after a bounded traversal.
  const isOpenerFocused = () => opener.evaluate((node) => node === document.activeElement);
  for (let tabs = 0; tabs < 100 && !(await isOpenerFocused()); tabs++) await page.keyboard.press('Tab');
  expect(await isOpenerFocused(), 'the exact Activity button is keyboard reachable').toBe(true);
  await page.keyboard.press('Enter');
  await expect(sheet(page)).toBeVisible();
  await expect(sheet(page)).toHaveAttribute('data-state', 'open');
  const dialog = await sheet(page).elementHandle();
  if (!dialog) throw new Error('Activity sheet detached before taking focus');
  await expect.poll(() => dialog.evaluate((node) => node.contains(document.activeElement)),
    { message: 'the real sheet takes focus from the opening button' }).toBe(true);
  return { opener, dialog };
}

async function escapeSheet(page: Page, dialog: Awaited<ReturnType<typeof openWithKeyboard>>['dialog']) {
  expect(await dialog.evaluate((node) => node.isConnected && node.contains(document.activeElement)),
    'Escape is pressed inside the still-mounted Activity sheet').toBe(true);
  const closeEvent = await dialog.evaluateHandle((node) => {
    const observed = { fired: false };
    node.addEventListener('focusScope.autoFocusOnUnmount', () => { observed.fired = true; }, { once: true });
    return observed;
  });
  await page.keyboard.press('Escape');
  // Observe the real Radix focus-scope event, which can follow DOM detachment.
  // Neither ARIA hiding nor the end of an animation proves it has fired.
  await expect.poll(() => dialog.evaluate((node) => node.isConnected),
    { message: 'the exact sheet unmounts after Escape' }).toBe(false);
  await expect.poll(() => closeEvent.evaluate((observed) => observed.fired),
    { message: 'the real sheet releases its focus scope after Escape' }).toBe(true);
}

for (const motion of ['no-preference', 'reduce'] as const) {
  test.describe(`Activity sheet close (${motion})`, () => {
    test.use({ contextOptions: { reducedMotion: motion } });

    test('Escape focuses the exact surviving opener in chat A', async ({ page, activityChat }) => {
      const { origin, sessionId, provider, observe } = activityChat;
      const traffic = observe(page);
      await openChat(page, sessionId, origin, traffic);
      expect(await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches)).toBe(motion === 'reduce');
      const from = traffic.frames.length;
      await send(page, sessionId, first.prompt);
      await started(traffic, sessionId, first.label, from);
      await expect.poll(provider.requestedHelpers).toEqual([first.label]);
      await expect(pill(page, sessionId)).toHaveAccessibleName('Agents — 1 running');
      const { opener, dialog } = await openWithKeyboard(page, pill(page, sessionId));
      await expect(sheet(page).getByTestId('activity-section-running').getByText(first.label, { exact: true })).toBeVisible();
      await escapeSheet(page, dialog);
      await expect.poll(() => opener.evaluate((node) => node.isConnected && node === document.activeElement),
        { message: 'Escape restores focus to the same opening button node, not a lookalike' }).toBe(true);
      expect([...provider.failures(), ...traffic.failures]).toEqual([]);
    });

    test('Escape focuses chat A’s enabled message box when the idle opener is replaced', async ({ page, context, activityChat }) => {
      const { origin, sessionId, provider, observe } = activityChat;
      const traffic = observe(page);
      await openChat(page, sessionId, origin, traffic);
      expect(await page.evaluate(() => matchMedia('(prefers-reduced-motion: reduce)').matches)).toBe(motion === 'reduce');
      const from = traffic.frames.length;
      await send(page, sessionId, first.prompt);
      const firstStart = await started(traffic, sessionId, first.label, from);
      await expect.poll(provider.requestedHelpers).toEqual([first.label]);
      await expect(pill(page, sessionId)).toHaveAccessibleName('Agents — 1 running');
      await expect(page.getByText(`Launched ${first.label}.`, { exact: true })).toBeVisible();
      await expect(chat(page, sessionId).getByTestId('stop-btn')).toBeHidden();
      provider.releaseHelper(0);
      await expect.poll(() => traffic.frames.slice(from).some((frame) => frame.type === 'subagent_end' &&
        frame.session_id === sessionId && frame.span_id === firstStart.span_id && frame.status === 'success'),
      { message: 'the first helper actually completed successfully in A' }).toBe(true);
      await expect(page.getByText(`Acknowledged ${first.label}.`, { exact: true })).toBeVisible();
      await expect(chat(page, sessionId).getByTestId('stop-btn')).toBeHidden();

      // The sheet is modal. Another real tab attached to A sends the second
      // message without clicking outside, dismissing, or bypassing its focus trap.
      const sender = await context.newPage();
      const senderTraffic = observe(sender);
      await openChat(sender, sessionId, origin, senderTraffic);
      await page.bringToFront();
      await expect(pill(page, sessionId)).toHaveCount(0);
      const { opener, dialog } = await openWithKeyboard(page, idleButton(page, sessionId));
      await expect(sheet(page).getByRole('heading', { name: 'Recently finished', exact: true })).toBeVisible();
      await expect(sheet(page).getByText(first.label, { exact: true })).toBeVisible();
      const continuity = await dialog.evaluateHandle((node) => {
        let interrupted = false;
        const check = (records: MutationRecord[]) => {
          interrupted ||= records.some((record) => record.type === 'attributes' ||
            Array.from(record.removedNodes).some((removed) => removed.contains(node)));
        };
        const observer = new MutationObserver(check);
        observer.observe(node, { attributes: true, attributeFilter: ['data-state'] });
        observer.observe(document, { childList: true, subtree: true });
        return { finish: () => {
          check(observer.takeRecords());
          observer.disconnect();
          return !interrupted && node.isConnected && node.getAttribute('data-state') === 'open';
        } };
      });

      const beforeSecond = traffic.frames.length;
      await sender.bringToFront();
      await send(sender, sessionId, second.prompt);
      const secondStart = await started(traffic, sessionId, second.label, beforeSecond);
      expect(secondStart.span_id).not.toBe(firstStart.span_id);
      expect(secondStart.child_session_id).not.toBe(firstStart.child_session_id);
      await expect.poll(provider.requestedHelpers).toEqual([first.label, second.label]);
      await page.bringToFront();
      await expect.poll(() => opener.evaluate((node) => node.isConnected),
        { message: 'the actual idle opener detaches, not just changes its name or visibility' }).toBe(false);
      await expect(pill(page, sessionId)).toBeVisible();
      await expect(pill(page, sessionId).getByTestId('activity-bar-label')).toHaveText('1 running');
      await expect(sheet(page).getByTestId('activity-section-running').getByText(second.label, { exact: true })).toBeVisible();
      expect(await continuity.evaluate((watch) => watch.finish()), 'the same sheet stayed mounted and open through replacement').toBe(true);

      const input = chat(page, sessionId).getByTestId('chat-input');
      await expect(input).toBeVisible();
      await expect(input).toBeEnabled();
      expect([...provider.failures(), ...traffic.failures, ...senderTraffic.failures]).toEqual([]);
      await escapeSheet(page, dialog);
      await expect(input, 'missing opener: Escape restores focus to chat A’s message box').toBeFocused();
      await expect(input).toBeEnabled();
      await expect(pill(page, sessionId), 'the replacement pill exists but must not receive focus').toBeVisible();
      await expect(pill(page, sessionId)).not.toBeFocused();
    });
  });
}

// Part 2 follow-up: a running helper opens Activity, but it is the parent
// reply that must still be streaming when Escape closes the dialog.
test('Escape closes Activity without stopping the active parent reply', async ({ page, activityChat }) => {
  const { origin, sessionId, provider, observe } = activityChat;
  const traffic = observe(page);
  await openChat(page, sessionId, origin, traffic);
  const releaseParent = provider.holdParentReply();
  const from = traffic.frames.length;
  await send(page, sessionId, first.prompt);
  await started(traffic, sessionId, first.label, from);
  await expect.poll(provider.requestedHelpers).toEqual([first.label]);

  const parentTokens = () => traffic.frames.slice(from).flatMap((frame) =>
    frame.type === 'token' && frame.session_id === sessionId ? [frame] : []);
  await expect.poll(() => parentTokens().map((frame) => frame.content).join(''),
    { message: 'only the held prefix has reached the parent chat' }).toBe(ACTIVITY_PARENT_PARTIAL);
  const [{ turn_id: turnId, message_id: messageId }] = parentTokens();
  if (!turnId || !messageId) throw new Error('Held parent token did not identify its turn and reply');
  const parentDone = () => traffic.frames.slice(from).flatMap((frame) =>
    frame.type === 'done' && frame.session_id === sessionId && frame.turn_id === turnId ? [frame] : []);
  const parent = chat(page, sessionId);
  const stop = parent.getByTestId('stop-btn');
  const reply = parent.getByTestId('assistant-message').and(parent.locator(`[data-turn-id="${turnId}"]`))
    .filter({ hasText: ACTIVITY_PARENT_PARTIAL });
  await expect(reply.getByText(ACTIVITY_PARENT_PARTIAL, { exact: true })).toBeVisible();
  await expect(stop).toBeVisible();
  const { dialog } = await openWithKeyboard(page, pill(page, sessionId));
  await expect(sheet(page).getByTestId('activity-section-running').getByText(first.label, { exact: true })).toBeVisible();
  await expect(reply, 'the parent reply is still running with Activity open').toHaveAttribute('data-status', 'running');
  expect(parentDone(), 'the held parent turn has not completed before Escape').toEqual([]);

  const beforeEscape = traffic.cancels.length;
  await escapeSheet(page, dialog);
  await expect(stop, 'closing Activity leaves the parent Stop control available').toBeVisible();
  await expect(reply, 'the same parent reply is still running before release').toHaveAttribute('data-status', 'running');
  expect(parentDone(), 'the parent did not terminate on Escape').toEqual([]);
  expect(traffic.cancels.slice(beforeEscape), 'Escape sent no cancel frame before release').toEqual([]);

  releaseParent();
  await expect.poll(() => parentDone().map((frame) => frame.message_id),
    { message: 'the original parent turn completes with the original reply ID' }).toEqual([messageId]);
  const final = ACTIVITY_PARENT_PARTIAL + ACTIVITY_PARENT_SUFFIX;
  const originalReplyTokens = parentTokens().filter((frame) => frame.turn_id === turnId && frame.message_id === messageId);
  expect(originalReplyTokens.map((frame) => frame.content).join(''), 'the final text streamed to the original reply ID').toBe(final);
  await expect(reply.getByText(final, { exact: true }), 'the original parent reply displays the exact final text').toBeVisible();
  await expect(reply).toHaveAttribute('data-status', 'complete');
  await expect(stop).toBeHidden();
  expect(traffic.cancels.slice(beforeEscape), 'Escape sent no cancel frame through parent completion').toEqual([]);
  expect([...provider.failures(), ...traffic.failures]).toEqual([]);
});
