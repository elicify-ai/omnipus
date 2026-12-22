// notifications.reconcile.test.tsx — T-40: DS-RECON rows 1–7 (spec §8.4.3,
// table at the DS-RECON section) plus the two reconciliation cases the RED
// brief mandates on top of the table:
//   (a) a late, OLDER list arriving after a newer push is ignored, so the
//       pushed state is not rolled back (the push-variant of row 7), and
//   (b) a newer or EQUAL list IS applied (the positive half of §8.4.3 rule 3).
//
// ORACLE: docs/internal/specs/notifications-spec.md §8.4.3 (lines 805–817) —
//   rule 1: upserts apply only when newer than what the tab holds for the id;
//   rule 2: removals apply only when newer than the item's revision (a late
//           old delete never removes a re-created item; absent id = no-op);
//   rule 3: a snapshot replaces the list EXCEPT a snapshot whose revision is
//           lower than the newest revision the tab has applied — one number
//           per tab, nothing tracked per entry;
//   rule 4: refetch on every successful WS (re-)authentication.
// Never the code under test.
//
// SEAMS (all production, nothing invented):
//   - created/changed frames: useNotificationsStore.apply() (the store entry
//     point the chat reducer routes to — routing itself is pinned by
//     src/store/chat.notification-frame.test.ts);
//   - deleted/cleared frames: useChatStore.getState().handleFrame(frame), the
//     production WS → SPA routing path for every server frame;
//   - snapshots: useNotificationsStore.hydrate(list);
//   - re-auth (row 6): the REAL shell end to end — real AppShell (owner of the
//     ['notifications'] query) inside the real OmnipusRuntimeProvider (whose
//     WsLifecycle owns the connection and its onConnected), the real @/lib/api
//     layer on top of a stubbed global fetch. WHAT IS COUNTED is the browser's
//     own GET /api/v1/notifications — the request at the network edge — not a
//     module function the refetch wiring may or may not call (CHECK C1-3:
//     the app's queryFn is fetchNotifications; a test watching listNotifications
//     rejects a correct implementation and accepts one wired to the mock).
//     Only the two network boundaries are doubled: global WebSocket (per the
//     precedent in src/store/connection.quiet-disconnect.test.ts) and fetch.
//
// Every test title names its DS-RECON row; tests marked CONTROL are green
// today and pin behaviour that must SURVIVE the WP-4 implementation (they
// kill a mutation that breaks the happy path while "implementing" the rule).

import React from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'
import { render, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'

import { AppShell } from '@/components/layout/AppShell'
import { queryClient } from '@/lib/queryClient'
import { subscribeNotificationCreated, useNotificationsStore } from '@/store/notifications'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import {
  makeClearedFrame,
  makeChangedFrame,
  makeCreatedFrame,
  makeDeletedFrame,
  makeNotification,
  makeNotificationList,
} from '@/test/notifications-harness'

vi.mock('@/components/layout/Sidebar', () => ({ Sidebar: () => null }))
vi.mock('@/components/chat/MediaLightbox', () => ({ MediaLightbox: () => null }))
vi.mock('@/hooks/useVersionCheck', () => ({ useVersionCheck: vi.fn() }))
vi.mock('@tanstack/react-router', () => ({
  Outlet: () => null,
  useRouter: () => ({ navigate: vi.fn() }),
  useNavigate: () => vi.fn(),
  useLocation: () => ({ pathname: '/' }),
  Link: ({ children }: { children?: React.ReactNode }) => React.createElement('a', null, children),
}))

// Process edge: the network boundary. Every @/lib/api read the shell makes is
// answered here; the count under test is the GET /api/v1/notifications one.
const notificationGets = vi.hoisted(() => ({ count: 0 }))
vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
  const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
  let body: unknown
  switch (url.pathname) {
    case '/api/v1/state':
      body = { onboarding_complete: true, dev_mode_bypass: false, identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' } }
      break
    case '/api/v1/notifications':
      notificationGets.count++
      body = { items: [], unread_count: 0, revision: 0 }
      break
    case '/api/v1/sessions':
      body = { sessions: [] }
      break
    case '/api/v1/version':
      body = { version: '0.1.1', build_sha: 'dev' }
      break
    case '/api/v1/tasks':
    case '/api/v1/agents':
    case '/api/v1/workspaces':
    case '/api/v1/skills':
      body = []
      break
    default:
      body = {}
  }
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}))

