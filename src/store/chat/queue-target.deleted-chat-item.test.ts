// #1832 — a queued message whose chat is deleted stays stuck in the queue
// forever: it is never sent to another chat (correct), but nothing removes it
// or lets the person move or discard it, and it is hidden in every other chat
// while it occupies one of the five queue slots.
//
// Oracle: the issue's failure scenario. The REMEDY is an open decision in
// the issue (drop and tell / keep in a visible discardable list / ask at
// deletion). This test pins only what every listed remedy satisfies and only
// what the issue states as wrong today: after the item's chat is deleted, the
// item must not remain an invisible, unsent, undis­cardable queue slot. It
// may be gone from the queues, or surfaced to the person by the store's own
// visible-row selector; either satisfies the pin. Today neither happens, so
// this is red. Also pinned (the issue marks it correct): the item is never
// sent into another chat.
//
// Real: the whole chat store, the real queue selectors, the real deletion
// record the UI path performs (SearchModal's delete → pruneSessionDescriptor
// + sessions list without the chat). Replaced edge: the socket sender only.
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { selectQueuedRows } from '@/store/chat/queue-target'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { queryClient } from '@/lib/queryClient'
import type { Session } from '@/lib/api'

const WS = 'ta-1832-workspace'
const CHAT_A = 'ta-1832-chat-a'
const CHAT_B = 'ta-1832-chat-b'
const HELLO = 'hello'

function session(id: string): Session {
  return {
    id, type: 'chat', agent_id: 'mia', workspace_id: WS, title: id === CHAT_A ? 'Chat A' : 'Chat B',
    status: 'active', created_at: '2026-12-03T00:00:00Z', updated_at: '2026-12-03T00:00:00Z',
    channel: 'web', partitions: [],
    stats: { tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 0 },
  } as unknown as Session
}

function itemForDeletedChat(): { id: string; queue: 'outboundQueue' | 'pendingDrainQueue' } | null {
  const state = useChatStore.getState()
  for (const queue of ['outboundQueue', 'pendingDrainQueue'] as const) {
    const found = state[queue].find((item) => typeof item !== 'string' && item.targetSessionId === CHAT_A)
    if (found && typeof found !== 'string') return { id: found.id, queue }
  }
  return null
}

beforeEach(() => {
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(),
      activeSessionId: null, activeAgentId: 'mia', sessionByWorkspace: {},
    }, true)
  })
  queryClient.clear()
})

afterEach(() => {
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  })
  queryClient.clear()
})

describe('#1832: a queued message for a deleted chat must not stay an invisible queue slot', () => {
  it('after chat A is deleted, the item is gone from the queues or shown to the person; never sent to chat B', () => {
    const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
    act(() => {
      useConnectionStore.setState({ connection: sender as unknown as WsConnection, isConnected: true })
      useWorkspacesStore.setState({ activeWorkspaceId: WS })
      useSessionStore.getState().setActiveSession(CHAT_A, 'mia', 'core')
    })
    queryClient.setQueryData(['sessions'], [session(CHAT_A), session(CHAT_B)])

    // Offline, write "hello" in chat A (the issue's scenario).
    act(() => {
      useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' })
      useChatStore.getState().sendMessage(HELLO)
    })
    const queued = itemForDeletedChat()
    expect(queued, 'fixture: the offline message is queued for chat A').toBeTruthy()

    // The person opens chat B, then deletes chat A through the real delete
    // path's store effects (SearchModal: prune the descriptor, sessions list
    // without A).
    act(() => {
      useSessionStore.getState().setActiveSession(CHAT_B, 'mia', 'core')
      queryClient.setQueryData(['sessions'], [session(CHAT_B)])
      useSessionStore.getState().pruneSessionDescriptor(CHAT_A)
    })

    // Reconnect and drain: whatever the chosen remedy, the item must not
    // remain an invisible slot, and it must never be sent into chat B.
    act(() => {
      useConnectionStore.setState({ isConnected: true, reconnectPhase: null })
      useChatStore.getState().drainOutboundQueue()
    })

    const after = itemForDeletedChat()
    const surfaced = after
      ? selectQueuedRows(
          useChatStore.getState().pendingDrainQueue,
          useChatStore.getState().outboundQueue,
          new Set<string>(),
          CHAT_B,
        ).some((row) => row.id === after.id)
      : true
    expect(
      after === null || surfaced,
      '#1832: after its chat is deleted the queued item must be removed or made visible/discardable — today it stays hidden forever',
    ).toBe(true)
    expect(
      sender.send.mock.calls.some((call) => (call[0] as { content?: string }).content === HELLO),
      '#1832 (correct per issue): the deleted chat\'s item is never sent into another chat',
    ).toBe(false)
  })
})
