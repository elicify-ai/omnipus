import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientFrameTypes, parseFrameSafe, type ServerFrame, type WsConnection, type WsFrame } from '@/lib/ws'
import { useChatStore, getMessages } from '@/store/chat'
import { __resetFinishedTurnIdsForTests } from '@/store/chat/frames'
import { isTurnFinished } from '@/store/chat/routing'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { useWorkspacesStore } from '@/store/workspacesStore'
import inputs from './stop-notice-frames.json'

// DELETIONS (2026-12-01, RED phase for landing 1) — recorded for CHECK.
//
// This file previously drove 12 cases against the captured Stop-producer
// outputs (`stop-notice-frames.json`, flat `notification` frames with
// `notification_type: 'stop_notice'`). The frozen spec removes that surface:
//
// - notifications spec §6 "Removed and reserved", first bullet (D68):
//   "`stop_notice` is removed from the centre: its three outcomes become a
//   Warning system line in the chat where Stop was pressed (§11.2)."
// - §7.1 line 599 / §7.2: the flat `notification` frame is replaced by the
//   four strict frame types; the `NotificationKind` enum no longer contains
//   `stop_notice` (pinned positively by src/lib/notifications-centre.contract.test.ts
//   "rejects the removed stop_notice kind", DS-FRAME §20).
// - §1.6 line 151: the replacement surface — §11 in-chat system lines — is
//   OUT of landing 1 ("§11–§14" in the Out column), so the D68 successor
//   behaviour has no browser-side test in this landing.
//
// Deleted because their requirement is gone (10 cases): the five scenario
// cases (`approved`, `partial_and_failure`, `settlement_failure`,
// `latch_expired`, `latch_no_session`) × two active-session states, which
// asserted `stop_notice` entries in the notifications store
// (`notices.order.map(...type).toStrictEqual(Array(count).fill('stop_notice'))`).
// Deleted for lack of browser-side content (1 case): "keeps no-op/
// empty-recipient outcomes silent" — its inputs are literally empty arrays
// (`inputs.cases.approved_zero === []`, `inputs.cases.no_recipient === []`),
// and the underlying requirement (a user-stopped run produces nothing) is
// §8.1's own-actions rule (D31), tested on the producer side (Mac plan T-37).
//
// KEPT (1 case): the "instrument control" below — its input frames are genuine
// `error` frames (real turn failure), it asserts only chat-reducer behaviour
// (a real error closes its own reply), and it stays green: the requirement it
// pins (turn-failure handling) is not touched by D68.

const OWNER = inputs.owner_session_id
const PARTIAL = 'A newer reply is still running.'
const socket = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useChatStore.getState().clearStreamingState()
    __resetFinishedTurnIdsForTests()
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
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

// parseFrameSafe runs the generated WsFrame schema and still returns the broad
// wire union. A predicate on the extracted `.type` string does not narrow that
// union, so the predicate below names the exclusion itself. Returning the
// result as ServerFrame is then checked: a non-server member that is not in
// the generated client list fails compilation instead of being cast away.
// The runtime list is the same ClientFrameTypes set src/lib/ws.ts::_parseServerFrame uses.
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
  expect(frame, 'actual producer input must pass the same generated schema the SPA uses').not.toBeNull()
  if (!frame) throw new Error('producer input failed runtime schema validation')
  act(() => useChatStore.getState().handleFrame(requireServerFrame(frame)))
}

function beginReply(sid: string, turn: string) {
  act(() => useSessionStore.getState().setActiveSession(sid, 'mia'))
  deliver({
    type: 'session_state', session_id: sid, user_id: 'stop-helper-owner',
    emitted_at: '2026-10-22T08:00:00Z', pending_approvals: [],
    active_turn: { turn_id: turn, agent_id: 'mia', started_at: '2026-10-22T08:00:00Z' },
  })
  deliver({ type: 'token', session_id: sid, agent_id: 'mia', turn_id: turn, content: PARTIAL })
  const bucket = useChatStore.getState().sessionsById[sid]
  expect(bucket.isStreaming).toBe(true)
  expect(bucket.activeTurnId).toBe(turn)
}

describe('genuine turn failures still close their own reply (control kept from the former stop-notice suite)', () => {
  it('instrument control: a genuine turn error still closes its own reply', () => {
    beginReply(OWNER, 'genuine-error-turn')
    for (const raw of inputs.cases.real_turn_error_control) deliver(raw)
    const b = useChatStore.getState().sessionsById[OWNER]
    expect(b.isStreaming).toBe(false)
    expect(b.activeTurnId).toBeNull()
    expect(
      getMessages(b)
        .filter((message) => message.role === 'assistant')
        .map(({ content, status }) => ({ content, status })),
    ).toStrictEqual([{ content: 'A real turn failed.', status: 'error' }])
    expect(isTurnFinished(OWNER, 'genuine-error-turn')).toBe(true)
  })
})
