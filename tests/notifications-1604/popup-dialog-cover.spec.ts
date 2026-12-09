// #1604 — sticky notification pop-ups must never cover an open dialog's own
// controls. Lead rows (brief 2026-12-05 19:30Z), with the hands-on row and the
// notifications spec as oracle — never the fix code:
//   a) 1280x900, two sticky error pop-ups + the calendar event editor open:
//      elementFromPoint at the centre of Cancel and of Save/Create hits those
//      buttons; each pop-up stays visible and its Dismiss works without
//      closing the editor.
//   b) 390 px wide, editor open and pop-ups firing: elementFromPoint at
//      Cancel hits Cancel; after the editor closes the pop-ups are visible
//      again.
//   c) no dialog open: the pop-up stack stays anchored bottom-right, exactly
//      as on the base (regression guard for the fix's move-aside behaviour).
//   d) #1639: the existing tests/e2e/providers-toast.spec.ts is run UNCHANGED
//      by the gate script on both heads (not from this file).
//
// RED/GREEN contract: a and b FAIL on base e982cf4e5 because the element at
// the Cancel button's centre is the pop-up card (validator-verified defect:
// /workspace/omnipus-coordination/reviews-1604/landing1-UAT-fly-e982-validator.md
// lines 125/147 — "the normal Cancel click was intercepted by pop-up text";
// "pop-ups cover the control; … the mouse control is obstructed") and PASS on
// fix c5f00165f; c passes on both.
//
// Pattern: tests/e2e/providers-toast.spec.ts — the real embedded SPA served by
// a disposable Go gateway (startGateway, skipOnboarding), with only HTTP/WS
// process edges scripted (page.route fixtures; no live model, no real
// account); the same spec's viewport 1280x900 and its elementFromPoint
// hit-testing discipline ("No DOM style/z-index oracle can replace
// hit-testing"). The two sticky pop-ups are injected as real
// `notification_created` wire frames (popup: true, severity error — the UAT
// defect's exact pop-up kind, sticky by popupDuration's null) over the chat
// WebSocket, the frame's production path into the notifications store
// (src/store/chat/slices/replay-and-status-frames.ts → store.apply).
//
// Deliberate scope note: unlike providers-toast.spec.ts this fixture does NOT
// hard-assert the full HTTP edge list. The oracle here is the cover rule, not
// edge enumeration; unexpected API reads are collected (and attached on
// failure) but unknown GETs get a benign {} so the real calendar panel can
// render on whatever the app reads next. A pageerror assert still fails the
// test if the real SPA crashes.
import { once } from 'node:events'
import { expect, test, type Locator, type Page, type TestInfo, type WebSocketRoute } from '@playwright/test'
import type {
  AboutResponse,
  AppState,
  ErrorResponse,
  NotificationList,
  ProvidersCatalog,
  SandboxStatus,
  VersionResponse,
  Workspace,
  WorkspaceDelegation,
} from '../../src/lib/api/generated/openapi-types'
import type { NotificationCreatedFrame } from '../../src/lib/api/generated/asyncapi-types'
import { makeAgent } from '../../src/test/factories'
import { getFreePort, startGateway, stopGateway, type GatewayHandle } from '../e2e/setup'

const WORKSPACE = 'ws-1604'
const POPUP_1 = 'n-1604-sticky-1'
const POPUP_2 = 'n-1604-sticky-2'

// The workspace the deep link names must EXIST for the chat tab to render:
// workspaceEntryFlow resolves the entry team from GET /workspaces/{id} +
// GET /agents (workspaceEntryFlow.ts::resolveWorkspaceEntry), and a team with
// no conversation agent classifies as 'empty-team', which replaces the whole
// chat tab (WorkspaceChatTab.tsx::emptyTeam → EmptyTeamEntry) — panel shell
// included — so no calendar grid could ever render. These two fixtures are
// the minimum real team: one workspace whose core_team holds one conversation
// agent (type 'Main'; CONVERSATION_TYPES in src/lib/omnipus.ts). Shapes are
// the generated wire types (schemas must zod-parse — a rejected fetch is a
// transport failure, a DIFFERENT degradation).
const AGENT_FIXTURE = makeAgent({ id: 'agent-1604', name: 'QA Conversation Agent' })

