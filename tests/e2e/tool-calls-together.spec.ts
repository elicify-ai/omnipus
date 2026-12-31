// #2486 B12 (S2.3/R5): one scripted model answer, three real fetch_url calls.
// A loopback HTTP fixture holds all three replies, then releases C, A, B.
// The real gateway, WebSocket, two browser tabs, and saved history must all
// project the calls in model order, not body-completion order.

import fs from 'node:fs';
import http from 'node:http';
import { expect, type Page, test } from '@playwright/test';
import { Agent, Session, SessionHistoryResponse, Workspace } from '../../src/lib/api/generated/schemas';
import type { AgentCreateRequestMain, SessionCreateRequest, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
import type { WsFrame } from '../../src/lib/api/generated/ws-schemas';
import { GatewayProcess } from './fixtures/gateway-process';
import { chooseLevel } from './fixtures/detail-level';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { E2E_FALLBACK } from './fixtures/e2e-model';
import { observeTraffic, settled } from './fixtures/chat-history-paging/harness';
import { observeAddressedAttachReadiness } from './fixtures/addressed-attach-readiness';
import { chatInput, waitForConnected } from './fixtures/selectors';

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } });
test.describe.configure({ retries: 0 });

const PAGES = [
  { id: 'tct-call-a', path: '/b12/a', text: 'TCT_RESULT_ALDER', contentType: 'text/plain' },
  { id: 'tct-call-b', path: '/b12/b', text: 'TCT_RESULT_BIRCH', contentType: 'text/plain' },
  // An inert ASCII page with an invalid media-type parameter. The existing
  // fetch decoder logs this exact header ONLY after reading the entire HTTP
  // body, then returns its raw text. This is a receipt inside the application,
  // before the ordered publisher; HTTP response.end() alone cannot prove that.
  { id: 'tct-call-c', path: '/b12/c', text: 'TCT_RESULT_CEDAR', contentType: 'text/plain; tct-b12-c-receipt=' },
] as const;
const [A, B, C] = PAGES;
type FixturePage = (typeof PAGES)[number];
const DISCOVERY_ID = 'tct-discover';
const TASK_TEXT = 'TCT_TASK fetch all three fixture pages together';
const FINAL_TEXT = 'TCT_FINAL_DONE';
const TOOL = 'fetch_url';

async function listenLocal(server: http.Server) {
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      server.off('error', reject);
      resolve();
    });
  });
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('B12: loopback fixture has no TCP address');
  return {
    url: `http://127.0.0.1:${address.port}`,
    close: () => new Promise<void>((resolve, reject) => {
      server.close((error) => error ? reject(error) : resolve());
      server.closeAllConnections();
    }),
  };
}

async function startGatedPages() {
  const gates = PAGES.map((fixture) => ({ fixture, released: false, pending: new Map<http.ServerResponse, () => void>() }));
  const requests: string[] = [];
  const failures: string[] = [];
  const server = http.createServer((request, response) => {
    const received = `${request.method} ${request.url}`;
    requests.push(received);
    const gate = gates.find(({ fixture }) => request.method === 'GET' && request.url === fixture.path);
    if (!gate) {
      failures.push(`unexpected fixture request: ${received}`);
      response.writeHead(404).end();
      return;
    }
    response.on('error', (error) => failures.push(`${gate.fixture.id}: ${error.message}`));
    const reply = () => {
      response.writeHead(200, { 'Content-Type': gate.fixture.contentType });
      response.end(gate.fixture.text);
    };
    if (gate.released) reply();
    else {
      gate.pending.set(response, reply);
      response.once('close', () => gate.pending.delete(response));
    }
  });
  const listener = await listenLocal(server);
  function release(fixture: FixturePage) {
    const gate = gates.find((entry) => entry.fixture === fixture);
    if (!gate || gate.released) return;
    gate.released = true;
    for (const reply of gate.pending.values()) reply();
    gate.pending.clear();
  }
  return {
    ...listener, requests, failures, release,
    heldIds: () => gates.flatMap(({ fixture, pending }) => [...pending.keys()]
      .filter((response) => !response.destroyed && !response.headersSent).map(() => fixture.id)),
    releasedIds: () => gates.filter((gate) => gate.released).map(({ fixture }) => fixture.id),
  };
}

