/**
 * notifications-popups.spec.ts — the §10.1 pop-up journey (T-21's e2e half)
 * against a REAL gateway: the SPA runs as served by the embedded Go binary;
 * only the HTTP/WS process edges are fixture-scripted (startGateway +
 * page.routeWebSocket, same pattern as providers-toast.spec.ts).
 *
 * Scope here: a created frame with popup:true shows in the host, Dismiss
 * removes it, a popup:false entry never pops, and an error pop-up is sticky
 * (no timeout). The D70 open-chat suppression and the cap/"+N more" flows are
 * pinned at the component level (src/components/ui/popupHost.test.tsx, O-6
 * "tests pin the function") and land in T-32's needs-you journey.
 *
 * RED: the §10.1 host does not exist yet, so the journey gates on the first
 * pop-up with a BLOCKED message; everything after the gate is the GREEN-time
 * path.
 *
 * Spec sources: §10.1 (source, host, duration, accessibility, actions, D39),
 * §7.2 (the created frame), N3/D30 (needs-you always pops, outside the open
 * chat).
 */

import { expect, test } from '@playwright/test'
import { getFreePort, startGateway, stopGateway, type GatewayHandle } from './setup'
import type { AboutResponse, AppState, ErrorResponse, NotificationList, ValidateTokenResponse, VersionResponse } from '../../src/lib/api/generated/openapi-types'
import type { NotificationCreatedFrame } from '../../src/lib/api/generated/asyncapi-types'

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } })
test.describe.configure({ retries: 0 })

const NEEDS_YOU_TITLE = 'Approval needed for checkout flow'
const QUIET_TITLE = 'Silent entry — must not pop'
const ERROR_TITLE = 'Nightly schedule failed'

function createdFrame(id: string, over: {
  type: string
  category: string
  title: string
  severity: string
  popup: boolean
  target: unknown
}): string {
  // Frozen §7.2 notification_created shape; every field is required by the
  // generated frame schema the SPA validates against (parseFrameSafe).
  const frame: NotificationCreatedFrame = {
    type: 'notification_created',
    popup: over.popup,
    notification: {
      id,
      type: over.type,
      category: over.category,
      title: over.title,
      body: 'A body line.',
      severity: over.severity,
      read: false,
      created_at_ms: Date.now(),
      revision: 1,
      target: over.target,
    } as NotificationCreatedFrame['notification'],
  }
  return JSON.stringify(frame)
}

