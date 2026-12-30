# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: page-1-diagnostic-details-task.spec.ts >> row 18: a scheduled task waits for Yes in its notification chat, then ends Done
- Location: tests/e2e/page-1-diagnostic-details-task.spec.ts:19:1

# Error details

```
Error: expect(received).toBe(expected) // Object.is equality

Expected: "done"
Received: "failed"

Call Log:
- Timeout 15000ms exceeded while waiting on the predicate
```

# Page snapshot

```yaml
- generic [active] [ref=e1]:
  - generic [ref=e2]:
    - generic [ref=e3]:
      - link "Skip to content" [ref=e4] [cursor=pointer]:
        - /url: "#main-content"
      - generic [ref=e7]:
        - status [ref=e8]:
          - img [ref=e9]
          - generic [ref=e11]: Can't reach the server right now. This page reconnects on its own when it's back.
        - main [ref=e12]:
          - generic [ref=e13]:
            - banner [ref=e14]:
              - button "Show sidebar" [ref=e15]:
                - img [ref=e16]
              - generic [ref=e19]:
                - button "Scheduled approval fixture — workspace settings" [ref=e20]:
                  - img [ref=e21]
                  - generic [ref=e23]: Scheduled approval fixture
                - button "Tasks" [ref=e24]:
                  - img [ref=e25]
                  - generic [ref=e27]: Tasks
                - button "Calendar" [ref=e28]:
                  - img [ref=e29]
                  - generic [ref=e31]: Calendar
                - button "Library" [ref=e32]:
                  - img [ref=e33]
                  - generic [ref=e35]: Library
                - button "Mail" [ref=e36]:
                  - img [ref=e37]
                  - generic [ref=e39]: Mail
                - button "Team" [ref=e40]:
                  - img [ref=e41]
                  - generic [ref=e43]: Team
              - button "Open browser" [ref=e46]:
                - img [ref=e47]
                - generic [ref=e49]: Open browser
              - status "Calendar approval worker - Main Session / Task run" [ref=e51]:
                - generic "Calendar approval worker - Main Session / Task run" [ref=e52]:
                  - img [ref=e53]
                  - button "Calendar approval worker - Main Session" [ref=e55]
                  - text: / Task run
            - generic [ref=e58]:
              - status [ref=e60]
              - status [ref=e62]
              - generic [ref=e63]:
                - status [ref=e64]
                - region "Conversation history" [ref=e66]:
                  - generic [ref=e69]:
                    - article [ref=e71]:
                      - generic [ref=e72]:
                        - generic [ref=e73]:
                          - img [ref=e77]
                          - generic "Calendar approval worker" [ref=e83]
                        - paragraph [ref=e86]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e88]:
                          - img [ref=e89]
                          - generic [ref=e91]: Copy
                    - article [ref=e93]:
                      - generic [ref=e94]:
                        - generic [ref=e95]:
                          - img [ref=e99]
                          - generic "Calendar approval worker" [ref=e105]
                        - paragraph [ref=e108]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e110]:
                          - img [ref=e111]
                          - generic [ref=e113]: Copy
                    - article [ref=e115]:
                      - generic [ref=e116]:
                        - generic [ref=e117]:
                          - img [ref=e121]
                          - generic "Calendar approval worker" [ref=e127]
                        - paragraph [ref=e130]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e132]:
                          - img [ref=e133]
                          - generic [ref=e135]: Copy
                    - article [ref=e137]:
                      - generic [ref=e138]:
                        - generic [ref=e139]:
                          - img [ref=e143]
                          - generic "Calendar approval worker" [ref=e149]
                        - paragraph [ref=e152]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e154]:
                          - img [ref=e155]
                          - generic [ref=e157]: Copy
                    - article [ref=e159]:
                      - generic [ref=e160]:
                        - generic [ref=e161]:
                          - img [ref=e165]
                          - generic "Calendar approval worker" [ref=e171]
                        - paragraph [ref=e174]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e176]:
                          - img [ref=e177]
                          - generic [ref=e179]: Copy
                    - article [ref=e181]:
                      - generic [ref=e182]:
                        - generic [ref=e183]:
                          - img [ref=e187]
                          - generic "Calendar approval worker" [ref=e193]
                        - paragraph [ref=e196]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e198]:
                          - img [ref=e199]
                          - generic [ref=e201]: Copy
                    - article [ref=e203]:
                      - generic [ref=e204]:
                        - generic [ref=e205]:
                          - img [ref=e209]
                          - generic "Calendar approval worker" [ref=e215]
                        - paragraph [ref=e218]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e220]:
                          - img [ref=e221]
                          - generic [ref=e223]: Copy
                    - article [ref=e225]:
                      - generic [ref=e226]:
                        - generic [ref=e227]:
                          - img [ref=e231]
                          - generic "Calendar approval worker" [ref=e237]
                        - paragraph [ref=e240]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e242]:
                          - img [ref=e243]
                          - generic [ref=e245]: Copy
                    - article [ref=e247]:
                      - generic [ref=e248]:
                        - generic [ref=e249]:
                          - img [ref=e253]
                          - generic "Calendar approval worker" [ref=e259]
                        - paragraph [ref=e262]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e264]:
                          - img [ref=e265]
                          - generic [ref=e267]: Copy
                    - article [ref=e269]:
                      - generic [ref=e270]:
                        - generic [ref=e271]:
                          - img [ref=e275]
                          - generic "Calendar approval worker" [ref=e281]
                        - paragraph [ref=e284]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e286]:
                          - img [ref=e287]
                          - generic [ref=e289]: Copy
                    - article [ref=e291]:
                      - generic [ref=e292]:
                        - generic [ref=e293]:
                          - img [ref=e297]
                          - generic "Calendar approval worker" [ref=e303]
                        - paragraph [ref=e306]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e308]:
                          - img [ref=e309]
                          - generic [ref=e311]: Copy
                    - article [ref=e313]:
                      - generic [ref=e314]:
                        - generic [ref=e315]:
                          - img [ref=e319]
                          - generic "Calendar approval worker" [ref=e325]
                        - paragraph [ref=e328]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e330]:
                          - img [ref=e331]
                          - generic [ref=e333]: Copy
                    - article [ref=e335]:
                      - generic [ref=e336]:
                        - generic [ref=e337]:
                          - img [ref=e341]
                          - generic "Calendar approval worker" [ref=e347]
                        - paragraph [ref=e350]: Scheduled fixture work complete.
                        - button "Copy message" [ref=e352]:
                          - img [ref=e353]
                          - generic [ref=e355]: Copy
              - generic [ref=e357]:
                - status:
                  - 'button "Goal: Delete the disposable assigned fixture, then read this scheduled task and claim …, state active. Click to expand." [ref=e360] [cursor=pointer]':
                    - img [ref=e361]
                    - generic [ref=e363]: Delete the disposable assigned fixture, then read this scheduled task and claim …
                    - generic [ref=e364]: 0/20
                    - img [ref=e366]
                - generic [ref=e370]:
                  - status [ref=e372]
                  - generic [ref=e373]:
                    - combobox "Model selector, deepseek/deepseek-v4.1-flash" [ref=e375]:
                      - generic [ref=e377]: deepseek/deepseek-v4.1-flash
                      - img [ref=e378]
                    - generic [ref=e380]:
                      - 'button "Effort: Not set: Agent''s setting: Provider default" [ref=e381]': Provider default
                      - status [ref=e382]
                    - button "Auto-approve for this chat" [pressed] [ref=e385]: Auto
                    - status "0 tokens used" [ref=e386]:
                      - img [ref=e387]
                      - generic [ref=e389]: 0 tokens
                  - generic [ref=e391]:
                    - button "Add files or context" [disabled]:
                      - img
                    - button "Attach a file from the workspace library" [disabled]:
                      - img
                    - combobox "Message input" [ref=e393]
                    - button "Stop generation" [ref=e394]:
                      - img [ref=e395]
    - alert [ref=e398]:
      - img [ref=e399]
      - generic [ref=e401]:
        - paragraph [ref=e402]: Scheduled task "Scheduled approval task" failed
        - paragraph [ref=e403]: This reply failed with an error. Retry, or switch model if it repeats.
      - button "Open" [ref=e404]
      - button "Dismiss" [ref=e405]:
        - img [ref=e406]
  - status [ref=e408]
  - status [ref=e409]
  - status [ref=e410]
  - status [ref=e411]
  - status [ref=e412]
  - status [ref=e413]
  - status [ref=e414]
  - status [ref=e415]
  - status [ref=e416]
  - status [ref=e417]
  - status [ref=e418]
  - status [ref=e419]
  - status [ref=e420]
  - status [ref=e421]
  - status [ref=e422]
  - status [ref=e423]
  - status [ref=e424]
  - status [ref=e425]
  - status [ref=e426]
  - status [ref=e427]
  - status [ref=e428]
  - status [ref=e429]
  - status [ref=e430]
  - status [ref=e431]
  - status [ref=e432]
  - status [ref=e433]
  - status [ref=e434]
  - status [ref=e435]
  - status [ref=e436]
  - status [ref=e437]
  - status [ref=e438]
  - status [ref=e439]
  - status [ref=e440]
  - status [ref=e441]
  - status [ref=e442]
  - status [ref=e443]
  - status [ref=e444]
  - status [ref=e445]
  - status [ref=e446]
  - status [ref=e447]
  - status [ref=e448]
  - status [ref=e449]
  - status [ref=e450]
```

