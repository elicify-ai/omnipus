import * as fs from 'fs';
import * as path from 'path';
import { expect, type Page, type WebSocketRoute } from '@playwright/test';
import { test } from './fixtures/console-errors';
import { expectA11yClean } from './fixtures/a11y';
import { chatInput, assistantMessages, userMessages, selectAgent, waitForConnected, DEFAULT_WORKSPACE_NAME } from './fixtures/selectors';
import { chatWireReceipt } from './fixtures/chat-wire-receipt';
import { expectTurnHeldMidStream, startHeldStreamProvider } from './fixtures/held-stream-provider';
import { Agent, MediaLibraryEntry, Session, SessionDetail, UploadFilesResponse, Workspace } from '../../src/lib/api/generated/schemas';
import { startScriptedReplyProvider } from './fixtures/scripted-reply-provider';
import type { Message, PermissionSettingsPatch, SessionCreateRequest } from '../../src/lib/api/generated/openapi-types';
import { ImageFailed, WsFrame } from '../../src/lib/api/generated/ws-schemas';
import { createServer } from 'node:http';
import { E2E_FALLBACK } from './fixtures/e2e-model';
import { seedChatHistoryDayPartitions } from './fixtures/chat-history';
import { sessionMessages } from './fixtures/session-history';
import { GatewayProcess } from './fixtures/gateway-process';
import { openSessionByDeepLink } from './fixtures/session-setup';
import { MEDIA_DOWNLOAD_CALL_ID, startMediaDownloadProvider } from './fixtures/media-download-provider';

// Global storageState provides test (a)'s shared-gateway session. Test (b)
// uses its own GatewayProcess, cookies, workspace and fresh Jim chat instead.

/**
 * Wait for any follow-up LLM call after the current assistant message settles.
 *
 * Mirrors waitForTurnFullyDone() from chat.spec.ts / memory-remember-recall.spec.ts /
 * recap-continuity.spec.ts (shared harness pattern, not extracted to a fixture —
 * see those files for the same copy). Root cause: the prompt in test (a) asks the
 * model for TWO sequential tool calls (browser_navigate, then browser_screenshot).
 * Each individual LLM completion segment can end with done:true — including the
 * one right after browser_navigate, BEFORE browser_screenshot has even been
 * called — which briefly flips isStreaming to false and makes data-status
 * "complete" appear on the assistant message. The `assistantMessages` count
 * assertion below only checks data-status !== "running", so it can resolve on
 * that premature mid-turn blip, long before the screenshot tool has run and the
 * media frame exists. Without this guard, the subsequent img assertion's 90s
 * budget starts from that early point instead of from real turn completion,
 * silently eating into the time the central e2e model (tests/e2e/e2e-model.json) has
 * to finish the second tool call.
 *
 * `followUpCeilingMs` is how long a follow-up LLM call (stop button visible
 * again) may run before this guard gives up waiting. Default 180s — the same
 * ceiling as test (a)'s own count assertion, kept for the two-browser-tool-call
 * flow. Test (b) does not use this advisory helper: its scripted provider
 * proves the send_file tool result returned through the loop, and its final
 * SENT reply and download assertions establish delivery directly.
 */
async function waitForTurnFullyDone(page: Page, gapMs = 8_000, followUpCeilingMs = 180_000): Promise<void> {
  const stopBtn = page.locator('[data-testid="stop-btn"]');
  try {
    // If the stop button reappears within gapMs, a follow-up LLM call is in progress.
    await expect(stopBtn).toBeVisible({ timeout: gapMs });
    // Stop button appeared — wait for it to vanish (follow-up LLM call done).
    await expect(stopBtn).not.toBeVisible({ timeout: followUpCeilingMs });
  } catch {
    // ADVISORY ONLY (inherited catch, not completion proof): this runs when
    // the stop button did not reappear within gapMs (the usual meaning: no
    // follow-up call) OR when the follow-up call's disappearance wait expired
    // (the turn may STILL be running). It deliberately does not decide
    // anything; the delivery assertions that follow are the oracle.
  }
}

