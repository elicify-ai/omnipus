// #1604 F1 — returning to a chat whose retry ended while you were away.
//
// Expected values come from the task brief's RULE rows 1-6, never from the
// implementation. Real: WsConnection over TestSocket, the real chat store and
// session store, and the foreground projection the UI reads (isStreaming,
// providerRetryEvent, messages). Doubles: only the browser
// WebSocket and the rAF batch barrier, both process-edge.
//
// Frames follow the server's attach order:
// pkg/gateway/history_page_websocket.go::sendPreparedHistorySnapshot sends
// session_snapshot -> session_state -> replay frames -> diagnostic done ->
// projection frames (pkg/gateway/ws_hub_projection.go::projectionFrames; a
// still-retrying turn's current provider_retry item, unsequenced) ->
// catch_up_complete.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Message } from '@/lib/api/generated/openapi-types'
import type {
  ProviderRetryFrame,
  ReplayErrorFrame,
  ServerFrame,
  SessionStateFrame,
} from '@/lib/api/generated/asyncapi-types'
import { codeToDisplay } from '@/lib/llm-error'
import { getMessages, useChatStore, type SessionChatState } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { resetRealStores } from '../../tests/l1-room-ui/harness'
import { historyTransport } from '../../tests/chat-history-paging/transport'
import { SID, STAMP, entry, expectValidPage, page, replay, snapshot } from '../../tests/chat-history-paging/fixtures'

const A = SID
const B = 'return-to-retrying-other-chat'
const BOOT = 'return-retry-boot'

const TURN_A = { turn_id: 'return-A-turn', agent_id: 'mia', started_at: STAMP }
const TURN_B = { turn_id: 'return-B-turn', agent_id: 'jim', started_at: STAMP }

const QUESTION = 'Will you answer?'
const QUESTION_B = 'Are you still waiting there?'
const ANSWER = 'One complete answer.'
const PARTIAL = 'Half of the answer, '
const FULL = 'Half of the answer, then the rest of it.'
const FINAL_ERROR = "I couldn't reach deadend (127.0.0.1): connection refused. Fix: check your network or proxy."
const STOP_NOTICE = codeToDisplay.turn_canceled
const RETRY_CAUSE = "I can't reach deadend: connection refused."
const RETRY_CAUSE_B = 'Rate limited; retrying.'

type Wire = ReturnType<typeof historyTransport>
let wire: Wire | undefined

function currentWire(): Wire {
  if (!wire) throw new Error('instrument: no test transport')
  return wire
}

function resetStores(): void {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(STAMP)
  resetRealStores()
  useSessionStore.getState().setActiveSession(A, 'mia')
  useChatStore.getState().releaseSessionHistory(A)
}

function connect(): void {
  wire?.connection.disconnect()
  wire = historyTransport()
}

function cleanup(): void {
  wire?.connection.disconnect()
  wire = undefined
  vi.unstubAllGlobals()
  vi.useRealTimers()
}

beforeEach(() => {
  resetStores()
  connect()
})

afterEach(cleanup)

function bucketOf(sid: string): SessionChatState {
  const bucket = useChatStore.getState().sessionsById[sid]
  if (!bucket) throw new Error(`instrument: no bucket for ${sid}`)
  return bucket
}

type RenderedRow = { status: string | undefined; content: string; streaming: boolean }

/** The assistant rows a reader sees in one chat, excluding the cancelled-turn
 * boundary marker (it is metadata, never a drawn answer or notice). */
function replyRows(sid: string): RenderedRow[] {
  return getMessages(bucketOf(sid))
    .filter((m) => m.role === 'assistant' && m.historyBoundary !== 'turn_canceled')
    .map((m) => ({ status: m.status, content: m.content ?? '', streaming: m.isStreaming === true }))
}

function questionRow(rank: number, id: string, clientMessageId: string, text: string): Message {
  return entry(rank, { id, client_message_id: clientMessageId, content: text, role: 'user' })
}

