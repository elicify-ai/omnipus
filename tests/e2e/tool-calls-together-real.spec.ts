// #2486 Chief Architect §3 real-model rows; llm-chat. No scripted model edge.
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import { mkdir, readFile, readdir, lstat, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { expect, test, type Page, type TestInfo } from '@playwright/test';
import { z } from 'zod';
import {
  Agent, LibraryEntry, Session, SessionHistoryResponse, ToolRegistryEntry, Workspace, WorkspaceDelegation,
} from '../../src/lib/api/generated/schemas';
import type {
  AgentCreateRequestMain, AgentCreateRequestSubagent, CreateVaultRequest,
  SessionCreateRequest, WorkspaceCreateRequest, WorkspaceDelegationUpdateRequest,
} from '../../src/lib/api/generated/openapi-types';
import { WsFrame } from '../../src/lib/api/generated/ws-schemas';
import { observeAddressedAttachReadiness } from './fixtures/addressed-attach-readiness';
import { E2E_FALLBACK } from './fixtures/e2e-model';
import { onboardViaAPI } from './fixtures/onboard-via-api';
import { chatInput, waitForConnected } from './fixtures/selectors';
import { getFreePort, loginAPI, startGateway, type GatewayHandle } from './setup';

test.describe.configure({ retries: 0 });
test.use({ trace: 'off', screenshot: 'off', video: 'off', storageState: { cookies: [], origins: [] } });

// Deliberately use the shared fallback pair as the only route for these rows.
const ROUTE = { provider: E2E_FALLBACK.provider, model: E2E_FALLBACK.model } as const;
const LOOPBACK = '127.0.0.1';
const HOLD_MS = 3_000; // Architect §3.1: every response is held for three seconds.
const TURN_WAIT_MS = 120_000; // One real model turn, including discovery and follow-up rounds.

// not-wire-format: minimized projection of the private, owned session archive
// (pkg/session/model_payload.go::ModelPayload and ::ToolResultFor). Do not dump
// or attach the archive: unrelated fields can contain provider reasoning.
const ArchiveRecord = z.object({
  id: z.string().min(1), agent_id: z.string(), role: z.string().optional(), content: z.string().optional(),
  type: z.string().optional(), turn_id: z.string().optional(), status: z.string().optional(),
  truncated: z.boolean().optional(), provider_id: z.string().optional(), model_id: z.string().optional(),
  model_message: z.object({
    role: z.string(), content: z.string(), tool_call_id: z.string().optional(),
    tool_calls: z.array(z.object({
      id: z.string().min(1), name: z.string().min(1),
      function: z.object({ arguments: z.string() }),
    })).optional(),
  }).optional(),
  tool_result_for: z.object({ assistant_entry_id: z.string().min(1), tool_call_id: z.string().min(1) }).optional(),
});
type ArchiveRecord = z.infer<typeof ArchiveRecord>;
type Frame<K extends WsFrame['type']> = Extract<WsFrame, { type: K }>;
type Call = { id: string; tool: string; args: Record<string, unknown>; result: string };
type Batch = Call[];

function decode<T>(schema: z.ZodType<T>, value: unknown, label: string): T {
  const parsed = schema.safeParse(value);
  if (!parsed.success) throw new Error(`${label}: invalid evidence shape`);
  return parsed.data;
}

function json(text: string, label: string): unknown {
  try { return JSON.parse(text) as unknown; }
  catch { throw new Error(`${label}: invalid JSON`); }
}

function only<T>(items: readonly T[], label: string): T {
  const item = items[0];
  if (items.length !== 1 || item === undefined) throw new Error(`${label}: expected exactly one, got ${items.length}`);
  return item;
}

async function stopOwnedChild(child: GatewayHandle['process']) {
  if (child.exitCode !== null || child.signalCode !== null) return;
  const exited = once(child, 'exit').then(() => true);
  child.kill('SIGTERM');
  if (await Promise.race([exited, delay(8_000, false, { ref: false })])) return;
  child.kill('SIGKILL');
  if (!(await Promise.race([exited, delay(5_000, false, { ref: false })]))) {
    throw new Error('Owned gateway did not exit after SIGTERM and SIGKILL');
  }
  // Deliberately retain the private gateway home; do not call the deleting fixture teardown.
}

async function withGateway(page: Page, fetchFixture: boolean, work: (gw: GatewayHandle) => Promise<void>) {
  const gw = await startGateway({
    port: await getFreePort(), skipOnboarding: true, extraArgs: [], // Do not inherit fixture --sandbox=off.
    adminPassword: randomUUID(),
    fixtureConfig: {
      gateway: { host: LOOPBACK }, sandbox: { ssrf: { enabled: true } },
      // Supported fetch_url configuration (not sandbox.ssrf.allow_internal).
      // It accepts exact IPs, not ports. Only this disposable gateway gets the
      // exact IPv4 loopback entry; our prompts address only the owned origin.
      ...(fetchFixture ? { tools: { web: { private_host_whitelist: [LOOPBACK] } } } : {}),
    },
  });
  try {
    // Node fetch in the stock onboarding helper keeps the key out of Playwright.
    // Passing the shared fallback pair explicitly selects single-route onboarding.
    await onboardViaAPI({ baseURL: gw.baseURL, providerID: ROUTE.provider, model: ROUTE.model,
      username: gw.adminUsername, password: gw.adminPassword }).catch(() => {
      throw new Error('SETUP: native onboarding for the exact OpenRouter model failed');
    });
    try {
      const { setCookies } = await loginAPI(gw.baseURL, gw.adminUsername, gw.adminPassword);
      // SameSite=Strict, Path=/; use only the cookies issued by our plain HTTP fixture.
      await page.context().addCookies(['omnipus-session', 'csrf'].map(name => {
        const line = only(setCookies.filter(cookie => cookie.startsWith(`${name}=`)), 'fixture login cookie');
        const value = line.split(';', 1)[0].slice(name.length + 1);
        if (!value) throw new Error('Empty fixture login cookie');
        return { name, value, url: gw.baseURL, sameSite: 'Strict' as const, httpOnly: name === 'omnipus-session' };
      }));
    } catch { throw new Error('SETUP: isolated native login or in-memory cookie setup failed'); }
    await work(gw);
  } finally {
    await stopOwnedChild(gw.process);
  }
}

async function api(page: Page, gw: GatewayHandle, method: 'GET' | 'POST' | 'PUT', route: string, data?: object) {
  const cookies = await page.context().cookies(gw.baseURL);
  const session = cookies.find(c => c.name === 'omnipus-session');
  const csrf = cookies.find(c => c.name === 'csrf');
  if (!session || !csrf) throw new Error('SETUP: no session or CSRF cookie from the owned gateway login');
  // Node's fetch keeps authentication headers out of Playwright request logs.
  const response = await fetch(`${gw.baseURL}/api/v1/${route}`, {
    method, redirect: 'error', signal: AbortSignal.timeout(15_000),
    body: data ? JSON.stringify(data) : undefined,
    headers: { Cookie: `${session.name}=${session.value}; csrf=${csrf.value}`, 'X-Csrf-Token': csrf.value,
      ...(data ? { 'Content-Type': 'application/json' } : {}) },
  }).catch(() => { throw new Error(`Native gateway transport failed: ${method} ${route}`); });
  expect(response.ok, `${method} ${route}: native gateway HTTP ${response.status}`).toBe(true);
  return json(await response.text(), `REST ${method} ${route}`);
}

async function createAttempt(page: Page, gw: GatewayHandle, primaryTools: string[], helperCount = 0) {
  const nonce = randomUUID().slice(0, 12);
  const catalog = decode(z.array(ToolRegistryEntry), await api(page, gw, 'GET', 'tools'), 'tool catalog');
  async function agent(type: 'Main' | 'Subagent', suffix: string, allowed: string[]) {
    for (const name of allowed) {
      expect(catalog.some(tool => tool.name === name && tool.source === 'builtin'), `SETUP: native ${name} registered`).toBe(true);
    }
    const keep = new Set(['ToolSearch', ...allowed]);
    // Tighten only the new agent's policies, including every mutable builtin we
    // do not need. In particular the parent cannot repair the shared file.
    const set = Object.fromEntries(catalog.filter(tool => tool.source === 'builtin' && !tool.permission_fixed && !keep.has(tool.name))
      .map(tool => [tool.name, 'deny' as const]));
    // A new agent starts without the note tools, so what this scenario needs is allowed by name.
    const grant = Object.fromEntries(allowed.map(name => [name, 'allow' as const]));
    const common = { name: `Together ${nonce} ${suffix}`, ...ROUTE, fallback_models: [], tool_policy_changes: { set: { ...set, ...grant } },
      soul: 'Perform only the specified synthetic workspace actions. Use ToolSearch if a requested tool is not yet available. Never invent results.' };
    const body: AgentCreateRequestMain | AgentCreateRequestSubagent = type === 'Main'
      ? { ...common, type }
      : { ...common, type, description: 'Make one exact requested edit in the shared synthetic workspace file.' };
    const created = decode(Agent, await api(page, gw, 'POST', 'agents', body), 'new fixture agent');
    expect({ provider: created.provider, model: created.model, fallback: created.fallback_models ?? [] }, 'SETUP: pinned agent route, no fallback')
      .toEqual({ ...ROUTE, fallback: [] });
    return created.id;
  }
  const main = await agent('Main', 'parent', primaryTools);
  const helpers: string[] = [];
  for (let n = 0; n < helperCount; n++) helpers.push(await agent('Subagent', `helper ${n + 1}`, ['read_file', 'edit_file', 'message_parent']));
  const workspace = decode(Workspace, await api(page, gw, 'POST', 'workspaces', {
    name: `Together ${nonce}`, core_team: [main, ...helpers],
  } satisfies WorkspaceCreateRequest), 'new fixture workspace');
  if (helpers.length) {
    const route = `workspaces/${workspace.id}/delegation`;
    const before = decode(WorkspaceDelegation, await api(page, gw, 'GET', route), 'initial delegation graph');
    const edges = helpers.map(to_agent => ({ from_agent: main, to_agent, modes: ['direct' as const] }));
    const saved = decode(WorkspaceDelegation, await api(page, gw, 'PUT', route, {
      revision: before.revision, edges,
    } satisfies WorkspaceDelegationUpdateRequest), 'saved delegation graph');
    expect(saved.edges.map(edge => [edge.from_agent, edge.to_agent]).sort(), 'SETUP: only our two helper edges')
      .toEqual(edges.map(edge => [edge.from_agent, edge.to_agent]).sort());
  }
  const session = decode(Session, await api(page, gw, 'POST', 'sessions', {
    type: 'chat', agent_id: main, workspace_id: workspace.id,
  } satisfies SessionCreateRequest), 'new fixture session');
  return { nonce, main, helpers, workspace: workspace.id, session: session.id,
    workDir: path.join(gw.homeDir, 'workspaces', workspace.id, 'work') };
}
type Attempt = Awaited<ReturnType<typeof createAttempt>>;

async function archive(gw: GatewayHandle, session: string) {
  if (!/^[\w-]+$/.test(session)) throw new Error('EVIDENCE: invalid fixture session ID');
  const dir = path.join(gw.homeDir, 'sessions', session);
  const days = (await readdir(dir)).filter(name => /^\d{4}-\d{2}-\d{2}\.jsonl$/.test(name)).sort();
  const rows: ArchiveRecord[] = [];
  for (const name of [...days, 'transcript.jsonl']) {
    const raw = await readFile(path.join(dir, name), 'utf8');
    const end = raw.lastIndexOf('\n');
    if (end < 0 || (name !== 'transcript.jsonl' && end !== raw.length - 1)) {
      throw new Error('EVIDENCE: no complete archive partition');
    }
    // A later wake can append to the active tail while we read. Only consider
    // committed JSONL records; success still requires all terminal and call IDs.
    for (const line of raw.slice(0, end).split('\n')) rows.push(decode(ArchiveRecord, json(line, 'archive row'), 'archive row'));
  }
  return rows;
}

function requireProvider(rows: ArchiveRecord[], agent: string, turn: string) {
  const calls = rows.filter(row => row.agent_id === agent && row.turn_id === turn && row.provider_id !== undefined);
  expect(calls.length, 'EVIDENCE: native provider accounting for the addressed turn').toBeGreaterThan(0);
  for (const call of calls) {
    expect({ provider: call.provider_id, model: call.model_id }, 'actual provider call route').toEqual(ROUTE);
  }
  expect(rows.some(row => row.agent_id === agent && row.turn_id === turn &&
    (row.status === 'error' || row.status === 'interrupted' || row.truncated || row.type === 'provider_fallback' || row.type === 'turn_canceled')),
  'EVIDENCE: no failed, truncated, cancelled, or fallback turn').toBe(false);
}

// Looking for a tool or a skill changes nothing, and a real model does it before it starts.
const LOOKUPS = ['ToolSearch', 'Skill'];

async function batches(page: Page, gw: GatewayHandle, session: string, agent: string, turn: string,
  rows: ArchiveRecord[], permitted: string[]): Promise<Batch[]> {
  const history = decode(SessionHistoryResponse, await api(page, gw, 'GET', `sessions/${session}/messages?limit=100`), 'session history');
  expect({ id: history.session_id, earlier: history.has_earlier, later: history.has_later }, 'EVIDENCE: complete addressed attempt history')
    .toEqual({ id: session, earlier: false, later: false });
  const outcomes = history.entries.filter(row => row.agent_id === agent && row.turn_id === turn)
    .flatMap(row => row.tool_calls ?? []);
  // One model_message with tool_calls is appended by recordToolCalls for ONE
  // response, before dispatch. Never group chat-display rows by turn or timing.
  const groups = rows.filter(row => row.agent_id === agent && row.model_message?.role === 'assistant' && row.model_message.tool_calls?.length);
  const ids = groups.flatMap(row => (row.model_message?.tool_calls ?? []).map(call => call.id));
  // Some model services give an identical call in a LATER reply the same ID again. Within one reply IDs are distinct.
  for (const row of groups) {
    const own = (row.model_message?.tool_calls ?? []).map(call => call.id);
    expect(new Set(own).size, 'EVIDENCE: distinct submitted call IDs in one reply').toBe(own.length);
  }
  expect([...new Set(outcomes.map(call => call.id))].sort(), 'EVIDENCE: all stored submissions have exact, same-turn tool settlements')
    .toEqual([...new Set(ids)].sort());
  return groups.map(row => (row.model_message?.tool_calls ?? []).map((call): Call => {
    expect([...LOOKUPS, ...permitted].includes(call.name), 'agent invoked only tools named by this scenario').toBe(true);
    const result = only(rows.filter(candidate => candidate.tool_result_for?.assistant_entry_id === row.id &&
      candidate.tool_result_for.tool_call_id === call.id), 'EVIDENCE: result belongs to this assistant response and call');
    expect(result.model_message?.tool_call_id, 'saved model result names the exact call').toBe(call.id);
    expect(result.model_message?.role, 'saved result has tool role').toBe('tool');
    const settlements = outcomes.filter(item => item.id === call.id);
    // A look-up may be refused. Every call that does the work of a scenario has to succeed.
    for (const settled of settlements) {
      expect(settled.tool, 'the settlement names the submitted tool').toBe(call.name);
      if (!LOOKUPS.includes(call.name)) expect(settled.status, `real ${call.name} settled successfully`).toBe('success');
    }
    const args = decode(z.record(z.unknown()), json(call.function.arguments, 'submitted tool arguments'), 'submitted tool arguments');
    return { id: call.id, tool: call.name, args, result: result.model_message?.content ?? '' };
  }));
}

async function send(page: Page, gw: GatewayHandle, attempt: Attempt, prompt: string, permitted: string[]) {
  const frames: WsFrame[] = [];
  const outgoing: Frame<'message'>[] = [];
  let badFrame = false;
  let handoff = false;
  const subscriptions: (() => void)[] = [];
  const onSocket = (socket: import('@playwright/test').WebSocket) => {
    const url = new URL(socket.url());
    if (url.host !== new URL(gw.baseURL).host || url.pathname !== '/api/v1/chat/ws') return;
    const parse = ({ payload }: { payload: string | Buffer }, inbound: boolean) => {
      try {
        const frame = decode(WsFrame, json(payload.toString(), 'chat frame'), 'chat frame');
        if (inbound) frames.push(frame);
        else if (frame.type === 'message') outgoing.push(frame);
      } catch { badFrame = true; }
    };
    const received = (p: { payload: string | Buffer }) => parse(p, true);
    const sent = (p: { payload: string | Buffer }) => parse(p, false);
    socket.on('framereceived', received);
    socket.on('framesent', sent);
    subscriptions.push(() => { socket.off('framereceived', received); socket.off('framesent', sent); });
  };
  const dispose = () => {
    page.off('websocket', onSocket);
    for (const unsubscribe of subscriptions) unsubscribe();
  };
  page.on('websocket', onSocket);
  const readiness = observeAddressedAttachReadiness(page);
  const waiter = readiness.arm(attempt.session);
  try {
    await page.goto(`${gw.baseURL}/#/sessions/${attempt.session}`);
    await waiter.wait();
    await expect(page.locator(`[data-active-session-id="${attempt.session}"]`)).toBeVisible();
    await waitForConnected(page);
    await expect(chatInput(page)).toBeEnabled();
    const mark = frames.length;
    await chatInput(page).fill(prompt);
    await chatInput(page).press('Enter');
    const live = () => frames.slice(mark).filter(frame => 'session_id' in frame && frame.session_id === attempt.session);
    await expect.poll(() => badFrame || live().some(frame => frame.type === 'error' || frame.type === 'tool_approval_required' || frame.type === 'done'),
      { timeout: TURN_WAIT_MS, message: 'native turn emitted a terminal event (no model retry on timeout)' }).toBe(true);
    expect(badFrame, 'EVIDENCE: native chat frame decode').toBe(false);
    expect(live().filter(frame => frame.type === 'error' || frame.type === 'tool_approval_required').map(frame => frame.type),
      'no model, setup, or tool approval error').toEqual([]);
    const sent = only(outgoing, 'one outbound attempt message');
    expect(sent.content === prompt && sent.session_id === attempt.session && Boolean(sent.client_message_id), 'submitted exactly the scoped prompt').toBe(true);
    const receipt = only(live().filter((frame): frame is Frame<'user_message'> =>
      frame.type === 'user_message' && frame.client_message_id === sent.client_message_id), 'addressed persisted input receipt');
    const started = only(live().filter((frame): frame is Frame<'turn_started'> =>
      frame.type === 'turn_started' && frame.active_turn.agent_id === attempt.main), 'started attempt turn');
    const done = only(live().filter((frame): frame is Frame<'done'> =>
      frame.type === 'done' && frame.turn_id === started.active_turn.turn_id), 'done for the attempt turn');
    const rows = await archive(gw, attempt.session);
    const first = rows.findIndex(row => row.id === receipt.id && row.role === 'user');
    const last = rows.findIndex(row => row.id === done.message_id && row.turn_id === done.turn_id && row.role === 'assistant');
    if (first < 0 || last <= first || !done.turn_id) throw new Error('EVIDENCE: missing native input/terminal archive boundaries');
    const terminal = rows[last];
    expect(Boolean(terminal.content?.trim()) && terminal.agent_id === attempt.main && terminal.provider_id === ROUTE.provider && terminal.model_id === ROUTE.model,
      'EVIDENCE: terminal answer is a nonempty answer from the exact real model').toBe(true);
    requireProvider(rows.slice(first, last + 1), attempt.main, done.turn_id);
    const grouped = await batches(page, gw, attempt.session, attempt.main, done.turn_id, rows.slice(first, last + 1), permitted);
    // Keep listening for late child end events; the caller owns this observer now.
    handoff = true;
    return { grouped, answer: terminal.content ?? '', live, requireIntact: () => expect(badFrame, 'EVIDENCE: no malformed late frame').toBe(false), dispose };
  } finally {
    waiter.cancel();
    readiness.dispose();
    if (!handoff) dispose();
  }
}

async function withOneModelRetry(page: Page, info: TestInfo, row: string, tools: string[], exercise:
  (gw: GatewayHandle, attempt: Attempt, n: number) => Promise<'exercised' | 'not-exercised'>,
  options: { fetchFixture?: boolean; helpers?: number } = {}) {
  expect(info.retry, 'no inherited Playwright retries for this paid row').toBe(0);
  test.setTimeout(420_000); // Boot plus two scoped attempts, each bounded above; helper settlement may outlive the parent.
  await withGateway(page, options.fetchFixture ?? false, async gw => {
    for (let n = 1; n <= 2; n++) {
      const attempt = await createAttempt(page, gw, tools, options.helpers);
      // No catch: setup, observation, tool, or product assertions never retry.
      if (await exercise(gw, attempt, n) === 'exercised') return;
    }
    throw new Error(`NOT TESTED: ${row}: the real model did not submit the required scenario in either fresh attempt`);
  });
}

function exactWord(text: string, word: string) {
  return new RegExp(`\\b${word}\\b`, 'u').test(text);
}

async function startOrigin(nonce: string) {
  const words = ['marlbine', 'veltsora', 'norplume'].map(prefix => `${prefix}${randomUUID().replaceAll('-', '').slice(0, 8)}`);
  const paths = words.map((_, n) => `/${nonce}/item-${n + 1}`);
  const records: { target: number; start: number; end?: number; finished: boolean }[] = [];
  let unexpected = 0;
  const clock = () => performance.now(); // Same monotonic clock for all request starts and ends.
  const server = createServer((req, res) => {
    const target = paths.indexOf(req.url ?? '');
    if (req.method !== 'GET' || target === -1) { unexpected++; res.writeHead(404).end(); return; }
    const record: (typeof records)[number] = { target, start: clock(), finished: false };
    records.push(record);
    const timer = setTimeout(() => res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' }).end(words[target]), HOLD_MS);
    res.once('finish', () => { record.finished = true; record.end = clock(); });
    res.once('close', () => { clearTimeout(timer); record.end ??= clock(); });
  });
  const ready = once(server, 'listening');
  server.listen(0, LOOPBACK);
  await ready;
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('SETUP: no bound fixture origin');
  const fixtures = paths.map((p, index) => ({ url: `http://${LOOPBACK}:${address.port}${p}`, word: words[index] }));
  return { fixtures, records, unexpected: () => unexpected, close: () => new Promise<void>((resolve, reject) => {
    server.close(error => error ? reject(error) : resolve());
    server.closeAllConnections();
  }) };
}

test('three fetch_url calls in one answer', async ({ page }, info) => {
  await withOneModelRetry(page, info, 'three fetch_url calls together', ['fetch_url'], async (gw, attempt, n) => {
    const origin = await startOrigin(attempt.nonce);
    try {
      const urls = origin.fixtures.map(fixture => fixture.url);
      const observed = await send(page, gw, attempt, [
        'Use native fetch_url exactly once per URL. If needed, load fetch_url with ToolSearch first, then submit all three fetch_url calls in one assistant response before receiving any of their results.',
        'These exact fixture URLs are authorized on this disposable gateway. In your final answer quote the exact one word returned by each URL. Do not fetch anything else.',
        ...urls,
      ].join('\n'), ['ToolSearch', 'fetch_url']);
      try {
        const calls = observed.grouped.flat().filter(call => call.tool === 'fetch_url');
        const submitted = calls.map(call => urls.indexOf(String(call.args.url)));
        expect(submitted.every(index => index >= 0) && new Set(submitted).size === submitted.length, 'each submitted fetch addresses a different exact fixture URL').toBe(true);
        expect(origin.unexpected(), 'only the exact fixture request paths were reached').toBe(0);
        expect(origin.records.map(row => ({ target: row.target, finished: row.finished })).sort((a, b) => a.target - b.target),
          'one complete native HTTP request for every submitted fetch').toEqual([...submitted].sort().map(target => ({ target, finished: true })));
        for (const call of calls) {
          const fixture = origin.fixtures[urls.indexOf(String(call.args.url))];
          const wrapped = /^\[UNTRUSTED_CONTENT\]\n([\s\S]*)\n\[\/UNTRUSTED_CONTENT\]$/.exec(call.result);
          if (!wrapped || wrapped[0].length !== call.result.length || wrapped[1] === undefined) {
            throw new Error('EVIDENCE: saved fetch result must have the complete untrusted-content wrapper');
          }
          const result = decode(z.object({ url: z.string(), status: z.number(), text: z.string() }), json(wrapped[1], 'fetch tool result'), 'fetch tool result');
          expect(result, 'exact content from each actual fetch tool result').toEqual({ url: fixture.url, status: 200, text: fixture.word });
        }
        await info.attach(`fetch-intervals-attempt-${n}`, { body: JSON.stringify(origin.records), contentType: 'application/json' });
        if (!observed.grouped.some(group => group.filter(call => call.tool === 'fetch_url').length === 3)) return 'not-exercised';
        const latestStart = Math.max(...origin.records.map(record => record.start));
        const earliestEnd = Math.min(...origin.records.map(record => record.end ?? -Infinity));
        expect(earliestEnd - latestStart, 'genuine three-call submission: three real server lifetimes must have a positive common intersection (serial dispatcher is a failure)').toBeGreaterThan(0);
        for (const { word } of origin.fixtures) expect(exactWord(observed.answer, word), 'terminal answer quotes each exact fixture word').toBe(true);
        return 'exercised';
      } finally { observed.dispose(); }
    } finally { await origin.close(); }
  }, { fetchFixture: true });
});

test('reads several notes in one answer', async ({ page }, info) => {
  await withOneModelRetry(page, info, 'distinct native note reads together', ['knowledge_read'], async (gw, attempt) => {
    const collection = 'Proof Notes';
    const vault = decode(LibraryEntry, await api(page, gw, 'POST', `library/${attempt.workspace}/vaults`,
      { name: collection } satisfies CreateVaultRequest), 'created synthetic note collection');
    expect(vault.path, 'SETUP: the returned vault path stays inside this workspace').toBe(collection);
    const notes = [{ file: 'north.md', text: `copper${attempt.nonce}` }, { file: 'south.md', text: `indigo${attempt.nonce}` }];
    for (const note of notes) await writeFile(path.join(attempt.workDir, collection, note.file), `${note.text}\n`, { flag: 'wx' });
    const observed = await send(page, gw, attempt, [
      `Read both notes in the ${collection} knowledge base via native knowledge_read: north.md and south.md.`,
      'If necessary use ToolSearch first, then submit both knowledge_read calls in one response. Read each whole note once and quote its exact body word in your final answer.',
    ].join(' '), ['ToolSearch', 'knowledge_read']);
    try {
      for (const call of observed.grouped.flat().filter(call => call.tool === 'knowledge_read')) {
        const note = only(notes.filter(note => call.args.path === note.file), 'read input identifies an independently seeded note');
        const lines = call.result.split(/\r?\n/);
        expect(lines[0]?.startsWith(`${note.file} — version `), 'the original result identifies this exact note').toBe(true);
        expect(lines.filter(line => line === note.text), 'the original read contains that note’s exact seeded body line').toHaveLength(1);
        expect(notes.filter(other => other !== note && lines.includes(other.text)), 'one note result does not substitute the other note’s content').toHaveLength(0);
      }
      if (!observed.grouped.some(group => new Set(group.filter(call => call.tool === 'knowledge_read').map(call => call.args.path)).size === 2)) return 'not-exercised';
      for (const note of notes) expect(exactWord(observed.answer, note.text), 'current terminal answer uses each independently seeded note').toBe(true);
      return 'exercised';
    } finally { observed.dispose(); }
  });
});

test('write a new file and list its folder in one answer', async ({ page }, info) => {
  await withOneModelRetry(page, info, 'new write and containing-folder list together', ['write_file', 'list_directory'], async (gw, attempt) => {
    const folder = 'ordering';
    const leaf = `created-${attempt.nonce}.txt`;
    const file = `${folder}/${leaf}`;
    const content = `ordering-${attempt.nonce}\n`;
    const absolute = path.join(attempt.workDir, file);
    await mkdir(path.join(attempt.workDir, folder), { recursive: true });
    await expect(lstat(absolute)).rejects.toMatchObject({ code: 'ENOENT' });
    const observed = await send(page, gw, attempt, [
      'If needed, load both write_file and list_directory using ToolSearch first.',
      'Then submit exactly these two tool calls in this order in ONE assistant response, before receiving either result:',
      `1. write_file with path ${file}, overwrite false, and exact JSON string content ${JSON.stringify(content)}.`,
      `2. list_directory with path ${folder}. Do not repeat either call or make any other changes.`,
    ].join('\n'), ['ToolSearch', 'write_file', 'list_directory']);
    try {
      const all = observed.grouped.flat();
      const writes = all.filter(call => call.tool === 'write_file');
      const lists = all.filter(call => call.tool === 'list_directory');
      expect(writes.length, 'no later write may repair the original action').toBeLessThanOrEqual(1);
      expect(lists.length, 'no later re-list may repair the original result').toBeLessThanOrEqual(1);
      for (const write of writes) {
        expect({ path: write.args.path, content: write.args.content, overwrite: write.args.overwrite ?? false },
          'the exact new-file write input').toEqual({ path: file, content, overwrite: false });
        expect(await readFile(absolute, 'utf8'), 'the successful write persisted the independent fixture content').toBe(content);
      }
      for (const list of lists) expect(list.args.path, 'the exact containing-folder list input').toBe(folder);
      const together = observed.grouped.find(group => group.some(call => call.tool === 'write_file') && group.some(call => call.tool === 'list_directory'));
      if (!together) return 'not-exercised';
      const list = only(lists, 'the original list result');
      expect(together.filter(call => !LOOKUPS.includes(call.tool)).map(call => call.id), 'model submitted the write before the list in that batch')
        .toEqual([only(writes, 'one write in the attempt').id, list.id]);
      expect(list.result.split(/\r?\n/).filter(line => line === `FILE: ${leaf}`), 'the original same-batch list result names the new file as an exact file entry').toHaveLength(1);
      return 'exercised';
    } finally { observed.dispose(); }
  });
});

async function verifyHelper(page: Page, gw: GatewayHandle, child: string, agent: string, file: string, oldText: string, newText: string) {
  const rows = await archive(gw, child);
  const turn = only([...new Set(rows.filter(row => row.agent_id === agent && row.provider_id && row.turn_id).map(row => row.turn_id))],
    'unique provider-backed helper turn');
  if (!turn) throw new Error('EVIDENCE: helper turn is missing its ID');
  requireProvider(rows, agent, turn);
  const grouped = await batches(page, gw, child, agent, turn, rows, ['read_file', 'edit_file', 'message_parent']);
  const edit = only(grouped.flat().filter(call => call.tool === 'edit_file'), 'helper made one successful edit, not a later repair');
  expect({ path: edit.args.path, old_text: edit.args.old_text, new_text: edit.args.new_text }, 'helper performed its own exact assigned change')
    .toEqual({ path: file, old_text: oldText, new_text: newText });
}

test('two distinct helpers change the same synthetic workspace file', async ({ page }, info) => {
  await withOneModelRetry(page, info, 'two distinct helper launches', ['delegate'], async (gw, attempt) => {
    const file = `shared-${attempt.nonce}.txt`;
    const absolute = path.join(attempt.workDir, file);
    const old = ['north=pending', 'south=pending'];
    const updated = ['north=cedar', 'south=quartz'];
    await mkdir(attempt.workDir, { recursive: true });
    await writeFile(absolute, `fixed\n${old.join('\n')}\n`, { flag: 'wx' });
    const jobs = attempt.helpers.map((agent, n) => ({ agent, label: `edit-${n + 1}`, task:
      `Use native edit_file exactly once on ${file} in the shared workspace. Replace exactly ${old[n]} with ${updated[n]}. Change nothing else, then finish.` }));
    const observed = await send(page, gw, attempt, [
      'Use native delegate action run to start the two helpers together in one assistant response. Load delegate first via ToolSearch if needed.',
      'Do not specify isolation, do not edit the file yourself, and do not send follow-up edits. After launching both, end your turn and let the helpers finish.',
      ...jobs.map(job => JSON.stringify({ action: 'run', agent_id: job.agent, label: job.label, task: job.task })),
    ].join('\n'), ['ToolSearch', 'delegate']);
    try {
      const launches = observed.grouped.flat().filter(call => call.tool === 'delegate');
      const expected = launches.map(call => {
        const job = only(jobs.filter(job => call.args.agent_id === job.agent), 'delegate addresses one of the two assigned helpers');
        expect(call.args.action ?? 'run', 'the helper action is a launch').toBe('run');
        expect(call.args.isolation, 'the helpers must operate on the same workspace, not a copy').toBeUndefined();
        return { call, job, index: jobs.indexOf(job) };
      });
      expect(new Set(expected.map(({ job }) => job.agent)).size, 'no duplicate launches of the same helper').toBe(launches.length);
      const starts = () => observed.live().filter(frame => frame.type === 'subagent_start');
      const ends = () => observed.live().filter(frame => frame.type === 'subagent_end');
      const children = new Map<string, { agent: string; index: number }>();
      for (const { call, job, index } of expected) {
        await expect.poll(() => starts().some(frame => frame.parent_call_id === call.id), { timeout: TURN_WAIT_MS, message: 'native child session starts for this exact delegate call' }).toBe(true);
        const start = only(starts().filter(frame => frame.parent_call_id === call.id), 'one child span for this launch');
        expect(start.agent_id, 'native child session belongs to the assigned helper').toBe(job.agent);
        if (!start.child_session_id || children.has(start.child_session_id)) throw new Error('EVIDENCE: missing or reused native child session');
        children.set(start.child_session_id, { agent: job.agent, index });
        await expect.poll(() => ends().some(frame => frame.span_id === start.span_id), { timeout: TURN_WAIT_MS, message: 'helper settles in its own native span' }).toBe(true);
        expect(only(ends().filter(frame => frame.span_id === start.span_id), 'one end for this native helper span').status, 'helper terminal outcome').toBe('success');
      }
      // A repair visible in this snapshot must have a submission written BEFORE
      // the body ran. Inspect the child and parent archives AFTER sampling disk,
      // not just the first parent answer (a helper completion can wake it again).
      const persisted = await readFile(absolute, 'utf8');
      for (const [child, { agent, index }] of children) await verifyHelper(page, gw, child, agent, file, old[index], updated[index]);
      // Asking how a helper is doing changes nothing, so it is not a repair.
      const asksForStatus = (call: { name: string; function: { arguments: string } }) => call.name === 'delegate' &&
        decode(z.record(z.unknown()), json(call.function.arguments, 'parent tool arguments'), 'parent tool arguments').action === 'status';
      const parentCalls = (await archive(gw, attempt.session))
        .filter(row => row.agent_id === attempt.main && row.model_message?.role === 'assistant')
        .flatMap(row => row.model_message?.tool_calls ?? []).filter(call => !LOOKUPS.includes(call.name) && !asksForStatus(call));
      expect(parentCalls.map(call => ({ id: call.id, tool: call.name })), 'no later parent call may repair either helper’s edit')
        .toEqual(launches.map(call => ({ id: call.id, tool: 'delegate' })));
      observed.requireIntact();
      // Two real helper changes are the required exercise. If the launches were
      // split, verify their actions first so sequencing cannot hide lost data.
      if (children.size !== 2) return 'not-exercised';
      expect(persisted, 'both independently assigned edits survive, including the untouched line').toBe(`fixed\n${updated.join('\n')}\n`);
      if (!observed.grouped.some(group => group.filter(call => call.tool === 'delegate').length === 2)) return 'not-exercised';
      return 'exercised';
    } finally { observed.dispose(); }
  }, { helpers: 2 });
});