// Scope the original shared-gateway navigation to (a), like the shared/live
// scopes in catchup-scenarios. The anonymous scope preserves its full title.
test.describe(() => {
test.beforeEach(async ({ page }) => {
  await page.goto('/');
});

// (a) screenshot test was updated for the v0.1.0-foundation 4-base roster.
// Max was retired per the .preview-doc/ concept (see pkg/coreagent/core.go).
// Switched to Mia (the Assistant), the canonical default agent, which has the
// web_search / browser tools and is what an end-user would actually use.
test(
  '(a) screenshot inline render: Mia screenshots example.com and renders an img',
  async ({ page }) => {
    // The screenshot flow exercises the LLM (tool selection) + Chromium
    // (screenshot) + SPA (media render). The central e2e model
    // (tests/e2e/e2e-model.json) is reliable but slower than the earlier pick,
    // so use an explicit generous budget rather than the 270s test.slow() ceiling.
    //
    // Budget (WORST-CASE ceiling, recomputed the same way chat.spec.ts (b) /
    // recap-continuity.spec.ts were fixed: test.setTimeout is a hard governor,
    // so it must sum every step's own worst-case timeout, INCLUDING the
    // waitForTurnFullyDone leg added below for the browser_navigate ->
    // browser_screenshot two-tool-call race):
    //   Sidebar agent selection + input visibility ..................... ~35s
    //   assistantMessages toHaveCount ceiling ........................... 180s
    //   waitForTurnFullyDone: gapMs(8s) + follow-up-call ceiling(180s) .. 188s
    //   mediaImg toBeVisible ceiling ...................................... 90s
    //   a11y scan ......................................................... 10s
    // Worst-case total: 35 + 180 + 188 + 90 + 10 = 503s.
    // Previous budget (420s) undercounted this the same way chat.spec.ts's old
    // budget did: it never accounted for the mid-turn done:true blip between
    // the two tool calls, so a real (if slow) completion could still hit the
    // outer test timeout.
    // New budget: 503s worst-case ceiling + ~19% margin for CI scheduling
    // jitter = 600s (10 min), a round number with real headroom.
    test.setTimeout(600_000);
    // Select Jim — the Planner & Orchestrator. Jim is the generalist *doer* with
    // browser automation in his soul; Mia is a router persona that (correctly)
    // hands browser tasks off rather than executing them, so she is the wrong
    // agent for a "do it now" screenshot. (Ray, the Scout, also has the browser
    // tools — either doer works; Jim is the canonical generalist.)
    // Sidebar row click is the only agent switch since the composer
    // AgentPicker was removed (nav commit e84ac0532; FR-029 no in-chat handover).
    await selectAgent(page, /Jim/i);

    const input = chatInput(page);
    await expect(input).toBeVisible({ timeout: 10_000 });

    const countBefore = await assistantMessages(page).count();
    // Explicit, single-tool instruction — mirrors the reliable phrasing used by
    // the delegate-based specs so the central e2e model (tests/e2e/e2e-model.json)
    // takes the screenshot itself instead of narrating or delegating.
    await input.fill(
      'Use the browser tools to take a screenshot of https://example.com and show it to me. ' +
        'Call browser_navigate then browser_screenshot yourself — do not delegate this.',
    );
    await input.press('Enter');

    await expect(assistantMessages(page)).toHaveCount(countBefore + 1, { timeout: 180_000 });

    // Guard against the premature-"complete" race described above: the prompt
    // forces two sequential tool calls (browser_navigate, browser_screenshot),
    // and the first LLM completion segment can end (done:true) before the
    // second tool call even starts. Wait out any follow-up call so the img
    // assertion's 90s budget starts from REAL turn completion, not a mid-turn
    // blip that happens to land before the screenshot has been taken.
    await waitForTurnFullyDone(page, 8_000);

    // InlineMedia in ChatScreen renders img tags for image media (ChatScreen.tsx:219)
    const mediaImg = page.locator('img[src*="/api/v1/media/"]').first();
    await expect(mediaImg).toBeVisible({ timeout: 90_000 });

    const dimensions = await mediaImg.evaluate((img: HTMLImageElement) => ({
      naturalWidth: img.naturalWidth,
      naturalHeight: img.naturalHeight,
    }));

    expect(dimensions.naturalWidth).toBeGreaterThanOrEqual(600);
    expect(dimensions.naturalHeight).toBeGreaterThanOrEqual(300);

    await expectA11yClean(page);
  },
);

});

const RETRY_PICTURE_PROMPT = 'A small red boat';
const RETRY_PICTURE_TEXT = `Make this picture again:\n${RETRY_PICTURE_PROMPT}`;
const RETRY_CALL_ID = 'browser-retry-real-picture';
const FOLLOW_UP_TEXT = 'I am waiting after the picture result.';

function pictureProviderText(content: unknown): string {
  if (typeof content === 'string') return content;
  return Array.isArray(content)
    ? content.map((part: { type?: string; text?: string }) => part.type === 'text' ? part.text ?? '' : '').join('')
    : '';
}