type Fixture = Awaited<ReturnType<typeof startGatedPages>>;
const pageUrl = (fixture: Fixture, entry: FixturePage) => `${fixture.url}${entry.path}`;
const observedRequests = (fixture: Fixture) => [...fixture.requests].sort();
const expectedRequests = PAGES.map(({ path }) => `GET ${path}`);

function chunk(delta: Record<string, unknown>, finishReason: string | null = null) {
  return 'data: ' + JSON.stringify({
    id: 'tct-stream', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
    choices: [{ index: 0, delta, finish_reason: finishReason }],
  }) + '\n\n';
}

function sendToolCalls(res: http.ServerResponse, calls: Array<{ id: string; name: string; args: object }>, lead: string) {
  res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  res.end(
    chunk({ role: 'assistant', content: lead })
    + chunk({
      role: 'assistant',
      tool_calls: calls.map((call, index) => ({
        index, id: call.id, type: 'function',
        function: { name: call.name, arguments: JSON.stringify(call.args) },
      })),
    })
    + chunk({}, 'tool_calls')
    + 'data: [DONE]\n\n',
  );
}

function sendText(res: http.ServerResponse, content: string, finishReason: string) {
  res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  res.end(chunk({ role: 'assistant', content }) + chunk({}, finishReason) + 'data: [DONE]\n\n');
}

// not-wire-format: request fields from the scripted external provider edge.
type ProviderRequest = {
  stream?: boolean;
  messages?: Array<{ role?: string; tool_call_id?: string }>;
  tools?: Array<{ function?: { name?: string } }>;
};

async function startTogetherProvider(fixture: Fixture) {
  const stages: string[] = [];
  const failures: string[] = [];
  let turnRequested = false;
  const server = http.createServer((request, response) => {
    const chunks: Buffer[] = [];
    request.on('data', (item: Buffer) => chunks.push(item));
    request.on('error', (error) => failures.push(`provider request: ${error.message}`));
    request.on('end', () => {
      if (!turnRequested && request.method === 'GET' && /^(?:\/v1)?\/models$/.test(request.url ?? '')) {
        response.writeHead(200, { 'Content-Type': 'application/json' });
        response.end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model }] }));
        return;
      }
      if (request.method !== 'POST' || !/^(?:\/v1)?\/chat\/completions$/.test(request.url ?? '')) {
        failures.push(`unexpected provider route: ${request.method} ${request.url}`);
        response.writeHead(404).end();
        return;
      }
      let body: ProviderRequest;
      try { body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as ProviderRequest; }
      catch (error) { failures.push(String(error)); response.writeHead(400).end(); return; }
      if (!turnRequested && body.stream !== true) {
        // Pre-turn onboarding probe; never accepted as a request in the tested turn.
        response.writeHead(200, { 'Content-Type': 'application/json' });
        response.end(JSON.stringify({
          id: 'tct-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
        }));
        return;
      }
      const toolNames = new Set((body.tools ?? []).map((tool) => tool.function?.name));
      const ids = (body.messages ?? []).filter((msg) => msg.role === 'tool').map((msg) => msg.tool_call_id);
      const expectedIds = stages.includes('discover') ? [DISCOVERY_ID] : [];
      const sameIds = (want: string[]) => ids.length === want.length && ids.every((id, i) => id === want[i]);
      const last = stages.at(-1);
      if (turnRequested && body.stream === true) {
        if (!last && !toolNames.has(TOOL) && toolNames.has('ToolSearch') && sameIds([])) {
          stages.push('discover');
          sendToolCalls(response, [{ id: DISCOVERY_ID, name: 'ToolSearch', args: { names: [TOOL] } }], '');
          return;
        }
        if ((!last || last === 'discover') && toolNames.has(TOOL) && sameIds(expectedIds)) {
          stages.push('three-calls');
          sendToolCalls(response, PAGES.map((entry) => ({ id: entry.id, name: TOOL, args: { url: pageUrl(fixture, entry) } })),
            'Fetching three pages together.');
          return;
        }
        if (last === 'three-calls' && sameIds([...expectedIds, ...PAGES.map(({ id }) => id)])) {
          stages.push('final');
          sendText(response, FINAL_TEXT, 'stop');
          return;
        }
      }
      failures.push(`unexpected model request: stage=${last ?? 'setup'} stream=${body.stream} fetch_offered=${toolNames.has(TOOL)} tool_call_ids=${JSON.stringify(ids)}`);
      response.writeHead(400).end();
    });
  });
  return { ...await listenLocal(server), stages, failures, beginTurn: () => { turnRequested = true; } };
}

