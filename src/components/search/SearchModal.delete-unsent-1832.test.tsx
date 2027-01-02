// #1832 — deleting a chat removes its unsent messages (inside #1428).
//
// Oracles (spec docs/internal/specs/1832-delete-chat-unsent-messages-spec.md):
// rule 1 (which queued messages belong to a chat: submission origin key, else
// targetSessionId), rule 2 (removed from BOTH queues after a successful
// delete), rule 3 (a failed delete removes nothing; "Delete failed" toast),
// rule 4 (the dialog sentence, singular/plural, own wrapping line, no sentence
// when nothing belonging waits), rule 5 ("Not sent" rows become kind deleted
// after a successful delete and are unchanged after a failed one), and the
// brief's extra rows: another chat's waiting message or an unconfirmed new
// chat's waiting message is not counted and not removed; after a successful
// delete the beforeunload warning no longer fires because of this chat.
//
// Real: the chat/draft/session/connection/ui/workspaces stores, the real
// composer send path (submitText -> sendBound while offline; sendMessage for a
// targetSessionId item), the real SearchModal delete mutation path (prune +
// invalidate), the real SessionRow dialog, the real app frame (AppShell, which
// brings the real toast host along — rendered with stand-ins for its wide tree,
// as in notificationTargets.non404.test.tsx; ToastContainer is never imported
// directly here), the real UnsentNotice, and the real beforeunload listener in
// lib/bound-send.ts.
// Replaced edges: the socket sender (send-only stand-in recording frames) and
// the REST calls in '@/lib/api' (network). Router/navigation is stubbed only
// so the app frame and SearchModal can render without a router.
import { act } from 'react'
import type { ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AppShell } from '@/components/layout/AppShell'
import { UnsentNotice } from '@/components/chat/composer/UnsentNotice'
import { queryClient as sharedQueryClient } from '@/lib/queryClient'
import { sendTypedRedirect, submitDraft, submitText } from '@/lib/bound-send'
import type { ClientFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import type { Agent, Session, Workspace } from '@/lib/api'
import { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { getPendingFirstSend } from '@/store/chat/first-send'
import {
  addDraftFiles, getDraft, hasDraftInput, hasUnsavedInput, setDraftText, useDraftStore,
} from '@/store/chat/drafts'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { enterNewChat } from '@/store/session/newChatKey'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'

beforeAll(() => {
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
})

// AppShell's real frame needs the same jsdom shims notificationTargets.non404
// .test.tsx installs (same three, verbatim shape).
if (typeof window !== 'undefined' && !window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }),
  })
}
if (typeof HTMLElement !== 'undefined') {
  HTMLElement.prototype.hasPointerCapture = () => false
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
}

const mockSelectSession = vi.fn()
vi.mock('@/components/chat/useSelectSession', () => ({
  useSelectSession: () => mockSelectSession,
}))

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    Outlet: () => null,
    useRouter: () => ({ navigate: vi.fn() }),
    useNavigate: () => mockNavigate,
    useLocation: () => ({ pathname: '/' }),
    Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
  }
})

// AppShell wide-tree neutralization (notificationTargets.non404.test.tsx's
// stand-in list, minus its SearchModal stub — SearchModal is the component
// under test and stays real inside the real shell). The shell's route Outlet
// renders null; the shell itself supplies the real toast host.
vi.mock('@/components/layout/NotificationPanel', () => ({ NotificationPanel: () => null }))
vi.mock('@/components/chat/MediaLightbox', () => ({ MediaLightbox: () => null }))
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: ReactNode }) => children ?? null,
}))
vi.mock('@/hooks/useVersionCheck', () => ({ useVersionCheck: vi.fn() }))

const apiMocks = vi.hoisted(() => ({
  fetchAgents: vi.fn(),
  fetchSessions: vi.fn(),
  fetchWorkspaces: vi.fn(),
  fetchWorkspace: vi.fn(),
  fetchAppState: vi.fn(),
  fetchNotifications: vi.fn(),
  fetchGodMode: vi.fn(),
  deleteSession: vi.fn(),
  renameSession: vi.fn(),
  fetchSessionDetail: vi.fn(),
  uploadFiles: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: apiMocks.fetchAgents,
    fetchSessions: apiMocks.fetchSessions,
    fetchWorkspaces: apiMocks.fetchWorkspaces,
    fetchWorkspace: apiMocks.fetchWorkspace,
    fetchAppState: apiMocks.fetchAppState,
    fetchNotifications: apiMocks.fetchNotifications,
    fetchGodMode: apiMocks.fetchGodMode,
    deleteSession: apiMocks.deleteSession,
    renameSession: apiMocks.renameSession,
    fetchSessionDetail: apiMocks.fetchSessionDetail,
    uploadFiles: apiMocks.uploadFiles,
  }
})

const WORKSPACE_ID = 'w1'
const CHAT_A = 'chat-a'
const CHAT_B = 'chat-b'
const TITLE_A = 'Chat A'
const TITLE_B = 'Chat B'
const UNSENT_TEXT = 'Text that was not sent'
const UPLOAD_TEXT = 'Message with an attached note'
const DRAFT_TEXT = 'Typed in chat A, not sent'
const DRAFT_WITH_FILE_TEXT = 'Typed in chat A with an attached file'
const OTHER_CHAT_UNSENT_TEXT = 'Text that was not sent in chat B'

// Exact strings required by spec rule 4.
const SENTENCE_TWO = 'It has 2 unsent messages. They will be deleted too.'
const SENTENCE_ONE = 'It has 1 unsent message. It will be deleted too.'

let liveConnection: WsConnection | null = null

function makeWorkspace(): Workspace {
  return {
    id: WORKSPACE_ID,
    name: 'Work',
    status: 'active',
    pinned: false,
    pin_order: 0,
    task_count: 0,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    revision: '0'.repeat(64),
  } as Workspace
}

function makeAgent(): Agent {
  return {
    id: 'mia',
    name: 'Mia',
    type: 'core',
    locked: false,
    needs_model: false,
    status: 'active',
    model: 'anthropic/claude-3.5-haiku',
    description: 'Assistant',
    soul: '',
    max_tool_iterations: 20,
    max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false,
    memory_enabled: true,
    revision: '0'.repeat(64),
    figure: 'Omnipus',
    role: 'general',
  } as Agent
}

function makeSession(id: string, title: string): Session {
  return {
    id,
    agent_id: 'mia',
    active_agent_id: 'mia',
    title,
    type: 'chat',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T01:00:00Z',
    message_count: 1,
    workspace_id: WORKSPACE_ID,
    protected: false,
  } as Session
}

