/**
 * notifications-centre.spec.ts — T-31 (landing-1 core path): the §8.6 centre
 * journey against a REAL gateway (the embedded Go binary serves the real SPA;
 * only HTTP/WS process edges are fixture-scripted, exactly like
 * providers-toast.spec.ts).
 *
 * Scope here: entry (account menu → Notifications), the sheet with its rows,
 * the category filter with counts, §7.6 target navigation, per-row delete,
 * Clear all behind its D17 confirm-dialog, and the empty state. The T-31
 * two-tab and offline-delete-reconcile rows land with the feature's own e2e
 * widening; this journey pins the single-tab user path.
 *
 * RED: the §8.6 entry point does not exist yet (no account menu item), so the
 * journey gates there with a BLOCKED message; everything after the gate is
 * the GREEN-time path.
 *
 * Spec sources: §8.6 (centre UI, states, filter, row split, header actions,
 * focus), §7.6 (target navigation), §8.4 (snapshot), D17 (confirm-dialog).
 */

import { isDeepStrictEqual } from 'node:util'
import { expect, test, type Page } from '@playwright/test'
import { getFreePort, startGateway, stopGateway, type GatewayHandle } from './setup'
import type {
  AboutResponse,
  AppState,
  ErrorResponse,
  NotificationList,
  operations,
  ValidateTokenResponse,
  VersionResponse,
} from '../../src/lib/api/generated/openapi-types'

const CHAT_SESSION = 'sess-42'
const NEEDS_YOU_TITLE = 'Approval needed for checkout flow'
const TASK_TITLE = 'Nightly task failed'

// The shell only exists in a world with a workspace: with an empty list the
// `/#/` route renders DefaultWorkspaceRedirect's "No workspaces yet." branch
// (src/components/workspaces/DefaultWorkspaceRedirect.tsx) — no sidebar, so
// no account menu and no §8.6 entry to drive (found by the 2026-12-02 red3
// journey run). One workspace row, same required-shape convention as
// channel-routing.spec.ts::WS_REQUIRED.
const WORKSPACE = {
  id: 'ws-1',
  name: 'Centre Journey',
  status: 'active',
  core_team: ['mia'],
  task_count: 0,
  pinned: false,
  pin_order: 0,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
  // ConfigurationRevision is a 64-hex string (schemas.ts Workspace.revision).
  revision: 'a'.repeat(64),
}

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } })
test.describe.configure({ retries: 0 })

const SEEDED_LIST: NotificationList = {
  items: [
    {
      id: 'n-approval',
      type: 'approval_requested',
      category: 'needs_you',
      title: NEEDS_YOU_TITLE,
      body: 'An agent needs your decision.',
      severity: 'needs_you',
      read: false,
      created_at_ms: Date.now(),
      revision: 3,
      target: { screen: 'chat', session_id: CHAT_SESSION },
    },
    {
      id: 'n-task',
      type: 'task_failed',
      category: 'tasks_plans',
      title: TASK_TITLE,
      body: 'The run exited with an error.',
      severity: 'error',
      read: false,
      created_at_ms: Date.now() - 60_000,
      revision: 2,
      target: { screen: 'task', workspace_id: 'ws-1', task_id: 'task-9' },
    },
  ],
  unread_count: 2,
  revision: 3,
}

// §7.6: the chat target opens this session, whose page reads GET
// /sessions/{id}. The metadata-only SessionDetail is the spec's blessed
// minimal shape ("history_state.status = unavailable … routing and authorized
// live attach remain usable", openapi SessionDetail description) — the
// journey's §7.6 oracle is the navigation itself.
const SESSION_DETAIL = {
  session: {
    id: CHAT_SESSION,
    type: 'chat',
    agent_id: 'mia',
    title: NEEDS_YOU_TITLE,
    status: 'active',
    channel: 'web',
    updated_at: '2026-12-02T00:00:00Z',
    created_at: '2026-12-01T00:00:00Z',
    stats: { tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 0 },
    partitions: [],
    sessions: [],
  },
  // The SPA's session adapter (sessions.ts::normalizeSessionDetail) requires
  // reason AND message on an unavailable history — a metadata-only detail
  // without them is a protocol error.
  history_state: { status: 'unavailable', reason: 'index_missing', message: 'No stored history for this fixture session.' },
}

