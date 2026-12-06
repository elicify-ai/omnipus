// cancel-idle-behaviours-2043.test.ts — CHECK finding 2 (check-a94d5bd6b,
// WARN): the #2043/HO-14 frontend fix 3cbe802e1 landed with no test, and its
// five untested behaviours each survive the whole chat/stop/cancel vitest set
// as mutants F2, F3, F5, F6, F7. One test per behaviour, driven through the
// real store: real frames in, real Stop action out; the only double is the
// socket (the process edge). Oracles are the handler's own contract
// (cancel-idle-frames.ts header, #1841 + #2043 HO-14), never a run:
//   - a cancel ack the server settled (cancel_idle) no longer owes its
//     terminal frame, so a later line in that chat — a redirect's
//     "Stopped. Your instruction was not run." — must not be discarded as a
//     late token of the stopped answer (F2);
//   - the chat's busy flag is released only when nothing in it still streams
//     (F3), and stays while a message does (F7);
//   - the "Nothing to stop." notice goes stale at the next turn_started (F5)
//     and is replaced by the next Stop the person sends (F6).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from 'react'
import { useChatStore } from './store'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useDraftStore } from './drafts'
import { isTokenAfterStop, settleAllCancelAcks } from './stop-checkpoint'
import { emptyHistoryState } from './history-state'
import type { ChatMessage } from '@/store/chat'

// The socket double records what the real send path hands over; the frames
// are real frames from the test, not canned replies.
const recording: { sent: { type?: string }[] } = { sent: [] }
const connDouble = {
  send: (frame: { type?: string }) => {
    recording.sent.push(frame)
    return true
  },
}

function seedStreamingChat(sid: string, turnId: string, withStreamingBubble: boolean): void {
  act(() => {
    useChatStore.setState((state) => {
      const messagesById: Record<string, ChatMessage> = {}
      const messageOrder: string[] = []
      if (withStreamingBubble) {
        const bubble: ChatMessage = {
          id: 'm1', role: 'assistant', content: 'partial answer', timestamp: '2026-01-01T00:00:00Z',
          status: 'streaming', isStreaming: true, turnId, agentId: 'mia',
        }
        messagesById['m1'] = bubble
        messageOrder.push('m1')
      }
      return {
        sessionsById: {
          ...state.sessionsById,
          [sid]: {
            ...(state.sessionsById[sid] ?? {}),
            messagesById,
            messageOrder,
            isStreaming: true,
            isReplaying: false,
            activeTurnId: turnId,
            history: emptyHistoryState(),
            toolCalls: {},
            toolCallOrder: [],
            textAtToolCallStart: {},
          },
        },
      }
    })
    useSessionStore.setState({ activeSessionId: sid })
  })
}

function nothingStopped(sid: string): boolean | undefined {
  return useDraftStore.getState().nothingStopped[sid]
}

function streaming(sid: string): boolean | undefined {
  return useChatStore.getState().sessionsById[sid]?.isStreaming
}

function feed(frame: unknown): void {
  act(() => {
    useChatStore.getState().handleFrame(frame as never)
  })
}

function sendStop(sid: string): void {
  let delivered = false
  act(() => {
    delivered = useChatStore.getState().cancelStream(sid, undefined, undefined)
  })
  expect(delivered, 'arrange: the Stop was handed to the socket (streaming chat, connection bound)').toBe(true)
  expect(
    recording.sent.some((f) => f.type === 'cancel'),
    'arrange: the real send path produced the cancel frame',
  ).toBe(true)
}

beforeEach(() => {
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  recording.sent.length = 0
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState({
      connection: connDouble as never,
      isConnected: true,
      reconnectPhase: null,
      connectionError: null,
    } as never)
  })
  // The production reset (a socket drop settles every outstanding ack) gives
  // each test a clean post-stop guard state; the SIDs are unique per test.
  settleAllCancelAcks()
})

afterEach(() => {
  vi.mocked(console.warn).mockRestore()
})

describe('#2043 HO-14: the five cancel_idle behaviours the pack lacked (CHECK finding 2)', () => {
  it('F2: cancel_idle settles the stop ack, so the next token of that chat is no longer dropped as a post-stop token', () => {
    const sid = 'chat-cif2'
    seedStreamingChat(sid, 'turn-cif2', true)
    sendStop(sid)
    const lateToken = { type: 'token', session_id: sid, turn_id: 'turn-cif2', message_id: 'm1', content: '-continued' }
    expect(
      isTokenAfterStop(sid, lateToken as never),
      'arrange: the sent Stop owes its ack — pendingCancelAckSids holds the chat and the turn guard is armed',
    ).toBe(true)

    feed({ type: 'cancel_idle', session_id: sid })

    expect(
      isTokenAfterStop(sid, lateToken as never),
      'cancel_idle settles the cancel ack: a later line in this chat (a redirect\'s not-run line) must not be discarded as a late token of the stopped answer',
    ).toBe(false)
  })

  it('F3: cancel_idle releases an idle chat\'s busy flag (nothing in the chat streams)', () => {
    const sid = 'chat-cif3'
    seedStreamingChat(sid, 'turn-cif3', false)
    expect(streaming(sid), 'arrange: the chat shows busy').toBe(true)

    feed({ type: 'cancel_idle', session_id: sid })

    expect(streaming(sid), 'the busy flag has nothing behind it — releaseIdleBusy must clear it (the Stop control leaves "Stopping...")').toBe(false)
  })

  it('F7: cancel_idle keeps the busy flag while a message in the chat still streams', () => {
    const sid = 'chat-cif7'
    seedStreamingChat(sid, 'turn-cif7', true)
    expect(streaming(sid), 'arrange: the chat shows busy with a streaming message').toBe(true)

    feed({ type: 'cancel_idle', session_id: sid })

    expect(streaming(sid), 'the message belongs to a turn that started after the server checked — the flag is backed and stays').toBe(true)
  })

  it('F5: the "Nothing to stop." notice clears when the next turn starts', () => {
    const sid = 'chat-cif5'
    feed({ type: 'cancel_idle', session_id: sid })
    expect(nothingStopped(sid), 'arrange: the idle answer established the notice').toBe(true)

    feed({ type: 'turn_started', session_id: sid, active_turn: { turn_id: 'turn-cif5', agent_id: 'mia' } })

    expect(nothingStopped(sid), 'a turn running now makes "nothing was stopped" stale — the notice must go').toBeUndefined()
  })

  it('F6: the person\'s next Stop clears the "Nothing to stop." notice', () => {
    const sid = 'chat-cif6'
    feed({ type: 'cancel_idle', session_id: sid })
    expect(nothingStopped(sid), 'arrange: the idle answer established the notice').toBe(true)
    seedStreamingChat(sid, 'turn-cif6', false)

    sendStop(sid)

    expect(nothingStopped(sid), 'a new Stop replaces the last "nothing was stopped" answer — the notice must go').toBeUndefined()
  })
})
