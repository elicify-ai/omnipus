// WorkspaceSettingsTab.notifications.test.tsx — §9.3 "Workspace → Settings
// tab": the "Notifications for this workspace" section (R-PREF-2, US-4).
//
// ORACLE: notifications spec §9.3 (the section, the per-field three-option
// segmented control "Use global · On · Off", Needs-you shown locked,
// "System-wide kinds are not listed (R-PREF-2)"), §9.1 (workspace overrides
// exist for Tasks & plans and Needs-you kinds only, per field, resolved
// independently — US-4 AC-6), §7.3 (the PATCH carries base_revision; "Use
// global" removes the override). The kind/field counts below are derived from
// §6: 5 Tasks & plans kinds + 3 Needs-you kinds are workspace-overridable →
// 8 kinds × 2 fields = 16 overridable fields. Never the code under test.
//
// MOCK BOUNDARY: '@/lib/api' (REST) and the router only, per the harness of
// WorkspaceSettingsTab.test.tsx; the preferences GET/ PATCH stand-ins answer
// with harness fixtures shaped by the generated contract types.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api'
import type { NotificationPreferences, NotificationPreferencesUpdate } from '@/lib/api/generated/openapi-types'

const apiMocks = vi.hoisted(() => ({
  getNotificationPreferences: vi.fn<() => Promise<NotificationPreferences>>(),
  updateNotificationPreferences: vi.fn<(u: NotificationPreferencesUpdate) => Promise<NotificationPreferences>>(),
  fetchWorkspaceInstructions: vi.fn(),
  updateWorkspaceInstructions: vi.fn(),
  updateWorkspace: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn() }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaceInstructions: () => apiMocks.fetchWorkspaceInstructions(),
    updateWorkspaceInstructions: () => apiMocks.updateWorkspaceInstructions(),
    updateWorkspace: () => apiMocks.updateWorkspace(),
    getNotificationPreferences: () => apiMocks.getNotificationPreferences(),
    updateNotificationPreferences: (u: NotificationPreferencesUpdate) => apiMocks.updateNotificationPreferences(u),
  }
})

import { WorkspaceSettingsTab } from './WorkspaceSettingsTab'
import { makePreferences } from '@/test/notifications-harness'

const WORKSPACE_ID = 'ws-test-001'

const mockWorkspace: Workspace = {
  revision: '0'.repeat(64),
  id: WORKSPACE_ID,
  name: 'Test Workspace',
  description: 'A test workspace',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  is_default: false,
  core_team: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

function renderTab() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <WorkspaceSettingsTab workspace={mockWorkspace} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.fetchWorkspaceInstructions.mockResolvedValue({ content: '', revision: 'a'.repeat(64) })
  apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences())
  apiMocks.updateNotificationPreferences.mockImplementation(async (u) => makePreferences({ revision: (u.base_revision ?? 0) + 1 }))
})

