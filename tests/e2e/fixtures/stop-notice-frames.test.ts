// notifications-spec.md §6/D68, §7.5, §11.2, §13.2; FR-L2-1/3.
// Real parser, reducer, session buckets and centre store; only the socket
// send edge is fake. The Go producer test pairs these browser inputs, while
// the frozen text and case counts below are independent spec oracles.
import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientFrameTypes, parseFrameSafe, type ServerFrame, type WsConnection, type WsFrame } from '@/lib/ws'
import { NotificationList } from '@/lib/api/generated/schemas'
import { useChatStore, getMessages } from '@/store/chat'
import { __resetFinishedTurnIdsForTests } from '@/store/chat/frames'
import { isTurnFinished } from '@/store/chat/routing'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { subscribeNotificationCreated, useNotificationsStore } from '@/store/notifications'
import { useWorkspacesStore } from '@/store/workspacesStore'
import inputs from './stop-notice-frames.json'

const OWNER = inputs.owner_session_id
const OTHER = 'stop-notice-other-live-chat'
const PARTIAL = 'A newer reply is still running.'
const CONTINUATION = ' It continued after the notice.'
// The system-lines store (§7.5). import.meta.glob matches only files that
// exist, so a tree without the module fails the rows by name instead of the
// whole file failing to load.
const systemLines = Object.values(
  import.meta.glob<{
    getSystemLines?: (sessionId: string) => unknown
    useSystemLinesStore?: { setState(state: { bySession: Record<string, never> }): void }
  }>('/src/store/chat/system-lines.ts', { eager: true }),
)[0]
const socket = { send: vi.fn<WsConnection['send']>() }
const STAMP = '2026-10-22T08:00:00Z'
const LATCH = 'I found nothing running to stop before the Stop request ran out of time. If this reply is still working, press Stop again.'
const APPROVED = "Stop couldn't withdraw tool requests you had already approved: 1 of them may already have run. Check their results in this chat."

type StopCase = Exclude<keyof typeof inputs.cases, 'real_turn_error_control'>
const CASES: ReadonlyArray<{ name: StopCase; texts: readonly string[] }> = [
  { name: 'approved', texts: [APPROVED] },
  { name: 'latch_expired', texts: [LATCH] },
  { name: 'partial_and_failure', texts: [
    "I couldn't stop all of this reply's work: some of it could not be reached and may still be running. Press Stop again.",
    "I couldn't complete the Stop request. Press Stop again; if it repeats, please report it to the Omnipus.ai team.",
  ] },
  { name: 'settlement_failure', texts: ["I couldn't finish stopping this reply because its state could not be saved. Press Stop again; if this repeats, check the server's storage."] },
  { name: 'approved_zero', texts: [] },
  // FR-L2-3: with no signed-in user the chat still gets the line.
  { name: 'no_recipient', texts: [APPROVED] },
  { name: 'latch_no_session', texts: [] },
]

