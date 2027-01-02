// g22OfflineCountOrder.test.tsx — #1096 G-22 (spec :1359), the offline unsent
// counts at a forced sign-out (FR-097, the "unsent state | notice" table at
// signed-in-browsers-spec.md :1055-1062). The validator saw the sign-in screen
// say "1 message you had not sent was not kept" where the spec's counting rule
// says 2: the first forced sign-out counts 2 correctly, the sign-out listeners
// then empty the drafts and the waiting queues, and a SECOND forced sign-out
// call for the same sign-out (a late 401 via the query handler, a 1008 from a
// socket, the route guard), after the 2-second call guard has stepped aside,
// must not count again: with everything emptied it would replace the stored
// notice with the one that carries no count.
//
// The binding rows driven here (each it() names its row):
//   row 1  1 typed + 1 queued; two forced sign-out calls more than 2 s apart;
//          the real sign-out listeners run in between; the notice stays unread
//          at the second call; the read says 2.
//   row 2  the same, but the notice is read before the second call: the read
//          says 2, and afterwards session storage holds no leftover notice.
//   row 3  after row 2's end state: a fresh page (the modules load again,
//          session storage is kept), 3 typed messages in different chats, a
//          forced sign-out: the read says 3, not the stale stored notice.
//   row 4  back in the app without a reload (the gate lets the person in),
//          then a new forced sign-out counts afresh; a gate check that started
//          before that sign-out does not reset its value when it answers, and
//          a second call for that same sign-out still stores nothing.
//   row 5  the counting rules: queued only = 1; typed only = 1; a message that
//          was really handed to the server is "may not have been sent" and
//          never "not sent".
//   row 6  the drain-first order of the same race: the handed-over message is
//          "may not have been sent", the typed text is "1 not kept" — both
//          survive the second forced sign-out call.
//
// DETERMINISM: no sleeps, no retries, no wait-for. The order is controlled by
// which real action the row drives next: controlled store actions, an awaited
// promise for the 401, a fake socket that records frames, and a fake clock
// that steps past forceLogout's own 2-second call-guard timer (that guard is
// the app's flag-reset timer; stepping it is order control, not waiting).
// The sign-out listeners fire asynchronously (forceLogout's dynamic import of
// the auth store); flushSignOutListeners drains that bounded microtask chain
// and then ASSERTS the listener ran — the drafts and waiting queues
// emptied — so "the listeners run in between" is evidenced, not assumed.
//
// FRESH PAGE PER ROW: every row (and the row-3 mid-row reload) starts from
// vi.resetModules() + dynamic imports of every module it drives — the honest
// simulation of a page load. The real app resets its in-memory sign-out state
// by reloading the page; a per-row module reload is that reset, so no row
// depends on any other row's leftover state and none depends on the gate's
// reset API for its own setup. This is what lets the planted-break checks
// (a forgotten reset in endManualSignOut, a missing sign-out count) turn
// exactly their own row red. The ONLY doubles are the network boundary: the
// api module's validateToken (the validity recheck, authRecheck style), the
// api module's fetchAppState (the gate's server word), and the WebSocket
// connection object (a recording fake) — all three are process-edge doubles.
//
// LEVEL: vitest with the real modules and stores — the real bound-send
// pipeline (submitText → passGate → enqueueOutboundMessage; drainOutboundQueue
// → drainSubmission → deliver → sendMessage), the real draft store
// (setDraftText), the real sign-out listener registry (onSignOut), the real
// query handler's 401 path (handleAuthError → the validity recheck →
// forceLogout), the real gate (authenticatedBeforeLoad), and the real login
// screen (routes/login.tsx's LoginScreen) reading consumeSignOutNotice.
// Playwright is not used: no visual, layout or cross-browser claim is under
// test, and the same server boundary would have to be doubled there too —
// jsdom carries the real modules with full fidelity. The composer's keystroke
// wiring is not mounted: G-22 is the count-and-order logic, and the
// composer → bound-send wiring has its own suite (sendBinding1428).
//
// bound-send.ts registers the real counter (countUnsentForSignOut) and the
// real sign-out listener at load, so importing it fresh per row wires the
// production counting and the production draft-clearing into that row's
// forceLogout.

