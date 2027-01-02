// NotificationsSection.rows.test.tsx — §9.3 "Profile → Notifications, below
// Chat display" (clarified 2026-12-02, Chief Architect 17:02Z: not a Settings
// tab, #1519 FR-001 keeps Settings at 12 sections): the row structure
// (R-PREF-1), all 19 kinds (§6/S-L2-03), the Needs-you locks with
// their copy (§9.1, D69/D67), the "Also pop up" disable rule (§9.1), and the
// Loading / Load-failed / defaults states of §9.3's state table.
//
// ORACLE: notifications spec §9.3 (UI + state table), §9.1 (locks, the
// disable rule, load_state), §6 and notifications-1604-landing2-spec.md
// S-L2-03 (exactly 19 produced kinds). Never the code under test.
//
// MOCK BOUNDARY: '@/lib/api' (the REST client) only — the preferences GET is
// answered with harness fixtures shaped by the generated contract types; the
// sibling Profile sections are stubbed to keep the render light. The one
// route-tree test at the END (part-5 ordering rule) pins the Settings absence
// with the real shell and the same api-seam mocks as
// src/components/screens/SettingsScreen.test.tsx. No production component
// under test is stubbed.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import type { AboutInfo } from '@/lib/api'
import type { NotificationPreferences } from '@/lib/api/generated/openapi-types'

const apiMocks = vi.hoisted(() => ({
  getNotificationPreferences: vi.fn<() => Promise<NotificationPreferences>>(),
  fetchAppState: vi.fn<() => Promise<unknown>>(),
  validateToken: vi.fn<() => Promise<unknown>>(),
  fetchNotifications: vi.fn<() => Promise<unknown>>(),
  fetchTasks: vi.fn<() => Promise<unknown>>(),
  fetchAgents: vi.fn<() => Promise<unknown>>(),
  fetchVersion: vi.fn<() => Promise<unknown>>(),
  fetchWorkspaces: vi.fn<() => Promise<unknown>>(),
  fetchSessions: vi.fn<() => Promise<unknown>>(),
  fetchKnowledgeBaseInfo: vi.fn<() => Promise<unknown>>(),
  fetchGodMode: vi.fn<() => Promise<unknown>>(),
  fetchConfig: vi.fn<() => Promise<unknown>>(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAboutInfo: vi.fn().mockResolvedValue({
      version: '0.1.0',
      go_version: 'go1.24',
      os: 'linux',
      arch: 'amd64',
      uptime_seconds: 100,
    } satisfies AboutInfo),
    getNotificationPreferences: () => apiMocks.getNotificationPreferences(),
    // The shell reads the settings route tree needs (the last test only;
    // the same api-seam set SettingsScreen.test.tsx answers).
    fetchAppState: () => apiMocks.fetchAppState(),
    validateToken: () => apiMocks.validateToken(),
    fetchNotifications: () => apiMocks.fetchNotifications(),
    fetchTasks: () => apiMocks.fetchTasks(),
    fetchAgents: () => apiMocks.fetchAgents(),
    fetchVersion: () => apiMocks.fetchVersion(),
    fetchWorkspaces: () => apiMocks.fetchWorkspaces(),
    fetchSessions: () => apiMocks.fetchSessions(),
    fetchKnowledgeBaseInfo: () => apiMocks.fetchKnowledgeBaseInfo(),
    fetchGodMode: () => apiMocks.fetchGodMode(),
    fetchConfig: () => apiMocks.fetchConfig(),
  }
})

// Profile hosts the section now: its sibling sections are stubbed to keep
// the render light; nothing under test is stubbed.
vi.mock('@/components/settings/ProfileSection', () => ({ ProfileSection: () => null }))
vi.mock('@/components/settings/ChatSection', () => ({ ChatSection: () => null }))

import { ProfileScreen } from '@/components/screens/ProfileScreen'
import { makePreferences as makeBasePreferences } from '@/test/notifications-harness'

const INCIDENT_KINDS = [
  'provider_unreachable', 'provider_error', 'provider_quota_exhausted', 'provider_rate_limited',
  'provider_connections_failing', 'connection_restored', 'resources_low', 'concurrency_reduced',
] as const

// §6/S-L2-03 fixture: all eight added kinds are System-wide, On/On and
// unlocked. Keep the REST boundary independent of the UI under test.
function makePreferences(overrides: Parameters<typeof makeBasePreferences>[0] = {}): NotificationPreferences {
  const base = makeBasePreferences(overrides)
  const global = { ...base.global }
  for (const kind of INCIDENT_KINDS) global[kind] = { notify: true, popup: true }
  return {
    ...base,
    global,
    catalogue: [
      ...base.catalogue.filter((row) => !INCIDENT_KINDS.some((kind) => kind === row.kind)),
      ...INCIDENT_KINDS.map((kind) => ({
        kind, category: 'system_wide' as const, workspace_overridable: false,
        default_notify: true, default_popup: true, notify_locked: false, popup_locked: false,
      })),
    ],
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

function renderScreen() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <ProfileScreen />
    </QueryClientProvider>,
  )
}

function notificationsRegion(): HTMLElement {
  const region = screen.queryByRole('region', { name: 'Notifications' })
  expect(
    region,
    'BLOCKED: §9.3 not implemented — Profile has no "Notifications" region (§9.3 line 868: Profile → Notifications, below Chat display)',
  ).not.toBeNull()
  return region!
}

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences())
})

