import { readFileSync } from 'node:fs';
import { expect, test, type Locator } from '@playwright/test';
import { GatewayProcess } from './fixtures/gateway-process';
import { seedHelperHandBackTranscript } from './fixtures/helper-hand-back-transcript';
import { completeLoginForm } from './fixtures/login';
import { openSessionByDeepLink } from './fixtures/session-setup';
import { createTerminalSession } from './fixtures/terminal-outcome-acceptance';

const HAND_BACK = /^A delegated session handed back \(final\):/;

function authoredHandBack(): string {
  const transcript = readFileSync(new URL('./fixtures/helper-hand-back-transcript.jsonl', import.meta.url), 'utf8');
  const matches = transcript.trimEnd().split('\n').flatMap(line => {
    const event: unknown = JSON.parse(line).helper_event;
    if (!event || typeof event !== 'object' || !('kind' in event) || event.kind !== 'finished' ||
      !('text' in event) || typeof event.text !== 'string' || !HAND_BACK.test(event.text)) return [];
    return [event.text];
  });
  expect(matches, 'fixture supplies exactly one final helper event').toHaveLength(1);
  return matches[0];
}
const CRASH_ERROR = /\bReact error #185\b|\bMaximum update depth exceeded\b/i;
const ERROR_PAGE = 'Something went wrong loading this page.';

// A fresh browser and a private gateway; this row never sends a model request.
test.use({ viewport: { width: 1280, height: 900 }, storageState: { cookies: [], origins: [] } });
test.describe.configure({ retries: 0 });

async function waitForListRest(list: Locator, label: string, assertHealthy: () => Promise<void>, atEnd = false) {
  let previous: string | undefined;
  await expect.poll(async () => {
    const layout = await list.evaluateAll(([list]) => {
      if (!list || !list.clientHeight || list.getAttribute('aria-busy') === 'true') return null;
      const rows = [...list.querySelectorAll('[data-index]')].map((row) => {
        const { top, height } = row.getBoundingClientRect();
        return [row.getAttribute('data-index'), top, height];
      });
      if (!rows.length) return null;
      return { top: list.scrollTop, total: list.scrollHeight, view: list.clientHeight, rows };
    });
    await assertHealthy();
    // scrollHeight and clientHeight are integers; scrollTop can be fractional.
    const eligible = layout && (!atEnd || Math.abs(layout.total - layout.view - layout.top) <= 1);
    const current = eligible ? JSON.stringify(layout) : undefined;
    const stable = current !== undefined && current === previous;
    previous = current;
    return stable;
  }, { message: label }).toBe(true);
}

