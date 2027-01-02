// #1836 (taken over from unsent-check-20270102/unsent-1836.probe.test.ts): a
// late duplicate "saved" receipt for an earlier confirmed chat A arrives while
// a new chat B's first send is still unconfirmed and B has queued follow-ups.
// Expected outcome from the person's point of view: B's first send is not
// orphaned and, once B is confirmed, the follow-ups are sent in chat B (never
// lost, never sent into A).
//
// Oracle: issue #1836 text, steps 1-5. Real: the whole chat store through its
// barrel (so the session-switch release of A's rows runs), real sendMessage
// and handleFrame. Replaced edge: the socket sender only.
// Frames are the generated contract shapes, checked with the repo's
// parseFrameSafe fixture (SessionStartedFrame / DoneFrame).
import { act } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DoneFrame, MessageFrame, ServerFrame, SessionStartedFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import type { QueuedOutboundMessage } from '@/store/chat'
import { getPendingFirstSend } from '@/store/chat/first-send'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { enterNewChat } from '@/store/session/newChatKey'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { expectValidFrame } from '../../../tests/chat-history-paging/fixtures'

const WORKSPACE = 'probe-1836-workspace'
const A_SID = 'probe-1836-chat-a'
const B_SID = 'probe-1836-chat-b'
const A_CID = 'probe-1836-client-a'
const B_CID = 'probe-1836-client-b'
const A_TEXT = 'A first message'
const B_TEXT = 'B first message'
const A_FOLLOWUP = 'A follow-up queued in A'
const B_FOLLOWUP = 'B follow-up typed while B is unconfirmed'

function resetStores() {
  act(() => {
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(), activeSessionId: null, activeAgentId: 'mia', sessionByWorkspace: {},
    }, true)
    useChatStore.setState({
      ...useChatStore.getInitialState(), sessionsById: {}, abandonedFirstSendIds: [], pendingDrainQueue: [], outboundQueue: [],
    }, true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    localStorage.clear()
    sessionStorage.clear()
  })
  queryClient.clear()
}

beforeEach(resetStores)
afterEach(resetStores)

function fakeSender() {
  const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useWorkspacesStore.setState({ activeWorkspaceId: WORKSPACE })
  })
  return sender
}

const sentMessages = (sender: { send: ReturnType<typeof vi.fn> }): MessageFrame[] =>
  sender.send.mock.calls.flatMap(([frame]) => frame.type === 'message' ? [frame as MessageFrame] : [])

const queuedObjects = (): QueuedOutboundMessage[] =>
  [...useChatStore.getState().pendingDrainQueue, ...useChatStore.getState().outboundQueue]
    .filter((item): item is QueuedOutboundMessage => typeof item !== 'string')

function receive(frame: ServerFrame) {
  expectValidFrame(frame)
  act(() => { useChatStore.getState().handleFrame(frame) })
}

const sessionStartedFor = (sessionId: string, clientMessageId: string): SessionStartedFrame => ({
  type: 'session_started', session_id: sessionId, client_message_id: clientMessageId, agent_id: 'mia',
})
const doneFor = (sessionId: string): DoneFrame => ({ type: 'done', session_id: sessionId })

