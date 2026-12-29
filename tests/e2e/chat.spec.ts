import { expect, type Page } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { expectA11yClean } from './fixtures/a11y';
import { chatInput, assistantMessages, userMessages, tokenCounter, waitForConnected } from './fixtures/selectors';
import { freshChat, originOf } from './fixtures/session-setup';
import { createPlainReplyAgent } from './fixtures/plain-reply-agent';
import { sessionMessages } from './fixtures/session-history';
import { installPaintAttachInput, replayPaintFrames } from './fixtures/attach-replay-paint';
import type { ClientFrame, ServerFrame } from '../../src/lib/api/generated/asyncapi-types';

// Global storageState provides pre-authenticated session (see playwright.config.ts + global-setup.ts).

// R2/R3: real app/runtime/virtualizer and browser layout; only the WS peer is
// deterministic here. R1/R9 separately use product-seeded real-gateway history.
test('attach replay paints history once at the bottom without intermediate rows', async ({ page, consoleErrors }) => {
  test.setTimeout(90_000);
  await expect(chatInput(page)).toBeVisible();
  const { sessionId } = await freshChat(page, /Mia/i);
  // Squad-lead test-setup decision Q1 A: this synthetic case tests replay
  // painting, NOT automatic attach sizing/geometry (T07/T16/T28). Only the
  // browser WS boundary sends explicit valid100/20; real consumers are untouched.
  const observations: Array<{ rows: number; running: number }> = [];
  let completed = false;
  await page.routeWebSocket(/\/api\/v1\/chat\/ws/, socket => {
    socket.onMessage(async raw => {
      const request = JSON.parse(String(raw)) as ClientFrame;
      if (request.type === 'ping') { socket.send(JSON.stringify({ type: 'pong' })); return; }
      if (request.type !== 'attach_session' || request.session_id !== sessionId) return;
      // Generated request validation + captured-wire100/20 guard;60 source
      // groups/90 logical rows, exactly the original122 observed deliveries.
      const frames: ServerFrame[] = replayPaintFrames(request);
      for (const frame of frames) {
        socket.send(JSON.stringify(frame));
        await page.evaluate(() => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
        observations.push(await page.evaluate(() => ({
          rows: document.querySelectorAll('[data-testid="virtualized-message-list"] [data-message-role]').length,
          running: document.querySelectorAll('[data-testid="reply-status-indicator"]').length,
        })));
      }
      socket.send(JSON.stringify({ type: 'catch_up_complete', session_id: sessionId, seq: 100, boot_id: 'replay-browser', mode: 'snapshot' } satisfies ServerFrame));
      completed = true;
    });
  });
  // routeWebSocket installs a replacement WebSocket constructor on reload.
  // Install the approved input wrapper AFTER that shim, not on the retired one.
  await installPaintAttachInput(page, sessionId);
  await page.reload();
  await expect.poll(() => completed).toBe(true);
  // Positive control: the peer sent every frame and the final history really
  // rendered. Zero partial rows alone could otherwise mean the test was blind.
  expect(observations).toHaveLength(122);
  expect(observations.filter(sample => sample.rows > 0 || sample.running > 0)).toEqual([]);
  const viewport = page.getByTestId('virtualized-message-list');
  await expect(viewport.getByText('REPLAY_LAST_ROW', { exact: true })).toBeVisible();
  await expect.poll(() => viewport.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThanOrEqual(1);
  expect(await viewport.evaluate(el => el.scrollHeight > el.clientHeight)).toBe(true);
  expect(consoleErrors).toEqual([]);
});

// A completed message can precede a stop-button transition. Keep the
// follow-up guard and its existing timing for the multi-turn and queue checks.
async function waitForTurnFullyDone(page: Page, gapMs = 8_000): Promise<void> {
  const stopBtn = page.locator('[data-testid="stop-btn"]');
  try {
    // If the stop button reappears within gapMs, a follow-up LLM call is in progress.
    await expect(stopBtn).toBeVisible({ timeout: gapMs });
    // Stop button appeared — wait for it to vanish (follow-up LLM call done).
    await expect(stopBtn).not.toBeVisible({ timeout: 180_000 });
  } catch {
    // This is a best-effort follow-up guard; callers check reply counts.
  }
}

test.beforeEach(async ({ page }) => {
  await page.goto('/');
});

test(
  '(a) send a message and receive an LLM response with token/cost update',
  async ({ page }) => {
    const openChat = await createPlainReplyAgent(page);
    await openChat();
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });
    await input.fill('Say exactly: "hello world"');

    const msgsBefore = await assistantMessages(page).count();
    await input.press('Enter');

    await expect(assistantMessages(page)).toHaveCount(msgsBefore + 1, { timeout: 60_000 });

    // Token/cost UI moved out of the header banner into the composer's
    // context row (src/components/chat/composer/TokenCounter.tsx) — see
    // ChatControls.tsx's doc comment. The header banner is now solely the
    // workspace top-bar (hamburger + tab strip + "Open browser").
    const tokens = tokenCounter(page);
    await expect(tokens).toBeVisible({ timeout: 10_000 });
    await expect(tokens).toContainText(/\d+/, { timeout: 10_000 });

    await expectA11yClean(page);
  },
);