function resetStores() {
  useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
}

beforeEach(() => {
  resetStores()
  notificationGets.count = 0
})

// ── §8.4.3 rules 3–4: snapshots (replace, floor, refetch) ────────────────────

describe('snapshot reconciliation (§8.4.3 rule 3 — DS-RECON rows 1 and 7 + the mandated floor pair)', () => {
  it('row 1 (CONTROL): a snapshot without E removes E — the list is replaced', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5 })))
    expect(useNotificationsStore.getState().byId['e-1']).toBeDefined()

    // R = 9 does not contain e-1. The snapshot's own item must be present
    // afterwards, so the test cannot pass vacuously (an ignored snapshot
    // would keep e-1 and never show x-1).
    const x = makeNotification({ id: 'x-1', revision: 9 })
    useNotificationsStore.getState().hydrate(makeNotificationList([x], { revision: 9 }))

    const s = useNotificationsStore.getState()
    expect(s.byId['e-1'], '§8.4.3 rule 3: the snapshot replaces the list, E is gone').toBeUndefined()
    expect(s.byId['x-1'], '§8.4.3 rule 3: the replacement list is the one rendered').toBeDefined()
  })

  it('row 7 + mandated case (a): a late OLDER snapshot after a newer push is ignored entirely — the pushed state does not roll back', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5, title: 'E v5' })))
    // Newer push applied first (row 5's known-positive control, inline).
    useNotificationsStore
      .getState()
      .apply(makeChangedFrame('updated', makeNotification({ id: 'e-1', revision: 9, title: 'E v9' })))
    expect(useNotificationsStore.getState().byId['e-1'].title).toBe('E v9')

    // A delayed list answer, R = 6 < 9, carrying the OLD e-1 and an item the
    // tab has never seen. §8.4.3 rule 3: ignored ENTIRELY — e-1 keeps the
    // pushed title, x-1 never appears, the badge stays at this list's own
    // unread count rather than the stale list's.
    const staleE = makeNotification({ id: 'e-1', revision: 5, title: 'E v5 OLD' })
    const x = makeNotification({ id: 'x-1', revision: 6 })
    useNotificationsStore.getState().hydrate(makeNotificationList([staleE, x], { revision: 6 }))

    const s = useNotificationsStore.getState()
    expect(
      s.byId['e-1'].title,
      'BLOCKED: §8.4.3 rule 3 not implemented — a snapshot older than the newest applied revision must be ignored',
    ).toBe('E v9')
    expect(s.byId['x-1'], '§8.4.3 rule 3: an ignored snapshot adds nothing').toBeUndefined()
    expect(s.unreadCount, '§8.4.3 rule 3: an ignored snapshot does not recompute the badge from the stale list').toBe(1)
  })

  it('row 7 delete-variant: after a removal, a late older snapshot containing the entry does not bring it back', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5 })))
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('e-1', { revision: 7 })))

    const s = useNotificationsStore.getState()
    expect(
      s.byId['e-1'],
      'BLOCKED: §8.4.3 rule 2 not implemented — notification_deleted must remove the item when its revision is newer',
    ).toBeUndefined()

    // The delayed older list (R = 6 < 7) still contains e-1 rev 5.
    useNotificationsStore.getState().hydrate(makeNotificationList([makeNotification({ id: 'e-1', revision: 5 })], { revision: 6 }))
    expect(
      useNotificationsStore.getState().byId['e-1'],
      '§8.4.3 rule 3: the deleted entry must not come back via a late older snapshot (DS-RECON row 7)',
    ).toBeUndefined()
  })

  it('mandated case (b): a newer and an equal snapshot ARE applied (positive half of rule 3)', () => {
    // Newer: held rev 5, snapshot R = 6 → replaces.
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5, title: 'E v5' })))
    useNotificationsStore.getState().hydrate(
      makeNotificationList([makeNotification({ id: 'e-1', revision: 6, title: 'E v6 fresh' }), makeNotification({ id: 'x-1', revision: 6 })], {
        revision: 6,
      }),
    )
    let s = useNotificationsStore.getState()
    expect(s.byId['e-1'].title, '§8.4.3 rule 3: R > N applies').toBe('E v6 fresh')
    expect(s.byId['x-1']).toBeDefined()

    // Equal: push e-1 to rev 9, then snapshot R = 9 → still applied.
    useNotificationsStore.getState().apply(makeChangedFrame('updated', makeNotification({ id: 'e-1', revision: 9, title: 'E v9' })))
    useNotificationsStore.getState().hydrate(
      makeNotificationList([makeNotification({ id: 'e-1', revision: 9, title: 'E v9 snap' }), makeNotification({ id: 'y-1', revision: 9 })], {
        revision: 9,
      }),
    )
    s = useNotificationsStore.getState()
    expect(s.byId['e-1'].title, '§8.4.3 rule 3: R = N applies (only a LOWER revision is ignored)').toBe('E v9 snap')
    expect(s.byId['y-1']).toBeDefined()
  })

  it('row 6: a successful WebSocket re-authentication triggers exactly one refetch — counted on the wire', async () => {
    // Auth is the session cookie on the handshake (src/lib/ws.ts::socket.onopen),
    // so every onopen of a new socket generation IS a (re-)authentication.
    // The factory appends every socket instance it is asked to build to a
    // list, so the test can address socket generations BY IDENTITY: after a
    // close, the old socket's handlers are dead (src/lib/ws.ts::socket.onopen
    // returns at once when this.ws !== socket, and _handleClose has nulled
    // this.ws), so the re-authentication must be driven on the instance
    // _createSocket makes AFTER the close (CHECK round 2, C2-1).
    type FakeSocket = {
      onopen: (() => void) | null
      onmessage: null
      onclose: ((ev: { code: number; reason: string }) => void) | null
      onerror: null
      send: () => boolean
      close: () => void
      readyState: number
    }
    const sockets: FakeSocket[] = []
    const MockWebSocket = vi.fn(function () {
      const instance: FakeSocket = {
        onopen: null,
        onmessage: null,
        onclose: null,
        onerror: null,
        send: () => true,
        close: () => {},
        readyState: 1,
      }
      sockets.push(instance)
      return instance
    }) as unknown as typeof WebSocket
    vi.stubGlobal('WebSocket', MockWebSocket)
    try {
      // The real WsLifecycle inside the real provider tree creates and owns
      // the connection on mount; the test never builds its own.
      render(
        <QueryClientProvider client={queryClient}>
          <AppShell />
        </QueryClientProvider>,
      )

      // The mount load: exactly one GET /api/v1/notifications before any
      // authentication happened.
      await waitFor(() => {
        expect(notificationGets.count, 'setup: the shell loaded the list once').toBe(1)
      })

      // Authentication #1 (first open).
      act(() => {
        sockets[0]?.onopen?.()
      })
      // §8.4.3 rule 4: "Refetch on every successful WebSocket
      // (re-)authentication" — exactly one refetch, so exactly two wire GETs.
      await waitFor(() => {
        expect(
          notificationGets.count,
          'BLOCKED: §8.4.3 rule 4 not implemented — the first successful authentication must refetch the list exactly once',
        ).toBe(2)
      })

      // An abnormal drop; _handleClose nulls this.ws and the fast-phase
      // backoff (src/lib/ws.ts::_scheduleReconnect: 2^0 × 1000 ms) creates a
      // NEW socket about 1 s later. The wait below is what a real reconnect
      // looks like: the count must move only when that new instance's
      // handshake completes = the re-authentication.
      act(() => {
        sockets[0]?.onclose?.({ code: 1006, reason: 'abnormal' })
      })
      // Wait for the instance _createSocket makes AFTER the close — not for
      // "some socket exists" (the closed one already exists; opening it again
      // is a no-op because this.ws !== socket, CHECK round 2 C2-1).
      await waitFor(
        () => {
          expect(sockets.length, 'setup: the reconnect socket was created after the 1 s backoff').toBe(2)
        },
        { timeout: 3000 },
      )
      const reconnected = sockets[1]!
      expect(reconnected, 'setup: the reconnect is a NEW socket instance').not.toBe(sockets[0])
      act(() => {
        reconnected.onopen?.()
      })
      // DS-RECON row 6: the re-authentication refetches exactly once more —
      // three wire GETs in total, never more.
      await waitFor(() => {
        expect(
          notificationGets.count,
          'BLOCKED: §8.4.3 rule 4 not implemented — the re-authentication must refetch the list exactly once (DS-RECON row 6)',
        ).toBe(3)
      })
      // No refetch storm: a settle period after the exact-count assertion.
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 300))
      })
      expect(
        notificationGets.count,
        '§8.4.3 rule 4: one refetch per (re-)authentication — no storm',
      ).toBe(3)
    } finally {
      useConnectionStore.getState().setConnection(null)
    }
  })
})

