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

  it('409 preferences_changed: FormError "These settings changed in another tab." with Reload settings; the edit stays, and Reload applies the server\'s current (§7.3, §9.2, §9.3)', async () => {
    // §9.2: the 409 body carries "the current preferences". The server's
    // current flips the first unlocked-on kind (§6 defaults: task_failed) off
    // — so "Reload settings" has an observable outcome that differs from BOTH
    // the kept edit and the stale defaults. An implementation that only shows
    // the sentence and the button while ignoring `current` fails here
    // (CHECK C1-12: the Reload half of G2 was unasserted).
    const base = makePreferences({ revision: 9 })
    const taskFailedOn = base.global['task_failed'] ?? { notify: true, popup: true }
    const current: NotificationPreferences = {
      ...base,
      global: { ...base.global, task_failed: { ...taskFailedOn, notify: false } },
    }
    apiMocks.updateNotificationPreferences.mockRejectedValueOnce(
      Object.assign(new Error('conflict'), { status: 409, code: 'preferences_changed', body: { error: 'conflict', code: 'preferences_changed', current } }),
    )
    renderScreen()
    const switches = await openNotificationsSection()
    const target = firstUnlockedOn(switches)
    const wasChecked = isChecked(target)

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

    // Reload settings: the screen reflects the server's current preferences.
    apiMocks.getNotificationPreferences.mockResolvedValue(current)
    fireEvent.click(screen.getByRole('button', { name: 'Reload settings' }))
    await waitFor(
      () => {
        expect(
          isChecked(target),
          '§9.2: Reload applies the 409 body\'s current — the switch shows the server\'s truth',
        ).toBe(false)
      },
      { timeout: 2000 },
    )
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
})
