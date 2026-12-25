// RED tests for #1428 step 4 — the delivery deadline for a first message.
// Spec (oracle): docs/internal/specs/1428-rest-delivery-deadline-spec.md,
// draft 3 (worktree head a8d6361beb2d338d22fdd8d2a25c7bf03da1be5f): section
// 2's behaviour table (B1..B8), section 3's non-behaviours and section 6's
// test table (T1..T9).
//
// Round 2 (the SAME RED author, GLM): strengthened after the independent
// CHECK returned BLOCK — F1: the visible label is asserted on the REAL
// rendered notice (the component the chat thread itself uses), with the
// expected strings written out literally here; F2: a retained record whose
// status has left sending/retrying (not_saved, built through the real
// first_message_error path) must stay untouched at the deadline; F4: the
// 30_000 ms boundary is asserted from both sides; F5: time advances another
// full deadline after the late receipt and the answer; F6: fixture casts are
// replaced by typed helpers and a complete Session. B8 (draft 3) settles the
// old F3 question: a first message WITH an uploaded file never uses
// startOrdinaryFirstSend (runPipeline creates the chat first, uploads, then
// sends into the existing chat), so T7 keeps its no-unconfirmed-during-or-
// after shape and an early-timer variant makes no visible difference on that
// path — an expected survivor, recorded in the round-2 report.
//
// GREEN now (comment-only F6 update, 22 Dec): the production constant
// FIRST_SEND_DELIVERY_DEADLINE_MS exists (src/store/chat/first-send.ts,
// implementation commit e1e7bd8757) and this file runs green against it. The
// file still reads the spec-fixed value into a local constant instead of
// importing it (spec section 2: "One constant,
// FIRST_SEND_DELIVERY_DEADLINE_MS = 30_000") — deliberately, so the oracle
// stays independent of the implementation's own constant. The original RED
// state is preserved in the saved receipts: every deadline-firing test failed
// then on its ASSERTION (the status stayed 'sending' forever because no
// deadline existed), never on a compile error. Expected values come from the
// spec, never from a test run.
//
// Visible-result oracle (spec section 6: "the chat state a person sees"):
// the REAL rendered notice. T1 renders the component the chat thread itself
// renders for a first-send row (ConnectionStatus.tsx::
// UserMessageDeliveryStatus, fed the row's own firstSendStatus and
// deliveryStatus exactly as ChatScreen.tsx passes them) and asserts the
// literal spec-fixed strings "Delivery not confirmed" and a Retry control
// (spec B2). The expected strings are written in the test, never read or
// copied from production code, so a production copy change turns the test
// red. Internal timer counts and source text are never asserted.
//
// Store-level boundary (the same shape as the neighbouring repro suites):
// real chat/session/connection/workspaces/ui/draft stores, the real
// bound-send pipeline, the real frame reducers. Replaced edges only: the
// socket sender (a fake connection recording frames), the clock
// (vi.useFakeTimers — the deadline is a timer, so the clock is the process
// edge under test) and, for T7 only, @/lib/api.uploadFiles / createSession
// (hand-held promises = the upload and the chat creation).
//
// Tests that pass green today are T2 (both of its cases), T6, T7 and
// the fixture halves of T4/T5: they assert the ABSENCE of a late
// 'unconfirmed' (B2's otherwise-branch, B3, B6, B7, B8). The 30-second
// deadline exists now (implementation commit e1e7bd8757) and this whole
// suite — these absence cases included — runs green against that live
// timer. They stay in the suite on purpose — spec-derived absence oracles
// that guard against a late 'unconfirmed': a record the deadline does not
// own (a receipt that already arrived, a status that has left
// sending/retrying, an abandoned or replaced first send, an upload still
// running) must never be marked unconfirmed. CA ruling R-A accepts an
// early-armed or submit-time timer variant as equivalent, so these oracles
// are not claimed to kill that variant. CHECK re-proves them green against
// the implementation.
import { act, render, screen } from '@testing-library/react'
import { createElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '@/lib/api'
import { submitDraft } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { addDraftFiles, setDraftText } from '@/store/chat/drafts'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { enterNewChat } from '@/store/session/newChatKey'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { UserMessageDeliveryStatus } from '@/components/chat/ConnectionStatus'
import type { MessageFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { UploadFilesResponse } from '@/lib/api/generated/openapi-types'
import type { Session } from '@/lib/api/sessions'

// Spec section 2 fixes the constant at 30_000 with the CA's reason (the
// receipt waits only for the save; the heartbeat closes a dead connection
// after 60 s at the earliest, so 30 s warns sooner). The production constant
// FIRST_SEND_DELIVERY_DEADLINE_MS now exists (implementation commit
// e1e7bd8757) and holds exactly this value; the spec value stays pinned here
// on purpose, so the oracle never imports the implementation — a wrong
// production value turns the tests red instead of agreeing with itself.
// Swapping this local for the imported constant is deliberately NOT done;
// the assertions stay identical.
const DEADLINE_MS = 30_000

// T7 only: the upload and the chat creation sit at the @/lib/api edge — both
// are hand-held promises there (the same replacement the neighbouring repro
// suites use). Everything else in the module stays real.
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  uploadFiles: vi.fn(),
  createSession: vi.fn(),
}))