test('repeatedly opening a saved helper hand-back keeps the chat working', async ({ context }) => {
  const errors: string[] = [];
  context.on('page', (page) => {
    page.on('console', (message) => {
      const text = message.text();
      if (message.type() === 'error' && CRASH_ERROR.test(text)) errors.push(`console error: ${text}`);
    });
    page.on('pageerror', (error) => {
      if (CRASH_ERROR.test(error.message)) errors.push(`page error: ${error.message}`);
    });
  });

  const gateway = await test.step('SETUP: start the isolated gateway', () => GatewayProcess.start({
    apiBase: 'http://127.0.0.1:9/v1', model: 'made-up', adminUsername: 'line-reader',
  }));
  try {
    const sessionId = await test.step('SETUP: create and seed the saved chat', async () => {
      const { session, agent } = await createTerminalSession(gateway);
      await gateway.kill9();
      seedHelperHandBackTranscript(gateway, session.id, agent.id);
      await gateway.restart();
      const history = await gateway.apiFetch('GET', `/api/v1/sessions/${session.id}/messages?limit=20&min_rows=20`);
      expect(history.status, 'SETUP: the gateway can read the seeded transcript').toBe(200);
      return session.id;
    });
    await test.step('SETUP: sign in through the form', async () => {
      const signIn = await context.newPage();
      await signIn.goto(gateway.baseURL);
      await completeLoginForm(signIn, { username: gateway.adminUsername, password: gateway.adminPassword });
    });
    const page = await context.newPage();
    const list = page.getByTestId('virtualized-message-list');
    // Notifications spec :994: a finished helper event is visible at Normal, with a separate accessible Info prefix.
    const namedSummary = page.locator('summary[aria-label^="A delegated session handed back (final):"]');
    const disclosure = list.locator('[data-testid="helper-event-line"][data-helper-event-kind="finished"]').filter({ has: namedSummary });
    const summary = disclosure.locator('summary');
    const assertHealthy = async (label: string, requireList = false) => {
      const fallback = !page.isClosed() && await page.getByText(ERROR_PAGE, { exact: true }).count();
      const listMissing = requireList && (page.isClosed() || await list.count() === 0);
      const signals = fallback ? [...errors, ERROR_PAGE] : errors;
      if (signals.length) throw new Error(`${label}: chat page crashed\n${signals.join('\n')}`);
      if (listMissing) throw new Error(`${label}: the chat list is missing`);
    };

    await test.step('SETUP: open the saved chat at rest at its end', async () => {
      await openSessionByDeepLink(page, sessionId, gateway.baseURL);
      await expect(page.getByTestId('chat-open-cover'), 'SETUP: the opening cover is gone').toHaveCount(0);
      await waitForListRest(list, 'SETUP: two equal layout readings at the end of the chat',
        () => assertHealthy('SETUP: before any click'), true);
      await expect(disclosure, 'SETUP: one finished final hand-back in this saved chat').toHaveCount(1);
      await expect(summary).toHaveAttribute('aria-label', authoredHandBack());
      await expect(summary, 'SETUP: the final helper hand-back is drawn').toBeVisible();
      await expect(disclosure, 'SETUP: the hand-back starts closed').toHaveJSProperty('open', false);
      const neighbourHeights = await summary.evaluate((element) => {
        const row = element.closest('[data-index]');
        if (!row) return [];
        const index = Number(row.getAttribute('data-index'));
        return [row.previousElementSibling, row.nextElementSibling].flatMap((other) => {
          if (!other?.hasAttribute('data-index') || Math.abs(Number(other.getAttribute('data-index')) - index) !== 1) return [];
          return [other.getBoundingClientRect().height];
        });
      });
      expect(neighbourHeights, 'SETUP: a directly adjacent drawn row has zero height').toContain(0);
      const { total, view } = await list.evaluate((element) => ({ total: element.scrollHeight, view: element.clientHeight }));
      expect(total, 'SETUP: the list content is taller than its view').toBeGreaterThan(view);
      await assertHealthy('SETUP: before any click');
    });

    const states = [true, false, true, false, true, false];
    for (const [index, open] of states.entries()) {
      const click = index + 1;
      const label = `Click ${click} (${open ? 'open' : 'close'})`;
      const checkClickHealth = () => assertHealthy(label, true);
      await test.step(label, async () => {
        try {
          await summary.click();
          await waitForListRest(list, `${label}: the chat list comes to rest`, checkClickHealth);
          await expect(list, `${label}: the chat list stays visible`).toBeVisible();
          await expect(disclosure, `${label}: the disclosure has the requested state`).toHaveJSProperty('open', open);
          if (click === 5) {
            const text = summary.getByText(HAND_BACK);
            await expect(text, `${label}: the hand-back text is visible`).toBeVisible();
            const clipped = await text.evaluate((element) => element.scrollWidth > element.clientWidth);
            expect(clipped, `${label}: the opened text is no longer clipped to one line`).toBe(false);
          }
        } catch (error) {
          // A crash can remove the target before the click or a DOM check finishes.
          await checkClickHealth();
          throw new Error(`${label}: ${error instanceof Error ? error.message : String(error)}`, { cause: error });
        }
        await checkClickHealth();
      });
    }
    await assertHealthy('After the last click', true);
  } finally {
    await gateway.stop();
  }
});