async function startPictureFollowUpProvider() {
  const evidence = { posts: 0, streamSteps: [] as string[], aborted: 0, failures: [] as string[] };
  const chunk = (delta: object, finish_reason: string | null) => `data: ${JSON.stringify({
    id: 'picture-follow-up', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
    choices: [{ index: 0, delta, finish_reason }],
  })}\n\n`;
  const server = createServer((request, response) => {
    if (request.method === 'POST') evidence.posts++;
    const buffers: Buffer[] = [];
    request.on('data', (buffer: Buffer) => buffers.push(buffer));
    request.on('end', () => {
      const json = (status: number, value: unknown) => {
        response.writeHead(status, { 'Content-Type': 'application/json' });
        response.end(JSON.stringify(value));
      };
      const reject = (reason: string) => {
        evidence.failures.push(reason);
        json(400, { error: { message: reason } });
      };
      if (request.method === 'GET' && /\/(v1\/)?models$/.test(request.url ?? '')) {
        json(200, { object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] });
        return;
      }
      if (request.method !== 'POST' || !/\/(v1\/)?chat\/completions$/.test(request.url ?? '')) { reject('unexpected provider route'); return; }
      // not-wire-format: read only the fields of the external scripted-provider request that prove correlation.
      let body: { stream?: boolean; messages?: Array<{ role?: string; content?: unknown; tool_call_id?: string }>;
        tools?: Array<{ function?: { name?: string } }> };
      try { body = JSON.parse(Buffer.concat(buffers).toString('utf8')) as typeof body; }
      catch { reject('invalid provider JSON'); return; }
      if (!body.stream) {
        json(200, { id: 'picture-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
          usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } });
        return;
      }
      const messages = body.messages ?? [];
      if (!messages.some(message => message.role === 'user' && pictureProviderText(message.content) === RETRY_PICTURE_TEXT)) {
        reject('expected the exact picture retry in the provider request'); return;
      }
      if (evidence.streamSteps.length === 0) {
        if (!body.tools?.some(tool => tool.function?.name === 'create_image')) { reject('create_image was not offered'); return; }
        evidence.streamSteps.push('retry turn called create_image');
        response.writeHead(200, { 'Content-Type': 'text/event-stream' });
        response.end(chunk({ role: 'assistant', tool_calls: [{ index: 0, id: RETRY_CALL_ID, type: 'function',
          function: { name: 'create_image', arguments: JSON.stringify({ prompt: RETRY_PICTURE_PROMPT }) } }] }, null) +
          chunk({}, 'tool_calls') + 'data: [DONE]\n\n');
        return;
      }
      const results = messages.filter(message => message.role === 'tool' && message.tool_call_id === RETRY_CALL_ID);
      // A provider cache marker can wrap the last tool result in a text part.
      if (evidence.streamSteps.length !== 1 || results.length !== 1 || !pictureProviderText(results[0].content).includes('no image model is chosen')) {
        reject(`expected one follow-up to the real create_image result; received ${results.length} matching tool results`); return;
      }
      evidence.streamSteps.push('picture follow-up is held');
      response.on('close', () => { if (!response.writableEnded) evidence.aborted++; });
      response.writeHead(200, { 'Content-Type': 'text/event-stream' });
      response.write(chunk({ role: 'assistant', content: FOLLOW_UP_TEXT }, null));
      // Do not end the stream. The gateway must cancel this actual request.
    });
  });
  const url = await new Promise<string>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') { reject(new Error('Picture follow-up provider did not bind a TCP port')); return; }
      resolve(`http://127.0.0.1:${address.port}`);
    });
  });
  return { url, evidence, close: () => new Promise<void>((resolve, reject) => {
    server.close(error => error ? reject(error) : resolve());
    server.closeAllConnections();
  }) };
}

async function observeStopWire(page: Page) {
  const received: WsFrame[] = [];
  const sent: WsFrame[] = [];
  const sockets: WebSocketRoute[] = [];
  const receipts: ReturnType<typeof chatWireReceipt>[] = [];
  await page.routeWebSocket(/\/api\/v1\/chat\/ws(?:\?|$)/, socket => {
    sockets.push(socket);
    const receipt = chatWireReceipt(sockets.length);
    receipts.push(receipt);
    const upstream = socket.connectToServer();
    socket.onMessage(raw => {
      const frame = WsFrame.parse(JSON.parse(raw.toString()));
      sent.push(frame);
      receipt.sent(frame);
      upstream.send(raw);
    });
    upstream.onMessage(raw => {
      const frame = WsFrame.parse(JSON.parse(raw.toString()));
      received.push(frame);
      receipt.received(frame);
      socket.send(raw);
    });
  });
  return { received, sent, sockets, summary: () => receipts.map(receipt => receipt.summary()) };
}

