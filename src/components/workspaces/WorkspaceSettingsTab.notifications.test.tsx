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
import { act } from 'react'
import { fireEvent, render, screen, waitFor, within, type RenderResult } from '@testing-library/react'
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

/** Renders with the client and view exposed, so a test can rerender the tab
 * onto ANOTHER workspace while the mounted section instance survives — the
 * exact shape of a workspace switch inside one screen. */
function renderTabWithClient(): { client: QueryClient; view: RenderResult } {
  const client = makeClient()
  const view = render(
    <QueryClientProvider client={client}>
      <WorkspaceSettingsTab workspace={mockWorkspace} />
    </QueryClientProvider>,
  )
  return { client, view }
}

// §7.3 line 626 (red10, item 2): a save answers with the STORED record — the
// update applied, not a bare revision bump. §7.3 line 637: a field set to
// `inherit` removes that one field's override; a workspace whose fields are
// all `inherit` is dropped. The round-6 fake answered without the accepted
// override, which no real server does (the developer's r6 red test).
function applyUpdate(prefs: NotificationPreferences, u: NotificationPreferencesUpdate): NotificationPreferences {
  const global = { ...prefs.global }
  for (const [kind, fields] of Object.entries(u.global ?? {})) {
    const key = kind as keyof typeof global
    global[key] = { ...(global[key] ?? {}), ...fields }
  }
  const workspaces: NotificationPreferences['workspaces'] = {}
  for (const [wsId, kinds] of Object.entries(prefs.workspaces)) workspaces[wsId] = { ...kinds }
  for (const [wsId, kinds] of Object.entries(u.workspaces ?? {})) {
    const merged: Record<string, Record<string, string>> = {}
    for (const [kind, fields] of Object.entries(workspaces[wsId] ?? {})) {
      merged[kind] = { ...(fields as Record<string, string>) }
    }
    for (const [kind, fields] of Object.entries(kinds)) {
      const row = { ...(merged[kind] ?? {}), ...(fields as Record<string, string>) }
      for (const field of Object.keys(row)) {
        if (row[field] === 'inherit') delete row[field] // §7.3: inherit removes the override
      }
      if (Object.keys(row).length > 0) merged[kind] = row
      else delete merged[kind]
    }
    if (Object.keys(merged).length > 0) workspaces[wsId] = merged as NotificationPreferences['workspaces'][string]
    else delete workspaces[wsId] // §7.3 line 637: the workspace is dropped from the record
  }
  return { ...prefs, revision: prefs.revision + 1, global, workspaces }
}

let storedPreferences: NotificationPreferences

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.fetchWorkspaceInstructions.mockResolvedValue({ content: '', revision: 'a'.repeat(64) })
  storedPreferences = makePreferences()
  apiMocks.getNotificationPreferences.mockImplementation(async () => storedPreferences)
  apiMocks.updateNotificationPreferences.mockImplementation(async (u) => {
    storedPreferences = applyUpdate(storedPreferences, u)
    return storedPreferences
  })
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

    // §7.3 line 626: the save answers with the STORED record — the override
    // it accepted is in the answer. (Red10 item 2: the fake models this; the
    // round-6 fake answered a bare revision bump.)
    const answerA = (await apiMocks.updateNotificationPreferences.mock.results[0]?.value) as NotificationPreferences | undefined
    expect(
      answerA?.workspaces?.[WORKSPACE_ID]?.[kindA]?.[fieldA as 'notify' | 'popup'],
      '§7.3 line 626: the answer is the stored record — it holds the override the save accepted',
    ).toBe('off')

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
    // The section PATCHes this workspace's override map AS HELD (the saved
    // record's overrides + the new edit), so the second PATCH carries both
    // fields — the record-level drop semantics are pinned on the ANSWER
    // below (§7.3 line 637), and the per-field revert below proves the map
    // is not wiped wholesale.
    expect(
      Object.values(overridesB).flatMap((f) => Object.keys(f as object)).length,
      '§9.1: two field overrides are now set for this workspace (whatever kind groups them)',
    ).toBe(2)

    // Back to "Use global" on field A — THE field that was just set. Within
    // one tri-state control the three options render together, so the equal
    // index in the Use-global array is field A's own control. (The stored
    // record holds field A, so its control reads Off — the click is a real
    // change.)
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
    expect(
      Object.values(after).some((f) => Object.keys(f as object).length > 0),
      "§9.2: field B's override survives in the same PATCH — the revert is per field, not a map wipe",
    ).toBe(true)
    expect(indexB, 'setup sanity: fields A and B are different controls').not.toBe(indexA)
  })
})

