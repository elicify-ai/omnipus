// NotificationsSection.saveflow.test.tsx — §9.3 save flows and §9.2 update
// protocol, browser-side: the unreadable-file confirm-and-replace flow, the
// AutoSaveIndicator states ("Saved" / "Saving…" / "Not saved." with a
// separate Retry button — the spec dropped "— Retry", clarified 2026-12-02),
// the 409 preferences_changed flow (FormError + Reload settings, unsaved edit
// kept), the 400 rejection flow (reason + revert), and the serialised
// auto-saves rule (one request in flight per screen; later edits queued).
//
// ORACLE: notifications spec §9.3 state table (line 868 as clarified),
// §9.2 (update protocol + serialisation), §7.3 (the one 409 body, G2), §9.1
// (load_state unreadable, replace_unreadable). Never the code under test.
//
// MOCK BOUNDARY: '@/lib/api' (the REST client) only; the sibling Profile
// sections (ProfileSection, ChatSection) are stubbed to keep the render
// light. No production component under test is stubbed.

import { act } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AboutInfo } from '@/lib/api'
import type { NotificationPreferences, NotificationPreferencesUpdate } from '@/lib/api/generated/openapi-types'

const apiMocks = vi.hoisted(() => ({
  getNotificationPreferences: vi.fn<() => Promise<NotificationPreferences>>(),
  updateNotificationPreferences: vi.fn<(u: NotificationPreferencesUpdate) => Promise<NotificationPreferences>>(),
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
    updateNotificationPreferences: (u: NotificationPreferencesUpdate) => apiMocks.updateNotificationPreferences(u),
  }
})

// Profile hosts the section now; its sibling sections are stubbed.
vi.mock('@/components/settings/ProfileSection', () => ({ ProfileSection: () => null }))
vi.mock('@/components/settings/ChatSection', () => ({ ChatSection: () => null }))

import { ProfileScreen } from '@/components/screens/ProfileScreen'
import { useAuthStore } from '@/store/auth'
import { NOTIFICATION_PREFERENCES_KEY } from '@/components/settings/useNotificationPreferences'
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

/** Renders with a test-owned QueryClient so a test can play the OTHER TAB:
 * writing a newer document into the cache is how another tab's save lands in
 * this tab (the hook reads the cache at every send). */
function renderScreenWithClient(): QueryClient {
  const client = makeClient()
  render(
    <QueryClientProvider client={client}>
      <ProfileScreen />
    </QueryClientProvider>,
  )
  return client
}

/** The row `li` for a kind, addressed by its rendered §6 label. */
function rowOf(label: string): HTMLElement {
  return screen.getByText(label).closest('li') as HTMLElement
}

/** The Notify-me switch inside a row (§9.3: one row per kind, two switches). */
function switchIn(row: HTMLElement): HTMLButtonElement {
  return within(row).getByRole('switch', { name: 'Notify me' }) as HTMLButtonElement
}

async function openNotificationsSection(): Promise<HTMLButtonElement[]> {
  expect(
    screen.queryByRole('region', { name: 'Notifications' }),
    'BLOCKED: §9.3 not implemented — Profile has no "Notifications" region (§9.3 line 868: Profile → Notifications, below Chat display)',
  ).not.toBeNull()
  await waitFor(() => {
    expect(screen.queryAllByRole('switch', { name: 'Notify me' }).length).toBeGreaterThan(0)
  })
  return screen.getAllByRole('switch', { name: 'Notify me' }) as HTMLButtonElement[]
}

// Radix Switch renders a button[role=switch][aria-checked]; its state is
// aria-checked, never .checked (there is no input element).
function isChecked(el: HTMLButtonElement): boolean {
  return el.getAttribute('aria-checked') === 'true'
}

// §15.3 line 1524: a locked switch is aria-disabled but focusable — NOT
// disabled. Since the R5-2 fix both markers must be skipped, or this helper
// picks a locked switch that no click can move (the fe round-2 defect note).
function isUnlocked(el: HTMLButtonElement): boolean {
  return !el.disabled && el.getAttribute('aria-disabled') !== 'true'
}

/** The first unlocked, ON Notify-me switch (§6: task_failed et al.). */
function firstUnlockedOn(switches: HTMLButtonElement[]): HTMLButtonElement {
  const chosen = switches.find((el) => isUnlocked(el) && isChecked(el))
  expect(chosen, 'setup: an unlocked, ON switch exists among the §6 defaults').toBeDefined()
  return chosen!
}

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences())
  apiMocks.updateNotificationPreferences.mockImplementation(async (u) =>
    makePreferences({ revision: (u.base_revision ?? 0) + 1 }),
  )
})

