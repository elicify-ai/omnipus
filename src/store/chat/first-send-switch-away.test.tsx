// #1428 step 4, Chief Architect ruling R-C (22 Dec 2026 22:16Z): the
// switch-away test — ONE test. A person sends the first message of a new
// chat, then switches to another chat; 30 s after the send returned, the row
// above the message box (the REAL UnsentNotice, data-testid="unsent-notice")
// says "New chat with <agent>, not saved yet" and carries its send action
// ("Open and send"), while the open chat is unchanged — its messages and a
// running answer stay as they were.
//
// Oracle (never observed output): the ruling and spec draft 3
// (docs/internal/specs/1428-rest-delivery-deadline-spec.md) fix the deadline
// at 30_000 ms from a send that returned true (spec section 2, B1/B2), the
// unsaved wording and the "Open and send" action, and both sides of the edge
// — 29_999 ms and 30_000 ms FROM THE SEND RETURN, fake timers. Before the
// edge the row must NOT say "not saved yet" (ruling); the still-open wording
// ("New chat with <agent> in <workspace>", actions Open/Copy/Discard) is
// derived from the component's pending-first-send row as the ruling directs,
// so the load-bearing pre-deadline oracle is the negative one: never "not
// saved yet", never an "Open and send" control. The "open chat unchanged"
// half is the visible state the ruling names: the same messages and the same
// running answer, before and after the edge — asserted on BOTH surfaces the
// person's open screen depends on: the retained bucket (sessionsById['chat-b'])
// AND the foreground projection the screen actually reads (the store's
// messages / messagesById / isStreaming, which store.ts::withBucket fills from
// the active bucket and ChatScreen.tsx selects). Every expected string is
// written out literally here.
//
// Fixture note (probe evidence, switchaway-probe-run1/run2): the other chat's
// rows are built through the real reducers from background frames while no
// chat is open — an own-echo user_message (a saved message of an existing
// chat) and an unfinished token stream (a running answer). Building that chat
// through its OWN first-send receipt instead would make it the active chat,
// and starting the new chat would then legitimately release its in-memory
// rows (the app's normal leave-and-refetch behaviour) — a fixture artefact
// unrelated to the deadline, avoided here. No release runs anywhere in this
// flow: the session switches from the new-chat view straight to the other
// chat, whose rows are exactly what the person sees at the edge.
//
// Boundary (the same shape as the accepted first-send-delivery-deadline
// suite): real chat/session/connection/workspaces/draft stores, real
// bound-send pipeline (sendMessage → startOrdinaryFirstSend), real frame
// reducers — the other chat and its running answer are built through them,
// not injected. The rendered component is the real UnsentNotice over the
// real queryClient. Replaced edges only: the socket sender (a send-only
// stand-in recording frames and returning true), the clock (vi.useFakeTimers
// — the deadline is a timer, so the clock is the process edge under test)
// and the three list-fetch reads at the network edge
// (fetchAgents/fetchWorkspaces/fetchSessions stand in so the notice renders
// the fixtures' names; the component consumes only id/name there).
import { act, render, screen, within } from '@testing-library/react'
import { createElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClientProvider } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { enterNewChat } from '@/store/session/newChatKey'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { UnsentNotice } from '@/components/chat/composer/UnsentNotice'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'

// The api edge stand-ins (network edge): only the three list reads the
// notice's name lookups make. Untyped mocks are the documented boundary —
// the fixtures below carry exactly the fields the component reads.
const apiMocks = vi.hoisted(() => ({
  fetchSessions: vi.fn(),
  fetchAgents: vi.fn(),
  fetchWorkspaces: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchSessions: apiMocks.fetchSessions,
  fetchAgents: apiMocks.fetchAgents,
  fetchWorkspaces: apiMocks.fetchWorkspaces,
}))

// The deadline VALUE is never imported from the implementation: the edge is
// asserted with the spec's literal numbers below (29_999 / +1), so a wrong
// production value turns this red instead of agreeing with itself.