// Watch the real attach without forwarding the chat connection to the un-onboarded gateway.
async function observeChatAttachment(page: Page, origin: string, unexpectedEdges: string[]): Promise<() => boolean> {
  const chatSocketUrl = `${origin.replace(/^http/, 'ws')}/api/v1/chat/ws`
  const attach = { type: 'attach_session', session_id: CHAT_SESSION }
  const allowed = [
    { type: 'ping' },
    { type: 'chat_presence', session_id: CHAT_SESSION, watching: true },
    { type: 'chat_presence', session_id: CHAT_SESSION, watching: false },
  ]
  let attached = false
  await page.routeWebSocket(() => true, async (socket) => {
    if (socket.url() !== chatSocketUrl) {
      unexpectedEdges.push(`unexpected WebSocket address: ${socket.url()}`)
      await socket.close()
      return
    }
    socket.onMessage((message) => {
      let frame: unknown
      if (typeof message === 'string') {
        try {
          frame = JSON.parse(message)
        } catch {
          unexpectedEdges.push(`unexpected WebSocket send: ${message}`)
          return
        }
      }
      if (isDeepStrictEqual(frame, attach)) {
        attached = true
        return
      }
      if (allowed.some((expected) => isDeepStrictEqual(frame, expected))) return
      unexpectedEdges.push(`unexpected WebSocket send: ${String(message)}`)
    })
  })
  return () => attached
}

// §8.6: opening a centre entry marks it read — POST /notifications/{id}/read
// (src/lib/api/system.ts::markNotificationRead) and
// POST /notifications/read-all (markAllNotificationsRead) are the wire paths
// the fixture must answer (W13a/b, fe report: the fallback 500 made the
// post-navigation re-open impossible).

