// #1836 — a late duplicate receipt from a confirmed chat A must not orphan a
// new chat B's still-pending first send. The issue's own store-level sequence:
//
//   1. Chat A's first message is confirmed, with follow-ups queued in A.
//   2. A new chat B's first message is sent (still unconfirmed → __pending).
//   3. Follow-ups typed in B record B's first send as their owner.
//   4. A late duplicate "saved" receipt for A arrives while B is pending. A's
//      first-send row is no longer recognised (the tab left A, so its history
//      rows are released), so the receipt follows the legacy
//      foreign-acknowledgement tail — and if A's bucket still exists, that
//      tail removes B's __pending bucket.
//   5. B's own acknowledgement then never reaches confirmFirstSend, and B's
//      owned follow-ups are never bound: they stay queued and are sent
//      nowhere.
//
// Oracle: the issue text only. Expected end state — B's pending first send
// survives step 4, and once B is confirmed its owned follow-ups are bound to
// B and delivered (as they were on the pre-regression base). No expected
// value was read from the reducers. Real: the whole chat store through its
// barrel (so the session-switch history release of src/store/chat.ts runs),
// real sendMessage/handleFrame; replaced edge: the socket sender only
// (uf1_first-send-correlation precedent).
//
// Arrange mechanics mirror chat.first-message-foreign-ids.test.ts (the
// #1090 pack): enterNewChat BEFORE A's first send (a first send exists only
// under a new-chat origin), the store's setConnection/setConnected actions,
// fake timers with a fixed NOW for queue timestamps, and the fuller
// sendMessage options object. Those are mechanisms, not expectations — the
// assertions below stay issue-derived.
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { getPendingFirstSend } from '@/store/chat/first-send'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { enterNewChat } from '@/store/session/newChatKey'
import { queryClient } from '@/lib/queryClient'

const WORKSPACE = 'ta-1836-workspace'
const A_CID = 'ta-1836-client-a'
const B_CID = 'ta-1836-client-b'
const A_SID = 'ta-1836-chat-a'
const B_SID = 'ta-1836-chat-b'
const A_TEXT = 'First message of chat A.'
const B_TEXT = 'First message of chat B.'
const A_FOLLOWUP = 'Follow-up queued in confirmed chat A.'
const B_FOLLOWUP = 'Follow-up typed while chat B was unconfirmed.'
const NOW = '2026-12-03T12:00:00.000Z'

function resetStores() {
  act(() => {
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(),
      activeSessionId: null,
      activeAgentId: 'mia',
      attachedSessionType: null,
      attachedTaskTitle: null,
      sessionByWorkspace: {},
    }, true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    localStorage.clear()
    sessionStorage.clear()
  })
  queryClient.clear()
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
  resetStores()
})

afterEach(() => {
  resetStores()
  vi.clearAllTimers()
  vi.useRealTimers()
})

/** Owned follow-up items (typed under an unconfirmed first send) across both queue lists. */
function ownedItems(clientId: string) {
  const state = useChatStore.getState()
  return [...state.pendingDrainQueue, ...state.outboundQueue].filter(
    (item): item is Extract<typeof item, { firstSendOwner?: string }> =>
      typeof item !== 'string' && item.firstSendOwner === clientId,
  )
}