// The new chat's workspace, a complete generated Workspace (every required
// field), so the still-open title reads "New chat with Nova in My Workspace".
const WORKSPACE = {
  id: 'ws-switch',
  name: 'My Workspace',
  revision: '0'.repeat(64),
  status: 'active' as const,
  pinned: false,
  pin_order: 0,
  task_count: 0,
  created_at: '2026-12-22T00:00:00Z',
  updated_at: '2026-12-22T00:00:00Z',
}

// The other chat and its own saved message (the server's id on its echo).
const OTHER_CHAT = 'chat-b'
const OTHER_CHAT_MESSAGE_ID = 'msg-chat-b-1'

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
  apiMocks.fetchAgents.mockReset()
  apiMocks.fetchWorkspaces.mockReset()
  apiMocks.fetchSessions.mockReset()
  apiMocks.fetchAgents.mockResolvedValue([
    { id: 'mia', name: 'Mia', type: 'core' },
    { id: 'nova', name: 'Nova', type: 'core' },
  ])
  apiMocks.fetchWorkspaces.mockResolvedValue([WORKSPACE])
  apiMocks.fetchSessions.mockResolvedValue([])
  resetStores()
})

afterEach(() => {
  vi.clearAllTimers()
  vi.useRealTimers()
  resetStores()
})

function connect() {
  const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
  act(() => {
    // Send-only stand-in for the socket (the accepted deadline suite's
    // boundary): the test observes delivery through send()'s recorded frames
    // and its boolean return; it does not claim a full WsConnection.
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
  })
  return sender
}

// Server frames go through the store's real entry point, typed as the
// generated ServerFrame union — the literals must satisfy the real shapes.
const frame = (value: ServerFrame) => act(() => { useChatStore.getState().handleFrame(value) })

// Let the notice's name queries settle under fake timers: a mocked fetch
// resolves through microtasks, so deterministic microtask turns replace real
// waiting (the accepted suite's settleUpload shape).
const settleNoticeNames = () => act(async () => {
  await vi.advanceTimersByTimeAsync(0)
  for (let turn = 0; turn < 8; turn += 1) await Promise.resolve()
})