test(
  '(b) multi-turn retention: turn 3 references content from turn 1',
  async ({ page }) => {
    // Keep the original ceiling for all three reply and follow-up waits.
    test.setTimeout(1_800_000);

    // Keep question and approval cards out of this retention check.
    const openChat = await createPlainReplyAgent(page);
    await openChat();
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });
    await expect(assistantMessages(page)).toHaveCount(0, { timeout: 10_000 });

    await input.fill('In my first message, my serial number is XYZQUUX7734.');
    await input.press('Enter');
    await expect(assistantMessages(page)).toHaveCount(1, { timeout: 300_000 });
    await waitForTurnFullyDone(page, 8_000);

    await input.fill('What is 2 + 2?');
    await input.press('Enter');
    // Wait for turn 2 to FULLY COMPLETE (same guard as turn 1).
    await expect(assistantMessages(page)).toHaveCount(2, { timeout: 300_000 });
    await waitForTurnFullyDone(page, 8_000);

    await input.fill(
      'Look back at my first message in THIS conversation — what serial number ' +
        'did I mention? Echo it back verbatim.',
    );
    await input.press('Enter');

    // Wait for turn 3 to FULLY COMPLETE. Verify XYZQUUX7734 appears in the completed
    // responses (turn 1 ack, turn 3 echo-back, or both — any match suffices).
    await expect(assistantMessages(page)).toHaveCount(3, { timeout: 300_000 });
    await waitForTurnFullyDone(page, 8_000);
    const serialMsgs = assistantMessages(page).filter({ hasText: /XYZQUUX7734/i });
    const serialCount = await serialMsgs.count();
    expect(serialCount).toBeGreaterThanOrEqual(1);
  },
);

// Test (c) covered the retired composer agent picker.

test(
  '(d) fresh chat clears the message list and picks a fresh session_id',
  async ({ page }) => {
    const openChat = await createPlainReplyAgent(page);
    const firstChat = await openChat();
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });
    await input.fill('First message in session');
    await input.press('Enter');
    await expect(assistantMessages(page)).toHaveCount(1, { timeout: 60_000 });

    // The agent row's "New chat with <Agent>" button this test was named for
    // is REMOVED (founder decision D7 — capability stays, UI access point
    // gone); freshChat is the replacement seam.
    const second = await openChat();

    await expect(assistantMessages(page)).toHaveCount(0, { timeout: 10_000 });

    // S5-08: the old tail asserted only `second.sessionId !== firstChat.sessionId`.
    // That can NEVER fail — POST /api/v1/sessions mints a fresh id on every
    // call, so it tested the fixture, not the product. Pin the state that
    // actually differs: the FIRST chat still owns its message on the server
    // while the second is genuinely empty. "The same thread with its history
    // hidden" would make the two reads identical and fail here.
    const origin = originOf(page);
    const firstMessages = await sessionMessages(page, origin, firstChat.sessionId);
    const secondMessages = await sessionMessages(page, origin, second.sessionId);
    expect(
      firstMessages.filter((m) => m.role === 'user'),
      'the first chat keeps its user message server-side — the fresh chat did not replace it',
    ).toHaveLength(1);
    expect(
      secondMessages,
      'the fresh chat is empty on the server too — not the same thread with its history hidden',
    ).toHaveLength(0);
  },
);

test(
  '(e) cancel streaming mid-reply — stop button appears then disappears, input re-enables',
  async ({ page }) => {
    // This test stops a long prose reply, not a tool call or handoff.
    const openChat = await createPlainReplyAgent(page);
    await openChat();
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });

    await input.fill(
      'Explain in deep technical detail how the Internet routes packets, ' +
        'including the OSI model layers, BGP, IP addressing (v4 and v6), ' +
        'TCP handshake, DNS resolution, NAT traversal, congestion control, ' +
        'TLS handshake. At least 1500 words. Do not call any tool, just write prose.',
    );
    await input.press('Enter');

    const stopBtn = page.locator('button[aria-label="Stop generation"]');
    // Leave room for model and connection startup before stopping the reply.
    await expect(stopBtn).toBeVisible({ timeout: 30_000 });
    await stopBtn.click();

    await expect(stopBtn).not.toBeVisible({ timeout: 15_000 });
    await expect(chatInput(page)).toBeEnabled({ timeout: 15_000 });
  },
);