function resetStores() {
  act(() => {
    useChatStore.setState({
      ...useChatStore.getInitialState(), sessionsById: {}, abandonedFirstSendIds: [], pendingDrainQueue: [], outboundQueue: [],
    }, true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useSessionStore.setState({
      ...useSessionStore.getInitialState(), activeSessionId: null, activeAgentId: 'mia', sessionByWorkspace: {},
    }, true)
    useUiStore.setState(useUiStore.getInitialState(), true)
    useWorkspacesStore.setState(useWorkspacesStore.getInitialState(), true)
    localStorage.clear()
    sessionStorage.clear()
  })
  sharedQueryClient.clear()
}

beforeEach(() => {
  resetStores()
  apiMocks.fetchAgents.mockReset().mockResolvedValue([makeAgent()])
  apiMocks.fetchWorkspaces.mockReset().mockResolvedValue([makeWorkspace()])
  apiMocks.fetchWorkspace.mockReset().mockResolvedValue(makeWorkspace())
  apiMocks.fetchSessions.mockReset().mockResolvedValue([makeSession(CHAT_A, TITLE_A), makeSession(CHAT_B, TITLE_B)])
  // The shell's own fetches, resolved healthy as notificationTargets.non404
  // .test.tsx does for the same AppShell mount.
  apiMocks.fetchAppState.mockReset().mockResolvedValue({
    onboarding_complete: true,
    dev_mode_bypass: false,
    identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' },
  })
  apiMocks.fetchNotifications.mockReset().mockResolvedValue({ items: [], unread_count: 0, revision: 0 })
  apiMocks.fetchGodMode.mockReset().mockResolvedValue({
    enabled: false, available: false, supported: true, persisted: false,
  })
  apiMocks.deleteSession.mockReset().mockResolvedValue({ success: true })
  apiMocks.renameSession.mockReset()
  apiMocks.fetchSessionDetail.mockReset()
  apiMocks.uploadFiles.mockReset()
  mockSelectSession.mockClear()
  mockNavigate.mockClear()
})

afterEach(() => {
  cleanup()
  liveConnection?.disconnect()
  liveConnection = null
  vi.unstubAllGlobals()
  resetStores()
})

function connectSender() {
  const sender = { send: vi.fn<WsConnection['send']>().mockReturnValue(true) }
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useWorkspacesStore.setState({ activeWorkspaceId: WORKSPACE_ID })
  })
  return sender
}

class FakeSocket {
  static readonly OPEN = 1
  static readonly CLOSED = 3
  static instances: FakeSocket[] = []
  readyState = 0
  onopen: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onclose: ((event: CloseEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  readonly sent: ClientFrame[] = []
  send = (data: string) => { this.sent.push(JSON.parse(data) as ClientFrame) }
  constructor(readonly url: string) { FakeSocket.instances.push(this) }
  open(): void {
    this.readyState = FakeSocket.OPEN
    this.onopen?.(new Event('open'))
  }
  receive(frame: ServerFrame): void {
    this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(frame) }))
  }
  close(code = 1000, reason = ''): void {
    this.readyState = FakeSocket.CLOSED
    this.onclose?.(new CloseEvent('close', { code, reason, wasClean: code === 1000 }))
  }
}

/** One real WsConnection over a fake socket, open and settled on send_origin: supported. */
function openRealWsConnection() {
  FakeSocket.instances = []
  vi.stubGlobal('WebSocket', FakeSocket)
  const live = new WsConnection({
    onFrames: () => {}, onConnected: () => {}, onDisconnected: () => {}, onError: () => {},
  })
  liveConnection = live
  live.connect()
  const socket = FakeSocket.instances.at(-1)
  expect(socket, 'fixture: the real connection created a socket').toBeDefined()
  socket!.open()
  act(() => { socket!.receive({ type: 'server_capabilities', send_origin: true }) })
  act(() => {
    useConnectionStore.getState().setConnection(live)
    useConnectionStore.getState().setConnected(true)
    useWorkspacesStore.setState({ activeWorkspaceId: WORKSPACE_ID })
  })
  expect(live.sendCapability, 'fixture: the real connection settled on supported').toBe('supported')
  return { live, socket: socket! }
}

function sentMessageContents(sender: { send: ReturnType<typeof vi.fn> }): Array<string | undefined> {
  return sender.send.mock.calls
    .map(([frame]) => frame as { type?: string; content?: string })
    .filter((frame) => frame.type === 'message')
    .map((frame) => frame.content)
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const setOffline = () => act(() => { useConnectionStore.getState().setConnected(false) })
const openChat = (id: string) => act(() => { useSessionStore.getState().setActiveSession(id, 'mia', 'core') })

function queueWithComposer(text: string) {
  let accepted = false
  act(() => { accepted = submitText('Composer Send', text) })
  expect(accepted, `fixture: the composer accepted "${text}"`).toBe(true)
}

function queueWithSendMessage(text: string) {
  act(() => { useChatStore.getState().sendMessage(text) })
}

function queueContents(queue: readonly unknown[]): string[] {
  return queue.map((item) => typeof item === 'string' ? item : (item as { content: string }).content)
}

function queuedObject(content: string) {
  const state = useChatStore.getState()
  const all = [...state.pendingDrainQueue, ...state.outboundQueue]
  return all.find((item): item is Exclude<typeof item, string> => typeof item !== 'string' && item.content === content)
}

function seedDescriptorForChatA() {
  act(() => {
    useSessionStore.getState().setWorkspaceSessionDescriptor(WORKSPACE_ID, {
      id: CHAT_A, type: 'chat', title: TITLE_A, agentId: 'mia',
    })
  })
}

function renderScreen({ withNotice = false }: { withNotice?: boolean } = {}) {
  act(() => { useUiStore.setState({ searchModalOpen: true, searchModalMode: 'sessions' }) })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      {/* The real app frame brings the real toast host along (never imported
          directly — the approved pattern in notificationTargets.non404.test.tsx);
          its SearchModal is the real one under test. */}
      <AppShell />
      {withNotice ? <UnsentNotice focusComposer={() => {}} /> : null}
    </QueryClientProvider>,
  )
}

async function waitForDeleteButtonForChatA() {
  await waitFor(() => expect(screen.getByRole('button', { name: `Delete ${TITLE_A}` })).toBeInTheDocument())
}

/** Spec rules 2 and 4 go through the real delete path: click Delete on the row, then confirm. */
async function deleteChatAThroughModal() {
  const user = userEvent.setup()
  await waitForDeleteButtonForChatA()
  await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
  expect(screen.getByText(`Delete "${TITLE_A}"?`)).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Delete' }))
  return user
}

/** Seed two belonging messages for A, one in each queue, plus B items in both queues (same real paths). */
function seedQueuesForBothChats() {
  openChat(CHAT_A)
  setOffline()
  queueWithComposer('A via composer')
  queueWithSendMessage('A raw')
  openChat(CHAT_B)
  queueWithSendMessage('B queued')
  // Move the first batch into pendingDrainQueue while still offline.
  act(() => { useChatStore.getState().drainOutboundQueue() })
  expect(queueContents(useChatStore.getState().pendingDrainQueue),
    'fixture: first batch moved to pendingDrainQueue').toStrictEqual(['A via composer', 'A raw', 'B queued'])
  expect(queueContents(useChatStore.getState().outboundQueue),
    'fixture: outboundQueue empty after moving the first batch').toStrictEqual([])
  // Second batch stays in outboundQueue.
  openChat(CHAT_A)
  queueWithComposer('A composer second')
  queueWithSendMessage('A raw second')
  openChat(CHAT_B)
  queueWithSendMessage('B second')
  expect(queueContents(useChatStore.getState().outboundQueue),
    'fixture: second batch is in outboundQueue').toStrictEqual(['A composer second', 'A raw second', 'B second'])
}

