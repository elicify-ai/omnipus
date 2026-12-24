// popupHost.test.tsx — T-21, the §10.1 pop-up host (R-PU-1…6; D21, D30, D31,
// D39, D70, D77) plus the O-6 screen-side suppression function (§1.6).
//
// ORACLE: notifications spec §10.1 table — source (only created + popup:true),
// host (the existing bottom-right ToastContainer), durations (info/success
// 5,000 ms; warning 10,000 ms; error and needs_you until dismissed), pause on
// hover/focus resuming with the REMAINING time, cap ≤ 3 with "+N more — open
// notifications" opening the centre, a freed slot refilled with FULL duration,
// ≤ 1 target action + "Dismiss", removal on resolved/deleted/cleared, D70
// suppression in the open AND visible chat, polite host with role="alert" for
// error/needs_you, announce-once. §1.6 O-6 pins the suppression function's
// inputs: useSessionStore.activeSessionId + document.visibilityState. Never
// the code under test.
//
// SEAM: the REAL ToastContainer (the §10.1-pinned host) rendered alone, fed
// through the production frame path (chat handleFrame → notifications store).
// MOCK BOUNDARY: '@tanstack/react-router' (navigation oracle) and a mock
// socket in the real connection store (D39 "never approves in place"). The
// legacy toast store is deliberately left real — a GREEN that still passes
// because of a seeded legacy toast would be a false pass.

import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'

import { ToastContainer } from '@/components/ui/toast-container'
import { useAuthStore } from '@/store/auth'
import { useNotificationsStore } from '@/store/notifications'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useConnectionStore } from '@/store/connection'
import { ApiError } from '@/lib/api-error'
import { parseFrameSafe, type ServerFrame, type WsConnection } from '@/lib/ws'
import stopInputs from '../../../tests/e2e/fixtures/stop-notice-frames.json'
import {
  makeChangedFrame,
  makeClearedFrame,
  makeCreatedFrame,
  makeDeletedFrame,
  makeNotification,
} from '@/test/notifications-harness'

// The system-lines store (§7.5). import.meta.glob matches only files that
// exist, so a tree without the module fails the row by name instead of the
// whole file failing to load.
const systemLines = Object.values(
  import.meta.glob<{
    getSystemLines?: (sessionId: string) => unknown
    useSystemLinesStore?: { setState(state: { bySession: Record<string, never> }): void }
  }>('/src/store/chat/system-lines.ts', { eager: true }),
)[0]

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

// §7.6 line 708: the §10.1 action's chat target is loaded through the normal
// authenticated call BEFORE the move. This stand-in sits at the REST process
// edge so the action's outcome is deterministic; everything else in the
// module stays real (before red8 the real fetchSessionDetail ran against
// jsdom's URL-less fetch, making the action's navigation timing accidental).
const apiMocks = vi.hoisted(() => ({
  fetchSessionDetail: vi.fn<(id: string) => Promise<unknown>>(),
}))
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSessionDetail: (id: string) => apiMocks.fetchSessionDetail(id),
  }
})

const socket = { send: vi.fn<WsConnection['send']>() }

function popup(id: string, over: Parameters<typeof makeNotification>[0] = {}) {
  return makeCreatedFrame(makeNotification({ id, ...over }), true)
}

/** Every element whose (alert/status) role and text match one pop-up. */
function popupsShowing(title: string): HTMLElement[] {
  return [...screen.queryAllByRole('status'), ...screen.queryAllByRole('alert')].filter((el) =>
    el.textContent?.includes(title),
  )
}

