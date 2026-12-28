// Omnipus system agent spec §6.3 and the reload acceptance rows: a pending
// connection is not a refusal, and only a pending open resumes automatically.
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ClientFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { queryClient } from '@/lib/queryClient'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { availableDetail, expectValidFrame, page, session, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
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
  private sent: ClientFrame[] = []

  constructor() { sockets.push(this) }
  open() {
    if (!this.onopen) throw new Error('The WebSocket open handler is missing.')
    this.readyState = HeldSocket.OPEN
    this.onopen()
  }
  send(raw: string) {
    this.sent.push(JSON.parse(raw) as ClientFrame)
  }
  receive(frame: ServerFrame) {
    expectValidFrame(frame)
    if (!this.onmessage) throw new Error('The WebSocket frame handler is missing.')
    this.onmessage(new MessageEvent('message', { data: JSON.stringify(frame) }))
  }
  close() { this.readyState = HeldSocket.CLOSED }
  attachedSessions() {
    return this.sent.flatMap(frame => frame.type === 'attach_session' ? [frame.session_id] : [])
  }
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
  expect(sockets).toHaveLength(1)
  const [socket] = sockets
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

  it('keeps Omnipus unavailable and Retry after a real attach refusal without sending another attach', async () => {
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
