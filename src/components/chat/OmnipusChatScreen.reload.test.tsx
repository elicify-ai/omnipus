// Omnipus system agent spec §6.3 and the reload acceptance rows: a pending
// connection is not a refusal, and only a pending open resumes automatically.
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ClientFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useAuthStore } from '@/store/auth'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { availableDetail, entry, expectValidFrame, page, replay, session, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { agent, DEFAULT, OMNIPUS_MAIN } from '../../../tests/omnipus-l1-ui-red/fixtures'
import { installSessionReturnBrowser, providers } from '../../../tests/session-return/fixtures'
import { OmnipusChatScreen } from './OmnipusChatScreen'
import { OmnipusRuntimeProvider } from './OmnipusRuntimeProvider'

const UNAVAILABLE = 'Omnipus unavailable'
const main = { ...session(OMNIPUS_MAIN), type: 'main' as const, agent_id: 'omnipus', workspace_id: DEFAULT.id }
const emptyPage = page([], { sessionId: OMNIPUS_MAIN })
const sockets: HeldSocket[] = []
let tabHidden = false
let sessionExists = true
let restoreBrowser: () => void
let scrollToDescriptor: PropertyDescriptor | undefined

// A browser socket whose opening and server replies the test controls. The
// production WsConnection, frame parser, runtime and stores are not replaced.
class HeldSocket {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  readyState = HeldSocket.CONNECTING
  onopen: (() => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null
  failNextAttach = false
  readonly attachAttempts: string[] = []
  private sent: ClientFrame[] = []

  constructor() { sockets.push(this) }
  open() {
    if (!this.onopen) throw new Error('The WebSocket open handler is missing.')
    this.readyState = HeldSocket.OPEN
    this.onopen()
  }
  send(raw: string) {
    const frame = JSON.parse(raw) as ClientFrame
    if (frame.type === 'attach_session') {
      this.attachAttempts.push(frame.session_id)
      if (this.failNextAttach) {
        this.failNextAttach = false
        throw new DOMException('The transport closed before sending', 'InvalidStateError')
      }
    }
    this.sent.push(frame)
  }
  receive(frame: ServerFrame) {
    expectValidFrame(frame)
    if (!this.onmessage) throw new Error('The WebSocket frame handler is missing.')
    this.onmessage(new MessageEvent('message', { data: JSON.stringify(frame) }))
  }
  close() { this.readyState = HeldSocket.CLOSED }
  drop() {
    if (!this.onclose) throw new Error('The WebSocket close handler is missing.')
    this.close()
    this.onclose(new CloseEvent('close', { code: 1006 }))
  }
  attachedSessions() {
    return this.sent.flatMap(frame => frame.type === 'attach_session' ? [frame.session_id] : [])
  }
  chatMessages() { return this.sent.filter(frame => frame.type === 'message') }
}

beforeEach(() => {
  vi.useFakeTimers()
  sockets.length = 0
  queryClient.clear()
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  restoreBrowser = installSessionReturnBrowser()
  scrollToDescriptor = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollTo')
  Object.defineProperty(HTMLElement.prototype, 'scrollTo', { configurable: true, value: vi.fn() })
  tabHidden = false
  sessionExists = true
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => tabHidden)
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => tabHidden ? 'hidden' : 'visible')
  vi.stubGlobal('WebSocket', HeldSocket)
  vi.stubGlobal('Worker', undefined) // Select the real inline parser on this browser fixture.
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const path = new URL(input instanceof Request ? input.url : String(input), window.location.origin).pathname
    switch (path) {
      case '/api/v1/workspaces': return Response.json([DEFAULT])
      case '/api/v1/agents': return Response.json([agent('omnipus', { type: 'core' })])
      case '/api/v1/sessions': return Response.json({ sessions: sessionExists ? [main] : [] })
      case `/api/v1/sessions/${OMNIPUS_MAIN}`:
        return sessionExists ? Response.json(availableDetail(emptyPage, main)) : Response.json({ error: 'session not found' }, { status: 404 })
      case `/api/v1/sessions/${OMNIPUS_MAIN}/messages`:
        return sessionExists ? Response.json(emptyPage) : Response.json({ error: 'session not found' }, { status: 404 })
      case '/api/v1/providers': return Response.json(providers)
      case '/api/v1/commands': return Response.json([])
      default: return Response.json({ error: `No fixture for ${path}` }, { status: 404 })
    }
  })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  restoreBrowser()
  if (scrollToDescriptor) Object.defineProperty(HTMLElement.prototype, 'scrollTo', scrollToDescriptor)
  else Reflect.deleteProperty(HTMLElement.prototype, 'scrollTo')
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