import React from 'react'
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import type { ClientFrame } from '@/lib/api/generated/asyncapi-types'

// ── Doubles (network boundary only) ──────────────────────────────────────────

// The validity recheck behind handleAuthError, controlled per row
// (authRecheck style). 'unauthorized' is the verdict the app gets when the
// sign-in has ended; the login screen's own startup check and the gate are
// set back to 'ok' before they run.
const recheck = vi.hoisted(() => ({
  kind: 'ok' as 'ok' | 'unauthorized',
  validateToken: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  recheck.validateToken.mockImplementation(async () => {
    if (recheck.kind === 'unauthorized') {
      // The 401 must be an instance of the ApiError class of the module graph
      // under test (isApiError is a real instanceof check), so the class is
      // imported at call time — after vi.resetModules() it is the fresh one.
      const { ApiError: FreshApiError } = await import('@/lib/api-error')
      throw new FreshApiError(401, 'invalid session')
    }
    return { username: 'g22-tester' }
  })
  return {
    ...actual,
    validateToken: recheck.validateToken,
    // The gate reads the server's own word about the sign-in; the double
    // answers "signed in" (the network boundary is the double).
    fetchAppState: async () => ({
      onboarding_complete: true,
      dev_mode_bypass: false,
      identity: { mode: 'platform', edition: 'hosted', signed_in: true },
    }),
  }
})

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    // The route file's `Route` export becomes its options object, so the
    // real LoginScreen component is renderable without a router instance
    // (signIn.v4gaps.test.tsx's pattern).
    createFileRoute: () => (opts: { component: React.ComponentType }) => opts,
  }
})