/** Create a "Not sent" row for a chat through the real refusal path. */
function createUnsentNotSentRowFor(chatId: string, text: string, refuseSessionId: string) {
  const sender = connectSender()
  openChat(chatId)
  queueWithComposer(text)
  const messages = sender.send.mock.calls
    .map(([frame]) => frame as { type?: string; content?: string; client_message_id?: string })
    .filter((frame) => frame.type === 'message')
  const sentMessage = messages.find((frame) => frame.content === text)
  expect(sentMessage?.client_message_id, 'fixture: the submitted message reached the socket with an id').toEqual(expect.any(String))
  act(() => {
    useChatStore.getState().handleFrame({
      type: 'send_refused',
      reason: 'wrong_chat',
      refused_frame: 'message',
      session_id: refuseSessionId,
      origin: { kind: 'chat', session_id: chatId },
      client_message_id: sentMessage!.client_message_id,
    })
  })
  const row = useDraftStore.getState().unsent.find((item) => item.text === text)
  expect(row, `fixture: the refusal produced a Not sent row for ${chatId}`).toBeDefined()
  expect(row, `fixture: the row is a Not sent row keyed to ${chatId}`).toMatchObject({
    kind: 'not_sent', key: chatId, text,
  })
}

/** Create a "Not sent" row for chat A through the real refusal path. */
function createUnsentNotSentRowForChatA() {
  createUnsentNotSentRowFor(CHAT_A, UNSENT_TEXT, CHAT_B)
  const unsent = useDraftStore.getState().unsent
  expect(unsent, 'fixture: the refusal produced one Not sent row for chat A').toHaveLength(1)
  expect(unsent[0], 'fixture: the row is a Not sent row keyed to chat A').toMatchObject({
    kind: 'not_sent', key: CHAT_A, text: UNSENT_TEXT,
  })
}

async function closeSearchWindow(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Close' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}

function beforeUnloadWasPrevented(): boolean {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

/** Spec rule 4: the sentence is on its own wrapping element, separate from the truncated title line. */
function expectOwnWrappingSentence(sentenceText: string, titleText: string) {
  const title = screen.getByText(titleText)
  const sentence = screen.getByText(sentenceText)
  expect(sentence.textContent, 'the whole sentence is in one element').toBe(sentenceText)
  expect(title.textContent, 'the truncated title line stays just the delete question').toBe(titleText)
  expect(title.contains(sentence), 'the sentence is not inside the truncated title line').toBe(false)
  expect(sentence.contains(title)).toBe(false)

  let common: HTMLElement | null = title.parentElement
  while (common && !common.contains(sentence)) common = common.parentElement
  expect(common, 'title and sentence share the confirm row').not.toBeNull()

  const isBlock = (el: HTMLElement) =>
    el.tagName === 'DIV' || el.tagName === 'P' || el.tagName === 'LI'
    || /\bblock\b/.test(el.getAttribute('class') ?? '')
  const stacked = (cls: string) => /\bflex-col\b|\bgrid\b|\bflex-wrap\b/.test(cls)
  let ownLine = isBlock(sentence) || stacked(common!.getAttribute('class') ?? '')
  for (let el = sentence.parentElement; el && el !== common && !ownLine; el = el.parentElement) {
    if (isBlock(el) || stacked(el.getAttribute('class') ?? '')) ownLine = true
  }
  expect(ownLine, 'the sentence sits on its own line, not inline with the title').toBe(true)

  for (let el: HTMLElement | null = sentence; el; el = el.parentElement) {
    const cls = el.getAttribute('class') ?? ''
    expect(cls, 'the sentence line wraps; no truncate/nowrap ancestor may clip it')
      .not.toMatch(/(^|\s)(truncate|whitespace-nowrap|text-ellipsis)(\s|$)/)
    if (el === common) break
  }
}

describe('#1832 deleting a chat removes its unsent messages', () => {
  it('(a) after a successful delete of chat A, both queues hold only chat B\'s messages', async () => {
    seedQueuesForBothChats()
    // Rule 1 fixture: the composer item carries submission origin chat A and NO targetSessionId.
    const composerItem = queuedObject('A via composer')
    expect(composerItem?.targetSessionId, 'fixture: composer-queued item has no targetSessionId').toBeUndefined()
    expect(composerItem?.submission?.origin, 'fixture: composer-queued item remembers chat A in submission.origin')
      .toMatchObject({ kind: 'chat', session_id: CHAT_A })
    expect(queuedObject('A raw')?.targetSessionId, 'fixture: raw sendMessage item is matched by targetSessionId').toBe(CHAT_A)
    seedDescriptorForChatA()
    renderScreen()

    await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(apiMocks.deleteSession).toHaveBeenCalledWith(CHAT_A)
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'pendingDrainQueue holds only chat B\'s item')
      .toStrictEqual(['B queued'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'outboundQueue holds only chat B\'s item')
      .toStrictEqual(['B second'])
  })

  it('guard: (b) a failed delete leaves both queues unchanged and shows the Delete failed toast', async () => {
    seedQueuesForBothChats()
    const pendingBefore = [...useChatStore.getState().pendingDrainQueue]
    const outboundBefore = [...useChatStore.getState().outboundQueue]
    apiMocks.deleteSession.mockRejectedValue(new Error('Delete failed'))
    seedDescriptorForChatA()
    renderScreen()

    await deleteChatAThroughModal()

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Delete failed')
    expect(useChatStore.getState().pendingDrainQueue, 'pendingDrainQueue unchanged after a failed delete').toEqual(pendingBefore)
    expect(useChatStore.getState().outboundQueue, 'outboundQueue unchanged after a failed delete').toEqual(outboundBefore)
    expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID], 'the descriptor still names chat A').toMatchObject({ id: CHAT_A })
  })

  it('(c) dialog with 2 belonging messages (one in each queue) shows the plural sentence on its own wrapping line', async () => {
    connectSender()
    openChat(CHAT_A)
    setOffline()
    queueWithComposer('first belonging')
    act(() => { useChatStore.getState().drainOutboundQueue() })
    queueWithComposer('second belonging')
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'fixture: one belonging message in pendingDrainQueue')
      .toStrictEqual(['first belonging'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'fixture: one belonging message in outboundQueue')
      .toStrictEqual(['second belonging'])
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))

    expect(screen.queryByText(SENTENCE_TWO), 'spec rule 4: plural sentence counts both queues').not.toBeNull()
    expectOwnWrappingSentence(SENTENCE_TWO, `Delete "${TITLE_A}"?`)
  })

  it('(c) dialog with 1 belonging message shows the singular sentence', async () => {
    connectSender()
    openChat(CHAT_A)
    setOffline()
    queueWithComposer('only belonging')
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))

    expect(screen.queryByText(SENTENCE_ONE), 'spec rule 4: singular sentence').not.toBeNull()
    expectOwnWrappingSentence(SENTENCE_ONE, `Delete "${TITLE_A}"?`)
    expect(screen.queryByText(SENTENCE_TWO), 'spec rule 4: plural is not used for one message').toBeNull()
  })

  it('guard: (c) dialog with no belonging message shows no extra sentence', async () => {
    renderScreen()
    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))

    expect(screen.getByText(`Delete "${TITLE_A}"?`)).toBeInTheDocument()
    expect(screen.queryByText(/unsent message/i), 'no count sentence when nothing belonging waits').toBeNull()
    expect(screen.queryByText(/will be deleted too/i), 'no deletion sentence when nothing belonging waits').toBeNull()
  })

  it('guard: dialog says nothing for a waiting message of another chat and a successful delete removes nothing of it', async () => {
    connectSender()
    openChat(CHAT_B)
    setOffline()
    queueWithComposer('B waiting in pending')
    act(() => { useChatStore.getState().drainOutboundQueue() })
    queueWithComposer('B waiting in outbound')
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'fixture: B item in pendingDrainQueue')
      .toStrictEqual(['B waiting in pending'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'fixture: B item in outboundQueue')
      .toStrictEqual(['B waiting in outbound'])
    seedDescriptorForChatA()
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
    expect(screen.queryByText(/unsent message/i), 'a message for another chat is not counted for chat A').toBeNull()
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(apiMocks.deleteSession).toHaveBeenCalledWith(CHAT_A)
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'chat B\'s pending message is not removed')
      .toStrictEqual(['B waiting in pending'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'chat B\'s outbound message is not removed')
      .toStrictEqual(['B waiting in outbound'])
  })

  it('guard: dialog says nothing for an unconfirmed new chat\'s waiting message and a successful delete removes nothing of it', async () => {
    connectSender()
    setOffline()
    let newChatKey = ''
    act(() => { newChatKey = enterNewChat(WORKSPACE_ID, 'mia') })
    queueWithComposer('waiting for the new chat')
    const item = queuedObject('waiting for the new chat')
    expect(item?.submission?.origin, 'fixture: the waiting message belongs to the unconfirmed new chat key')
      .toMatchObject({ kind: 'new_chat', new_chat_key: newChatKey })
    expect(item?.targetSessionId, 'fixture: a new chat\'s waiting message has no target session id').toBeUndefined()
    expect(queueContents(useChatStore.getState().outboundQueue), 'fixture: the new chat message waits in outboundQueue')
      .toStrictEqual(['waiting for the new chat'])
    seedDescriptorForChatA()
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
    expect(screen.queryByText(/unsent message/i), 'an unconfirmed new chat\'s message is not counted for chat A').toBeNull()
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(apiMocks.deleteSession).toHaveBeenCalledWith(CHAT_A)
    expect(queueContents(useChatStore.getState().outboundQueue), 'the new chat\'s waiting message is not removed')
      .toStrictEqual(['waiting for the new chat'])
  })

  it('after a successful delete the beforeunload warning no longer fires because of this chat', async () => {
    connectSender()
    openChat(CHAT_A)
    setOffline()
    queueWithComposer('A pending warning')
    act(() => { useChatStore.getState().drainOutboundQueue() })
    queueWithSendMessage('A outbound warning')
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'fixture: A item in pendingDrainQueue')
      .toStrictEqual(['A pending warning'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'fixture: A item in outboundQueue')
      .toStrictEqual(['A outbound warning'])
    expect(hasUnsavedInput(), 'fixture: only the queued messages can trigger the leave warning').toBe(false)
    expect(beforeUnloadWasPrevented(), 'fixture: the queued messages make the browser warn before unload').toBe(true)
    seedDescriptorForChatA()
    renderScreen()

    await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(beforeUnloadWasPrevented(), 'no leave warning remains after chat A\'s waiting messages are removed').toBe(false)
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'pendingDrainQueue is empty after deleting chat A').toStrictEqual([])
    expect(queueContents(useChatStore.getState().outboundQueue), 'outboundQueue is empty after deleting chat A').toStrictEqual([])
  })

  it('(d) after a successful delete a Not sent row of the chat becomes kind deleted', async () => {
    createUnsentNotSentRowForChatA()
    openChat(CHAT_B)
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = userEvent.setup()

    // Positive control before the delete: the page behind an open modal is
    // aria-hidden by Radix, so close the search window the way a person does
    // and find the Not sent row's "Open" button by the very query used below
    // for its absence. This proves that query can fail.
    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const noticeBefore = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(noticeBefore).queryByRole('button', { name: 'Open' }),
      'positive control: the Not sent row offers Open before the delete').not.toBeNull())

    // Open the search window again through the same store action the sidebar
    // uses, then delete chat A.
    act(() => { useUiStore.getState().openSearchModal() })
    await waitForDeleteButtonForChatA()
    await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const unsent = useDraftStore.getState().unsent
    expect(unsent, 'spec rule 5: the row is kept, not deleted').toHaveLength(1)
    expect(unsent[0], 'spec rule 5: the row gets the existing kind deleted').toMatchObject({
      kind: 'deleted', key: CHAT_A, text: UNSENT_TEXT,
    })
    // Close the search window again the way a person does, wait until it is
    // gone, and only then look for the row's buttons on the page behind it.
    await user.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    expect(within(notice).queryByText('This chat no longer exists'), 'the row says the chat no longer exists').not.toBeNull()
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Move text here' }),
      'the Deleted chat row offers Move text here').not.toBeNull())
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Copy' }),
      'the Deleted chat row offers Copy').not.toBeNull())
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Discard' }),
      'the Deleted chat row offers Discard').not.toBeNull())
    expect(within(notice).queryByRole('button', { name: 'Open' }),
      'the Deleted chat row no longer offers Open to the gone chat').toBeNull()
  })

  it('guard: (d) a failed delete leaves the Not sent row unchanged', async () => {
    createUnsentNotSentRowForChatA()
    const unsentBefore = [...useDraftStore.getState().unsent]
    apiMocks.deleteSession.mockRejectedValue(new Error('Delete failed'))
    seedDescriptorForChatA()
    renderScreen()

    await deleteChatAThroughModal()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Delete failed')
    expect(useDraftStore.getState().unsent, 'spec rule 5 / rule 3: the Not sent row is unchanged after a failed delete')
      .toEqual(unsentBefore)
    expect(useDraftStore.getState().unsent[0]?.kind, 'the row keeps kind not_sent after a failed delete').toBe('not_sent')
  })
})

