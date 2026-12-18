// #1604 H5 — a sticky error pop-up must never cover the chat composer's
// enabled Send button (CA ruling 242, decisions/2026-12-05-ca-1604-l1-sticky-
// popups.md; Mac hands-on H5 FAIL, commit 5525cc70; validator evidence
// run-f73ca023-20261210/validator/H4-H5-addendum-measurements.json: at 390x844,
// no dialog, one sticky task_failed card at host placement `default` sat at
// x=14 y=724 362x106 and the enabled Send's centre hit the card's
// DIV[role=alert]).
//
// Rows (oracle = ruling 242's RED line, never the fix code):
//   h5-a) 390 px, no dialog, composer with a draft (Send enabled), one sticky
//         error pop-up showing: a pointer at Send's centre reaches Send
//         (elementFromPoint, settled), AND the card stays visible and its
//         Dismiss works by touch.
//   h5-b) 1280x900, no dialog: the stack stays anchored bottom-right (16 px
//         insets), regression guard for "desktop default unchanged when the
//         composer does not overlap". The composer geometry is asserted as a
//         precondition so the guard cannot pass for the wrong reason.
//
// RED/GREEN contract on base f73ca023: h5-a FAILS (the card owns Send's
// centre); h5-b PASSES (protects existing behaviour).
//
// Fixture, helpers and delivery path are the frozen sibling spec's
// (popup-dialog-cover.spec.ts, copied, not imported: importing would register
// its tests here). Like that spec, only HTTP/WS process edges are scripted;
// the pop-up is a real `notification_created` wire frame over the chat
// WebSocket. The frozen spec and config are unchanged; the frozen config's
// testMatch names only the sibling file, so this file is run with its own
// config (playwright.composer.config.ts, same settings) — see the report.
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
const MAIN_SESSION = 'sess-1604-main'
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
  // Plain chat entry (no side panel) needs the team's main session to resolve,
  // else the composer is off ("This chat is unavailable right now").
  member_configs: { [AGENT_FIXTURE.id]: { main_session_id: MAIN_SESSION } },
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
/** Frames the SPA sent over the scripted chat WebSocket (diagnostic evidence only). */
const clientFrames: string[] = []