describe('R-C: the first-send deadline is seen from ANOTHER chat, and that chat stays untouched', () => {
  it('after switching to another chat its messages and running answer survive, and the notice turns "not saved yet" with "Open and send" exactly at 30_000 ms after the send returned — never at 29_999 ms', async () => {
    connect()

    // ── Fixture: the OTHER chat, built through the real reducers ──
    // It already holds its own saved message (the server's own-echo of the
    // person's earlier message) and a RUNNING answer: the answer started and
    // never finished — token frames with no done leave it streaming. The
    // frames arrive while no chat is open (a background transcript).
    frame({ type: 'user_message', session_id: OTHER_CHAT, id: OTHER_CHAT_MESSAGE_ID, content: 'hello chat b', timestamp: '2026-12-22T10:00:00.000Z', agent_id: 'mia' })
    frame({ type: 'token', session_id: OTHER_CHAT, content: 'answer ' })
    frame({ type: 'token', session_id: OTHER_CHAT, content: 'so far' })

    const chatB = () => useChatStore.getState().sessionsById[OTHER_CHAT]
    // The chat the person actually SEES: store.ts::withBucket projects the
    // active session's bucket into the store's foreground fields, and
    // ChatScreen.tsx selects exactly those (its `isStreaming` at ~1644 and its
    // `messages` at ~1656). "Open chat unchanged" must hold on this surface
    // too — a corruption of the projection alone is invisible in the bucket.
    const foreground = () => {
      const state = useChatStore.getState()
      return { messages: state.messages, messagesById: state.messagesById, isStreaming: state.isStreaming }
    }
    const otherOrder = chatB()?.messageOrder ?? []
    expect(chatB()?.messagesById[OTHER_CHAT_MESSAGE_ID]?.content, 'fixture: chat B holds its own message').toBe('hello chat b')
    expect(otherOrder, 'fixture: chat B has its message and its answer bubble').toHaveLength(2)
    const assistantBefore = otherOrder
      .map((id) => chatB()?.messagesById[id])
      .find((message) => message?.role === 'assistant')
    expect(assistantBefore?.content, 'fixture: the answer started in chat B').toBe('answer so far')
    expect(chatB()?.isStreaming, 'fixture: the answer is still running (no done frame)').toBe(true)

    // ── The person starts a NEW chat (agent Nova) and sends its first message ──
    // t = 0 is the send's true return: the deadline (if any) is armed here.
    act(() => { useWorkspacesStore.setState({ activeWorkspaceId: 'ws-switch' }) })
    act(() => {
      enterNewChat('ws-switch', 'nova')
      useChatStore.getState().sendMessage('switch away from me')
    })
    const pending = useChatStore.getState().pendingFirstSend
    expect(pending?.status, 'fixture: the new chat\'s first send is in flight').toBe('sending')
    expect(pending?.clientMessageId, 'fixture: a different message than chat B\'s own').not.toBe(OTHER_CHAT_MESSAGE_ID)
    if (!pending?.clientMessageId) throw new Error('fixture: the new first send has no client_message_id')

    // ── The person switches to chat B (the sidebar click) ──
    act(() => { useSessionStore.getState().setActiveSession(OTHER_CHAT, 'mia', 'core') })
    expect(useSessionStore.getState().activeSessionId, 'fixture: another chat is now open').toBe(OTHER_CHAT)
    // Baseline for "unchanged": exactly the state the person sees when the
    // notice starts counting — both rows and the running answer.
    const orderWhenOpened = chatB()?.messageOrder ?? []
    expect(orderWhenOpened, 'fixture: both rows are still there when chat B opens').toStrictEqual(otherOrder)

    // The REAL notice above the open chat's message box.
    render(createElement(QueryClientProvider, { client: queryClient }, createElement(UnsentNotice, { focusComposer: () => {} })))
    await settleNoticeNames()
    const notice = screen.getByTestId('unsent-notice')

    // ── R-C foreground, BEFORE the edge: the open screen shows exactly chat B ──
    // The foreground is the projection of the ACTIVE bucket (store.ts::
    // withBucket): the fixed input of chat B is its own message ('hello chat
    // b', id written in the fixture) followed by its running answer ('answer
    // so far', the two token frames with no done), and the answer is running.
    expect(useSessionStore.getState().activeSessionId,
      'fixture: chat B is the open chat the foreground projection serves').toBe(OTHER_CHAT)
    const foregroundBefore = foreground()
    expect(foregroundBefore.messages.map((message) => message.id),
      'R-C foreground: the open screen shows exactly chat B\'s two rows, in order').toStrictEqual(otherOrder)
    expect(foregroundBefore.messages.map((message) => message.content),
      'R-C foreground: the open screen shows chat B\'s own message then its running answer').toStrictEqual(['hello chat b', 'answer so far'])
    expect(Object.keys(foregroundBefore.messagesById).sort(),
      'R-C foreground: the screen\'s message map holds exactly chat B\'s rows').toStrictEqual([...otherOrder].sort())
    expect(foregroundBefore.messagesById[OTHER_CHAT_MESSAGE_ID]?.content,
      'R-C foreground: the screen\'s message map holds chat B\'s own message intact').toBe('hello chat b')
    expect(foregroundBefore.messagesById[assistantBefore?.id ?? '__fixture-missing__']?.content,
      'R-C foreground: the screen\'s message map holds chat B\'s answer row intact').toBe('answer so far')
    expect(foregroundBefore.isStreaming,
      'R-C foreground: the answer is still running on the open screen').toBe(true)

    // ── 29_999 ms after the send returned: still open, never "not saved yet" ──
    // The literal is the oracle: spec section 2 fixes the deadline at 30_000
    // ms from a send that returned true, so one millisecond before it the
    // attempt MUST still be in flight (the accepted suite's F4 shape).
    act(() => { vi.advanceTimersByTime(29_999) })
    expect(within(notice).getByText('switch away from me'), 'the pending message is the row listed').toBeInTheDocument()
    expect(within(notice).getByText('New chat with Nova in My Workspace'),
      'before the deadline the row shows the still-open state (ruling-derived wording)').toBeInTheDocument()
    expect(within(notice).queryByText(/not saved yet/),
      'R-C: before 30_000 ms the row must NOT say "not saved yet"').toBeNull()
    expect(within(notice).queryByRole('button', { name: 'Open and send' }),
      'before the deadline the row offers no send action').toBeNull()
    expect(within(notice).getByRole('button', { name: 'Open' }),
      'the still-open row offers Open').toBeInTheDocument()
    expect(useChatStore.getState().pendingFirstSend?.status,
      'the attempt is still in flight at 29_999 ms — the deadline is the spec-fixed 30_000, never earlier').toBe('sending')

    // ── THE EDGE: 1 ms more = 30_000 ms after the send returned ──
    act(() => { vi.advanceTimersByTime(1) })

    expect(within(notice).getByText('New chat with Nova, not saved yet'),
      'R-C: at the deadline the row says "not saved yet" — seen from ANOTHER chat').toBeInTheDocument()
    expect(within(notice).getByRole('button', { name: 'Open and send' }),
      'R-C: the row carries its send action "Open and send"').toBeInTheDocument()
    expect(within(notice).queryByRole('button', { name: 'Open' }),
      'the still-open Open control is gone at the deadline').toBeNull()
    expect(useChatStore.getState().pendingFirstSend?.status,
      'the deadline marked the attempt unconfirmed (spec B2)').toBe('unconfirmed')

    // ── R-C foreground, AFTER the edge: with chat B still open, the screen
    // still shows exactly chat B. The deadline must not clobber the
    // foreground projection (store.ts::withBucket) the screen reads — the
    // same fixed input of chat B, checked again now that the timer fired. ──
    expect(useSessionStore.getState().activeSessionId,
      'R-C foreground: chat B is still the open chat at the deadline').toBe(OTHER_CHAT)
    const foregroundAfter = foreground()
    expect(foregroundAfter.messages.map((message) => message.id),
      'R-C foreground: the open screen still shows exactly chat B\'s two rows, in order').toStrictEqual(otherOrder)
    expect(foregroundAfter.messages.map((message) => message.content),
      'R-C foreground: the open screen still shows chat B\'s own message then its running answer').toStrictEqual(['hello chat b', 'answer so far'])
    expect(Object.keys(foregroundAfter.messagesById).sort(),
      'R-C foreground: the screen\'s message map still holds exactly chat B\'s rows').toStrictEqual([...otherOrder].sort())
    expect(foregroundAfter.messagesById[OTHER_CHAT_MESSAGE_ID]?.content,
      'R-C foreground: the screen\'s message map still holds chat B\'s own message intact').toBe('hello chat b')
    expect(foregroundAfter.messagesById[assistantBefore?.id ?? '__fixture-missing__']?.content,
      'R-C foreground: the screen\'s message map still holds chat B\'s answer row intact').toBe('answer so far')
    expect(foregroundAfter.isStreaming,
      'R-C foreground: the answer is still running on the open screen at the deadline').toBe(true)

    // ── R-C: the open chat is UNCHANGED — messages and running answer ──
    const chatBAfter = chatB()
    expect(chatBAfter?.messageOrder, 'R-C: the open chat\'s messages are unchanged').toStrictEqual(orderWhenOpened)
    expect(chatBAfter?.messagesById[OTHER_CHAT_MESSAGE_ID]?.content, 'its own message is intact').toBe('hello chat b')
    const assistantAfter = (chatBAfter?.messageOrder ?? [])
      .map((id) => chatBAfter?.messagesById[id])
      .find((message) => message?.role === 'assistant')
    expect(assistantAfter?.content, 'its running answer is intact').toBe('answer so far')
    expect(chatBAfter?.isStreaming,
      'R-C: the answer is still running — the deadline touched only the pending first send').toBe(true)
    expect(within(notice).queryByText('hello chat b'),
      'the open chat\'s own message is not listed as an unsent row').toBeNull()
    // Spec B2: the connection is still up, so no reconnect line and no toast.
    expect(useConnectionStore.getState().connectionError, 'B2: no reconnect error line — the connection never dropped').toBeNull()
    expect(useUiStore.getState().toasts, 'B2: no toast was raised by the deadline').toStrictEqual([])
  })
})