async function createTogetherSession(gateway: GatewayProcess) {
  const agentResult = await gateway.apiFetch('POST', '/api/v1/agents', {
    type: 'Main', name: 'Together parity', soul: 'Fetch the requested pages and answer the user.',
    ...e2eAgentModelFields('mock'), max_tool_iterations: 8,
  } satisfies AgentCreateRequestMain);
  expect(agentResult.ok, agentResult.raw).toBe(true);
  const agent = Agent.parse(agentResult.body);
  const workspaceResult = await gateway.apiFetch('POST', '/api/v1/workspaces', {
    name: 'Together parity', core_team: [agent.id],
  } satisfies WorkspaceCreateRequest);
  expect(workspaceResult.ok, workspaceResult.raw).toBe(true);
  const workspace = Workspace.parse(workspaceResult.body);
  const sessionResult = await gateway.apiFetch('POST', '/api/v1/sessions', {
    type: 'chat', agent_id: agent.id, workspace_id: workspace.id,
  } satisfies SessionCreateRequest);
  expect(sessionResult.ok, sessionResult.raw).toBe(true);
  return Session.parse(sessionResult.body).id;
}

async function openAttached(page: Page, readiness: ReturnType<typeof observeAddressedAttachReadiness>, gateway: GatewayProcess, sessionId: string, reload = false) {
  const waiter = readiness.arm(sessionId);
  try {
    if (reload) await page.reload();
    else await page.goto(`${gateway.baseURL}/#/sessions/${sessionId}`);
    const proof = await waiter.wait();
    expect(proof.request.session_id, 'real outbound attach_session addresses the session').toBe(sessionId);
    expect(proof.completion.session_id, 'catch_up_complete answers that addressed attach').toBe(sessionId);
  } finally {
    waiter.cancel();
  }
  await expect(page.locator(`[data-active-session-id="${sessionId}"]`)).toBeVisible();
  await waitForConnected(page, { timeout: 30_000 });
  await settled(page);
}

function startFrames(frames: WsFrame[], after: number) {
  return frames.slice(after).filter((frame): frame is Extract<WsFrame, { type: 'tool_call_start' }> =>
    frame.type === 'tool_call_start' && frame.call_id !== DISCOVERY_ID);
}

function resultFrames(frames: WsFrame[], after: number) {
  return frames.slice(after).filter((frame): frame is Extract<WsFrame, { type: 'tool_call_result' }> =>
    frame.type === 'tool_call_result' && frame.call_id !== DISCOVERY_ID);
}

// fetch_url supplies JSON text; live frames can carry text directly and saved
// results can carry it in a { text } envelope. Normalize only the outer wrapper
// and compare the actual URL and page text, not a substring or object shape.
function fetchedPage(value: unknown) {
  const outer = typeof value === 'object' && value !== null && 'text' in value ? value.text : value;
  if (typeof outer !== 'string') return { unexpectedResult: value };
  const raw = outer.replace(/^\[UNTRUSTED_CONTENT\]\n([\s\S]*)\n\[\/UNTRUSTED_CONTENT\]$/, '$1');
  try {
    const decoded = JSON.parse(raw) as Record<string, unknown>;
    return { url: decoded.url, text: decoded.text,
      markers: PAGES.flatMap(({ text }) => raw.split(text).slice(1).map(() => text)),
    };
  } catch (error) {
    return { malformedResult: raw, error: String(error) };
  }
}

const expectedPage = (fixture: Fixture, entry: FixturePage) => ({
  url: pageUrl(fixture, entry), text: entry.text, markers: [entry.text],
});

function expectStarts(frames: WsFrame[], after: number, sessionId: string, fixture: Fixture, phase: string) {
  expect(startFrames(frames, after).map((frame) => ({
    id: frame.call_id, tool: frame.tool, session: frame.session_id, params: frame.params,
  })), `${phase}: A/B/C starts once each in model order`).toEqual(PAGES.map((entry) => ({
    id: entry.id, tool: TOOL, session: sessionId, params: { url: pageUrl(fixture, entry) },
  })));
}