function resetStores() {
  act(() => {
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(), activeSessionId: null, activeAgentId: 'mia', sessionByWorkspace: {},
    }, true)
    // Fresh containers: the shared initial state's own objects must not carry a previous test's chat bucket.
    useChatStore.setState({ ...useChatStore.getInitialState(), sessionsById: {}, abandonedFirstSendIds: [], pendingDrainQueue: [], outboundQueue: [] }, true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    localStorage.clear()
    sessionStorage.clear()
  })
  queryClient.clear()
}

beforeEach(() => {
  vi.useFakeTimers()
  resetStores()
})

afterEach(() => {
  vi.clearAllTimers()
  vi.useRealTimers()
  resetStores()
})

const messageFrames = (sender: { send: ReturnType<typeof vi.fn> }) =>
  sender.send.mock.calls.map(([frame]) => frame).filter((frame): frame is MessageFrame => frame.type === 'message')
/** Drain microtasks after a hand-released upload under fake timers: the
 *  bound-send chain from an upload resolution to the wire is promise-only,
 *  so deterministic microtask turns replace the real-timer settle(). */
const settleUpload = () => act(async () => {
  for (let turn = 0; turn < 8; turn += 1) await Promise.resolve()
})
// Server frames go through the store's real entry point, typed as the
// generated ServerFrame union (F6): the literals below must satisfy the real
// frame shapes — no `as never` cast hides a malformed fixture any more.
const frame = (value: ServerFrame) => act(() => { useChatStore.getState().handleFrame(value) })

/** A hand-held promise and its release (F6): the fixture holds an async edge
 *  (the running upload in T7, the upload-entered barrier) and resolves it
 *  from the test, carrying the REAL result type — no shape-hiding cast. The
 *  promise executor assigns the release synchronously, before handOff
 *  returns, so the single definite assignment here is sound. */
function handOff<T>(): { promise: Promise<T>; release: (value: T) => void } {
  let release!: (value: T) => void
  const promise = new Promise<T>((resolve) => { release = resolve })
  return { promise, release }
}

// The created chat the attached first send sends into (T7): a COMPLETE SPA
// Session (src/lib/api/sessions.ts::Session) — F6: every required field of
// the real type is present, no cast.
const CREATED_CHAT: Session = {
  id: 'chat-dd-t7',
  agent_id: 'mia',
  title: 'Attached first send',
  type: 'chat',
  created_at: '2026-12-22T00:00:00.000Z',
  updated_at: '2026-12-22T00:00:00.000Z',
  message_count: 0,
}

function connect() {
  const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
  act(() => {
    // Documented boundary (F6): a send-only stand-in for the socket — the
    // suite observes delivery through the frames send() records and its
    // boolean return. The cast states exactly that boundary; it does not
    // claim a full WsConnection.
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
  })
  return sender
}

/** The ordinary first-send fixture (the repro suites' shape): a new chat for
 *  a workspace, then sendMessage — the send call returns true on the fake
 *  connection and the pending record exists with status 'sending'. F6: the
 *  returned fields are narrowed at runtime instead of cast — the fixture
 *  throws loudly if the record lacks its identity, and the return type is
 *  the real shape. */
function sendFirstMessage(workspaceId: string, text: string) {
  act(() => { useWorkspacesStore.setState({ activeWorkspaceId: workspaceId }) })
  act(() => {
    enterNewChat(workspaceId, 'mia')
    useChatStore.getState().sendMessage(text)
  })
  const pending = useChatStore.getState().pendingFirstSend
  expect(pending?.status, 'fixture: the first send is in flight with status sending').toBe('sending')
  if (!pending?.clientMessageId) throw new Error('fixture: the pending first send has no client_message_id')
  return { id: pending.clientMessageId, generation: pending.attemptGeneration }
}