describe('§9.3 — the Profile section, the rows and the locks', () => {
  it('Profile shows the Notifications region, below Chat display (§9.3 line 868, clarified 2026-12-02)', () => {
    renderScreen()
    const region = notificationsRegion()
    // The section is a named region with its heading (§9.3's "Profile →
    // Notifications" — the UI renders the h2 the region is named by).
    expect(
      screen.queryByRole('heading', { name: 'Notifications', level: 2 }),
      '§9.3: the region carries its Notifications heading',
    ).not.toBeNull()
    // "below Chat display": the region follows the #chat-display section in
    // DOM order — the spec's placement sentence, not an implementation detail
    // (ProfileScreen owns both wrappers).
    const chatDisplay = document.getElementById('chat-display')
    expect(chatDisplay, 'the Chat display section renders above it').not.toBeNull()
    expect(
      chatDisplay!.compareDocumentPosition(region) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§9.3 line 868: Notifications sits below Chat display',
    ).toBeTruthy()
  })

  it('lists exactly 19 kinds by identity, with no Stop row (§6, §9.3, S-L2-03)', async () => {
    renderScreen()

    // Exactly 19 of each switch: either an omitted or an extra kind fails.
    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(19)
    })
    expect(screen.getAllByRole('switch', { name: 'Also pop up' })).toHaveLength(19)

    // §6: each produced kind has its description row (§9.3). Parenthetical
    // status notes about a replaced kind or an existing producer are not copy.
    const rows = [
      'Agent needs your approval', // approval_requested
      'Agent asked a question and is waiting', // question_asked
      'Goal paused — waiting for you or blocked', // goal_paused
      'Task or plan started', // task_started
      'Task or plan finished (not scheduled)', // task_finished
      'Task or plan failed', // task_failed
      'Scheduled task finished', // schedule_finished
      'Scheduled task failed', // schedule_failed
      'Goal reached', // goal_reached
      'Goal given up', // goal_given_up
      'Knowledge base search index rebuilt after drift', // knowledge_drift
      'Provider unreachable (network failure)', // provider_unreachable
      'Provider returned an error (API failure)', // provider_error
      'Provider balance or quota exhausted', // provider_quota_exhausted
      'Provider rate limit hit', // provider_rate_limited
      'Connections to AI providers are failing', // provider_connections_failing
      'Provider connection restored', // connection_restored
      'System resources low (memory, disk)', // resources_low
      'Concurrency limit reduced because resources are low', // concurrency_reduced
    ]
    expect(rows).toHaveLength(19)
    for (const row of rows) {
      expect(screen.getByText(row), `§6/S-L2-03: ${row} must be listed`).toBeInTheDocument()
    }

    // §6/D68: Stop is a chat line, not a configurable centre kind.
    expect(screen.queryByText('Stop did not fully take effect'), 'FR-L2-3: no Stop preference row').toBeNull()

    // §9.3: three category groups.
    expect(screen.getByText('Needs you'), 'the Needs you group').toBeInTheDocument()
    expect(screen.getByText('Tasks & plans'), 'the Tasks & plans group').toBeInTheDocument()
    expect(screen.getByText('System-wide'), 'the System-wide group').toBeInTheDocument()
  })

  it('the three Needs-you rows are locked on: aria-disabled, focusable, always on (§9.1, §15.3, D69)', async () => {
    renderScreen()

    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(19)
    })
    // §9.1 line 853 also has the UI disable "Also pop up" where Notify me is
    // off (4 kinds), so a count of *disabled* switches would see 10 — the
    // LOCKED set is exactly the 6 switches of the 3 Needs-you kinds, and the
    // spec's instrument for locked is aria-disabled (§15.3 line 1524: "locked
    // switches are focusable, aria-disabled"), not the disabled attribute
    // (which drops them from the tab order — the W4 count alone would have
    // passed an implementation that fails the a11y rule).
    const locked = screen.getAllByRole('switch').filter((el) => el.getAttribute('aria-disabled') === 'true')
    expect(locked.length, '§9.1: exactly the 6 switches of the 3 Needs-you kinds are locked').toBe(6)
    for (const el of locked) {
      expect(el, 'D69: a locked switch is always on').toBeChecked()
      expect(
        el,
        '§15.3: locked switches are focusable — aria-disabled, never the disabled attribute',
      ).not.toHaveAttribute('disabled')
    }
    const copies = screen.getAllByText('Always on — an agent is waiting for you')
    expect(copies.length, '§9.3: the lock copy shows on every Needs-you row').toBe(3)
  })

  it('"Also pop up" is disabled where "Notify me" is off (§9.1)', async () => {
    renderScreen()

    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(19)
    })
    const notify = screen.getAllByRole('switch', { name: 'Notify me' })
    const popups = screen.getAllByRole('switch', { name: 'Also pop up' })
    // §6 landing-1 defaults: task_started, task_finished, goal_reached and
    // goal_given_up ship Notify me off (the pairs are asserted by position,
    // not by naming a kind's display label, which §9.3 leaves to the UI).
    // Every off-notify switch has a disabled pop-up sibling; knowledge_drift
    // (notify on, pop-up off) must stay ENABLED — off is not disabled.
    const offNotify = notify.filter((el) => el.getAttribute('aria-checked') !== 'true')
    expect(offNotify.length, '§6: four kinds ship with Notify me off').toBe(4)
    const notifyIndex = new Map(notify.map((el, i) => [el, i]))
    for (const el of offNotify) {
      expect(
        popups[notifyIndex.get(el)!],
        '§9.1: Also pop up is disabled while Notify me is off',
      ).toBeDisabled()
    }
  })
})