function expectShown(title: string, message: string) {
  expect(
    popupsShowing(title).length,
    message,
  ).toBe(1)
}

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.fetchSessionDetail.mockResolvedValue({})
  useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
  systemLines?.useSystemLinesStore?.setState({ bySession: {} })
  useUiStore.setState({ notificationPanelOpen: false })
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  })
  socket.send.mockReset().mockReturnValue(true)
  useConnectionStore.getState().setConnection(socket as unknown as WsConnection)
  useConnectionStore.getState().setConnected(true)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('§10.1 durations — 5s / 10s / sticky, pause with remaining time', () => {
  it('success dismisses itself after 5,000 ms (§10.1 Duration)', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-info', { type: 'task_finished', severity: 'success', title: 'Done notice' }))
    })
    expectShown(
      'Done notice',
      'BLOCKED: §10.1 pop-up host not implemented — a created frame with popup:true must show in the ToastContainer',
    )
    act(() => vi.advanceTimersByTime(4_900))
    expectShown('Done notice', '§10.1: success/info holds 5,000 ms — still shown at 4.9 s')
    act(() => vi.advanceTimersByTime(200))
    expect(popupsShowing('Done notice').length, '§10.1: gone after 5,000 ms').toBe(0)
  })

  it('warning holds 10,000 ms (§10.1 Duration)', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-warn', { type: 'knowledge_drift', severity: 'warning', title: 'Warn notice' }))
    })
    expectShown('Warn notice', 'BLOCKED: §10.1 pop-up host not implemented')
    act(() => vi.advanceTimersByTime(9_900))
    expectShown('Warn notice', '§10.1: warning holds 10,000 ms — still shown at 9.9 s')
    act(() => vi.advanceTimersByTime(300))
    expect(popupsShowing('Warn notice').length, '§10.1: warning gone after 10,000 ms').toBe(0)
  })

  it('error and needs_you stay until dismissed — no timeout at all (§10.1 Duration)', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-err', { type: 'schedule_failed', severity: 'error', title: 'Error notice' }))
    })
    act(() => {
      useChatStore.getState().handleFrame(
        popup('p-need', { type: 'approval_requested', severity: 'needs_you', title: 'Needs-you notice', target: { screen: 'chat', session_id: 'sess-9' } }),
      )
    })
    expectShown('Error notice', 'BLOCKED: §10.1 pop-up host not implemented')
    expectShown('Needs-you notice', 'BLOCKED: §10.1 pop-up host not implemented')
    act(() => vi.advanceTimersByTime(60_000))
    expectShown('Error notice', '§10.1: error is sticky — still shown after 60 s')
    expectShown('Needs-you notice', '§10.1: needs_you is sticky — still shown after 60 s')
  })

  it('pointer hover pauses the countdown; leaving resumes with the REMAINING time (§10.1)', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-hover', { type: 'task_finished', severity: 'success', title: 'Hover notice' }))
    })
    act(() => vi.advanceTimersByTime(3_000)) // 2,000 ms remain

    expectShown(
      'Hover notice',
      'BLOCKED: §10.1 pop-up host not implemented — the pop-up must show before the pause can be pinned',
    )
    const toast = popupsShowing('Hover notice')[0]
    fireEvent.pointerEnter(toast)
    act(() => vi.advanceTimersByTime(5_000))
    expectShown('Hover notice', '§10.1: hover pauses the countdown — a full fresh duration elapsed, still shown')

    fireEvent.pointerLeave(toast)
    act(() => vi.advanceTimersByTime(1_500))
    expectShown('Hover notice', '§10.1: resume uses the remaining 2,000 ms — 1.5 s later still shown')
    act(() => vi.advanceTimersByTime(600))
    expect(popupsShowing('Hover notice').length, '§10.1: the remaining 500 ms finish it').toBe(0)
  })

  it('keyboard focus inside pauses the countdown; blur resumes it (§10.1)', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-focus', { type: 'task_finished', severity: 'success', title: 'Focus notice' }))
    })
    act(() => vi.advanceTimersByTime(3_000))

    expectShown(
      'Focus notice',
      'BLOCKED: §10.1 pop-up host not implemented — the pop-up must show before the pause can be pinned',
    )
    const toast = popupsShowing('Focus notice')[0]
    const inside = toast.querySelector('button') as HTMLElement
    expect(inside, 'the pop-up carries focusable content').not.toBeNull()
    fireEvent.focus(inside)
    act(() => vi.advanceTimersByTime(5_000))
    expectShown('Focus notice', '§10.1: keyboard focus inside pauses the countdown')

    fireEvent.blur(inside)
    act(() => vi.advanceTimersByTime(2_100))
    expect(popupsShowing('Focus notice').length, '§10.1: blur resumes with the remaining time').toBe(0)
  })
})