// ── T1 (spec B1+B2) ─────────────────────────────────────────────────────────
describe('T1: a first send with no receipt becomes unconfirmed at the deadline', () => {
  it('B1+B2: after DEADLINE_MS with no receipt the status is unconfirmed, the real notice reads "Delivery not confirmed" with a Retry control, and no extra reconnect line', () => {
    const sender = connect()
    const { id } = sendFirstMessage('ws-dd-t1', 'hello deadline')
    expect(messageFrames(sender), 'fixture: exactly the send frame went out').toHaveLength(1)

    // B1: the send returned true, so a timer of the spec-fixed 30_000 ms is
    // armed. The boundary is asserted from BOTH sides (F4, written as
    // numbers): one millisecond before the deadline the send is still in
    // flight, and only the last millisecond may turn it unconfirmed. An
    // implementation that fires at 29_999 ms or anything earlier fails the
    // first assertion.
    act(() => { vi.advanceTimersByTime(29_999) })
    expect(useChatStore.getState().pendingFirstSend?.status,
      'B1: the send is STILL sending at 29_999 ms — the deadline is the spec-fixed 30_000, never earlier').toBe('sending')
    act(() => { vi.advanceTimersByTime(1) })

    // B2: the visible result — the pending record and the message row carry
    // 'unconfirmed'. RED today: no deadline exists, so the status is still
    // 'sending'.
    const pending = useChatStore.getState().pendingFirstSend
    expect(pending?.clientMessageId, 'B2: the deadline names the same message').toBe(id)
    expect(pending?.status, 'T1/B2 RED: after DEADLINE_MS the status is unconfirmed, not sending').toBe('unconfirmed')
    const bucket = useChatStore.getState().sessionsById['__pending']
    const row = bucket?.messagesById[id]
    expect(row?.firstSendStatus, 'T1/B2 RED: the message row is unconfirmed too (what the row renders)').toBe('unconfirmed')
    expect(row?.deliveryStatus, 'T1/B2: the row is not failed — nothing was refused, just unconfirmed').not.toBe('failed')

    // B2, the REAL rendered notice (F1): the component the chat thread itself
    // renders for a first-send row (ConnectionStatus.tsx::
    // UserMessageDeliveryStatus), fed the row's own firstSendStatus and
    // deliveryStatus exactly as ChatScreen.tsx passes them. The expected
    // strings are written here, never read or copied from production code —
    // a production copy change turns this red. (The onRetry stand-in is the
    // click edge only; the click behaviour is T4's store-level Retry.)
    render(createElement(UserMessageDeliveryStatus, {
      state: row?.deliveryStatus ?? 'sending',
      agentName: 'Mia',
      firstSendStatus: row?.firstSendStatus,
      onRetry: () => {},
    }))
    expect(screen.getByText('Delivery not confirmed'),
      'T1/B2: the real notice reads exactly "Delivery not confirmed"').toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' }),
      'T1/B2: the real notice offers a Retry control').toBeInTheDocument()

    // B2: "The connection is still up, so no extra 'reconnect…' message is
    // shown" — the send-false path sets this error line, the deadline must not.
    expect(useConnectionStore.getState().connectionError, 'B2: no reconnect error line appears — the connection never dropped').toBeNull()
    expect(useUiStore.getState().toasts, 'B2: no toast was raised by the deadline either').toStrictEqual([])
  })
})