describe('§9.3 state table — Loading, Load failed, defaults', () => {
  it('Loading: skeleton while the preferences fetch is in flight, no switches', async () => {
    apiMocks.getNotificationPreferences.mockReturnValueOnce(new Promise<NotificationPreferences>(() => {}))
    renderScreen()

    await waitFor(() => {
      expect(apiMocks.getNotificationPreferences).toHaveBeenCalled()
    })
    // W6 (fe report): the catalogued Skeleton adds .skeleton-shimmer only
    // after its 400 ms delay, so the shimmer is awaited, not read
    // synchronously.
    await waitFor(
      () => {
        expect(
          document.querySelector('.skeleton-shimmer'),
          'BLOCKED: §9.3 Loading not implemented — skeleton rows while the fetch is in flight',
        ).not.toBeNull()
      },
      { timeout: 2000 },
    )
    expect(screen.queryAllByRole('switch').length, '§9.3: no switches while loading').toBe(0)
  })

  it('Load failed: query-error-state with Retry and NO switches (never default-looking switches)', async () => {
    apiMocks.getNotificationPreferences.mockRejectedValueOnce(new Error('gateway down'))
    renderScreen()

    const failed = await waitFor(
      () => screen.getByTestId('query-error-state'),
      { timeout: 2000 },
    ).catch(() => null)
    expect(
      failed,
      'BLOCKED: §9.3 Load failed not implemented — query-error-state with Retry',
    ).not.toBeNull()
    // §9.3 line 877 (clarified 2026-12-02, Team B request): the state table
    // now NAMES the sentence — "Notification settings could not be loaded." —
    // so the oracle is the exact text, the Retry control after it, and no
    // switches (never default-looking switches that are not the real state).
    expect(
      await screen.findByText('Notification settings could not be loaded.', {}, { timeout: 2000 }).catch(() => null),
      '§9.3 line 877: the load-failure sentence is "Notification settings could not be loaded."',
    ).not.toBeNull()
    const loadRetry = screen.queryByRole('button', { name: 'Retry' })
    expect(
      loadRetry,
      '§9.3 line 877: the load-failure state offers Retry',
    ).not.toBeNull()
    expect(
      screen
        .getByText('Notification settings could not be loaded.')
        .compareDocumentPosition(loadRetry!) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§9.3 line 877: Retry follows the sentence',
    ).toBeTruthy()
    // W5 (fe report): getAllByRole THROWS when nothing matches — the
    // no-switches oracle must be the non-throwing query.
    expect(screen.queryAllByRole('switch').length, '§9.3: no switches on a failed load').toBe(0)
  })

  it('load_state "defaults" renders the switches like "ok" (§9.1: a fresh install is normal)', async () => {
    apiMocks.getNotificationPreferences.mockResolvedValueOnce(makePreferences({ load_state: 'defaults' }))
    renderScreen()

    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(19)
    })
    expect(screen.queryByTestId('query-error-state'), 'defaults is a healthy state').toBeNull()
  })
})