test.describe('Picture retry and Stop across tabs', () => {
  test.use({ storageState: { cookies: [], origins: [] } });
  test.describe.configure({ retries: 0 });

  test('P5: Try again gets one saved id; reconnect and accepted Stop cancel the pending picture follow-up without another send', async ({ context, page }) => {
    test.setTimeout(120_000); // Isolated gateway, canonical history fixture, and real socket recovery.
    const provider = await startPictureFollowUpProvider();
    let gateway: GatewayProcess | undefined;
    let senderWire: Awaited<ReturnType<typeof observeStopWire>> | undefined;
    let peerWire: Awaited<ReturnType<typeof observeStopWire>> | undefined;
    let requestBaseline: number | undefined;
    try {
      gateway = await GatewayProcess.start({ apiBase: provider.url });
      const { baseURL } = gateway;
      const roster = await gateway.apiFetch('GET', '/api/v1/agents');
      const workspaces = await gateway.apiFetch('GET', '/api/v1/workspaces');
      expect([roster.status, workspaces.status]).toEqual([200, 200]);
      const jim = Agent.array().parse(roster.body).find(agent => agent.name === 'Jim');
      const ws = Workspace.array().parse(workspaces.body).find(item => item.name === DEFAULT_WORKSPACE_NAME);
      if (!jim || !ws) throw new Error('BLOCKED: a real workspace and chat agent are required for picture retry');
      expect((await gateway.apiFetch('PATCH', '/api/v1/security/permissions', { visibility: { create_image: 'full' } } satisfies PermissionSettingsPatch)).status).toBe(200);
      expect((await gateway.apiFetch('GET', '/api/v1/providers/image-model')).status, 'the follow-up path makes no live image-provider call').toBe(404);
      const created = await gateway.apiFetch('POST', '/api/v1/sessions', { type: 'chat', agent_id: jim.id, workspace_id: ws.id } satisfies SessionCreateRequest);
      expect(created.status).toBe(201);
      const session = Session.parse(created.body).id;
      const timestamp = new Date().toISOString();
      const reason = 'The connection dropped before the picture arrived.';
      const failure = ImageFailed.parse({ error: 'image_failed', kind: 'connection_dropped', reason,
        message: 'Do not try again unless the user asks.', tool: 'create_image' });
      const originalPrompt = ['Make a small red boat.', ...Array.from({ length: 48 }, (_, i) =>
        `Picture note ${i + 1}: the boat is red, with a white sail, on a quiet bay.`)].join('\n\n');
      const initial: Message[] = [
        { id: 'first-picture-input', role: 'user', type: 'message', timestamp, content: originalPrompt, agent_id: jim.id },
        { id: 'first-picture-call', role: 'assistant', type: 'tool_call', timestamp, content: '', agent_id: jim.id, turn_id: 'first-picture-turn',
          tool_calls: [{ id: 'first-picture-dropped', tool: 'create_image', status: 'error', content_state: 'full',
            parameters: { prompt: RETRY_PICTURE_PROMPT }, result: { text: JSON.stringify(failure), error: true } }] },
        { id: 'first-picture-finished', role: 'assistant', type: 'message', timestamp, content: 'The first picture was not returned.', agent_id: jim.id, turn_id: 'first-picture-turn' },
      ];
      await gateway.kill9();
      await seedChatHistoryDayPartitions(gateway, session, [{ day: timestamp.slice(0, 10), entries: initial }]);
      await gateway.restart();
      await context.addCookies((await gateway.browserStorageState()).cookies);
      const peer = await context.newPage();
      const other = peerWire = await observeStopWire(peer);
      await openSessionByDeepLink(peer, session, baseURL);
      const sender = senderWire = await observeStopWire(page);
      await openSessionByDeepLink(page, session, baseURL);
      const failureLine = page.locator('[data-testid="create-image-line"][data-image-call-id="first-picture-dropped"]');
      await expect(failureLine).toContainText(reason);
      const postsBefore = requestBaseline = provider.evidence.posts;
      await failureLine.getByRole('button', { name: 'Try again', exact: true }).click();
      const messages = () => [...sender.sent, ...other.sent].filter(f => f.type === 'message');
      await expect.poll(messages, { message: 'exactly one real outbound message after Try again' }).toHaveLength(1);
      const [sent] = messages();
      expect(sent).toMatchObject({ content: RETRY_PICTURE_TEXT, session_id: session, client_message_id: expect.stringMatching(/\S/) });
      const clientId = sent.client_message_id;
      if (!clientId) throw new Error('Try again sent without a client message id');
      const savedEchoes = () => sender.received.flatMap(f => f.type === 'user_message' && f.session_id === session && f.client_message_id === clientId ? [f] : []);
      await expect.poll(savedEchoes, { message: 'the gateway accepted and saved the retry' }).toHaveLength(1);
      const savedId = savedEchoes()[0].id;
      expect(savedId).not.toBe(clientId);
      const saved = (viewer: Page) => viewer.locator(`[data-testid="user-message"][data-message-id="${savedId}"]`);
      await expect(saved(peer)).toContainText(RETRY_PICTURE_TEXT);
      await expect.poll(() => ({
        steps: provider.evidence.streamSteps, requests: provider.evidence.posts - postsBefore, rejected: provider.evidence.failures,
      }), { message: 'the real picture attempt reaches a held follow-up without an extra provider request' }).toEqual({
        steps: ['retry turn called create_image', 'picture follow-up is held'], requests: 2, rejected: [],
      });
      await expect(page.getByText(FOLLOW_UP_TEXT, { exact: true })).toBeVisible();
      // The sender's live echo keeps the optimistic row. Apply saved history
      // through the reader before the deliberate socket replacement below.
      const history = page.getByRole('region', { name: 'Conversation history', exact: true });
      const bounds = await history.boundingBox();
      if (!bounds) throw new Error('SETUP: the picture retry has no conversation scrollport');
      await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2);
      await page.mouse.wheel(0, -bounds.height);
      const goLatest = page.getByRole('button', { name: 'Return to latest', exact: true });
      await expect(goLatest).toBeVisible();
      const [historyRead] = await Promise.all([
        page.waitForResponse(response => new URL(response.url()).pathname === `/api/v1/sessions/${session}/messages` && response.request().method() === 'GET'),
        goLatest.click(),
      ]);
      expect(historyRead.status(), 'Return to latest read the saved retry while the follow-up was waiting').toBe(200);
      await expect(saved(page)).toContainText(RETRY_PICTURE_TEXT);
      await expect(page.locator(`[data-testid="user-message"][data-message-id="${clientId}"]`), 'the saved id replaced rather than duplicated the client row').toHaveCount(0);
      expect(provider.evidence.posts - postsBefore, 'only the retry turn and its held picture follow-up reached the provider').toBe(2);
      expect(provider.evidence.aborted).toBe(0);

      expect(sender.sockets).toHaveLength(1);
      expect(other.sockets).toHaveLength(1);
      const beforeReplacement = sender.received.length;
      await sender.sockets[0].close({ code: 1001, reason: 'replace socket before stopping the picture follow-up' });
      await expect.poll(() => sender.sockets.length).toBe(2);
      await expect.poll(() => sender.received.slice(beforeReplacement).some(f => f.type === 'catch_up_complete' && f.session_id === session)).toBe(true);
      await waitForConnected(page);
      await expect(saved(page)).toBeVisible();
      await expect(saved(peer)).toBeVisible();
      await expect(page.getByText(FOLLOW_UP_TEXT, { exact: true })).toBeVisible();
      expect(provider.evidence.aborted, 'reconnect alone did not stop the held request').toBe(0);
      expect(other.sockets, 'the other tab remains open on its original socket').toHaveLength(1);
      expect(messages()).toHaveLength(1);
      const beforeStop = sender.received.length;
      expect(provider.evidence.posts - postsBefore).toBe(2);
      const stopSequences = () => [...new Set(sender.received.slice(beforeStop).flatMap(f =>
        f.type === 'cancel_stage' && f.session_id === session && f.stage === 'graceful' && f.seq !== undefined ? [f.seq] : []))];
      const soft = expect.configure({ soft: true });
      await page.getByTestId('stop-btn').click();
      await soft.poll(stopSequences, { message: 'the real gateway acknowledges one distinct Stop for this session' }).toEqual([expect.any(Number)]);
      await soft.poll(() => provider.evidence.aborted, { message: 'the actual waiting HTTP follow-up was cancelled' }).toBe(1);
      await soft.poll(async () => {
        const detail = await page.request.get(`${baseURL}/api/v1/sessions/${session}`);
        return detail.status() === 200 ? SessionDetail.parse(await detail.json()).session.lifecycle_state : `HTTP ${detail.status()}`;
      }, { message: 'the stopped turn is terminal on the server' }).toBe('stopped');
      const stopped = 'This turn was stopped before it finished.';
      const expectStoppedChat = async (viewer: Page, tab: string) => {
        await soft(viewer.getByTestId('stop-btn'), `${tab}: the running Stop control is gone`).toHaveCount(0);
        const thread = viewer.getByRole('region', { name: 'Conversation history', exact: true });
        const retry = userMessages(viewer).filter({ hasText: 'Make this picture again:' });
        await soft(retry, `${tab}: exactly one rendered retry`).toHaveCount(1);
        await soft(saved(viewer), `${tab}: the retry still uses the saved id`).toHaveCount(1);
        // An open second tab marks the answer as interrupted; the sentence follows with the next reload, as for every chat.
        if (tab === 'peer live') {
          const answer = assistantMessages(viewer).filter({ has: viewer.getByText(FOLLOW_UP_TEXT, { exact: true }) });
          await soft(thread.getByText('(interrupted)', { exact: true }), `${tab}: exactly one interrupted marker`).toHaveCount(1);
          await soft(answer.getByText('(interrupted)', { exact: true }), `${tab}: the interrupted marker is visible on the follow-up answer`).toBeVisible();
          return;
        }
        const notice = thread.getByText(stopped, { exact: true });
        await soft(notice, `${tab}: exactly one stopped notice`).toHaveCount(1);
        await soft(notice, `${tab}: the stopped notice is visible`).toBeVisible();
      };
      await Promise.all([expectStoppedChat(page, 'sender live'), expectStoppedChat(peer, 'peer live')]);
      await Promise.all([page.reload(), peer.reload()]);
      await Promise.all([expectStoppedChat(page, 'sender reloaded'), expectStoppedChat(peer, 'peer reloaded')]);
      const users = (await sessionMessages(page, baseURL, session)).filter(entry => entry.role === 'user');
      soft(users.map(entry => [entry.id, entry.content]), 'the persistent conversation has the first prompt and one retry only').toEqual([
        ['first-picture-input', originalPrompt], [savedId, RETRY_PICTURE_TEXT],
      ]);
      soft(sender.sent.filter(f => f.type === 'cancel').map(f => f.session_id), 'this tab sent exactly one Stop for the addressed chat').toEqual([session]);
      soft(other.sent.filter(f => f.type === 'cancel'), 'the peer did not send Stop').toEqual([]);
      soft(stopSequences(), 'no second Stop was acknowledged through both reloads').toEqual([expect.any(Number)]);
      soft(messages(), 'neither tab sends another message through Stop, settle and reload').toEqual([sent]);
      soft(provider.evidence.posts - postsBefore, 'no new provider request through Stop, settle and reload').toBe(2);
      soft(provider.evidence.aborted, 'one HTTP request remained cancelled through both reloads').toBe(1);
      soft(provider.evidence.failures).toEqual([]);
    } finally {
      console.log('[P5 chat wire]', JSON.stringify({ sender: senderWire?.summary(), peer: peerWire?.summary(),
        userSends: [senderWire, peerWire].flatMap(wire => wire?.sent.filter(f => f.type === 'message') ?? []).length,
        modelRequests: requestBaseline === undefined ? null : provider.evidence.posts - requestBaseline, aborted: provider.evidence.aborted }));
      try { await gateway?.stop(); } finally { await provider.close(); }
    }
  });
});