// Visual check rerun helpers: an unlocked, currently-inherit Off control, and
// the row li that carries its kind.
async function firstUnlockedOff(): Promise<HTMLElement> {
  await waitFor(
    () => {
      expect(screen.queryAllByRole('button', { name: 'Off' }).length).toBe(20)
    },
    { timeout: 2000 },
  ).catch(() => {
    expect(screen.queryAllByRole('button', { name: 'Off' }).length, 'BLOCKED: §9.3 tri-state not implemented').toBe(20)
  })
  const off = screen.getAllByRole('button', { name: 'Off' }).find((el) => !el.hasAttribute('disabled'))
  expect(off, 'setup: an unlocked Off option exists').toBeDefined()
  return off!
}

describe('§9.3 failure placement on the workspace tab (visual check rerun I1)', () => {
  // The spec's state table says only THAT each failure state shows; the
  // placement inside the changed row is the TEAM-LEAD DESIGN PIN (I1) — at
  // 375 px the section top can be screens away from the row the user
  // changed. The pin is the preferences-save-failure container, its
  // containment in the changed row's li, and one instance per screen.
  it.each([
    {
      name: 'a failed save (5xx) shows "Not saved." with Retry inside the changed row, exactly once (§9.3 line 879, I1)',
      reject: () => new Error('network down'),
      text: 'Not saved.',
    },
    {
      name: 'a rejected save (400) shows the reason inside the changed row, exactly once (§9.3 line 880, I1)',
      reject: () => Object.assign(new Error('locked'), { status: 400, code: 'notification_switch_locked' }),
      text: 'This switch is always on.',
    },
    {
      name: 'a save conflict (409) shows the conflict line with Reload settings inside the changed row, exactly once (§9.3 line 878, I1)',
      reject: () => Object.assign(new Error('conflict'), { status: 409, code: 'preferences_changed' }),
      text: 'These settings changed in another tab.',
    },
  ] as Array<{ name: string; reject: () => Error; text: string }>)('$name', async ({ reject, text }) => {
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(reject())
    renderTab()
    const off = await firstUnlockedOff()

    fireEvent.click(off)
    expect(
      await screen.findByText(text, {}, { timeout: 2000 }).catch(() => null),
      `BLOCKED: §9.3 save-failure state not implemented on the workspace tab — the pinned copy "${text}"`,
    ).not.toBeNull()

    const boxes = screen.getAllByTestId('preferences-save-failure')
    expect(boxes.length, 'I1: the failure appears exactly once on the screen').toBe(1)
    const row = off.closest('li')
    expect(row, 'setup: the changed field sits in a row li').not.toBeNull()
    expect(
      within(row!).getByTestId('preferences-save-failure'),
      'I1: the failure is inside the changed row',
    ).not.toBeNull()
    expect(within(boxes[0]!).getByText(text), 'I1: the pinned copy sits in the failure box').toBeInTheDocument()
  })

  it('the 5xx failure box carries the Retry button; the 409 box carries Reload settings (§9.3 lines 878–879)', async () => {
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(new Error('network down'))
    renderTab()
    const off = await firstUnlockedOff()
    fireEvent.click(off)
    const box = await screen.findByTestId('preferences-save-failure', {}, { timeout: 2000 }).catch(() => null)
    expect(box, 'BLOCKED: §9.3 save-failure not implemented on the tab').not.toBeNull()
    expect(within(box!).getByRole('button', { name: 'Retry' }), '§9.3 line 879: Retry in the box').toBeInTheDocument()

    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(
      Object.assign(new Error('conflict'), { status: 409, code: 'preferences_changed' }),
    )
    // A second edit, on a DIFFERENT field, after the failed one: the
    // serialiser sends it, and the conflict replaces the failure content —
    // now placed in the second changed row.
    const allOff = screen.getAllByRole('button', { name: 'Off' })
    const secondOff = allOff.find((el) => !el.hasAttribute('disabled') && el !== off)
    expect(secondOff, 'setup: a second unlocked Off option exists').toBeDefined()
    fireEvent.click(secondOff!)
    await screen.findByText('These settings changed in another tab.', {}, { timeout: 2000 })
    const boxes = screen.getAllByTestId('preferences-save-failure')
    expect(boxes.length, 'still exactly one failure box').toBe(1)
    expect(within(boxes[0]!).getByRole('button', { name: 'Reload settings' }), '§9.3 line 878: Reload settings in the box').toBeInTheDocument()
    expect(within(boxes[0]!).queryByText('Not saved.'), 'the new failure state replaces the old content').toBeNull()
  })
})