describe('§9.3 save flows', () => {
  it('a save shows "Saving…" then "Saved" (AutoSaveIndicator states, §9.3)', async () => {
    let resolveSave: (p: NotificationPreferences) => void = () => {}
    apiMocks.updateNotificationPreferences.mockImplementationOnce(
      () => new Promise<NotificationPreferences>((resolve) => (resolveSave = resolve)),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)

    fireEvent.click(target)
    expect(
      await screen.findByText('Saving…', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §9.3 auto-save not implemented — flipping a switch saves without an explicit Save button and shows "Saving…"',
    ).not.toBeNull()
    await act(async () => {
      resolveSave(makePreferences({ revision: 2 }))
    })
    expect(await screen.findByText('Saved', {}, { timeout: 2000 }), '§9.3: the indicator ends at "Saved"').not.toBeNull()
  })

  it('a failed save shows "Not saved." with its Retry button (§9.3 line 879)', async () => {
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(new Error('network down'))
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)

    fireEvent.click(target)
    // §9.3 line 879 (clarified 2026-12-02): the indicator reads "Not saved."
    // and the Retry is a SEPARATE control after it — never the joined
    // "Not saved — Retry" sentence.
    expect(
      await screen.findByText('Not saved.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §9.3 save-failure not implemented — the indicator must show "Not saved."',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      '§9.3 line 879: the Retry is its own button next to the text',
    ).not.toBeNull()
    // Visual check rerun I1 (TEAM-LEAD DESIGN PIN, not a spec line — the spec
    // says only that "Not saved." with Retry shows): the failure renders
    // INSIDE the changed row, exactly once — at 375 px the section top can be
    // screens away from the row the user changed. The pin is the
    // preferences-save-failure container and its containment in the changed
    // row's li, not the exact slot within it.
    const boxes = screen.getAllByTestId('preferences-save-failure')
    expect(boxes.length, 'I1: the save failure appears exactly once on the screen').toBe(1)
    const row = target.closest('li')
    expect(row, 'setup: the changed control sits in a row li').not.toBeNull()
    expect(
      within(row!).getByTestId('preferences-save-failure'),
      'I1: the failure is inside the changed row',
    ).not.toBeNull()
    expect(within(boxes[0]!).getByText('Not saved.'), 'I1: "Not saved." sits in the failure box').toBeInTheDocument()
    expect(within(boxes[0]!).getByRole('button', { name: 'Retry' }), 'I1: Retry sits in the failure box').toBeInTheDocument()
  })

  it("409 preferences_changed: FormError \"These settings changed in another tab.\" with Reload settings; the edit stays, and Reload applies the server's current (§7.3, §9.2, §9.3)", async () => {
    // §9.2: the 409 body carries "the current preferences". The server's
    // current moves an UNTOUCHED kind (task_finished on) and keeps task_failed
    // at its §6 default ON — while the user's kept edit says task_failed OFF.
    // Gate1 U13 (pr-test-analyzer F6): the Reload expectation must be ABSENT
    // before Reload (the kept edit and the stale defaults both disagree with
    // it) and PRESENT after, so a no-op Reload cannot pass vacuously. (The
    // old fixture flipped task_failed itself — the SAME value the kept edit
    // already showed — so the post-Reload assertion proved nothing about
    // Reload; CHECK C1-12's Reload half of G2 was unasserted.)
    const base = makePreferences({ revision: 9 })
    const current: NotificationPreferences = {
      ...base,
      global: { ...base.global, task_finished: { notify: true, popup: false } },
    }
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(
      Object.assign(new Error('conflict'), { status: 409, code: 'preferences_changed', body: { error: 'conflict', code: 'preferences_changed', current } }),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)
    const wasChecked = isChecked(target)
    const taskFinished = switchIn(rowOf('Task or plan finished (not scheduled)'))

    fireEvent.click(target)
    expect(
      await screen.findByText('These settings changed in another tab.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §9.3 save conflict not implemented — the pinned FormError copy',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Reload settings' }),
      '§9.3: the conflict offers Reload settings',
    ).not.toBeNull()
    // I1 (TEAM-LEAD DESIGN PIN, not a spec line): the conflict renders INSIDE
    // the changed row, exactly once.
    const conflictBoxes = screen.getAllByTestId('preferences-save-failure')
    expect(conflictBoxes.length, 'I1: the conflict appears exactly once on the screen').toBe(1)
    expect(
      within(target.closest('li')!).getByTestId('preferences-save-failure'),
      'I1: the conflict is inside the changed row',
    ).not.toBeNull()
    expect(
      within(conflictBoxes[0]!).getByRole('button', { name: 'Reload settings' }),
      'I1: Reload settings sits in the failure box',
    ).toBeInTheDocument()
    expect(
      isChecked(target),
      '§9.3: the unsaved edit is kept visible until reload',
    ).toBe(!wasChecked)
    // U13, absent-before: the state Reload is expected to bring does NOT
    // exist yet — the untouched kind still shows the stale default OFF.
    expect(
      isChecked(taskFinished),
      'U13 guard: the server-current state (task_finished on) is absent before Reload — otherwise the post-Reload assertion proves nothing',
    ).toBe(false)

    // Reload settings: the screen reflects the server's current preferences.
    apiMocks.getNotificationPreferences.mockResolvedValue(current)
    fireEvent.click(screen.getByRole('button', { name: 'Reload settings' }))
    await waitFor(
      () => {
        expect(
          isChecked(taskFinished),
          '§9.2: Reload applies the 409 body\'s current — the untouched kind now shows the server\'s truth (ON)',
        ).toBe(true)
      },
      { timeout: 2000 },
    )
    // The kept edit is gone too: task_failed returns to the server's value
    // (its §6 default ON), not the user's rejected OFF.
    expect(
      isChecked(target),
      "§9.2/§9.3: Reload replaces the kept edit with the server's current — task_failed is back ON",
    ).toBe(true)
  })

  it('400: the FormError shows the reason and the switch returns to its saved value (§9.3, §9.2)', async () => {
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(
      Object.assign(new Error('locked'), { status: 400, code: 'notification_switch_locked' }),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)
    const savedValue = isChecked(target)

    fireEvent.click(target)
    const alert = await screen.findByRole('alert', {}, { timeout: 2000 }).catch(() => null)
    expect(
      alert,
      'BLOCKED: §9.3 save rejection not implemented — a FormError announces the reason',
    ).not.toBeNull()
    // W7 (fe report): §9.3 keeps "Not saved — Retry" for network/5xx failures
    // (line 879); a 400 is a different row — "FormError with the reason; the
    // switch returns to its saved value" (line 880), with NO indicator state.
    // The FormError copy itself carries the reason text.
    expect(alert!.textContent, '§9.3 line 880: the FormError shows the reason').not.toBe('')
    // The reason for this §9.2 code is the pinned example sentence itself
    // (§9.3 line 880: "e.g. \"This switch is always on.\"").
    expect(
      await screen.findByText('This switch is always on.', {}, { timeout: 2000 }).catch(() => null),
      '§9.3 line 880: the rejection reason is exactly "This switch is always on."',
    ).not.toBeNull()
    // I1 (TEAM-LEAD DESIGN PIN, not a spec line): the rejection renders
    // INSIDE the changed row, exactly once.
    const rejectBoxes = screen.getAllByTestId('preferences-save-failure')
    expect(rejectBoxes.length, 'I1: the rejection appears exactly once on the screen').toBe(1)
    expect(
      within(target.closest('li')!).getByTestId('preferences-save-failure'),
      'I1: the rejection is inside the changed row',
    ).not.toBeNull()
    expect(
      within(rejectBoxes[0]!).getByText('This switch is always on.'),
      'I1: the reason sits in the failure box',
    ).toBeInTheDocument()

    await waitFor(
      () => {
        expect(
          isChecked(target),
          '§9.3: the switch returns to its saved value after the 400',
        ).toBe(savedValue)
      },
      { timeout: 2000 },
    )
    // §9.3 line 880: a 400 has NO indicator state at all — neither the
    // "Not saved." text (line 879's network/5xx copy) nor its Retry button.
    // (The old negative checked the retired joined sentence, which the
    // wording ruling made a tautology; this checks the spec's actual rule.)
    expect(
      screen.queryByText('Not saved.'),
      '§9.3 line 880: a 400 never shows the "Not saved." indicator state',
    ).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      '§9.3 line 880: a 400 offers no Retry',
    ).toBeNull()
  })
})

describe('§9.3 save flows (continued: serialised, queued and retried saves)', () => {
  it('serialised auto-saves: one request in flight; the next edit queues until it lands (§9.2)', async () => {
    let resolveFirst: (p: NotificationPreferences) => void = () => {}
    apiMocks.updateNotificationPreferences.mockImplementationOnce(
      () => new Promise<NotificationPreferences>((resolve) => (resolveFirst = resolve)),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const first = firstUnlockedOn(switches)
    const second = switches.filter((el) => isUnlocked(el) && el !== first)[1]

    fireEvent.click(first)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    fireEvent.click(second)
    expect(
      apiMocks.updateNotificationPreferences,
      'BLOCKED: §9.2 serialised auto-saves not implemented — a second edit while one save is in flight must queue, not fire',
    ).toHaveBeenCalledTimes(1)

    await act(async () => {
      resolveFirst(makePreferences({ revision: 2 }))
    })
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
  })

  // Gate1 U11 (pr-test-analyzer F4): the save tests never pinned WHAT the
  // PATCH saves. §7.3: "field-level partial update" — the body carries
  // exactly the changed field (this flip touches notify only, so no popup
  // key, no other kind), base_revision is the stored revision from the GET,
  // and no workspace member rides along on a global-only edit.
  it('gate1 U11: the auto-save PATCH pins exactly the saved values (§7.3 field-level partial update)', async () => {
    // A non-zero stored revision, so the pin shows base_revision MIRRORS the
    // GET document rather than a constant (makePreferences defaults to 0).
    apiMocks.getNotificationPreferences.mockResolvedValue(makePreferences({ revision: 7 }))
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)

    fireEvent.click(target)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    const patch = apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]
    expect(patch?.base_revision, '§9.2: base_revision is the stored revision (the GET document: 7)').toBe(7)
    expect(
      patch?.global,
      '§7.3: exactly the flipped field — no popup key, no other kind',
    ).toEqual({ task_failed: { notify: false } })
    expect(patch?.workspaces, '§7.3: no workspace member on a global-only edit').toBeUndefined()
  })

  // Gate1 U2 (code-reviewer F3): a successful save must RETIRE its edit from
  // the overlay. §7.3 makes PATCH a field-level partial update, so the next
  // save carries only what the user changed SINCE — re-sending an
  // acknowledged field clobbers whatever another tab saved in between.
  it('gate1 U2: after a successful save, the next PATCH carries only the new edit — never the acknowledged one', async () => {
    const client = renderScreenWithClient()
    // PATCH1 accepted: the server doc now has task_failed off at revision 8.
    const afterFirstSave = {
      ...makePreferences({ revision: 8 }),
      global: { ...makePreferences().global, task_failed: { notify: false, popup: true } },
    }
    apiMocks.updateNotificationPreferences.mockImplementationOnce(async () => afterFirstSave)
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)

    fireEvent.click(target)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    expect(
      apiMocks.updateNotificationPreferences.mock.calls[0]?.[0]?.global,
      'setup: the first save sends exactly the first edit',
    ).toEqual({ task_failed: { notify: false } })

    // ANOTHER TAB saves meanwhile: on the server task_failed is back ON —
    // the cache this tab reads now holds that document at revision 9.
    client.setQueryData(NOTIFICATION_PREFERENCES_KEY, makePreferences({ revision: 9 }))

    // The user flips a DIFFERENT kind (§6 default: task_started off → on).
    fireEvent.click(switchIn(rowOf('Task or plan started')))
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
    const patch2 = apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]
    expect(patch2?.base_revision, "§9.2: base_revision is the stored revision (the other tab's 9)").toBe(9)
    expect(
      patch2?.global,
      "BLOCKED: gate1 U2 not implemented — the acknowledged task_failed edit is re-sent (off) over the other tab's change (§7.3: field-level partial update)",
    ).toEqual({ task_started: { notify: true } })
  })

  // Gate1 U4 (silent-failure F2): a 400 rejects the WHOLE update (§9.2), so
  // the rejected edit reverts (§9.3 line 880) — but the edit queued behind
  // the in-flight save was made against the pre-rejection screen and must
  // still save ("later edits are queued and coalesced", §9.2): never
  // idle-with-lost-edit.
  it('gate1 U4: a rejected save reverts its own edit and still sends the edit queued behind it', async () => {
    let rejectFirst: (err: unknown) => void = () => {}
    apiMocks.updateNotificationPreferences.mockImplementationOnce(
      () => new Promise<NotificationPreferences>((_, reject) => (rejectFirst = reject)),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches) // task_failed, §6 default ON
    const started = switchIn(rowOf('Task or plan started')) // §6 default OFF

    fireEvent.click(target)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    // The second edit queues while the first save is in flight (§9.2).
    fireEvent.click(started)
    expect(apiMocks.updateNotificationPreferences, 'setup: the second edit is queued, not sent').toHaveBeenCalledTimes(1)

    // The first save is REJECTED (400 notification_switch_locked, §9.2).
    await act(async () => {
      rejectFirst(Object.assign(new Error('locked'), { status: 400, code: 'notification_switch_locked' }))
    })

    // §9.3 line 880: the REJECTED edit reverts to its saved value…
    await waitFor(() => {
      expect(
        isChecked(target),
        'BLOCKED: gate1 U4 not implemented — the rejected edit is not reverted (the revert guard skips whenever any later edit is queued)',
      ).toBe(true)
    })
    // …and §9.2: the queued edit still saves, on its own.
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences, '§9.2: the queued edit is sent after the rejection').toHaveBeenCalledTimes(2)
    })
    expect(
      apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]?.global,
      '§9.2: the queued edit is sent alone — the rejected edit is not re-sent with it',
    ).toEqual({ task_started: { notify: true } })
  })

  // Red10 item 3 (developer U4 extra): the §9.3 line-879 row is "Save failed
  // (network, 5xx) → AutoSaveIndicator 'Not saved.' with Retry" — and the
  // revert language ("the switch returns to its saved value") belongs ONLY to
  // the line-880 400 row. So on a 5xx every unsaved edit — the failed save's
  // own edit AND the edit queued behind it — stays visibly edited; nothing
  // auto-sends on the failure (Retry is the offered path, §1509), and the
  // Retry send carries the queued edits coalesced (§9.2: "later edits are
  // queued and coalesced") with the stored revision as base_revision.
  it('any other failure (5xx): "Not saved." with Retry keeps every unsaved edit visible, and Retry re-sends them coalesced (§9.3 line 879, §9.2)', async () => {
    let rejectFirst: (err: unknown) => void = () => {}
    apiMocks.updateNotificationPreferences.mockImplementationOnce(
      () => new Promise<NotificationPreferences>((_, reject) => (rejectFirst = reject)),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches) // task_failed, §6 default ON
    const started = switchIn(rowOf('Task or plan started')) // §6 default OFF

    fireEvent.click(target)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    // The second edit queues while the first save is in flight (§9.2).
    fireEvent.click(started)
    expect(apiMocks.updateNotificationPreferences, 'setup: the second edit is queued, not sent').toHaveBeenCalledTimes(1)
    // Absent-before guard (gate1 U13's discipline): both edits ARE on the
    // screen while the save is in flight, so the kept-edit assertions below
    // can only be satisfied by the failure path preserving them.
    expect(isChecked(target), 'setup: the first edit shows optimistically (task_failed flipped off)').toBe(false)
    expect(isChecked(started), 'setup: the queued edit shows optimistically (task_started flipped on)').toBe(true)

    // The in-flight save fails the §9.3 line-879 way (a 5xx).
    await act(async () => {
      rejectFirst(Object.assign(new Error('server exploded'), { status: 500 }))
    })

    expect(
      await screen.findByText('Not saved.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §9.3 line 879 save-failure not implemented — a 5xx must show the "Not saved." indicator state',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      '§9.3 line 879: the failure offers its Retry button',
    ).not.toBeNull()
    // The failure auto-sends nothing: Retry is the offered path, not a
    // background resend.
    expect(
      apiMocks.updateNotificationPreferences,
      '§9.3/§9.2: the failure does not auto-send the queued edit — the user drives Retry',
    ).toHaveBeenCalledTimes(1)
    // Line 880's revert belongs to the 400 row only: on a 5xx BOTH edits
    // keep their edited values (§9.3 line 879 names no revert).
    expect(
      isChecked(target),
      '§9.3 line 879: the failed save\'s own edit stays visibly edited (no revert — that is the 400 row)',
    ).toBe(false)
    expect(
      isChecked(started),
      '§9.3 line 879: the queued edit stays visibly edited through the failure',
    ).toBe(true)

    // Retry: the queued edits go out COALESCED (§9.2), base_revision is the
    // stored revision (§9.2: the GET document — makePreferences revision 0).
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2)
    })
    const retried = apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]
    expect(
      retried?.global,
      'BLOCKED: §9.2 coalescing on Retry not implemented — Retry must re-send BOTH unsaved edits in the one PATCH',
    ).toEqual({ task_failed: { notify: false }, task_started: { notify: true } })
    expect(retried?.base_revision, '§9.2: base_revision is the stored revision (0)').toBe(0)
    // §1509: Retry succeeds → "Saved".
    expect(await screen.findByText('Saved', {}, { timeout: 2000 }), '§1509: the Retry lands on "Saved"').not.toBeNull()
  })
})