test.describe('Chat-only Stop transport comparison', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('Wire control: reconnect and Stop a held ordinary chat answer', async ({ context, page }) => {
    test.setTimeout(120_000);
    const prompt = 'Keep this ordinary comparison answer open.';
    const provider = await startHeldStreamProvider({ promptIncludes: prompt });
    let gateway: GatewayProcess | undefined;
    let sender: Awaited<ReturnType<typeof observeStopWire>> | undefined;
    let peerWire: Awaited<ReturnType<typeof observeStopWire>> | undefined;
    try {
      gateway = await GatewayProcess.start({ apiBase: provider.url });
      const { baseURL } = gateway;
      await context.addCookies((await gateway.browserStorageState()).cookies);
      const roster = await gateway.apiFetch('GET', '/api/v1/agents');
      const workspaces = await gateway.apiFetch('GET', '/api/v1/workspaces');
      expect([roster.status, workspaces.status]).toEqual([200, 200]);
      const jim = Agent.array().parse(roster.body).find(agent => agent.name === 'Jim');
      const workspace = Workspace.array().parse(workspaces.body).find(item => item.name === DEFAULT_WORKSPACE_NAME);
      if (!jim || !workspace) throw new Error('BLOCKED: the comparison needs its own workspace and Jim chat');
      const created = await gateway.apiFetch('POST', '/api/v1/sessions', { type: 'chat', agent_id: jim.id, workspace_id: workspace.id } satisfies SessionCreateRequest);
      expect(created.status).toBe(201);
      const id = Session.parse(created.body).id;
      const peer = await context.newPage();
      peerWire = await observeStopWire(peer);
      await openSessionByDeepLink(peer, id, baseURL);
      const wire = sender = await observeStopWire(page);
      await openSessionByDeepLink(page, id, baseURL);
      await chatInput(page).fill(prompt);
      await chatInput(page).press('Enter');
      await expectTurnHeldMidStream(provider, 'ordinary chat before replacing the socket');
      const oldSocket = wire.sockets[0];
      const before = wire.received.length;
      await oldSocket.close({ code: 1001, reason: 'replace socket before stopping an ordinary answer' });
      await expect.poll(() => wire.received.slice(before).some(frame => frame.type === 'catch_up_complete' && frame.session_id === id)).toBe(true);
      await waitForConnected(page);
      await expectTurnHeldMidStream(provider, 'ordinary chat after replacing the socket');
      await page.getByTestId('stop-btn').click();
      await expect.poll(() => provider.evidence.streamsClosed).toBe(1);
      await expect(page.getByTestId('stop-btn')).toHaveCount(0);
      await expect(peer.getByTestId('stop-btn')).toHaveCount(0);
    } finally {
      console.log('[ordinary Stop chat wire]', JSON.stringify({ sender: sender?.summary(), peer: peerWire?.summary(), provider: provider.evidence }));
      try { await gateway?.stop(); } finally { await provider.close(); }
    }
  });
});