function expectResults(frames: WsFrame[], after: number, sessionId: string, fixture: Fixture, phase: string, done: readonly FixturePage[]) {
  const results = resultFrames(frames, after);
  expect(results.map((frame) => ({ id: frame.call_id, status: frame.status, tool: frame.tool, session: frame.session_id })),
    `${phase}: exact addressed result ledger in publication order`).toEqual(done.map(({ id }) => ({ id, status: 'success', tool: TOOL, session: sessionId })));
  for (const [i, entry] of done.entries()) {
    expect(fetchedPage(results[i].result), `${phase}: ${entry.id} carries only its own fetched page`).toEqual(expectedPage(fixture, entry));
  }
}

async function expectFetchRows(page: Page, fixture: Fixture, phase: string, done: readonly FixturePage[]) {
  const rows = page.getByTestId('web-fetch-toggle');
  const owners = page.getByTestId('assistant-message').filter({ has: rows });
  await expect(owners, `${phase}: exactly one assistant reply owns the fetches`).toHaveCount(1);
  await expect(owners, `${phase}: the owning reply carries a message ID`).toHaveAttribute('data-message-id', /.+/);
  await expect(owners.getByTestId('web-fetch-toggle'), `${phase}: all three calls sit under that reply`).toHaveCount(PAGES.length);
  await expect(rows, `${phase}: exactly three fetch rows in the thread`).toHaveCount(PAGES.length, { timeout: 15_000 });
  for (const [i, entry] of PAGES.entries()) {
    const toggle = rows.nth(i);
    // The row header and result panel are children of the same fetch card.
    const card = toggle.locator('xpath=../..');
    await expect(toggle.getByText(`127.0.0.1${entry.path}`, { exact: true }),
      `${phase}: row ${i + 1} visibly belongs to ${entry.id}`).toBeVisible();
    await expect(toggle.getByText(done.includes(entry) ? 'Done' : 'Running...', { exact: true }),
      `${phase}: ${entry.id} shows its exact status`).toBeVisible();
    await expect(card.getByRole('link', { name: 'Open fetched URL' }), `${phase}: ${entry.id} URL`).toHaveAttribute('href', pageUrl(fixture, entry));
    const content = card.locator('pre');
    if (!done.includes(entry)) {
      await expect(toggle, `${phase}: ${entry.id} running has no result to expand`).toBeDisabled();
      await expect(content, `${phase}: ${entry.id} has no result panel`).toHaveCount(0);
      await expect(page.getByText(entry.text, { exact: false }), `${phase}: ${entry.id} content is absent from the thread`).toHaveCount(0);
      continue;
    }
    if (await toggle.getAttribute('aria-expanded') !== 'true') await toggle.click();
    await expect(content, `${phase}: ${entry.id} result is actually visible (expanded)`).toBeVisible();
    expect(fetchedPage(await content.innerText()), `${phase}: ${entry.id} visible content matches only its fixture`).toEqual(expectedPage(fixture, entry));
  }
}

function cBodyReceipts(logPath: string) {
  // A concurrent append can leave one trailing incomplete line; examine only
  // complete JSONL records. Require the real decoder's exact C-only receipt.
  return fs.readFileSync(logPath, 'utf8').split('\n').slice(0, -1).map((line) => JSON.parse(line) as Record<string, unknown>)
    .filter((entry) => entry.component === 'tool' && entry.message === 'Failed to parse Content-Type' && entry.raw_header === C.contentType).length;
}