describe('§9.1 unreadable file — confirm before replacing', () => {
  it('unreadable: the banner shows, and the first save confirms then sends replace_unreadable: true (§9.1, §9.2, §9.3)', async () => {
    apiMocks.getNotificationPreferences.mockResolvedValue(
      makePreferences({ load_state: 'unreadable' }),
    )
    // The fake server answers any PATCH; the assertion below is what the
    // BROWSER SENT (replace_unreadable), not what the server did with it.
    apiMocks.updateNotificationPreferences.mockImplementation(async (u) =>
      makePreferences({ revision: (u.base_revision ?? 0) + 1 }),
    )
    renderScreen()
    const switches = await openNotificationsSection()

    expect(
      screen.queryByText('Your saved notification settings could not be read. Defaults are in effect.'),
      'BLOCKED: §9.3 unreadable state not implemented — the pinned banner copy with Retry',
    ).not.toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Retry' }),
      '§9.3: the unreadable banner offers Retry',
    ).not.toBeNull()

    const target = firstUnlockedOn(switches)
    fireEvent.click(target)

    // The FIRST save opens the confirm-dialog "Replace the saved settings?".
    const dialog = await screen.findByRole('alertdialog', {}, { timeout: 2000 }).catch(() => null)
    expect(
      dialog,
      'BLOCKED: §9.1 replace-unreadable confirm not implemented — the first save must ask before replacing',
    ).not.toBeNull()
    expect(
      within(dialog!).queryByText('Replace the saved settings?'),
      '§9.3: the confirm-dialog carries the pinned copy',
    ).not.toBeNull()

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
    })
  })

  // Gate1 U3 (silent-failure F1): the file became unreadable AFTER the load —
  // the screen loaded with load_state ok, and the FIRST save answers 409
  // preferences_unreadable (G2: no `current`). Confirming the replace must
  // send replace_unreadable: true on the retry, or the same 409 comes back
  // and the confirm-replace loops forever.
  it('gate1 U3: a file that turned unreadable after load — confirming the replace sends replace_unreadable: true, once', async () => {
    // The file is readable at load time…
    let fileReadable = true
    apiMocks.getNotificationPreferences.mockImplementation(async () =>
      makePreferences({ load_state: fileReadable ? 'ok' : 'unreadable' }),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)

    // …and turns unreadable before the first save; that save answers the
    // §7.3 conflict body with code preferences_unreadable and NO current.
    apiMocks.updateNotificationPreferences
      .mockImplementationOnce(async () => {
        fileReadable = false
        throw Object.assign(new Error('unreadable'), {
          status: 409,
          code: 'preferences_unreadable',
          body: { error: 'saved notification settings could not be read', code: 'preferences_unreadable' },
        })
      })
      .mockResolvedValueOnce(makePreferences({ load_state: 'ok', revision: 8 }))

    fireEvent.click(target)
    const dialog = await screen.findByRole('alertdialog', {}, { timeout: 2000 }).catch(() => null)
    expect(
      dialog,
      'BLOCKED: §9.1 not implemented — a 409 preferences_unreadable must open the replace confirm',
    ).not.toBeNull()
    expect(
      within(dialog!).queryByText('Replace the saved settings?'),
      '§9.3: the confirm-dialog carries the pinned copy',
    ).not.toBeNull()

    const confirm = dialog!.querySelector('[data-confirm-dialog-action]') as HTMLButtonElement | null
    expect(confirm, 'the catalogue confirm-dialog exposes its confirm action').not.toBeNull()
    await act(async () => {
      fireEvent.click(confirm!)
    })

    await waitFor(() => {
      const sent = apiMocks.updateNotificationPreferences.mock.calls[1]?.[0]
      expect(
        sent?.replace_unreadable,
        'BLOCKED: gate1 U3 not implemented — the confirmed replace derives replace_unreadable from the stale GET load_state (still ok), so it stays false and the confirm-replace loops',
      ).toBe(true)
    })
    // No loop: the confirmed save lands, the dialog stays gone.
    expect(
      await screen.findByText('Saved', {}, { timeout: 2000 }),
      'the confirmed save ends at "Saved" — no confirm-replace loop',
    ).not.toBeNull()
    expect(screen.queryByRole('alertdialog'), 'the confirm dialog is gone after the confirmed save').toBeNull()
  })
})