describe('#1836: a late duplicate receipt for chat A must not orphan pending chat B', () => {
  it("keeps B's pending first send and delivers B's follow-ups once B is confirmed", () => {
    const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
    // Chat A exists under its own new-chat origin (a first send requires it).
    let aKey = ''
    act(() => {
      useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
      useConnectionStore.getState().setConnected(true)
      useWorkspacesStore.setState({ activeWorkspaceId: WORKSPACE })
      useChatStore.setState({ pendingAutoApproveChoice: false })
      aKey = enterNewChat(WORKSPACE, 'mia')
    })
    expect(aKey, 'fixture: chat A opened under a new-chat key').toBeTruthy()

    // Step 1: A's first send, then its correlated confirmation — the save
    // receipt is a message_status 'received' (session_started alone only
    // moves the pending send to checking_chat; the #1090 pack is the
    // mechanism precedent).
    act(() => {
      useChatStore.getState().sendMessage(A_TEXT, { clientMessageId: A_CID })
      useChatStore.getState().sendMessage(A_FOLLOWUP)
      useChatStore.getState().handleFrame({ type: 'session_started', session_id: A_SID, client_message_id: A_CID, agent_id: 'mia' })
      useChatStore.getState().handleFrame({ type: 'message_status', session_id: A_SID, client_message_id: A_CID, state: 'received' })
    })
    const aRow = useChatStore.getState().messagesById[A_CID]
    expect(aRow?.deliveryStatus, 'fixture: chat A is confirmed saved').toBe('received')
    expect(useChatStore.getState().pendingFirstSend, 'fixture: A no longer pending').toBeNull()

    // Step 1 (cont.): the follow-up queued while A awaited its first receipt
    // is now bound to A. Announce A's running answer so it stays held while
    // the user opens B — the issue's "follow-ups queued in A" precondition.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'turn_started',
        session_id: A_SID,
        active_turn: { turn_id: 'ta-1836-turn-a', agent_id: 'mia', started_at: NOW },
      })
    })
    const chatState = useChatStore.getState()
    expect(
      [...chatState.pendingDrainQueue, ...chatState.outboundQueue].some(
        (item) => typeof item !== 'string' && item.targetSessionId === A_SID,
      ),
      'fixture: a follow-up is queued for chat A (held while its turn streams or waiting to send)',
    ).toBe(true)

    // Step 2: new chat B's first message (still unconfirmed). Leaving A for the
    // new chat releases A's saved rows — the real path, through the barrel.
    let bKey = ''
    act(() => {
      bKey = enterNewChat(WORKSPACE, 'mia')
      useChatStore.getState().sendMessage(B_TEXT, { clientMessageId: B_CID })
    })
    expect(bKey, 'fixture: chat B opened through its new-chat key').toBeTruthy()
    expect(useChatStore.getState().pendingFirstSend?.clientMessageId, 'fixture: B is the pending first send').toBe(B_CID)
    expect(
      useChatStore.getState().messagesById[A_CID],
      'fixture: A\'s first-send row is no longer in its released bucket',
    ).toBeUndefined()

    // Step 3: follow-ups typed in B record B's first send as their owner.
    act(() => {
      useChatStore.getState().sendMessage(B_FOLLOWUP)
    })
    expect(ownedItems(B_CID).length, 'fixture: B owns one unbound queued follow-up').toBe(1)

    // Step 4: the late duplicate receipt for A arrives while B is pending.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'session_started', session_id: A_SID, client_message_id: A_CID, agent_id: 'mia' })
    })
    expect(
      getPendingFirstSend(useChatStore.getState()),
      '#1836: the foreign-acknowledgement path must not orphan a still-pending first send',
    ).not.toBeNull()

    // Step 5: B's own confirmation arrives — B's follow-ups must bind to B and
    // be delivered (on the pre-regression base they are).
    act(() => {
      useChatStore.getState().handleFrame({ type: 'session_started', session_id: B_SID, client_message_id: B_CID, agent_id: 'mia' })
    })
    const bound = ownedItems(B_CID)
    expect(
      bound.every((item) => item.targetSessionId === B_SID),
      '#1836: B\'s own confirmation must bind its owned follow-ups to chat B',
    ).toBe(true)

    // FR-016 / scenario 21: B's queued follow-up waits for B's turn to end.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'done', session_id: B_SID })
    })

    expect(
      sender.send.mock.calls.some((call) => (call[0] as { content?: string }).content === B_FOLLOWUP),
      '#1836: B\'s follow-ups must be delivered once B is confirmed, not stay queued forever',
    ).toBe(true)
  })
})