const WORKSPACE_FIXTURE = {
  id: WORKSPACE,
  name: 'QA 1604',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  revision: '0'.repeat(64),
  created_at: '2026-12-05T00:00:00Z',
  updated_at: '2026-12-05T00:00:00Z',
  core_team: [AGENT_FIXTURE.id],
} satisfies Workspace

const STATE = {
  onboarding_complete: true,
  identity: { mode: 'platform', edition: 'hosted', signed_in: true },
} satisfies AppState

// Two sticky failure pop-ups, the UAT defect's exact kind: task_failed,
// severity error (popupDuration → null = sticky; role="alert"). Bodies match
// the UAT pop-ups' shape (title + two-line body), which is what makes the
// stack tall enough to reach the editor footer band it covered live.
function stickyFailureFrame(id: string, sessionId: string, revision: number, title: string, body: string): NotificationCreatedFrame {
  return {
    type: 'notification_created',
    popup: true,
    notification: {
      id,
      type: 'task_failed',
      category: 'tasks_plans',
      severity: 'error',
      title,
      body,
      read: false,
      created_at_ms: Date.now(),
      revision,
      target: { screen: 'chat', session_id: sessionId },
    },
  }
}

function stickyFailureFrames(): NotificationCreatedFrame[] {
  return [
    stickyFailureFrame(POPUP_1, 'sess-1604-1', 1, 'Task failed: nightly backup', 'The scheduled run failed with exit code 1. Open the run for the failure details.'),
    stickyFailureFrame(POPUP_2, 'sess-1604-2', 2, 'Task failed: report generation', 'The scheduled run exceeded its time limit and was stopped. Open the run for details.'),
  ]
}

/** providers-toast.spec.ts's fixture shape, narrowed to what the calendar
 * panel flow reads. Unknown GETs: benign {} + collected (scope note above). */
