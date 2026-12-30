// #2486 B12 and B13 end-to-end rows
// (docs/internal/specs/2486-tool-calls-together.md, S2.3/R5 and S2.4/R6).
//
// B12: two real bash tool calls sent in ONE model answer run together. While
// both bodies are still inside, one ends first; the live tab is reloaded and
// a second tab attaches between the ends. Every view shows the same call ids
// in reply order, the still-running call stays running, the completed call
// never revives or duplicates, and after the second call ends both tabs and
// the saved history converge.
//
// B13: holding disk confirmation must still allow the live result to show
// before the turn finishes. The confirmation hold seam for the browser does
// not exist on this build (the spec says #2486 adds no hook or stub and the
// second landing with #2487 proves B13), so the B13 test fails loudly as
// BLOCKED instead of skipping.
//
// Only what leaves the machine is scripted: the model provider is a local
// OpenAI-compatible HTTP server, and the gates live inside the real bash
// bodies as release files. The gateway, tool execution, state store,
// WebSocket frames, REST history and the browser UI are real.

import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { expect, type Page, test } from '@playwright/test';
import { Agent, Session, SessionHistoryResponse, Workspace } from '../../src/lib/api/generated/schemas';
import type { AgentCreateRequestMain, SessionCreateRequest, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types';
import type { WsFrame } from '../../src/lib/api/generated/ws-schemas';
import { GatewayProcess } from './fixtures/gateway-process';
import { chooseLevel } from './fixtures/detail-level';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { E2E_FALLBACK } from './fixtures/e2e-model';
import { assertNativeBashPolicy } from './fixtures/chat-history-paging/agent-tool-policy';
import { observeTraffic, settled } from './fixtures/chat-history-paging/harness';
import { observeAddressedAttachReadiness } from './fixtures/addressed-attach-readiness';
import { chatInput, waitForConnected } from './fixtures/selectors';

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } });
test.describe.configure({ retries: 0 });

const CALL_A = 'tct-call-a';
const CALL_B = 'tct-call-b';
const TASK_TEXT = 'TCT_TASK run both checks together';
const FINAL_TEXT = 'TCT_FINAL_DONE';
const RESULT_A = 'TCT_RESULT_A';
const RESULT_B = 'TCT_RESULT_B';
const BODY_SCRIPT = 'tct-body-2486.sh';
const STARTED_A = 'tct-started-a-2486';
const STARTED_B = 'tct-started-b-2486';
const RELEASE_A = 'tct-release-a-2486';
const RELEASE_B = 'tct-release-b-2486';

// Real bash body: writes its PID, then blocks until the test creates the
// release file. Two bodies inside at once = both started files exist while
// neither release file exists.
const BODY_SCRIPT_TEXT = [
  'tag="$1"; started="$2"; release="$3"',
  'echo "$$" > "$started.tmp"',
  'mv "$started.tmp" "$started"',
  'while [ ! -f "$release" ]; do sleep 0.02; done',
  'echo "TCT_RESULT_$tag"',
  '',
].join('\n');

const ours = (callId: string) => callId === CALL_A || callId === CALL_B;
const delay = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

// not-wire-format: fixture scenario controls and receipts for the scripted
// external model edge; never sent to a gateway API.
type ScriptedTogetherProvider = {
  url: string;
  stages: string[];
  failures: string[];
  close(): Promise<void>;
};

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

type ProviderRequest = {
  stream?: boolean;
  messages?: Array<{ role?: string; content?: unknown; tool_call_id?: string }>;
  tools?: Array<{ function?: { name?: string } }>;
};