vi.mock('framer-motion', () => ({
  motion: new Proxy(
    {},
    {
      get: (_target: object, prop: string) =>
        React.forwardRef(({ children, ...props }: Record<string, unknown>, ref: unknown) =>
          React.createElement(prop as string, { ...props, ref }, children as React.ReactNode),
        ),
    },
  ),
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/test-avatar.svg' }))

/** Records every frame the real pipeline hands to the connection. */
class G22RecordingConnection {
  readonly sent: ClientFrame[] = []
  send(frame: ClientFrame): boolean {
    this.sent.push(structuredClone(frame))
    return true
  }
}

let recording = new G22RecordingConnection()

// ── The exact notices of the spec's FR-097 notice table (:1055-1062) ─────────
// forcedSignOutNotice joins the parts with single spaces; every string below
// is the table's wording for that count (the plural rows generalize by count).

const BASE = 'You were signed out of this browser.'
const CONTINUE = 'Sign in to continue.'
// The counting rule of the "one queued and one failed message" row: queued
// (never handed over) + typed = 2 not kept.
const TWO_NOT_KEPT = `${BASE} 2 messages you had not sent were not kept. ${CONTINUE}`
// The same rule at count 3 (row 3 and row 4's afresh count).
const THREE_NOT_KEPT = `${BASE} 3 messages you had not sent were not kept. ${CONTINUE}`
// The "typed text in the composer" / queued-only rows: one not-kept sentence.
const ONE_NOT_KEPT = `${BASE} 1 message you had not sent was not kept. ${CONTINUE}`
// The "one message sent but not yet confirmed by the server" row: never "not sent".
const ONE_MAY = `${BASE} 1 message may not have been sent; check the chat before sending it again. ${CONTINUE}`
// The "typed text and one unconfirmed message" row: 1 not kept + 1 may.
const ONE_NOT_KEPT_AND_ONE_MAY =
  `${BASE} 1 message you had not sent was not kept. ` +
  '1 message may not have been sent; check the chat before sending it again. ' +
  CONTINUE
// The nothing-unsent notice (FR-097): the neutral text alone.
const NOTHING_UNSENT = `${BASE} ${CONTINUE}`

// ── The per-row fresh module graph ───────────────────────────────────────────

async function loadModules() {
  return {
    apiError: await import('@/lib/api-error'),
    authLogout: await import('@/lib/authLogout'),
    boundSend: await import('@/lib/bound-send'),
    drafts: await import('@/store/chat/drafts'),
    chat: await import('@/store/chat'),
    session: await import('@/store/session'),
    connection: await import('@/store/connection'),
    auth: await import('@/store/auth'),
    queryClient: await import('@/lib/queryClient'),
    authValidation: await import('@/routes/authValidation'),
    gate: await import('@/routes/-authenticatedBeforeLoad'),
    loginRoute: await import('@/routes/login'),
  }
}

type G22Modules = Awaited<ReturnType<typeof loadModules>>

let M: G22Modules = null as unknown as G22Modules

/** A fresh page: the module graph loads again, stores and storage are clean,
 *  the fake socket is connected. Every row starts here. */
async function freshWorld(): Promise<void> {
  vi.useRealTimers()
  cleanup()
  vi.resetModules()
  M = await loadModules()
  recording = new G22RecordingConnection()
  await act(async () => {
    M.session.useSessionStore.setState(M.session.useSessionStore.getInitialState(), true)
    M.chat.useChatStore.setState(M.chat.useChatStore.getInitialState(), true)
    M.connection.useConnectionStore.setState(
      M.connection.useConnectionStore.getInitialState(),
      true,
    )
    M.auth.useAuthStore.setState({ username: 'ada', token: 't', role: 'owner' } as never)
    M.connection.useConnectionStore.setState({
      connection: recording as never,
      isConnected: true,
      reconnectPhase: null,
      connectionError: null,
    })
    M.session.useSessionStore.getState().setActiveSession('chat-a', 'mia', 'core')
  })
  sessionStorage.clear()
  localStorage.clear()
  window.location.hash = ''
  recheck.kind = 'ok'
}

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

beforeEach(async () => {
  await freshWorld()
})

/** The real offline shape: the connection store says the socket is down. */
function goOffline(): void {
  act(() => {
    M.connection.useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' })
  })
}

/** Back online: the socket is up again. No drain fires by itself — the app's
 *  roster or workspace-entry triggers are not mounted, so whichever event (the
 *  drain or the 401) the row drives next lands in the order the row names. */
function goOnline(): void {
  act(() => {
    M.connection.useConnectionStore.setState({ isConnected: true, reconnectPhase: null })
  })
}

/** The real send path while offline: bound-send queues the message. */
function queueWhileOffline(text: string): void {
  act(() => {
    expect(M.boundSend.submitText('G-22 send', text)).toBe(true)
  })
  expect(
    M.chat.useChatStore.getState().outboundQueue,
    'the real offline send must have queued exactly one message',
  ).toHaveLength(1)
}

/** The real typed text: the draft store holds what the person typed. */
function typeText(text: string): void {
  act(() => {
    M.drafts.setDraftText('chat-a', text)
  })
  expect(M.drafts.getDraft('chat-a').text, 'the typed text must sit in the real draft store').toBe(
    text,
  )
}

/** A typed draft in ANOTHER chat (rows 3 and 4 count messages across chats). */
function typeOtherDraft(key: string, text: string): void {
  act(() => {
    M.drafts.setDraftText(key, text)
  })
  expect(M.drafts.getDraft(key).text, `the draft in ${key} must sit in the real draft store`).toBe(
    text,
  )
}

/** The real drain (the reconnect's queue release): the queued message is
 *  handed to the server through the fake socket and stays unconfirmed. */
function drainQueue(): void {
  act(() => {
    M.chat.useChatStore.getState().drainOutboundQueue()
  })
  expect(
    M.chat.useChatStore.getState().outboundQueue,
    'the drain must have taken the queued message',
  ).toHaveLength(0)
  expect(
    recording.sent.filter((frame) => frame.type === 'message'),
    'the drained message must have been handed to the server (one message frame out, never confirmed)',
  ).toHaveLength(1)
}

/**
 * Drains the bounded microtask chain forceLogout leaves behind (its dynamic
 * import of the auth store, whose clearAuth fires the registered sign-out
 * listeners) and then ASSERTS the listener really ran: the drafts and both
 * waiting queues were emptied. This is the "the listeners run in between"
 * step, evidenced. The drain is bounded awaited microtasks — deterministic
 * order control, never a sleep or a retry.
 */
async function flushSignOutListeners(): Promise<void> {
  await act(async () => {
    for (let i = 0; i < 10; i++) await Promise.resolve()
  })
  expect(
    M.drafts.getDraft('chat-a').text,
    'the real sign-out listener must have emptied the drafts',
  ).toBe('')
  // A signed-out person has no message left waiting in the page.
  const { outboundQueue, pendingDrainQueue, pendingFirstSend } = M.chat.useChatStore.getState()
  expect(
    { outboundQueue, pendingDrainQueue, pendingFirstSend },
    'the real sign-out listener must have emptied the waiting messages',
  ).toEqual({ outboundQueue: [], pendingDrainQueue: [], pendingFirstSend: null })
}

/** The real sign-in-end path: a 401 on this browser's request runs the
 *  validity recheck and, on the 'unauthorized' verdict, forceLogout — the
 *  exact path the query handler rides when the server has ended the sign-in. */
async function signInEnds(): Promise<void> {
  recheck.kind = 'unauthorized'
  await act(async () => {
    await M.queryClient.handleAuthError(new M.apiError.ApiError(401, 'invalid session'))
  })
  expect(window.location.hash, 'the real 401 path must have forced the logout').toBe('#/login')
}

/** Steps the fake clock past forceLogout's own 2-second call-guard timer, so
 *  a second forced sign-out call is admitted (that timer resets the guard's
 *  flag — the app's own comment: "so a fresh login can trigger a new logout
 *  cycle"). Order control, not waiting. */
function advancePastLogoutGuard(): void {
  vi.advanceTimersByTime(2_000)
}

/**
 * Ends a row's sign-out cleanly: the LAST forceLogout re-armed the 2-second
 * guard timer, and the guard's flag must be allowed to reset before the next
 * call in the row (otherwise that call is a no-op and the redirect never
 * happens). Fires under the row's fake clock — the same order-control step as
 * advancePastLogoutGuard, never a sleep.
 */
function letLogoutGuardExpire(): void {
  advancePastLogoutGuard()
}

/** The real sign-in screen reads the stash once and draws the notice. */
function renderSignInScreen(): void {
  recheck.kind = 'ok'
  const Screen = (M.loginRoute.Route as unknown as { component: React.ComponentType }).component
  render(<Screen />)
}

function noticeText(): string {
  const notice = screen.getByTestId('logout-notice')
  return notice.textContent ?? ''
}

/** The stored notice, read without the screen (for storage-state asserts). */
function storedNotice(): string | null {
  return M.authLogout.consumeSignOutNotice()
}

/** True while a forced notice sits in session storage (the reason key or the
 *  counts key) — the leftover the second call must not leave behind. */
function storageHoldsNotice(): boolean {
  return (
    sessionStorage.getItem('omnipus_logout_reason') !== null ||
    sessionStorage.getItem('omnipus_signout_unsent') !== null
  )
}

// ── The rows ─────────────────────────────────────────────────────────────────

describe('G-22 — the offline unsent counts at a forced sign-out (spec FR-097, :1055-1062)', () => {
  describe('the notice template matches the spec table wording', () => {
    it.each([
      [{ notKept: 0, mayNotBeSent: 0 }, NOTHING_UNSENT],
      [{ notKept: 1, mayNotBeSent: 0 }, ONE_NOT_KEPT],
      [{ notKept: 2, mayNotBeSent: 0 }, TWO_NOT_KEPT],
      [{ notKept: 3, mayNotBeSent: 0 }, THREE_NOT_KEPT],
      [{ notKept: 0, mayNotBeSent: 1 }, ONE_MAY],
      [{ notKept: 1, mayNotBeSent: 1 }, ONE_NOT_KEPT_AND_ONE_MAY],
    ])('forcedSignOutNotice(%j) is the spec table wording', async (counts, want) => {
      const m = await loadModules()
      expect(m.authLogout.forcedSignOutNotice(counts)).toBe(want)
    })
  })

  it('row 1: 1 typed + 1 queued, two forced sign-out calls more than 2 s apart, listeners in between, notice unread at the second call — the read says 2', async () => {
    // B offline: one message visibly queued, more text typed. The sign-in
    // ends (the real 401 path): the first call counts queued + typed = 2 not
    // kept before the listeners drop the drafts. The listeners run (drafts
    // and waiting messages emptied). Past the 2 s guard a second forced sign-out call
    // for the SAME sign-out arrives (the late-401 shape): it must not count
    // again — the notice is still unread. The validator saw 1 on this build:
    // this row is the RED pin of that overwrite.
    goOffline()
    queueWhileOffline('queued while offline')
    typeText('typed more text')
    goOnline()
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    advancePastLogoutGuard()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 1, the notice unread at the second call: the queued message never left and the typed text was dropped by the listeners, so the first count (2 not kept, spec :1058 counting rule) must survive the second call — a re-count after the listeners emptied the drafts fabricates "1"',
    ).toBe(TWO_NOT_KEPT)
  })

  it('row 2: the notice is read before the second call — the read says 2, and afterwards session storage holds no leftover notice', async () => {
    // Same state and order as row 1, but the sign-in screen reads the notice
    // between the two calls. The first read says 2; the second call (past the
    // guard) must not count again and must not store anything — a sign-out
    // whose notice was already read leaves no notice behind.
    goOffline()
    queueWhileOffline('queued while offline')
    typeText('typed more text')
    goOnline()
    // One fake-clock session for the whole row: every guard timer the row
    // arms stays steppable, so the second call is admitted on that clock.
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 2, the first read: queued + typed = 2 not kept (spec :1058 counting rule)',
    ).toBe(TWO_NOT_KEPT)
    cleanup()
    advancePastLogoutGuard()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    expect(
      storageHoldsNotice(),
      'row 2, after the second call: the notice was already read, so a re-count and a re-store leave a fabricated "1" notice in session storage — there must be no leftover',
    ).toBe(false)
    expect(
      storedNotice(),
      'row 2, a further read: no notice must be left for the next page load',
    ).toBeNull()
  })

  it('row 4: back in the app without a reload the gate lets the person in, the next forced sign-out counts afresh, a gate check that started before it does not reset its value, and a second call for that sign-out still stores nothing', async () => {
    // One typed message, a forced sign-out (counts 1), the notice read. Back
    // in the app WITHOUT a reload: the real gate (authenticatedBeforeLoad —
    // ticket, check, endManualSignOut) lets the person in. A gate check then
    // starts BEFORE the next sign-out (its ticket taken now) and answers
    // after it. The next sign-out (3 typed messages in three chats) counts
    // afresh — 3, not the consumed 1. The gate's back-in call with that early
    // ticket must not reset the sign-out's count, evidenced by a second call
    // for the same sign-out: it must store nothing (a reset through the early
    // ticket would let it re-count the emptied drafts and fabricate a
    // nothing-unsent notice over the stored 3).
    typeText('first sign-out draft')
    // One fake-clock session for the whole row (see row 2).
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    renderSignInScreen()
    expect(noticeText(), 'the first sign-out counts its 1 typed draft (spec :1057)').toBe(
      ONE_NOT_KEPT,
    )
    cleanup()
    advancePastLogoutGuard()
    // Back in the app without a reload: the real gate lets the person in.
    recheck.kind = 'ok'
    await act(async () => {
      await M.gate.authenticatedBeforeLoad({})
    })
    expect(
      M.auth.useAuthStore.getState().username,
      'the real gate must have recorded who is signed in',
    ).toBe('g22-tester')
    // A gate check that starts BEFORE the next sign-out: the ticket is taken
    // now, the check stays pending until after the sign-out, and only then
    // does the gate's back-in call run. The check's `now` argument is set
    // beyond the 30 s validity cache window (checkTokenValidity's own test
    // seam, authValidation.ts) so the check really reaches its validation step
    // instead of answering 'ok' from the cache the gate's back-in just filled.
    const ticket = M.authLogout.manualSignOutTicket()
    let releaseLate: () => void = () => {}
    const gatePromise = M.authValidation.checkTokenValidity(
      () =>
        new Promise((resolve) => {
          releaseLate = () => resolve({ username: 'ada' })
        }),
      Date.now() + M.authValidation.VALIDATE_TTL_MS * 10,
    )
    typeText('typed again after returning')
    typeOtherDraft('chat-back-b', 'a second chat holds typed text')
    typeOtherDraft('chat-back-c', 'a third chat holds typed text')
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    releaseLate()
    expect(await gatePromise, 'the pending gate check answers ok after the sign-out').toBe('ok')
    M.authLogout.endManualSignOut(ticket)
    // The same sign-out's second call: whatever the gate's back-in did, it
    // must not have re-opened the count — the notice on storage stays the
    // afresh 3.
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 4: the new sign-out counts afresh (3 typed across three chats, spec :1058 plural rule); the back-in call with the early ticket must not reset that value — a reset would let the second call re-count the emptied drafts and fabricate a nothing-unsent notice',
    ).toBe(THREE_NOT_KEPT)
  })
})