describe('§10.1 cap — ≤ 3 visible, "+N more", freed slot with full duration', () => {
  it('a fourth and fifth pop-up collapse into "+2 more — open notifications" that opens the centre', () => {
    render(<ToastContainer />)
    for (let i = 1; i <= 5; i++) {
      act(() => {
        useChatStore.getState().handleFrame(popup(`p-cap-${i}`, { type: 'task_finished', severity: 'success', title: `Cap ${i}` }))
      })
    }
    // Positive control: the host shows pop-ups at all before the cap is judged.
    expectShown(
      'Cap 1',
      'BLOCKED: §10.1 pop-up host not implemented — pop-ups must show before the cap can bind',
    )
    // §10.1 Cap: "≤ 3 visible … further ones collapse into one line". Across
    // ALL five arrivals exactly three pop-ups may be on screen — a host that
    // shows a fourth (or all five) fails, and so does one that never fills
    // the three slots.
    const visibleTotal = ['Cap 1', 'Cap 2', 'Cap 3', 'Cap 4', 'Cap 5'].reduce(
      (n, title) => n + popupsShowing(title).length,
      0,
    )
    expect(visibleTotal, '§10.1 cap: exactly three pop-ups are visible (≤ 3, no duplicates counted)').toBe(3)
    const more = screen.queryByText('+2 more — open notifications')
    expect(
      more,
      'BLOCKED: §10.1 cap overflow not implemented — "+N more — open notifications" line',
    ).not.toBeNull()
    fireEvent.click(more!)
    expect(
      useUiStore.getState().notificationPanelOpen,
      '§10.1: the overflow line opens the centre, where every hidden pop-up is recoverable (MAJ-015)',
    ).toBe(true)
  })

  it('a resolved pop-up frees its slot and the oldest queued one takes it with its FULL duration', () => {
    vi.useFakeTimers()
    render(<ToastContainer />)
    for (let i = 1; i <= 4; i++) {
      act(() => {
        useChatStore.getState().handleFrame(popup(`p-slot-${i}`, { type: 'task_finished', severity: 'success', title: `Slot ${i}` }))
      })
    }
    expectShown('Slot 1', 'BLOCKED: §10.1 pop-up host not implemented — three must show before the cap can bind')
    act(() => vi.advanceTimersByTime(4_500)) // 500 ms left on the first three
    expect(popupsShowing('Slot 4').length, '§10.1: the 4th is queued behind the cap').toBe(0)

    act(() => {
      useChatStore.getState().handleFrame(
        // RED11 fixture fix (team-lead item 2): a resolve is a saved change
        // that raises the store revision (§8.4.1 line ~797), so the resolved
        // frame must carry revision 2 — the old default (1) equals the
        // created frame's revision and is now refused as a replay
        // (§8.4.3 line ~809 "only when its revision is newer", U12b).
        makeChangedFrame('resolved', makeNotification({ id: 'p-slot-2', type: 'task_finished', severity: 'success', title: 'Slot 2', read: true, resolved_at_ms: 1, revision: 2 })),
      )
    })
    expectShown(
      'Slot 4',
      'BLOCKED: §10.1 slot refill not implemented — a resolved pop-up frees its slot; the oldest queued one takes it',
    )

    act(() => vi.advanceTimersByTime(4_600))
    expectShown('Slot 4', '§10.1: the queued pop-up restarts with its FULL 5,000 ms (4.6 s in, still shown)')
    act(() => vi.advanceTimersByTime(500))
    expect(popupsShowing('Slot 4').length, '§10.1: its own full duration then finishes it').toBe(0)
  })
})