describe('#1832 review coverage: late returns and new chats when a chat is deleted', () => {
  async function seedUploadInFlight() {
    const sender = connectSender()
    openChat(CHAT_A)
    setDraftText(CHAT_A, UPLOAD_TEXT)
    addDraftFiles(CHAT_A, [new File(['attachment body'], 'note.txt', { type: 'text/plain' })])
    expect(getDraft(CHAT_A).files, 'fixture: chat A draft holds one local file').toHaveLength(1)
    setOffline()
    act(() => { expect(submitDraft()).toBe(true) })
    await waitFor(() => expect(queueContents(useChatStore.getState().outboundQueue),
      'fixture: file message waits in outboundQueue').toStrictEqual([UPLOAD_TEXT]))
    const queued = queuedObject(UPLOAD_TEXT)
    expect(queued?.submission?.files?.[0]?.kind, 'fixture: queued attachment is still a local file').toBe('local')
    expect(getDraft(CHAT_A).text, 'fixture: submit cleared the draft text').toBe('')
    const upload = deferred<{ files: Array<{ name: string; path: string; size: number; content_type: string; ref: string }> }>()
    apiMocks.uploadFiles.mockReturnValue(upload.promise)
    act(() => { useConnectionStore.getState().setConnected(true) })
    act(() => { useChatStore.getState().drainOutboundQueue() })
    await waitFor(() => expect(apiMocks.uploadFiles, 'fixture: the drain started the file upload').toHaveBeenCalledTimes(1))
    expect(useChatStore.getState().pendingDrainQueue, 'fixture: item already taken out of pendingDrainQueue').toStrictEqual([])
    expect(useChatStore.getState().outboundQueue, 'fixture: outboundQueue empty while uploading').toStrictEqual([])
    expect(sentMessageContents(sender), 'fixture: nothing sent while the file uploads').toStrictEqual([])
    return { sender, upload }
  }

  async function finishUploadAndCheckDeletedRow(
    sender: { send: ReturnType<typeof vi.fn> },
    user: ReturnType<typeof userEvent.setup>,
  ) {
    expect(apiMocks.uploadFiles, 'the upload was started once').toHaveBeenCalledTimes(1)
    await waitFor(() => expect(useDraftStore.getState().unsent,
      'the late restore leaves exactly one Deleted chat row').toHaveLength(1))
    const unsent = useDraftStore.getState().unsent
    expect(unsent[0], 'the late restore is the Deleted chat row with the text').toMatchObject({
      kind: 'deleted', key: CHAT_A, text: UPLOAD_TEXT,
    })
    expect(sentMessageContents(sender), 'nothing of the deleted chat\'s message was sent').toStrictEqual([])
    expect(hasDraftInput(getDraft(CHAT_A)), 'nothing of it is left in a hidden draft of the deleted chat').toBe(false)
    expect(getDraft(CHAT_A), 'the deleted chat\'s draft is empty').toMatchObject({ text: '', files: [], libraryPicks: [] })
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    expect(within(notice).queryAllByText('Deleted chat'), 'exactly one Deleted chat row is shown').toHaveLength(1)
    expect(within(notice).queryByText(UPLOAD_TEXT), 'the Deleted chat row carries the message text').not.toBeNull()
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Move text here' }),
      'the Deleted chat row offers Move text here').not.toBeNull())
    expect(within(notice).queryByRole('button', { name: 'Open' }),
      'the Deleted chat row has no Open button').toBeNull()
  }

  it('counts and removes a message queued offline in a new chat after that chat gets its saved id', async () => {
    connectSender()
    let newChatKey = ''
    act(() => { newChatKey = enterNewChat(WORKSPACE_ID, 'mia') })
    const firstClientId = 'client-first-new-chat'
    act(() => { useChatStore.getState().sendMessage('first message of the new chat', { clientMessageId: firstClientId }) })
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId,
      'fixture: the first send of the new chat is pending').toBe(firstClientId)
    setOffline()
    queueWithComposer('queued in pending under new chat')
    act(() => { useChatStore.getState().drainOutboundQueue() })
    queueWithComposer('queued in outbound under new chat')
    expect(queueContents(useChatStore.getState().pendingDrainQueue),
      'fixture: one message queued offline for the new chat is in pendingDrainQueue')
      .toStrictEqual(['queued in pending under new chat'])
    expect(queueContents(useChatStore.getState().outboundQueue),
      'fixture: one message queued offline for the new chat is in outboundQueue')
      .toStrictEqual(['queued in outbound under new chat'])
    const pendingItem = queuedObject('queued in pending under new chat')
    expect(pendingItem?.targetSessionId, 'fixture: the new chat item has no targetSessionId').toBeUndefined()
    expect(pendingItem?.submission?.origin, 'fixture: the new chat item remembers its new chat key')
      .toMatchObject({ kind: 'new_chat', new_chat_key: newChatKey })

    // Confirm the new chat while another chat is open (background confirmation):
    // the alias K -> S is written, neither queue is drained.
    openChat(CHAT_B)
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'session_started', session_id: CHAT_A, client_message_id: firstClientId, agent_id: 'mia',
      })
    })
    expect(getPendingFirstSend(useChatStore.getState()), 'fixture: the new chat is confirmed').toBeNull()
    expect(useDraftStore.getState().aliasByKey[newChatKey], 'fixture: the new-chat key K is aliased to saved chat A')
      .toBe(CHAT_A)
    expect(queueContents(useChatStore.getState().pendingDrainQueue),
      'fixture: pending item stays queued after confirmation')
      .toStrictEqual(['queued in pending under new chat'])
    expect(queueContents(useChatStore.getState().outboundQueue),
      'fixture: outbound item stays queued after confirmation')
      .toStrictEqual(['queued in outbound under new chat'])
    seedDescriptorForChatA()
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
    expect(screen.queryByText(SENTENCE_TWO),
      'the dialog counts both aliased messages, one in each queue').not.toBeNull()
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(apiMocks.deleteSession).toHaveBeenCalledWith(CHAT_A)
    expect(useChatStore.getState().pendingDrainQueue, 'both aliased messages are gone from pendingDrainQueue').toStrictEqual([])
    expect(useChatStore.getState().outboundQueue, 'both aliased messages are gone from outboundQueue').toStrictEqual([])
  })

  it('turns an uncertain redirect row made in a new chat before its saved id into Deleted chat when the saved chat is deleted', async () => {
    const { socket } = openRealWsConnection()
    let newChatKey = ''
    act(() => { newChatKey = enterNewChat(WORKSPACE_ID, 'mia') })
    const firstClientId = 'client-first-before-redirect'
    act(() => { useChatStore.getState().sendMessage('first message before redirect', { clientMessageId: firstClientId }) })
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId, 'fixture: the first send is pending')
      .toBe(firstClientId)
    const redirectText = '/stop-redirect do the other thing'
    let accepted = false
    act(() => {
      accepted = sendTypedRedirect('do the other thing', { text: redirectText, originKey: newChatKey })
    })
    expect(accepted, 'fixture: the redirect was handed to the real connection').toBe(true)
    const record = Object.values(useDraftStore.getState().commands).find((command) => command.text === redirectText)
    expect(record, 'fixture: a command record exists for the redirect').toMatchObject({
      kind: 'redirect', originKey: newChatKey, text: redirectText, state: 'sent',
    })

    act(() => {
      useChatStore.getState().handleFrame({
        type: 'session_started', session_id: CHAT_A, client_message_id: firstClientId, agent_id: 'mia',
      })
    })
    expect(getPendingFirstSend(useChatStore.getState()), 'fixture: the first send is confirmed').toBeNull()
    expect(useDraftStore.getState().aliasByKey[newChatKey], 'fixture: the new-chat key K is aliased to chat A')
      .toBe(CHAT_A)
    expect(Object.values(useDraftStore.getState().commands).find((command) => command.text === redirectText)?.state,
      'fixture: the command is still sent before the close').toBe('sent')

    act(() => { socket.close(4008, 'connection lost') })
    await waitFor(() => expect(useDraftStore.getState().unsent,
      'fixture: closing the connection made one uncertain row').toHaveLength(1))
    expect(useDraftStore.getState().unsent[0], 'fixture: the uncertain row keeps the new chat key K and the text')
      .toMatchObject({ kind: 'uncertain', key: newChatKey, text: redirectText })
    act(() => { liveConnection?.disconnect(); liveConnection = null })

    openChat(CHAT_B)
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const unsent = useDraftStore.getState().unsent
    expect(unsent, 'spec rule 5: the row is kept, not deleted').toHaveLength(1)
    expect(unsent[0], 'the uncertain row of the saved chat becomes kind deleted through the K -> A alias')
      .toMatchObject({ kind: 'deleted', text: redirectText })
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows Deleted chat for the converted uncertain row').not.toBeNull())
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Move text here' }),
      'the Deleted chat row offers Move text here').not.toBeNull())
    expect(within(notice).queryByRole('button', { name: 'Open' }),
      'the Deleted chat row has no Open button to the gone chat').toBeNull()
  })

  it('an upload that succeeds after the delete leaves one Deleted chat row, sends nothing and leaves no hidden draft', async () => {
    const { sender, upload } = await seedUploadInFlight()
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())
    expect(apiMocks.uploadFiles, 'fixture: the delete succeeded before the upload ended').toHaveBeenCalledTimes(1)
    expect(useDraftStore.getState().unsent, 'fixture: nothing restored before the upload ends').toStrictEqual([])

    await act(async () => {
      upload.resolve({
        files: [{ name: 'note.txt', path: 'uploads/chat-a/note.txt', size: 15, content_type: 'text/plain', ref: `media://workspace/${WORKSPACE_ID}/note` }],
      })
    })
    await finishUploadAndCheckDeletedRow(sender, user)
  })

  it('an upload that fails after the delete leaves one Deleted chat row, sends nothing and leaves no hidden draft', async () => {
    const { sender, upload } = await seedUploadInFlight()
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())
    expect(apiMocks.uploadFiles, 'fixture: the delete succeeded before the upload ended').toHaveBeenCalledTimes(1)
    expect(useDraftStore.getState().unsent, 'fixture: nothing restored before the upload ends').toStrictEqual([])

    await act(async () => { upload.reject(new Error('upload failed')) })
    await finishUploadAndCheckDeletedRow(sender, user)
  })
})