describe('§9.3 unreadable state on the workspace tab (visual check rerun M2, state table)', () => {
  it('the unreadable banner sentence with Retry shows here too, and the rows stay usable (§9.3 state table)', async () => {
    apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences({ load_state: 'unreadable' }))
    renderTab()

    const sentence = await screen
      .findByText('Your saved notification settings could not be read. Defaults are in effect.', {}, { timeout: 2000 })
      .catch(() => null)
    expect(
      sentence,
      'BLOCKED: §9.3 unreadable state not implemented on the workspace tab — the pinned banner copy',
    ).not.toBeNull()
    const bannerRetry = screen.queryByRole('button', { name: 'Retry' })
    expect(bannerRetry, '§9.3: the banner offers Retry').not.toBeNull()
    expect(
      sentence!.compareDocumentPosition(bannerRetry!) & Node.DOCUMENT_POSITION_FOLLOWING,
      '§9.3: Retry follows the sentence',
    ).toBeTruthy()
    // Unreadable is NOT load-failed: the tri-state rows stay (§9.3: defaults
    // are in effect and the first save asks before replacing).
    expect(
      screen.getAllByRole('button', { name: 'Off' }).length,
      'the unreadable state keeps the rows — it is not the Load-failed state',
    ).toBe(20)
  })

  it('the first save opens "Replace the saved settings?" and only confirming sends replace_unreadable: true (§9.3 state table, §9.1)', async () => {
    apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences({ load_state: 'unreadable' }))
    renderTab()
    const off = await firstUnlockedOff()

    fireEvent.click(off)
    const dialog = await screen.findByRole('alertdialog', {}, { timeout: 2000 }).catch(() => null)
    expect(
      dialog,
      'BLOCKED: §9.1 replace-unreadable confirm not implemented on the workspace tab — the first save must ask before replacing',
    ).not.toBeNull()
    expect(
      within(dialog!).getByText('Replace the saved settings?'),
      '§9.3: the confirm-dialog carries the pinned copy',
    ).not.toBeNull()
    expect(
      apiMocks.updateNotificationPreferences,
      'the PATCH is held until the user confirms',
    ).not.toHaveBeenCalled()

    const confirm = dialog!.querySelector('[data-confirm-dialog-action]') as HTMLButtonElement | null
    expect(confirm, 'the catalogue confirm-dialog exposes its confirm action').not.toBeNull()
    await act(async () => {
      fireEvent.click(confirm!)
    })
    await waitFor(() => {
      const sent = apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]
      expect(
        sent?.replace_unreadable,
        'BLOCKED: §9.2 replace_unreadable not sent — the confirmed save must carry replace_unreadable: true',
      ).toBe(true)
      expect(
        sent?.workspaces?.[WORKSPACE_ID],
        'the confirmed PATCH carries this workspace\'s field edit',
      ).toBeDefined()
    })
  })
})

// ── gate round 1 U1 + U11 ────────────────────────────────────────────────────