async function stubAppEdges(page: Page, origin: string, unexpected: string[]): Promise<void> {
  await page.route('**/*', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const method = request.method()
    if (url.origin !== origin) {
      unexpected.push(`${method} external origin ${url.origin}`)
      await route.abort('blockedbyclient')
      return
    }
    if (!path.startsWith('/api/')) {
      await route.continue() // Actual Go-embedded index, scripts, styles, fonts.
      return
    }
    let body: unknown
    let status = 200
    if (method === 'GET') {
      switch (path) {
        case '/api/v1/state': body = STATE; break
        // #1604 S1-R7-2 per-tab identity check (authenticatedBeforeLoad →
        // validateToken): without this the route guard throws
        // IdentityCheckError and no screen loads. (providers-toast.spec.ts's
        // older fixture lacks it — it cannot pass on this head; gate round 2
        // evidenced exactly that on both heads.)
        case '/api/v1/auth/validate': body = { username: 'qa-1604' }; break
        case '/api/v1/notifications': body = { items: [], unread_count: 0, revision: 0 } satisfies NotificationList; break
        case '/api/v1/tasks': body = []; break
        // useOccurrences validates the response as a JSON array (all-or-nothing).
        case '/api/v1/tasks/occurrences': body = []; break
        case '/api/v1/agents': body = [AGENT_FIXTURE]; break
        case '/api/v1/workspaces': body = [WORKSPACE_FIXTURE]; break
        // resolveWorkspaceEntry fetches the named workspace directly.
        case `/api/v1/workspaces/${WORKSPACE}`: body = WORKSPACE_FIXTURE; break
        // Reads the chat screen makes at entry (probe out-diag/diag.log):
        // each {} default here is a loud ApiSchemaError degradation on screen.
        case '/api/v1/providers': body = []; break
        case '/api/v1/skills': body = []; break
        case '/api/v1/activity': body = { events: [] }; break
        case '/api/v1/gateway/god-mode':
          body = { enabled: false, persisted: false, available: false, supported: false }
          break
        // Reads the chat screen makes beyond the panel (fixtures REAIM
        // 2026-12-06, fault 1): each of these fell to the {} default above and
        // the app rejected it loudly ("The server sent data this page could
        // not read" error pop-ups). Each is answered per its contract schema.
        case '/api/v1/providers/catalog':
          // Contracts: ProvidersCatalog.yaml — providers has minItems 1, so a
          // minimal one-row catalog is the smallest VALID body (a truly empty
          // providers array would be schema-invalid).
          body = {
            schema_version: '2.0.0',
            version: 'v2026.12.6',
            updated_at: '2026-12-06T00:00:00Z',
            source: 'qa-1604 fixture',
            default_resize_limits: { long_edge_px: 2000, max_bytes: 5242880 },
            providers: [
              {
                id: 'fixture-provider',
                name: 'Fixture Provider',
                company: 'Fixture',
                api: 'https://fixture.invalid/v1',
                tier: 'standard',
                auth_methods: ['api_key'],
                aliases: [],
                locality: 'cloud',
                models: [],
              },
            ],
            served_from: 'embedded',
            stale: false,
          } satisfies ProvidersCatalog
          break
        case '/api/v1/security/sandbox-status':
          // Contracts: SandboxStatus.yaml — six required fields.
          body = {
            backend: 'none',
            available: false,
            kernel_level: false,
            policy_applied: false,
            seccomp_enabled: false,
            bind_ports_count: 0,
          } satisfies SandboxStatus
          break
        case `/api/v1/workspaces/${WORKSPACE}/delegation`:
          // Contracts: WorkspaceDelegation.yaml — the endpoint's own "200 with
          // an empty edges array when the workspace exists but has no
          // delegation configured"; revision per ConfigurationRevision.yaml
          // (lowercase-hex-64 pattern), default_depth minimum 0. `team` is the
          // roster the agent picker renders once the read is VALID (round 9:
          // a teamless graph left the expanded dropdown with zero options —
          // the picker no longer falls back to "showing all agents").
          body = {
            revision: '0'.repeat(64),
            workspace_id: WORKSPACE,
            edges: [],
            default_depth: 0,
            team: [AGENT_FIXTURE.id],
          } satisfies WorkspaceDelegation
          break
        case '/api/v1/sessions': body = { sessions: [] }; break
        case '/api/v1/version': body = { version: '0.1.1', build_sha: 'dev' } satisfies VersionResponse; break
        case '/api/v1/about':
          body = {
            version: '0.1.1', go_version: 'fixture', os: 'linux', arch: 'amd64',
            uptime: '0s', uptime_seconds: 0, pid: 1, preview_enabled: true,
            warmup_timeout_seconds: 60, frame_ancestors_fallback: false, device_pairing_enabled: false,
          } satisfies AboutResponse
          break
        default:
          unexpected.push(`GET ${path} (fixture answered {})`)
          body = {}
      }
    } else {
      unexpected.push(`${method} ${path}`)
      body = { error: `Unspecified fixture request: ${method} ${path}` } satisfies ErrorResponse
      status = 500
    }
    await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
  })
}

/** Capture the app's chat WebSocket (open on every screen — OmnipusRuntime-
 * Provider lives in AppShell) so the test can push server frames later. */
async function captureChatWebSocket(page: Page): Promise<{ current: WebSocketRoute | undefined }> {
  const socketRef: { current: WebSocketRoute | undefined } = { current: undefined }
  await page.routeWebSocket('**/api/v1/chat/ws', (socket) => {
    socketRef.current = socket
    // Idle transport edge (providers-toast precedent): never forward to a
    // server; client keepalive pings are tolerated without a reply.
    socket.onMessage(() => {})
  })
  return socketRef
}

/** Navigate to the calendar side panel (the calendar page route redirects to
 * this deep link) and wait for the real grid. */
async function openCalendarPanel(page: Page, origin: string): Promise<void> {
  await page.goto(`${origin}/#/workspaces/${WORKSPACE}/chat?panel=calendar`)
  // The document served must be the REAL embedded SPA. A binary built without
  // the built SPA (the stub trap: pkg/gateway/spa holds only assets/ until the
  // build output is copied in) answers "/" with http.FileServer's directory
  // listing via the SPA-routing fallback (pkg/gateway/embed.go::
  // newSPAHandlerFor) — gate rounds 2–3 produced exactly that page ("link
  // assets/"), and every later wait just timed out. The real index.html's
  // title (index.html:11) proves the real shell is in front of us.
  await expect(page).toHaveTitle(/Sovereign Control/, { timeout: 15_000 })
  await expect(page.getByTestId('calendar-grid')).toBeVisible()
}

/** Open the real event editor (CREATE mode) by clicking a time-grid slot —
 * CalendarScreen's handleDateClick opens CalendarEventSlideOver. */