// ── T2 (spec B3, and B2's otherwise-branch) ─────────────────────────────────
describe('T2: a receipt before the deadline is never overwritten by it', () => {
  it('B3: a receipt before DEADLINE_MS leaves the message saved; the expired deadline does nothing', () => {
    const sender = connect()
    const { id } = sendFirstMessage('ws-dd-t2', 'confirm me early')
    expect(messageFrames(sender), 'fixture: exactly the send frame went out').toHaveLength(1)

    // The receipt arrives well before the deadline.
    frame({ type: 'session_started', session_id: 'chat-dd-t2', agent_id: 'mia', client_message_id: id })
    expect(useChatStore.getState().pendingFirstSend, 'fixture: the receipt cleared the pending record').toBeNull()
    const saved = useChatStore.getState().sessionsById['chat-dd-t2']?.messagesById[id]
    expect(saved?.firstSendStatus, 'fixture: the receipt saved the message').toBe('saved')
    expect(saved?.deliveryStatus, 'fixture: the receipt marked it received').toBe('received')

    // B3: at B2 nothing happens — the deadline finds no 'sending' record.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS + 1_000) })

    expect(useChatStore.getState().pendingFirstSend, 'B3: the expired deadline does not resurrect a record').toBeNull()
    expect(useChatStore.getState().sessionsById['chat-dd-t2']?.messagesById[id]?.firstSendStatus,
      'B3: the saved message is never moved to unconfirmed').toBe('saved')
    expect(useConnectionStore.getState().connectionError, 'B3: no error line').toBeNull()
  })

  // F2: the status guard matters on its own. A record can leave
  // sending/retrying while STILL existing — the real not_saved path
  // (first-send-frames.ts::handleFirstSendError) retains the pending record
  // with the same id and generation. B2's "otherwise do nothing" must hold
  // there too: overwriting not_saved with unconfirmed would erase a known
  // failure state the person can already act on.
  it('B2: a retained record whose status has left sending/retrying (not_saved) stays not_saved at the deadline — the timer changes nothing', () => {
    const sender = connect()
    const { id, generation } = sendFirstMessage('ws-dd-t2b', 'refuse my save')
    expect(messageFrames(sender), 'fixture: exactly the send frame went out').toHaveLength(1)

    // BEFORE the deadline, the real first_message_error 'not_saved' path
    // retains the pending record — same client_message_id, same
    // attemptGeneration — and moves it out of sending/retrying into the
    // known failure state not_saved ("Could not save message" + Retry).
    frame({ type: 'error', message: 'The server could not save this message.', client_message_id: id, first_message_error: 'not_saved' })
    const retained = useChatStore.getState().pendingFirstSend
    expect(retained?.clientMessageId, 'fixture: the not_saved error retained the pending record').toBe(id)
    expect(retained?.attemptGeneration, 'fixture: the retained record is this same attempt').toBe(generation)
    expect(retained?.status, 'fixture: the record has left sending/retrying — it is not_saved').toBe('not_saved')
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[id]?.firstSendStatus,
      'fixture: the row shows not_saved').toBe('not_saved')

    // B2: the deadline ends and finds the record with the SAME id and
    // generation but a status that is no longer sending/retrying: it must do
    // NOTHING — on the record, on the visible row, and on the error surface.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS + 1_000) })

    expect(useChatStore.getState().pendingFirstSend?.status,
      'B2: the deadline never moves a not_saved record — it stays not_saved').toBe('not_saved')
    expect(useChatStore.getState().pendingFirstSend?.clientMessageId, 'B2: the record keeps its id').toBe(id)
    expect(useChatStore.getState().pendingFirstSend?.attemptGeneration, 'B2: the record keeps its generation').toBe(generation)
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[id]?.firstSendStatus,
      'B2: the row keeps its not_saved state too').toBe('not_saved')
    expect(useConnectionStore.getState().connectionError, 'B2: the deadline adds no error line').toBeNull()
    expect(useUiStore.getState().toasts, 'B2: the deadline raises no toast').toStrictEqual([])
  })
})

