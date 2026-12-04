// stop-notice-frames.test.ts — the SPA half of the Stop-outcome carrier move
// (notifications spec D68/FR-030/S-117, §11.2 Stop row, §13.2 frozen Stop
// sentences). RED for landing 2 until the chat store handles `system_line`
// frames: every Stop outcome below arrives as a `SystemLineFrame` (the
// D68 carrier), the chat gains ONE warning line per outcome in the chat where
// Stop was pressed, and the notification centre gains NOTHING.
//
// Input: tests/e2e/fixtures/stop-notice-frames.json. Landing-1 pairing note,
// carried over: the JSON is INPUT paired with the Go producer test
// (pkg/gateway/stop_notice_consumer_test.go's landing-2 rewrite) — the frame
// values here are the §13.2 frozen sentences and the §11.2 row's shape
// (warning, in_progress no, min_level normal, no action), regenerated from
// the spec for RED; the Go capture replaces them byte-for-byte at GREEN
// without changing a single assertion below. `latch_no_session` sends no line
// (CA 14:13Z: no session, no chat to target — one server-side ERROR, nothing
// SPA-visible); `approved_zero`/`no_recipient` stay empty (carried over);
// `real_turn_error_control` is unchanged — a genuine turn error still closes
// its reply (instrument check).
//
// Real: WS schema parser (parseFrameSafe), chat router/reducer, buckets,
// system-line list, notification store. Fake: socket send edge only.
// CI: tests/e2e/fixtures/ runs in the lib-store vitest group.

import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientFrameTypes, parseFrameSafe, type ServerFrame, type WsConnection, type WsFrame } from '@/lib/ws'
import { NotificationList } from '@/lib/api/generated/schemas'
import { useChatStore, getMessages, getSystemLines } from '@/store/chat'
import { __resetFinishedTurnIdsForTests } from '@/store/chat/frames'
import { isTurnFinished } from '@/store/chat/routing'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useNotificationsStore } from '@/store/notifications'
import { useWorkspacesStore } from '@/store/workspacesStore'
import inputs from './stop-notice-frames.json'

const OWNER = inputs.owner_session_id
const OTHER = 'stop-notice-other-live-chat'
const PARTIAL = 'A newer reply is still running.'
const CONTINUATION = ' It continued after the notice.'
const socket = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useChatStore.getState().clearStreamingState()
    __resetFinishedTurnIdsForTests()
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useNotificationsStore.setState({ byId: {}, order: [], unreadCount: 0 })
    useWorkspacesStore.setState({ activeWorkspaceId: 'stop-notice-workspace' })
    localStorage.clear()
    sessionStorage.clear()
    socket.send.mockReset().mockReturnValue(true)
    useConnectionStore.getState().setConnection(socket as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
  })
}

beforeEach(reset)
afterEach(reset)

type ClientFrameType = (typeof ClientFrameTypes)[number]

function isClientDirection(type: string): type is ClientFrameType {
  return (ClientFrameTypes as readonly string[]).includes(type)
}

function isServerDirection(frame: WsFrame): frame is Exclude<WsFrame, { type: ClientFrameType }> {
  return !isClientDirection(frame.type)
}

function requireServerFrame(frame: WsFrame): ServerFrame {
  if (!isServerDirection(frame)) {
    throw new Error(`client-direction frame must not reach the chat reducer: ${frame.type}`)
  }
  return frame
}

function deliver(raw: unknown) {
  const frame = parseFrameSafe(raw)
  expect(frame, 'the system_line carrier must pass the same generated schema the SPA uses').not.toBeNull()
  if (!frame) throw new Error('producer input failed runtime schema validation')
  act(() => useChatStore.getState().handleFrame(requireServerFrame(frame)))
}