async function openEventEditor(page: Page): Promise<Locator> {
  await page.locator('.fc-timegrid-slot-lane').nth(20).click()
  const sheet = page.getByRole('dialog', { name: 'New event' })
  await expect(sheet).toBeVisible()
  return sheet
}

/** The UAT defect's editor was mid-use, so its Save button was ENABLED — a
 * CREATE editor's Create stays disabled until title + agent + prompt exist
 * (CalendarEventSlideOver::saveDisabled), and elementFromPoint skips a
 * disabled button entirely (round 5 hit its parent div). Fill the minimum
 * real form BEFORE the pop-ups arrive, so both heads behave identically up
 * to the cover check. The agent option comes from the workspace team fixture
 * (core_team); Radix portals the option list outside the sheet DOM, hence
 * the page-scoped role query. */
async function fillEditorForm(page: Page, sheet: Locator): Promise<void> {
  await sheet.locator('#ces-title').fill('QA 1604 pop-up cover check')
  // The trigger shows its placeholder text (the form can carry more than one
  // combobox — the Repeat control — so a role query alone would be ambiguous).
  await sheet.getByText('Select an agent', { exact: true }).click()
  await page.getByRole('option', { name: 'QA Conversation Agent' }).click()
  await sheet.locator('#ces-prompt').fill('Run the pop-up cover check.')
}

/** Inject the two sticky pop-ups over the captured WebSocket (delivery only —
 * no visibility assertion; row (b)'s phone-width behaviour may legitimately
 * park the stack under the dialog layer until the editor closes). */
async function injectStickyPopups(socketRef: { current: WebSocketRoute | undefined }): Promise<void> {
  expect(socketRef.current, 'the chat WebSocket must be connected on the calendar panel').toBeDefined()
  for (const frame of stickyFailureFrames()) socketRef.current!.send(JSON.stringify(frame))
}

/** Inject the two sticky pop-ups and wait until both real pop-up cards painted. */
async function showStickyPopups(page: Page, socketRef: { current: WebSocketRoute | undefined }): Promise<void> {
  await injectStickyPopups(socketRef)
  await expect(page.locator(`[data-notification-popup="${POPUP_1}"]`)).toBeVisible()
  await expect(page.locator(`[data-notification-popup="${POPUP_2}"]`)).toBeVisible()
}

/** ONE real sticky error pop-up (same kind and delivery path as the pair
 * above), painted and returned — the single-pop-up state the Q1 phone rows
 * (b2, 1639-phone) reason about. */
async function showOneStickyPopup(page: Page, socketRef: { current: WebSocketRoute | undefined }): Promise<Locator> {
  expect(socketRef.current, 'the chat WebSocket must be connected on the calendar panel').toBeDefined()
  socketRef.current!.send(JSON.stringify(stickyFailureFrame(POPUP_1, 'sess-1604-1', 1, 'Task failed: nightly backup', 'The scheduled run failed with exit code 1. Open the run for the failure details.')))
  const popup = page.locator(`[data-notification-popup="${POPUP_1}"]`)
  await expect(popup, 'the error pop-up must be showing').toBeVisible()
  return popup
}

// In-page hit-test oracle (providers-toast's discipline): what owns the point
// at the button's centre? The expected answer — the button's own subtree —
// comes from the lead row, not from the implementation. The helpers run
// INSIDE the evaluate callback: Playwright serializes that callback into the
// page, where module-scope functions do not exist (round 4's ReferenceError).
async function hitTestOnce(target: Locator): Promise<{ x: number; y: number; ownsCentre: boolean; hit: string }> {
  return target.evaluate((node) => {
    const describeHitElement = (hit: Element): string => {
      const popupId = hit.closest('[data-notification-popup]')?.getAttribute('data-notification-popup')
      if (popupId) return `notification pop-up "${popupId}"`
      const testid = hit.getAttribute('data-testid')
      const text = hit.textContent?.trim().slice(0, 30)
      return `${hit.tagName.toLowerCase()}${testid ? `#${testid}` : ''}${text ? ` "${text}"` : ''}`
    }
    const rect = node.getBoundingClientRect()
    const x = rect.x + rect.width / 2
    const y = rect.y + rect.height / 2
    const hit = document.elementFromPoint(x, y)
    const owns = hit !== null && node.contains(hit)
    return {
      x: Math.round(x),
      y: Math.round(y),
      ownsCentre: owns,
      hit: hit === null ? 'nothing (no element at the point)' : describeHitElement(hit),
    }
  })
}