describe('§10.1 removal, actions, D70 suppression, announcements', () => {
  it('resolved, deleted and cleared each remove a showing pop-up (§10.1 Remove)', () => {
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-r', { type: 'task_finished', severity: 'success', title: 'Remove resolved' }))
    })
    expectShown('Remove resolved', 'BLOCKED: §10.1 pop-up host not implemented')
    act(() => {
      useChatStore.getState().handleFrame(
        // RED11 fixture fix (team-lead item 2): the resolved frame carries
        // revision 2 — a resolve raises the store revision (§8.4.1 line ~797);
        // the old default (1) was refused as a replay (§8.4.3 line ~809).
        makeChangedFrame('resolved', makeNotification({ id: 'p-r', type: 'task_finished', severity: 'success', title: 'Remove resolved', read: true, resolved_at_ms: 1, revision: 2 })),
      )
    })
    expect(popupsShowing('Remove resolved').length, '§10.1: resolved removes the pop-up').toBe(0)

    act(() => {
      useChatStore.getState().handleFrame(popup('p-d', { type: 'task_finished', severity: 'success', title: 'Remove deleted' }))
    })
    act(() => {
      useChatStore.getState().handleFrame(makeDeletedFrame('p-d', { revision: 2 }))
    })
    expect(popupsShowing('Remove deleted').length, '§10.1: notification_deleted removes the pop-up').toBe(0)

    act(() => {
      useChatStore.getState().handleFrame(popup('p-c', { type: 'task_finished', severity: 'success', title: 'Remove cleared' }))
    })
    act(() => {
      useChatStore.getState().handleFrame(makeClearedFrame(['p-c'], { revision: 3 }))
    })
    expect(popupsShowing('Remove cleared').length, '§10.1: notification_cleared removes the pop-up').toBe(0)
  })

  it('never a re-open, an update or a popup:false entry (§10.1 Source)', () => {
    render(<ToastContainer />)
    // Control first: prove the assertions can see a pop-up showing at all.
    act(() => {
      useChatStore.getState().handleFrame(popup('p-loud', { type: 'task_finished', severity: 'success', title: 'Loud one' }))
    })
    expectShown('Loud one', 'BLOCKED: §10.1 pop-up host not implemented')

    // A popup:false created and an update never pop — and the loud control
    // stays, so the empty result is not vacuous.
    act(() => {
      useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 'p-quiet', type: 'task_finished', severity: 'success', title: 'Quiet one' }), false))
    })
    act(() => {
      useChatStore.getState().handleFrame(
        makeChangedFrame('updated', makeNotification({ id: 'p-quiet', type: 'task_finished', severity: 'success', title: 'Quiet one' })),
      )
    })
    expect(popupsShowing('Quiet one').length, '§10.1: only a created frame with popup:true may pop').toBe(0)
    expectShown('Loud one', '§10.1: the control pop-up is unaffected by the quiet frames')
  })

  it('a Stop system line reaches its chat without a centre entry or popup (FR-L2-3/D68)', () => {
    act(() => {
      useChatStore.setState(useChatStore.getInitialState(), true)
      useSessionStore.getState().setActiveSession(stopInputs.owner_session_id, 'mia')
    })
    render(<ToastContainer />)
    // Control first: the assertions can see a pop-up showing at all.
    act(() => {
      useChatStore.getState().handleFrame(popup('p-control', { type: 'task_failed', severity: 'error', title: 'Control one' }))
    })
    expectShown('Control one', 'BLOCKED: §10.1 pop-up host not implemented')
    const before = structuredClone(useNotificationsStore.getState().byId)
    const beforeOrder = [...useNotificationsStore.getState().order]
    const beforeUnread = useNotificationsStore.getState().unreadCount

    const raw = stopInputs.cases.latch_expired[0]
    const frame = parseFrameSafe(raw)
    if (!frame) throw new Error('BLOCKED: system_line carrier not implemented — required by §7.5/FR-L2-3')
    expect(frame.type, '§7.5: the Stop producer uses the chat carrier').toBe('system_line')
    act(() => useChatStore.getState().handleFrame(frame as ServerFrame))
    const getter: unknown = systemLines?.getSystemLines
    if (typeof getter !== 'function') {
      throw new Error('BLOCKED: getSystemLines observation seam not implemented — required to test FR-L2-3')
    }
    const lines: unknown = getter(stopInputs.owner_session_id)
    expect(lines, 'instrument: the Stop line was consumed, not silently dropped').toHaveLength(1)
    expect(lines).toEqual([expect.objectContaining({
      line_id: 'latch_expired-a', line_type: 'warning', min_level: 'normal', created_at: '2026-10-22T08:00:00Z',
      text: 'I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again.',
    })])
    expect(popupsShowing(raw.line.text), 'FR-L2-3: no popup for the Stop line').toHaveLength(0)
    expect(useNotificationsStore.getState().byId, 'FR-L2-3: no centre item').toStrictEqual(before)
    expect(useNotificationsStore.getState().order).toStrictEqual(beforeOrder)
    expect(useNotificationsStore.getState().unreadCount).toBe(beforeUnread)
    expectShown('Control one', 'FR-L2-3: the control popup is unaffected')
  })

  it('one main action from target plus Dismiss; the action navigates and never approves in place (§10.1, D39)', async () => {    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(
        popup('p-act', { type: 'approval_requested', severity: 'needs_you', title: 'Action notice', target: { screen: 'chat', session_id: 'sess-42' } }),
      )
    })
    const toast = popupsShowing('Action notice')[0]
    expect(
      toast,
      'BLOCKED: §10.1 pop-up host not implemented — the needs_you pop-up must show before actions can be pinned',
    ).toBeDefined()

    // ≤ 1 main action, plus close (×) with the accessible name "Dismiss".
    const buttons = [...toast!.querySelectorAll('button')] as HTMLElement[]
    const dismiss = buttons.filter((b) => b.getAttribute('aria-label') === 'Dismiss')
    expect(dismiss, '§10.1: close (×) with the accessible name "Dismiss"').toHaveLength(1)
    const actions = buttons.filter((b) => b !== dismiss[0] && (b.getAttribute('aria-label') ?? '') !== 'Dismiss')
    expect(actions, '§10.1: at most ONE main action from target').toHaveLength(1)
    expect(
      ['Open', 'Review', 'Open settings'].some((n) => actions[0]!.textContent?.includes(n) || actions[0]!.getAttribute('aria-label') === n),
      '§10.1: the action label comes from target (Open / Review / Open settings)',
    ).toBe(true)

    // D39: the action navigates; it never approves or denies in place.
    // §7.6 line 708: the chat target is checked (authenticated load) before
    // the move, so the navigation lands after the check resolves — awaited.
    fireEvent.click(actions[0]!)
    await waitFor(() => expect(mockNavigate.mock.calls.length).toBeGreaterThan(0))
    expect(
      JSON.stringify(mockNavigate.mock.calls[0]?.[0] ?? ''),
      '§7.6/§10.1: the action navigates to the target (sess-42)',
    ).toContain('sess-42')
    expect(
      socket.send,
      'D39: the action never approves or denies in place — nothing was sent on the socket',
    ).not.toHaveBeenCalled()

    fireEvent.click(dismiss[0]!)
    expect(popupsShowing('Action notice').length, '§10.1: Dismiss removes the pop-up').toBe(0)
  })

  it('a pop-up action whose chat is gone (404) says the §7.6 text, never navigates and never approves in place (§7.6 line 694, D39)', async () => {
    apiMocks.fetchSessionDetail.mockRejectedValueOnce(new ApiError(404))
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(
        popup('p-gone', { type: 'approval_requested', severity: 'needs_you', title: 'Gone target', target: { screen: 'chat', session_id: 'sess-404' } }),
      )
    })
    const toast = popupsShowing('Gone target')[0]
    expect(toast, 'BLOCKED: §10.1 pop-up host not implemented').toBeDefined()
    const dismiss = [...toast!.querySelectorAll('button')].filter((b) => b.getAttribute('aria-label') === 'Dismiss')
    const actions = [...toast!.querySelectorAll('button')].filter(
      (b) => !dismiss.includes(b) && (b.getAttribute('aria-label') ?? '') !== 'Dismiss',
    )
    expect(actions, 'setup: one main action from target').toHaveLength(1)

    fireEvent.click(actions[0]!)
    expect(
      await screen.findByText('This chat no longer exists.', {}, { timeout: 2000 }).catch(() => null),
      'BLOCKED: §7.6 target-gone not implemented — the pop-up path says "This chat no longer exists." on a 404',
    ).not.toBeNull()
    expect(mockNavigate, '§7.6 line 694: stays on the current screen — nothing navigates').not.toHaveBeenCalled()
    expect(
      socket.send,
      'D39: the refused action still never approves or denies in place',
    ).not.toHaveBeenCalled()
    expect(
      useNotificationsStore.getState().byId['p-gone'],
      '§8.6 Target gone: the entry stays (not deleted)',
    ).toBeDefined()
  })

  it('D70 + O-6: no pop-up when that chat is open AND the tab is visible; hidden tab pops; other session pops', () => {
    render(<ToastContainer />)
    const frame = (id: string, title: string) =>
      popup(id, { type: 'approval_requested', severity: 'needs_you', title, target: { screen: 'chat', session_id: 'sess-1' } })

    // Control: a different session is open and the tab is visible — the
    // pop-up MUST show, proving the assertions can detect a showing pop-up.
    act(() => {
      useSessionStore.setState({ activeSessionId: 'sess-other' })
      useChatStore.getState().handleFrame(frame('p-d70-0', 'D70 control'))
    })
    expectShown('D70 control', 'BLOCKED: §10.1 pop-up host not implemented')

    // The chat screen shows sess-1 and the document is visible (jsdom
    // default): the SAME-target pop-up is suppressed (the inline card is the
    // surface).
    act(() => {
      useSessionStore.setState({ activeSessionId: 'sess-1' })
      useChatStore.getState().handleFrame(frame('p-d70-1', 'Open-chat notice'))
    })
    expect(
      popupsShowing('Open-chat notice').length,
      'BLOCKED: D70/O-6 suppression not implemented — no pop-up while that chat is open and the tab visible',
    ).toBe(0)

    // The same tab, hidden: it pops up.
    const descriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState')
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
    try {
      act(() => {
        useChatStore.getState().handleFrame(frame('p-d70-2', 'Hidden-tab notice'))
      })
      expectShown('Hidden-tab notice', 'D70: the same tab when hidden pops up')

      // Restore visibility; a DIFFERENT session open pops up too.
      Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
      act(() => {
        useSessionStore.setState({ activeSessionId: 'sess-other' })
        useChatStore.getState().handleFrame(frame('p-d70-3', 'Other-session notice'))
      })
      expectShown('Other-session notice', 'D70: another open session pops up')
    } finally {
      if (descriptor) Object.defineProperty(document, 'visibilityState', descriptor)
    }
  })

  it('error and needs_you use role="alert"; each pop-up is announced exactly once (§10.1 Accessibility)', () => {
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-a11y', { type: 'approval_requested', severity: 'needs_you', title: 'A11y notice', target: { screen: 'chat', session_id: 'sess-5' } }))
    })
    const alerts = screen.queryAllByRole('alert').filter((el) => el.textContent?.includes('A11y notice'))
    expect(
      alerts.length,
      'BLOCKED: §10.1 accessibility not implemented — needs_you/error pop-ups use role="alert"',
    ).toBe(1)

    // A replayed identical created frame never announces again.
    act(() => {
      useChatStore.getState().handleFrame(popup('p-a11y', { type: 'approval_requested', severity: 'needs_you', title: 'A11y notice', target: { screen: 'chat', session_id: 'sess-5' } }))
    })
    expect(
      screen.queryAllByRole('alert').filter((el) => el.textContent?.includes('A11y notice')).length,
      '§10.1: announced once when it appears, never again on re-render',
    ).toBe(1)
  })
})