// ── §8.4.3 rules 1–2: per-item gating on pushes and removals ────────────────

describe('per-item revision gating (§8.4.3 rules 1–2 — DS-RECON rows 2, 3, 4, 5)', () => {
  it('row 2: a changed frame older than what the tab holds is ignored — F stays at rev 11', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'f-1', revision: 11, title: 'F v11' })))

    // The stale change carries the pre-v11 content and marks the item read —
    // applying it would both revert the title and drop the badge, so the
    // oracle catches either half of a wrong application.
    useNotificationsStore.getState().apply(makeChangedFrame('updated', makeNotification({ id: 'f-1', revision: 10, title: 'F v10 stale', read: true })))

    const s = useNotificationsStore.getState()
    expect(
      s.byId['f-1'].title,
      'BLOCKED: §8.4.3 rule 1 not implemented — an upsert older than the held revision must be ignored',
    ).toBe('F v11')
    expect(s.byId['f-1'].read, '§8.4.3 rule 1: the ignored change must not mark the item read').toBe(false)
    expect(s.unreadCount, '§8.4.3 rule 1: the badge must not move for an ignored change').toBe(1)
  })

  it('row 5 (CONTROL): a changed frame NEWER than what the tab holds is applied — E goes to rev 9', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5, title: 'E v5' })))
    useNotificationsStore.getState().apply(makeChangedFrame('resolved', makeNotification({ id: 'e-1', revision: 9, title: 'E v9', read: true })))

    const s = useNotificationsStore.getState()
    expect(s.byId['e-1'].title, '§8.4.3 rule 1: a newer upsert applies (known-positive control)').toBe('E v9')
    expect(s.byId['e-1'].read).toBe(true)
    expect(s.order, 'the applied change must not duplicate the id').toEqual(['e-1'])
    expect(s.unreadCount).toBe(0)
  })

  it('row 4: a late delete older than a re-created item never removes it — but a newer delete does', () => {
    // E was re-created at rev 8 (the "newer push" that must survive).
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 8, title: 'E re-created' })))

    // The late delete from the pre-recreation world (rev 7 < 8): refused.
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('e-1', { revision: 7 })))
    let s = useNotificationsStore.getState()
    expect(
      s.byId['e-1']?.title,
      'BLOCKED: §8.4.3 rule 2 not implemented — a removal older than the held revision must be refused',
    ).toBe('E re-created')

    // A delete newer than the item (rev 9 > 8): MUST remove. This half is
    // what keeps the test from passing vacuously while frames are dropped —
    // it proves the suite can see a removal happen.
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('e-1', { revision: 9 })))
    s = useNotificationsStore.getState()
    expect(
      s.byId['e-1'],
      'BLOCKED: §8.4.3 rule 2 not implemented — notification_deleted must remove the item when its revision is newer',
    ).toBeUndefined()
    expect(useNotificationsStore.getState().unreadCount, 'the badge follows the removal').toBe(0)
  })

  it('row 3: a repeated notification_cleared frame changes nothing — and the first clear did remove', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'a-1', revision: 5, title: 'A' })))
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'b-1', revision: 5, title: 'B' })))
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'c-1', revision: 5, title: 'C' })))
    expect(useNotificationsStore.getState().unreadCount).toBe(3)

    const clear = makeClearedFrame(['a-1', 'b-1'], { revision: 6 })
    act(() => useChatStore.getState().handleFrame(clear))
    let s = useNotificationsStore.getState()
    expect(
      s.byId['a-1'],
      'BLOCKED: §8.4.3 rule 2 not implemented — notification_cleared must remove each of its ids',
    ).toBeUndefined()
    expect(s.byId['b-1'], '§7.2: the cleared frame removes exactly its listed ids').toBeUndefined()
    expect(s.byId['c-1'], '§7.2: an id outside the frame must survive the clear').toBeDefined()
    expect(s.unreadCount, 'the badge follows the removals').toBe(1)

    // The same frame again (§7.2 idempotence / DS-RECON row 3): removing an
    // absent id is a no-op — nothing resurrects, c-1 is untouched.
    act(() => useChatStore.getState().handleFrame(clear))
    s = useNotificationsStore.getState()
    expect(s.byId['a-1']).toBeUndefined()
    expect(s.byId['b-1']).toBeUndefined()
    expect(s.byId['c-1'].title, '§7.2: the replayed clear changes nothing for the surviving item').toBe('C')
    expect(s.unreadCount).toBe(1)
    expect(s.order).toEqual(['c-1'])
  })

  // Gate round 1 U12 (pr-test-analyzer F5): the upsert gate is STRICTLY
  // newer — §8.4.3 "applies … only when its revision is newer than what it
  // holds for that item". An equal-revision replay therefore changes nothing,
  // whatever content it carries (in practice a replay carries the same saved
  // change — §8.4.1, one revision per saved change — so the no-op is the
  // content-stable outcome the rule mandates).
  it('rule 1 boundary (gate1 U12): an EQUAL-revision upsert is not applied — the replay does not overwrite the held content', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'r-1', revision: 5, title: 'R v5' })))

    // A frame at the SAME revision 5 but different content (a late replay
    // that would regress the title if it applied).
    useNotificationsStore.getState().apply(makeChangedFrame('updated', makeNotification({ id: 'r-1', revision: 5, title: 'R v5 REPLAYED' })))

    const s = useNotificationsStore.getState()
    expect(
      s.byId['r-1'].title,
      'BLOCKED: §8.4.3 rule 1 (strictly newer) not implemented — an equal-revision upsert must be a no-op',
    ).toBe('R v5')
    expect(s.wire['r-1'].revision, '§8.4.3 rule 1: the held revision does not move for an equal frame').toBe(5)
    expect(useNotificationsStore.getState().unreadCount, 'the badge is unchanged by a refused replay').toBe(1)
  })

  // Gate round 1 U6 (architect F3): §8.6 "Mutation failed" puts the removed
  // item back so the user loses nothing — but §8.4.3 rule 2 already applied a
  // NEWER removal frame from elsewhere while the DELETE was in flight. The
  // entry is deleted (also elsewhere); restoring the optimistic snapshot
  // would resurrect a deleted entry — the exact failure floor B exists to
  // prevent ("a deleted entry visibly comes back", CA 2026-12-01). The plain
  // restore-works control (delete fails, no newer frame) lives in
  // NotificationPanel.centre-rows.test.tsx.
  it('gate1 U6: a failed optimistic delete does not resurrect an entry a newer removal frame already removed', () => {
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 't-1', revision: 5, title: 'T v5' })))

    // The user presses Delete: the optimistic removal, snapshot held for a
    // failed call.
    const snapshot = useNotificationsStore.getState().removeLocal(['t-1'])
    expect(useNotificationsStore.getState().byId['t-1'], 'setup: the optimistic removal took the row away').toBeUndefined()

    // While the DELETE is in flight, the other tab's deletion of the same
    // entry arrives as a removal frame newer than the item (rev 6 > 5).
    // §8.4.3 rule 2: applied.
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('t-1', { revision: 6 })))
    expect(
      useNotificationsStore.getState().byId['t-1'],
      'setup: §8.4.3 rule 2 applied the newer removal frame',
    ).toBeUndefined()

    // The DELETE now fails. The restore must NOT bring the entry back: the
    // optimistic snapshot is older than the applied removal.
    useNotificationsStore.getState().restore(snapshot)
    const s = useNotificationsStore.getState()
    expect(
      s.byId['t-1'],
      'BLOCKED: gate1 U6 not implemented — restore() resurrects an entry a newer removal frame already removed',
    ).toBeUndefined()
    expect(s.order, '§8.4.3 rule 2: the removed id stays out of the render order').toEqual([])
    expect(s.unreadCount, 'the badge does not count a resurrected entry').toBe(0)
  })
})

