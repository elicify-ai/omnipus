/**
 * notifications-preferences.spec.ts — T-33 (landing-1 core path): the §9.3
 * preferences journey against a REAL gateway (embedded Go binary serves the
 * real SPA; HTTP edges fixture-scripted, same pattern as providers-toast).
 *
 * Scope here: Profile → Notifications exists (a region below Chat display;
 * clarified 2026-12-02 — NOT a Settings tab, #1519 FR-001 keeps Settings at
 * 12 sections), the 11 landing-1 kinds render as Notify me / Also pop up
 * rows, the three Needs-you rows are locked with their copy, flipping an
 * unlocked switch auto-saves (PATCH carries base_revision) and ends at
 * "Saved", and the workspace Settings tab offers the per-field "Use global ·
 * On · Off" tri-state for this workspace. The unreadable-file and
 * 409-conflict flows are pinned at the component level
 * (src/components/settings/NotificationsSection.saveflow.test.tsx).
 *
 * Spec sources: §9.3 (UI + states, line 868 as clarified), §9.1 (locks,
 * disable rule), §7.3 (PATCH protocol), §1.6 (only the 11 produced kinds),
 * R-PREF-2.
 */

import { expect, test } from '@playwright/test'
import { getFreePort, startGateway, stopGateway, type GatewayHandle } from './setup'
import type { AboutResponse, AppState, ErrorResponse, ValidateTokenResponse, VersionResponse, Workspace } from '../../src/lib/api/generated/openapi-types'

test.use({ storageState: { cookies: [], origins: [] }, viewport: { width: 1280, height: 900 } })
test.describe.configure({ retries: 0 })

const WORKSPACE_ID = 'ws-journey-001'

// §6 landing-1 defaults, §9.1 locks — the payload the GET returns.
function preferencesPayload() {
  const kinds: Array<{ kind: string; category: string; notify: boolean; popup: boolean; locked: boolean; workspace_overridable: boolean }> = [
    { kind: 'approval_requested', category: 'needs_you', notify: true, popup: true, locked: true, workspace_overridable: true },
    { kind: 'question_asked', category: 'needs_you', notify: true, popup: true, locked: true, workspace_overridable: true },
    { kind: 'goal_paused', category: 'needs_you', notify: true, popup: true, locked: true, workspace_overridable: true },
    { kind: 'task_started', category: 'tasks_plans', notify: false, popup: false, locked: false, workspace_overridable: true },
    { kind: 'task_finished', category: 'tasks_plans', notify: false, popup: false, locked: false, workspace_overridable: true },
    { kind: 'task_failed', category: 'tasks_plans', notify: true, popup: true, locked: false, workspace_overridable: true },
    { kind: 'schedule_finished', category: 'tasks_plans', notify: true, popup: true, locked: false, workspace_overridable: true },
    { kind: 'schedule_failed', category: 'tasks_plans', notify: true, popup: true, locked: false, workspace_overridable: true },
    { kind: 'goal_reached', category: 'tasks_plans', notify: false, popup: false, locked: false, workspace_overridable: true },
    { kind: 'goal_given_up', category: 'tasks_plans', notify: false, popup: false, locked: false, workspace_overridable: true },
    { kind: 'knowledge_drift', category: 'system_wide', notify: true, popup: false, locked: false, workspace_overridable: false },
  ]
  const globalPrefs: Record<string, { notify: boolean; popup: boolean }> = {}
  // W13(d), decided by the generated types: the catalogue row's wire keys are
  // `default_notify` / `default_popup` (NotificationCatalogueRow) — row keys
  // outside the generated schema fail the SPA's schema check and the screen
  // shows its load-failure state (§9.3 line 871 pins that state as
  // query-error-state with Retry; the spec pins no wording for it).
  const catalogue = kinds.map((k) => ({
    kind: k.kind,
    category: k.category,
    default_notify: k.notify,
    default_popup: k.popup,
    notify_locked: k.locked,
    popup_locked: k.locked,
    workspace_overridable: k.workspace_overridable,
  }))
  for (const k of kinds) globalPrefs[k.kind] = { notify: k.notify, popup: k.popup }
  return {
    revision: 7,
    load_state: 'ok',
    global: globalPrefs,
    workspaces: {},
    catalogue,
  }
}