describe('#1832 review coverage: text in the message box when a chat is deleted', () => {
  async function deleteTypedDraftOfChatA(text: string) {
    openChat(CHAT_B)
    setDraftText(CHAT_A, text)
    expect(getDraft(CHAT_A).text, 'fixture: chat A message box holds the typed text').toBe(text)
    expect(getDraft(CHAT_B).text, 'fixture: chat B message box is empty').toBe('')
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())
    return user
  }

  it('guard: when the delete of chat A fails, its typed draft stays in the box and no Deleted chat row appears', async () => {
    openChat(CHAT_A)
    setDraftText(CHAT_A, DRAFT_TEXT)
    expect(getDraft(CHAT_A).text, 'fixture: chat A message box holds the typed text').toBe(DRAFT_TEXT)
    expect(useDraftStore.getState().unsent, 'fixture: no row exists before the delete').toStrictEqual([])
    apiMocks.deleteSession.mockRejectedValue(new Error('Delete failed'))
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })

    await deleteChatAThroughModal()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Delete failed')
    expect(getDraft(CHAT_A).text, 'the typed text stays in the message box of chat A').toBe(DRAFT_TEXT)
    expect(useDraftStore.getState().unsent, 'no Deleted chat row appears for a failed delete').toStrictEqual([])
  })

  it('guard: an empty message box in chat A leaves no Deleted chat row when chat A is deleted', async () => {
    openChat(CHAT_A)
    expect(hasDraftInput(getDraft(CHAT_A)), 'fixture: chat A message box is empty').toBe(false)
    expect(useDraftStore.getState().unsent, 'fixture: no row exists before the delete').toStrictEqual([])
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(useDraftStore.getState().unsent, 'no Deleted chat row is made for an empty message box').toStrictEqual([])
    await closeSearchWindow(user)
    expect(within(screen.getByTestId('unsent-notice')).queryByText('Deleted chat'),
      'the notice shows no Deleted chat row').toBeNull()
  })

  it('turns a typed draft with an attached file into a Deleted chat row that keeps the file', async () => {
    openChat(CHAT_A)
    setDraftText(CHAT_A, DRAFT_WITH_FILE_TEXT)
    addDraftFiles(CHAT_A, [new File(['attachment body'], 'notes.txt', { type: 'text/plain' })])
    const draftFiles = getDraft(CHAT_A).files
    expect(draftFiles, 'fixture: chat A draft has one attached file').toHaveLength(1)
    expect(draftFiles[0].kind === 'local' ? draftFiles[0].file.name : draftFiles[0].name,
      'fixture: attached file name').toBe('notes.txt')
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const unsent = useDraftStore.getState().unsent
    expect(unsent, 'the typed draft with its file becomes one Deleted chat row').toHaveLength(1)
    expect(unsent[0], 'the row is kind deleted with the draft text').toMatchObject({
      kind: 'deleted', key: CHAT_A, text: DRAFT_WITH_FILE_TEXT,
    })
    expect(unsent[0].files, 'the attached file travels with the row as it does in Not sent rows').toHaveLength(1)
    const keptFile = unsent[0].files[0]
    expect(keptFile.kind === 'local' ? keptFile.file.name : keptFile.name, 'the row keeps the attached file')
      .toBe('notes.txt')
    expect(hasDraftInput(getDraft(CHAT_A)), 'the deleted chat draft is cleared after its content becomes the row').toBe(false)
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    expect(within(notice).queryByText(DRAFT_WITH_FILE_TEXT), 'the row shows the typed text').not.toBeNull()
  })

  it('once the Deleted chat row of a typed draft is discarded, the browser no longer warns on leaving because of it', async () => {
    const user = await deleteTypedDraftOfChatA(DRAFT_TEXT)
    expect(useDraftStore.getState().unsent, 'the typed draft became one Deleted chat row').toHaveLength(1)
    expect(useDraftStore.getState().unsent[0], 'the row has the deleted kind and the typed text').toMatchObject({
      kind: 'deleted', key: CHAT_A, text: DRAFT_TEXT,
    })
    expect(getDraft(CHAT_A).text, 'chat A draft is cleared after the delete').toBe('')
    expect(beforeUnloadWasPrevented(), 'fixture: the Deleted chat row makes the browser warn before unload').toBe(true)
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Discard' }),
      'the Deleted chat row offers Discard').not.toBeNull())
    await user.click(within(notice).getByRole('button', { name: 'Discard' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Discard' }))
    await waitFor(() => expect(useDraftStore.getState().unsent, 'the row is gone after Discard').toStrictEqual([]))
    expect(hasUnsavedInput(), 'no unsent row or draft remains').toBe(false)
    expect(beforeUnloadWasPrevented(), 'no leave warning remains after discarding the Deleted chat row').toBe(false)
  })

  it('once the text of the Deleted chat row is moved with Move text here, only the open chat box warns until emptied', async () => {
    const user = await deleteTypedDraftOfChatA(DRAFT_TEXT)
    expect(useDraftStore.getState().unsent, 'the typed draft became one Deleted chat row').toHaveLength(1)
    expect(useDraftStore.getState().unsent[0], 'the row has the deleted kind and the typed text').toMatchObject({
      kind: 'deleted', key: CHAT_A, text: DRAFT_TEXT,
    })
    expect(getDraft(CHAT_A).text, 'chat A draft is cleared after the delete').toBe('')
    expect(getDraft(CHAT_B).text, 'fixture: chat B message box starts empty').toBe('')
    expect(beforeUnloadWasPrevented(), 'fixture: the Deleted chat row makes the browser warn before unload').toBe(true)
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Move text here' }),
      'the Deleted chat row offers Move text here').not.toBeNull())
    await user.click(within(notice).getByRole('button', { name: 'Move text here' }))
    await waitFor(() => expect(useDraftStore.getState().unsent, 'the row is gone after Move text here').toStrictEqual([]))
    expect(getDraft(CHAT_B).text, 'the text stands in the box of the open chat').toBe(DRAFT_TEXT)
    expect(beforeUnloadWasPrevented(), 'the open chat box warns for its own reason').toBe(true)
    act(() => { setDraftText(CHAT_B, '') })
    expect(getDraft(CHAT_B).text, 'fixture: the open chat box is emptied').toBe('')
    expect(beforeUnloadWasPrevented(), 'no leave warning remains once the open chat box is empty').toBe(false)
  })

  it('guard: a legacy plain-text queue entry with no chat stays where it is when chat A is deleted', async () => {
    connectSender()
    openChat(CHAT_A)
    setOffline()
    queueWithComposer('A message to delete')
    act(() => {
      useChatStore.setState((state) => ({
        pendingDrainQueue: ['legacy pending text'],
        outboundQueue: [...state.outboundQueue, 'legacy outbound text'],
      }))
    })
    expect(useChatStore.getState().pendingDrainQueue, 'fixture: legacy string in pendingDrainQueue')
      .toStrictEqual(['legacy pending text'])
    expect(queueContents(useChatStore.getState().outboundQueue),
      'fixture: legacy string and real A message in outboundQueue')
      .toStrictEqual(['A message to delete', 'legacy outbound text'])
    seedDescriptorForChatA()
    renderScreen()

    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
    expect(screen.queryByText(SENTENCE_ONE),
      'the dialog counts only the one real message, never the legacy strings').not.toBeNull()
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(useChatStore.getState().pendingDrainQueue, 'the legacy pending string stays where it was')
      .toStrictEqual(['legacy pending text'])
    expect(queueContents(useChatStore.getState().outboundQueue),
      'the legacy outbound string stays and the real A message is gone')
      .toStrictEqual(['legacy outbound text'])
  })

  it('guard: a draft in chat B is unchanged when chat A is deleted', async () => {
    openChat(CHAT_B)
    setDraftText(CHAT_B, 'typed in chat B')
    addDraftFiles(CHAT_B, [new File(['keep me'], 'keep.txt', { type: 'text/plain' })])
    const beforeFiles = getDraft(CHAT_B).files.map((file) => ({
      kind: file.kind, name: file.kind === 'local' ? file.file.name : file.name,
    }))
    expect(getDraft(CHAT_B).text, 'fixture: chat B draft has text').toBe('typed in chat B')
    expect(beforeFiles, 'fixture: chat B draft has its attached file').toStrictEqual([{ kind: 'local', name: 'keep.txt' }])
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const afterDraft = getDraft(CHAT_B)
    expect(afterDraft.text, 'chat B draft text is unchanged').toBe('typed in chat B')
    expect(afterDraft.files.map((file) => ({
      kind: file.kind, name: file.kind === 'local' ? file.file.name : file.name,
    })), 'chat B draft files are unchanged').toStrictEqual(beforeFiles)
    expect(afterDraft.libraryPicks, 'chat B draft library picks are unchanged').toStrictEqual([])
    expect(useDraftStore.getState().unsent, 'no row was made for chat B\'s draft').toStrictEqual([])
  })
})