function beginReply(sid: string, turn: string) {
  act(() => useSessionStore.getState().setActiveSession(sid, 'mia'))
  deliver({
    type: 'session_state', session_id: sid, user_id: 'stop-helper-owner',
    emitted_at: '2026-12-03T08:00:00Z', pending_approvals: [],
    active_turn: { turn_id: turn, agent_id: 'mia', started_at: '2026-12-03T08:00:00Z' },
  })
  deliver({ type: 'token', session_id: sid, agent_id: 'mia', turn_id: turn, content: PARTIAL })
  const bucket = useChatStore.getState().sessionsById[sid]
  expect(bucket.isStreaming).toBe(true)
  expect(bucket.activeTurnId).toBe(turn)
  expect(getMessages(bucket).map((message) => message.content)).toContain(PARTIAL)
}

function replyState(sid: string) {
  const b = useChatStore.getState().sessionsById[sid]
  return structuredClone({
    isStreaming: b.isStreaming,
    activeTurnId: b.activeTurnId,
    activeTurnAgentId: b.activeTurnAgentId,
    messages: getMessages(b),
    toolCalls: b.toolCalls,
    toolCallOrder: b.toolCallOrder,
    sessionTokens: b.sessionTokens,
    sessionCost: b.sessionCost,
  })
}

const EXPECTED_LINES: Record<string, number> = {
  approved: 1,
  approved_zero: 0,
  latch_expired: 1,
  latch_no_session: 0,
  no_recipient: 0,
  partial_and_failure: 2,
  settlement_failure: 1,
}

