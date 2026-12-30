# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: task-scheduled-approval-2305.spec.ts >> row 18: a scheduled task waits for Yes in its notification chat, then ends Done
- Location: tests/e2e/task-scheduled-approval-2305.spec.ts:19:1

# Error details

```
Error: the real scheduled task asks a person instead of refusing immediately

expect(locator).toBeVisible() failed

Locator: getByRole('dialog', { name: 'Notifications' }).getByText('Calendar approval worker is waiting for your approval', { exact: true })
Expected: visible
Timeout: 40000ms
Error: element(s) not found

Call log:
  - the real scheduled task asks a person instead of refusing immediately with timeout 40000ms
  - waiting for getByRole('dialog', { name: 'Notifications' }).getByText('Calendar approval worker is waiting for your approval', { exact: true })

```

```yaml
- main:
  - status
  - status
  - status
- alert:
  - paragraph: Calendar approval worker is waiting for your approval
  - paragraph: delete_task in Scheduled approval task
  - button "Review"
  - button "Dismiss"
- dialog "Notifications":
  - heading "Notifications" [level=2]
  - group "Filter notifications":
    - button "All" [pressed]: "1"
    - button "Needs you": "1"
    - button "Tasks & plans": "0"
    - button "System-wide": "0"
  - button "Mark all read"
  - button "Clear all"
  - status: "New notification: Calendar approval worker is waiting for your approval"
  - list:
    - listitem:
      - 'button "Unread: Calendar approval worker is waiting for your approval just now delete_task in Scheduled approval task"'
      - 'button "Delete notification: Calendar approval worker is waiting for your approval"'
  - button "Close"
  - status
  - status
  - status
  - status
  - status
  - status
  - status
  - status
- status
- status
- status
- status
- status
```

# Test source

```ts
  1   | import fs from 'node:fs';
  2   | import http from 'node:http';
  3   | import path from 'node:path';
  4   | import { expect, test } from '@playwright/test';
  5   | import { Agent, NotificationList, Task, TaskRun, Workspace } from '../../src/lib/api/generated/schemas';
  6   | import type { AgentCreateRequestMain, AgentUpdateRequest, TaskCreateRequest } from '../../src/lib/api/generated/openapi-types';
  7   | import { observeTraffic } from './fixtures/chat-history-paging/harness';
  8   | import { e2eAgentModelFields } from './fixtures/e2e-agent-model';
  9   | import { E2E_FALLBACK } from './fixtures/e2e-model';
  10  | import { GatewayProcess } from './fixtures/gateway-process';
  11  | import { openSidebar, waitForConnected } from './fixtures/selectors';
  12  | 
  13  | test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 1000 } });
  14  | test.setTimeout(120_000);
  15  | 
  16  | // Only the model HTTP edge is stubbed. Only fixture tasks in this private
  17  | // gateway are touched. S-23 is verified by the real notification, approval,
  18  | // tool effect and Judge's deterministic behavior criteria.
  19  | test('row 18: a scheduled task waits for Yes in its notification chat, then ends Done', async ({ page }) => {
  20  |   const model = await startTaskApprovalModel();
  21  |   let gateway: GatewayProcess | undefined;
  22  |   try {
  23  |     const gw = await GatewayProcess.start({ apiBase: model.url, adminUsername: 'task-approval-test-person' });
  24  |     gateway = gw;
  25  |     const agentName = 'Calendar approval worker';
  26  |     const agentRes = await gw.apiFetch('POST', '/api/v1/agents', {
  27  |       type: 'Main', name: agentName, soul: 'Perform the scheduled task as given.',
  28  |       ...e2eAgentModelFields('mock'), max_tool_iterations: 10,
  29  |     } satisfies AgentCreateRequestMain);
  30  |     expect(agentRes.status, agentRes.raw).toBe(201);
  31  |     const agent = Agent.parse(agentRes.body);
  32  |     const grant = await gw.apiFetch('PUT', `/api/v1/agents/${agent.id}`, {
  33  |       revision: agent.revision, tool_policy_changes: { set: { delete_task: 'ask', get_task: 'allow', goal_claim: 'allow' } },
  34  |     } satisfies AgentUpdateRequest);
  35  |     expect(grant.status, grant.raw).toBe(200);
  36  |     const wsRes = await gw.apiFetch('POST', '/api/v1/workspaces', { name: 'Scheduled approval fixture', core_team: [agent.id] });
  37  |     expect(wsRes.status, wsRes.raw).toBe(201);
  38  |     const workspace = Workspace.parse(wsRes.body);
  39  | 
  40  |     await gw.kill9(); gw.assertStoppedForFixture();
  41  |     const filename = path.join(gw.homeDir, 'config.json');
  42  |     const cfg = JSON.parse(fs.readFileSync(filename, 'utf8')) as {
  43  |       sandbox?: { auto_approve?: boolean; tool_policies?: Record<string, string> };
  44  |     };
  45  |     cfg.sandbox = { ...cfg.sandbox, auto_approve: true,
  46  |       tool_policies: { ...cfg.sandbox?.tool_policies, delete_task: 'ask', get_task: 'allow', goal_claim: 'allow' } };
  47  |     fs.writeFileSync(filename, JSON.stringify(cfg), { mode: 0o600 });
  48  |     await gw.restart();
  49  |     const auth = await gw.browserStorageState();
  50  |     await page.context().addCookies(auth.cookies);
  51  |     const traffic = observeTraffic(page);
  52  |     await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/board`);
  53  |     await openSidebar(page);
  54  |     await page.getByRole('button', { name: 'Open user menu' }).click();
  55  |     await page.getByRole('menuitem', { name: 'Notifications' }).click();
  56  |     const centre = page.getByRole('dialog', { name: 'Notifications' });
  57  |     await expect(centre).toBeVisible();
  58  | 
  59  |     const criterion = (text: string, tool: string): NonNullable<TaskCreateRequest['criteria']>[number] => ({
  60  |       kind: 'behavior', text, author: { kind: 'user', id: 'task-approval-test-person' },
  61  |       status: 'pending', behavior: { tool, min_count: 1, max_count: 1, scope: 'task_session' },
  62  |     });
  63  |     const base = { workspace_id: workspace.id, agent_id: agent.id, action: 'llm', surface: 'user',
  64  |       run_isolated: false, priority: 3, // Explicit contract defaults required by the generated request type.
  65  |       criteria: [criterion('Remove the assigned fixture task', 'delete_task')],
  66  |       dod: [criterion('Read the scheduled task after the removal', 'get_task')],
  67  |     } satisfies Omit<TaskCreateRequest, 'title'>;
  68  |     const fixtureRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Disposable assigned fixture',
  69  |       trigger: { type: 'manual', config: {} } } satisfies TaskCreateRequest);
  70  |     expect(fixtureRes.status, fixtureRes.raw).toBe(201);
  71  |     const victim = Task.parse(fixtureRes.body);
  72  |     // Real one-time Calendar fire; no call to the Run Now endpoint.
  73  |     const scheduledRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Scheduled approval task',
  74  |       prompt: 'Delete the disposable assigned fixture, then read this scheduled task and claim completion.',
  75  |       trigger: { type: 'once', config: { at_ms: Date.now() + 10_000 } } } satisfies TaskCreateRequest);
  76  |     expect(scheduledRes.status, scheduledRes.raw).toBe(201);
  77  |     const scheduled = Task.parse(scheduledRes.body);
  78  |     model.setTargets(victim.id, scheduled.id);
  79  | 
  80  |     const noteTitle = `${agentName} is waiting for your approval`;
  81  |     const note = centre.getByText(noteTitle, { exact: true });