/** The SETTLED hit-test. A single frame's answer can misread a placement that
 * settles one frame later (transitions, z-order work applied after the cards
 * paint — the situation row (b) probes at phone width). Re-measure until two
 * rounds ~250 ms apart agree on the owner, which is the state a user's click
 * actually lands in; after 5 rounds return the last reading (the assertion
 * names what owned the point). */
async function hitTestCentre(target: Locator): Promise<{ x: number; y: number; ownsCentre: boolean; hit: string }> {
  let last = await hitTestOnce(target)
  for (let round = 0; round < 5; round++) {
    await target.page().waitForTimeout(250)
    const next = await hitTestOnce(target)
    if (next.hit === last.hit) return next
    last = next
  }
  return last
}

async function expectOwnsCentre(row: string, target: Locator): Promise<void> {
  const result = await hitTestCentre(target)
  expect(
    result.ownsCentre,
    `${row}: a pointer at the button's centre (${result.x},${result.y}) must reach the button itself; ` +
      `the element at that point was: ${result.hit}`,
  ).toBe(true)
}

/** Diagnostic-only evidence for a failed cover assertion: what the pop-up
 * host reports about its own placement at the moment of measurement. The
 * ASSERTIONS never read this — the oracle stays the lead's row (what owns
 * the point); this exists so a failure names its mechanism, not just its
 * geometry. */
async function attachPlacementState(page: Page, info: TestInfo, tag: string): Promise<void> {
  const state = await page.evaluate(() => {
    const host = document.querySelector('[data-placement]')
    return {
      placement: host?.getAttribute('data-placement') ?? '(no data-placement attribute — pre-fix host)',
      hostClass: host?.className ?? null,
      hostRect: host ? (() => { const r = host.getBoundingClientRect(); return { x: Math.round(r.x), y: Math.round(r.y), w: Math.round(r.width), h: Math.round(r.height) } })() : null,
      popupCount: document.querySelectorAll('[data-notification-popup]').length,
    }
  })
  await info.attach(`placement-${tag}`, { contentType: 'application/json', body: JSON.stringify(state, null, 1) })
}

/** Shared lifecycle: disposable gateway + fixtures, stopped on every exit. */
async function withFixtureGateway(page: Page, body: (origin: string, unexpected: string[]) => Promise<void>): Promise<void> {
  let gateway: GatewayHandle | undefined
  const unexpected: string[] = []
  const pageErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(error.message))
  try {
    gateway = await startGateway({
      port: await getFreePort(), skipOnboarding: true,
      fixtureConfig: { gateway: { host: '127.0.0.1' } },
    })
    await stubAppEdges(page, gateway.baseURL, unexpected)
    await body(gateway.baseURL, unexpected)
    expect(pageErrors, 'the real SPA must not crash').toEqual([])
  } finally {
    await page.close()
    if (gateway) {
      if (gateway.process.exitCode === null && gateway.process.signalCode === null) {
        const exited = once(gateway.process, 'exit')
        gateway.process.kill('SIGTERM')
        await exited
      }
      await stopGateway(gateway)
    }
  }
}

// providers-toast.spec.ts's viewport: the desktop-pointer geometry the UAT
// defect was recorded at (1280x900). hasTouch: true backs the Q1 record's
// "dismissed by touch" oracle (row 1639-phone taps the Dismiss control); the
// pointer rows (a–c) drive a real mouse; B2 drives real Save/Cancel taps.
test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 }, hasTouch: true })
test.describe.configure({ retries: 0 })