describe('Stop outcomes arrive as system lines in their chat, never as centre entries (D68/S-117)', () => {
  for (const [name, lineCount] of Object.entries(EXPECTED_LINES)) {
    for (const active of [OWNER, OTHER]) {
      it(`${name}, active=${active}: the line lands in the owner chat, both live replies stay intact`, () => {
        const ownerTurn = `${name}-replacement-owner-turn`
        const otherTurn = `${name}-unrelated-current-turn`
        beginReply(OWNER, ownerTurn)
        if (name === 'partial_and_failure') {
          // Same cancellation-routing setup as the actual SPA: an outstanding
          // Stop for A, then foreground B. The partial response may acknowledge
          // A; a later failure must never fall through onto B.
          act(() => { useChatStore.getState().cancelStream(OWNER) })
        }
        beginReply(OTHER, otherTurn)
        act(() => useSessionStore.getState().setActiveSession(active, 'mia'))
        const beforeOwner = replyState(OWNER)
        const beforeOther = replyState(OTHER)
        for (const raw of inputs.cases[name as keyof typeof inputs.cases]) deliver(raw)

        // The Stop lines are NOT terminal: an older Stop notice must not
        // replace/finish the newer owner reply, and another chat stays intact.
        expect(replyState(OWNER), 'a Stop outcome line must not replace/finish the newer owner reply').toStrictEqual(beforeOwner)
        expect(replyState(OTHER), 'another chat must remain completely intact').toStrictEqual(beforeOther)
        expect(isTurnFinished(OWNER, ownerTurn)).toBe(false)
        expect(isTurnFinished(OTHER, otherTurn)).toBe(false)

        // S-117: ONE warning line per outcome in the chat where Stop was
        // pressed — never a centre entry, never a pop-up, no badge change.
        const lines = getSystemLines(OWNER)
        expect(lines).toHaveLength(lineCount)
        for (const line of lines) {
          expect(line.line_type).toBe('warning')
          expect(line.min_level).toBe('normal')
          expect(line.text.length).toBeGreaterThan(0)
        }
        expect(getSystemLines(OTHER)).toHaveLength(0)
        const notices = useNotificationsStore.getState()
        expect(notices.order).toStrictEqual([])
        expect(notices.unreadCount).toBe(0)
        expect(useConnectionStore.getState().connectionError).toBeNull()

        // The unrelated live reply can still receive tokens on its original
        // bubble; no hidden markTurnFinished or replacement placeholder.
        deliver({ type: 'token', session_id: OTHER, agent_id: 'mia', turn_id: otherTurn, content: CONTINUATION })
        const otherMessages = getMessages(useChatStore.getState().sessionsById[OTHER])
        expect(otherMessages.filter((message) => message.role === 'assistant')).toHaveLength(1)
        expect(otherMessages.find((message) => message.role === 'assistant')?.content).toBe(PARTIAL + CONTINUATION)

        // S-117: no stop_notice row in GET /notifications — the reload list is
        // empty for every Stop outcome, and hydrating it keeps the centre empty.
        // Fixture-shape pin: this asserts the CAPTURED fixture (spec-derived
        // until the Go capture pairs it at GREEN) carries an empty list; the
        // implementation teeth are the hydrate + order asserts that follow.
        const reload = NotificationList.parse(inputs.lists[name as keyof typeof inputs.lists])
        expect(reload.items).toHaveLength(0)
        act(() => useNotificationsStore.getState().hydrate(reload))
        expect(useNotificationsStore.getState().order).toStrictEqual([])
        expect(getSystemLines(OWNER)).toHaveLength(lineCount)
        expect(replyState(OWNER)).toStrictEqual(beforeOwner)
        expect(useChatStore.getState().sessionsById[OTHER].isStreaming).toBe(true)
      })
    }
  }

  it('every Stop-outcome line text is the frozen §13.2 sentence for its outcome class', () => {
    const want: Record<string, string> = {
      'stop-approved-1': "Stop couldn't withdraw tool requests you had already approved: 1 of them may already have run. Check their results in this chat.",
      'stop-latch-1': 'I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again.',
      'stop-partial-1': "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
      'stop-failed-1': "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team.",
      'stop-settled-1': "I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage.",
    }
    for (const raw of inputs.cases.partial_and_failure) deliver(raw)
    deliver(inputs.cases.approved[0])
    deliver(inputs.cases.latch_expired[0])
    deliver(inputs.cases.settlement_failure[0])
    const lines = getSystemLines(OWNER)
    expect(lines.map((l) => l.line_id).sort()).toStrictEqual(Object.keys(want).sort())
    for (const line of lines) expect(line.text).toBe(want[line.line_id])
  })

  it('a second failed Stop appends a SECOND line — no in-place refresh of the first (CA 12:33Z analogue)', () => {
    beginReply(OWNER, 'two-stop-turn')
    for (const raw of inputs.cases.latch_expired) deliver(raw)
    const again = {
      ...inputs.cases.latch_expired[0],
      seq: 200,
      line: { ...inputs.cases.latch_expired[0].line, line_id: 'stop-latch-2', created_at: '2026-12-03T09:46:00Z' },
    }
    deliver(again)
    const lines = getSystemLines(OWNER)
    expect(lines.map((l) => l.line_id)).toStrictEqual(['stop-latch-1', 'stop-latch-2'])
  })

  it('keeps no-op/empty-recipient outcomes silent', () => {
    beginReply(OWNER, 'no-op-live-turn')
    const before = replyState(OWNER)
    for (const name of ['approved_zero', 'no_recipient', 'latch_no_session'] as const) {
      // Fixture-shape pin (DS-STOP rows): these outcomes capture NO line — the
      // file's keys must stay empty arrays. The behaviour teeth are the
      // silence asserts below.
      expect(inputs.cases[name]).toStrictEqual([])
      for (const raw of inputs.cases[name]) deliver(raw)
    }
    expect(replyState(OWNER)).toStrictEqual(before)
    expect(getSystemLines(OWNER)).toHaveLength(0)
    expect(useNotificationsStore.getState().order).toStrictEqual([])
  })

  it('instrument control: a genuine turn error still closes its own reply', () => {
    beginReply(OWNER, 'genuine-error-turn')
    for (const raw of inputs.cases.real_turn_error_control) deliver(raw)
    const b = useChatStore.getState().sessionsById[OWNER]
    expect(b.isStreaming).toBe(false)
    expect(b.activeTurnId).toBeNull()
    expect(getMessages(b).filter((message) => message.role === 'assistant').map(({ content, status }) => ({ content, status })))
      .toStrictEqual([{ content: 'A real turn failed.', status: 'error' }])
    expect(isTurnFinished(OWNER, 'genuine-error-turn')).toBe(true)
  })
})