/** Send a real chat message in the foreground chat and echo the server's
 * user_message + message_status(working) frames for it. */
function askLive(sid: string, opts: { id: string; text: string; rank: number; seq: number }): Message {
  expect(useSessionStore.getState().activeSessionId, 'instrument: the asking chat is foreground').toBe(sid)
  useChatStore.getState().sendMessage(opts.text)
  const sent = currentWire().socket.sent.at(-1)
  if (sent?.type !== 'message') throw new Error(`instrument: expected a real message frame, got ${sent?.type}`)
  const clientMessageId = sent.client_message_id
  expect(clientMessageId, 'the sent message carries a client message id').toBeTypeOf('string')
  const asked = questionRow(opts.rank, opts.id, clientMessageId!, opts.text)
  currentWire().deliver(
    { type: 'user_message', session_id: sid, seq: opts.seq, id: asked.id, client_message_id: clientMessageId!, content: opts.text, timestamp: STAMP },
    { type: 'message_status', session_id: sid, seq: opts.seq + 1, client_message_id: clientMessageId!, state: 'working' },
  )
  return asked
}

function turnStarted(sid: string, turn: typeof TURN_A): ServerFrame {
  return { type: 'turn_started', session_id: sid, active_turn: turn }
}

function retryFrame(sid: string, turnId: string, attempt: number, overrides: Partial<ProviderRetryFrame> = {}): ProviderRetryFrame {
  return {
    type: 'provider_retry', session_id: sid, turn_id: turnId,
    provider: 'deadend', model: 'dead-1', error_code: 'network',
    sent_at: STAMP, retry_at: '2026-10-21T10:00:20Z', retry_after_seconds: 20,
    attempt, max_attempts: 6, text: RETRY_CAUSE,
    ...overrides,
  }
}

/** Open/reattach a chat for real and deliver the server's snapshot-mode attach
 * replay in the gateway's own order. */
function openHistory(
  sid: string,
  cut: number,
  opts: {
    sources?: Message[]
    historical?: ServerFrame[]
    live?: ServerFrame[]
    active?: boolean
    rows?: number
    afterAttach?: () => void
  } = {},
): void {
  const sources = opts.sources ?? []
  const historical = opts.historical ?? []
  const live = opts.live ?? []
  const rows = opts.rows ?? sources.length
  const selected = page(sources, { sessionId: sid, rows })
  expectValidPage(selected, sources.map((s) => s.history_position!), rows)

  const agent = sid === A ? 'mia' : 'jim'
  expect(
    useSessionStore.getState().attachToSession(sid, 'chat', undefined, agent, { recordForWorkspace: false }),
    `instrument: attach to ${sid} was sent`,
  ).toBe(true)
  const request = currentWire().socket.sent.at(-1)
  expect(request).toMatchObject({ type: 'attach_session', session_id: sid })
  expect(request, 'no cursor: the server must answer with a full snapshot replay').not.toHaveProperty('since_seq')
  opts.afterAttach?.()

  const state: SessionStateFrame = {
    type: 'session_state', session_id: sid, user_id: 'return-retry-reader',
    pending_approvals: [], emitted_at: STAMP, boot_id: BOOT,
    history_state: { status: 'available' },
    ...(opts.active ? { active_turn: TURN_A } : {}),
  }
  currentWire().deliver(
    { ...snapshot(selected), boot_id: BOOT, seq: cut },
    state,
    ...historical,
    { type: 'done', session_id: sid, stats: { frames_emitted: historical.length } },
    ...live,
    { type: 'catch_up_complete', session_id: sid, boot_id: BOOT, seq: cut, mode: 'snapshot' },
  )
  const bucket = bucketOf(sid)
  expect(bucket.history.historyLoaded, `instrument: history committed for ${sid}`).toBe(true)
  expect(bucket.cursor?.seq, `instrument: cursor adopted for ${sid}`).toBe(cut)
  expect(useChatStore.getState().isReplaying, 'instrument: replay finished').toBe(false)
}