// ── T3 (spec B4) ────────────────────────────────────────────────────────────
describe('T3: a receipt after the deadline clears the notice and the answer appears exactly once', () => {
  it('B4: late receipt clears unconfirmed to saved/received; the answer lands once, no empty bubble — also after another full deadline', () => {
    const sender = connect()
    const { id } = sendFirstMessage('ws-dd-t3', 'late receipt')

    // The deadline passes with no receipt (B2, RED half).
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    expect(useChatStore.getState().pendingFirstSend?.status, 'T3/B4 RED: the deadline made the send unconfirmed first').toBe('unconfirmed')
    // B4: the empty answer bubble is already gone at this point
    // (setFirstSendStatus removes the placeholder).
    const pendingBucket = useChatStore.getState().sessionsById['__pending']
    expect(pendingBucket?.messageOrder, 'B4: only the user message remains — the empty answer bubble is gone').toStrictEqual([id])

    // The receipt arrives AFTER the deadline (the connection stayed up).
    frame({ type: 'session_started', session_id: 'chat-dd-t3', agent_id: 'mia', client_message_id: id })
    expect(useChatStore.getState().pendingFirstSend, 'B4: the late receipt cleared the notice (no pending record)').toBeNull()
    const received = useChatStore.getState().sessionsById['chat-dd-t3']?.messagesById[id]
    expect(received?.firstSendStatus, 'B4: the notice cleared to the saved label').toBe('saved')
    expect(received?.deliveryStatus, 'B4: the message shows as received').toBe('received')

    // The answer follows. The live turn streams plain token frames (the
    // message_id-less fallback the reducer documents for hand-built frames),
    // then the turn ends.
    frame({ type: 'token', session_id: 'chat-dd-t3', content: 'the ' })
    frame({ type: 'token', session_id: 'chat-dd-t3', content: 'answer' })
    frame({ type: 'done', session_id: 'chat-dd-t3' })

    const bucket = useChatStore.getState().sessionsById['chat-dd-t3']
    const assistants = (bucket?.messageOrder ?? []).map((mid) => bucket?.messagesById[mid]).filter((m) => m?.role === 'assistant')
    expect(assistants, 'B4: exactly ONE answer bubble appears (once, not twice)').toHaveLength(1)
    expect(assistants[0]?.content, 'B4: the answer text is complete in that one bubble').toBe('the answer')
    expect(assistants.some((m) => !(m?.content ?? '').trim()), 'B4: no leftover EMPTY answer bubble anywhere').toBe(false)
    expect(bucket?.isStreaming, 'B4: the turn ended — no spinner left behind').toBe(false)
    expect(messageFrames(sender), 'B4: the answer flow sent no second message frame').toHaveLength(1)

    // F5: time does not stop at the receipt. Another full deadline after the
    // late receipt and the complete answer must leave the final visible
    // state unchanged: a callback deferred past the receipt (for example a
    // late re-added empty placeholder) fires inside this window and is
    // caught by these assertions.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    const finalBucket = useChatStore.getState().sessionsById['chat-dd-t3']
    const finalAssistants = (finalBucket?.messageOrder ?? []).map((mid) => finalBucket?.messagesById[mid]).filter((m) => m?.role === 'assistant')
    expect(finalAssistants, 'B4 final: still exactly ONE answer bubble after another full deadline').toHaveLength(1)
    expect(finalAssistants[0]?.content, 'B4 final: the answer text is unchanged by anything later').toBe('the answer')
    expect(finalAssistants.some((m) => !(m?.content ?? '').trim()),
      'B4 final: no empty answer bubble appeared after the deadline either').toBe(false)
    const unconfirmedAfter = Object.values(useChatStore.getState().sessionsById)
      .flatMap((sessionBucket) => Object.values(sessionBucket?.messagesById ?? {}))
      .filter((message) => message?.firstSendStatus === 'unconfirmed')
    expect(unconfirmedAfter, 'B4 final: no unconfirmed appears anywhere after another full deadline').toStrictEqual([])
    expect(finalBucket?.messagesById[id]?.firstSendStatus, 'B4 final: the message still shows saved').toBe('saved')
    expect(finalBucket?.messagesById[id]?.deliveryStatus, 'B4 final: the message still shows received').toBe('received')
    expect(useChatStore.getState().pendingFirstSend, 'B4 final: no pending record came back').toBeNull()
    expect(messageFrames(sender), 'B4 final: still exactly one sent frame').toHaveLength(1)
  })
})

// ── T4 (spec B5) ────────────────────────────────────────────────────────────
describe('T4: Retry keeps the id, gets a new generation, and its own deadline fires', () => {
  it('B5: the retried attempt has the same client_message_id and a different attemptGeneration; its deadline gives unconfirmed again', () => {
    const sender = connect()
    const { id, generation } = sendFirstMessage('ws-dd-t4', 'retry me at the clock')

    // First deadline passes.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    expect(useChatStore.getState().pendingFirstSend?.status, 'T4/B5 RED: the first deadline made the send unconfirmed').toBe('unconfirmed')

    // The person presses Retry (connection never dropped).
    act(() => { useChatStore.getState().retryFirstSend() })
    const retried = useChatStore.getState().pendingFirstSend
    expect(retried?.clientMessageId, 'B5: Retry keeps the SAME client_message_id').toBe(id)
    // The spec fixes "new attemptGeneration" — a generation DIFFERENT from
    // the first attempt, not a specific increment.
    expect(retried?.attemptGeneration, 'B5: Retry carries a DIFFERENT attemptGeneration than the first attempt').not.toBe(generation)
    expect(retried?.status, 'B5: the retried attempt is checking delivery (retrying)').toBe('retrying')

    // The second attempt's own deadline.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    expect(useChatStore.getState().pendingFirstSend?.status, 'T4/B5 RED: the SECOND deadline gives unconfirmed again').toBe('unconfirmed')
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[id]?.firstSendStatus,
      'B5: the row shows unconfirmed for the second attempt too').toBe('unconfirmed')
    expect(messageFrames(sender), 'B5: retry sent exactly one more frame (counted fully in T8)').toHaveLength(2)
  })
})