// ── §8.4.3 rule 1, dated line (CA ruling 3 Dec 2026, choice B): in-flight delete ──
//
// "An upsert for an id whose delete is in flight is dropped (no apply, no
// pop-up, no announcement). On a failed delete the item is restored and the
// list is refetched." RED11 pins the store half here; the panel flow (the
// failure UI and the refetch wiring) is pinned in
// NotificationPanel.centre-rows.test.tsx.
describe('in-flight delete (§8.4.3 rule 1, 3 Dec 2026 ruling, choice B)', () => {
  beforeEach(() => {
    useNotificationsStore.setState({
      byId: {}, wire: {}, order: [], unreadCount: 0,
      floorRevision: 0, floorList: null, pendingRemovals: {}, accepting: true,
    })
  })

  it('an upsert for an id whose delete is in flight is dropped — no apply, no pop-up event, no badge change', () => {
    // The store HOLDS entry E (revision 5, unread) — it arrived with the list,
    // not as a frame (a hydrate emits no created event, so the created-event
    // spy below sees only frames this test feeds).
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([makeNotification({ id: 'e-1', revision: 5, title: 'E v5' })], { revision: 5 })),
      'setup: E is held from the list (rev 5, unread)',
    ).toBe(true)
    expect(useNotificationsStore.getState().unreadCount, 'setup: E is unread (rev 5)').toBe(1)

    const createdEvents: unknown[] = []
    subscribeNotificationCreated((event) => createdEvents.push(event))

    // The user presses Delete; the DELETE is held in flight.
    const snapshot = useNotificationsStore.getState().removeLocal(['e-1'])
    expect(useNotificationsStore.getState().byId['e-1'], 'setup: the optimistic removal took E away').toBeUndefined()

    // While the DELETE is in flight: a notification_changed E (rev 6, resolved)
    // and then a replayed notification_created E (rev 5, popup) arrive.
    act(() => useChatStore.getState().handleFrame(
      makeChangedFrame('resolved', makeNotification({ id: 'e-1', revision: 6, title: 'E v6', read: true, resolved_at_ms: 1 })),
    ))
    act(() => useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 5, title: 'E v5' }), true)))

    const s = useNotificationsStore.getState()
    expect(
      s.byId['e-1'],
      'BLOCKED: the in-flight-delete drop not implemented — an upsert for an id in pendingRemovals resurrected the row',
    ).toBeUndefined()
    expect(
      s.wire['e-1'],
      'the dropped upsert leaves no wire record — E stays absent from every view',
    ).toBeUndefined()
    expect(
      s.pendingRemovals['e-1'],
      'the pending removal is untouched by the dropped frames — the DELETE call still owns the row',
    ).toBe(5)
    expect(
      createdEvents.length,
      'no pop-up and no announcement: the dropped created frame emits no created event',
    ).toBe(0)
    expect(s.unreadCount, 'the badge does not count E while its delete is in flight').toBe(0)

    // The DELETE fails: restore puts the optimistic snapshot back…
    useNotificationsStore.getState().restore(snapshot)
    expect(useNotificationsStore.getState().byId['e-1'], 'a failed delete brings E back (U6 restore path)').toBeDefined()
    // …and the refetch (the shell's retryList; modelled here at the store seam)
    // answers with the list that carries E at revision 6 (handled): rule 3
    // replaces the list, because the dropped frames never raised the floor.
    const refetched = makeNotificationList(
      [makeNotification({ id: 'e-1', revision: 6, title: 'E v6', read: true, resolved_at_ms: 1 })],
      { revision: 6, unread_count: 0 },
    )
    expect(
      useNotificationsStore.getState().hydrate(refetched),
      'the refetched list applies even though the tab SAW a rev-6 frame — a dropped update is not lost',
    ).toBe(true)
    const after = useNotificationsStore.getState()
    expect(after.wire['e-1']?.revision, 'E then shows its handled rev-6 state, not the restored rev-5 copy').toBe(6)
    expect(after.byId['e-1']?.read, 'E shows handled (read), not its pre-delete unread state').toBe(true)
    expect(after.unreadCount, 'the badge counts the handled E as read').toBe(0)
  })

  it('Clear all marks every id pending the same way — an upsert for any cleared id is dropped', () => {
    // AWAITS CA CONFIRMATION: the 3 Dec ruling names "an id whose delete is
    // in flight"; Clear all is the developer's extension of the same
    // pendingRemovals path. The store-level mechanism is identical (one
    // optimistic removal per id), so the pin follows the same rule-1 line.
    // Both rows are HELD from the list (no created events — the spy below
    // sees only frames this test feeds).
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'c-1', revision: 5, title: 'C one' }),
        makeNotification({ id: 'c-2', revision: 6, title: 'C two' }),
      ], { revision: 6, unread_count: 2 })),
      'setup: both rows are held from the list',
    ).toBe(true)
    expect(useNotificationsStore.getState().unreadCount, 'setup: both rows unread').toBe(2)

    const createdEvents: unknown[] = []
    subscribeNotificationCreated((event) => createdEvents.push(event))

    // Clear all: one optimistic removal of every id (the clear's DELETE is in
    // flight), the snapshots held for a failed call.
    const snapshot = useNotificationsStore.getState().removeLocal(['c-1', 'c-2'])
    expect(useNotificationsStore.getState().order, 'setup: the optimistic clear took both rows away').toEqual([])

    act(() => useChatStore.getState().handleFrame(makeCreatedFrame(makeNotification({ id: 'c-1', revision: 7, title: 'C one again' }), true)))
    act(() => useChatStore.getState().handleFrame(
      makeChangedFrame('updated', makeNotification({ id: 'c-2', revision: 8, title: 'C two changed' })),
    ))

    const s = useNotificationsStore.getState()
    expect(s.byId['c-1'], 'BLOCKED: an upsert for a cleared id resurrected it during the in-flight clear').toBeUndefined()
    expect(s.byId['c-2'], 'an upsert for the second cleared id is dropped the same way').toBeUndefined()
    expect(createdEvents.length, 'no pop-up event for a cleared id').toBe(0)

    // The clear fails: both rows come back; the failure UI and the refetch
    // wiring are pinned at the panel level.
    useNotificationsStore.getState().restore(snapshot)
    expect([...useNotificationsStore.getState().order].sort(), 'a failed clear restores every cleared row').toEqual(['c-1', 'c-2'])
  })

  // Round 9 N1 (Mac architect 08:33Z; docs/notifications.md:38 "a change or
  // delete already underway is not applied to the next person"): a list is
  // an upsert of EVERY row, so the same choice-B rule applies to hydrate —
  // a row whose delete is STILL PENDING (pendingRemovals entry a number)
  // stays out of a refetched list; a row whose removal has SETTLED (the
  // entry cleared, or the id marked 'gone' by a newer removal frame) is
  // not hidden by anything.
  it('N1: a refetched list leaves out only the row with a still-pending delete', () => {
    // Seed E rev 5 and start its delete.
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-1', revision: 5, title: 'E v5' }),
      ], { revision: 5, unread_count: 1 })),
      'setup: E is loaded',
    ).toBe(true)
    const snapshot = useNotificationsStore.getState().removeLocal(['e-1'])
    expect(useNotificationsStore.getState().pendingRemovals['e-1'], 'setup: the delete is pending at E’s revision').toBe(5)

    // A refetch answers WHILE the delete is in flight, still carrying E.
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-1', revision: 6, title: 'E v6 from the list' }),
      ], { revision: 6, unread_count: 1 })),
      'the list itself applies (newer than the floor)',
    ).toBe(true)
    const s = useNotificationsStore.getState()
    expect(
      s.byId['e-1'],
      'BLOCKED: N1 not implemented — the refetched list resurrected the row whose delete is still in flight',
    ).toBeUndefined()
    expect(s.order, 'and the row is not in the render order').toEqual([])
    expect(s.pendingRemovals['e-1'], 'the pending entry survives the list (the delete still decides)').toBe(5)

    // The delete FAILS: the row returns with its failure (panel-level UI is
    // pinned in NotificationPanel.centre-rows.test.tsx).
    useNotificationsStore.getState().restore(snapshot)
    expect(useNotificationsStore.getState().byId['e-1'], 'a failed delete brings its row back').toBeDefined()
  })

  it('N1: only a STILL-PENDING delete hides a row — gone and settled ids show again from a newer list', () => {
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-1', revision: 5, title: 'E v5' }),
      ], { revision: 5, unread_count: 1 })),
      'setup: E is loaded',
    ).toBe(true)
    useNotificationsStore.getState().removeLocal(['e-1'])

    // Variant A — the removal was overtaken by a newer removal frame
    // (another tab deleted E): the id is marked 'gone', nothing is pending.
    act(() => useChatStore.getState().handleFrame(makeDeletedFrame('e-1', { revision: 6 })))
    expect(useNotificationsStore.getState().pendingRemovals['e-1'], 'setup: E is marked gone, not pending').toBe('gone')
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-1', revision: 7, title: 'E back per the newer list' }),
      ], { revision: 7, unread_count: 1 })),
      'the newer list applies',
    ).toBe(true)
    expect(
      useNotificationsStore.getState().byId['e-1'],
      'BLOCKED: N1 gone-variant not implemented — a row marked gone is still hidden from a newer list',
    ).toBeDefined()

    // Variant B — the delete SETTLED (succeeded): no entry at all, so a
    // list that still carries the id (a stale answer) is not filtered.
    useNotificationsStore.setState({ byId: {}, wire: {}, order: [], floorRevision: 0, floorList: null, pendingRemovals: {} })
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-2', revision: 3, title: 'F v3' }),
      ], { revision: 3, unread_count: 1 })),
      'setup: F is loaded',
    ).toBe(true)
    const snapshot = useNotificationsStore.getState().removeLocal(['e-2'])
    useNotificationsStore.getState().settleRemoval(snapshot)
    expect(useNotificationsStore.getState().pendingRemovals['e-2'], 'setup: the settled delete left no pending entry').toBeUndefined()
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-2', revision: 4, title: 'F v4' }),
      ], { revision: 4, unread_count: 1 })),
      'the newer list applies',
    ).toBe(true)
    expect(
      useNotificationsStore.getState().byId['e-2'],
      'a settled delete hides nothing — the list’s row shows',
    ).toBeDefined()
  })

  // W1 (Mac test-analyzer): settleRemoval's own contract, pinned directly —
  // a settled id's pending entry is forgotten, so a later upsert for it is
  // NOT dropped any more (the in-flight drop is scoped to still-pending
  // ids; the panel-level settle path is pinned by the centre-rows CONTROL).
  it('W1: settleRemoval forgets the pending entry — a later upsert for the settled id applies again', () => {
    expect(
      useNotificationsStore.getState().hydrate(makeNotificationList([
        makeNotification({ id: 'e-1', revision: 5, title: 'E v5' }),
      ], { revision: 5, unread_count: 1 })),
      'setup: E is loaded',
    ).toBe(true)
    const snapshot = useNotificationsStore.getState().removeLocal(['e-1'])

    // While pending, an upsert for E is dropped (the round-8 rule above).
    useNotificationsStore.getState().apply(makeChangedFrame('updated', makeNotification({ id: 'e-1', revision: 6, title: 'E dropped' })))
    expect(useNotificationsStore.getState().byId['e-1'], 'setup: the pending delete still drops the upsert').toBeUndefined()

    // The delete succeeds: settle.
    useNotificationsStore.getState().settleRemoval(snapshot)
    expect(useNotificationsStore.getState().pendingRemovals['e-1'], 'settleRemoval forgot the entry').toBeUndefined()

    // E comes back (re-created server-side) — the upsert applies now.
    useNotificationsStore.getState().apply(makeCreatedFrame(makeNotification({ id: 'e-1', revision: 7, title: 'E re-created' }), false))
    expect(
      useNotificationsStore.getState().byId['e-1'],
      'BLOCKED: settleRemoval not implemented — a settled id is still treated as pending',
    ).toBeDefined()
    expect(useNotificationsStore.getState().byId['e-1'].title, 'the re-creating upsert carries its own content').toBe('E re-created')
  })
})