async function captureChatWebSocket(page: Page): Promise<{ current: WebSocketRoute | undefined }> {
  const socketRef: { current: WebSocketRoute | undefined } = { current: undefined }
  await page.routeWebSocket('**/api/v1/chat/ws', (socket) => {
    socketRef.current = socket
    // The first application frame decides the socket's send capability (src/lib/ws.ts
    // classifyFirstFrame); a real gateway opens with server_capabilities. Without it the
    // SPA marks the engine 'unsupported' and the composer shows the version banner.
    socket.send(JSON.stringify({ type: 'server_capabilities', send_origin: true }))
    // Idle transport edge (providers-toast precedent): never forward to a
    // server; client keepalive pings are tolerated without a reply.
    socket.onMessage((message) => {
      const text = String(message)
      clientFrames.push(text)
      // Minimal server edge for the plain chat: confirm the session attach so
      // the composer leaves its replay state (no history, live only).
      try {
        const frame = JSON.parse(text) as { type?: string; session_id?: string }
        if (frame.type === 'attach_session' && frame.session_id) {
          socket.send(JSON.stringify({ type: 'catch_up_complete', session_id: frame.session_id, seq: 1, boot_id: 'h5-fixture-boot', mode: 'live_only' }))
        }
      } catch {
        // Non-JSON client frames (keepalive pings) need no reply.
      }
    })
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

/** The chat screen itself (no side panel, no dialog), with a real draft typed
 * so the composer's Send is ENABLED — H5's exact state (the validator's draft
 * was unsent text; a disabled Send is skipped by elementFromPoint). */
async function openChatWithDraft(page: Page, origin: string, info: TestInfo, unexpected: string[]): Promise<{ input: Locator; send: Locator }> {
  await page.goto(`${origin}/#/workspaces/${WORKSPACE}/chat`)
  await expect(page).toHaveTitle(/Sovereign Control/, { timeout: 15_000 })
  const input = page.locator('textarea[aria-label="Message input"]')
  await expect(input, 'the chat composer must render').toBeVisible()
  try {
    await expect(input, 'the composer must be enabled (connected, session ready)').toBeEnabled()
  } catch (error) {
    const wsStates = await page.evaluate(() => ((window as unknown as { __ws_instances?: WebSocket[] }).__ws_instances ?? []).map((ws) => ws.readyState))
    await info.attach('composer-disabled-diagnostic', { contentType: 'application/json', body: JSON.stringify({ clientFrames, wsStates, url: page.url(), body: (await page.locator('body').innerText()).slice(0, 1500) }, null, 1) })
    const bodyText = (await page.locator('body').innerText()).replace(/\s+/g, ' ').slice(0, 600)
    throw new Error(`composer disabled; client frames sent: ${JSON.stringify(clientFrames)}; ws readyStates: ${JSON.stringify(wsStates)}; unexpected edges: ${JSON.stringify([...new Set(unexpected)])}; page text: ${bodyText}`, { cause: error })
  }
  await info.attach('chat-client-frames', { contentType: 'application/json', body: JSON.stringify(clientFrames) })
  await input.fill('H5 unsent draft')
  const send = page.getByTestId('chat-send')
  await expect(send, 'the draft must enable Send (H5 is about the ENABLED Send)').toBeEnabled()
  await expect(page.locator('[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"]'), 'H5 is the no-dialog state').toHaveCount(0)
  return { input, send }
}

test('390px (h5-a): no dialog, enabled Send and a sticky error pop-up — Send is hit-testable and the card dismisses by touch', async ({ page }, info) => {
  await withFixtureGateway(page, async (origin, unexpected) => {
    await page.setViewportSize({ width: 390, height: 844 })
    const socketRef = await captureChatWebSocket(page)
    const { send } = await openChatWithDraft(page, origin, info, unexpected)
    const popup = await showOneStickyPopup(page, socketRef)
    await attachPlacementState(page, info, 'h5-a')
    await info.attach('h5-a-before', { contentType: 'image/png', body: await page.screenshot() })

    // Covering pin (soft: the remaining pins still run on the RED head, so one
    // run reports the whole row). What owns the point at Send's centre?
    const sendHit = await hitTestCentre(send)
    const popupBox = await popup.boundingBox()
    const sendBox = await send.boundingBox()
    await info.attach('h5-a-geometry', {
      contentType: 'application/json',
      body: JSON.stringify({ sendCentre: { x: sendHit.x, y: sendHit.y }, elementAtSendCentre: sendHit.hit, send: sendBox, popup: popupBox }, null, 1),
    })
    expect.soft(
      sendHit.ownsCentre,
      `h5-a: a pointer at the enabled Send button's centre (${sendHit.x},${sendHit.y}) must reach Send; ` +
        `the element at that point was: ${sendHit.hit} (pop-up card box ${JSON.stringify(popupBox)}, Send box ${JSON.stringify(sendBox)})`,
    ).toBe(true)

    // The pop-up is moved, never removed: still visible and on top (readable).
    await expect.soft(popup, 'h5-a: the error pop-up card must stay visible').toBeVisible()
    await expectOwnsCentre('h5-a pop-up card (still on top, readable)', popup)

    // Dismissal by touch.
    await popup.locator('[aria-label="Dismiss"]').tap()
    await expect(popup, 'h5-a: the pop-up must dismiss by touch').toBeHidden()

    await info.attach('unexpected-api-reads', { contentType: 'application/json', body: JSON.stringify([...new Set(unexpected)], null, 2) })
  })
})

test('1280x900 (h5-b), no dialog and a composer that does not overlap: the pop-up stack stays anchored bottom-right', async ({ page }, info) => {
  await withFixtureGateway(page, async (origin) => {
    const socketRef = await captureChatWebSocket(page)
    await openCalendarPanel(page, origin)
    const input = page.locator('textarea[aria-label="Message input"]')
    await expect(input, 'the chat composer must render beside the calendar panel').toBeVisible()
    await showStickyPopups(page, socketRef)

    const geometry = await page.evaluate(() => {
      const cards = [...document.querySelectorAll('[data-notification-popup]')] as HTMLElement[]
      const rects = cards.map((node) => node.getBoundingClientRect())
      const stack = {
        left: Math.min(...rects.map((r) => r.left)),
        top: Math.min(...rects.map((r) => r.top)),
        right: Math.max(...rects.map((r) => r.right)),
        bottom: Math.max(...rects.map((r) => r.bottom)),
      }
      const composer = document.querySelector('textarea[aria-label="Message input"]')?.closest('form')?.getBoundingClientRect()
      const overlap = composer
        ? composer.left < stack.right && composer.right > stack.left && composer.top < stack.bottom && composer.bottom > stack.top
        : null
      return { stack, composer: composer ? { left: composer.left, top: composer.top, right: composer.right, bottom: composer.bottom } : null, overlap, width: innerWidth, height: innerHeight }
    })
    await info.attach('h5-b-geometry', { contentType: 'application/json', body: JSON.stringify(geometry, null, 1) })
    // Precondition: this row protects the NO-overlap case only. If the layout
    // ever puts the composer under the corner, this row says so instead of
    // silently pinning a position the ruling allows to change.
    expect(geometry.composer, 'h5-b precondition: the composer form must be found').not.toBeNull()
    expect(geometry.overlap, `h5-b precondition: the composer must not overlap the pop-up stack ${JSON.stringify(geometry)}`).toBe(false)

    expect(Math.abs(geometry.stack.right - (geometry.width - 16)), `h5-b: stack right edge must stay at viewport-16 (got ${geometry.stack.right})`).toBeLessThanOrEqual(2)
    expect(Math.abs(geometry.stack.bottom - (geometry.height - 16)), `h5-b: stack bottom edge must stay at viewport-16 (got ${geometry.stack.bottom})`).toBeLessThanOrEqual(2)
  })
})