// The same title as above, so each row keeps its full test name.
describe('G-22 — the offline unsent counts at a forced sign-out (spec FR-097, :1055-1062)', () => {
  it('row 5a: queued only, the end before any drain — counted exactly once as 1 not kept', async () => {
    // One queued message, no typed text. The queued item is one message:
    // exactly one "not kept" (a double count through any queue/bubble record
    // would say 2).
    goOffline()
    queueWhileOffline('queued while offline')
    goOnline()
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 5a: one queued message counts exactly once as not kept — never twice through any queue or bubble record (spec :1058 counting rule)',
    ).toBe(ONE_NOT_KEPT)
  })

  it('row 5d: one message waiting in each queue and a first send still pending — the notice counts 2 once and nothing is left waiting', async () => {
    goOffline()
    queueWhileOffline('queued while offline')
    goOnline()
    act(() => {
      M.chat.useChatStore.setState({
        pendingDrainQueue: [{ id: 'waiting-drain', content: 'released, not yet sent', timestamp: '2026-12-28T12:00:00Z', targetSessionId: 'chat-a' }],
        pendingFirstSend: {
          clientMessageId: 'first-pending',
          payload: { type: 'message', content: 'first message of a new chat', agent_id: 'mia', client_message_id: 'first-pending' },
          workspaceId: null, attemptGeneration: 1, sessionId: null,
          assistantPlaceholderId: 'first-placeholder', status: 'unconfirmed',
        },
      })
    })
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    advancePastLogoutGuard()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'the two waiting messages are counted before they are removed, and not counted again',
    ).toBe(TWO_NOT_KEPT)
  })

  it('row 5b: typed only, nothing queued — "1 message you had not sent was not kept"', async () => {
    // Only typed text in the composer. The spec's "typed text in the
    // composer" row: exactly one not-kept sentence.
    typeText('typed more text')
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 5b: typed text alone counts as exactly 1 not kept (spec :1057)',
    ).toBe(ONE_NOT_KEPT)
  })

  it('row 5c: a message that was really handed to the server is "may not have been sent" — never a "not kept" sentence', async () => {
    // The pure may-have-gone case: queued offline, drained on reconnect (one
    // message frame out, never confirmed), the sign-in end after. The notice
    // carries ONLY the "may not have been sent" sentence (spec :1059).
    goOffline()
    queueWhileOffline('queued while offline')
    goOnline()
    drainQueue()
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 5c: a message handed to the server and unconfirmed must be named "may not have been sent" and must never add a "not kept" sentence (spec :1059)',
    ).toBe(ONE_MAY)
  })

  it('row 6: the drain-first order — the handed-over message says "may not have been sent", the typed text says 1 not kept, and both survive the second forced sign-out call', async () => {
    // The other order of the same race: B comes online, the queue drains
    // (the message is handed to the server and never confirmed), THEN the
    // sign-in end arrives. The first count: the typed draft is 1 not kept,
    // the handed-over message is 1 may. The listeners run; past the guard a
    // second call arrives: it must not re-count (the re-count would see only
    // the sending bubble and fabricate a may-only notice).
    goOffline()
    queueWhileOffline('queued while offline')
    typeText('typed more text')
    goOnline()
    drainQueue()
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    advancePastLogoutGuard()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    renderSignInScreen()
    expect(
      noticeText(),
      'row 6, the drain before the end: the handed-over message is "may not have been sent" and the typed text is "1 not kept" (spec :1060); a re-count after the listeners emptied the drafts would fabricate a may-only notice',
    ).toBe(ONE_NOT_KEPT_AND_ONE_MAY)
  })

  it('row 3: after row 2 — a fresh page (modules load again, session storage kept), 3 typed messages in different chats, a forced sign-out — the read says 3', async () => {
    // Re-drive row 2's sequence to reach its exact end state, then the fresh
    // page: the module graph loads AGAIN mid-row (the honest page-load
    // simulation), session storage is kept. Three typed messages in three
    // different chats, then a forced sign-out (forceLogout directly — the
    // same forced path every source rides): the fresh count (3) must win; the
    // stale stored notice must not.
    goOffline()
    queueWhileOffline('queued while offline')
    typeText('typed more text')
    goOnline()
    // One fake-clock session for the re-drive (see row 2).
    vi.useFakeTimers()
    await signInEnds()
    await flushSignOutListeners()
    renderSignInScreen()
    expect(noticeText(), 'row 2 re-driven: the first read says 2').toBe(TWO_NOT_KEPT)
    cleanup()
    advancePastLogoutGuard()
    await signInEnds()
    await flushSignOutListeners()
    letLogoutGuardExpire()
    vi.useRealTimers()
    // Row 2's own end state carries over: whatever notice (if any) the second
    // call left sits in session storage — that state is row 2's finding, not
    // this row's oracle. This row's oracle is the final read below.

    // The fresh page: the module graph loads again, session storage is kept.
    vi.resetModules()
    M = await loadModules()
    await act(async () => {
      M.session.useSessionStore.setState(M.session.useSessionStore.getInitialState(), true)
      M.chat.useChatStore.setState(M.chat.useChatStore.getInitialState(), true)
      M.connection.useConnectionStore.setState(
        M.connection.useConnectionStore.getInitialState(),
        true,
      )
      M.auth.useAuthStore.setState({ username: 'ada', token: 't', role: 'owner' } as never)
      M.connection.useConnectionStore.setState({
        connection: recording as never,
        isConnected: true,
        reconnectPhase: null,
        connectionError: null,
      })
      M.session.useSessionStore.getState().setActiveSession('chat-a', 'mia', 'core')
    })
    act(() => {
      M.drafts.setDraftText('chat-page2-a', 'typed in the first chat')
      M.drafts.setDraftText('chat-page2-b', 'typed in the second chat')
      M.drafts.setDraftText('chat-page2-c', 'typed in the third chat')
    })
    expect(M.drafts.getDraft('chat-page2-a').text, 'the fresh drafts sit in the store').toBe(
      'typed in the first chat',
    )
    await act(async () => {
      M.authLogout.forceLogout()
      for (let i = 0; i < 10; i++) await Promise.resolve()
    })
    expect(
      M.drafts.getDraft('chat-page2-a').text,
      'the fresh sign-out listener must have emptied the fresh drafts',
    ).toBe('')
    recheck.kind = 'ok'
    const FreshScreen = (M.loginRoute.Route as unknown as { component: React.ComponentType })
      .component
    render(<FreshScreen />)
    const freshNotice = screen.getByTestId('logout-notice').textContent ?? ''
    expect(
      freshNotice,
      'row 3: the fresh page counts the 3 typed messages afresh (spec :1058 plural rule); the stale stored notice must not win — keeping it fabricates "1" on the fresh page too',
    ).toBe(THREE_NOT_KEPT)
  })
})