// #1604 S1 (CA fit, founder Q88 A; coordination decision 2026-11-30
// "01:45Z 3 Dec"): the founder scenario's pop-up half — a pop-up of the user
// who signed out must not survive into the next user's tab. The host reaps
// pop-ups on every store change (§10.1 Remove); the sign-out clears the
// store, so the pop-up leaves with its user. The brief orders this pin;
// the spec's §10.1 Remove names resolved/deleted/cleared only — the sign-out
// case rides the account-switch ruling, and the report says so.
describe('S1: a sign-out takes the signed-out user’s pop-ups with them (founder Q88 A scenario)', () => {
  it('Alice’s pop-up is showing, she signs out, Bob signs in — Alice’s pop-up is gone, Bob’s own frame pops', () => {
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-s1-alice', { title: 'Alice pop-up' }))
    })
    expectShown('Alice pop-up', 'setup: Alice’s created frame shows as a pop-up')

    act(() => {
      useAuthStore.getState().clearAuth()
    })
    expect(
      popupsShowing('Alice pop-up').length,
      'BLOCKED: S1 not implemented — Alice’s pop-up survives her sign-out (the store clear must reap it)',
    ).toBe(0)

    act(() => {
      useAuthStore.getState().setUsername('bob')
      useChatStore.getState().handleFrame(popup('p-s1-bob', { title: 'Bob pop-up' }))
    })
    expectShown('Bob pop-up', 'the now signed-in user’s own created frame pops up')
    expect(popupsShowing('Alice pop-up').length, 'and Alice’s pop-up never returns').toBe(0)
  })
})