describe('gate1 — workspace-scoped edits and the §7.3 all-inherit drop rule', () => {
  // U1 (code-reviewer F2 / architect F2): overrides are PER WORKSPACE (§9.1:
  // "workspaces (workspace id → kind → field overrides)"). The tab swaps the
  // workspace prop on one mounted section instance, so an edit made in
  // workspace A must not survive the switch: B's controls read B's own
  // overrides, and B's PATCH carries only B's edit.
  it('gate1 U1: an edit made in workspace A does not carry into workspace B', async () => {
    const { client, view } = renderTabWithClient()
    const off = await firstUnlockedOff() // workspace A: first overridable field (§6 order: task_started notify)
    fireEvent.click(off)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    expect(
      apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]?.workspaces?.[WORKSPACE_ID],
      'setup: the edit landed as workspace A\'s override',
    ).toBeDefined()

    // The tab switches to workspace B — the section instance is preserved
    // (same tree position, no workspace key).
    view.rerender(
      <QueryClientProvider client={client}>
        <WorkspaceSettingsTab workspace={{ ...mockWorkspace, id: 'ws-test-002', name: 'Other Workspace' }} />
      </QueryClientProvider>,
    )

    // Visible carry-over: B's untouched field must read Use global (its
    // aria-pressed Off option is false), never the value edited in A.
    const rowB = screen.getByText('Task or plan started').closest('li') as HTMLElement
    const offInB = within(rowB).getAllByRole('button', { name: 'Off' })[0] as HTMLElement
    expect(
      offInB,
      'BLOCKED: gate1 U1 not implemented — workspace B shows workspace A\'s edit (the section is not keyed by workspace)',
    ).toHaveAttribute('aria-pressed', 'false')

    // Wire carry-over: an edit in B sends ONLY B's edit under B's id — the
    // acknowledged A edit is not re-sent into B's override map (§7.3:
    // field-level partial update, per workspace).
    fireEvent.click(within(rowB).getAllByRole('button', { name: 'Off' })[1] as HTMLElement)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
    const patchB = apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]
    expect(
      patchB?.workspaces?.['ws-test-002'],
      '§9.1: workspace B\'s PATCH carries only the edit made in B',
    ).toEqual({ task_started: { popup: 'off' } })
    expect(
      patchB?.workspaces?.[WORKSPACE_ID],
      '§9.1: workspace A is not written by an edit made in B',
    ).toBeUndefined()
  })

  // U11 (pr-test-analyzer F4), re-aimed in red10: §7.3 line 637 — "a
  // workspace whose fields are all `inherit` is dropped". The round-9 test
  // pinned this as a WIRE rule (the PATCH must omit the workspace); that
  // over-pinned — the sentence describes the STORED RECORD (§9.1's GET shape:
  // "only workspaces with at least one non-inherit field"), and this file's
  // W8 oracle already accepts the explicit `inherit` expression on the wire.
  // The honest observable: after the workspace's only override goes back to
  // Use global, the STORED record no longer holds the workspace, and the
  // screen resolves the field to Use global again.
  it('gate1 U11: a workspace whose fields are all inherit is dropped from the stored record (§7.3)', async () => {
    renderTab()
    const off = await firstUnlockedOff()
    const index = screen.getAllByRole('button', { name: 'Off' }).indexOf(off)
    fireEvent.click(off)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    expect(
      apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]?.workspaces?.[WORKSPACE_ID],
      'setup: the override is set for this workspace',
    ).toEqual({ task_started: { notify: 'off' } })

    // The same field back to Use global — its own control's first option
    // (the three options of one control render together, in the same order).
    const useGlobal = screen.getAllByRole('button', { name: 'Use global' })[index]
    expect(useGlobal, "setup: the field's Use global option exists").toBeDefined()
    fireEvent.click(useGlobal!)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
    const answer = (await apiMocks.updateNotificationPreferences.mock.results[1]?.value) as NotificationPreferences | undefined
    expect(
      answer?.workspaces?.[WORKSPACE_ID],
      'BLOCKED: §7.3 line 637 not modelled — a workspace whose fields are all `inherit` must be dropped from the stored record',
    ).toBeUndefined()
    // The screen resolves the field from the stored record: Use global again.
    await waitFor(() => {
      expect(
        screen.getAllByRole('button', { name: 'Use global' })[index],
        '§9.1: the field resolves to Use global once the stored record holds no override',
      ).toHaveAttribute('aria-pressed', 'true')
    })
  })
})