// ── T5 (spec B5 race) ───────────────────────────────────────────────────────
describe('T5: a retry must not be moved to unconfirmed by the FIRST attempt old deadline', () => {
  it('B5 race: send, disconnect, Retry — at the first attempt deadline the retry is still retrying; only its own deadline confirms the failure', () => {
    const sender = connect()
    const { id, generation } = sendFirstMessage('ws-dd-t5', 'race me')

    // 1 s in, the connection drops (the runtime's markFirstSendDisconnected path).
    act(() => {
      vi.advanceTimersByTime(1_000)
      useConnectionStore.getState().setConnected(false)
      useChatStore.getState().markFirstSendDisconnected()
    })
    expect(useChatStore.getState().pendingFirstSend?.status, 'fixture: the disconnect made the send unconfirmed (existing path)').toBe('unconfirmed')

    // The person reconnects and presses Retry: same id, new generation.
    act(() => {
      useConnectionStore.getState().setConnected(true)
      useChatStore.getState().retryFirstSend()
    })
    const retried = useChatStore.getState().pendingFirstSend
    expect(retried?.clientMessageId, 'fixture: the retry keeps the id').toBe(id)
    expect(retried?.attemptGeneration, 'fixture: the retry carries a generation different from the first attempt').not.toBe(generation)
    expect(retried?.status, 'fixture: the retry is in flight').toBe('retrying')

    // t = 30 s: the FIRST attempt's (long gone) deadline moment. B5: "The old
    // timer ends later, finds a different generation and does nothing."
    act(() => { vi.advanceTimersByTime(29_000) })
    expect(useChatStore.getState().pendingFirstSend?.status,
      'T5/B5: at the OLD attempt deadline the retried attempt is NOT moved to unconfirmed early — still retrying')
      .toBe('retrying')

    // t = 31 s: the retry's OWN deadline (it started 1 s in).
    act(() => { vi.advanceTimersByTime(1_000) })
    expect(useChatStore.getState().pendingFirstSend?.status,
      'T5/B5 RED: at its OWN deadline the retry becomes unconfirmed (today nothing ever fires)')
      .toBe('unconfirmed')
    expect(messageFrames(sender), 'B5: the race sent one frame per attempt only').toHaveLength(2)
  })
})

// ── T6 (spec B6/B7) ─────────────────────────────────────────────────────────
describe('T6: after abandon or replacement no late unconfirmed appears on the visible chat', () => {
  it('B6/B7: abandon then a different first message — the old deadline leaves the new one sending and adds nothing visible', () => {
    const sender = connect()
    const { id: firstId } = sendFirstMessage('ws-dd-t6', 'abandon me')

    // 10 s in, the person abandons the stuck first message…
    act(() => { vi.advanceTimersByTime(10_000) })
    act(() => { useChatStore.getState().abandonPendingFirstSend() })
    expect(useChatStore.getState().pendingFirstSend, 'fixture: the abandon cleared the pending record').toBeNull()

    // …and sends a DIFFERENT first message (a new chat, a new id and generation).
    act(() => {
      enterNewChat('ws-dd-t6', 'mia')
      useChatStore.getState().sendMessage('the replacement')
    })
    const replacement = useChatStore.getState().pendingFirstSend
    expect(replacement?.clientMessageId, 'B7: a different message now owns the pending slot').toBeTruthy()
    expect(replacement?.clientMessageId, 'B7: the replacement is not the abandoned message').not.toBe(firstId)
    expect(replacement?.attemptGeneration, 'B7: the replacement carries a newer generation').toBeGreaterThan(1)
    expect(replacement?.status, 'fixture: the replacement is sending').toBe('sending')

    // t = 30 s: the ABANDONED message's deadline moment (it was armed at t=0).
    act(() => { vi.advanceTimersByTime(20_000) })
    expect(useChatStore.getState().pendingFirstSend?.clientMessageId, 'B6/B7: the replacement still owns the record at the old deadline').toBe(replacement?.clientMessageId)
    expect(useChatStore.getState().pendingFirstSend?.status,
      'T6/B6/B7: the old deadline does not touch the replacement (own deadline at t=40 s, still sending)')
      .toBe('sending')
    const unconfirmedAnywhere = Object.values(useChatStore.getState().sessionsById)
      .flatMap((bucket) => Object.values(bucket?.messagesById ?? {}))
      .filter((message) => message?.firstSendStatus === 'unconfirmed')
    expect(unconfirmedAnywhere, 'B6/B7: no late unconfirmed appears on the visible chat').toStrictEqual([])
    expect(useConnectionStore.getState().connectionError, 'B6/B7: no error line').toBeNull()
    expect(messageFrames(sender).filter((entry) => entry.content === 'abandon me'), 'B6: the abandoned message is never re-sent by anything').toHaveLength(1)
  })
})