/** The ONLY scripted boundary is the external model HTTP endpoint. */
async function startTogetherProvider(commands: { a: string; b: string }): Promise<ScriptedTogetherProvider> {
  const stages: string[] = [];
  const failures: string[] = [];
  let discovered = false;
  let callsSent = false;
  let finalSent = false;
  const server = http.createServer((request, response) => {
    const chunks: Buffer[] = [];
    request.on('data', (item: Buffer) => chunks.push(item));
    request.on('error', (error) => failures.push(`provider request: ${error.message}`));
    request.on('end', () => {
      if (request.method === 'GET' && request.url?.includes('/models')) {
        response.writeHead(200, { 'Content-Type': 'application/json' });
        response.end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model }] }));
        return;
      }
      if (request.method !== 'POST' || !request.url?.includes('/chat/completions')) {
        failures.push(`unexpected provider route: ${request.method} ${request.url}`);
        response.writeHead(404);
        response.end();
        return;
      }
      let body: ProviderRequest;
      try { body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as ProviderRequest; }
      catch (error) { failures.push(String(error)); response.writeHead(400); response.end(); return; }
      if (body.stream !== true) {
        response.writeHead(200, { 'Content-Type': 'application/json' });
        response.end(JSON.stringify({
          id: 'tct-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
        }));
        return;
      }
      const toolNames = new Set((body.tools ?? []).map((tool) => tool.function?.name ?? ''));
      if (!toolNames.has('bash')) {
        if (!discovered && toolNames.has('ToolSearch')) {
          discovered = true;
          stages.push('discover');
          sendToolCalls(response, [{ id: 'tct-discover', name: 'ToolSearch', args: { names: ['bash'] } }], '');
          return;
        }
        failures.push('PREREQUISITE: the gateway never offered the bash tool after ToolSearch');
        sendText(response, 'bash tool unavailable', 'stop');
        return;
      }
      const messages = body.messages ?? [];
      const toolResults = messages.filter((message) => message.role === 'tool')
        .map((message) => message.tool_call_id ?? '');
      if (toolResults.includes(CALL_A) && toolResults.includes(CALL_B)) {
        if (!finalSent) {
          finalSent = true;
          stages.push('final');
          sendText(response, FINAL_TEXT, 'stop');
          return;
        }
        failures.push('unexpected model request after the final answer');
        sendText(response, FINAL_TEXT, 'stop');
        return;
      }
      if (!callsSent) {
        callsSent = true;
        stages.push('two-calls');
        sendToolCalls(response, [
          { id: CALL_A, name: 'bash', args: { command: commands.a, timeout_seconds: 120, run_in_background: false } },
          { id: CALL_B, name: 'bash', args: { command: commands.b, timeout_seconds: 120, run_in_background: false } },
        ], 'Running both checks together.');
        return;
      }
      failures.push(`unexpected model request before both tool results arrived: tool_call_ids=${JSON.stringify(toolResults)}`);
      sendText(response, FINAL_TEXT, 'stop');
    });
  });
  const url = await new Promise<string>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') return reject(new Error('scripted provider has no port'));
      resolve(`http://127.0.0.1:${address.port}`);
    });
  });
  return {
    url, stages, failures,
    close: async () => {
      await new Promise<void>((resolve, reject) => {
        server.close((error) => error ? reject(error) : resolve());
        server.closeAllConnections();
      });
    },
  };
}

async function startTogetherGateway(providerUrl: string, logPath: string) {
  fs.mkdirSync(path.dirname(logPath), { recursive: true });
  const gateway = await GatewayProcess.start({
    apiBase: providerUrl, adminUsername: 'tct-parity',
    env: { OMNIPUS_LOG_FILE: logPath, OMNIPUS_LOG_LEVEL: 'debug' },
  });
  await gateway.kill9();
  gateway.assertStoppedForFixture();
  // not-wire-format: isolated product test-home config, not a gateway payload.
  const configPath = path.join(gateway.homeDir, 'config.json');
  const config = JSON.parse(fs.readFileSync(configPath, 'utf8')) as { sandbox?: { tool_policies?: Record<string, string> } };
  config.sandbox = { ...config.sandbox, tool_policies: { ...config.sandbox?.tool_policies, bash: 'allow' } };
  fs.writeFileSync(configPath, JSON.stringify(config), { mode: 0o600 });
  await gateway.restart();
  const agentResult = await gateway.apiFetch('POST', '/api/v1/agents', {
    type: 'Main', name: 'Together parity',
    soul: 'Run the requested harmless native commands and answer the user.',
    ...e2eAgentModelFields('mock'),
    tool_policy_changes: { set: { bash: 'allow' } },
    max_tool_iterations: 8,
  } satisfies AgentCreateRequestMain);
  expect(agentResult.ok, agentResult.raw).toBe(true);
  const agent = Agent.parse(agentResult.body);
  await assertNativeBashPolicy(gateway, agent.id, 'allow', 'allow');
  const workspaceResult = await gateway.apiFetch('POST', '/api/v1/workspaces', {
    name: 'Together parity', core_team: [agent.id],
  } satisfies WorkspaceCreateRequest);
  expect(workspaceResult.ok, workspaceResult.raw).toBe(true);
  const workspace = Workspace.parse(workspaceResult.body);
  const sessionResult = await gateway.apiFetch('POST', '/api/v1/sessions', {
    type: 'chat', agent_id: agent.id, workspace_id: workspace.id,
  } satisfies SessionCreateRequest);
  expect(sessionResult.ok, sessionResult.raw).toBe(true);
  const session = Session.parse(sessionResult.body);
  const workDir = path.join(gateway.homeDir, 'workspaces', workspace.id, 'work');
  return { gateway, sessionId: session.id, workDir };
}

