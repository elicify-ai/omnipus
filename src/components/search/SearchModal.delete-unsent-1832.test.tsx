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
// invalidate), the real SessionRow dialog, the real ToastContainer, the real
// UnsentNotice, and the real beforeunload listener in lib/bound-send.ts.
// Replaced edges: the socket sender (send-only stand-in recording frames) and
// the REST calls in '@/lib/api' (network). Router/navigation is stubbed only
// so SearchModal can render without a router.
import { act } from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ToastContainer } from '@/components/ui/toast-container'
import { UnsentNotice } from '@/components/chat/composer/UnsentNotice'
import { queryClient as sharedQueryClient } from '@/lib/queryClient'
import { submitText } from '@/lib/bound-send'
import type { Agent, Session, Workspace } from '@/lib/api'
import type { WsConnection } from '@/lib/ws'
import { useChatStore } from '@/store/chat'
import { hasUnsavedInput, useDraftStore } from '@/store/chat/drafts'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { enterNewChat } from '@/store/session/newChatKey'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { SearchModal } from './SearchModal'

beforeAll(() => {
  if (!Element.prototype.scrollIntoView) Element.prototype.scrollIntoView = () => {}
})

const mockSelectSession = vi.fn()
vi.mock('@/components/chat/useSelectSession', () => ({
  useSelectSession: () => mockSelectSession,
}))

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

const apiMocks = vi.hoisted(() => ({
  fetchAgents: vi.fn(),
  fetchSessions: vi.fn(),
  fetchWorkspaces: vi.fn(),
  fetchWorkspace: vi.fn(),
  deleteSession: vi.fn(),
  renameSession: vi.fn(),
  fetchSessionDetail: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: apiMocks.fetchAgents,
    fetchSessions: apiMocks.fetchSessions,
    fetchWorkspaces: apiMocks.fetchWorkspaces,
    fetchWorkspace: apiMocks.fetchWorkspace,
    deleteSession: apiMocks.deleteSession,
    renameSession: apiMocks.renameSession,
    fetchSessionDetail: apiMocks.fetchSessionDetail,
  }
})

const WORKSPACE_ID = 'w1'
const CHAT_A = 'chat-a'
const CHAT_B = 'chat-b'
const TITLE_A = 'Chat A'
const TITLE_B = 'Chat B'
const UNSENT_TEXT = 'Text that was not sent'

// Exact strings required by spec rule 4.
const SENTENCE_TWO = 'It has 2 unsent messages. They will be deleted too.'
const SENTENCE_ONE = 'It has 1 unsent message. It will be deleted too.'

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
  apiMocks.deleteSession.mockReset().mockResolvedValue({ success: true })
  apiMocks.renameSession.mockReset()
  apiMocks.fetchSessionDetail.mockReset()
  mockSelectSession.mockClear()
  mockNavigate.mockClear()
})

afterEach(() => {
  cleanup()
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
      <SearchModal />
      <ToastContainer />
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

/** Create a "Not sent" row for chat A through the real refusal path. */
function createUnsentNotSentRowForChatA() {
  const sender = connectSender()
  openChat(CHAT_A)
  queueWithComposer(UNSENT_TEXT)
  const messages = sender.send.mock.calls
    .map(([frame]) => frame as { type?: string; content?: string; client_message_id?: string })
    .filter((frame) => frame.type === 'message')
  const sentMessage = messages.find((frame) => frame.content === UNSENT_TEXT)
  expect(sentMessage?.client_message_id, 'fixture: the submitted message reached the socket with an id').toEqual(expect.any(String))
  act(() => {
    useChatStore.getState().handleFrame({
      type: 'send_refused',
      reason: 'wrong_chat',
      refused_frame: 'message',
      session_id: CHAT_B,
      origin: { kind: 'chat', session_id: CHAT_A },
      client_message_id: sentMessage!.client_message_id,
    })
  })
  const unsent = useDraftStore.getState().unsent
  expect(unsent, 'fixture: the refusal produced one Not sent row for chat A').toHaveLength(1)
  expect(unsent[0], 'fixture: the row is a Not sent row keyed to chat A').toMatchObject({
    kind: 'not_sent', key: CHAT_A, text: UNSENT_TEXT,
  })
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