function replayError(saved: Message, message: string, code: 'network' | 'turn_canceled', turnId: string): ReplayErrorFrame {
  return {
    type: 'replay_error', session_id: A, entry_id: saved.id, timestamp: STAMP,
    kind: 'error', message, agent_id: 'mia',
    history_origin: { position: saved.history_position!, entry_id: saved.id, turn_id: turnId },
    payload: {
      llm_error: code === 'turn_canceled'
        ? { code: 'turn_canceled', message, retryable: true }
        : { code, message, retryable: true, failure_class: 'network', message_assembled: true },
    },
  }
}

/** Exact chat state for RULE 5's retained-row comparison and RULE 6's
 * "changes nothing" oracle: busy/retry state, message order, and every row's
 * full contents. */
function activityOf(sid: string) {
  const b = bucketOf(sid)
  return {
    activeTurnId: b.activeTurnId,
    activeTurnAgentId: b.activeTurnAgentId,
    isStreaming: b.isStreaming,
    providerRetryEvent: b.providerRetryEvent,
    cancelStage: b.cancelStage,
    messageOrder: [...b.messageOrder],
    messages: getMessages(b).map((m) => ({ ...m })),
  }
}

/** RULE 5's retry line and busy sign. */
function busySignOf(sid: string) {
  const b = bucketOf(sid)
  return {
    activeTurnId: b.activeTurnId,
    activeTurnAgentId: b.activeTurnAgentId,
    isStreaming: b.isStreaming,
    providerRetryEvent: b.providerRetryEvent,
    cancelStage: b.cancelStage,
  }
}