# Test source

```ts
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
  52  |     const messages: Array<{type: string; text: string}> = [];
  53  |     page.on('console', m => messages.push({type: m.type(), text: m.text()}));
  54  |     page.on('pageerror', e => messages.push({type: 'pageerror', text: e.message}));
  55  |     await page.goto(`${gw.baseURL}/#/workspaces/${workspace.id}/board`);
  56  |     await page.getByRole('complementary', { name: 'Tasks' }).waitFor();
  57  |     const state = await page.evaluate(async () => {
  58  |       const response = await fetch('/api/v1/state');
  59  |       const body = await response.json();
  60  |       return { status: response.status, signedIn: body.identity?.signed_in };
  61  |     });
  62  |     console.log('TASK-AT-MENU', JSON.stringify({state, showSidebar: await page.getByRole('button', {name:'Show sidebar'}).count(),
  63  |       userMenu: await page.getByRole('button', {name:'Open user menu'}).count(), dialogs: await page.getByRole('dialog').count(),
  64  |       hash: await page.evaluate(() => location.hash), messages}));
  65  |     await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-board-before.png`});
  66  |     await openSidebar(page);
  67  |     await page.getByRole('button', { name: 'Open user menu' }).click();
  68  |     await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-menu-open.png`});
  69  |     await page.getByRole('menuitem', { name: 'Notifications' }).click();
  70  |     const centre = page.getByRole('dialog', { name: 'Notifications' });
  71  |     await expect(centre).toBeVisible();
  72  | 
  73  |     const criterion = (text: string, tool: string): NonNullable<TaskCreateRequest['criteria']>[number] => ({
  74  |       kind: 'behavior', text, author: { kind: 'user', id: 'task-approval-test-person' },
  75  |       status: 'pending', behavior: { tool, min_count: 1, max_count: 1, scope: 'task_session' },
  76  |     });
  77  |     const base = { workspace_id: workspace.id, agent_id: agent.id, action: 'llm', surface: 'user',
  78  |       run_isolated: false, priority: 3, // Explicit contract defaults required by the generated request type.
  79  |       criteria: [criterion('Remove the assigned fixture task', 'delete_task')],
  80  |       dod: [criterion('Read the scheduled task after the removal', 'get_task')],
  81  |     } satisfies Omit<TaskCreateRequest, 'title'>;
  82  |     const fixtureRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Disposable assigned fixture',
  83  |       trigger: { type: 'manual', config: {} } } satisfies TaskCreateRequest);
  84  |     expect(fixtureRes.status, fixtureRes.raw).toBe(201);
  85  |     const victim = Task.parse(fixtureRes.body);
  86  |     // Real one-time Calendar fire; no call to the Run Now endpoint.
  87  |     const scheduledRes = await gw.apiFetch('POST', '/api/v1/tasks', { ...base, title: 'Scheduled approval task',
  88  |       prompt: 'Delete the disposable assigned fixture, then read this scheduled task and claim completion.',
  89  |       trigger: { type: 'once', config: { at_ms: Date.now() + 10_000 } } } satisfies TaskCreateRequest);
  90  |     expect(scheduledRes.status, scheduledRes.raw).toBe(201);
  91  |     const scheduled = Task.parse(scheduledRes.body);
  92  |     model.setTargets(victim.id, scheduled.id);
  93  | 
  94  |     const noteTitle = `${agentName} is waiting for your approval`;
  95  |     // A new centre row includes its screen-reader-only unread prefix.
  96  |     const note = centre.getByText(`Unread: ${noteTitle}`, { exact: true });
  97  |     await expect(note, 'the real scheduled task asks a person instead of refusing immediately').toBeVisible({ timeout: 40_000 });
  98  |     await expect(note).toHaveCount(1);
  99  |     await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-notification.png`});
  100 |     const notesRes = await gw.apiFetch('GET', '/api/v1/notifications');
  101 |     expect(notesRes.status, notesRes.raw).toBe(200);
  102 |     const rows = NotificationList.parse(notesRes.body).items.filter((n) => n.type === 'approval_requested');
  103 |     expect(rows).toHaveLength(1);
  104 |     expect(rows[0].target.screen).toBe('chat');
  105 |     const getTask = async (id: string) => gw.apiFetch('GET', `/api/v1/tasks/${id}`);
  106 |     expect(Task.parse((await getTask(scheduled.id)).body).status).toBe('in_progress');
  107 |     expect((await getTask(victim.id)).status).toBe(200);
  108 |     const runsRes = await gw.apiFetch('GET', `/api/v1/tasks/${scheduled.id}/runs`);
  109 |     expect(runsRes.status, runsRes.raw).toBe(200);
  110 |     const runs = TaskRun.array().parse(runsRes.body);
  111 |     expect(runs).toHaveLength(1);
  112 |     const [run] = runs;
  113 |     expect(run.kind).toBe('scheduled');
  114 |     expect(run.status).toBe('in_progress');
  115 |     expect(rows[0].target.session_id).toBe(run.session_id);
  116 |     await note.click();
  117 |     await page.waitForURL(new RegExp(`/sessions/${run.session_id}(?:[?#]|$)`));
  118 |     const card = page.getByRole('region', { name: 'Tool Approval Required', exact: true });
  119 |     await expect(card).toBeVisible();
  120 |     const snapshot = () => [...traffic.frames].reverse().find((f) => f.type === 'session_state' &&
  121 |       f.pending_approvals.some((p) => p.session_id === run.session_id && p.tool_call_id === 'row18-delete'));
  122 |     await expect.poll(() => snapshot()?.type).toBe('session_state');
  123 |     const pending = snapshot();
  124 |     if (!pending || pending.type !== 'session_state') throw new Error('task card missing from the attached session state');
  125 |     const [approval] = pending.pending_approvals;
  126 |     expect(pending.pending_approvals).toHaveLength(1);
  127 |     expect(approval).not.toHaveProperty('expires_in_ms');
  128 |     const frameCount = traffic.frames.length;
  129 |     await page.reload();
  130 |     await waitForConnected(page);
  131 |     await expect.poll(() => traffic.frames.slice(frameCount).some((f) => f.type === 'session_state' &&
  132 |       f.pending_approvals.some((a) => a.approval_id === approval.approval_id && !Object.prototype.hasOwnProperty.call(a, 'expires_in_ms')))).toBe(true);
  133 |     await expect(card).toBeVisible();
  134 |     await expect(card.getByRole('progressbar')).toHaveCount(0);
  135 |     await expect(card.getByText('Expires in', { exact: true })).toHaveCount(0);
  136 |     await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-approval-card.png`});
  137 |     await card.getByRole('button', { name: 'Approve Once', exact: true }).click();
  138 |     await expect(card).toHaveCount(0);
  139 |     await expect.poll(async () => (await getTask(victim.id)).status).toBe(404);
  140 |     try {
> 141 |       await expect.poll(async () => Task.parse((await getTask(scheduled.id)).body).status).toBe('done');
      |                                                                                            ^ Error: expect(received).toBe(expected) // Object.is equality
  142 |     } catch (error) {
  143 |       const entries = TaskRun.array().parse((await gw.apiFetch('GET', `/api/v1/tasks/${scheduled.id}/runs`)).body);
  144 |       console.log('TASK-RESULT', JSON.stringify({runs: entries.map(({status,result}) => ({status,result})), calls: model.calls, failures: model.failures, messages}));
  145 |       await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-after-answer.png`});
  146 |       throw error;
  147 |     }
  148 |     expect(model.failures).toEqual([]);
  149 |     expect(model.calls).toEqual(['delete_task', 'get_task', 'goal_claim']);
  150 |     expect(traffic.failures).toEqual([]);
  151 |     console.log('TASK-AT-END', JSON.stringify({messages, modelCalls: model.calls}));
  152 |     await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/1280-approved.png`});
  153 |   } finally {
  154 |     try { if (gateway) await gateway.stop(); }
  155 |     finally { await model.close(); }
  156 |   }
  157 | });
  158 | 
  159 | function streamChunk(delta: Record<string, unknown>, finish: string | null) {
  160 |   return 'data: ' + JSON.stringify({ id: 'row18-model', object: 'chat.completion.chunk', model: E2E_FALLBACK.model,
  161 |     created: Math.floor(Date.now() / 1000), choices: [{ index: 0, delta, finish_reason: finish }] }) + '\n\n';
  162 | }
  163 | 
  164 | async function startTaskApprovalModel() {
  165 |   let targets: { victim: string; scheduled: string } | undefined;
  166 |   const failures: string[] = [];
  167 |   const calls: string[] = [];
  168 |   const searched = new Set<string>();
  169 |   const reported = new Set<string>();
  170 |   const server = http.createServer((req, res) => {
  171 |     if (req.method === 'GET' && req.url?.includes('/models')) {
  172 |       res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ object: 'list', data: [{ id: E2E_FALLBACK.model, object: 'model' }] }));
  173 |       return;
  174 |     }
  175 |     if (req.method !== 'POST' || !req.url?.includes('/chat/completions')) {
  176 |       failures.push(`unexpected model route: ${req.method} ${req.url}`);
  177 |       res.writeHead(404).end();
  178 |       return;
  179 |     }
  180 |     const chunks: Buffer[] = [];
  181 |     req.on('data', (chunk: Buffer) => chunks.push(chunk));
  182 |     req.on('error', (err) => failures.push(`provider input: ${err.message}`));
  183 |     req.on('end', () => {
  184 |       let body: Record<string, unknown>;
  185 |       try { body = JSON.parse(Buffer.concat(chunks).toString()) as Record<string, unknown>; }
  186 |       catch { failures.push('invalid model JSON'); res.writeHead(400).end(); return; }
  187 |       if (body.stream !== true) {
  188 |         res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ id: 'row18-probe', object: 'chat.completion', model: E2E_FALLBACK.model,
  189 |           choices: [{ index: 0, message: { role: 'assistant', content: 'probe ok' }, finish_reason: 'stop' }],
  190 |           usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }));
  191 |         return;
  192 |       }
  193 |       res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  194 |       const end = (delta: Record<string, unknown>, reason: string) => res.end(streamChunk(delta, null) + streamChunk({}, reason) + 'data: [DONE]\n\n');
  195 |       if (!targets) { failures.push('task ids not configured'); end({}, 'stop'); return; }
  196 |       const steps = [
  197 |         { id: 'row18-delete', name: 'delete_task', args: { task_id: targets.victim } },
  198 |         { id: 'row18-read', name: 'get_task', args: { task_id: targets.scheduled, fields: ['id'] } },
  199 |         { id: 'row18-claim', name: 'goal_claim', args: { status: 'met', evidence: 'The assigned fixture task was removed and the scheduled task was read.' } },
  200 |       ];
  201 |       const msgs = body.messages as Array<{role?: string; tool_call_id?: string; content?: unknown}>;
  202 |       if (Array.isArray(msgs)) {
  203 |         const lastTool = msgs.filter(m => m.role === 'tool' && m.tool_call_id?.startsWith('row18-')).at(-1);
  204 |         if (lastTool && !reported.has(lastTool.tool_call_id!)) {
  205 |           reported.add(lastTool.tool_call_id!);
  206 |           console.log('TASK-TOOL-RESULT', JSON.stringify(lastTool));
  207 |         }
  208 |       }
  209 |       const step = steps[calls.length];
  210 |       if (!step) { end({ content: 'Scheduled fixture work complete.' }, 'stop'); return; }
  211 |       const names = new Set((Array.isArray(body.tools) ? body.tools : []).map((entry) => (entry as { function?: { name?: string } }).function?.name));
  212 |       const call = (id: string, name: string, args: unknown) => end({ tool_calls: [{ index: 0, id, type: 'function', function: { name, arguments: JSON.stringify(args) } }] }, 'tool_calls');
  213 |       if (!names.has(step.name)) {
  214 |         if (searched.has(step.name) || !names.has('ToolSearch')) { failures.push(`${step.name} is not available in the real turn`); end({}, 'stop'); return; }
  215 |         searched.add(step.name);
  216 |         call(`${step.id}-discover`, 'ToolSearch', { names: [step.name] });
  217 |         return;
  218 |       }
  219 |       calls.push(step.name);
  220 |       call(step.id, step.name, step.args);
  221 |     });
  222 |   });
  223 |   const url = await new Promise<string>((resolve, reject) => {
  224 |     server.once('error', reject);
  225 |     server.listen(0, '127.0.0.1', () => {
  226 |       const address = server.address();
  227 |       if (!address || typeof address === 'string') { reject(new Error('no private model port')); return; }
  228 |       resolve(`http://127.0.0.1:${address.port}`);
  229 |     });
  230 |   });
  231 |   return { url, failures, calls, setTargets: (victim: string, scheduled: string) => { targets = { victim, scheduled }; },
  232 |     close: () => new Promise<void>((resolve, reject) => { server.close((err) => err ? reject(err) : resolve()); server.closeAllConnections(); }) };
  233 | }
  234 | 
```