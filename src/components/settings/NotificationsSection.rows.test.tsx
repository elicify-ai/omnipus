// NotificationsSection.rows.test.tsx — §9.3 "Profile → Notifications, below
// Chat display" (clarified 2026-12-02, Chief Architect 17:02Z: not a Settings
// tab, #1519 FR-001 keeps Settings at 12 sections): the row structure
// (R-PREF-1), the 11 landing-1 kinds only (§1.6), the Needs-you locks with
// their copy (§9.1, D69/D67), the "Also pop up" disable rule (§9.1), and the
// Loading / Load-failed / defaults states of §9.3's state table.
//
// ORACLE: notifications spec §9.3 (UI + state table, line 868 as clarified),
// §9.1 (locks, the disable rule, load_state), §1.6 line 154 (exactly the 11
// produced kinds in the preferences screens), §6 (the kind → category
// grouping). Never the code under test.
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
import { makePreferences } from '@/test/notifications-harness'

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

  it('lists exactly the 11 landing-1 kinds — by identity, not only by count (§1.6, §9.3, §6)', async () => {
    renderScreen()

    // Exactly 11 of each switch — a 12th row (a landing-2 kind, §1.6) would
    // break this count; so would a missing row.
    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(11)
    })
    expect(screen.getAllByRole('switch', { name: 'Also pop up' })).toHaveLength(11)

    // §1.6 line 154: exactly these 11 produced kinds are visible. The row
    // identity on screen is the §6 catalogue description — §9.3 renders "per
    // kind one row with a one-line description", and the §6 table's
    // description column is that copy. (The "(existing)" tag on
    // knowledge_drift is spec status, not UI copy, so it is not asserted.)
    const landing1Rows = [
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
    ]
    for (const row of landing1Rows) {
      expect(
        screen.queryByText(row),
        `§1.6: the ${row} row (a landing-1 kind) must be listed`,
      ).not.toBeNull()
    }

    // The negative half with the 11 positives above as its control: two
    // landing-2 kinds (§1.6's Out list) must not appear — a count-only oracle
    // cannot see a catalogue swap, this pair can.
    expect(
      screen.queryByText('Provider returned an error (API failure)'), // provider_error
      '§1.6: provider_error is a landing-2 kind — not listed until landing 2',
    ).toBeNull()
    expect(
      screen.queryByText('System resources low (memory, disk)'), // resources_low
      '§1.6: resources_low is a landing-2 kind — not listed until landing 2',
    ).toBeNull()
    // D68 12:05Z: stop_notice keeps working in landing 1 but has NO
    // preference row — GET preferences leaves it out, so the section shows no
    // switch for it (the producer notifies without a switch). Its label lives
    // in the generated kind vocabulary, so a row that leaked in would be
    // visible by name.
    expect(
      screen.queryByText('Stop did not fully take effect'), // stop_notice
      'D68: stop_notice has no preference row in landing 1',
    ).toBeNull()

    // §9.3: three category groups.
    expect(screen.getByText('Needs you'), 'the Needs you group').toBeInTheDocument()
    expect(screen.getByText('Tasks & plans'), 'the Tasks & plans group').toBeInTheDocument()
    expect(screen.getByText('System-wide'), 'the System-wide group').toBeInTheDocument()
  })

  it('the three Needs-you rows are locked on: aria-disabled, focusable, always on (§9.1, §15.3, D69)', async () => {
    renderScreen()

    await waitFor(() => {
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(11)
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
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(11)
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
      expect(screen.queryAllByRole('switch', { name: 'Notify me' })).toHaveLength(11)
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