describe('§9.3 — Notifications for this workspace', () => {
  it('the workspace settings carry the notifications section (§9.3)', () => {
    renderTab()
    expect(
      screen.queryByText('Notifications for this workspace'),
      'BLOCKED: §9.3 not implemented — the workspace Settings tab has no notifications section',
    ).not.toBeNull()
  })

  it('Load failed: the sentence, Retry after it, and no switches — same state as Profile (§9.3 line 877, clarified 2026-12-02)', async () => {
    apiMocks.getNotificationPreferences.mockRejectedValueOnce(new Error('gateway down'))
    renderTab()

    const failed = await waitFor(
      () => screen.getByTestId('query-error-state'),
      { timeout: 2000 },
    ).catch(() => null)
    expect(
      failed,
      'BLOCKED: §9.3 Load failed not implemented on the workspace tab — query-error-state with Retry',
    ).not.toBeNull()
    // §9.3 line 877 (clarified 2026-12-02): the clarified sentence applies to
    // Profile → Notifications AND to the workspace tab — the exact text, a
    // Retry control after it, no switches.
    const sentence = await screen
      .findByText('Notification settings could not be loaded.', {}, { timeout: 2000 })
      .catch(() => null)
    expect(
      sentence,
      '§9.3 line 877: the workspace tab shows the load-failure sentence "Notification settings could not be loaded."',
    ).not.toBeNull()
    const loadRetry = screen.queryByRole('button', { name: 'Retry' })
    expect(loadRetry, '§9.3 line 877: the workspace tab offers Retry').not.toBeNull()
    expect(
      sentence!.compareDocumentPosition(loadRetry!) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§9.3 line 877: Retry follows the sentence',
    ).toBeTruthy()
    // W5 (fe report): getAllByRole THROWS when nothing matches — the
    // no-switches oracle must be the non-throwing query. The tab's other
    // sections render no switch roles (tri-state rows are segmented
    // controls), so the global query is the honest "no switches shown".
    expect(
      screen.queryAllByRole('switch').length,
      '§9.3 line 877: no switches on a failed load (never default-looking switches)',
    ).toBe(0)
  })

  it('offers per-field tri-state rows for exactly the 8 overridable kinds (§9.1, §9.3, R-PREF-2)', async () => {
    renderTab()
    expect(
      screen.queryByText('Notifications for this workspace'),
      'BLOCKED: §9.3 not implemented — the workspace Settings tab has no notifications section',
    ).not.toBeNull()

    await waitFor(
      () => {
        expect(screen.queryAllByRole('button', { name: 'Use global' }).length).toBeGreaterThan(0)
      },
      { timeout: 2000 },
    ).catch(() => {
      expect(
        screen.queryAllByRole('button', { name: 'Use global' }).length,
        'BLOCKED: §9.3 tri-state not implemented — "Use global · On · Off" per field',
      ).toBeGreaterThan(0)
    })

    // §6 × §9.1 (W8, fe report): 7 Tasks & plans + 3 Needs-you kinds are
    // overridable, per field → 20 tri-state fields. (The earlier "8 kinds /
    // 16 fields" miscounted — goal_reached and goal_given_up are Tasks &
    // plans kinds.) A 21st would mean a System-wide kind is listed — exactly
    // what R-PREF-2 forbids; stop_notice has no row at all (D68).
    expect(
      screen.queryAllByRole('button', { name: 'Use global' }).length,
      '§9.3/R-PREF-2: 10 kinds × 2 fields — and no System-wide kind among them',
    ).toBe(20)

    // Needs-you fields are shown locked: their Off options cannot be chosen.
    const offOptions = screen.getAllByRole('button', { name: 'Off' })
    expect(offOptions.length, 'each of the 20 fields offers Off').toBe(20)
    const lockedOff = offOptions.filter((el) => el.hasAttribute('disabled'))
    expect(lockedOff.length, '§9.3: the 6 Needs-you fields (3 kinds × 2) are locked').toBe(6)
  })

  it('setting a field On sends the workspace override in the PATCH; that field\'s Use global removes exactly that override (§7.3, §9.1, §9.2)', async () => {
    renderTab()
    const section = screen.queryByText('Notifications for this workspace')
    expect(section, 'BLOCKED: §9.3 not implemented — the workspace notifications section').not.toBeNull()

    await waitFor(
      () => {
        expect(screen.queryAllByRole('button', { name: 'Off' }).length).toBe(20)
      },
      { timeout: 2000 },
    ).catch(() => {
      expect(screen.queryAllByRole('button', { name: 'Off' }).length, 'BLOCKED: §9.3 tri-state rows missing').toBe(20)
    })

    // §9.2: the PATCH carries the STORED revision as base_revision — the
    // fixture's revision is what the server holds, and a stale base_revision
    // must 409. The fixture's own number is the oracle, not a guess.
    const storedRevision = makePreferences().revision

    // Field A: the first unlocked Off (§6 order: needs-you rows render locked;
    // the first selectable Off is overridable).
    const offOptions = screen.getAllByRole('button', { name: 'Off' })
    const offA = offOptions.find((el) => !el.hasAttribute('disabled'))
    expect(offA, 'setup: an unlocked Off option exists').toBeDefined()
    const indexA = offOptions.indexOf(offA!)
    fireEvent.click(offA!)

    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalled()
    })
    const first = apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]
    expect(first?.base_revision, '§9.2: the PATCH carries the stored revision as base_revision').toBe(storedRevision)
    const overridesA = first?.workspaces?.[WORKSPACE_ID] ?? {}
    const kindA = Object.keys(overridesA)[0]
    const fieldA = Object.keys(overridesA[kindA] ?? {})[0]
    expect(Object.keys(overridesA).length, '§9.1: exactly one field override is set for this workspace').toBe(1)

    // Field B: a SECOND, different unlocked Off — so the revert below can
    // prove it is per-field (§9.2: "a field set to inherit removes THAT
    // override"), and an implementation that clears the whole workspace map
    // on any Use-global click dies.
    const offB = offOptions.find((el, i) => i !== indexA && !el.hasAttribute('disabled'))
    expect(offB, 'setup: a second unlocked Off option exists').toBeDefined()
    const indexB = offOptions.indexOf(offB!)
    fireEvent.click(offB!)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
    const second = apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]
    const overridesB = second?.workspaces?.[WORKSPACE_ID] ?? {}
    const bFieldCount = Object.values(overridesB).flatMap((f) => Object.keys(f as object)).length
    expect(
      bFieldCount,
      '§9.1: two field overrides are now set for this workspace (whatever kind groups them)',
    ).toBe(2)

    // Back to "Use global" on field A — THE field that was just set. Within
    // one tri-state control the three options render together, so the equal
    // index in the Use-global array is field A's own control.
    apiMocks.updateNotificationPreferences.mockClear()
    const useGlobalA = screen.getAllByRole('button', { name: 'Use global' })[indexA]
    expect(useGlobalA, 'setup: field A\'s Use global option exists').toBeDefined()
    fireEvent.click(useGlobalA!)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalled()
    })
    const removed = apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]
    const after = removed?.workspaces?.[WORKSPACE_ID] ?? {}
    // W8 (fe report), decided by the generated types: the update schema's
    // field enum is `inherit | on | off` (schemas.ts
    // NotificationPreferencesUpdate.workspaces), so "Use global" may say
    // `inherit` EXPLICITLY — §7.3's "an absent field means inherit" describes
    // the GET shape, not a ban on the explicit value. The oracle accepts
    // exactly the two inherit expressions and rejects a stale `on`/`off`.
    expect(
      after[kindA]?.[fieldA as 'notify' | 'popup'] ?? 'inherit',
      '§9.2: field A is back to inherit — the override is gone (explicit `inherit` or the field absent)',
    ).toBe('inherit')
    // Field B's override MUST survive — the revert is per field, not a map
    // wipe (this is the assertion that kills the whole-map-clearing mutant).
    expect(
      Object.values(after).some((f) => Object.keys(f as object).length > 0),
      '§9.2: field B\'s override is untouched by field A\'s Use global',
    ).toBe(true)
    expect(indexB, 'setup sanity: fields A and B are different controls').not.toBe(indexA)
  })
})