type Readiness = ReturnType<typeof observeAddressedAttachReadiness>;

async function openAttached(page: Page, readiness: Readiness, gateway: GatewayProcess, sessionId: string, reload = false) {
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

function startFrames(frames: WsFrame[], after = 0) {
  return frames.slice(after).filter((frame): frame is Extract<WsFrame, { type: 'tool_call_start' }> => frame.type === 'tool_call_start');
}

function resultFrames(frames: WsFrame[], after = 0) {
  return frames.slice(after).filter((frame): frame is Extract<WsFrame, { type: 'tool_call_result' }> => frame.type === 'tool_call_result');
}

type RowSnapshot = {
  tool: string;
  status: string;
  command: string;
  result: string;
  runningLabel: boolean;
};

async function snapshotRows(page: Page): Promise<RowSnapshot[]> {
  return page.locator('[data-testid="bash-output-toggle"][data-tool="bash"]').evaluateAll((toggles) => toggles.map((toggle) => {
    const wrapper = toggle.parentElement?.parentElement;
    const rawText = wrapper?.querySelector('[data-testid="tool-call-raw"] pre')?.textContent ?? '';
    const raw = JSON.parse(rawText) as { tool?: string; status?: string; params?: { command?: string }; result?: unknown };
    return {
      tool: raw.tool ?? '',
      status: raw.status ?? '',
      command: raw.params?.command ?? '',
      result: JSON.stringify(raw.result ?? null),
      runningLabel: (toggle.textContent ?? '').includes('Running...'),
    };
  }));
}

type ExpectedRows = {
  statuses: [string, string];
  running: [boolean, boolean];
  resultMarkers: [string | null, string | null];
};

// Assert the whole visible call state: two bash rows in reply order A then B,
// each with its own command and state, the running row's label, and the
// owning assistant reply. Polled because frames can land just before the DOM.
async function expectTwoBashRows(page: Page, stage: string, expected: ExpectedRows) {
  await expect.poll(async () => {
    const rows = await snapshotRows(page);
    return rows.map((row) => {
      const isA = row.command.includes('TCT_CALL_A');
      const isB = row.command.includes('TCT_CALL_B');
      const tag = isA ? 'A' : isB ? 'B' : '?';
      const marker = isA ? expected.resultMarkers[0] : isB ? expected.resultMarkers[1] : null;
      return {
        tool: row.tool, status: row.status, tag,
        runningLabel: row.runningLabel,
        ...(marker ? { resultHas: row.result.includes(marker) } : {}),
      };
    });
  }, { message: `${stage}: two bash tool rows in reply order A then B with the expected states`, timeout: 15_000 }).toEqual([
    { tool: 'bash', status: expected.statuses[0], tag: 'A', runningLabel: expected.running[0],
      ...(expected.resultMarkers[0] ? { resultHas: true } : {}) },
    { tool: 'bash', status: expected.statuses[1], tag: 'B', runningLabel: expected.running[1],
      ...(expected.resultMarkers[1] ? { resultHas: true } : {}) },
  ]);
  const owners = page.locator('[data-testid="assistant-message"]')
    .filter({ has: page.locator('[data-testid="bash-output-toggle"][data-tool="bash"]') });
  await expect(owners, `${stage}: one reply owns both calls`).toHaveCount(1);
  await expect(owners.first(), `${stage}: the owning reply carries a message id`).toHaveAttribute('data-message-id', /.+/);
  await expect(owners.first().locator('[data-testid="bash-output-toggle"][data-tool="bash"]'),
    `${stage}: both calls sit under the same owning reply`).toHaveCount(2);
  await expect(page.locator('[data-testid="bash-output-toggle"][data-tool="bash"]'),
    `${stage}: exactly two bash rows in the whole thread`).toHaveCount(2);
}

async function historyRowIds(page: Page): Promise<string[]> {
  const ids = await page.locator('[data-history-tool-row]').evaluateAll((elements) =>
    elements.map((element) => element.getAttribute('data-history-tool-row') ?? ''));
  return ids.filter(ours);
}

async function waitForBothFiles(first: string, second: string, timeoutMs: number) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (fs.existsSync(first) && fs.existsSync(second)) return true;
    await delay(25);
  }
  return fs.existsSync(first) && fs.existsSync(second);
}