test('pop-ups: show on created, Dismiss, no pop without popup:true, sticky errors', async ({ page }) => {
  let gateway: GatewayHandle | undefined
  // The WebSocket route installs the sender; the const wrapper below carries
  // its own SETUP guard so call sites never need narrowing games.
  let pushRaw: ((message: string) => void) | null = null
  const push = (message: string): void => {
    if (!pushRaw) throw new Error('SETUP: the WebSocket edge was not installed')
    pushRaw(message)
  }
  const unexpectedEdges: string[] = []
  const clientSent: string[] = []
  try {
    gateway = await startGateway({
      port: await getFreePort(),
      skipOnboarding: true,
      fixtureConfig: { gateway: { host: '127.0.0.1' } },
    })
    const origin = gateway.baseURL
    await page.context().addCookies([{ name: 'csrf', value: 'popup-journey-fixture', url: origin }])

    await page.routeWebSocket(url => url.pathname === '/api/v1/chat/ws', (socket) => {
      // Transport edge: never forward to a server. The client's frames are
      // recorded (a D39 action must never send an approval from the pop-up);
      // pings keep the connection alive, everything else is unexpected.
      pushRaw = (message: string) => socket.send(message)
      socket.onMessage((message) => {
        clientSent.push(String(message))
      })
    })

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
      if (method === 'GET') {
        switch (path) {
          case '/api/v1/auth/validate':
            body = { username: 'admin' } satisfies ValidateTokenResponse
            break
          case '/api/v1/state':
            body = { onboarding_complete: true, identity: { mode: 'platform', edition: 'hosted', signed_in: true } } satisfies AppState
            break
          case '/api/v1/notifications':
            body = { items: [], unread_count: 0, revision: 0 } satisfies NotificationList
            break
          case '/api/v1/agents':
          case '/api/v1/tasks':
          case '/api/v1/workspaces':
          case '/api/v1/skills':
            body = []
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
            // W13(c): the shell reads the providers list on mount (the same
            // request the base shell already made); it is a known edge, not
            // an unexpected one.
            body = []
            break
          case '/api/v1/providers/catalog':
            // Shell-mounted catalog read (fetchProvidersCatalog,
            // ProvidersCatalog schema) — observed on the same AppShell mount
            // in the red5 centre journey. Minimal schema-valid document.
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
            // App-layout sandbox status read (SandboxStatus schema,
            // src/lib/api/security.ts) — same shell mount evidence.
            body = { backend: 'none', available: false, kernel_level: false, policy_applied: false, seccomp_enabled: false, bind_ports_count: 0 }
            break
          case '/api/v1/commands':
            // Slash-palette prefetch (fetchCommands, tolerant per-item parse).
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
    // Item 5 (red6): wait on the real signal, not a clock. `pushRaw` is set
    // when the app CONSTRUCTS its chat WebSocket (the route handler runs);
    // ws.ts installs its message handler synchronously with that
    // construction, and Playwright's route socket forces itself open on the
    // first mock send — so from this point every push below is delivered.
    // Under pod load the app has taken ~25 s to boot; 30 s is the gate.
    const connectedDeadline = Date.now() + 30_000
    while (pushRaw === null) {
      if (Date.now() > connectedDeadline) {
        throw new Error('BLOCKED: the app never constructed its chat WebSocket within 30 s — boot did not reach the connection')
      }
      await page.waitForTimeout(250)
    }

    // ── §10.1: a created frame with popup:true pops up ──────────────────────
    push(createdFrame('j-need', {
      type: 'approval_requested', category: 'needs_you', title: NEEDS_YOU_TITLE,
      severity: 'needs_you', popup: true, target: { screen: 'chat', session_id: 'sess-42' },
    }))
    const popup = page.getByRole('alert').filter({ hasText: NEEDS_YOU_TITLE })
    await expect(
      popup,
      'BLOCKED: §10.1 pop-up host not implemented — a created frame with popup:true must show',
    ).toBeVisible({ timeout: 5_000 })

    // §10.1: close (×) with the accessible name "Dismiss".
    await popup.getByRole('button', { name: 'Dismiss' }).click()
    await expect(popup).toBeHidden()

    // ── §10.1 Source: popup:false never pops ────────────────────────────────
    push(createdFrame('j-quiet', {
      type: 'task_finished', category: 'tasks_plans', title: QUIET_TITLE,
      severity: 'success', popup: false, target: { screen: 'task', workspace_id: 'ws-1', task_id: 'task-9' },
    }))
    await page.waitForTimeout(1_000)
    const quiet = page.getByRole('alert').filter({ hasText: QUIET_TITLE })
    await expect(quiet).toHaveCount(0)

    // ── §10.1 Duration: error is sticky — no timeout dismisses it ───────────
    push(createdFrame('j-error', {
      type: 'schedule_failed', category: 'tasks_plans', title: ERROR_TITLE,
      severity: 'error', popup: true, target: { screen: 'task', workspace_id: 'ws-1', task_id: 'task-9' },
    }))
    const errorPopup = page.getByRole('alert').filter({ hasText: ERROR_TITLE })
    await expect(
      errorPopup,
      'BLOCKED: §10.1 pop-up host not implemented — the error pop-up must show',
    ).toBeVisible({ timeout: 5_000 })
    await page.waitForTimeout(11_000) // longer than the 10,000 ms warning window
    await expect(errorPopup, '§10.1: error stays until dismissed or handled').toBeVisible()
    await errorPopup.getByRole('button', { name: 'Dismiss' }).click()
    await expect(errorPopup).toBeHidden()

    // D39: nothing was ever sent from the pop-up (no approve in place).
    expect(
      clientSent.some((m) => m.includes('approve') || m.includes('respond')),
      'D39: the pop-up never approves or denies in place',
    ).toBe(false)
    expect(unexpectedEdges, 'no unexpected network edge').toEqual([])
  } finally {
    if (gateway) await stopGateway(gateway)
  }
})