describe('#1836: a late duplicate save receipt for chat A while new chat B is pending', () => {
  it('keeps B pending and delivers B\'s owned follow-up in chat B once B is confirmed', () => {
    const sender = fakeSender()

    // Step 1: chat A's first message, confirmed by the server's session_started.
    let aKey = ''
    act(() => { aKey = enterNewChat(WORKSPACE, 'mia') })
    act(() => { useChatStore.getState().sendMessage(A_TEXT, { clientMessageId: A_CID }) })
    expect(sentMessages(sender).map((frame) => ({ content: frame.content, sid: frame.session_id, origin: frame.origin })))
      .toStrictEqual([{ content: A_TEXT, sid: undefined, origin: { kind: 'new_chat', new_chat_key: aKey } }])
    receive(sessionStartedFor(A_SID, A_CID))
    expect(useChatStore.getState().pendingFirstSend, 'fixture: A confirmed, nothing pending').toBeNull()
    expect(useChatStore.getState().sessionsById[A_SID]?.messagesById[A_CID]?.firstSendStatus, 'fixture: A is saved').toBe('saved')

    // Step 1 (cont.): one follow-up queued in A while the socket is down.
    act(() => { useConnectionStore.getState().setConnected(false) })
    act(() => { useChatStore.getState().sendMessage(A_FOLLOWUP) })
    const aQueued = queuedObjects().find((item) => item.content === A_FOLLOWUP)
    expect(aQueued, 'fixture: A follow-up is in the queue').toBeDefined()
    expect(aQueued?.targetSessionId, 'fixture: A follow-up targets chat A').toBe(A_SID)
    act(() => { useConnectionStore.getState().setConnected(true) })

    // Step 2: new chat B's first message is sent but not acknowledged yet.
    let bKey = ''
    act(() => { bKey = enterNewChat(WORKSPACE, 'mia') })
    act(() => { useChatStore.getState().sendMessage(B_TEXT, { clientMessageId: B_CID }) })
    expect(sentMessages(sender).filter((frame) => frame.content === B_TEXT).map((frame) => ({
      sid: frame.session_id, origin: frame.origin,
    })), 'fixture: B first message is a chat-less new-chat frame').toStrictEqual([
      { sid: undefined, origin: { kind: 'new_chat', new_chat_key: bKey } },
    ])
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId, 'fixture: B is the pending first send').toBe(B_CID)
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[B_CID]?.content,
      'fixture: B\'s optimistic row sits in __pending').toBe(B_TEXT)
    expect(useChatStore.getState().sessionsById[A_SID]?.messagesById[A_CID],
      'fixture: leaving A released A\'s first-send row').toBeUndefined()

    // Step 3: a follow-up typed in B records B's first send as its owner.
    act(() => { useChatStore.getState().sendMessage(B_FOLLOWUP) })
    const bQueued = queuedObjects().find((item) => item.content === B_FOLLOWUP)
    expect(bQueued, 'fixture: B follow-up is queued').toBeDefined()
    expect(bQueued?.firstSendOwner, 'fixture: owned by B\'s first send').toBe(B_CID)
    expect(bQueued?.targetSessionId, 'fixture: no chat id yet').toBeUndefined()
    expect(sentMessages(sender).filter((frame) => frame.content === B_FOLLOWUP),
      'fixture: B follow-up is held, not sent').toStrictEqual([])

    // Step 4 (decisive): a late duplicate saved receipt for A arrives.
    receive(sessionStartedFor(A_SID, A_CID))
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId,
      '#1836 outcome: the duplicate receipt for A must not orphan B\'s pending first send').toBe(B_CID)
    expect(useChatStore.getState().sessionsById['__pending']?.messagesById[B_CID]?.content,
      '#1836 outcome: B\'s pending bucket must survive the duplicate receipt for A').toBe(B_TEXT)
    expect(queuedObjects().find((item) => item.content === B_FOLLOWUP)?.targetSessionId,
      '#1836 outcome: B\'s follow-up must not be bound to A').not.toBe(A_SID)

    // Step 5: B's own confirmation arrives, then B's first answer ends.
    receive(sessionStartedFor(B_SID, B_CID))
    expect(getPendingFirstSend(useChatStore.getState()), 'fixture: B confirmed').toBeNull()
    expect(useChatStore.getState().sessionsById[B_SID]?.messagesById[B_CID]?.firstSendStatus, 'fixture: B saved').toBe('saved')
    expect(useChatStore.getState().sessionsById[B_SID]?.isStreaming, 'fixture: B\'s first answer is running').toBe(true)
    receive(doneFor(B_SID))

    expect(sentMessages(sender).filter((frame) => frame.content === B_FOLLOWUP).map((frame) => ({
      content: frame.content, session_id: frame.session_id,
    })), '#1836 outcome: B\'s follow-up is sent in its own chat B').toStrictEqual([
      { content: B_FOLLOWUP, session_id: B_SID },
    ])
    expect(queuedObjects().map((item) => item.content),
      '#1836 outcome: B\'s follow-up left the queue; only A\'s follow-up stays queued for A').toStrictEqual([A_FOLLOWUP])
  })
})