test('1280x900: sticky pop-ups never cover the open event editor’s Cancel and Create', async ({ page }, info) => {
  await withFixtureGateway(page, async (origin, unexpected) => {
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)
    const sheet = await openEventEditor(page)
    await fillEditorForm(page, sheet)
    const cancel = sheet.getByRole('button', { name: 'Cancel', exact: true })
    const create = sheet.getByRole('button', { name: 'Create', exact: true })
    await expect(cancel).toBeVisible()
    await expect(create, 'the create form must be valid before the pop-ups arrive (the UAT editor was mid-use)').toBeEnabled()

    // Two sticky pop-ups arrive while the editor is open (the UAT situation).
    await showStickyPopups(page, socketRef)

    // Row (a), covering pin: the editor's own buttons own their centres.
    await expectOwnsCentre('row (a) Cancel', cancel)
    await expectOwnsCentre('row (a) Create (Save)', create)
    await attachPlacementState(page, info, 'row-a')

    // Row (a), dismissal pin: each pop-up stays visible and its Dismiss works
    // WITHOUT closing the editor.
    const popup1 = page.locator(`[data-notification-popup="${POPUP_1}"]`)
    const popup2 = page.locator(`[data-notification-popup="${POPUP_2}"]`)
    // Guard + evidence before the click: if the card or its Dismiss control
    // vanished or went unclickable, this fails in seconds with the card's
    // DOM attached instead of a 120 s silent locator wait (round 6).
    await expect(popup1, 'popup 1 must still be present for its Dismiss step').toBeVisible()
    await info.attach('popup1-html', { contentType: 'text/html', body: await popup1.evaluate((node) => node.outerHTML) })
    // Dismiss is located by its aria-label ATTRIBUTE, the same mechanics the
    // pattern spec uses (tests/e2e/providers-toast.spec.ts:181). Round 7
    // proved getByRole('button', { name: 'Dismiss' }) never RESOLVES this
    // button in this Chromium/Playwright build (trace: one "waiting for
    // locator" line, then the 120 s timeout; the failure-time aria snapshot
    // renders the button present but nameless even though the DOM snapshot
    // carries aria-label="Dismiss"). The row's oracle is the behaviour —
    // Dismiss works — not which locator mechanic addresses the button.
    await popup1.locator('[aria-label="Dismiss"]').click()
    await expect(popup1).toBeHidden()
    await expect(popup2).toBeVisible()
    await expect(sheet, 'dismissing a pop-up must not close the editor').toBeVisible()
    await expect(cancel).toBeVisible()
    await popup2.locator('[aria-label="Dismiss"]').click()
    await expect(popup2).toBeHidden()
    await expect(sheet).toBeVisible()
    await expect(cancel).toBeVisible()

    // The UAT defect's exact action, now free: a real mouse click at Cancel's
    // position closes the editor.
    const box = await cancel.boundingBox()
    expect(box, 'the Cancel button must have a rendered bounding box').not.toBeNull()
    await page.mouse.click(box!.x + box!.width / 2, box!.y + box!.height / 2)
    await expect(cancel, 'clicking at the Cancel button’s position must close the editor').toBeHidden()

    await info.attach('unexpected-api-reads', { contentType: 'application/json', body: JSON.stringify([...new Set(unexpected)], null, 2) })
  })
})

test('390px: with the editor open Cancel stays reachable; pop-ups return after it closes', async ({ page }, info) => {
  await withFixtureGateway(page, async (origin, unexpected) => {
    await page.setViewportSize({ width: 390, height: 844 })
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)
    const sheet = await openEventEditor(page)
    await fillEditorForm(page, sheet)
    const cancel = sheet.getByRole('button', { name: 'Cancel', exact: true })
    await expect(cancel).toBeVisible()

    // Pop-ups fire while the editor is open. Their visibility WHILE the editor
    // is open is deliberately not asserted here: on phone width the fix may
    // legitimately park the stack under the dialog layer until the editor
    // closes — row (b) pins that Cancel is never covered, and that the
    // pop-ups come back.
    await injectStickyPopups(socketRef)

    // Row (b), covering pin: Cancel owns its centre at phone width too.
    await expectOwnsCentre('row (b) Cancel', cancel)
    await attachPlacementState(page, info, 'row-b')

    // Row (b): the editor closes by that same Cancel, and the pop-ups are
    // visible again afterwards.
    const box = await cancel.boundingBox()
    expect(box, 'the Cancel button must have a rendered bounding box').not.toBeNull()
    await page.mouse.click(box!.x + box!.width / 2, box!.y + box!.height / 2)
    await expect(cancel, 'clicking at the Cancel button’s position must close the editor').toBeHidden()
    await expect(sheet).toBeHidden()
    const popup1 = page.locator(`[data-notification-popup="${POPUP_1}"]`)
    const popup2 = page.locator(`[data-notification-popup="${POPUP_2}"]`)
    await expect(popup1, 'row (b): pop-ups must be visible again after the editor closed').toBeVisible()
    await expect(popup2).toBeVisible()

    await info.attach('unexpected-api-reads', { contentType: 'application/json', body: JSON.stringify([...new Set(unexpected)], null, 2) })
  })
})