// #1604 S1, developer round-7 case 9 (CA fit, founder Q88 A; team-lead
// addendum: a response for the previous account must not fill anything):
// a PATCH answering after the signed-in user changed belongs to the previous
// account — it writes neither the cache nor the overlay, and the edit queued
// behind it never sends. The cache drop for the NEXT user's fresh load is
// pinned at the shell level (AppShell.test.tsx, same listener).
describe('#1604 S1: a preferences save answering after the sign-out writes nothing (case 9)', () => {
  it('Alice’s PATCH is in flight with a queued edit behind it; the user changes; the PATCH resolves — no second PATCH, no cache write', async () => {
    let resolveFirst: (p: NotificationPreferences) => void = () => {}
    apiMocks.updateNotificationPreferences.mockImplementationOnce(
      () => new Promise<NotificationPreferences>((resolve) => (resolveFirst = resolve)),
    )
    const client = renderScreenWithClient()
    const switches = await openNotificationsSection()
    const first = firstUnlockedOn(switches)
    const second = switches.filter((el) => isUnlocked(el) && el !== first)[1]

    fireEvent.click(first)
    await waitFor(() => {
      expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1)
    })
    fireEvent.click(second)
    expect(
      apiMocks.updateNotificationPreferences,
      'setup: the second edit queued behind the in-flight PATCH (§9.2)',
    ).toHaveBeenCalledTimes(1)

    // The account changes while the PATCH is in flight (sign-out, then Bob
    // signs in — the epoch moves on the sign-out, the only place it must).
    act(() => {
      useAuthStore.getState().clearAuth()
      useAuthStore.getState().setUsername('bob')
    })

    await act(async () => {
      resolveFirst(makePreferences({ revision: 1 }))
    })
    await act(async () => {
      await Promise.resolve()
    })

    expect(
      apiMocks.updateNotificationPreferences,
      'BLOCKED: S1 case 9 not implemented — the edit queued behind Alice’s PATCH sent after the user changed',
    ).toHaveBeenCalledTimes(1)
    expect(
      client.getQueryData<NotificationPreferences>(NOTIFICATION_PREFERENCES_KEY)?.revision,
      'the late response never entered the cache — the next user’s load cannot ride Alice’s answer',
    ).toBe(0)
  })
})