> 82  |     await expect(note, 'the real scheduled task asks a person instead of refusing immediately').toBeVisible({ timeout: 40_000 });
      |                                                                                                 ^ Error: the real scheduled task asks a person instead of refusing immediately
  83  |     await expect(note).toHaveCount(1);
  84  |     const notesRes = await gw.apiFetch('GET', '/api/v1/notifications');
  85  |     expect(notesRes.status, notesRes.raw).toBe(200);
  86  |     const rows = NotificationList.parse(notesRes.body).items.filter((n) => n.type === 'approval_requested');
  87  |     expect(rows).toHaveLength(1);
  88  |     expect(rows[0].target.screen).toBe('chat');
  89  |     const getTask = async (id: string) => gw.apiFetch('GET', `/api/v1/tasks/${id}`);
  90  |     expect(Task.parse((await getTask(scheduled.id)).body).status).toBe('in_progress');
  91  |     expect((await getTask(victim.id)).status).toBe(200);
  92  |     const runsRes = await gw.apiFetch('GET', `/api/v1/tasks/${scheduled.id}/runs`);
  93  |     expect(runsRes.status, runsRes.raw).toBe(200);
  94  |     const runs = TaskRun.array().parse(runsRes.body);
  95  |     expect(runs).toHaveLength(1);
  96  |     const [run] = runs;
  97  |     expect(run.kind).toBe('scheduled');
  98  |     expect(run.status).toBe('in_progress');
  99  |     expect(rows[0].target.session_id).toBe(run.session_id);
  100 |     await note.click();
  101 |     await page.waitForURL(new RegExp(`/sessions/${run.session_id}(?:[?#]|$)`));
  102 |     const card = page.getByRole('region', { name: 'Tool Approval Required', exact: true });
  103 |     await expect(card).toBeVisible();
  104 |     const snapshot = () => [...traffic.frames].reverse().find((f) => f.type === 'session_state' &&
  105 |       f.pending_approvals.some((p) => p.session_id === run.session_id && p.tool_call_id === 'row18-delete'));
  106 |     await expect.poll(() => snapshot()?.type).toBe('session_state');
  107 |     const pending = snapshot();
  108 |     if (!pending || pending.type !== 'session_state') throw new Error('task card missing from the attached session state');
  109 |     const [approval] = pending.pending_approvals;
  110 |     expect(pending.pending_approvals).toHaveLength(1);
  111 |     expect(approval).not.toHaveProperty('expires_in_ms');
  112 |     const frameCount = traffic.frames.length;
  113 |     await page.reload();
  114 |     await waitForConnected(page);
  115 |     await expect.poll(() => traffic.frames.slice(frameCount).some((f) => f.type === 'session_state' &&
  116 |       f.pending_approvals.some((a) => a.approval_id === approval.approval_id && !Object.prototype.hasOwnProperty.call(a, 'expires_in_ms')))).toBe(true);
  117 |     await expect(card).toBeVisible();
  118 |     await expect(card.getByRole('progressbar')).toHaveCount(0);
  119 |     await expect(card.getByText('Expires in', { exact: true })).toHaveCount(0);
  120 |     await card.getByRole('button', { name: 'Approve Once', exact: true }).click();
  121 |     await expect(card).toHaveCount(0);
  122 |     await expect.poll(async () => (await getTask(victim.id)).status).toBe(404);
  123 |     await expect.poll(async () => Task.parse((await getTask(scheduled.id)).body).status).toBe('done');
  124 |     expect(model.failures).toEqual([]);
  125 |     expect(model.calls).toEqual(['delete_task', 'get_task', 'goal_claim']);
  126 |     expect(traffic.failures).toEqual([]);
  127 |   } finally {
  128 |     try { if (gateway) await gateway.stop(); }
  129 |     finally { await model.close(); }
  130 |   }
  131 | });
  132 | 
  133 | function streamChunk(delta: Record<string, unknown>, finish: string | null) {
  134 |   return 'data: ' + JSON.stringify({ id: 'row18-model', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
  135 |     created: Math.floor(Date.now() / 1000), choices: [{ index: 0, delta, finish_reason: finish }] }) + '\n\n';
  136 | }
  137 | 
  138 | async function startTaskApprovalModel() {
  139 |   let targets: { victim: string; scheduled: string } | undefined;
  140 |   const failures: string[] = [];
  141 |   const calls: string[] = [];
  142 |   const searched = new Set<string>();
  143 |   const server = http.createServer((req, res) => {
  144 |     if (req.method === 'GET' && req.url?.includes('/models')) {
  145 |       res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] }));
  146 |       return;
  147 |     }
  148 |     if (req.method !== 'POST' || !req.url?.includes('/chat/completions')) {
  149 |       failures.push(`unexpected model route: ${req.method} ${req.url}`);
  150 |       res.writeHead(404).end();
  151 |       return;
  152 |     }
  153 |     const chunks: Buffer[] = [];
  154 |     req.on('data', (chunk: Buffer) => chunks.push(chunk));
  155 |     req.on('error', (err) => failures.push(`provider input: ${err.message}`));
  156 |     req.on('end', () => {
  157 |       let body: Record<string, unknown>;
  158 |       try { body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>; }
  159 |       catch { failures.push('invalid model JSON'); res.writeHead(400).end(); return; }
  160 |       if (body.stream !== true) {
  161 |         res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ id: 'row18-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
  162 |           choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
  163 |           usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }));
  164 |         return;
  165 |       }
  166 |       res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  167 |       const end = (delta: Record<string, unknown>, reason: string) => res.end(streamChunk(delta, null) + streamChunk({}, reason) + 'data: [DONE]\n\n');
  168 |       if (!targets) { failures.push('task ids not configured'); end({}, 'stop'); return; }
  169 |       const steps = [
  170 |         { id: 'row18-delete', name: 'delete_task', args: { task_id: targets.victim } },
  171 |         { id: 'row18-read', name: 'get_task', args: { task_id: targets.scheduled, fields: ['id'] } },
  172 |         { id: 'row18-claim', name: 'goal_claim', args: { status: 'met', evidence: 'The assigned fixture task was removed and the scheduled task was read.' } },
  173 |       ];
  174 |       const step = steps[calls.length];
  175 |       if (!step) { end({ content: 'Scheduled fixture work complete.' }, 'stop'); return; }
  176 |       const names = new Set((Array.isArray(body.tools) ? body.tools : []).map((entry) => (entry as { function?: { name?: string } }).function?.name));
  177 |       const call = (id: string, name: string, args: unknown) => end({ tool_calls: [{ index: 0, id, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }, 'tool_calls');
  178 |       if (!names.has(step.name)) {
  179 |         if (searched.has(step.name) || !names.has('ToolSearch')) { failures.push(`${step.name} is not available in the real turn`); end({}, 'stop'); return; }
  180 |         searched.add(step.name);
  181 |         call(`${step.id}-discover`, 'ToolSearch', { names: [step.name] });
  182 |         return;
```