test('1280x900, no dialog: the pop-up stack stays anchored bottom-right', async ({ page }) => {
  await withFixtureGateway(page, async (origin) => {
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)

    // Row (c): with no dialog open the stack sits exactly where the base put
    // it — anchored bottom-right with 16 px insets. (The lead's row pins the
    // stack's POSITION; card width is deliberately not pinned — round 4
    // measured the real cards at 336 px on BOTH heads, so a 384 px max-width
    // line was an implementation-derived over-reach, not an oracle.)
    await showStickyPopups(page, socketRef)
    const anchors = await page.evaluate(() => {
      const cards = [...document.querySelectorAll('[data-notification-popup]')] as HTMLElement[]
      const rects = cards.map((node) => node.getBoundingClientRect())
      return {
        right: Math.max(...rects.map((r) => r.right)),
        bottom: Math.max(...rects.map((r) => r.bottom)),
        width: innerWidth,
        height: innerHeight,
      }
    })
    expect(Math.abs(anchors.right - (anchors.width - 16)), `row (c): stack right edge must stay at viewport-16 (got ${anchors.right})`).toBeLessThanOrEqual(2)
    expect(Math.abs(anchors.bottom - (anchors.height - 16)), `row (c): stack bottom edge must stay at viewport-16 (got ${anchors.bottom})`).toBeLessThanOrEqual(2)
  })
})