function chat() { return within(screen.getByTestId('omnipus-chat-screen')) }

async function flushSocketAndQueries() {
  // Cross a real WsConnection animation-frame batch and the query notifications.
  await act(async () => { await vi.advanceTimersByTimeAsync(50) })
}

async function reloadOmnipus(openImmediately = false) {
  const socketIndex = sockets.length
  const root = createRootRoute({ component: Outlet })
  const route = createRoute({ getParentRoute: () => root, path: '/omnipus', component: OmnipusChatScreen })
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ['/omnipus'] }) })
  // /omnipus is the path the router receives after parsing #/omnipus.
  render(
    <QueryClientProvider client={queryClient}>
      <OmnipusRuntimeProvider>
        <RouterProvider router={router} />
      </OmnipusRuntimeProvider>
    </QueryClientProvider>,
  )
  expect(sockets).toHaveLength(socketIndex + 1)
  const socket = sockets[socketIndex]
  if (!socket) throw new Error('The chat runtime did not create its WebSocket.')
  if (openImmediately) act(() => socket.open())
  await act(async () => {
    await router.load()
    // Await the same real query used by the screen, not seeded query data.
    const workspaces = await queryClient.fetchQuery(activeWorkspacesQueryOptions)
    expect(workspaces).toMatchObject([{ id: DEFAULT.id, member_configs: { omnipus: { main_session_id: OMNIPUS_MAIN } } }])
  })
  await flushSocketAndQueries()
  return socket
}

async function finishAttachment(socket: HeldSocket) {
  expect(socket.attachedSessions(), 'send one attach for the Omnipus chat').toEqual([OMNIPUS_MAIN])
  const start = snapshot(emptyPage)
  act(() => {
    socket.receive(start)
    socket.receive({
      type: 'session_state', session_id: OMNIPUS_MAIN, user_id: 'reload-reader',
      pending_approvals: [], emitted_at: STAMP, boot_id: start.boot_id, history_state: { status: 'available' },
    })
    socket.receive({ type: 'done', session_id: OMNIPUS_MAIN, stats: { frames_emitted: 0 } })
    socket.receive({ type: 'catch_up_complete', session_id: OMNIPUS_MAIN, seq: start.seq, boot_id: start.boot_id, mode: 'snapshot' })
  })
  await flushSocketAndQueries()
  expect(useSessionStore.getState().activeSessionId).toBe(OMNIPUS_MAIN)
  expect(useChatStore.getState().sessionsById[OMNIPUS_MAIN]?.history.historyLoaded, 'the server catch-up was applied').toBe(true)
  expect(chat().getByRole('combobox', { name: 'Message input' })).toBeVisible()
  expect(chat().queryByText(UNAVAILABLE, { exact: true })).not.toBeInTheDocument()
  expect(sockets.flatMap(item => item.attachedSessions())).toEqual([OMNIPUS_MAIN])
}

async function openReconnectSocket(previous: HeldSocket, failAttach = false): Promise<HeldSocket> {
  const nextIndex = sockets.length
  act(() => previous.drop())
  // The first fast reconnect timer is one second after each opened socket drops.
  await act(async () => { await vi.advanceTimersByTimeAsync(1_000) })
  expect(sockets).toHaveLength(nextIndex + 1)
  const replacement = sockets[nextIndex]
  if (!replacement) throw new Error('The reconnect did not create its WebSocket.')
  replacement.failNextAttach = failAttach
  act(() => replacement.open())
  await flushSocketAndQueries()
  return replacement
}

function receiveSavedChat(socket: HeldSocket, sources: ReturnType<typeof entry>[], seq: number): void {
  const start = { ...snapshot(page(sources, { sessionId: OMNIPUS_MAIN })), seq }
  socket.receive(start)
  socket.receive({
    type: 'session_state', session_id: OMNIPUS_MAIN, user_id: 'reload-reader',
    pending_approvals: [], emitted_at: STAMP, boot_id: start.boot_id, history_state: { status: 'available' },
  })
  for (const source of sources) socket.receive(replay(source, OMNIPUS_MAIN))
  socket.receive({ type: 'done', session_id: OMNIPUS_MAIN, stats: { frames_emitted: sources.length } })
  socket.receive({ type: 'catch_up_complete', session_id: OMNIPUS_MAIN, seq, boot_id: start.boot_id, mode: 'snapshot' })
}