// #1604 H5 (CA ruling 242 + addendum): at phone width a sticky error pop-up
// sat over the chat composer's enabled Send, and sticky cards never time out.
// ORACLE (the ruling, not the fix code): when the chat composer card
// (data-testid="composer-card") overlaps the host's default bottom-right
// corner, the host keeps the DEFAULT placement kind but its bottom edge sits
// just above the composer — clear of it (bottom offset >= viewport height -
// composer top) and close to it (no more than one 16 px edge inset further).
// When the composer does not overlap the corner, nothing changes. Open-dialog
// placement keeps its own rules. jsdom has no layout, so the viewport size and
// the composer's box are set at the DOM-measurement edge only.
describe('H5: the pop-up host keeps clear of the chat composer (ruling 242)', () => {
  const EDGE_INSET = 16
  const saved = {
    width: Object.getOwnPropertyDescriptor(document.documentElement, 'clientWidth'),
    height: Object.getOwnPropertyDescriptor(document.documentElement, 'clientHeight'),
  }

  function setViewport(width: number, height: number) {
    Object.defineProperty(document.documentElement, 'clientWidth', { configurable: true, value: width })
    Object.defineProperty(document.documentElement, 'clientHeight', { configurable: true, value: height })
  }

  function boxOf(el: HTMLElement, box: { left: number; top: number; width: number; height: number }) {
    el.getBoundingClientRect = () =>
      ({ ...box, x: box.left, y: box.top, right: box.left + box.width, bottom: box.top + box.height, toJSON: () => box }) as DOMRect
  }

  /** A composer card shaped like the H5 validator's measurement at 390x844. */
  function mountComposer(parent: HTMLElement, box: { left: number; top: number; width: number; height: number }) {
    const card = document.createElement('div')
    card.setAttribute('data-testid', 'composer-card')
    boxOf(card, box)
    parent.appendChild(card)
    return card
  }

  function host(): HTMLElement {
    const el = document.querySelector<HTMLElement>('[data-placement]')
    if (!el) throw new Error('the pop-up host must render')
    return el
  }

  function bottomOffset(el: HTMLElement): number | null {
    return el.style.bottom === '' ? null : Number.parseFloat(el.style.bottom)
  }

  const extras: HTMLElement[] = []
  afterEach(() => {
    extras.splice(0).forEach((el) => el.remove())
    if (saved.width) Object.defineProperty(document.documentElement, 'clientWidth', saved.width)
    else delete (document.documentElement as unknown as Record<string, unknown>).clientWidth
    if (saved.height) Object.defineProperty(document.documentElement, 'clientHeight', saved.height)
    else delete (document.documentElement as unknown as Record<string, unknown>).clientHeight
  })

  function shell(): HTMLElement {
    const el = document.createElement('div')
    document.body.appendChild(el)
    extras.push(el)
    return el
  }

  it('390x844: a composer under the default corner lifts the stack just above it, placement kind stays default', async () => {
    setViewport(390, 844)
    const composerTop = 724
    mountComposer(shell(), { left: 14, top: composerTop, width: 362, height: 106 })
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-h5-phone', { title: 'H5 phone pop-up' }))
    })
    await waitFor(() => {
      expect(bottomOffset(host()), 'H5: the host must get a bottom offset measured from the composer').not.toBeNull()
    })
    const offset = bottomOffset(host())!
    expect(offset, 'H5: the stack bottom must clear the composer top (no overlap)').toBeGreaterThanOrEqual(844 - composerTop)
    expect(offset, 'H5: the stack sits JUST above the composer, not at the top').toBeLessThanOrEqual(844 - composerTop + EDGE_INSET)
    expect(host().getAttribute('data-placement'), 'ruling 242 addendum: the default corner, not a new placement kind').toBe('default')
    expectShown('H5 phone pop-up', 'the card stays showing')
  })

  it('a composer that appears after the host mounted (route change) still lifts the stack', async () => {
    setViewport(390, 844)
    render(<ToastContainer />)
    await waitFor(() => expect(host().getAttribute('data-placement')).toBe('default'))
    expect(bottomOffset(host()), 'precondition: no composer, no offset').toBeNull()
    const nested = document.createElement('main')
    shell().appendChild(nested)
    // Let the measurement for that insert run first, so the composer below
    // arrives alone, deep in the page, after the host has settled.
    await act(async () => {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve(undefined))))
    })
    expect(bottomOffset(host()), 'precondition: still no offset before the composer mounts').toBeNull()
    act(() => {
      // Bottom 830 like the H5 measurement, so it reaches the empty host's
      // 1 px corner band (844 - 16 - 1 = 827).
      mountComposer(nested, { left: 14, top: 700, width: 362, height: 130 })
    })
    // Within two frames of the composer mounting — not "eventually": a later
    // unrelated page change would also re-measure and hide a missing trigger.
    await act(async () => {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve(undefined))))
    })
    expect(bottomOffset(host()), 'H5: a composer mounted deep in the page must trigger a re-measure').not.toBeNull()
    expect(bottomOffset(host())!).toBeGreaterThanOrEqual(844 - 700)
    expect(bottomOffset(host())!).toBeLessThanOrEqual(844 - 700 + EDGE_INSET)
  })

  it('1280x900: a composer that does not overlap the default corner leaves the placement unchanged', async () => {
    setViewport(1280, 900)
    mountComposer(shell(), { left: 80, top: 780, width: 640, height: 100 })
    render(<ToastContainer />)
    act(() => {
      useChatStore.getState().handleFrame(popup('p-h5-desk', { title: 'H5 desktop pop-up' }))
    })
    // Let the scheduled measurement run before asserting nothing changed.
    await act(async () => {
      await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)))
    })
    expect(host().getAttribute('data-placement')).toBe('default')
    expect(bottomOffset(host()), 'desktop unchanged: no bottom offset when the composer is clear of the corner').toBeNull()
  })

  it('390x844: an open full-width dialog over the corner keeps the existing top placement, composer or not', async () => {
    setViewport(390, 844)
    const root = shell()
    mountComposer(root, { left: 14, top: 724, width: 362, height: 106 })
    const dialog = document.createElement('div')
    dialog.setAttribute('role', 'dialog')
    dialog.setAttribute('data-state', 'open')
    boxOf(dialog, { left: 0, top: 100, width: 390, height: 744 })
    root.appendChild(dialog)
    render(<ToastContainer />)
    await waitFor(() => expect(host().getAttribute('data-placement')).toBe('top'))
    expect(bottomOffset(host()), 'dialog rows unchanged: the top placement carries no composer offset').toBeNull()
  })
})
