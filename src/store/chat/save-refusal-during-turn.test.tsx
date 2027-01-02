// T6 — a refused message sent while another turn really runs changes nothing
// about that running turn.
//
// Expected values come from ADR-070 (§2.1, §2.4:
// docs/internal/architecture/ADR-070-mid-turn-steering-message-ordering.md):
// sending a second message while a turn runs closes the open answer bubble on
// purpose, in the same store update that appends the user's message
// (isStreaming false, closedBySteer true, status stays 'done'). The lost
// isStreaming therefore comes from the send, not from the refusal. So the
// "before" picture is taken AFTER the second message was sent and BEFORE the
// refusal frames arrive, and the state after the refusal must equal it.
//
// The ADR says the next token opens a fresh bubble after the steer, but it
// does not say which bubble receives a next token that carries the same
// message_id as the closed one. So the continuation check only asks that the
// full answer text is visible and one answer streams.
//
// Real chat store; only the wire is scripted at the process edge.
import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LLMError, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { WsConnection } from '@/lib/ws'
import { getMessages, useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { queryClient } from '@/lib/queryClient'
import { STAMP } from '../../../tests/chat-history-paging/fixtures'

const SID = 'save-refusal-running-turn-chat'
const REFUSAL =
  "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
const sender = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    queryClient.clear()
  })
  sender.send.mockReset().mockReturnValue(true)
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useSessionStore.getState().setActiveSession(SID, 'mia')
  })
}

beforeEach(() => { reset() })
afterEach(() => { reset() })

function receive(...frames: ServerFrame[]) {
  act(() => {
    for (const frame of frames) useChatStore.getState().handleFrame(frame)
  })
}

const bucket = () => useChatStore.getState().sessionsById[SID]!

// What the running answer bubble shows and carries right at that moment.
function answerShape(id: string) {
  const row = getMessages(bucket()).find((m) => m.id === id)
  expect(row, 'the running answer bubble is still there').toBeDefined()
  return {
    id: row!.id,
    role: row!.role,
    content: row!.content,
    isStreaming: row!.isStreaming,
    status: row!.status,
    closedBySteer: row!.closedBySteer,
    pendingTextBoundary: row!.pendingTextBoundary,
    refusalNotice: row!.refusalNotice,
  }
}

describe('a refused message while another turn runs', () => {
  it('leaves the running turn, its answer and its Stop control alone', () => {
    // A real running turn with streamed text.
    act(() => { useChatStore.getState().sendMessage('start the running turn', { clientMessageId: 'cid-running-turn' }) })
    receive(
      {
        type: 'session_state', session_id: SID, user_id: 'reader', history_state: { status: 'available' },
        pending_approvals: [], emitted_at: STAMP,
        active_turn: { turn_id: 'turn-live', agent_id: 'mia', started_at: STAMP },
      },
      { type: 'token', session_id: SID, turn_id: 'turn-live', message_id: 'message-live', content: 'working' },
    )
    const streamingBefore = getMessages(bucket()).find((m) => m.role === 'assistant' && m.isStreaming)
    expect(streamingBefore, 'fixture: a real streaming answer is open').toBeDefined()
    expect(bucket().isStreaming, 'fixture: the Stop control is up').toBe(true)
    expect(bucket().activeTurnId, 'fixture: the running turn is announced').toBe('turn-live')

    // The person sends another message while the turn runs. The send reaches
    // the gateway; storage refuses it later, via the frames below.
    act(() => { useChatStore.getState().sendMessage('steer while running', { clientMessageId: 'cid-refused-steer' }) })
    const steer = sender.send.mock.calls.at(-1)?.[0]
    expect(steer, 'fixture: the steering message reached the wire').toMatchObject({
      type: 'message', session_id: SID, client_message_id: 'cid-refused-steer', content: 'steer while running',
    })

    // "Before" picture, after the send and before any refusal frame.
    // ADR-070 §2.1/§2.4: the send deliberately closes the open answer bubble
    // (isStreaming false, closedBySteer true, status stays 'done') while the
    // turn itself keeps running (the chat's Stop control stays up).
    const answerId = streamingBefore!.id
    const beforeRefusal = answerShape(answerId)
    expect(beforeRefusal.content, 'fixture: the closed answer keeps the text written so far').toBe('working')
    expect(beforeRefusal.isStreaming, 'fixture: the send closes the open answer bubble (ADR-070 §2.1)').toBe(false)
    expect(beforeRefusal.status, 'fixture: the closed answer stays done, not an error (ADR-070 §2.4)').toBe('done')
    expect(beforeRefusal.closedBySteer, 'fixture: the closed answer is marked closed by the steer (ADR-070 §2.4)').toBe(true)
    expect(bucket().isStreaming, 'fixture: the Stop control is still up after the steer was sent').toBe(true)
    expect(bucket().activeTurnId, 'fixture: the running turn is still announced after the steer was sent').toBe('turn-live')

    // Now the refusal of that second message arrives.
    const llm: LLMError = {
      code: 'transcript_save_failed', message: REFUSAL, retryable: false, message_assembled: true,
    }
    receive(
      { type: 'error', session_id: SID, client_message_id: 'cid-refused-steer', message: REFUSAL, payload: { llm_error: llm } },
      { type: 'message_status', session_id: SID, client_message_id: 'cid-refused-steer', state: 'failed' },
    )

    // The refusal changes nothing about the running turn: same active turn,
    // Stop control still up, the running answer's bubble with the same text
    // and the same flags as right before the refusal, no error state on it.
    expect(bucket().activeTurnId, 'the running turn is still the announced turn').toBe('turn-live')
    expect(bucket().isStreaming, 'the running turn keeps its Stop control').toBe(true)
    const afterRefusal = answerShape(answerId)
    expect(afterRefusal, 'the refusal changes nothing about the running answer bubble').toEqual(beforeRefusal)
    expect(afterRefusal.status, 'the running answer was not turned into an error').not.toBe('error')

    // The refused message itself is marked failed and its sentence is shown once.
    const refusedUser = getMessages(bucket()).find((m) => m.id === 'cid-refused-steer')
    expect(refusedUser?.deliveryStatus, 'the refused message is marked failed').toBe('failed')
    expect(getMessages(bucket()).filter((m) => m.content === REFUSAL), 'the refusal sentence is shown once').toHaveLength(1)

    // The turn keeps running: the next token continues the answer. ADR-070
    // does not say which bubble receives a next token with the same
    // message_id, so only the full visible text and one streaming answer are
    // checked here.
    receive({ type: 'token', session_id: SID, turn_id: 'turn-live', message_id: 'message-live', content: ' and more' })
    const answerRows = getMessages(bucket()).filter((m) => m.role === 'assistant' && !m.refusalNotice)
    const visibleText = answerRows.map((m) => m.content ?? '').join('')
    expect(visibleText, 'the full running answer text is visible after the next token').toBe('working and more')
    expect(
      answerRows.filter((m) => m.isStreaming === true),
      'exactly one answer streams again after the next token',
    ).toHaveLength(1)
    expect(bucket().isStreaming, 'the chat still shows Stop while the answer streams').toBe(true)
  })
})