// ── T7 (spec B8, draft 3) ───────────────────────────────────────────────────
// B8 (draft 3): a first message WITH an uploaded file is not covered by the
// deadline at all — runPipeline creates the chat first (createForKey), then
// uploads, then sends into that EXISTING chat, so startOrdinaryFirstSend
// never runs and the row has no unconfirmed state. The test keeps the whole
// shape: no unconfirmed while the upload runs, none after the send, none
// after another full deadline on the created-chat row.
describe('T7: an upload longer than the constant never shows unconfirmed while uploading', () => {
  it('B8: a first send with an attachment stays upload-bound past DEADLINE_MS — no unconfirmed while the upload runs', async () => {
    const sender = connect()
    // A hand-held upload at the @/lib/api edge (= the upload is still running)
    // and a faked chat creation (the attached first send creates its chat
    // first, per the bound-send pipeline). Both edges carry their REAL
    // response types (F6): the generated UploadFilesResponse and a complete
    // SPA Session — no shape-hiding cast.
    vi.mocked(api.uploadFiles).mockReset()
    let released = false
    const { promise: uploadPromise, release: releaseUpload } = handOff<UploadFilesResponse>()
    const releaseUploadNow = (value: UploadFilesResponse) => { released = true; releaseUpload(value) }
    const { promise: entered, release: enterUpload } = handOff<void>()
    vi.mocked(api.uploadFiles).mockImplementation(() => { enterUpload(undefined); return uploadPromise })
    vi.mocked(api.createSession).mockResolvedValue(CREATED_CHAT)

    act(() => { useWorkspacesStore.setState({ activeWorkspaceId: 'ws-dd-t7' }) })
    let key = ''
    act(() => { key = enterNewChat('ws-dd-t7', 'mia') })
    act(() => {
      setDraftText(key, 'file first')
      addDraftFiles(key, [new File(['x'], 'note.txt', { type: 'text/plain' })])
    })
    let accepted = false
    act(() => { accepted = submitDraft('Composer Send') })
    expect(accepted, 'fixture: the submit was accepted').toBe(true)
    await entered
    expect(vi.mocked(api.uploadFiles).mock.calls, 'fixture: the upload was entered exactly once').toHaveLength(1)
    expect(released, 'fixture: the upload is still unresolved').toBe(false)
    expect(useChatStore.getState().pendingFirstSend, 'fixture: nothing is pending while the upload runs').toBeNull()

    // B8: the upload outlasts the constant. While it runs, the timer has not
    // started (on this path there is no first-send timer at all — spec B8,
    // draft 3), so no unconfirmed may appear anywhere.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS + 5_000) })
    expect(useChatStore.getState().pendingFirstSend, 'B8: no pending record exists while uploading').toBeNull()
    expect(messageFrames(sender), 'B8: nothing went on the wire while the upload ran').toStrictEqual([])
    const unconfirmedAnywhere = Object.values(useChatStore.getState().sessionsById)
      .flatMap((bucket) => Object.values(bucket?.messagesById ?? {}))
      .filter((message) => message?.firstSendStatus === 'unconfirmed')
    expect(unconfirmedAnywhere, 'T7/B8: an upload longer than the constant gives no unconfirmed while uploading').toStrictEqual([])

    // The upload finishes; the message is handed over now (the attached first
    // send created its chat, so this row carries follow-up delivery semantics
    // — spec section 0 and B8, draft 3: only the ordinary first-send machine
    // has unconfirmed, and this path never enters it).
    await act(async () => {
      releaseUploadNow({ files: [{ name: 'note.txt', path: 'uploads/chat-dd-t7/note.txt', size: 1, content_type: 'text/plain', ref: 'media://dd-t7' }] })
      await settleUpload()
    })
    expect(released, 'fixture: the upload was released').toBe(true)
    expect(messageFrames(sender), 'fixture: exactly one message frame after the upload').toHaveLength(1)
    expect(messageFrames(sender)[0]?.session_id, 'fixture: the frame names the created chat').toBe('chat-dd-t7')

    // A full deadline after the send: still no unconfirmed — this row is
    // outside the first-send machine (spec section 0, B8 draft 3), the
    // deadline must not leak onto it.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    const stillNoUnconfirmed = Object.values(useChatStore.getState().sessionsById)
      .flatMap((bucket) => Object.values(bucket?.messagesById ?? {}))
      .filter((message) => message?.firstSendStatus === 'unconfirmed')
    expect(stillNoUnconfirmed, 'B8/section 0: the deadline never marks the created-chat row unconfirmed').toStrictEqual([])
    expect(useConnectionStore.getState().connectionError, 'B8: no error line').toBeNull()
  })
})