test('the notification centre: entry, filter, navigation, delete, clear all', async ({ page }) => {
  let gateway: GatewayHandle | undefined
  const unexpectedEdges: string[] = []
  const deletes: Array<{ method: string; path: string }> = []
  try {
    gateway = await startGateway({
      port: await getFreePort(),
      skipOnboarding: true,
      fixtureConfig: { gateway: { host: '127.0.0.1' } },
    })
    const origin = gateway.baseURL
    await page.context().addCookies([{ name: 'csrf', value: 'centre-journey-fixture', url: origin }])

    const chatAttached = await observeChatAttachment(page, origin, unexpectedEdges)

    await page.route('**/*', async (route) => {
      const request = route.request()
      const url = new URL(request.url())
      const path = url.pathname
      const method = request.method()
      if (url.origin !== origin) {
        unexpectedEdges.push(`${method} external origin ${url.origin}`)
        await route.abort('blockedbyclient')
        return
      }
      if (!path.startsWith('/api/')) {
        await route.continue() // Real Go-embedded index, scripts, styles, fonts.
        return
      }
      let body: unknown
      let status = 200
      if (method === 'GET' && path === '/api/v1/notifications') {
        body = SEEDED_LIST
      } else if (method === 'POST' && path === '/api/v1/notifications/read-all') {
        for (const entry of SEEDED_LIST.items) entry.read = true
        SEEDED_LIST.unread_count = 0
        status = 204
        body = ''
      } else if (method === 'POST' && /^\/api\/v1\/notifications\/[^/]+\/read$/.test(path)) {
        // §8.6: opening a centre entry marks it read (§7.3 POST /{id}/read).
        const id = path.split('/')[4]
        const entry = SEEDED_LIST.items.find((n) => n.id === id)
        if (entry && !entry.read) {
          entry.read = true
          SEEDED_LIST.unread_count -= 1
        }
        status = 204
        body = ''
      } else if (method === 'DELETE' && path === `/api/v1/notifications/n-task`) {
        deletes.push({ method, path })
        SEEDED_LIST.items = SEEDED_LIST.items.filter((n) => n.id !== 'n-task')
        SEEDED_LIST.unread_count = 1
        SEEDED_LIST.revision = 4
        status = 204
        body = ''
      } else if (method === 'DELETE' && path === '/api/v1/notifications') {
        deletes.push({ method, path })
        SEEDED_LIST.items = []
        SEEDED_LIST.unread_count = 0
        SEEDED_LIST.revision = 5
        status = 204
        body = ''
      } else if (method === 'GET' && url.href === `${origin}/api/v1/agents/mia/activity-runs`) {
        body = [] satisfies operations['listAgentActivityRuns']['responses'][200]['content']['application/json']
      } else if (method === 'GET') {
        switch (path) {
          case '/api/v1/auth/validate':
            body = { username: 'admin' } satisfies ValidateTokenResponse
            break
          case '/api/v1/state':
            body = { onboarding_complete: true, identity: { mode: 'platform', edition: 'hosted', signed_in: true } } satisfies AppState
            break
          case '/api/v1/agents':
          case '/api/v1/tasks':
          case '/api/v1/skills':
            body = []
            break
          case '/api/v1/workspaces':
            body = [WORKSPACE]
            break
          case `/api/v1/workspaces/${WORKSPACE.id}`:
            body = WORKSPACE
            break
          case `/api/v1/sessions/${CHAT_SESSION}`:
            body = SESSION_DETAIL
            break
          case '/api/v1/sessions':
            body = { sessions: [] }
            break
          case '/api/v1/activity':
            body = { events: [] }
            break
          case '/api/v1/performance':
            body = {}
            break
          case '/api/v1/version':
            body = { version: '0.1.1', build_sha: 'dev' } satisfies VersionResponse
            break
          case '/api/v1/about':
            body = {
              version: '0.1.1', go_version: 'fixture', os: 'linux', arch: 'amd64',
              uptime: '0s', uptime_seconds: 0, pid: 1, preview_enabled: true,
              warmup_timeout_seconds: 60, frame_ancestors_fallback: false, device_pairing_enabled: false,
            } satisfies AboutResponse
            break
          case '/api/v1/gateway/god-mode':
            body = { enabled: false, persisted: false, supported: true, available: true }
            break
          case '/api/v1/providers':
            // The shell reads the providers list on mount — a known edge
            // (W13c), not an unexpected one.
            body = []
            break
          case `/api/v1/workspaces/${WORKSPACE.id}/rooms`:
            // The workspace screen reads its rooms list on mount (Room[]).
            body = []
            break
          case '/api/v1/providers/catalog':
            // The shell's composer/picker reads the registry catalog on mount
            // (fetchProvidersCatalog, ProvidersCatalog schema — seen 3× in the
            // red5 run 6). Minimal schema-valid document; nothing here is
            // notification behaviour.
            body = {
              schema_version: '2.0.0',
              version: 'v2026.12.2',
              updated_at: '2026-12-01T00:00:00Z',
              source: 'journey-fixture',
              default_resize_limits: { long_edge_px: 2048, max_bytes: 10_485_760 },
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
            }
            break
          case '/api/v1/security/sandbox-status':
            // The app layout reads the sandbox status on mount (SandboxStatus
            // schema, src/lib/api/security.ts) — the five required fields and
            // nothing notification-related.
            body = { backend: 'none', available: false, kernel_level: false, policy_applied: false, seccomp_enabled: false, bind_ports_count: 0 }
            break
          case '/api/v1/commands':
            // The slash palette prefetches the surface commands on mount
            // (fetchCommands, tolerant per-item parse — an empty list is valid).
            body = []
            break
          default:
            unexpectedEdges.push(`${method} ${path}`)
        }
      } else {
        unexpectedEdges.push(`${method} ${path}`)
      }
      if (body === undefined) {
        body = { error: `Unspecified fixture request: ${method} ${path}` } satisfies ErrorResponse
        status = 500
      }
      await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
    })

    await page.goto(`${origin}/#/`)

    // §8.6 entry: account menu → Notifications — the way a person opens it
    // (CHECK C1-13). The sidebar starts closed (overlay) at this viewport, so
    // the hamburger comes first; on some pages it is already open. Both steps
    // auto-wait with bounded timeouts: a not-yet-mounted banner is waited
    // for, never skipped (an isVisible() pre-check raced the SPA mount).
    const openCentre = async (why: string) => {
      const menuButton = page.getByRole('button', { name: 'Open user menu' })
      const showSidebar = page.getByRole('button', { name: 'Show sidebar' })
      try {
        await menuButton.click({ timeout: 3_000 })
      } catch {
        await showSidebar.click({ timeout: 10_000 })
        await menuButton.click({ timeout: 10_000 })
      }
      await expect(
        page.getByRole('menuitem', { name: 'Notifications' }),
        `BLOCKED: §8.6 centre entry not implemented — no account menu offers "Notifications" (${why})`,
      ).toBeVisible({ timeout: 5_000 })
      await page.getByRole('menuitem', { name: 'Notifications' }).click()
    }
    await openCentre('entry')

    // ── The sheet with the seeded rows ─────────────────────────────────────
    const sheet = page.getByRole('dialog', { name: 'Notifications' })
    await expect(sheet, 'BLOCKED: §8.6 sheet not implemented').toBeVisible({ timeout: 5_000 })
    await expect(sheet.getByText(NEEDS_YOU_TITLE)).toBeVisible()
    await expect(sheet.getByText(TASK_TITLE)).toBeVisible()

    // ── §8.6 filter with counts ──────────────────────────────────────────────
    const needsYou = sheet.getByRole('button', { name: /Needs you/ })
    await expect(needsYou, 'BLOCKED: §8.6 filter not implemented').toBeVisible({ timeout: 5_000 })
    await expect(needsYou).toContainText('1')
    await expect(sheet.getByRole('button', { name: /Tasks & plans/ })).toContainText('1')
    await needsYou.click()
    await expect(sheet.getByText(TASK_TITLE), 'the filter narrows to the category').toBeHidden()

    // ── §7.6 navigation from a chat target ──────────────────────────────────
    await sheet.getByText(NEEDS_YOU_TITLE).click()
    await page.waitForURL(new RegExp(`/sessions/${CHAT_SESSION}`))
    await expect.poll(chatAttached, {
      timeout: 10_000,
      message: `The notification chat ${CHAT_SESSION} did not send attach_session before going back`,
    }).toBe(true)

    // ── Re-open; delete one row (§8.6 row split) ────────────────────────────
    // The session page is the fullscreen chat layout: it has no sidebar and
    // no account menu (found by the red5 centre run — the run-1 timeout at
    // this step was the same surface, not a missing server route). The person
    // goes back to the workspace the way they came, then opens the centre
    // through the menu again.
    await page.goBack()
    await page.waitForURL(new RegExp(`/workspaces/${WORKSPACE.id}`))
    await openCentre('re-open after §7.6 navigation')
    await expect(sheet).toBeVisible()
    const deleteRow = sheet.getByRole('button', { name: `Delete notification: ${TASK_TITLE}` })
    await expect(deleteRow, 'BLOCKED: §8.6 row split not implemented').toBeVisible({ timeout: 5_000 })
    await deleteRow.click()
    await expect(sheet.getByText(TASK_TITLE), 'the row is gone after its delete').toBeHidden()

    // ── Clear all behind its D17 confirm-dialog ─────────────────────────────
    await sheet.getByRole('button', { name: 'Clear all' }).click()
    const confirm = page.getByRole('alertdialog')
    await expect(confirm, 'BLOCKED: D17 not implemented — Clear all must ask first').toBeVisible({ timeout: 5_000 })
    await confirm.locator('[data-confirm-dialog-action]').click()
    await expect(sheet.getByText('No notifications')).toBeVisible()

    // Both real REST mutations reached the gateway through the UI.
    expect(deletes.some((d) => d.path === '/api/v1/notifications/n-task'), 'the row delete fired').toBe(true)
    expect(deletes.some((d) => d.path === '/api/v1/notifications'), 'the clear-all fired').toBe(true)
    expect(unexpectedEdges, 'no unexpected network edge').toEqual([])

    // ── Escape closes; focus returns to the menu button (§8.6, CHECK C1-11) ──
    await page.keyboard.press('Escape')
    await expect(sheet).toBeHidden()
    await expect(
      page.getByRole('button', { name: 'Open user menu' }),
      '§8.6: Escape returns focus to the menu button',
    ).toBeFocused()
  } finally {
    if (gateway) await stopGateway(gateway)
  }
})