describe('Opening the Omnipus chat on reload', () => {
  it('shows that it is connecting and opens itself once when the delayed socket opens', async () => {
    const socket = await reloadOmnipus()
    expect(useConnectionStore.getState().isConnected, 'the workspace arrived first').toBe(false)
    expect(socket.attachedSessions()).toEqual([])
    expect(chat().queryByText(UNAVAILABLE, { exact: true }), 'a pending socket is not a refusal').not.toBeInTheDocument()
    expect(chat().getByText(/^Connecting\b/i)).toBeVisible()
    expect(chat().queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument()

    act(() => socket.open())
    await flushSocketAndQueries()
    await finishAttachment(socket)
  })

  it('opens Omnipus once on the next socket when the first attach could not be sent', async () => {
    const first = await reloadOmnipus()
    first.failNextAttach = true
    act(() => first.open())
    await flushSocketAndQueries()
    expect(first.attachAttempts).toEqual([OMNIPUS_MAIN])
    expect(first.attachedSessions(), 'the failed attach did not leave the browser').toEqual([])
    expect(useSessionStore.getState().activeSessionId).toBeNull()

    act(() => first.drop())
    expect(useConnectionStore.getState().isConnected).toBe(false)
    // The first fast reconnect timer is one second.
    await act(async () => { await vi.advanceTimersByTimeAsync(1_000) })
    expect(sockets).toHaveLength(2)
    const [, next] = sockets
    if (!next) throw new Error('The reconnect did not create its WebSocket.')
    expect(next.attachAttempts).toEqual([])
    act(() => next.open())
    await flushSocketAndQueries()
    await finishAttachment(next)

    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: activeWorkspacesQueryOptions.queryKey })
      await vi.advanceTimersByTimeAsync(5_000)
    })
    expect(sockets.map(item => item.attachAttempts), 'one attempt per socket, even after a refresh').toEqual([[OMNIPUS_MAIN], [OMNIPUS_MAIN]])
    expect(sockets.flatMap(item => item.chatMessages()), 'an automatic attach must not send a chat message').toEqual([])
  })

  it('opens Omnipus on the replacement socket after sign-in even if connected stayed true', async () => {
    const auth = useAuthStore.getState()
    const previousUser = auth.username
    try {
      act(() => auth.setUsername('first-reload-fixture'))
      // The first account had an open transport but never attached this hidden chat.
      tabHidden = true
      const first = await reloadOmnipus(true)
      expect(first.attachAttempts).toEqual([])
      expect(useConnectionStore.getState().isConnected).toBe(true)

      act(() => auth.clearAuth())
      cleanup()
      expect(first.readyState).toBe(HeldSocket.CLOSED)
      expect(useConnectionStore.getState().connection).toBeNull()
      expect(useConnectionStore.getState().isConnected, 'runtime teardown left the old connected flag').toBe(true)
      act(() => auth.setUsername('second-reload-fixture'))
      tabHidden = false
      const replacement = await reloadOmnipus()
      expect(useSessionStore.getState().activeSessionId).toBeNull()
      expect(useConnectionStore.getState().isConnected).toBe(true)
      expect(replacement.readyState).toBe(HeldSocket.CONNECTING)
      expect(replacement.attachAttempts, 'no bytes can leave a connecting socket').toEqual([])

      act(() => replacement.open())
      await flushSocketAndQueries()
      await finishAttachment(replacement)
      expect(sockets.map(item => item.attachAttempts)).toEqual([[], [OMNIPUS_MAIN]])
      expect(sockets.flatMap(item => item.chatMessages())).toEqual([])
    } finally {
      cleanup()
      act(() => {
        if (previousUser === null) auth.clearAuth()
        else auth.setUsername(previousUser)
      })
    }
  })

  it.each([
    { handoff: 'B could not send', failOnB: true },
    { handoff: 'B still has a reply pending', failOnB: false },
  ])('keeps C’s saved chat after A fails to read history and $handoff', async ({ failOnB }) => {
    // Third page review P3; make real virtual rows visible in jsdom.
    const viewport = '[aria-label="Conversation history"]'
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      if (this.matches(viewport)) return 1_200
      return this.matches('[data-index]') && this.closest(viewport) ? 96 : 0
    })
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
      return this.matches(viewport) ? 1_200 : 0
    })

    const a = await reloadOmnipus(true)
    expect(a.attachedSessions(), 'A sent its attach before the history read failed').toEqual([OMNIPUS_MAIN])
    // websocket_replay.go::failCatchUp emits an error and failed completion, not a refusal or a successful boundary.
    act(() => {
      a.receive({ type: 'error', session_id: OMNIPUS_MAIN, message: 'replay aborted: history read failed' })
      a.receive({ type: 'done', session_id: OMNIPUS_MAIN, stats: { replay_error: true } })
    })
    await flushSocketAndQueries()

    const b = await openReconnectSocket(a, failOnB)
    const c = await openReconnectSocket(b)
    expect.soft(b.attachAttempts, 'B tried to reattach on open').toEqual([OMNIPUS_MAIN])
    expect.soft(b.attachedSessions(), 'B either failed locally or has one outstanding server reply')
      .toEqual(failOnB ? [] : [OMNIPUS_MAIN])
    expect(c.attachedSessions(), 'C must send a fresh attach without a Retry click').toEqual([OMNIPUS_MAIN])

    const currentText = ['Are the newest notes still here?', 'Yes. These are the current notes.']
    const stale = entry(4, { role: 'assistant', agent_id: 'omnipus', content: 'Old notes from the retired socket.' })
    const expectCurrentChat = () => {
      expect(chat().queryByText(UNAVAILABLE, { exact: true })).not.toBeInTheDocument()
      expect(chat().getByRole('combobox', { name: 'Message input' })).toBeVisible()
      const history = within(chat().getByRole('region', { name: 'Conversation history' }))
      for (const text of currentText) expect(history.getByText(text, { exact: true })).toBeVisible()
      expect(history.queryByText(stale.content ?? '', { exact: true })).not.toBeInTheDocument()
    }
    act(() => receiveSavedChat(c, [
      entry(5, { agent_id: 'omnipus', content: currentText[0] }),
      entry(6, { role: 'assistant', agent_id: 'omnipus', content: currentText[1] }),
    ], 100))
    await flushSocketAndQueries()
    expectCurrentChat()

    // Deliver queued callbacks after the newest answer settled. A failed local
    // send cannot have a server response from B; only the pending variant gets one.
    act(() => {
      a.receive({ type: 'error', session_id: OMNIPUS_MAIN, message: 'session not found' })
      if (!failOnB) receiveSavedChat(b, [stale], 90)
    })
    await flushSocketAndQueries()
    expectCurrentChat()
    expect(c.attachedSessions()).toEqual([OMNIPUS_MAIN])
    expect(sockets.flatMap(socket => socket.chatMessages())).toEqual([])
  })

  it('keeps Omnipus unavailable after a server refusal until Retry sends one attach', async () => {
    const socket = await reloadOmnipus(true)
    expect(useConnectionStore.getState().isConnected).toBe(true)
    expect(socket.attachedSessions()).toEqual([OMNIPUS_MAIN])
    expect(chat().queryByText(UNAVAILABLE, { exact: true })).not.toBeInTheDocument()

    // websocket_replay.go::resolveSession sends this when the workspace's listed session no longer exists.
    sessionExists = false
    act(() => socket.receive({ type: 'error', session_id: OMNIPUS_MAIN, message: 'session not found' }))
    await flushSocketAndQueries()
    const expectRefusal = () => {
      const alert = within(chat().getByRole('alert'))
      expect(alert.getByText(UNAVAILABLE, { exact: true })).toBeVisible()
      expect(alert.getByRole('button', { name: 'Retry' })).toBeVisible()
      expect(chat().queryByRole('combobox', { name: 'Message input' })).not.toBeInTheDocument()
    }
    expectRefusal()

    // Re-render with refreshed inputs and cover the first brief retry window without a click.
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: activeWorkspacesQueryOptions.queryKey })
      await vi.advanceTimersByTimeAsync(5_000)
    })
    expectRefusal()
    expect(useConnectionStore.getState().isConnected, 'the refusal did not close the socket').toBe(true)
    expect(sockets.flatMap(item => item.attachedSessions())).toEqual([OMNIPUS_MAIN])

    sessionExists = true
    fireEvent.click(chat().getByRole('button', { name: 'Retry' }))
    await flushSocketAndQueries()
    await act(async () => { await vi.advanceTimersByTimeAsync(5_000) })
    expect(sockets).toHaveLength(1)
    expect(socket.attachedSessions(), 'only an explicit Retry sends the second attach').toEqual([OMNIPUS_MAIN, OMNIPUS_MAIN])
    expect(socket.chatMessages()).toEqual([])
  })

  it('defers a hidden reload until the tab becomes visible, then attaches once', async () => {
    tabHidden = true
    const socket = await reloadOmnipus(true)
    expect(useConnectionStore.getState().isConnected, 'visibility is the only blocker').toBe(true)
    expect(socket.attachedSessions()).toEqual([])
    expect(chat().queryByText(UNAVAILABLE, { exact: true })).not.toBeInTheDocument()

    act(() => {
      tabHidden = false
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await flushSocketAndQueries()
    await finishAttachment(socket)
  })
})