test.describe('Own message attachments across tabs', () => {
  test.use({ storageState: { cookies: [], origins: [] } });
  test.describe.configure({ retries: 0 });

  test('P4: two same-name files and a library reference download their own bytes in order in both tabs and on cold reopen', async ({ browser, page }) => {
    test.setTimeout(120_000); // Isolated gateway startup plus three real signed-in views and their downloads.
    const prompt = 'Keep both versions of my offer and the appendix.';
    const answer = 'I received your three documents.';
    const name = 'offer.txt';
    const refName = 'appendix.txt';
    const bytes = ['First offer\nDraft\n', 'Second offer\nSigned\n', 'Appendix\nTerms\n'].map(text => Buffer.from(text));
    const localFile = (name: string, buffer: Buffer) => ({ name, buffer, mimeType: 'text/plain' });
    const provider = await startScriptedReplyProvider(() => answer);
    let gateway: GatewayProcess | undefined;
    try {
      gateway = await GatewayProcess.start({ apiBase: provider.url });
      const { baseURL } = gateway;
      const agents = await gateway.apiFetch('GET', '/api/v1/agents');
      const workspaces = await gateway.apiFetch('GET', '/api/v1/workspaces');
      expect([agents.status, workspaces.status]).toEqual([200, 200]);
      const agent = Agent.array().parse(agents.body).find(item => item.name === 'Jim');
      const workspace = Workspace.array().parse(workspaces.body).find(item => item.name === DEFAULT_WORKSPACE_NAME);
      if (!agent || !workspace) throw new Error('BLOCKED: a real workspace and chat agent are required for the three-card download');
      const created = await gateway.apiFetch('POST', '/api/v1/sessions', {
        type: 'chat', agent_id: agent.id, workspace_id: workspace.id,
      } satisfies SessionCreateRequest);
      expect(created.status).toBe(201);
      const session = Session.parse(created.body);
      const state = await gateway.browserStorageState();
      const csrf = state.cookies.find(cookie => cookie.name === 'csrf' || cookie.name === '__Host-csrf');
      if (!csrf) throw new Error('BLOCKED: no signed-in upload context');
      await page.context().addCookies(state.cookies);
      // Seed just the existing library file through the real upload endpoint. The two
      // same-name files enter by the composer; no history, card, or byte route is mocked.
      const uploaded = await page.request.post(`${baseURL}/api/v1/upload`, {
        headers: { 'X-Csrf-Token': csrf.value },
        multipart: { workspace_id: workspace.id, files: localFile(refName, bytes[2]) },
      });
      expect(uploaded.status(), 'the reference exists before opening either tab').toBe(201);
      expect(UploadFilesResponse.parse(await uploaded.json()).files.map(file => file.name)).toEqual([refName]);
      const listing = await gateway.apiFetch('GET', `/api/v1/workspaces/${workspace.id}/media`);
      expect(listing.status).toBe(200);
      const appendix = MediaLibraryEntry.array().parse(listing.body).find(entry => entry.filename === refName);
      if (!appendix) throw new Error('SETUP: the real workspace library did not list the uploaded appendix');

      const peer = await page.context().newPage();
      await openSessionByDeepLink(peer, session.id, baseURL);
      await openSessionByDeepLink(page, session.id, baseURL);
      await expect(userMessages(peer)).toHaveCount(0);
      await expect(userMessages(page)).toHaveCount(0);
      await page.getByTestId('composer-file-picker').setInputFiles([localFile(name, bytes[0]), localFile(name, bytes[1])]);
      await expect(page.getByTestId('composer-card').getByRole('button', { name: `Remove ${name}`, exact: true }),
        'both files were selected with the same original name').toHaveCount(2);
      await page.getByTestId('composer-library-attach').click();
      await page.getByTestId(`library-pick-${appendix.id}`).click();
      await expect(page.getByTestId(`library-chip-${appendix.id}`)).toBeVisible();
      await chatInput(page).fill(prompt);
      await chatInput(page).press('Enter');
      await expect(assistantMessages(page).getByText(answer, { exact: true })).toBeVisible();
      await expect(assistantMessages(peer).getByText(answer, { exact: true })).toBeVisible();

      const checkDownloads = async (viewer: Page, stage: string, names: readonly (readonly string[])[]) => {
        const row = viewer.getByTestId('user-message').filter({ has: viewer.getByText(prompt, { exact: true }) });
        await expect(row, `${stage}: the same sent message appears once`).toHaveCount(1);
        const cards = row.getByTestId('chat-file-attachment');
        await expect(cards, `${stage}: all and only the three cards appear once`).toHaveCount(3);
        await expect(viewer.getByTestId('chat-file-attachment'), `${stage}: no extra card outside that message`).toHaveCount(3);
        for (const [index, expectedBytes] of bytes.entries()) {
          const button = cards.nth(index).getByTestId('chat-file-download');
          await expect(button, `${stage}: card ${index + 1} has one usable download`).toHaveCount(1);
          const allowed = names[index];
          const label = await button.getAttribute('aria-label');
          expect.soft(allowed.map(filename => `Download ${filename}`), `${stage}: card ${index + 1} has the expected file label`).toContain(label);
          const [download] = await Promise.all([viewer.waitForEvent('download'), button.click()]);
          expect(await download.failure(), `${stage}: card ${index + 1} downloads successfully`).toBeNull();
          expect.soft(allowed, `${stage}: card ${index + 1} keeps its download name`).toContain(download.suggestedFilename());
          expect.soft(fs.readFileSync(await download.path()), `${stage}: card ${index + 1} downloads its own exact bytes`).toEqual(expectedBytes);
        }
      };
      // Library spec D-1 permits a numeric suffix on the stored copy. It
      // does not change either original name or let the two downloads swap.
      const savedSecondNames = [name, 'offer (1).txt'];
      await checkDownloads(page, 'sending tab', [[name], [name], [refName]]);
      await checkDownloads(peer, 'already-open second tab', [[name], savedSecondNames, [refName, 'Attachment']]);
      const fresh = await browser.newContext({ storageState: state });
      try {
        const reopened = await fresh.newPage();
        await openSessionByDeepLink(reopened, session.id, baseURL);
        await expect(assistantMessages(reopened).getByText(answer, { exact: true })).toBeVisible();
        await checkDownloads(reopened, 'cold reopen', [[name], savedSecondNames, [refName]]);
      } finally { await fresh.close(); }
      expect(provider.state().calls, 'opening or downloading never sends another message').toBe(1);
      expect(provider.failures()).toEqual([]);
    } finally {
      try { await gateway?.stop(); } finally { await provider.close(); }
    }
  });
});