// ── T8 (spec: frames) ───────────────────────────────────────────────────────
describe('T8: exactly one message frame per send and per Retry', () => {
  it('one message frame per send and one per Retry — the deadline and the retry add none', () => {
    const sender = connect()
    const { id } = sendFirstMessage('ws-dd-t8', 'count me')

    // The send produced exactly one message frame, carrying this attempt's id.
    const firstAttempt = messageFrames(sender).map((entry) => ({ client_message_id: entry.client_message_id, content: entry.content }))
    expect(firstAttempt, 'frames: the send is exactly one frame with this id and text')
      .toStrictEqual([{ client_message_id: id, content: 'count me' }])

    // The deadline passes; it must not add a frame.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    expect(useChatStore.getState().pendingFirstSend?.status, 'fixture: the deadline reached unconfirmed').toBe('unconfirmed')
    expect(messageFrames(sender), 'frames: the deadline itself adds no message frame').toHaveLength(1)

    // The Retry sends the attempt's payload again: exactly one more frame,
    // same id, same text (B5: Retry keeps the id).
    act(() => { useChatStore.getState().retryFirstSend() })
    const after = messageFrames(sender).map((entry) => ({ client_message_id: entry.client_message_id, content: entry.content }))
    expect(after, 'T8 RED: exactly one frame per send and per Retry — same id, same text, twice in total')
      .toStrictEqual([
        { client_message_id: id, content: 'count me' },
        { client_message_id: id, content: 'count me' },
      ])
  })
})

// ── T9 (spec T9; section 3 "must not keep a copy") ──────────────────────────
describe('T9: a model choice made while sending survives the deadline', () => {
  it('the deadline writes the CURRENT record: the model picked during sending is still there after the deadline', () => {
    const sender = connect()
    const { id } = sendFirstMessage('ws-dd-t9', 'pick a model meanwhile')

    // The person picks another model while the message is sending. The store's
    // explicit pick (setNextModel with source 'user') updates the pending
    // chat's own preference (store.ts::pendingModelChoicePatch).
    act(() => { useChatStore.getState().setNextModel('other-model-9', 'prov-9', 'user') })
    const chosen = useChatStore.getState().pendingFirstSend?.modelChoice
    expect(chosen, 'fixture: the pick landed on the pending record').toStrictEqual({ model: 'other-model-9', provider: 'prov-9' })

    // The deadline ends.
    act(() => { vi.advanceTimersByTime(DEADLINE_MS) })
    const after = useChatStore.getState().pendingFirstSend
    expect(after?.status, 'T9 RED: the deadline made the send unconfirmed').toBe('unconfirmed')
    expect(after?.clientMessageId, 'B2: still the same message').toBe(id)
    // Section 3: "The timer must not keep a copy of the pending record … an
    // old copy would undo a model choice the person made in the meantime."
    expect(after?.modelChoice, 'T9: the model choice picked while sending survives the deadline').toStrictEqual({ model: 'other-model-9', provider: 'prov-9' })
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[id]?.firstSendStatus,
      'T9: the row shows unconfirmed').toBe('unconfirmed')
    expect(messageFrames(sender), 'T9: the deadline added no frame').toHaveLength(1)
  })
})