test('shows the same running calls in two tabs and after reload', async ({ page, context }, testInfo) => {
  test.setTimeout(240_000);
  let provider: ScriptedTogetherProvider | undefined;
  let gateway: GatewayProcess | undefined;
  let tabB: Page | undefined;
  const startedA = { file: '', release: '' };
  const startedB = { file: '', release: '' };
  const openGates = () => {
    for (const file of [startedA.release, startedB.release]) {
      if (file && !fs.existsSync(file)) fs.writeFileSync(file, 'open\n');
    }
  };
  try {
    const scripted = await startTogetherProvider({
      a: `TCT_CALL_A=1 sh ${BODY_SCRIPT} A ${STARTED_A} ${RELEASE_A}`,
      b: `TCT_CALL_B=1 sh ${BODY_SCRIPT} B ${STARTED_B} ${RELEASE_B}`,
    });
    provider = scripted;
    const setup = await startTogetherGateway(scripted.url, testInfo.outputPath('tct-gateway.jsonl'));
    gateway = setup.gateway;
    const { sessionId, workDir } = setup;
    startedA.file = path.join(workDir, STARTED_A);
    startedA.release = path.join(workDir, RELEASE_A);
    startedB.file = path.join(workDir, STARTED_B);
    startedB.release = path.join(workDir, RELEASE_B);
    fs.mkdirSync(workDir, { recursive: true });
    fs.writeFileSync(path.join(workDir, BODY_SCRIPT), BODY_SCRIPT_TEXT, { mode: 0o600 });

    const trafficA = observeTraffic(page);
    const readinessA = observeAddressedAttachReadiness(page);
    await page.context().clearCookies();
    await page.context().addCookies((await gateway.browserStorageState()).cookies);
    await openAttached(page, readinessA, gateway, sessionId);
    await chooseLevel(page, gateway, 'Debug');
    await expect(page.locator(`[data-active-session-id="${sessionId}"]`)).toBeVisible();
    await expect(chatInput(page)).toBeEnabled();
    await waitForConnected(page);
    await chatInput(page).fill(TASK_TEXT);
    await chatInput(page).press('Enter');
    await expect.poll(() => trafficA.sends.filter((frame) => frame.session_id === sessionId && frame.content === TASK_TEXT).length,
      { message: 'PREREQUISITE: one real outbound input' }).toBe(1);

    // Overlap proof: both real bash bodies are inside before either gate opens.
    const bothStarted = await waitForBothFiles(startedA.file, startedB.file, 20_000);
    if (!bothStarted) {
      openGates();
      throw new Error(`expected calls ${CALL_A} and ${CALL_B} from one model answer to run together with both bodies open at once (spec B12/R1): got started=[${[
        fs.existsSync(startedA.file) ? CALL_A : '', fs.existsSync(startedB.file) ? CALL_B : '',
      ].filter(Boolean).join(', ')}] — a serial loop ran one call at a time`);
    }
    expect(fs.existsSync(startedA.release), 'no release file existed before both bodies met').toBe(false);
    expect(fs.existsSync(startedB.release), 'no release file existed before both bodies met').toBe(false);
    await expect.poll(() => startFrames(trafficA.frames).filter((frame) => ours(frame.call_id)).map((frame) => frame.call_id),
      { message: 'PREREQUISITE: both starts reach the live tab in reply order', timeout: 15_000 }).toEqual([CALL_A, CALL_B]);
    await expectTwoBashRows(page, 'live tab with both bodies inside', {
      statuses: ['running', 'running'], running: [true, true], resultMarkers: [null, null],
    });
    expect(scripted.failures, 'scripted model edge before any release').toEqual([]);

    // End B first while A is still inside.
    fs.writeFileSync(startedB.release, 'open\n');
    await expect.poll(() => resultFrames(trafficA.frames).filter((frame) => frame.call_id === CALL_B).length,
      { message: 'PREREQUISITE: call B result reaches the live tab' }).toBe(1);
    const liveB = resultFrames(trafficA.frames).find((frame) => frame.call_id === CALL_B)!;
    expect(liveB).toMatchObject({ type: 'tool_call_result', session_id: sessionId, tool: 'bash', call_id: CALL_B, status: 'success' });
    expect(JSON.stringify(liveB.result)).toContain(RESULT_B);
    expect(resultFrames(trafficA.frames).filter((frame) => frame.call_id === CALL_A), 'the still-running call has no result yet').toHaveLength(0);
    await expectTwoBashRows(page, 'live tab after B ended while A still runs', {
      statuses: ['running', 'success'], running: [true, false], resultMarkers: [null, RESULT_B],
    });

    // Reload the live tab between the two ends.
    await trafficA.historyIdle();
    const reloadMark = trafficA.frames.length;
    await openAttached(page, readinessA, gateway, sessionId, true);
    await expectTwoBashRows(page, 'first tab reloaded between ends', {
      statuses: ['running', 'success'], running: [true, false], resultMarkers: [null, RESULT_B],
    });
    expect(startFrames(trafficA.frames, reloadMark).filter((frame) => ours(frame.call_id)).map((frame) => frame.call_id),
      'reload between ends replays the same call ids in reply order').toEqual([CALL_A, CALL_B]);
    expect(resultFrames(trafficA.frames, reloadMark).filter((frame) => ours(frame.call_id))
      .map((frame) => ({ id: frame.call_id, status: frame.status })),
      'reload between ends shows only B ended, once, and never revives it').toEqual([{ id: CALL_B, status: 'success' }]);

    // Attach a second tab between the two ends.
    const second = await context.newPage();
    tabB = second;
    const trafficB = observeTraffic(second);
    const readinessB = observeAddressedAttachReadiness(second);
    await openAttached(second, readinessB, gateway, sessionId);
    await expectTwoBashRows(second, 'second tab attached between ends', {
      statuses: ['running', 'success'], running: [true, false], resultMarkers: [null, RESULT_B],
    });
    expect(startFrames(trafficB.frames).filter((frame) => ours(frame.call_id)).map((frame) => frame.call_id),
      'second tab between ends shows the same call ids in reply order').toEqual([CALL_A, CALL_B]);
    expect(resultFrames(trafficB.frames).filter((frame) => ours(frame.call_id))
      .map((frame) => ({ id: frame.call_id, status: frame.status })),
      'second tab between ends shows only B ended, once, and never revives it').toEqual([{ id: CALL_B, status: 'success' }]);

    // Release A: both tabs get the live result once and converge.
    fs.writeFileSync(startedA.release, 'open\n');
    await expect.poll(() => resultFrames(trafficA.frames).filter((frame) => frame.call_id === CALL_A).length,
      { message: 'PREREQUISITE: call A result reaches the reloaded first tab' }).toBe(1);
    await expect.poll(() => resultFrames(trafficB.frames).filter((frame) => frame.call_id === CALL_A).length,
      { message: 'PREREQUISITE: call A result reaches the second tab' }).toBe(1);
    const liveA = resultFrames(trafficA.frames).find((frame) => frame.call_id === CALL_A)!;
    expect(liveA).toMatchObject({ type: 'tool_call_result', session_id: sessionId, tool: 'bash', call_id: CALL_A, status: 'success' });
    expect(JSON.stringify(liveA.result)).toContain(RESULT_A);
    expect(resultFrames(trafficA.frames, reloadMark).filter((frame) => ours(frame.call_id)).map((frame) => frame.call_id),
      'reloaded first tab receives B once from replay then A once live, never a duplicate B').toEqual([CALL_B, CALL_A]);
    expect(resultFrames(trafficB.frames).filter((frame) => ours(frame.call_id)).map((frame) => frame.call_id),
      'second tab receives B once from replay then A once live, never a duplicate B').toEqual([CALL_B, CALL_A]);
    await expect.poll(() => scripted.stages.filter((stage) => stage !== 'discover'),
      { message: 'one two-call answer followed by one final answer' }).toEqual(['two-calls', 'final']);

    for (const [label, tab] of [['first tab', page], ['second tab', second]] as const) {
      await expect(tab.getByText(FINAL_TEXT).first(), `${label}: final answer visible`).toBeVisible({ timeout: 30_000 });
      await expect(tab.getByTestId('streaming-message-anchor'), `${label}: turn finished, live anchor gone`).toHaveCount(0, { timeout: 30_000 });
      await expectTwoBashRows(tab, `${label} after the final answer`, {
        statuses: ['success', 'success'], running: [false, false], resultMarkers: [RESULT_A, RESULT_B],
      });
      await expect.poll(() => historyRowIds(tab),
        { message: `${label}: settled reply carries the same two call ids in reply order` }).toEqual([CALL_A, CALL_B]);
    }

    const historyResult = await gateway.apiFetch('GET', `/api/v1/sessions/${sessionId}/messages?limit=100`);
    expect(historyResult.ok, historyResult.raw).toBe(true);
    const history = SessionHistoryResponse.parse(historyResult.body);
    const savedCalls = history.entries.flatMap((entry) => entry.tool_calls ?? []).filter((call) => ours(call.id));
    expect(savedCalls.map((call) => ({ id: call.id, tool: call.tool, status: call.status })),
      'saved chat history has each call once in reply order with success').toEqual([
      { id: CALL_A, tool: 'bash', status: 'success' },
      { id: CALL_B, tool: 'bash', status: 'success' },
    ]);
    expect(scripted.failures, 'scripted model edge saw only the expected requests').toEqual([]);
    expect(trafficA.failures, 'first tab frames match the generated contract').toEqual([]);
    expect(trafficB.failures, 'second tab frames match the generated contract').toEqual([]);
    expect(trafficA.sends.filter((frame) => frame.content === TASK_TEXT), 'exactly one input sent').toHaveLength(1);
    expect(trafficB.sends, 'second tab sends no input').toHaveLength(0);
  } finally {
    openGates();
    for (const file of [startedA.file, startedB.file]) {
      if (!file || !fs.existsSync(file)) continue;
      const pid = Number(fs.readFileSync(file, 'utf8').trim());
      if (!Number.isInteger(pid) || pid <= 0) continue;
      try { process.kill(pid, 'SIGKILL'); }
      catch (error) {
        if (!['ESRCH', 'ENOENT'].includes((error as NodeJS.ErrnoException).code ?? '')) throw error;
      }
    }
    if (tabB && !tabB.isClosed()) await tabB.close();
    if (gateway) await gateway.stop();
    if (provider) await provider.close();
  }
});

test('shows a live result before disk confirmation', async () => {
  throw new Error('BLOCKED: disk confirmation hold for the live chat not implemented — required by spec B13 (S2.4/R6, saving boundary, second landing with #2487); the #2486 build adds no hook or stub');
});