// A file is the shard unit: keep this scripted case in llm-light with live (a),
// as catchup-scenarios keeps scripted b/c beside its live cases in llm-agents.
test.describe(() => {
  // A deterministic download regression cannot be established by retrying.
  test.describe.configure({ retries: 0 });
  test.use({ storageState: { cookies: [], origins: [] } });

  test(
    '(b) file-download fallback: send_file delivers a non-image file that renders a working download button',
    async ({ page }, info) => {
      // Only the external model is scripted. Whether a live model obeys the
      // send_file instruction is deliberately NOT tested here: that is the
      // model's behaviour, not the product's download path. Agent execution,
      // MediaStore, media HTTP serving, SPA and browser download remain real.
      // History: the old live-model case failed 12 of 12 CI attempts (#1764);
      // shared-session interference and model refusal motivated this isolation.
      // 120s allows boot/onboarding, fresh-chat UI, local tool round-trip,
      // download and accessibility scan; no paid-model latency is budgeted.
      test.setTimeout(120_000);

      const relDir = 'e2e-media-download';
      const fileName = `report-${Date.now()}.txt`;
      const nonce = `OMNIPUS-E2E-${Date.now()}-${Math.random().toString(36).slice(2)}`;
      const fixtureContent = `Omnipus E2E download fixture\nnonce: ${nonce}\n`;
      const relPath = `${relDir}/${fileName}`;
      const prompt = [
        `Call the send_file tool exactly once with path "${relPath}".`,
        'Do not pass a filename argument. Do not call any other tool.',
        'After the tool result, reply with exactly: SENT',
      ].join(' ');
      const provider = await startMediaDownloadProvider({ prompt, relativePath: relPath });
      let gw: GatewayProcess | undefined;
      try {
        gw = await GatewayProcess.start({ apiBase: provider.url });
        // Same public-API + exact deep-link setup as agent-parity-approval:
        // no cold landing-page/sidebar detour and no reuse of Jim's main chat.
        const agentsResult = await gw.apiFetch('GET', '/api/v1/agents');
        expect(agentsResult.status, 'the isolated gateway must expose its real roster').toBe(200);
        const jim = Agent.array().parse(agentsResult.body).find((agent) => agent.name === 'Jim');
        expect(jim, 'the isolated roster must contain Jim').toBeDefined();
        if (!jim) throw new Error('BLOCKED: Jim is required by media (b)');
        const workspacesResult = await gw.apiFetch('GET', '/api/v1/workspaces');
        expect(workspacesResult.status, 'the isolated workspace must be readable').toBe(200);
        const workspace = Workspace.array().parse(workspacesResult.body).find((ws) => ws.name === DEFAULT_WORKSPACE_NAME);
        expect(workspace, 'the isolated gateway must seed its default workspace').toBeDefined();
        if (!workspace) throw new Error('BLOCKED: a workspace is required by media (b)');
        const created = await gw.apiFetch('POST', '/api/v1/sessions', {
          type: 'chat', agent_id: jim.id, workspace_id: workspace.id,
        } satisfies SessionCreateRequest);
        expect(created.status, 'create a new Jim chat, not the shared main session').toBe(201);
        const session = Session.parse(created.body);
        expect(session.agent_id, 'the fresh chat must belong to Jim').toBe(jim.id);
        expect(session.type, 'the download must run in a chat session').toBe('chat');
        expect(session.workspace_id, 'seed the file in this chat’s workspace, never a shared home').toBe(workspace.id);
        const detail = await gw.apiFetch('GET', `/api/v1/sessions/${session.id}`);
        expect(detail.status, 'the fresh session history must be readable').toBe(200);
        const history = SessionDetail.parse(detail.body);
        expect(history.history_state.status, 'freshness must not be inferred from unavailable history').toBe('available');
        expect(history.messages, 'the new Jim chat must have no prior messages').toEqual([]);
        const workDir = path.join(gw.homeDir, 'workspaces', workspace.id, 'work', relDir);
        fs.mkdirSync(workDir, { recursive: true });
        fs.writeFileSync(path.join(workDir, fileName), fixtureContent, 'utf-8');
        await page.context().addCookies((await gw.browserStorageState()).cookies);
        await openSessionByDeepLink(page, session.id, gw.baseURL);
        await expect(userMessages(page), 'a fresh Jim chat has no prior user messages').toHaveCount(0);

        const input = chatInput(page);
        // 10s is SPA readiness slack; the provider is local and answers at once.
        await expect(input).toBeVisible({ timeout: 10_000 });
        await expect(assistantMessages(page), 'a fresh chat cannot inherit (a)’s reply').toHaveCount(0);
        const countBefore = await assistantMessages(page).count();
        await input.fill(prompt);
        await input.press('Enter');

        // 15s covers local send_file plus its follow-up; a final SENT paragraph
        // is completion evidence, unlike the old advisory mid-turn gap wait.
        await expect(assistantMessages(page)).toHaveCount(countBefore + 1, { timeout: 15_000 });
        await expect(assistantMessages(page).getByText('SENT', { exact: true })).toHaveText('SENT', { timeout: 15_000 });
        expect(provider.evidence.streamRequests, 'exactly the tool call and its follow-up reached the provider').toBe(2);
        expect(provider.evidence.issuedCalls, 'exactly one send_file call was issued').toBe(1);
        expect(provider.evidence.toolResults, 'send_file returned through the real agent loop on request two').toEqual([
          { request: 2, callId: MEDIA_DOWNLOAD_CALL_ID, name: 'send_file', content: expect.stringMatching(/\S/) },
        ]);
        expect(provider.evidence.errors, 'no unexpected scripted-provider traffic').toEqual([]);

        // Structural oracle: a non-image is a file download button, never an img.
        const downloadButton = page.getByRole('button', { name: `Download ${fileName}`, exact: true });
        // 10s is render slack after the local tool result, not a model budget.
        await expect(downloadButton, 'the sent file must render its Download button').toBeVisible({ timeout: 10_000 });
        await expect(page.locator(`img[src*="${fileName}"]`)).toHaveCount(0);
        await expect(page.locator('img[src*="/api/v1/media/"]'), 'non-image media must not render as an image').toHaveCount(0);

        // Real disk -> send_file -> MediaStore -> HTTP -> browser, with exact
        // nonce-bearing bytes. The provider never knows the fixture contents.
        // 10s per event/click is slack for a tiny local file, with no network model.
        const [download, mediaRequest] = await Promise.all([
          page.waitForEvent('download', { timeout: 10_000 }),
          page.waitForRequest((req) => /\/api\/v1\/media\//.test(req.url()), { timeout: 10_000 }),
          downloadButton.click({ timeout: 10_000 }),
        ]);
        expect(mediaRequest.url()).toMatch(/\/api\/v1\/media\//);
        expect(download.suggestedFilename(), 'the browser download must retain the original filename').toBe(fileName);
        const downloadPath = await download.path();
        expect(downloadPath).toBeTruthy();
        const downloadedContent = fs.readFileSync(downloadPath as string, 'utf-8');
        expect(downloadedContent, 'downloaded bytes must exactly match the nonce-bearing disk fixture').toBe(fixtureContent);
        expect(fs.readFileSync(downloadPath as string), 'download must preserve every fixture byte').toEqual(Buffer.from(fixtureContent, 'utf-8'));
        await expectA11yClean(page);
      } finally {
        try {
          await info.attach('media-download-provider-evidence', {
            body: JSON.stringify(provider.evidence, null, 2), contentType: 'application/json',
          });
          if (gw) await info.attach('media-download-gateway', { body: gw.outputTail(), contentType: 'text/plain' });
        } finally {
          try { await gw?.stop(); }
          finally { await provider.close(); }
        }
      }
    },
  );
});