async function expectSavedHistory(gateway: GatewayProcess, sessionId: string, fixture: Fixture) {
  const response = await gateway.apiFetch('GET', `/api/v1/sessions/${sessionId}/messages?limit=100`);
  expect(response.ok, response.raw).toBe(true);
  const history = SessionHistoryResponse.parse(response.body);
  expect(history.session_id, 'independent saved-history read is for the addressed session').toBe(sessionId);
  expect([history.has_earlier, history.has_later], 'this page covers the whole fresh chat').toEqual([false, false]);
  expect(history.entries.filter((entry) => entry.role === 'user').map((entry) => entry.content),
    'saved history contains exactly the one user message').toEqual([TASK_TEXT]);

  // REST projects ordered archive entries, not the SPA's grouped assistant row.
  const toolEntries = history.entries.filter((entry) => entry.type === 'tool_call' || (entry.tool_calls?.length ?? 0) > 0);
  const first = toolEntries[0];
  if (first?.tool_calls?.[0]?.id === DISCOVERY_ID) {
    expect({ type: first.type, calls: first.tool_calls.map(({ id, tool, parameters, status }) => ({ id, tool, parameters, status })) },
      'only the exact leading discovery entry may be excluded from saved fetches').toEqual({
      type: 'tool_call', calls: [{ id: DISCOVERY_ID, tool: 'ToolSearch', parameters: { names: [TOOL] }, status: 'success' }],
    });
    toolEntries.shift();
  }
  expect(toolEntries.map((entry) => ({ type: entry.type, calls: entry.tool_calls?.map(({ id, tool, parameters, status }) => ({
    id, tool, parameters, status,
  })) })), 'saved history has exactly three ordered singleton tool-call entries, once each').toEqual(PAGES.map((entry) => ({
    type: 'tool_call', calls: [{ id: entry.id, tool: TOOL, parameters: { url: pageUrl(fixture, entry) }, status: 'success' }],
  })));
  for (const [i, entry] of PAGES.entries()) {
    expect(fetchedPage(toolEntries[i].tool_calls?.[0]?.result), `saved history: ${entry.id} has only its own fetched page`)
      .toEqual(expectedPage(fixture, entry));
  }

  const assistantMessages = history.entries.filter((entry) => entry.role === 'assistant' && (entry.type === 'message' || entry.type === undefined));
  const terminal = assistantMessages.at(-1);
  expect(terminal?.content, 'last saved assistant message is the terminal answer').toBe(FINAL_TEXT);
  expect(assistantMessages.filter((entry) => entry.content === FINAL_TEXT), 'saved terminal answer appears once').toHaveLength(1);
  expect(terminal ? history.entries.indexOf(terminal) : -1, 'saved terminal answer follows call C')
    .toBeGreaterThan(history.entries.indexOf(toolEntries[PAGES.length - 1]));
}

async function cleanupOwned(actions: ReadonlyArray<() => void | Promise<void>>) {
  const errors: unknown[] = [];
  for (const action of actions) {
    try { await action(); }
    catch (error) { errors.push(error); }
  }
  return errors;
}