describe('#1604 F1 returning to a chat whose retry ended while away', () => {
  // RULE 1: Back in a chat whose turn ENDED while away (failed, answered, or
  // stopped before first word): saved result stands there once, no retry line,
  // no empty working row, not busy (no Stop button), person can write.
  it.each(['failed', 'finished', 'stopped'] as const)(
    'rule 1 (%s): the saved result stands once and the returned chat is idle and writable',
    (outcome) => {
      openHistory(A, 100)
      const asked = askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
      currentWire().deliver(
        turnStarted(A, TURN_A),
        { ...retryFrame(A, TURN_A.turn_id, 2), seq: 103 },
      )
      expect(bucketOf(A)).toMatchObject({
        isStreaming: true, activeTurnId: TURN_A.turn_id,
      })
      expect(bucketOf(A).providerRetryEvent?.attempt, 'instrument: the stale retry was live before leaving').toBe(2)

      // Leave A for B while A waits to retry.
      openHistory(B, 200)
      expect(bucketOf(A), 'instrument: A keeps its pending turn while away').toMatchObject({
        activeTurnId: TURN_A.turn_id, isStreaming: true,
      })
      expect(useChatStore.getState().isStreaming, 'instrument: B does not inherit A activity').toBe(false)
      vi.setSystemTime('2026-10-21T10:01:40Z')

      // A's turn ended while the person was in B; the server now replays the
      // saved outcome.
      const sources: Message[] = [asked]
      const historical: ServerFrame[] = [replay(asked, A)]
      let expected: RenderedRow[]
      if (outcome === 'finished') {
        const saved = entry(2, { id: 'reply-a', role: 'assistant', content: ANSWER, turn_id: TURN_A.turn_id })
        sources.push(saved)
        historical.push(replay(saved, A))
        expected = [{ status: 'done', content: ANSWER, streaming: false }]
      } else {
        const stopped = outcome === 'stopped'
        const message = stopped ? STOP_NOTICE : FINAL_ERROR
        const saved = entry(2, { id: 'outcome-a', role: 'system', type: 'system', content: message })
        sources.push(saved)
        historical.push(replayError(saved, message, stopped ? 'turn_canceled' : 'network', TURN_A.turn_id))
        if (stopped) {
          expect(STOP_NOTICE, 'instrument: the Stop catalogue sentence is not empty').toMatch(/\S/)
          const marker = entry(3, { id: 'canceled-a', type: 'turn_canceled', turn_id: TURN_A.turn_id, role: undefined, content: '' })
          sources.push(marker)
          historical.push({
            type: 'replay_message', session_id: A, turn_id: TURN_A.turn_id,
            role: 'turn_canceled', content: 'Turn canceled',
            history_origin: { position: marker.history_position!, entry_id: marker.id, turn_id: TURN_A.turn_id },
          })
        }
        expected = [{ status: 'error', content: message, streaming: false }]
      }
      openHistory(A, 108, { sources, historical, rows: outcome === 'stopped' ? 2 : sources.length })

      const bucket = bucketOf(A)
      const shown = useChatStore.getState()
      // Chat's own state: not busy, no announced turn, no retry, no cancel stage.
      expect.soft(bucket.activeTurnId, 'bucket: the ended turn is not announced').toBeNull()
      expect.soft(bucket.isStreaming, 'bucket: no Stop button / composer lock').toBe(false)
      expect.soft(bucket.providerRetryEvent, 'bucket: no stale retry line').toBeNull()
      expect.soft(bucket.cancelStage, 'bucket: no stale cancel stage').toBeNull()
      // Shown state (foreground projection the composer and ChatScreen read).
      expect.soft(useSessionStore.getState().activeSessionId, 'the returned chat is foreground').toBe(A)
      expect.soft(shown.isStreaming, 'shown: no Stop button / composer lock').toBe(false)
      expect.soft(shown.providerRetryEvent, 'shown: no stale retry line').toBeNull()
      expect.soft(shown.cancelStage, 'shown: no stale cancel stage').toBeNull()
      // Saved result stands there once; no cached placeholder or empty row.
      expect.soft(replyRows(A), 'bucket: exactly the one saved outcome').toEqual(expected)
      const shownRows = shown.messages
        .filter((m) => m.role === 'assistant' && m.historyBoundary !== 'turn_canceled')
        .map((m) => ({ status: m.status, content: m.content ?? '', streaming: m.isStreaming === true }))
      expect.soft(shownRows, 'shown: exactly the one saved outcome').toEqual(expected)
    },
  )

  // RULE 2: Back in a chat STILL waiting to retry: current retry with its cause
  // and attempt number stands there, busy.
  it('rule 2 (retrying): the current retry, its cause and attempt stand and the chat stays busy', () => {
    openHistory(A, 100)
    const asked = askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
    currentWire().deliver(
      turnStarted(A, TURN_A),
      { ...retryFrame(A, TURN_A.turn_id, 2), seq: 103 },
    )
    expect(bucketOf(A).providerRetryEvent?.attempt, 'instrument: an older retry was live before leaving').toBe(2)

    openHistory(B, 200)
    vi.setSystemTime('2026-10-21T10:01:40Z')

    // The turn is still waiting: session_state names it active, and the
    // projection carries the current retry (attempt 6, cause network).
    // Projection frames replay the hub's stored provider_retry as-is; it is
    // not a new live sequence step, so it carries no seq (a seq here would be
    // compared with the pre-leave cursor 103 and read as a gap).
    const currentRetry: ProviderRetryFrame = {
      ...retryFrame(A, TURN_A.turn_id, 6),
      sent_at: '2026-10-21T10:01:35Z', retry_at: '2026-10-21T10:01:55Z',
    }
    openHistory(A, 108, {
      sources: [asked], historical: [replay(asked, A)], live: [currentRetry], active: true, rows: 1,
    })

    const bucket = bucketOf(A)
    const shown = useChatStore.getState()
    expect.soft(bucket.activeTurnId).toBe(TURN_A.turn_id)
    expect.soft(bucket.isStreaming, 'bucket: still busy').toBe(true)
    expect.soft(bucket.providerRetryEvent).toMatchObject({
      turnId: TURN_A.turn_id, attempt: 6, maxAttempts: 6, errorCode: 'network',
      text: RETRY_CAUSE, retryAt: '2026-10-21T10:01:55Z',
    })
    expect.soft(bucket.providerRetryEvent?.attempt, 'bucket: current attempt, not the stale 2').toBe(6)
    expect.soft(shown.isStreaming, 'shown: still busy').toBe(true)
    expect.soft(shown.providerRetryEvent).toMatchObject({
      turnId: TURN_A.turn_id, attempt: 6, maxAttempts: 6, errorCode: 'network',
      text: RETRY_CAUSE, retryAt: '2026-10-21T10:01:55Z',
    })
    expect.soft(shown.providerRetryEvent?.attempt, 'shown: current attempt, not the stale 2').toBe(6)
    expect.soft(
      Boolean(shown.isStreaming && shown.providerRetryEvent),
      'shown: the retry line renders while busy',
    ).toBe(true)
  })

  // RULE 3: Back in a chat still working without a retry: busy, no retry line.
  it('rule 3 (running): the chat stays busy with no retry line', () => {
    openHistory(A, 100)
    const asked = askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
    currentWire().deliver(turnStarted(A, TURN_A))
    expect(bucketOf(A)).toMatchObject({ isStreaming: true, activeTurnId: TURN_A.turn_id })
    expect(bucketOf(A).providerRetryEvent).toBeNull()

    openHistory(B, 200)
    vi.setSystemTime('2026-10-21T10:01:40Z')

    openHistory(A, 108, {
      sources: [asked], historical: [replay(asked, A)], live: [], active: true, rows: 1,
    })

    const bucket = bucketOf(A)
    const shown = useChatStore.getState()
    expect.soft(bucket.activeTurnId).toBe(TURN_A.turn_id)
    expect.soft(bucket.isStreaming, 'bucket: still busy').toBe(true)
    expect.soft(bucket.providerRetryEvent, 'bucket: no retry line').toBeNull()
    expect.soft(shown.isStreaming, 'shown: still busy').toBe(true)
    expect.soft(shown.providerRetryEvent, 'shown: no retry line').toBeNull()
  })

  // RULE 4: An answer partly shown before leaving is not lost and not doubled.
  it('rule 4 (partial answer): the saved reply replaces the partial row once, never doubled', () => {
    openHistory(A, 100)
    const asked = askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
    currentWire().deliver(
      turnStarted(A, TURN_A),
      { type: 'token', session_id: A, seq: 103, turn_id: TURN_A.turn_id, agent_id: 'mia', message_id: 'reply-a', content: PARTIAL },
    )
    expect(
      getMessages(bucketOf(A)).filter((m) => m.role === 'assistant').map((m) => m.content),
      'instrument: the partial answer was shown before leaving',
    ).toEqual([PARTIAL])

    openHistory(B, 200)
    vi.setSystemTime('2026-10-21T10:01:40Z')

    // The turn finished while away: the saved assistant row carries the whole
    // answer under the same message id the live partial had adopted.
    const saved = entry(2, { id: 'reply-a', role: 'assistant', content: FULL, turn_id: TURN_A.turn_id })
    openHistory(A, 108, {
      sources: [asked, saved], historical: [replay(asked, A), replay(saved, A)], live: [], rows: 2,
    })

    const expected: RenderedRow[] = [{ status: 'done', content: FULL, streaming: false }]
    expect.soft(replyRows(A), 'bucket: the full saved answer exactly once').toEqual(expected)
    expect.soft(
      getMessages(bucketOf(A)).filter((m) => m.role === 'assistant').length,
      'bucket: one assistant reply row, not the partial plus a saved copy',
    ).toBe(1)
    const shownRows = useChatStore.getState().messages
      .filter((m) => m.role === 'assistant' && m.historyBoundary !== 'turn_canceled')
      .map((m) => ({ status: m.status, content: m.content ?? '', streaming: m.isStreaming === true }))
    expect.soft(shownRows, 'shown: the full saved answer exactly once').toEqual(expected)
  })

  // RULE 5: Another chat is never changed by this: its own retry line and busy
  // sign stay.
  it('rule 5 (other chat): B keeps its own retry, cause and busy sign when A is repaired', () => {
    openHistory(A, 100)
    const askedA = askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
    currentWire().deliver(
      turnStarted(A, TURN_A),
      { ...retryFrame(A, TURN_A.turn_id, 2), seq: 103 },
    )

    openHistory(B, 200)
    askLive(B, { id: 'asked-b', text: QUESTION_B, rank: 1, seq: 201 })
    currentWire().deliver(
      turnStarted(B, TURN_B),
      {
        ...retryFrame(B, TURN_B.turn_id, 3, {
          error_code: 'rate_limited', text: RETRY_CAUSE_B, retry_at: '2026-10-21T10:00:30Z',
        }),
        seq: 203,
      },
    )
    expect(bucketOf(B)).toMatchObject({
      activeTurnId: TURN_B.turn_id, isStreaming: true,
    })
    expect(bucketOf(B).providerRetryEvent).toMatchObject({
      turnId: TURN_B.turn_id, attempt: 3, errorCode: 'rate_limited', text: RETRY_CAUSE_B,
    })
    const bBefore = activityOf(B)
    const busyBefore = busySignOf(B)
    const finishedUserRows = bBefore.messages.filter((m) => m.role === 'user' && m.content === QUESTION_B)
    expect.soft(finishedUserRows, 'instrument: B has its finished user row before leaving').toHaveLength(1)
    const finishedUserId = finishedUserRows[0]?.id
    expect.soft(finishedUserId, 'instrument: the finished user row has an id').toBeTypeOf('string')
    // Leaving B releases only that finished user row and its order entry
    // (src/store/chat/history.ts::releaseSessionHistory through
    // history-state.ts::retainedPending); every other row and its order stays.
    const expectedRetained = {
      ...bBefore,
      messageOrder: bBefore.messageOrder.filter((id) => id !== finishedUserId),
      messages: bBefore.messages.filter((m) => m.id !== finishedUserId),
    }
    expect.soft(
      expectedRetained.messages.some((m) => m.role === 'assistant'),
      'instrument: B still has its streaming assistant row after the finished row is left out',
    ).toBe(true)

    // Return to A, whose turn ended while away (a saved answer stands there).
    vi.setSystemTime('2026-10-21T10:01:40Z')
    const savedA = entry(2, { id: 'reply-a', role: 'assistant', content: ANSWER, turn_id: TURN_A.turn_id })
    let bAfterSwitch: ReturnType<typeof activityOf> | undefined
    openHistory(A, 108, {
      sources: [askedA, savedA], historical: [replay(askedA, A), replay(savedA, A)], live: [], rows: 2,
      afterAttach: () => { bAfterSwitch = activityOf(B) },
    })
    expect.soft(bAfterSwitch, 'instrument: B state captured after the chat change and before A frames').toBeDefined()
    // After the chat change, only the finished user row is gone: all other
    // rows and their order equal the pre-leave state minus that one row.
    expect.soft(bAfterSwitch, 'B after the chat change (only the finished user row left)').toEqual(expectedRetained)

    // B's own chat state is untouched by the repair of A: every retained row
    // and its order, the retry line and the busy sign equal the after-switch
    // baseline taken before A's frames arrive.
    expect.soft(activityOf(B), 'B unchanged by A replay (all retained rows and order, retry line and busy sign)').toEqual(bAfterSwitch)
    expect.soft(busySignOf(B), 'bucket B busy sign and retry line unchanged').toEqual(busyBefore)
    expect.soft(bucketOf(B).activeTurnId).toBe(TURN_B.turn_id)
    expect.soft(bucketOf(B).isStreaming, 'bucket B: still busy').toBe(true)
    expect.soft(bucketOf(B).providerRetryEvent).toMatchObject({
      turnId: TURN_B.turn_id, attempt: 3, errorCode: 'rate_limited', text: RETRY_CAUSE_B,
    })

    // Shown state when the person switches back to B: busy plus its own retry.
    useSessionStore.getState().setActiveSession(B, 'jim')
    const shown = useChatStore.getState()
    expect.soft(useSessionStore.getState().activeSessionId).toBe(B)
    expect.soft(shown.isStreaming, 'shown B: busy sign stays').toBe(true)
    expect.soft(shown.providerRetryEvent).toMatchObject({
      turnId: TURN_B.turn_id, attempt: 3, errorCode: 'rate_limited', text: RETRY_CAUSE_B,
    })
    expect.soft(
      Boolean(shown.isStreaming && shown.providerRetryEvent),
      'shown B: its own retry line renders',
    ).toBe(true)
    expect.soft(
      shown.messages.filter((m) => m.role === 'assistant').map((m) => ({ content: m.content ?? '', streaming: m.isStreaming === true })),
      'shown B: same rows as B bucket',
    ).toEqual(
      getMessages(bucketOf(B)).filter((m) => m.role === 'assistant').map((m) => ({ content: m.content ?? '', streaming: m.isStreaming === true })),
    )
  })

  // RULE 6: A state message without a chat address changes nothing (older
  // servers). The live chat here has busy + a retry but no announced turn.
  it('rule 6 (unaddressed session_state): an older server frame without session_id changes nothing', () => {
    openHistory(A, 100)
    askLive(A, { id: 'asked-a', text: QUESTION, rank: 1, seq: 101 })
    currentWire().deliver({ ...retryFrame(A, TURN_A.turn_id, 2), seq: 103 })

    expect(bucketOf(A), 'instrument: there is busy/retry state for the frame to disturb').toMatchObject({
      activeTurnId: null, isStreaming: true,
    })
    expect(bucketOf(A).providerRetryEvent?.attempt, 'instrument: a retry is live').toBe(2)
    const before = activityOf(A)
    const beforeForeground = {
      isStreaming: useChatStore.getState().isStreaming,
      providerRetryEvent: useChatStore.getState().providerRetryEvent,
      cancelStage: useChatStore.getState().cancelStage,
      messages: useChatStore.getState().messages.map((m) => ({
        id: m.id, role: m.role, status: m.status, content: m.content ?? '', isStreaming: m.isStreaming === true,
      })),
    }
    const beforeServerState = bucketOf(A).history.serverState

    // Connection-open style session_state: no session_id, no active_turn.
    // Valid against the generated schema (session_id is optional there).
    const legacy: SessionStateFrame = {
      type: 'session_state', user_id: 'legacy-reader', pending_approvals: [],
      emitted_at: STAMP, history_state: { status: 'available' },
    }
    currentWire().deliver(legacy)

    expect.soft(activityOf(A), 'bucket A unchanged').toEqual(before)
    expect.soft(useChatStore.getState().isStreaming, 'shown: busy flag unchanged').toBe(beforeForeground.isStreaming)
    expect.soft(useChatStore.getState().providerRetryEvent, 'shown: retry unchanged').toEqual(beforeForeground.providerRetryEvent)
    expect.soft(useChatStore.getState().cancelStage, 'shown: cancel stage unchanged').toBe(beforeForeground.cancelStage)
    expect.soft(
      useChatStore.getState().messages.map((m) => ({
        id: m.id, role: m.role, status: m.status, content: m.content ?? '', isStreaming: m.isStreaming === true,
      })),
      'shown: rows unchanged',
    ).toEqual(beforeForeground.messages)
    expect.soft(bucketOf(A).history.serverState, 'history server state unchanged').toEqual(beforeServerState)
  })
})