describe('#1832 review coverage: other chats, Cancel and a refused delete', () => {
  it('guard: another chat\'s Not sent row keeps its kind and its Open button when chat A is deleted', async () => {
    createUnsentNotSentRowFor(CHAT_A, UNSENT_TEXT, CHAT_B)
    createUnsentNotSentRowFor(CHAT_B, OTHER_CHAT_UNSENT_TEXT, CHAT_A)
    openChat(CHAT_A)
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const unsent = useDraftStore.getState().unsent
    const rowA = unsent.find((item) => item.text === UNSENT_TEXT)
    const rowB = unsent.find((item) => item.text === OTHER_CHAT_UNSENT_TEXT)
    expect(rowA, 'chat A\'s row becomes kind deleted').toMatchObject({ kind: 'deleted', text: UNSENT_TEXT })
    expect(rowB, 'chat B\'s row keeps kind not_sent').toMatchObject({
      kind: 'not_sent', key: CHAT_B, text: OTHER_CHAT_UNSENT_TEXT,
    })
    await closeSearchWindow(user)
    const notice = screen.getByTestId('unsent-notice')
    const toggle = within(notice).getByRole('button', { name: /not sent/ })
    await user.click(toggle)
    await waitFor(() => expect(within(notice).queryAllByText('Deleted chat').length,
      'chat A\'s row shows as Deleted chat').toBeGreaterThan(0))
    expect(within(notice).queryByText(OTHER_CHAT_UNSENT_TEXT), 'chat B\'s row is still listed').not.toBeNull()
    expect(within(notice).queryAllByRole('button', { name: 'Open' }),
      'chat B keeps its Open button and the deleted chat has none').toHaveLength(1)
  })

  it('guard: Cancel on the delete question asks the server nothing and changes neither queue nor the Not sent row', async () => {
    createUnsentNotSentRowForChatA()
    setOffline()
    openChat(CHAT_A)
    queueWithComposer('A cancel pending')
    act(() => { useChatStore.getState().drainOutboundQueue() })
    queueWithComposer('A cancel outbound')
    expect(queueContents(useChatStore.getState().pendingDrainQueue), 'fixture: A item in pendingDrainQueue')
      .toStrictEqual(['A cancel pending'])
    expect(queueContents(useChatStore.getState().outboundQueue), 'fixture: A item in outboundQueue')
      .toStrictEqual(['A cancel outbound'])
    const queuesBefore = {
      pending: [...useChatStore.getState().pendingDrainQueue],
      outbound: [...useChatStore.getState().outboundQueue],
    }
    const unsentBefore = [...useDraftStore.getState().unsent]
    seedDescriptorForChatA()
    renderScreen()
    await waitForDeleteButtonForChatA()
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: `Delete ${TITLE_A}` }))
    expect(screen.getByText(`Delete "${TITLE_A}"?`)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    expect(screen.queryByText(`Delete "${TITLE_A}"?`), 'the delete question is gone after Cancel').toBeNull()
    expect(apiMocks.deleteSession, 'Cancel never asked the server to delete').not.toHaveBeenCalled()
    expect(useChatStore.getState().pendingDrainQueue, 'pendingDrainQueue is unchanged after Cancel')
      .toEqual(queuesBefore.pending)
    expect(useChatStore.getState().outboundQueue, 'outboundQueue is unchanged after Cancel')
      .toEqual(queuesBefore.outbound)
    expect(useDraftStore.getState().unsent, 'the Not sent row is unchanged after Cancel').toEqual(unsentBefore)
  })

  it('guard: a delete refused with an error that carries no message shows the app\'s own Delete failed toast', async () => {
    apiMocks.deleteSession.mockRejectedValue(null)
    seedDescriptorForChatA()
    renderScreen()
    await deleteChatAThroughModal()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Delete failed')
    expect(apiMocks.deleteSession).toHaveBeenCalledWith(CHAT_A)
  })
})