const WORKSPACE: Workspace = {
  // Item 7 (red5): a real revision, not the WP-0 all-zero placeholder — the
  // backend is real now, and a fixture that mimics a placeholder is never the
  // oracle.
  revision: 'c'.repeat(64),
  id: WORKSPACE_ID,
  name: 'Journey Workspace',
  description: 'A fixture workspace',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  is_default: true,
  core_team: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

test('preferences: the Profile section, the rows and locks, auto-save, the workspace tri-state', async ({ page }) => {
  let gateway: GatewayHandle | undefined
  const unexpectedEdges: string[] = []
  const patchBodies: unknown[] = []
  // red8 item 5: the red7 boot-starvation diagnosis metric — time to the
  // first /api/ call the SPA makes, measured here (traces are
  // retain-on-failure, so a green run keeps none). Instrumentation only: no
  // assertion depends on the value, and the numbers land in the Node-side
  // reporter output the round log keeps.
  const journeyStart = Date.now()
  let gotoAt: number | undefined
  let firstApiAt = -1
  page.on('request', (request) => {
    if (firstApiAt === -1 && new URL(request.url()).pathname.startsWith('/api/')) {
      firstApiAt = Date.now()
    }
  })
  try {
    gateway = await startGateway({
      port: await getFreePort(),
      skipOnboarding: true,
      fixtureConfig: { gateway: { host: '127.0.0.1' } },
    })
    const origin = gateway.baseURL
    await page.context().addCookies([{ name: 'csrf', value: 'prefs-journey-fixture', url: origin }])

    await page.routeWebSocket(url => url.pathname === '/api/v1/chat/ws', (socket) => {
      // Idle transport edge: never forward to a server or invent chat frames
      // (the suite's process-edge convention, providers-toast.spec.ts).
      // Without this route the SPA's real WebSocket reaches the fresh
      // un-onboarded gateway, the handshake closes with 1008, and
      // src/lib/ws.ts force-logs the app out to /login before any assertion
      // could run — found by the 2026-12-01 red2/centre diagnostic run.
      socket.onMessage((message) => {
        if (typeof message !== 'string' || (JSON.parse(message) as { type?: string }).type !== 'ping') {
          unexpectedEdges.push(`unexpected WebSocket send: ${String(message)}`)
        }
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
      if (method === 'GET' && path === '/api/v1/notification-preferences') {
        body = preferencesPayload()
      } else if (method === 'PATCH' && path === '/api/v1/notification-preferences') {
        patchBodies.push(request.postDataJSON())
        body = { ...preferencesPayload(), revision: 8 }
      } else if (method === 'GET') {
        switch (path) {
          case '/api/v1/auth/validate':
            body = { username: 'admin' } satisfies ValidateTokenResponse
            break
          case '/api/v1/state':
            body = { onboarding_complete: true, identity: { mode: 'platform', edition: 'hosted', signed_in: true } } satisfies AppState
            break
          case '/api/v1/notifications':
            body = { items: [], unread_count: 0, revision: 0 }
            break
          case '/api/v1/user-context':
            // The Profile screen's own section reads the USER.md context on
            // mount (UserContextResponse, system.ts::fetchUserContext) — a
            // known edge of the new placement, not notification behaviour.
            body = { content: '' }
            break
          case '/api/v1/workspaces':
            body = [WORKSPACE]
            break
          case `/api/v1/workspaces/${WORKSPACE_ID}`:
            // The workspace settings route reads the workspace detail on
            // mount (Workspace) — the same row the list already returned.
            body = WORKSPACE
            break
          case '/api/v1/providers/default-model':
            // The shell reads the default-model pair on mount (DefaultModel
            // schema, providers.ts::fetchDefaultModel) — a known edge.
            body = { provider: 'fixture-provider', model: 'fixture-model' }
            break
          // #2310: Settings reads the selected image model and available choices on mount.
          case '/api/v1/providers/image-model':
            status = 404
            body = { error: 'no image model' } satisfies ErrorResponse
            break
          case '/api/v1/providers/image-models':
            body = { groups: [] }
            break
          case `/api/v1/workspaces/${WORKSPACE_ID}/instructions`:
            body = { content: '', revision: 'a'.repeat(64) }
            break
          case '/api/v1/agents':
          case '/api/v1/tasks':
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
          case '/api/v1/providers':
            // W13(c): the shell reads the providers list on mount — a known
            // edge, not an unexpected one.
            body = []
            break
          case '/api/v1/integrations/providers':
            // The §9.3 Settings-absence landmark step (red7 CHECK residual a)
            // mounts the Settings SCREEN, whose IntegrationsSection reads the
            // non-LLM integration providers (fetchIntegrationProviders,
            // IntegrationProvidersResponse schema, src/lib/api/providers.ts).
            // Found by the red8 journey run: the developer's r5 journey never
            // visited Settings, so this edge never fired there. Minimal
            // schema-valid document: no integrations configured.
            body = { search: [], voice: [] }
            break
          case '/api/v1/config/pending-restart':
            // Same Settings mount: GatewaySection polls pending restarts every
            // 10 s (usePendingRestart, PENDING_RESTART_POLL_INTERVAL,
            // src/hooks/restart.ts) — the journey's later stages cross the
            // interval. A fresh fixture gateway has nothing pending.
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

    // ── §9.3 line 868 (clarified 2026-12-02): Settings has NO Notifications ──
    // CHECK residual (a): absence can only be read once Settings has painted —
    // wait for a positive landmark first, then assert the absence (a bare
    // toHaveCount(0) right after goto passes on a blank page too).
    await page.goto(`${origin}/#/settings`)
    gotoAt = Date.now()
    await expect(
      page.getByTestId('settings-nav-providers'),
      'the Settings shell painted (positive landmark before the absence is read)',
    ).toBeVisible({ timeout: 15_000 })
    await expect(
      page.getByRole('tab', { name: 'Notifications' }),
      '§9.3/#1519 FR-001: Settings keeps 12 sections — no Notifications tab',
    ).toHaveCount(0, { timeout: 5_000 })
    await expect(
      page.getByRole('region', { name: 'Notifications' }),
      '§9.3/#1519 FR-001: no Notifications region in Settings',
    ).toHaveCount(0, { timeout: 5_000 })

    // ── §9.3: Profile → Notifications, below Chat display ───────────────────
    await page.goto(`${origin}/#/profile`)
    const region = page.getByRole('region', { name: 'Notifications' })
    await expect(
      region,
      'BLOCKED: §9.3 not implemented — Profile has no "Notifications" region',
    ).toBeVisible({ timeout: 5_000 })
    // "below Chat display": the section follows #chat-display in DOM order.
    const placement = await page.evaluate(() => {
      const chat = document.getElementById('chat-display')
      const section = document.getElementById('notifications')
      if (!chat || !section) return 0
      return chat.compareDocumentPosition(section) & Node.DOCUMENT_POSITION_FOLLOWING
    })
    expect(placement, '§9.3 line 868: Notifications sits below Chat display').toBeTruthy()

    // ── §1.6 + §9.1: 11 kinds, two switches per kind, three locks ───────────
    const notify = page.getByRole('switch', { name: 'Notify me' })
    await expect(
      notify,
      'BLOCKED: §9.3 rows not implemented — one Notify me switch per kind',
    ).toHaveCount(11, { timeout: 5_000 })
    await expect(page.getByRole('switch', { name: 'Also pop up' })).toHaveCount(11)
    await expect(
      page.getByText('Always on — an agent is waiting for you'),
      '§9.1/D69: the Needs-you lock copy shows on the three locked rows',
    ).toHaveCount(3)

    // ── §7.3 + §9.3: flipping an unlocked switch auto-saves ─────────────────
    const patchSeen = page.waitForRequest(
      (request) => request.method() === 'PATCH' && request.url().endsWith('/api/v1/notification-preferences'),
    )
    // Any unlocked, currently-OFF Notify-me switch (§6: task_started et al.
    // ship off and unlocked). State is aria-checked on the Radix switch;
    // locked switches are aria-disabled (§15.3 line 1524), not disabled, so
    // both markers are excluded — same rule as the saveflow unit helper.
    const target = notify.and(page.locator('[aria-checked="false"]:not([disabled]):not([aria-disabled="true"])')).first()
    await target.click()
    const patch = await patchSeen
    const payload = patch.postDataJSON() as { base_revision?: number }
    expect(
      payload.base_revision,
      'BLOCKED: §9.2 auto-save not implemented — the PATCH must carry base_revision',
    ).toBe(7)
    await expect(
      page.getByText('Saved'),
      '§9.3: the AutoSaveIndicator ends at "Saved"',
    ).toBeVisible({ timeout: 5_000 })

    // ── §9.3/R-PREF-2: the workspace tab tri-state ──────────────────────────
    await page.goto(`${origin}/#/workspaces/${WORKSPACE_ID}/settings`)
    const section = page.getByText('Notifications for this workspace')
    await expect(
      section,
      'BLOCKED: §9.3 not implemented — the workspace Settings tab has no notifications section',
    ).toBeVisible({ timeout: 5_000 })
    await expect(
      page.getByRole('button', { name: 'Use global' }).first(),
      '§9.3: per-field "Use global · On · Off" tri-state',
    ).toBeVisible({ timeout: 5_000 })

    expect(patchBodies.length, 'the journey sent exactly the auto-save PATCHes').toBe(1)
    expect(unexpectedEdges, 'no unexpected network edge').toEqual([])
    // red8 item 5: the timing numbers, logged for the round record.
    console.log(
      `[journey-timing] first_api_after_journey_start_ms=${firstApiAt === -1 ? 'n/a' : firstApiAt - journeyStart}` +
        ` first_api_after_goto_ms=${firstApiAt === -1 || gotoAt === undefined ? 'n/a' : firstApiAt - gotoAt}` +
        ` journey_total_ms=${Date.now() - journeyStart}`,
    )
  } finally {
    if (gateway) await stopGateway(gateway)
  }
})