test('390px (b2): with the editor open and an error pop-up showing, Cancel and Save take real taps', async ({ page }, info) => {
  // Oracle: the Q1 decision record (decisions/2026-12-06-ca-1604-popups-
  // phone-q1.md, CA key A, condition 3) — at phone width, with a pop-up
  // showing, the editor's Cancel and Save stay usable. Proven by REAL taps
  // at the buttons' positions, not by visibility alone. The pop-up is ONE
  // real sticky error card (showOneStickyPopup), not a fixture error.
  await withFixtureGateway(page, async (origin, unexpected) => {
    // CA 7 Dec B2 = A: only this expected create is a deterministic refusal.
    // POST /tasks documents a 400 ErrorResponse. Every other method/edge
    // retains stubAppEdges, including its loud 500 for unexpected writes.
    await page.route(`${origin}/api/v1/tasks`, async (route) => {
      if (route.request().method() !== 'POST') {
        await route.fallback()
        return
      }
      unexpected.push('POST /api/v1/tasks')
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'Task creation refused by the test fixture.' } satisfies ErrorResponse),
      })
    })
    await page.setViewportSize({ width: 390, height: 844 })
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)
    const sheet = await openEventEditor(page)
    await fillEditorForm(page, sheet)
    const cancel = sheet.getByRole('button', { name: 'Cancel', exact: true })
    const save = sheet.getByRole('button', { name: 'Create', exact: true })
    // TaskCreateRequest::criteria/dod and goal-entity-spec::US-7 require one
    // item in EACH list. An enabled Save alone is not a valid submission:
    // the a5 screenshot shows the real click landed and validation refused
    // the empty lists. Complete them before testing the pop-up interference.
    await sheet.getByRole('textbox', { name: 'What must be true when this is done?', exact: true }).fill('The cover check completes.')
    await sheet.getByRole('button', { name: 'Add criterion', exact: true }).nth(0).click()
    await sheet.getByRole('textbox', { name: 'Definition of Done item', exact: true }).fill('The cover check evidence is recorded.')
    await sheet.getByRole('button', { name: 'Add criterion', exact: true }).nth(1).click()
    await expect(sheet.getByText('The cover check completes.', { exact: true })).toBeVisible()
    await expect(sheet.getByText('The cover check evidence is recorded.', { exact: true })).toBeVisible()
    await expect(save, 'the filled form must enable Save (Create)').toBeEnabled()

    const popup = await showOneStickyPopup(page, socketRef)

    // Record condition 3: hit-testable with the pop-up SHOWING, not merely a
    // DOM-visible card hidden behind the sheet (the pre-Q1 2c build).
    await expectOwnsCentre('row (b2) Cancel', cancel)
    await expectOwnsCentre('row (b2) Save (Create)', save)
    await expectOwnsCentre('row (b2) pop-up showing over the sheet', popup)

    // Real touch #1 — Save (Create). Arm the exact response waiter first;
    // its 15 s ceiling matches the existing expect timeout, not a longer wait.
    // CA 7 Dec: Q1 forbids pop-up coverage, not disabled in-flight controls.
    const refusedSave = page.waitForResponse(
      (response) => response.url() === `${origin}/api/v1/tasks` && response.request().method() === 'POST',
      { timeout: 15_000 },
    )
    const saveBox = await save.boundingBox()
    expect(saveBox, 'the Save button must have a rendered bounding box').not.toBeNull()
    await page.touchscreen.tap(saveBox!.x + saveBox!.width / 2, saveBox!.y + saveBox!.height / 2)
    await expect.poll(() => unexpected.filter((line) => line.startsWith('POST ')), 'row (b2): the Save tap must land — exactly one creation POST must reach the fixture').toEqual(['POST /api/v1/tasks'])
    expect((await refusedSave).status(), 'row (b2): the expected task-create refusal must be HTTP 400').toBe(400)
    await expect(cancel, 'row (b2): Cancel must recover after the refused save').toBeEnabled()
    await expect(save, 'row (b2): Create must recover after the refused save').toBeEnabled()
    await expect.poll(() => unexpected.filter((line) => line.startsWith('POST ')), 'row (b2): after refusal and recovery there must still be exactly one creation POST').toEqual(['POST /api/v1/tasks'])
    await info.attach('b2-save-requests', { contentType: 'application/json', body: JSON.stringify(unexpected.filter((line) => line.startsWith('POST '))) })
    await info.attach('b2-save-click', { contentType: 'image/png', body: await page.screenshot() })

    await expect(page.locator(`[data-notification-popup="${POPUP_1}"]`), 'the error pop-up must still be showing for the Cancel tap').toBeVisible()

    // Real touch #2 — Cancel closes the editor, with the pop-up still showing.
    await expectOwnsCentre('row (b2) pop-up still showing for Cancel', popup)
    await expectOwnsCentre('row (b2) Cancel before its tap', cancel)
    const cancelBox = await cancel.boundingBox()
    expect(cancelBox, 'the Cancel button must have a rendered bounding box').not.toBeNull()
    await page.touchscreen.tap(cancelBox!.x + cancelBox!.width / 2, cancelBox!.y + cancelBox!.height / 2)
    await expect(cancel, 'row (b2): a real tap at Cancel’s position must close the editor').toBeHidden()

    await info.attach('unexpected-api-reads', { contentType: 'application/json', body: JSON.stringify([...new Set(unexpected)], null, 2) })
  })
})

test('390px (1639-phone): the error pop-up shows over the open sheet and dismisses by touch', async ({ page }, info) => {
  // Oracle: the Q1 decision record, condition 1 — a sticky error pop-up stays
  // visible OVER the open editor at phone width and can be dismissed by
  // touch. "Over" is proven by the file's hit-testing discipline at the
  // pop-up's own centre (a z-order occlusion that toBeVisible cannot see),
  // and "by touch" by tapping Dismiss (hasTouch context in test.use).
  await withFixtureGateway(page, async (origin, unexpected) => {
    await page.setViewportSize({ width: 390, height: 844 })
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)
    const sheet = await openEventEditor(page)
    const popup = await showOneStickyPopup(page, socketRef)

    await expect(sheet, 'the editor sheet must be open').toBeVisible()
    await expect(popup, 'row (1639-phone): the error pop-up must be visible with the sheet open').toBeVisible()
    await expectOwnsCentre('row (1639-phone) pop-up over the sheet', popup)

    await popup.locator('[aria-label="Dismiss"]').tap()
    await expect(popup, 'row (1639-phone): the pop-up must dismiss by touch').toBeHidden()
    await expect(sheet, 'dismissing the pop-up must not close the editor').toBeVisible()

    await info.attach('unexpected-api-reads', { contentType: 'application/json', body: JSON.stringify([...new Set(unexpected)], null, 2) })
  })
})
