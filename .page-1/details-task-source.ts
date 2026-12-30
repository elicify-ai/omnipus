import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { expect, test } from '@playwright/test';
import { Agent, NotificationList, Task, TaskRun, Workspace } from '../../src/lib/api/generated/schemas';
import type { AgentCreateRequestMain, AgentUpdateRequest, TaskCreateRequest } from '../../src/lib/api/generated/openapi-types';
import { observeTraffic } from './fixtures/chat-history-paging/harness';
import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
import { E2E_FALLBACK } from './fixtures/e2e-model';
import { GatewayProcess } from './fixtures/gateway-process';
import { openSidebar, waitForConnected } from './fixtures/selectors';

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 1000 } });
test.setTimeout(120_000);

// Only the model HTTP edge is stubbed. Only fixture tasks in this private
// gateway are touched. S-23 is verified by the real notification, approval,
// tool effect and Judge's deterministic behavior criteria.
test('row 18: a scheduled task waits for Yes in its notification chat, then ends Done', async ({ page }) => {
  const model = await startTaskApprovalModel();
  let gateway: GatewayProcess | undefined;
  try {
    const gw = await GatewayProcess.start({ apiBase: model.url, adminUsername: 'task-approval-test-person' });
    gateway = gw;
    const agentName = 'Calendar approval worker';
    const agentRes = await gw.apiFetch('POST', '/api/v1/agents', {
      type: 'Main', name: agentName, soul: 'Perform the scheduled task as given.',
      ...e2eAgentModelFields('mock'), max_tool_iterations: 10,
    } satisfies AgentCreateRequestMain);
    expect(agentRes.status, agentRes.raw).toBe(201);
    const agent = Agent.parse(agentRes.body);
    const grant = await gw.apiFetch('PUT', `/api/v1/agents/${agent.id}`, {
      revision: agent.revision, tool_policy_changes: { set: { delete_task: 'ask', get_task: 'allow', goal_claim: 'allow' } },
    } satisfies AgentUpdateRequest);
    expect(grant.status, grant.raw).toBe(200);
    const wsRes = await gw.apiFetch('POST', '/api/v1/workspaces', { name: 'Scheduled approval fixture', core_team: [agent.id] });
    expect(wsRes.status, wsRes.raw).toBe(201);
    const workspace = Workspace.parse(wsRes.body);

    await gw.kill9(); gw.assertStoppedForFixture();
    const filename = path.join(gw.homeDir, 'config.json');
    const cfg = JSON.parse(fs.readFileSync(filename, 'utf8')) as {
      sandbox?: { auto_approve?: boolean; tool_policies?: Record<string, string> };
    };
    cfg.sandbox = { ...cfg.sandbox, auto_approve: true,
      tool_policies: { ...cfg.sandbox?.tool_policies, delete_task: 'ask', get_task: 'allow', goal_claim: 'allow' } };
    fs.writeFileSync(filename, JSON.stringify(cfg), { mode: 0o600 });
    await gw.restart();
    const auth = await gw.browserStorageState();
    await page.context().addCookies(auth.cookies);
    const traffic = observeTraffic(page);
    const messages: Array<{type: string; text: string}> = [];
    page.on('console', m => messages.push({type: m.type(), text: m.text()}));
    page.on('pageerror', e => messages.push({type: 'pageerror', text: e.message}));
    await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/board`);
    await page.getByRole('complementary', { name: 'Tasks' }).waitFor();
    const state = await page.evaluate(async () => {
      const response = await fetch('/api/v1/state');
      const body = await response.json();
      return { status: response.status, signedIn: body.identity?.signed_in };
    });
    console.log('TASK-AT-MENU', JSON.stringify({state, showSidebar: await page.getByRole('button', {name:'Show sidebar'}).count(),
      userMenu: await page.getByRole('button', {name:'Open user menu'}).count(), dialogs: await page.getByRole('dialog').count(),
      hash: await page.evaluate(() => location.hash), messages}));
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-board-before.png`});
    await openSidebar(page);
    await page.getByRole('button', { name: 'Open user menu' }).click();
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-menu-open.png`});
    await page.getByRole('menuitem', { name: 'Notifications' }).click();
    const centre = page.getByRole('dialog', { name: 'Notifications' });
    await expect(centre).toBeVisible();

    const criterion = (text: string, tool: string): NonNullable<TaskCreateRequest['criteria']>[number] => ({
      kind: 'behavior', text, author: { kind: 'user', id: 'task-approval-test-person' },
      status: 'pending', behavior: { tool, min_count: 1, max_count: 1, scope: 'task_session' },
    });
    const base = { workspace_id: workspace.id, agent_id: agent.id, action: 'llm', surface: 'user',
      run_isolated: false, priority: 3, // Explicit contract defaults required by the generated request type.
      criteria: [criterion('Remove the assigned fixture task', 'delete_task')],
      dod: [criterion('Read the scheduled task after the removal', 'get_task')],
    } satisfies Omit<TaskCreateRequest, 'title'>;
    const fixtureRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Disposable assigned fixture',
      trigger: { type: 'manual', config: {} } } satisfies TaskCreateRequest);
    expect(fixtureRes.status, fixtureRes.raw).toBe(201);
    const victim = Task.parse(fixtureRes.body);
    // Real one-time Calendar fire; no call to the Run Now endpoint.
    const scheduledRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Scheduled approval task',
      prompt: 'Delete the disposable assigned fixture, then read this scheduled task and claim completion.',
      trigger: { type: 'once', config: { at_ms: Date.now() + 10_000 } } } satisfies TaskCreateRequest);
    expect(scheduledRes.status, scheduledRes.raw).toBe(201);
    const scheduled = Task.parse(scheduledRes.body);
    model.setTargets(victim.id, scheduled.id);

    const noteTitle = `${agentName} is waiting for your approval`;
    // A new centre row includes its screen-reader-only unread prefix.
    const note = centre.getByText(`Unread: ${noteTitle}`, { exact: true });
    await expect(note, 'the real scheduled task asks a person instead of refusing immediately').toBeVisible({ timeout: 40_000 });
    await expect(note).toHaveCount(1);
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-notification.png`});
    const notesRes = await gw.apiFetch('GET', '/api/v1/notifications');
    expect(notesRes.status, notesRes.raw).toBe(200);
    const rows = NotificationList.parse(notesRes.body).items.filter((n) => n.type === 'approval_requested');
    expect(rows).toHaveLength(1);
    expect(rows[0].target.screen).toBe('chat');
    const getTask = async (id: string) => gw.apiFetch('GET', `/api/v1/tasks/${id}`);
    expect(Task.parse((await getTask(scheduled.id)).body).status).toBe('in_progress');
    expect((await getTask(victim.id)).status).toBe(200);
    const runsRes = await gw.apiFetch('GET', `/api/v1/tasks/${scheduled.id}/runs`);
    expect(runsRes.status, runsRes.raw).toBe(200);
    const runs = TaskRun.array().parse(runsRes.body);
    expect(runs).toHaveLength(1);
    const [run] = runs;
    expect(run.kind).toBe('scheduled');
    expect(run.status).toBe('in_progress');
    expect(rows[0].target.session_id).toBe(run.session_id);
    await note.click();
    await page.waitForURL(new RegExp(`/sessions/${run.session_id}(?:[?#]|$)`));
    const card = page.getByRole('region', { name: 'Tool Approval Required', exact: true });
    await expect(card).toBeVisible();
    const snapshot = () => [...traffic.frames].reverse().find((f) => f.type === 'session_state' &&
      f.pending_approvals.some((p) => p.session_id === run.session_id && p.tool_call_id === 'row18-delete'));
    await expect.poll(() => snapshot()?.type).toBe('session_state');
    const pending = snapshot();
    if (!pending || pending.type !== 'session_state') throw new Error('task card missing from the attached session state');
    const [approval] = pending.pending_approvals;
    expect(pending.pending_approvals).toHaveLength(1);
    expect(approval).not.toHaveProperty('expires_in_ms');
    const frameCount = traffic.frames.length;
    await page.reload();
    await waitForConnected(page);
    await expect.poll(() => traffic.frames.slice(frameCount).some((f) => f.type === 'session_state' &&
      f.pending_approvals.some((a) => a.approval_id === approval.approval_id && !Object.prototype.hasOwnProperty.call(a, 'expires_in_ms')))).toBe(true);
    await expect(card).toBeVisible();
    await expect(card.getByRole('progressbar')).toHaveCount(0);
    await expect(card.getByText('Expires in', { exact: true })).toHaveCount(0);
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-approval-card.png`});
    await card.getByRole('button', { name: 'Approve Once', exact: true }).click();
    await expect(card).toHaveCount(0);
    await expect.poll(async () => (await getTask(victim.id)).status).toBe(404);
    try {
      await expect.poll(async () => Task.parse((await getTask(scheduled.id)).body).status).toBe('done');
    } catch (error) {
      const entries = TaskRun.array().parse((await gw.apiFetch('GET', `/api/v1/tasks/${scheduled.id}/runs`)).body);
      console.log('TASK-RESULT', JSON.stringify({runs: entries.map(({status,result}) => ({status,result})), calls: model.calls, failures: model.failures, messages}));
      await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-after-answer.png`});
      throw error;
    }
    expect(model.failures).toEqual([]);
    expect(model.calls).toEqual(['delete_task', 'get_task', 'goal_claim']);
    expect(traffic.failures).toEqual([]);
    console.log('TASK-AT-END', JSON.stringify({messages, modelCalls: model.calls}));
    await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-approved.png`});
  } finally {
    try { if (gateway) await gateway.stop(); }
    finally { await model.close(); }
  }
});

function streamChunk(delta: Record<string, unknown>, finish: string | null) {
  return 'data: ' + JSON.stringify({ id: 'row18-model', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
    created: Math.floor(Date.now() / 1000), choices: [{ index: 0, delta, finish_reason: finish }] }) + '\n\n';
}

async function startTaskApprovalModel() {
  let targets: { victim: string; scheduled: string } | undefined;
  const failures: string[] = [];
  const calls: string[] = [];
  const searched = new Set<string>();
  const reported = new Set<string>();
  const server = http.createServer((req, res) => {
    if (req.method === 'GET' && req.url?.includes('/models')) {
      res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] }));
      return;
    }
    if (req.method !== 'POST' || !req.url?.includes('/chat/completions')) {
      failures.push(`unexpected model route: ${req.method} ${req.url}`);
      res.writeHead(404).end();
      return;
    }
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('error', (err) => failures.push(`provider input: ${err.message}`));
    req.on('end', () => {
      let body: Record<string, unknown>;
      try { body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>; }
      catch { failures.push('invalid model JSON'); res.writeHead(400).end(); return; }
      if (body.stream !== true) {
        res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ id: 'row18-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
          choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
          usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }));
        return;
      }
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      const end = (delta: Record<string, unknown>, reason: string) => res.end(streamChunk(delta, null) + streamChunk({}, reason) + 'data: [DONE]\n\n');
      if (!targets) { failures.push('task ids not configured'); end({}, 'stop'); return; }
      const steps = [
        { id: 'row18-delete', name: 'delete_task', args: { task_id: targets.victim } },
        { id: 'row18-read', name: 'get_task', args: { task_id: targets.scheduled, fields: ['id'] } },
        { id: 'row18-claim', name: 'goal_claim', args: { status: 'met', evidence: 'The assigned fixture task was removed and the scheduled task was read.' } },
      ];
      const msgs = body.messages as Array<{role?: string; tool_call_id?: string; content?: unknown}>;
      if (Array.isArray(msgs)) {
        const lastTool = msgs.filter(m => m.role === 'tool' && m.tool_call_id?.startsWith('row18-')).at(-1);
        if (lastTool && !reported.has(lastTool.tool_call_id!)) {
          reported.add(lastTool.tool_call_id!);
          console.log('TASK-TOOL-RESULT', JSON.stringify(lastTool));
        }
      }
      const step = steps[calls.length];
      if (!step) { end({ content: 'Scheduled fixture work complete.' }, 'stop'); return; }
      const names = new Set((Array.isArray(body.tools) ? body.tools : []).map((entry) => (entry as { function?: { name?: string } }).function?.name));
      const call = (id: string, name: string, args: unknown) => end({ tool_calls: [{ index: 0, id, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }, 'tool_calls');
      if (!names.has(step.name)) {
        if (searched.has(step.name) || !names.has('ToolSearch')) { failures.push(`${step.name} is not available in the real turn`); end({}, 'stop'); return; }
        searched.add(step.name);
        call(`${step.id}-discover`, 'ToolSearch', { names: [step.name] });
        return;
      }
      calls.push(step.name);
      call(step.id, step.name, step.args);
    });
  });
  const url = await new Promise<string>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      if (!address || typeof address === 'string') { reject(new Error('no private model port')); return; }
      resolve(`http://127.0.0.1:${address.port}`);
    });
  });
  return { url, failures, calls, setTargets: (victim: string, scheduled: string) => { targets = { victim, scheduled }; },
    close: () => new Promise<void>((resolve, reject) => { server.close((err) => err ? reject(err) : resolve()); server.closeAllConnections(); }) };
}
