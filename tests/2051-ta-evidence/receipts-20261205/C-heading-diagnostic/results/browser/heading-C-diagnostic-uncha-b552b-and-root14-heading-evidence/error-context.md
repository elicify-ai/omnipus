# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: heading.spec.mjs >> C diagnostic: unchanged openPage then default, root12 and root14 heading evidence
- Location: tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/heading.spec.mjs:12:1

# Error details

```
Error: BLOCKED: native page required by F24 External tools flows

expect(locator).toBeVisible() failed

Locator: getByRole('heading', { name: 'Skills & Tools', exact: true })
Expected: visible
Timeout: 15000ms
Error: element(s) not found

Call log:
  - BLOCKED: native page required by F24 External tools flows with timeout 15000ms
  - waiting for getByRole('heading', { name: 'Skills & Tools', exact: true })

```

# Test source

```ts
  73  |       }
  74  |       if (!isMcp) {
  75  |         failures.push(`unexpected external route ${req.method} ${req.url}`); json(404, { error: 'unexpected route' }); return
  76  |       }
  77  |       mcpCalls.push(`${req.url}:${String(body.method)}`)
  78  |       if (body.id === undefined || body.id === null) { res.writeHead(202); res.end(); return }
  79  |       const names = req.url === '/context7' ? ['lookup'] : [...GITHUB_TOOLS]
  80  |       const result = body.method === 'initialize'
  81  |         ? { protocolVersion: '2025-03-26', capabilities: { tools: {} }, serverInfo: { name: 'f24-native-edge', version: '1' } }
  82  |         : body.method === 'tools/list'
  83  |           ? { tools: names.map((name) => ({ name, description: `F24 ${name} description`, inputSchema: { type: 'object', properties: {} } })) }
  84  |           : undefined
  85  |       if (result === undefined) { failures.push(`unexpected MCP method ${String(body.method)}`); json(400, { error: 'unexpected method' }); return }
  86  |       res.setHeader('Mcp-Session-Id', 'f24-session')
  87  |       json(200, { jsonrpc: '2.0', id: body.id, result })
  88  |     })
  89  |   })
  90  |   const url = await new Promise<string>((resolve, reject) => {
  91  |     server.once('error', reject)
  92  |     server.listen(0, '127.0.0.1', () => {
  93  |       const addr = server.address()
  94  |       if (!addr || typeof addr === 'string') { reject(new Error('F24 edge has no port')); return }
  95  |       resolve(`http://127.0.0.1:${addr.port}`)
  96  |     })
  97  |   })
  98  |   return { url, offered, failures, mcpCalls, close: async () => {
  99  |     await new Promise<void>((resolve, reject) => {
  100 |       server.close((error) => error ? reject(error) : resolve()); server.closeAllConnections()
  101 |     })
  102 |   } }
  103 | }
  104 | 
  105 | // not-wire-format: fixture resources, not application request/response shapes.
  106 | export type SkillsToolsNative = { gateway: GatewayProcess; edge: Awaited<ReturnType<typeof startEdges>> }
  107 | 
  108 | async function versionReceipt(native: SkillsToolsNative, info: TestInfo, browserName: string) {
  109 |   const candidate = process.env.OMNIPUS_EXPECT_BUILD_SHA ?? execFileSync('git', ['rev-parse', 'HEAD'], {
  110 |     cwd: fileURLToPath(new URL('../../..', import.meta.url)), encoding: 'utf8',
  111 |   }).trim()
  112 |   expect(candidate, 'candidate must be an exact commit, not a branch or dev stamp').toMatch(/^[a-f0-9]{40}$/)
  113 |   const served = await nativeGet(native, '/api/v1/version', wire.VersionResponse)
  114 |   expect(served.build_sha, 'BLOCKED: served binary has no commit receipt').toMatch(/^[a-f0-9]{7,40}$/)
  115 |   expect(candidate.startsWith(served.build_sha), 'served native binary must match this cut').toBe(true)
  116 |   const binary = process.env.OMNIPUS_BINARY ?? DEFAULT_OMNIPUS_BINARY
  117 |   await info.attach('F24-exact-version-setup-only', { contentType: 'application/json', body: Buffer.from(JSON.stringify({
  118 |     candidate, served, browserName, binary_sha256: createHash('sha256').update(fs.readFileSync(binary)).digest('hex'),
  119 |     note: 'Setup/version identity only. Product PASS requires the actual row assertions.',
  120 |   })) })
  121 | }
  122 | 
  123 | export const test = base.extend<{ native: SkillsToolsNative }>({
  124 |   native: async ({ browserName }, use, info) => {
  125 |     const edge = await startEdges()
  126 |     const builtin = fs.mkdtempSync(path.join(os.tmpdir(), 'f24-empty-builtin-'))
  127 |     let gateway: GatewayProcess | undefined
  128 |     try {
  129 |       gateway = await GatewayProcess.start({ apiBase: edge.url + '/model', model: E2E_FALLBACK.model,
  130 |         adminUsername: 'f24-tester', env: { OMNIPUS_BUILTIN_SKILLS: builtin } })
  131 |       const native = { gateway, edge }
  132 |       await versionReceipt(native, info, browserName)
  133 |       await use(native)
  134 |       expect(edge.failures, 'external protocol instrument failures are not product RED').toEqual([])
  135 |     } finally {
  136 |       try { if (gateway) await gateway.stop() }
  137 |       finally { await edge.close(); fs.rmSync(builtin, { recursive: true, force: true }) }
  138 |     }
  139 |   },
  140 |   page: async ({ browser, native }, use, info) => {
  141 |     // Copy the SAME one-login cookie jar, never sign in again or borrow shared auth.
  142 |     // This manual context intentionally does not trace credential entry. Capture
  143 |     // an actual failure image explicitly; do not claim inherited trace/video.
  144 |     const context = await browser.newContext({ storageState: await native.gateway.browserStorageState(), viewport: { width: 1280, height: 844 } })
  145 |     const page = await context.newPage()
  146 |     try { await use(page) } finally {
  147 |       try {
  148 |         if (info.status !== info.expectedStatus) await info.attach('F24-native-browser-failure', {
  149 |           contentType: 'image/png', body: await page.screenshot({ fullPage: true }),
  150 |         })
  151 |       } finally { await context.close() }
  152 |     }
  153 |   },
  154 | })
  155 | 
  156 | export async function nativeGet<T>(native: SkillsToolsNative, route: string, schema: ZodType<T>): Promise<T> {
  157 |   const response = await native.gateway.apiFetch('GET', route)
  158 |   expect(response.status, `native GET ${route}, not a stubbed success`).toBe(200)
  159 |   return schema.parse(response.body)
  160 | }
  161 | export async function nativeWrite<T>(native: SkillsToolsNative, method: 'POST' | 'PATCH' | 'PUT', route: string, input: unknown, schema: ZodType<T>): Promise<T> {
  162 |   const response = await native.gateway.apiFetch(method, route, input)
  163 |   expect(response.ok, `native ${method} ${route}, status ${response.status}`).toBe(true)
  164 |   return schema.parse(response.body)
  165 | }
  166 | export function skillsToolsTab(page: Page, tab: 'Skills' | 'Omnipus tools' | 'External tools') {
  167 |   // S-45 includes counts and the literal MCP qualifier in accessible tab names.
  168 |   const names = { Skills: /^Skills [0-9]+$/, 'Omnipus tools': /^Omnipus tools [0-9]+$/, 'External tools': /^External tools \(MCP\) [0-9]+$/ }
  169 |   return page.getByRole('tab', { name: names[tab] })
  170 | }
  171 | export async function openPage(page: Page, native: SkillsToolsNative, tab: 'Skills' | 'Omnipus tools' | 'External tools' = 'Skills') {
  172 |   await page.goto(`${native.gateway.baseURL}/#/skills`)
> 173 |   await expect(page.getByRole('heading', { name: 'Skills & Tools', exact: true }), `BLOCKED: native page required by F24 ${tab} flows`).toBeVisible()
      |                                                                                                                                         ^ Error: BLOCKED: native page required by F24 External tools flows
  174 |   await skillsToolsTab(page, tab).click()
  175 |   await expect(skillsToolsTab(page, tab)).toHaveAttribute('aria-selected', 'true')
  176 | }
  177 | export async function disclose(page: Page, name: RegExp) {
  178 |   const button = page.getByRole('button', { name }).and(page.locator('[aria-expanded]'))
  179 |   await expect(button).toHaveCount(1)
  180 |   if (await button.getAttribute('aria-expanded') === 'false') await button.click()
  181 | }
  182 | 
  183 | // Literal local files are Given inputs, not a fake publication result. C-5
  184 | // stores category OUTSIDE the folder: a file hint alone does not set that state.
  185 | export async function localSkill(native: SkillsToolsNative, slug: string, category: SkillCategory) {
  186 |   const dir = path.join(native.gateway.homeDir, 'skills', slug)
  187 |   fs.mkdirSync(dir, { recursive: true })
  188 |   const file = path.join(dir, 'SKILL.md')
  189 |   const body = `---\nname: ${slug}\ndescription: F24 ${slug} fixture.\n---\n\nF24-${slug}-INSTRUCTIONS\n`
  190 |   fs.writeFileSync(file, body)
  191 |   if (category !== 'uncategorised') {
  192 |     // C-21's real once-only writer, never a test-owned metadata store.
  193 |     const request: SkillCategoryUpdateRequest = { category }
  194 |     const stored = await nativeWrite(native, 'PUT', `/api/v1/skills/${slug}/category`, request, wire.Skill)
  195 |     expect(stored.id).toBe(slug)
  196 |     expect(stored.category).toBe(category)
  197 |   }
  198 |   expect(fs.readFileSync(file, 'utf8'), 'native category writes leave the complete input file unchanged').toBe(body)
  199 | }
  200 | 
  201 | // Do this AFTER startup SyncBuiltins, not a restart that would restore the set.
  202 | // Only explicitly named real built-ins survive; never replace their bytes/stamp.
  203 | export async function inventory(native: SkillsToolsNative, entries: ReadonlyArray<readonly [string, SkillCategory]>, preserveBuiltins: readonly string[] = []) {
  204 |   const initial = await nativeGet(native, '/api/v1/skills', wire.Skill.array())
  205 |   for (const slug of preserveBuiltins) {
  206 |     expect(entries.some(([name]) => name === slug), 'preserved built-in is an explicit requested input').toBe(true)
  207 |     expect(initial.find((skill) => skill.id === slug)?.source, `real startup-seeded ${slug}, never a fabricated built-in`).toBe('builtin')
  208 |   }
  209 |   const root = path.join(native.gateway.homeDir, 'skills')
  210 |   for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
  211 |     if (entry.isDirectory() && !entry.name.startsWith('.') && !preserveBuiltins.includes(entry.name)) fs.rmSync(path.join(root, entry.name), { recursive: true })
  212 |   }
  213 |   for (const [slug, category] of entries) if (!preserveBuiltins.includes(slug)) await localSkill(native, slug, category)
  214 |   const actual = await nativeGet(native, '/api/v1/skills', wire.Skill.array())
  215 |   expect(actual.map((skill) => skill.id).sort(), 'positive native inventory receipt, no hidden extra shelf').toEqual(entries.map(([slug]) => slug).sort())
  216 |   for (const [slug, category] of entries) expect(actual.find((skill) => skill.id === slug)?.category).toBe(category)
  217 | }
  218 | 
  219 | export async function github(native: SkillsToolsNative) {
  220 |   const body: McpServerCreate = { name: 'github', transport: 'http', url: native.edge.url + '/github' }
  221 |   await nativeWrite(native, 'POST', '/api/v1/mcp-servers', body, wire.McpServer)
  222 |   await expect.poll(async () => (await nativeGet(native, '/api/v1/mcp-servers', wire.McpServer.array())).find((s) => s.id === 'github')?.tool_count).toBe(5)
  223 |   const tools = await nativeGet(native, '/api/v1/mcp-servers/github/tools', wire.McpServerToolsResponse)
  224 |   // The wire names are the server-qualified ones (spec line 2872 names github's
  225 |   // tool `mcp_github_read`; line 137's `mcp_<server>_*` keys, C-7's
  226 |   // `mcp_<server>_*` on add): the gateway prefixes every MCP tool with its
  227 |   // server id, so the response never carries the bare edge-server names.
  228 |   expect([...tools.tools].sort()).toEqual([...GITHUB_KEYS].sort())
  229 |   const patch: PermissionSettingsPatch = { policies: Object.fromEntries(GITHUB_KEYS.map((name) => [name, 'ask'])) }
  230 |   await nativeWrite(native, 'PATCH', '/api/v1/security/permissions', patch, wire.PermissionSettings)
  231 | }
  232 | 
  233 | export async function missingContext7(native: SkillsToolsNative) {
  234 |   const configFile = path.join(native.gateway.homeDir, 'config.json')
  235 |   const cfg = JSON.parse(fs.readFileSync(configFile, 'utf8'))
  236 |   cfg.tools.mcp ??= {}; cfg.tools.mcp.enabled = true; cfg.tools.mcp.servers ??= {}
  237 |   cfg.tools.mcp.servers.context7 = { enabled: true, type: 'http', url: native.edge.url + '/context7', header_refs: { Authorization: 'CONTEXT7_KEY' } }
  238 |   fs.writeFileSync(configFile, JSON.stringify(cfg), { mode: 0o600 })
  239 |   const reloaded = await postReloadWithBearer(native.gateway.baseURL, native.gateway.reloadBearer())
  240 |   expect(reloaded.status, 'native reload preserves degraded missing-ref service').toBe(200)
  241 |   const servers = await nativeGet(native, '/api/v1/mcp-servers', wire.McpServer.array())
  242 |   // S-61 (spec lines 1852-1855): the notice shows the service's reason. The
  243 |   // reason TEXT is the server's own (release behaviour, pkg/mcp/manager.go
  244 |   // credential-resolution chain; the contract's status_reason description says
  245 |   // "for example the missing secret reference" — illustrative, not literal),
  246 |   // and for this Given state it names the missing ref.
  247 |   const reason = servers.find((s) => s.id === 'context7')?.status_reason
  248 |   expect(reason, 'S-61: the degraded service reports a reason').toBeTruthy()
  249 |   expect(reason, 'S-61: the reason names the missing secret reference').toContain('CONTEXT7_KEY')
  250 | }
  251 | 
  252 | export async function grantMia(native: SkillsToolsNative, skills: string[]) {
  253 |   const mia = await nativeGet(native, '/api/v1/agents/mia', wire.Agent)
  254 |   const body: AgentUpdateRequest = { revision: mia.revision, skills }
  255 |   const stored = await nativeWrite(native, 'PUT', '/api/v1/agents/mia', body, wire.Agent)
  256 |   expect(stored.skills?.slice().sort()).toEqual([...skills].sort())
  257 |   return stored
  258 | }
  259 | export async function workspaceFor(native: SkillsToolsNative, agentId: string) {
  260 |   const input: WorkspaceCreateRequest = { name: 'F24 private workspace', core_team: [agentId] }
  261 |   return nativeWrite(native, 'POST', '/api/v1/workspaces', input, wire.Workspace)
  262 | }
  263 | export async function editAgent(page: Page, native: SkillsToolsNative, workspaceId: string, agentId: string, name: string) {
  264 |   await page.goto(`${native.gateway.baseURL}/#/workspaces/${workspaceId}/chat?panel=team`)
  265 |   await page.getByTestId(`team-card-actions-${agentId}`).click()
  266 |   await page.getByRole('button', { name: `Edit ${name}`, exact: true }).click()
  267 |   await expect(page.getByTestId('agent-profile-sheet')).toBeVisible()
  268 | }
  269 | export async function consent(page: Page, native: SkillsToolsNative) {
  270 |   await expect(page.getByTestId('reauth-password-input')).toBeVisible()
  271 |   await page.getByTestId('reauth-password-input').fill(native.gateway.adminPassword)
  272 |   await page.getByRole('dialog', { name: 'Confirm your password', exact: true }).getByRole('button', { name: 'Confirm', exact: true }).click()
  273 | }
```