function reset() {
  act(() => {
    useChatStore.getState().clearStreamingState()
    __resetFinishedTurnIdsForTests()
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useNotificationsStore.setState({ byId: {}, wire: {}, order: [], unreadCount: 0, floorRevision: 0, floorList: null })
    systemLines?.useSystemLinesStore?.setState({ bySession: {} })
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
  if (!isServerDirection(frame)) throw new Error(`client-direction frame must not reach the reducer: ${frame.type}`)
  return frame
}
function deliver(raw: unknown) {
  const frame = parseFrameSafe(raw)
  expect(frame, '§7.5: actual Stop producer inputs must pass the generated schema').not.toBeNull()
  if (!frame) throw new Error('BLOCKED: system_line carrier not implemented — required by §7.5/FR-L2-3')
  act(() => useChatStore.getState().handleFrame(requireServerFrame(frame)))
}

// Test observation seam, not a second store or wire type. Missing support is
// an explicit failure, never an empty-list fallback or skipped test.
function linesFor(sid: string): Record<string, unknown>[] {
  const getter: unknown = systemLines?.getSystemLines
  if (typeof getter !== 'function') {
    throw new Error('BLOCKED: getSystemLines observation seam not implemented — required to test §7.5/FR-L2-3')
  }
  const result: unknown = getter(sid)
  if (!Array.isArray(result)) throw new Error('getSystemLines must return the session line list')
  return result.map((line: unknown) => {
    if (typeof line !== 'object' || line === null) throw new Error('a system-line entry must be an object')
    return line as Record<string, unknown>
  })
}
function lineContent(line: Record<string, unknown>) {
  return Object.fromEntries(['line_id', 'line_type', 'text', 'min_level', 'created_at'].map((key) => [key, line[key]]))
}
function beginReply(sid: string, turn: string) {
  act(() => useSessionStore.getState().setActiveSession(sid, 'mia'))
  deliver({
    type: 'session_state', session_id: sid, user_id: 'stop-helper-owner', emitted_at: STAMP, pending_approvals: [],
    active_turn: { turn_id: turn, agent_id: 'mia', started_at: STAMP },
  })
  deliver({ type: 'token', session_id: sid, agent_id: 'mia', turn_id: turn, content: PARTIAL })
  const bucket = useChatStore.getState().sessionsById[sid]
  expect(bucket.isStreaming).toBe(true)
  expect(bucket.activeTurnId).toBe(turn)
  expect(getMessages(bucket).map((message) => message.content)).toContain(PARTIAL)
}
function replyState(sid: string) {
  const bucket = useChatStore.getState().sessionsById[sid]
  return structuredClone({
    isStreaming: bucket.isStreaming, activeTurnId: bucket.activeTurnId, activeTurnAgentId: bucket.activeTurnAgentId,
    messages: getMessages(bucket), toolCalls: bucket.toolCalls, toolCallOrder: bucket.toolCallOrder,
    sessionTokens: bucket.sessionTokens, sessionCost: bucket.sessionCost,
  })
}

describe('Stop outcomes are warning lines only in their chat (§6/D68, FR-L2-3)', () => {
  for (const { name, texts } of CASES) {
    for (const active of [OWNER, OTHER]) {
      it(`${name}, active=${active}: exact lines, no centre entry, both live replies intact`, () => {
        const created: unknown[] = []
        const unsubscribe = subscribeNotificationCreated((event) => created.push(event))
        try {
          const ownerTurn = `${name}-replacement-owner-turn`
          const otherTurn = `${name}-unrelated-current-turn`
          beginReply(OWNER, ownerTurn)
          if (name === 'partial_and_failure') act(() => useChatStore.getState().cancelStream(OWNER))
          beginReply(OTHER, otherTurn)
          act(() => useSessionStore.getState().setActiveSession(active, 'mia'))
          const beforeOwner = replyState(OWNER)
          const beforeOther = replyState(OTHER)
          const frames = inputs.cases[name]
          expect(frames, 'fixture case count is independently specified').toHaveLength(texts.length)
          for (const raw of frames) deliver(raw)

          expect(replyState(OWNER), 'Stop outcomes do not replace or finish a newer reply').toStrictEqual(beforeOwner)
          expect(replyState(OTHER), 'another chat stays completely intact').toStrictEqual(beforeOther)
          expect(isTurnFinished(OWNER, ownerTurn)).toBe(false)
          expect(isTurnFinished(OTHER, otherTurn)).toBe(false)
          const want = texts.map((text, index) => ({
            line_id: `${name}-${String.fromCharCode(97 + index)}`, line_type: 'warning', text, min_level: 'normal', created_at: STAMP,
          }))
          expect(linesFor(OWNER).map(lineContent), '§13.2: frozen sentences and all semantic fields').toStrictEqual(want)
          expect(linesFor(OTHER)).toStrictEqual([])
          expect(created, 'FR-L2-3: no centre-created event, so no event-driven pop-up').toStrictEqual([])
          expect(useNotificationsStore.getState().order).toStrictEqual([])
          expect(useNotificationsStore.getState().unreadCount).toBe(0)
          expect(useConnectionStore.getState().connectionError).toBeNull()

          deliver({ type: 'token', session_id: OTHER, agent_id: 'mia', turn_id: otherTurn, content: CONTINUATION })
          const messages = getMessages(useChatStore.getState().sessionsById[OTHER])
          expect(messages.filter((message) => message.role === 'assistant')).toHaveLength(1)
          expect(messages.find((message) => message.role === 'assistant')?.content).toBe(PARTIAL + CONTINUATION)
          const reload = NotificationList.parse({ items: [], unread_count: 0, revision: 0 })
          act(() => useNotificationsStore.getState().hydrate(reload))
          expect(useNotificationsStore.getState().order).toStrictEqual([])
          expect(linesFor(OWNER).map(lineContent)).toStrictEqual(want)
          expect(replyState(OWNER)).toStrictEqual(beforeOwner)
          expect(useChatStore.getState().sessionsById[OTHER].isStreaming).toBe(true)
        } finally {
          unsubscribe()
        }
      })
    }
  }

  it('a repeated failed Stop appends a second distinct line without changing the centre badge', () => {
    beginReply(OWNER, 'two-stop-turn')
    deliver(inputs.cases.latch_expired[0])
    const again = {
      ...inputs.cases.latch_expired[0], seq: 2,
      line: { ...inputs.cases.latch_expired[0].line, line_id: 'latch_expired-b' },
    }
    deliver(again)
    expect(linesFor(OWNER).map((line) => [line.line_id, line.text])).toStrictEqual([
      ['latch_expired-a', LATCH], ['latch_expired-b', LATCH],
    ])
    expect(useNotificationsStore.getState().order).toStrictEqual([])
    expect(useNotificationsStore.getState().unreadCount).toBe(0)
    expect(useChatStore.getState().sessionsById[OWNER].isStreaming).toBe(true)
  })
})

describe('genuine turn failures retain their terminal effect', () => {
  it('instrument control: a real turn error closes only its own reply', () => {
    beginReply(OWNER, 'genuine-error-turn')
    for (const raw of inputs.cases.real_turn_error_control) deliver(raw)
    const bucket = useChatStore.getState().sessionsById[OWNER]
    expect(bucket.isStreaming).toBe(false)
    expect(bucket.activeTurnId).toBeNull()
    expect(getMessages(bucket).filter((message) => message.role === 'assistant').map(({ content, status }) => ({ content, status })))
      .toStrictEqual([{ content: 'A real turn failed.', status: 'error' }])
    expect(isTurnFinished(OWNER, 'genuine-error-turn')).toBe(true)
  })
})