// Round 9 N2 (Mac silent-failure review, incl. the 11:43Z variant): a
// refused save's reason belongs to ITS row. The save flow serialises —
// an edit made while a PATCH is in flight queues behind it (§9.2) — so a
// refused A followed by a queued B is the normal sequence, and whichever
// way B's save ends, A's reason must stay beside A's switch and never
// land under B's (§9.3: the 400 reason renders in the changed row; the
// other-failure row shows "Not saved." with Retry, line 879).
describe('round 9 N2: a refused reason stays under its own switch after a queued save', () => {
  /** A: task_failed (the §6 default-ON row), B: Task or plan started. */
  async function setupTwoSwitches() {
    renderScreen()
    const switches = await openNotificationsSection()
    const a = firstUnlockedOn(switches) // task_failed, §6 default ON
    const b = switchIn(rowOf('Task or plan started')) // §6 default OFF
    return { a, b }
  }

  function patchCalls(): NotificationPreferencesUpdate[] {
    return apiMocks.updateNotificationPreferences.mock.calls.map((c) => c[0])
  }

  it('A is refused (400) while B is queued; B’s save then succeeds — A’s reason stays under A, and B’s row shows none', async () => {
    let rejectFirst: (err: unknown) => void = () => {}
    let resolveSecond: (p: NotificationPreferences) => void = () => {}
    apiMocks.updateNotificationPreferences
      .mockImplementationOnce(
        () => new Promise<NotificationPreferences>((_, reject) => (rejectFirst = reject)),
      )
      .mockImplementationOnce(
        () => new Promise<NotificationPreferences>((resolve) => (resolveSecond = resolve)),
      )
    const { a, b } = await setupTwoSwitches()

    fireEvent.click(a)
    await waitFor(() => expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1))
    fireEvent.click(b)
    expect(apiMocks.updateNotificationPreferences, 'setup: B queued behind A’s in-flight save (§9.2)').toHaveBeenCalledTimes(1)

    // A’s save answers 400: the switch reverts and the reason shows (§9.3
    // line 880); the queued B then goes out (U4).
    await act(async () => {
      rejectFirst(Object.assign(new Error('locked'), { status: 400, code: 'notification_switch_locked' }))
    })
    await waitFor(() => expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2))
    expect(
      patchCalls()[1]?.global,
      'the queued save carries B’s edit, not A’s reverted one',
    ).toEqual({ task_started: { notify: true } })
    expect(
      await screen.findByText('This switch is always on.', {}, { timeout: 2000 }).catch(() => null),
      '§9.3: A’s refusal reason is shown',
    ).not.toBeNull()

    // B’s save succeeds.
    await act(async () => {
      resolveSecond(makePreferences({ revision: 2 }))
    })
    await act(async () => {
      await Promise.resolve()
    })

    const aRow = a.closest('li') as HTMLElement
    const bRow = b.closest('li') as HTMLElement
    expect(
      within(aRow).getByTestId('preferences-save-failure').textContent,
      'BLOCKED: N2 not implemented — A’s reason did not stay beside A’s switch after the queued save landed',
    ).toContain('This switch is always on.')
    expect(
      within(bRow).queryByTestId('preferences-save-failure'),
      'B’s saved row shows no failure',
    ).toBeNull()
    expect(screen.getAllByTestId('preferences-save-failure').length, 'the refusal appears exactly once (I1)').toBe(1)
  })

  it('the 11:43Z variant: A refused (400), B’s follow-up save fails (500) — A’s reason never appears under B; B shows its own "Not saved." + Retry', async () => {
    let rejectFirst: (err: unknown) => void = () => {}
    let rejectSecond: (err: unknown) => void = () => {}
    apiMocks.updateNotificationPreferences
      .mockImplementationOnce(
        () => new Promise<NotificationPreferences>((_, reject) => (rejectFirst = reject)),
      )
      .mockImplementationOnce(
        () => new Promise<NotificationPreferences>((_, reject) => (rejectSecond = reject)),
      )
    const { a, b } = await setupTwoSwitches()

    fireEvent.click(a)
    await waitFor(() => expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(1))
    fireEvent.click(b)
    await act(async () => {
      rejectFirst(Object.assign(new Error('locked'), { status: 400, code: 'notification_switch_locked' }))
    })
    await waitFor(() => expect(apiMocks.updateNotificationPreferences).toHaveBeenCalledTimes(2))
    await act(async () => {
      rejectSecond(Object.assign(new Error('boom'), { status: 500 }))
    })
    expect(
      await screen.findByText('Not saved.', {}, { timeout: 2000 }).catch(() => null),
      '§9.3 line 879: B’s failure shows "Not saved."',
    ).not.toBeNull()
    expect(
      screen.getByRole('button', { name: 'Retry' }),
      '§9.3 line 879: with its own Retry action',
    ).toBeInTheDocument()

    expect(
      within(a.closest('li') as HTMLElement).getByTestId('preferences-save-failure').textContent,
      '§9.3 / N2: A’s refusal reason stays beside A’s switch after B’s save fails',
    ).toContain('This switch is always on.')

    const bRow = b.closest('li') as HTMLElement
    const bBox = within(bRow).queryByTestId('preferences-save-failure')
    expect(
      bBox?.textContent ?? '',
      'BLOCKED: N2 (11:43Z) not implemented — A’s refusal reason leaked into B’s row when B’s own save failed',
    ).not.toContain('This switch is always on.')
    // If any row still shows the refusal box, it must be A’s own (the
    // brief pins only: never under B).
    for (const box of screen.queryAllByTestId('preferences-save-failure')) {
      const inB = bRow.contains(box)
      expect(
        box.textContent.includes('This switch is always on.') && inB,
        'A’s refusal reason must never render under B’s row',
      ).toBe(false)
    }
    void a
  })
})