// Route describes run LAST in the file (the part-5 state-leakage rule —
// SettingsScreen.test.tsx's harness note).
describe('§9.3 line 868 (clarified 2026-12-02) / #1519 FR-001 — Settings keeps 12 sections and no Notifications', () => {
  it('the real Settings route tree has no Notifications section anywhere', async () => {
    // The same api-seam harness SettingsScreen.test.tsx uses: the real route
    // tree in a real router (memory history). fetchAboutInfo stays in flight
    // so the section list shows at once (its UI-table row) without section
    // content racing the assertions.
    apiMocks.fetchAppState.mockResolvedValue({ onboarding_complete: true })
    // The contract (ValidateTokenResponse) requires `username`; an empty
    // reply fails closed and the shell never mounts (#1604 S1-R7-2).
    apiMocks.validateToken.mockResolvedValue({ username: 'admin' })
    apiMocks.fetchNotifications.mockResolvedValue({ notifications: [], unread_count: 0 })
    apiMocks.fetchTasks.mockResolvedValue([])
    apiMocks.fetchAgents.mockResolvedValue([])
    apiMocks.fetchVersion.mockResolvedValue({ version: 'test', build_sha: 'test' })
    apiMocks.fetchWorkspaces.mockResolvedValue([
      { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
    ])
    apiMocks.fetchSessions.mockResolvedValue([])
    apiMocks.fetchKnowledgeBaseInfo.mockResolvedValue({
      workspace_id: 'ws-1', root_path: '', is_knowledge_base: false, marker: 'none',
    })
    window.localStorage.setItem('omnipus_auth_username', 'rows-test-router')
    Object.defineProperty(window, 'matchMedia', {
      configurable: true, writable: true,
      value: (query: string) => ({ matches: false, media: query, onchange: null, addListener: () => {}, removeListener: () => {}, addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false }),
    })
    const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: ['/settings'] }) })
    render(
      <QueryClientProvider client={makeClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    )

    // The control: Settings DID render — the #1519 nav with its 12 sections
    // (FR-001). Without this the three absences below would also pass for an
    // empty screen.
    await waitFor(
      () => {
        expect(screen.getByTestId('settings-nav-providers'), 'BLOCKED: the Settings shell did not render its section nav').toBeInTheDocument()
      },
      { timeout: 2000 },
    )

    // §9.3 line 868 clarified: not a Settings tab; #1519 FR-001 keeps 12.
    expect(
      screen.queryByRole('tab', { name: 'Notifications' }),
      '§9.3: no Notifications tab in Settings',
    ).toBeNull()
    expect(
      screen.queryByRole('region', { name: 'Notifications' }),
      '§9.3: no Notifications region in Settings',
    ).toBeNull()
    expect(
      screen.queryByTestId('settings-nav-notifications'),
      '#1519 FR-001: the section list has no Notifications entry',
    ).toBeNull()
  })
})