test(
  '(f) queue-on-disconnect: messages sent during WS disconnect send in order after reconnect',
  // Investigation (closing the #105 skip) found the store-level queue
  // mechanics (useChatStore's outboundQueue/pendingDrainQueue/
  // enqueueOutboundMessage/drainOutboundQueue/maybeDrainNext — see
  // src/store/chat.outbound-queue.test.ts) were ALREADY fully implemented
  // and unit-tested, and the outbound-queue-indicator banner + reconnect
  // banner + composer placeholder/aria-labels already assumed the composer
  // stays usable while reconnecting. The one missing piece: ChatScreen.tsx's
  // `inputEnabled` gate required strict `isConnected`, which is
  // unconditionally false during the whole 'reconnecting'/'slow' retry
  // window — so the native `disabled` attribute silently blocked the only
  // real-UI path into the queue, making the entire mechanism unreachable by
  // an actual user. Fixed in ChatScreen.tsx (see that file's `inputEnabled`
  // comment) to allow typing/sending while reconnecting; this test drives
  // the real, now-reachable path end-to-end. Deterministic component-level
  // coverage of the same fix lives in
  // src/components/chat/ChatScreen.outbound-queue.test.tsx.
  async ({ page, context }) => {
    // This test takes the browser OFFLINE on purpose, so Chrome logs
    // "WebSocket connection ... failed: net::ERR_INTERNET_DISCONNECTED".
    // That is the scenario, not a defect: asserting zero console errors here
    // would be asserting the test does not do its job.
    //
    // Opted out per test rather than by adding ERR_INTERNET_DISCONNECTED to
    // the fixture's CONSOLE_ERROR_ALLOWLIST, which would blind EVERY other
    // test in the suite to a real WebSocket failure -- the exact way that gate
    // was blind in 30 of 33 specs before it was wired up.
    test.info().annotations.push({
      type: 'expects-console-errors',
      description: 'goes offline on purpose to test outbound queueing',
    })
    // Budget: this test drains TWO real LLM turns sequentially after
    // reconnect (maybeDrainNext sends the queue one message at a time, only
    // once each prior turn's `done` frame arrives — see store/chat.ts), on
    // top of the setup/offline/reconnect steps' own timeouts below. Ceiling:
    // 15+15+10+10 (setup) + 2*5 (indicator checks) + 120 (drain) + 20
    // (banner clear) + 180 (both replies) + 188 (waitForTurnFullyDone worst
    // case, mirroring test (b)'s own documented 8+180s ceiling) ≈ 570s.
    // Rounded up with real headroom for CI scheduling/LLM jitter.
    test.setTimeout(900_000);

    // A fresh chat isolates the two queued messages from history and tool prompts.
    const openChat = await createPlainReplyAgent(page);
    await openChat();
    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 15_000 });
    await expect(input).toBeEnabled({ timeout: 15_000 });
    // An enabled composer can be offline; confirm the socket before dropping it.
    await waitForConnected(page, { timeout: 15_000 });
    await expect(assistantMessages(page)).toHaveCount(0, { timeout: 10_000 });

    // Go offline — the browser drops the WS (same mechanism verified in
    // ws-reconnect.spec.ts's online_event_triggers_reconnect) and the SPA
    // enters its automatic reconnect-retry loop.
    await context.setOffline(true);

    // A short disconnect is deliberately quiet (#823); queued messages carry
    // their own status instead of a global reconnect banner.
    await expect(page.getByTestId('connection-status-line')).not.toBeVisible();

    // The composer must stay usable during the reconnect-retry window (the
    // #105 fix) — NOT disabled, NOT silently inert. Type and submit TWO
    // messages while still fully offline, to prove ordering across the
    // queue as well as buffering itself.
    //
    // Each buffered message appears immediately with its own Clock status.
    await expect(input).toBeEnabled();
    await input.fill('Say exactly: QUEUEDONE');
    await input.press('Enter');
    await expect(page.getByRole('button', { name: 'Not sent yet, will be sent automatically' })).toHaveCount(1, { timeout: 5_000 });
    await input.fill('Say exactly: QUEUEDTWO');
    await input.press('Enter');
    await expect(page.getByRole('button', { name: 'Not sent yet, will be sent automatically' })).toHaveCount(2, { timeout: 5_000 });

    // Neither message has been dispatched yet, but both user bubbles and
    // their per-message status are visible.
    expect(await assistantMessages(page).count()).toBe(0);
    expect(await userMessages(page).count()).toBe(2);

    // Reconnect.
    await context.setOffline(false);

    // The queue drains automatically, ONE message at a time as each turn
    // completes (see maybeDrainNext in store/chat.ts) — wait for the
    // per-message Clock states to clear...
    await expect(page.getByRole('button', { name: 'Not sent yet, will be sent automatically' })).toHaveCount(0, { timeout: 120_000 });
    await expect(page.getByTestId('connection-status-line')).not.toBeVisible({ timeout: 20_000 });

    // ...then for BOTH replies to actually arrive — proving the messages
    // were genuinely sent and answered, not just silently dequeued.
    await expect(assistantMessages(page)).toHaveCount(2, { timeout: 180_000 });
    await waitForTurnFullyDone(page, 8_000);

    // Order: the two queued user messages must appear in the order they
    // were typed (one, then two) — not reordered by the queue/drain
    // mechanism (see the chat.ts store's own FIFO-ordering doc comments on
    // drainOutboundQueue/maybeDrainNext).
    await expect(userMessages(page).nth(0)).toContainText('QUEUEDONE');
    await expect(userMessages(page).nth(1)).toContainText('QUEUEDTWO');

    await expectA11yClean(page);
  },
);