describe('#1832 review coverage: a pending first message when its chat is deleted', () => {
  // Point 12 (lead, 2 January 2027): a pending first message (checking_chat or
  // check_failed) of a brand new chat whose saved chat already exists and is
  // listed must become one Deleted chat row on a successful delete, leaving no
  // pending record and no Open / Open and send action.
  function createPendingFirstMessageInSavedChat(
    state: 'checking_chat' | 'check_failed',
    chatId: string,
    text: string,
    clientId: string,
  ) {
    const sender = connectSender()
    let newChatKey = ''
    act(() => { newChatKey = enterNewChat(WORKSPACE_ID, 'mia') })
    act(() => { useChatStore.getState().sendMessage(text, { clientMessageId: clientId }) })
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId,
      'fixture: the first send of the new chat is pending').toBe(clientId)
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'session_started', session_id: chatId, client_message_id: clientId, recovered: true,
      })
    })
    expect(useChatStore.getState().pendingFirstSend, 'fixture: the recovered first send is checking_chat')
      .toMatchObject({ clientMessageId: clientId, sessionId: chatId, status: 'checking_chat' })
    expect(useChatStore.getState().sessionsById[chatId]?.messagesById[clientId]?.content,
      'fixture: the saved chat exists and holds the pending first message').toBe(text)
    if (state === 'check_failed') {
      act(() => {
        useChatStore.getState().handleFrame({
          type: 'error', message: 'Could not check this chat', session_id: chatId,
        })
      })
      expect(useChatStore.getState().pendingFirstSend, 'fixture: the pending first send is check_failed')
        .toMatchObject({ clientMessageId: clientId, sessionId: chatId, status: 'check_failed' })
    }
    return { sender, newChatKey, clientId }
  }

  async function deleteChatWithPendingFirstMessage(state: 'checking_chat' | 'check_failed') {
    const text = state === 'checking_chat'
      ? 'Pending first message while checking the chat'
      : 'Pending first message after the check failed'
    const clientId = `pending-first-${state}`
    const { sender } = createPendingFirstMessageInSavedChat(state, CHAT_A, text, clientId)
    openChat(CHAT_B)
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId,
      'fixture: the pending first message is still live while another chat is open').toBe(clientId)
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })
    const user = userEvent.setup()
    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument())
    await closeSearchWindow(user)
    const noticeBefore = screen.getByTestId('unsent-notice')
    const expectedBeforeAction = state === 'checking_chat' ? 'Open' : 'Open and send'
    await waitFor(() => expect(within(noticeBefore).queryByRole('button', { name: expectedBeforeAction }),
      `positive control: the pending first message offers ${expectedBeforeAction} before the delete`).not.toBeNull())

    act(() => { useUiStore.getState().openSearchModal() })
    await waitForDeleteButtonForChatA()
    const sentBeforeDelete = sentMessageContents(sender)
    const deleteUser = await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    const unsent = useDraftStore.getState().unsent
    expect(unsent, 'the pending first message becomes exactly one Deleted chat row').toHaveLength(1)
    expect(unsent[0], 'the Deleted chat row carries the pending first message text').toMatchObject({
      kind: 'deleted', key: CHAT_A, text,
    })
    expect(useChatStore.getState().pendingFirstSend, 'the pending first-send record is gone').toBeNull()
    expect(getPendingFirstSend(useChatStore.getState()), 'no pending first send remains').toBeNull()
    expect(sentMessageContents(sender), 'nothing new was sent when the chat was deleted').toStrictEqual(sentBeforeDelete)
    const framesToDeletedChat = sender.send.mock.calls
      .map(([frame]) => frame as { type?: string; session_id?: string })
      .filter((frame) => frame.type === 'message' && frame.session_id === CHAT_A)
    expect(framesToDeletedChat, 'nothing can be sent to the deleted chat').toStrictEqual([])

    await closeSearchWindow(deleteUser)
    const notice = screen.getByTestId('unsent-notice')
    await waitFor(() => expect(within(notice).queryByText('Deleted chat'),
      'the notice shows the Deleted chat row').not.toBeNull())
    expect(within(notice).queryAllByText('Deleted chat'), 'exactly one Deleted chat row is shown').toHaveLength(1)
    expect(within(notice).queryByText(text), 'the Deleted chat row shows the first message text').not.toBeNull()
    await waitFor(() => expect(within(notice).queryByRole('button', { name: 'Move text here' }),
      'the Deleted chat row offers Move text here').not.toBeNull())
    expect(within(notice).queryByRole('button', { name: 'Copy' }),
      'the Deleted chat row offers Copy').not.toBeNull()
    expect(within(notice).queryByRole('button', { name: 'Discard' }),
      'the Deleted chat row offers Discard').not.toBeNull()
    expect(within(notice).queryByRole('button', { name: 'Open' }),
      'no Open button is left for the deleted chat').toBeNull()
    expect(within(notice).queryByRole('button', { name: 'Open and send' }),
      'no Open and send button is left for the deleted chat').toBeNull()
  }

  it('a pending first message in checking_chat becomes one Deleted chat row and leaves no pending record when its chat is deleted', async () => {
    await deleteChatWithPendingFirstMessage('checking_chat')
  })

  it('a pending first message in check_failed becomes one Deleted chat row and leaves no pending record when its chat is deleted', async () => {
    await deleteChatWithPendingFirstMessage('check_failed')
  })

  it.each(['checking_chat', 'check_failed'] as const)(
    'guard: a failed delete leaves a %s pending first message as it was',
    async (state) => {
      const text = `Pending first message kept after a failed delete (${state})`
      const clientId = `keep-pending-${state}`
      createPendingFirstMessageInSavedChat(state, CHAT_A, text, clientId)
      const pendingBefore = useChatStore.getState().pendingFirstSend
      expect(pendingBefore, 'fixture: the pending record exists before the failed delete').not.toBeNull()
      apiMocks.deleteSession.mockRejectedValue(new Error('Delete failed'))
      seedDescriptorForChatA()
      renderScreen({ withNotice: true })

      await deleteChatAThroughModal()
      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent('Delete failed')
      expect(useChatStore.getState().pendingFirstSend,
        'the pending first message record is left as it was').toEqual(pendingBefore)
      expect(getPendingFirstSend(useChatStore.getState()), 'the pending first message is still live').toMatchObject({
        clientMessageId: clientId, sessionId: CHAT_A, status: state,
      })
      expect(useDraftStore.getState().unsent, 'no Deleted chat row is made for a failed delete').toStrictEqual([])
    },
  )

  it('guard: a pending first message of another chat stays untouched when chat A is deleted', async () => {
    const text = 'Pending first message in chat B'
    const clientId = 'pending-chat-b'
    createPendingFirstMessageInSavedChat('checking_chat', CHAT_B, text, clientId)
    const pendingBefore = useChatStore.getState().pendingFirstSend
    expect(pendingBefore, 'fixture: chat B has a pending first message').toMatchObject({
      clientMessageId: clientId, sessionId: CHAT_B, status: 'checking_chat',
    })
    seedDescriptorForChatA()
    renderScreen({ withNotice: true })

    await deleteChatAThroughModal()
    await waitFor(() => expect(useSessionStore.getState().sessionByWorkspace[WORKSPACE_ID]).toBeNull())

    expect(useChatStore.getState().pendingFirstSend,
      'chat B\'s pending first message is untouched').toEqual(pendingBefore)
    expect(getPendingFirstSend(useChatStore.getState())?.clientMessageId,
      'chat B\'s pending first message is still live').toBe(clientId)
    expect(useDraftStore.getState().unsent,
      'deleting chat A made no row for chat B\'s pending first message').toStrictEqual([])
  })
})