test('shows the same running calls in two tabs and after reload', async ({ page, context }, testInfo) => {
  test.setTimeout(240_000);
  const logPath = testInfo.outputPath('tct-gateway.jsonl');
  fs.mkdirSync(testInfo.outputDir, { recursive: true });
  const fixture = await startGatedPages();
  let provider: Awaited<ReturnType<typeof startTogetherProvider>> | undefined;
  let gateway: GatewayProcess | undefined;
  let second: Page | undefined;
  let primaryFailed = false;
  let cleanupErrors: unknown[];
  try {
    provider = await startTogetherProvider(fixture);
    // fetch_url uses its own host setting, not the shared fixture's sandbox setting.
    // Allow the loopback fixture host only in this test-owned gateway.
    gateway = await GatewayProcess.start({ apiBase: provider.url, adminUsername: 'tct-parity',
      env: {
        OMNIPUS_LOG_FILE: logPath,
        OMNIPUS_LOG_LEVEL: 'debug',
        OMNIPUS_TOOLS_WEB_PRIVATE_HOST_WHITELIST: '127.0.0.1',
      } });
    const sessionId = await createTogetherSession(gateway);
    const trafficA = observeTraffic(page);
    const readinessA = observeAddressedAttachReadiness(page);
    await page.context().clearCookies();
    await page.context().addCookies((await gateway.browserStorageState()).cookies);
    await openAttached(page, readinessA, gateway, sessionId);
    await chooseLevel(page, gateway, 'Debug');
    await expect(page.locator(`[data-active-session-id="${sessionId}"]`)).toBeVisible();
    await expect(chatInput(page)).toBeEnabled();
    await waitForConnected(page);
    const liveMark = trafficA.frames.length;
    await chatInput(page).fill(TASK_TEXT);
    provider.beginTurn();
    await chatInput(page).press('Enter');
    await expect.poll(() => trafficA.sends.map(({ session_id, content }) => [session_id, content]),
      { message: 'B12: one real outbound message to the addressed session' }).toEqual([[sessionId, TASK_TEXT]]);

    // Phase 1. In a serial runner the next request cannot arrive: no reply
    // gate is opened until this exact assertion and the live checks succeed.
    const { stages, failures } = provider;
    await expect.poll(() => ({ requests: observedRequests(fixture), held: fixture.heldIds(), released: fixture.releasedIds(),
      model: stages.filter((stage) => stage !== 'discover'), modelFailures: failures }), {
      message: 'B12 overlap: all three real GET requests must still be held at once before any reply is released', timeout: 20_000,
    }).toEqual({ requests: expectedRequests, held: PAGES.map(({ id }) => id), released: [], model: ['three-calls'], modelFailures: [] });
    await expect.poll(() => startFrames(trafficA.frames, liveMark).map((frame) => frame.call_id),
      { message: 'B12: all three starts reach the live tab in model order', timeout: 15_000 }).toEqual(PAGES.map(({ id }) => id));
    expectStarts(trafficA.frames, liveMark, sessionId, fixture, 'initial live tab');
    await expectFetchRows(page, fixture, 'initial live tab', []);
    expectResults(trafficA.frames, liveMark, sessionId, fixture, 'all reply gates held', []);
    expect(provider.failures, 'scripted model edge before any release').toEqual([]);

    // Phase 2. First prove C was consumed inside the app. A/B are still held;
    // check the original socket as well as both fresh addressed replays.
    expect(cBodyReceipts(logPath), 'C receipt cannot exist while C is held').toBe(0);
    fixture.release(C);
    await expect.poll(() => cBodyReceipts(logPath), {
      message: 'B12: gateway fetch decoder read the complete C response while A and B remain held', timeout: 15_000,
    }).toBe(1);
    expect(fixture.releasedIds(), 'only C has a released reply').toEqual([C.id]);
    expect(fixture.heldIds(), 'A and B remain connected and held after the C receipt').toEqual([A.id, B.id]);
    await expectFetchRows(page, fixture, 'live tab after the C receipt', []);
    expectResults(trafficA.frames, liveMark, sessionId, fixture, 'live after C only', []);
    await trafficA.historyIdle();
    const cReloadMark = trafficA.frames.length;
    await openAttached(page, readinessA, gateway, sessionId, true);
    await expectFetchRows(page, fixture, 'first tab reloaded after C only', []);
    expectStarts(trafficA.frames, cReloadMark, sessionId, fixture, 'first tab reloaded after C only');
    second = await context.newPage();
    const trafficB = observeTraffic(second);
    const readinessB = observeAddressedAttachReadiness(second);
    await openAttached(second, readinessB, gateway, sessionId);
    await expectFetchRows(second, fixture, 'second tab attached after C only', []);
    expectStarts(trafficB.frames, 0, sessionId, fixture, 'second tab attached after C only');
    expectStarts(trafficA.frames.slice(0, cReloadMark), liveMark, sessionId, fixture, 'original live epoch after C only');
    expectResults(trafficA.frames, liveMark, sessionId, fixture, 'first tab across the C-only phase', []);
    expectResults(trafficB.frames, 0, sessionId, fixture, 'second tab after C only', []);

    // Phase 3. A publishes once on both live connections; the two reloads
    // must independently replay A once and leave B/C running.
    fixture.release(A);
    for (const [label, tab, traffic, mark] of [['first tab', page, trafficA, cReloadMark], ['second tab', second, trafficB, 0]] as const) {
      await expect.poll(() => resultFrames(traffic.frames, mark).map(({ call_id }) => call_id),
        { message: `${label}: only A publishes while B is held`, timeout: 15_000 }).toEqual([A.id]);
      await expectFetchRows(tab, fixture, `${label} live after A`, [A]);
      expectResults(traffic.frames, mark, sessionId, fixture, `${label} live after A`, [A]);
    }
    expect(fixture.releasedIds(), 'B remains held through both A-phase reloads').toEqual([A.id, C.id]);
    await trafficA.historyIdle();
    await trafficB.historyIdle();
    const finalMarkA = trafficA.frames.length;
    const finalMarkB = trafficB.frames.length;
    for (const [label, tab, readiness, traffic, mark] of [
      ['first tab', page, readinessA, trafficA, finalMarkA], ['second tab', second, readinessB, trafficB, finalMarkB],
    ] as const) {
      await openAttached(tab, readiness, gateway, sessionId, true);
      await expectFetchRows(tab, fixture, `${label} reloaded after A`, [A]);
      expectStarts(traffic.frames, mark, sessionId, fixture, `${label} reloaded after A`);
      expectResults(traffic.frames, mark, sessionId, fixture, `${label} reloaded after A`, [A]);
    }
    // Count the pre-reload live epoch separately, to catch a late duplicate
    // that a subsequent snapshot would otherwise replace.
    const priorA = trafficA.frames.slice(0, finalMarkA);
    const priorB = trafficB.frames.slice(0, finalMarkB);
    expectStarts(priorA, cReloadMark, sessionId, fixture, 'first tab live A epoch');
    expectStarts(priorB, 0, sessionId, fixture, 'second tab live A epoch');
    expectResults(priorA, cReloadMark, sessionId, fixture, 'first tab live A epoch', [A]);
    expectResults(priorB, 0, sessionId, fixture, 'second tab live A epoch', [A]);

    // Phases 4–5. The final epochs already contain replayed A; the only new
    // result frames must be B then C. After turn completion assert the whole
    // ledger (not just the first time a matching prefix was seen).
    expect(fixture.heldIds(), 'B stays connected and held until its explicit release').toEqual([B.id]);
    fixture.release(B);
    const finalTabs = [['first tab', page, trafficA, finalMarkA], ['second tab', second, trafficB, finalMarkB]] as const;
    for (const [label, tab] of finalTabs) {
      await expect(tab.getByText(FINAL_TEXT, { exact: true }), `${label}: final answer visible`).toBeVisible({ timeout: 30_000 });
      await expect(tab.getByTestId('streaming-message-anchor'), `${label}: turn finished, live anchor gone`).toHaveCount(0, { timeout: 30_000 });
      await expectFetchRows(tab, fixture, `${label} after the final answer`, PAGES);
      await expect.poll(() => tab.locator('[data-history-tool-row]').evaluateAll((elements, skip) =>
        elements.map((element) => element.getAttribute('data-history-tool-row')).filter((id) => id !== skip), DISCOVERY_ID),
      { message: `${label}: settled rows carry the same three call IDs once, in model order` }).toEqual(PAGES.map(({ id }) => id));
      await expect(tab.getByTestId('user-message'), `${label}: one user message`).toHaveCount(1);
      await expect(tab.getByTestId('user-message').getByText(TASK_TEXT, { exact: true }),
        `${label}: the one user message is the submitted prompt`).toBeVisible();
    }
    await expectSavedHistory(gateway, sessionId, fixture);
    for (const [label, , traffic, mark] of finalTabs) {
      expectStarts(traffic.frames, mark, sessionId, fixture, `${label} final epoch`);
      expectResults(traffic.frames, mark, sessionId, fixture, `${label} final epoch (A replay, then B, C live)`, PAGES);
    }
    expect(provider.stages.filter((stage) => stage !== 'discover'), 'one three-call model answer, then one final answer').toEqual(['three-calls', 'final']);
    expect(provider.failures, 'no unexpected requests at the scripted model edge').toEqual([]);
    expect(observedRequests(fixture), 'one GET per fixture path, with no extras or retries').toEqual(expectedRequests);
    expect(fixture.failures, 'no failed or unexpected fixture requests').toEqual([]);
    expect(trafficA.failures, 'first tab frames match the generated contract').toEqual([]);
    expect(trafficB.failures, 'second tab frames match the generated contract').toEqual([]);
    expect(trafficA.sends.map(({ session_id, content }) => [session_id, content]), 'first tab sent exactly one input').toEqual([[sessionId, TASK_TEXT]]);
    expect(trafficB.sends, 'second tab sends no input').toHaveLength(0);
  } catch (error) {
    primaryFailed = true;
    throw error;
  } finally {
    cleanupErrors = await cleanupOwned([
      ...PAGES.map((entry) => () => fixture.release(entry)),
      async () => { if (second && !second.isClosed()) await second.close(); },
      () => gateway?.stop(), () => provider?.close(), () => fixture.close(),
    ]);
    if (primaryFailed && cleanupErrors.length) console.error('B12 cleanup also failed (primary error preserved):', cleanupErrors);
  }
  expect(cleanupErrors, 'all test-owned fixture handles shut down normally').toEqual([]);
});
