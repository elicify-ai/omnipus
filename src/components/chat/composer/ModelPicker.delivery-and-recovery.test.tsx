// Real chat screen, model and effort
// controls, composer, session lifecycle and browser storage. Only the HTTP and
// socket peers and unavailable jsdom facilities are substituted.
import { AssistantRuntimeProvider } from '@assistant-ui/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import { deferred, page } from '../../../../tests/chat-history-paging/fixtures'
import {
  agent, DEFAULT_MODEL, FIRST_CHOICE, LATEST_CHOICE, SESSION_A, SESSION_B, WORKSPACE_ID,
  installSessionReturnBrowser, installSessionReturnNetwork, providers, session,
} from '../../../../tests/session-return/fixtures'

const NEW_SESSION = 'model-box-file-or-first-send'
const OTHER_SESSION = 'model-box-third-saved-chat'
const PICK_KEY = 'omnipus.sessionModelChoice.v1'
const EFFORT_KEY = 'omnipus.sessionEffortChoice.v1'
const FILE_NAME = 'device-note.txt'
const FILE_TEXT = 'a note from this device'
const FILE_REF = 'media://workspace/session-return-workspace/device-note'
const FILE_UPLOAD = { files: [{
  name: FILE_NAME, path: `uploads/${NEW_SESSION}/${FILE_NAME}`, size: FILE_TEXT.length,
  content_type: 'text/plain', ref: FILE_REF,
}] }
const CONNECT_HINT = /connect a provider/i
const SELECT_HINT = /select a model/i
const GROUP = 'OpenRouter'
const MODEL_B = LATEST_CHOICE
const MODEL_A = DEFAULT_MODEL
const PICK_B = { model_name: MODEL_B, provider: 'openrouter' } as const
const PICK_A = { model_name: MODEL_A, provider: 'backup' } as const
const PICK_B_HIGH = { ...PICK_B, reasoning_effort: 'high' } as const
const PICK_A_LOW = { ...PICK_A, reasoning_effort: 'low' } as const
const HIGH_ONLY = { reasoning_effort: 'high' } as const
const LOW_ONLY = { reasoning_effort: 'low' } as const

type MessageFrame = Extract<ClientFrame, { type: 'message' }>
type ChoiceFields = Partial<Pick<NonNullable<MessageFrame['metadata']>, 'model_name' | 'provider' | 'reasoning_effort'>>
type ListReply = () => Response | Promise<Response>

async function loadApp() {
  const { ChatScreen } = await import('../ChatScreen')
  const { ToastContainer } = await import('@/components/ui/toast-container')
  const { useOmnipusRuntime } = await import('@/lib/omnipus-runtime')
  const { useChatStore } = await import('@/store/chat')
  const { useConnectionStore } = await import('@/store/connection')
  const { useSessionStore } = await import('@/store/session')
  const { enterNewChat } = await import('@/store/session/newChatKey')
  const { useWorkspacesStore } = await import('@/store/workspacesStore')
  const { fetchAgents, fetchProviders, fetchProvidersCatalog } = await import('@/lib/api')
  const { queryClient } = await import('@/lib/queryClient')
  return {
    ChatScreen, ToastContainer, useOmnipusRuntime, useChatStore, useConnectionStore, useSessionStore,
    enterNewChat, useWorkspacesStore, fetchAgents, fetchProviders, fetchProvidersCatalog, queryClient,
  }
}

type App = Awaited<ReturnType<typeof loadApp>>
let app: App
let mounted: ReturnType<typeof render> | undefined
let restoreBrowser: () => void
let unexpected: string[]
let agentsReply: ListReply
let providersReply: ListReply
let acceptSocket: boolean
let calls: Array<{ frame: MessageFrame; accepted: boolean }>
let listRequests: { agents: number; providers: number }
let createReply: Promise<Response> | undefined
let uploadReply: Promise<Response> | undefined
let creates: unknown[]
let uploads: Array<{ session: FormDataEntryValue | null; workspace: FormDataEntryValue | null; files: unknown[] }>

function okAgents() { return Response.json([agent]) }
function okProviders() { return Response.json(providers) }
function failedList() { return Response.json({ message: 'Fixture list unavailable' }, { status: 503 }) }

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  document.cookie = 'csrf=model-box-test-placeholder; path=/'
  restoreBrowser = installSessionReturnBrowser()
  // jsdom has no layout, so give the real list a viewport that can draw the
  // failed message. Leave the ResizeObserver shim available to the picker.
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')?.get
  const height = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')?.get
  if (!width || !height) throw new Error('The chat viewport fixture needs both layout accessors')
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.testid === 'virtualized-message-list' ? 800 : width.call(this)
  })
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
    return this.dataset.testid === 'virtualized-message-list' ? 600 : height.call(this)
  })
  calls = []
  listRequests = { agents: 0, providers: 0 }
  agentsReply = okAgents
  providersReply = okProviders
  acceptSocket = true
  createReply = undefined
  uploadReply = undefined
  creates = []
  uploads = []
  unexpected = installSessionReturnNetwork({ sessions: [SESSION_A, SESSION_B, NEW_SESSION, OTHER_SESSION].map((id) => session(id)) })
  const other = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'GET') {
      if (url.pathname === '/api/v1/agents') { listRequests.agents++; return agentsReply() }
      if (url.pathname === '/api/v1/providers') { listRequests.providers++; return providersReply() }
      if (url.pathname === '/api/v1/commands') return Response.json([{
        name: 'effort', label: '/effort', description: 'Set reasoning effort',
        delivery: 'client', available_while_streaming: false, argument_hint: '<level>',
      }])
      const history = /^\/api\/v1\/sessions\/([^/]+)\/messages$/.exec(url.pathname)
      if (history && [SESSION_A, SESSION_B, NEW_SESSION, OTHER_SESSION].includes(history[1])) {
        return Response.json(page([], { sessionId: history[1] }))
      }
    }
    if (method === 'POST' && url.pathname === '/api/v1/sessions') {
      creates.push(JSON.parse(String(init?.body)))
      return createReply ?? Response.json(session(NEW_SESSION), { status: 201 })
    }
    if (method === 'POST' && url.pathname === '/api/v1/upload') {
      const data = init?.body as FormData
      const files = data.getAll('files').map((file) => typeof file === 'string'
        ? file : { name: file.name, size: file.size, type: file.type })
      uploads.push({ session: data.get('session_id'), workspace: data.get('workspace_id'), files })
      return uploadReply ?? Response.json(FILE_UPLOAD)
    }
    return other(input, init)
  }))
})

afterEach(() => {
  cleanup()
  mounted = undefined
  app?.queryClient.clear()
  restoreBrowser()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; max-age=0; path=/'
  expect(unexpected, 'all backend requests use a declared contract fixture').toEqual([])
})

function setConnected(connected: boolean) {
  act(() => app.useConnectionStore.setState({ isConnected: connected, reconnectPhase: connected ? null : 'reconnecting' }))
}

async function openPage(chat: string | null, lists: { agents?: boolean; providers?: boolean } = {}) {
  mounted?.unmount()
  app?.queryClient.clear()
  const oldStore = app?.useChatStore
  vi.resetModules()
  app = await loadApp()
  expect(app.useChatStore, 'a page reload recreates the chat store').not.toBe(oldStore)
  const client = app.queryClient
  client.setDefaultOptions({ queries: { retry: false, staleTime: Infinity, gcTime: Infinity } })
  const transport = {
    send: (frame: ClientFrame) => {
      if (frame.type === 'message') calls.push({ frame: structuredClone(frame), accepted: acceptSocket })
      return acceptSocket
    },
    close: () => {},
    isConnected: true,
  } as unknown as WsConnection
  act(() => {
    app.useConnectionStore.setState({ connection: transport, isConnected: true })
    app.useWorkspacesStore.getState().setActiveWorkspaceId(WORKSPACE_ID)
    if (chat === null) app.enterNewChat(WORKSPACE_ID, agent.id, 'core')
    else app.useSessionStore.getState().setActiveSession(chat, agent.id, 'core')
  })
  await Promise.all([
    ...(lists.agents === false ? [] : [client.fetchQuery({ queryKey: ['agents'], queryFn: app.fetchAgents })]),
    ...(lists.providers === false ? [] : [client.fetchQuery({ queryKey: ['providers'], queryFn: app.fetchProviders })]),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: app.fetchProvidersCatalog }),
  ])
  const { ChatScreen, ToastContainer, useOmnipusRuntime } = app
  function RealChat() {
    const runtime = useOmnipusRuntime()
    return <QueryClientProvider client={client}>
      <AssistantRuntimeProvider runtime={runtime}><ChatScreen /><ToastContainer /></AssistantRuntimeProvider>
    </QueryClientProvider>
  }
  const root = createRootRoute({ component: RealChat })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load(); mounted = render(<RouterProvider router={router} />) })
  await screen.findByTestId('chat-input')
}

async function visit(id: string) {
  await act(async () => app.useSessionStore.getState().setActiveSession(id, agent.id, 'core'))
  expect(app.useSessionStore.getState().activeSessionId, 'navigation selected the intended chat').toBe(id)
}

function selector() { return screen.getByTestId('composer-model-selector') }
function boxText() { return selector().querySelector('span > span')?.textContent?.trim() ?? selector().textContent?.trim() ?? '' }

async function chooseModel(model: string, group = GROUP) {
  fireEvent.click(selector())
  // Resolve the heading and row on the same live list, then click before
  // yielding: cmdk can replace its groups during the opening update.
  await waitFor(() => {
    const list = screen.getByRole('listbox')
    const heading = Array.from(list.querySelectorAll('[cmdk-group-heading]')).find((node) => node.textContent === group)
    const models = heading?.closest('[cmdk-group]')
    expect(models, `the picker renders the ${group} provider group`).toBeVisible()
    const row = Array.from(models?.querySelectorAll('[role="option"]') ?? []).find((option) =>
      option.getAttribute('data-model') === model || Array.from(option.querySelectorAll('[title]')).some((label) => label.getAttribute('title') === model))
    expect(row, `${group} offers ${model} in the real picker`).toBeVisible()
    fireEvent.click(row!)
  })
  await waitFor(() => expect(boxText(), 'the real picker applied the requested model').toBe(model))
}

async function chooseEffort(name: RegExp) {
  fireEvent.click(await screen.findByTestId('effort-chip'))
  const option = await waitFor(() => {
    const matching = screen.getAllByRole('radio').filter((control) => name.test(control.textContent?.trim() ?? ''))
    expect(matching, `the effort picker displays one ${name.source} choice`).toHaveLength(1)
    return matching[0]
  })
  fireEvent.click(option)
}

async function sendText(text: string) {
  const input = screen.getByTestId('chat-input')
  await waitFor(() => expect(input, 'the real composer is ready for this chat').toBeEnabled())
  fireEvent.change(input, { target: { value: text } })
  const send = screen.getByTestId('chat-send')
  expect(send).toBeEnabled()
  expect(send).toHaveAttribute('aria-label', expect.stringMatching(/^(Send message|Queue message \(will send on reconnect\))$/))
  // Wait for the matching socket attempt separately, not every React effect
  // that a failed query might schedule after the click.
  fireEvent.click(send)
}

async function waitForAttempt(text: string, index = 0) {
  await waitFor(() => expect(calls.filter(({ frame }) => frame.content === text), `socket attempt ${index + 1} for ${text}`).toHaveLength(index + 1))
  return calls.filter(({ frame }) => frame.content === text)[index]
}

function selection(frame: MessageFrame) {
  return Object.fromEntries(Object.entries(frame.metadata ?? {}).filter(([key]) =>
    key === 'model_name' || key === 'provider' || key === 'reasoning_effort'))
}

function confirmFirst(frame: MessageFrame, id = NEW_SESSION) {
  act(() => app.useChatStore.getState().handleFrame({
    type: 'session_started', session_id: id, agent_id: agent.id, client_message_id: frame.client_message_id,
  }))
  expect(app.useSessionStore.getState().activeSessionId, 'correlated first receipt attaches its saved chat').toBe(id)
}

async function done(id: string) {
  await act(async () => app.useChatStore.getState().handleFrame({ type: 'done', session_id: id }))
}

describe('Retry repeats the choice the first attempt used', () => {
  const cases: { title: string; first: ChoiceFields; scope?: 'away' | 'edited' }[] = [
    { title: 'the exact model, provider and effort', first: PICK_B_HIGH },
    { title: 'effort without an own model', first: HIGH_ONLY },
    { title: 'no override when nothing was picked', first: {} },
    { title: 'the first choice after visiting a chat with a different pick', first: PICK_B_HIGH, scope: 'away' },
    { title: 'the first choice after the picker is changed', first: PICK_B_HIGH, scope: 'edited' },
  ]
  it.each(cases)('repeats $title', async ({ first, scope }) => {
    const text = 'Repeat the message that could not be handed over'
    await openPage(SESSION_A)
    if (first.model_name) await chooseModel(MODEL_B)
    if (first.reasoning_effort) await chooseEffort(/^High$/i)
    acceptSocket = false
    await sendText(text)
    const original = await waitForAttempt(text)
    expect(original.frame.client_message_id, 'the first handover identified its message').toEqual(expect.stringMatching(/^[A-Za-z0-9_-]{1,128}$/))
    expect(original.accepted, 'the first socket handover failed').toBe(false)
    expect(selection(original.frame), 'the first socket attempt actually carried the specified choice').toStrictEqual(first)
    expect(original.frame).toMatchObject({ session_id: SESSION_A, origin: { kind: 'chat', session_id: SESSION_A } })

    setConnected(false)
    acceptSocket = true
    setConnected(true)
    if (scope === 'away') {
      await visit(SESSION_B)
      await chooseModel(MODEL_A, 'Backup')
      await chooseEffort(/^Low$/i)
      await visit(SESSION_A)
    }
    if (scope === 'edited') {
      await chooseModel(MODEL_A, 'Backup')
      await chooseEffort(/^Low$/i)
    }
    fireEvent.click(await screen.findByTestId('user-message-retry'))
    const retry = await waitForAttempt(text, 1)
    expect(retry.accepted, 'socket accepts the retry after reconnect').toBe(true)
    expect(retry.frame, 'the retry is the same message in the same chat').toMatchObject({
      client_message_id: original.frame.client_message_id, session_id: SESSION_A, origin: original.frame.origin,
    })
    expect(selection(retry.frame), 'Retry must not omit or change any of the first attempt’s choice fields').toStrictEqual(first)
  })
})

describe('A chat created with a device file keeps its choice', () => {
  const cases: { title: string; first: ChoiceFields; later: ChoiceFields; editWhileCreating?: boolean }[] = [
    { title: 'its model, provider and effort', first: PICK_B_HIGH, later: PICK_B_HIGH },
    { title: 'its effort alone', first: HIGH_ONLY, later: HIGH_ONLY },
    { title: 'the model picked during creation on later messages', first: PICK_B, later: PICK_A_LOW, editWhileCreating: true },
  ]
  it.each(cases)('keeps $title through creation and reload', async ({ first, later, editWhileCreating }) => {
    const creating = deferred<Response>()
    createReply = creating.promise
    await openPage(null)
    const key = app.useSessionStore.getState().newChatKey
    expect(key, 'this is a new draft rather than a pre-created chat').toEqual(expect.any(String))
    if (first.model_name) await chooseModel(MODEL_B)
    if (first.reasoning_effort) await chooseEffort(/^High$/i)
    const shownBefore = boxText()
    fireEvent.click(screen.getByRole('button', { name: 'Add files or context' }))
    const file = new File([FILE_TEXT], FILE_NAME, { type: 'text/plain' })
    fireEvent.change(screen.getByTestId('composer-file-picker'), { target: { files: [file] } })
    await screen.findByText(FILE_NAME)
    await sendText('First message has a device file')
    await waitFor(() => expect(creates, 'first send requested creation for its own draft key').toEqual([{
      agent_id: agent.id, workspace_id: WORKSPACE_ID, new_chat_key: key,
    }]))
    expect(calls, 'no chat frame or upload is possible while creation is outstanding').toEqual([])
    expect(uploads).toEqual([])
    if (editWhileCreating) {
      await chooseModel(MODEL_A, 'Backup')
      await chooseEffort(/^Low$/i)
    }
    await act(async () => creating.resolve(Response.json(session(NEW_SESSION), { status: 201 })))
    const firstAttempt = await waitForAttempt('First message has a device file')
    expect(uploads, 'device file went through the real multipart upload path to the created chat').toEqual([{
      session: NEW_SESSION, workspace: WORKSPACE_ID,
      files: [{ name: FILE_NAME, size: FILE_TEXT.length, type: 'text/plain' }],
    }])
    expect(firstAttempt.frame).toMatchObject({ media: [FILE_REF], session_id: NEW_SESSION })
    expect(app.useSessionStore.getState().activeSessionId).toBe(NEW_SESSION)
    expect.soft({ box: shownBefore, fields: selection(firstAttempt.frame) }, 'first message uses the model box at Send, not a later pick').toStrictEqual({
      box: first.model_name ?? MODEL_A, fields: first,
    })
    await done(NEW_SESSION)
    const afterCreate = boxText()
    await sendText('Second message in the created chat')
    const second = await waitForAttempt('Second message in the created chat')
    expect(second.frame.session_id).toBe(NEW_SESSION)
    expect.soft({ box: afterCreate, fields: selection(second.frame) }, 'the second message still uses the created chat’s choice').toStrictEqual({
      box: later.model_name ?? MODEL_A, fields: later,
    })
    await openPage(NEW_SESSION)
    const afterReload = boxText()
    await sendText('Message after reloading the created chat')
    const reloaded = await waitForAttempt('Message after reloading the created chat')
    expect(reloaded.frame.session_id).toBe(NEW_SESSION)
    expect({ box: afterReload, fields: selection(reloaded.frame) }, 'the created chat’s choice survives reload').toStrictEqual({
      box: later.model_name ?? MODEL_A, fields: later,
    })
  })
})

describe('Open and send uses the choice belonging to the original chat', () => {
  const cases: { title: string; a: ChoiceFields; sameModel?: boolean }[] = [
    { title: 'nothing from the other chat when the original had no pick', a: {} },
    { title: 'the original chat’s Low, not the other chat’s High', a: LOW_ONLY },
    { title: 'the original effort even when both chats pick the same model', a: { ...PICK_B, reasoning_effort: 'low' }, sameModel: true },
  ]
  it.each(cases)('sends $title', async ({ a, sameModel }) => {
    await openPage(null)
    const aKey = app.useSessionStore.getState().newChatKey
    if (sameModel) await chooseModel(MODEL_B)
    if (a.reasoning_effort) await chooseEffort(/^Low$/i)
    setConnected(false)
    const original = 'Original message waiting for its own chat'
    await sendText(original)
    expect(calls, 'an offline draft has not attempted a socket handover').toEqual([])
    const waiting = app.useChatStore.getState().outboundQueue.find((row) => typeof row !== 'string' && row.content === original)
    const originalId = typeof waiting === 'object' ? waiting.id : undefined
    expect(originalId, 'the offline submission has an identity before switching').toEqual(expect.any(String))
    await visit(SESSION_B)
    if (sameModel) await chooseModel(MODEL_B)
    await chooseEffort(/^High$/i)
    expect(screen.getByTestId('effort-chip'), 'the other chat really shows a different effort').toHaveAccessibleName(/High/i)
    setConnected(true)
    act(() => app.useChatStore.getState().drainOutboundQueue())
    expect(calls, 'nothing for A is handed over while B is open').toEqual([])
    fireEvent.click(await screen.findByRole('button', { name: 'Open and send' }))
    const delivered = await waitForAttempt(original)
    expect(delivered.accepted).toBe(true)
    const first = delivered.frame
    expect(first).toMatchObject({
      client_message_id: originalId, origin: { kind: 'new_chat', new_chat_key: aKey },
    })
    expect.soft(selection(first), 'A’s queued first message never uses B’s model or effort').toStrictEqual(a)
    confirmFirst(first)
    await done(NEW_SESSION)
    await sendText('Next message after opening A')
    const next = await waitForAttempt('Next message after opening A')
    expect(next.frame.session_id).toBe(NEW_SESSION)
    expect.soft(selection(next.frame), 'A’s next message retains A’s own choice').toStrictEqual(a)
    await openPage(NEW_SESSION)
    await sendText('Reloaded conversation A')
    const reloaded = await waitForAttempt('Reloaded conversation A')
    expect(reloaded.frame.session_id).toBe(NEW_SESSION)
    expect(selection(reloaded.frame), 'reloading A must not restore B’s effort').toStrictEqual(a)
  })
})

function saveOwnPick(id = SESSION_A) {
  localStorage.setItem(PICK_KEY, JSON.stringify({ [id]: { model: MODEL_B, provider: PICK_B.provider, effort: 'high' } }))
}

async function expectQuery(key: 'agents' | 'providers', status: 'pending' | 'success' | 'error') {
  await waitFor(() => expect(app.queryClient.getQueryState([key])?.status, `${key} reached fixture state ${status}`).toBe(status))
}

async function expectPickerFailureWithRetry(key: 'agents' | 'providers') {
  const label = key === 'agents' ? /agent|model/i : /provider|model/i
  const failureText = (content: string) => label.test(content) && /fail|error|unavailable|could not|couldn.t|unable|not load|problem/i.test(content)
  const notices = screen.queryAllByText(failureText).filter((node) => !noticeIsHint(node) && node.textContent?.trim())
  expect.soft(notices.map((node) => node.textContent), `${key} failure needs a user-visible explanation`).not.toEqual([])
  for (const notice of notices) expect.soft(notice).toBeVisible()
  const retries = screen.queryAllByRole('button', { name: /retry|try again|reload/i })
  if (key === 'agents') expect.soft(retries, 'the agents failure exposes exactly one Retry').toHaveLength(1)
  const retry = key === 'agents' || retries.length === 1 ? retries[0] : retries.find((button) => {
    const text = button.getAttribute('aria-label') ?? button.textContent ?? ''
    return label.test(text)
  })
  expect.soft(retry, `${key} failure needs an actionable retry`).toBeDefined()
  if (retry) {
    expect(retry).toBeEnabled()
    const requestsBefore = listRequests[key]
    if (key === 'agents') agentsReply = okAgents
    else providersReply = okProviders
    fireEvent.click(retry)
    await waitFor(() => expect(listRequests[key], 'Retry refetches the failed list').toBe(requestsBefore + 1))
    await expectQuery(key, 'success')
  }
}

function noticeIsHint(node: Element) {
  const text = node.textContent ?? ''
  return CONNECT_HINT.test(text) || SELECT_HINT.test(text)
}

async function dismissPicker() {
  if (selector().getAttribute('aria-expanded') === 'true') fireEvent.click(selector())
  await waitFor(() => expect(screen.queryByRole('listbox')).not.toBeInTheDocument())
}

describe('Model choices and truthful hints when lists are late, fail or are empty', () => {
  it('offers the unlisted Default only when the model list is ready, not while loading or failed', async () => {
    const pending = deferred<Response>()
    const defaultRow = () => screen.queryByRole('option', { name: (name) => name.includes(MODEL_A) })
    providersReply = () => pending.promise
    await openPage(SESSION_A, { providers: false })
    await expectQuery('providers', 'pending')
    fireEvent.click(selector())
    try {
      expect(await screen.findByText('Loading models…')).toBeVisible()
      expect(defaultRow(), 'loading is not a confirmed missing model').not.toBeInTheDocument()
    } finally {
      await act(async () => pending.resolve(failedList()))
    }
    await expectQuery('providers', 'error')
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(defaultRow(), 'a failed request is not a confirmed missing model').not.toBeInTheDocument()

    providersReply = () => Response.json([{ ...providers[0], models: [MODEL_B] }])
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await expectQuery('providers', 'success')
    expect(await screen.findByRole('option', { name: (name) => name.includes(MODEL_B) })).toBeVisible()
    const restored = screen.queryAllByRole('option', { name: (name) => name.includes(MODEL_A) })
    expect(restored, 'a successful list that omits the agent’s model offers one Default row').toHaveLength(1)
    expect(restored[0]).toBeVisible()
  })

  it('does not make a Default row before the agent list is ready or when it fails', async () => {
    const pending = deferred<Response>()
    agentsReply = () => pending.promise
    providersReply = () => Response.json([{ ...providers[0], models: [MODEL_B] }])
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'pending')
    fireEvent.click(selector())
    try {
      expect(await screen.findByRole('listbox'), 'the model picker really is open while agents load').toBeVisible()
      expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
    } finally {
      await act(async () => pending.resolve(failedList()))
    }
    await expectQuery('agents', 'error')
    expect(await screen.findByRole('button', { name: 'Retry' })).toBeVisible()
    expect(screen.queryByText('Default', { exact: true })).not.toBeInTheDocument()
  })

  it('keeps the known agent model visible while providers are late, without asking to connect', async () => {
    const late = deferred<Response>()
    providersReply = () => late.promise
    await openPage(SESSION_A, { providers: false })
    await expectQuery('providers', 'pending')
    expect.soft(boxText()).toBe(MODEL_A)
    fireEvent.click(selector())
    expect.soft(screen.queryByText(CONNECT_HINT)).not.toBeInTheDocument()
    await act(async () => late.resolve(okProviders()))
    await expectQuery('providers', 'success')
    expect(boxText()).toBe(MODEL_A)
  })

  it('reports a providers failure instead of an empty list and keeps a saved choice usable', async () => {
    saveOwnPick()
    providersReply = failedList
    await openPage(SESSION_A, { providers: false })
    await expectQuery('providers', 'error')
    expect.soft(selector()).toHaveTextContent(MODEL_B)
    await sendText('Own model while providers could not be loaded')
    expect(selection((await waitForAttempt('Own model while providers could not be loaded')).frame)).toStrictEqual(PICK_B_HIGH)
    await done(SESSION_A)
    fireEvent.click(selector())
    expect.soft(screen.queryByText(CONNECT_HINT)).not.toBeInTheDocument()
    await expectPickerFailureWithRetry('providers')
    await dismissPicker()
  })

  it('offers the connect hint only for a successful empty providers list', async () => {
    providersReply = () => Response.json([])
    await openPage(SESSION_A)
    await expectQuery('providers', 'success')
    expect(app.queryClient.getQueryData(['providers']), 'server successfully returned zero providers').toEqual([])
    expect(await screen.findByText(CONNECT_HINT), 'the connect hint is visible without opening a picker').toBeVisible()
  })

  it('shows and sends a saved own choice even before agents arrive', async () => {
    const late = deferred<Response>()
    agentsReply = () => late.promise
    saveOwnPick()
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'pending')
    expect.soft(boxText()).toBe(MODEL_B)
    await sendText('Own model while agents are still loading')
    expect.soft(selection((await waitForAttempt('Own model while agents are still loading')).frame)).toStrictEqual(PICK_B_HIGH)
    await act(async () => late.resolve(okAgents()))
    await expectQuery('agents', 'success')
    expect(boxText()).toBe(MODEL_B)
  })

  it('explains an initial agents failure without pretending the person has to pick a model', async () => {
    agentsReply = failedList
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'error')
    expect.soft(selector()).not.toHaveTextContent(SELECT_HINT)
    fireEvent.click(selector())
    expect.soft(screen.queryByText(CONNECT_HINT)).not.toBeInTheDocument()
    await expectPickerFailureWithRetry('agents')
  })

  it('keeps a saved own pick visible and usable when the agents list fails', async () => {
    agentsReply = failedList
    saveOwnPick()
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'error')
    expect.soft(boxText()).toBe(MODEL_B)
    const text = 'Use the saved choice despite the agents request failing'
    await sendText(text)
    const { frame } = await waitForAttempt(text)
    expect(frame.session_id).toBe(SESSION_A)
    expect(selection(frame)).toStrictEqual(PICK_B_HIGH)
  })

  it('keeps the last known agent model and offers a retry after an agents refresh fails', async () => {
    await openPage(SESSION_A)
    expect(boxText()).toBe(MODEL_A)
    agentsReply = failedList
    await act(async () => app.queryClient.invalidateQueries({ queryKey: ['agents'] }))
    await expectQuery('agents', 'error')
    expect.soft(boxText()).toBe(MODEL_A)
    fireEvent.click(selector())
    expect.soft(screen.queryByText(CONNECT_HINT)).not.toBeInTheDocument()
    await expectPickerFailureWithRetry('agents')
  })
})

describe('Damaged storage and effort when the agent list is unavailable', () => {
  it('keeps valid model and effort rows around a damaged row and warns the person', async () => {
    localStorage.setItem(PICK_KEY, JSON.stringify({
      [SESSION_A]: { model: MODEL_B, provider: 'openrouter', effort: 'high' },
      'damaged-chat': { model: 42, provider: null },
      [SESSION_B]: { model: MODEL_A, provider: 'backup', effort: 'low' },
    }))
    await openPage(SESSION_A)
    expect.soft(boxText(), 'a corrupt sibling cannot hide A’s valid model').toBe(MODEL_B)
    expect.soft(screen.queryByTestId('model-choice-storage-warning'), 'a corrupt sibling must be reported').toBeVisible()
    await sendText('A still has its valid saved model and High')
    expect.soft(selection((await waitForAttempt('A still has its valid saved model and High')).frame)).toStrictEqual(PICK_B_HIGH)
    await visit(SESSION_B)
    await sendText('B still has its valid saved model and Low')
    expect.soft(selection((await waitForAttempt('B still has its valid saved model and Low')).frame)).toStrictEqual(PICK_A_LOW)
    await visit(OTHER_SESSION)
    await chooseModel(MODEL_B)
    await openPage(SESSION_A)
    await sendText('A still has High after another chat picks a model')
    expect.soft(selection((await waitForAttempt('A still has High after another chat picks a model')).frame)).toStrictEqual(PICK_B_HIGH)
    await visit(SESSION_B)
    await sendText('B still has Low after another chat picks a model')
    expect(selection((await waitForAttempt('B still has Low after another chat picks a model')).frame)).toStrictEqual(PICK_A_LOW)
  })

  it('does not erase malformed effort storage when a different chat picks a model', async () => {
    const damaged = '{"effort-only-chat":{"effort":"high"}, damaged'
    localStorage.setItem(EFFORT_KEY, damaged)
    await openPage(SESSION_B)
    expect.soft(screen.queryByTestId('model-choice-storage-warning')).toBeVisible()
    await chooseModel(MODEL_B)
    const text = 'Another chat picked a model, not an effort'
    await sendText(text)
    expect.soft(selection((await waitForAttempt(text)).frame)).toStrictEqual(PICK_B)
    expect(localStorage.getItem(EFFORT_KEY), 'the unrelated model pick must not rewrite the unreadable effort store').toBe(damaged)
  })

  it.each(['pending', 'error'] as const)('shows and clears a stored effort while agents are %s', async (state) => {
    const late = deferred<Response>()
    agentsReply = state === 'error' ? failedList : () => late.promise
    localStorage.setItem(EFFORT_KEY, JSON.stringify({ [SESSION_A]: { effort: 'high' } }))
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', state)
    const clearEffort = 'Effort: High. Clear it for this chat'
    expect.soft(screen.queryByRole('button', { name: clearEffort }), 'the already-set effort exposes a visible, direct Clear action').toBeVisible()
    const text = 'Send the saved effort before the clear'
    await sendText(text)
    expect(selection((await waitForAttempt(text)).frame), 'the stored effort is otherwise still sent').toStrictEqual(HIGH_ONLY)
    await done(SESSION_A)
    const chip = screen.getByRole('button', { name: clearEffort })
    expect(chip).toBeVisible()
    fireEvent.click(chip)
    expect(JSON.parse(localStorage.getItem(EFFORT_KEY) ?? '{}')[SESSION_A], 'the cleared effort cannot come back after reload').toBeUndefined()
    await sendText('Send after clearing the visible effort')
    expect(selection((await waitForAttempt('Send after clearing the visible effort')).frame)).toStrictEqual({})
    if (state === 'pending') {
      await act(async () => late.resolve(okAgents()))
      await expectQuery('agents', 'success')
    }
  })

  it('does not tell the person to pick a model to use /effort when agents failed to load', async () => {
    agentsReply = failedList
    await openPage(SESSION_A, { agents: false })
    await expectQuery('agents', 'error')
    await waitFor(() => expect(app.queryClient.getQueryState(['commands', 'web'])?.status, 'the real command registry loaded').toBe('success'))
    await sendText('/effort high')
    const reply = app.useChatStore.getState().messages.filter((message) => message.role === 'system').map((message) => message.content)
    expect(reply, 'the command responds locally instead of sending a prompt').toHaveLength(1)
    expect(calls).toEqual([])
    expect(await screen.findByText(reply[0], { exact: true }), 'the local reply reaches the person').toBeVisible()
    expect(reply[0]).not.toMatch(/(?:pick|select|choose) a model.*first/i)
  })
})

describe('Generate again is a new request using the current model box', () => {
  const cases: { title: string; first: ChoiceFields; current: ChoiceFields }[] = [
    { title: 'keeps the currently selected model, provider and effort', first: PICK_B_HIGH, current: PICK_B_HIGH },
    { title: 'sends no overrides when the box follows the agent', first: {}, current: {} },
    { title: 'uses the new pick rather than the failed attempt’s choice', first: PICK_B_HIGH, current: PICK_A_LOW },
  ]
  it.each(cases)('$title', async ({ first, current }) => {
    await openPage(null)
    if (first.model_name) { await chooseModel(MODEL_B); await chooseEffort(/^High$/i) }
    const text = 'The first message that received no answer'
    await sendText(text)
    const original = await waitForAttempt(text)
    expect(selection(original.frame)).toStrictEqual(first)
    await act(async () => app.useChatStore.getState().handleFrame({
      type: 'error', session_id: NEW_SESSION, message: 'No answer started.',
      client_message_id: original.frame.client_message_id, first_message_error: 'answer_not_started',
    }))
    expect(app.useSessionStore.getState().activeSessionId, 'unanswered question was saved in its new chat').toBe(NEW_SESSION)
    if (current.model_name === MODEL_A) { await chooseModel(MODEL_A, 'Backup'); await chooseEffort(/^Low$/i) }
    expect.soft(boxText(), 'the current box is the oracle for this new request').toBe(current.model_name ?? MODEL_A)
    fireEvent.click(await screen.findByRole('button', { name: /Generate again/i }))
    const generated = await waitForAttempt(text, 1)
    expect(generated.frame).toMatchObject({ session_id: NEW_SESSION, origin: { kind: 'chat', session_id: NEW_SESSION } })
    expect(generated.frame.client_message_id, 'Generate again is not a same-ID delivery Retry').not.toBe(original.frame.client_message_id)
    expect(selection(generated.frame), 'Generate again captures the model box at the click, not the first attempt').toStrictEqual(current)
  })
})

async function openManualField() {
  const name = { name: 'Enter manually', exact: true } as const
  if (!screen.queryByRole('button', name)) fireEvent.click(selector())
  fireEvent.click(await screen.findByRole('button', name))
  return screen.findByRole('textbox', { name: 'Model slug' })
}

function backToCatalogue() {
  return screen.getByRole('button', { name: /Back to catalogue picker/i })
}

function emptyModelLists() {
  return Response.json(providers.map((provider) => ({ ...provider, models: [] })))
}

function ownPicks() {
  return JSON.parse(localStorage.getItem(PICK_KEY) ?? '{}') as Record<string, { model: string; provider?: string; effort?: string }>
}

describe('The choice of an unsaved conversation belongs to its own draft', () => {
  it('starts a second same-agent draft without the first draft’s model or effort', async () => {
    await openPage(null)
    const firstKey = app.useSessionStore.getState().newChatKey
    await chooseModel(MODEL_B)
    await chooseEffort(/^High$/i)
    await act(async () => {
      expect(app.useSessionStore.getState().startNewSession(agent.id, 'core')).toBe('started')
    })
    const fresh = app.useSessionStore.getState()
    expect(fresh).toMatchObject({ activeAgentId: agent.id, activeSessionId: null, newChatKey: expect.any(String) })
    expect(fresh.newChatKey).not.toBe(firstKey)
    expect.soft(boxText(), 'the second draft follows the same agent, not the first draft').toBe(MODEL_A)
    const text = 'First message of the distinct second same-agent draft'
    await sendText(text)
    const { frame } = await waitForAttempt(text)
    expect(frame.origin).toMatchObject({ kind: 'new_chat', new_chat_key: fresh.newChatKey })
    confirmFirst(frame)
    expect(selection(frame), 'the second draft sends no model, provider or effort').toStrictEqual({})
  })

  it.each([{ title: 'without a pick', own: {} }, { title: 'with its own distinct pick', own: PICK_A_LOW }])(
    'does not borrow B’s choice for a message entered before A’s first receipt, $title',
    async ({ own }) => {
      await openPage(null)
      const aKey = app.useSessionStore.getState().newChatKey
      if ('model_name' in own) {
        await chooseModel(MODEL_A, 'Backup')
        await chooseEffort(/^Low$/i)
      }
      setConnected(false)
      const firstText = 'A’s first message queued offline'
      await sendText(firstText)
      expect(calls, 'the first message waits for reconnect').toEqual([])
      await visit(SESSION_B)
      await chooseModel(MODEL_B)
      await chooseEffort(/^High$/i)
      setConnected(true)
      act(() => app.useChatStore.getState().drainOutboundQueue())
      expect(calls, 'the queue does not send A’s message in B').toEqual([])
      const openAndSend = await screen.findByRole('button', { name: 'Open and send' })
      await act(async () => { fireEvent.click(openAndSend) })
      const first = (await waitForAttempt(firstText)).frame
      expect(first.origin).toMatchObject({ kind: 'new_chat', new_chat_key: aKey })
      expect.soft(selection(first), 'A’s first message retains its frozen submission').toStrictEqual(own)
      expect(app.useSessionStore.getState().activeSessionId, 'the first receipt is still held by the test').toBe('__pending')
      expect.soft(boxText(), 'B’s model cannot replace A’s model in the pending box').toBe(MODEL_A)
      const beforeReceipt = 'A’s second message submitted before its receipt'
      fireEvent.change(screen.getByTestId('chat-input'), { target: { value: beforeReceipt } })
      const send = await screen.findByTestId('chat-send-mid-stream')
      expect(send, 'the real follow-up action is enabled in the pending chat').toBeEnabled()
      await act(async () => { fireEvent.click(send) })
      expect(calls.map(({ frame }) => frame.content), 'the second message still waits for A’s receipt').toEqual([firstText])
      confirmFirst(first)
      await done(NEW_SESSION)
      const second = (await waitForAttempt(beforeReceipt)).frame
      expect(second.session_id).toBe(NEW_SESSION)
      expect(second.client_message_id).not.toBe(first.client_message_id)
      expect(selection(second), 'the follow-up takes A’s own choice, never B’s triple').toStrictEqual(own)
    },
  )

  it('keeps a pick for the same draft on its first and first saved-chat message', async () => {
    await openPage(null)
    const key = app.useSessionStore.getState().newChatKey
    await chooseModel(MODEL_B)
    await chooseEffort(/^High$/i)
    const text = 'Own pick on the first attempt of the same draft'
    await sendText(text)
    const first = (await waitForAttempt(text)).frame
    expect(first.origin).toMatchObject({ kind: 'new_chat', new_chat_key: key })
    expect(selection(first)).toStrictEqual(PICK_B_HIGH)
    confirmFirst(first)
    await done(NEW_SESSION)
    expect.soft(boxText()).toBe(MODEL_B)
    await sendText('Own pick after the same draft has a saved id')
    const second = (await waitForAttempt('Own pick after the same draft has a saved id')).frame
    expect(second.session_id).toBe(NEW_SESSION)
    expect(selection(second)).toStrictEqual(PICK_B_HIGH)
  })
})

describe('Leaving a file draft does not lose its latest choice', () => {
  it.each(['changed', 'cleared'] as const)('remembers the %s choice after creation finishes in another chat', async (edit) => {
    const creating = deferred<Response>()
    const uploading = deferred<Response>()
    createReply = creating.promise
    uploadReply = uploading.promise
    await openPage(null)
    const key = app.useSessionStore.getState().newChatKey
    await chooseModel(MODEL_B)
    await chooseEffort(/^High$/i)
    fireEvent.click(screen.getByRole('button', { name: 'Add files or context' }))
    fireEvent.change(screen.getByTestId('composer-file-picker'), { target: { files: [new File([FILE_TEXT], FILE_NAME, { type: 'text/plain' })] } })
    await screen.findByText(FILE_NAME)
    const inFlight = 'The file message sent with the original model and High'
    await sendText(inFlight)
    await waitFor(() => expect(creates).toEqual([{ agent_id: agent.id, workspace_id: WORKSPACE_ID, new_chat_key: key }]))
    expect(calls, 'creation still holds the first submission').toEqual([])
    if (edit === 'changed') {
      await chooseModel(MODEL_A, 'Backup')
      await chooseEffort(/^Low$/i)
    } else {
      // Let the people-facing manual clear path become available without
      // changing the separate catalog of models that can reason.
      providersReply = emptyModelLists
      await act(async () => app.queryClient.invalidateQueries({ queryKey: ['providers'] }))
      await expectQuery('providers', 'success')
      const field = await openManualField()
      fireEvent.change(field, { target: { value: '' } })
      fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' })
      fireEvent.click(backToCatalogue())
      providersReply = okProviders
      await act(async () => app.queryClient.invalidateQueries({ queryKey: ['providers'] }))
    }
    await visit(SESSION_B)
    await act(async () => creating.resolve(Response.json(session(NEW_SESSION), { status: 201 })))
    await waitFor(() => expect(uploads.map((upload) => upload.session), 'creation resolved before returning to A').toEqual([NEW_SESSION]))
    expect(app.useSessionStore.getState().activeSessionId, 'creation must not pull the person out of B').toBe(SESSION_B)
    expect(calls, 'upload is held so the navigation-sensitive message is not sent from B').toEqual([])
    await visit(NEW_SESSION)
    const latest = edit === 'changed' ? PICK_A_LOW : {}
    expect.soft(selector(), 'A shows either its latest own choice or the agent model').toHaveAccessibleName(
      edit === 'changed' ? `Model selector, currently ${MODEL_A}` : `Model selector, ${MODEL_A}`,
    )
    await act(async () => uploading.resolve(Response.json(FILE_UPLOAD)))
    const sent = (await waitForAttempt(inFlight)).frame
    expect(sent).toMatchObject({ session_id: NEW_SESSION, media: [FILE_REF] })
    expect.soft(selection(sent), 'the message already on its way still uses the first choice').toStrictEqual(PICK_B_HIGH)
    await done(NEW_SESSION)
    await sendText('A new message after coming back to the file chat')
    expect.soft(selection((await waitForAttempt('A new message after coming back to the file chat')).frame)).toStrictEqual(latest)
    await openPage(NEW_SESSION)
    await sendText('The file chat uses its own choice after reload')
    expect(selection((await waitForAttempt('The file chat uses its own choice after reload')).frame)).toStrictEqual(latest)
  })
})

describe('Manual typing changes the committed choice only once', () => {
  const existing = { model: MODEL_A, provider: 'openrouter', effort: 'high' }
  const partial = 'deepseek/deepseek-v4'
  const entryCases = [
    { list: 'empty', leave: 'Enter' }, { list: 'failed', leave: 'blur' },
    { list: 'empty', leave: 'Escape' }, { list: 'failed', leave: 'Back' },
  ] as const
  it.each(entryCases)('preserves High with a $list list and responds correctly to $leave', async ({ list, leave }) => {
    const user = userEvent.setup()
    localStorage.setItem(PICK_KEY, JSON.stringify({ [SESSION_A]: existing }))
    providersReply = list === 'empty' ? emptyModelLists : failedList
    await openPage(SESSION_A, { providers: list === 'empty' })
    await expectQuery('providers', list === 'empty' ? 'success' : 'error')
    const field = await openManualField()
    expect(field, 'manual entry starts at the saved model').toHaveValue(MODEL_A)
    field.focus()
    await act(async () => { fireEvent.change(field, { target: { value: partial } }) })
    expect.soft(field, 'the field displays the unconfirmed partial slug').toHaveValue(partial)
    expect.soft(ownPicks()[SESSION_A], 'a partial slug must not replace the saved model or effort').toStrictEqual(existing)
    expect.soft(app.useChatStore.getState().nextModel, 'a partial slug is not available to the sender').toBe(MODEL_A)
    await act(async () => { fireEvent.change(field, { target: { value: MODEL_B } }) })
    expect.soft(field, 'the field displays the unconfirmed full slug').toHaveValue(MODEL_B)
    expect.soft(ownPicks()[SESSION_A], 'a completed but unconfirmed name is not saved').toStrictEqual(existing)
    expect.soft(app.useChatStore.getState().nextEffort, 'typing does not disturb the current effort').toBe('high')
    if (leave === 'Back') await user.click(backToCatalogue())
    else if (leave === 'blur') { field.focus(); await user.tab(); await user.tab() }
    else { field.focus(); await user.keyboard(`{${leave}}`) }
    const expectedModel = leave === 'Enter' || leave === 'blur' ? MODEL_B : MODEL_A
    expect.soft(ownPicks()[SESSION_A], 'only Enter or leaving the edit field commits the full model with High').toMatchObject({ model: expectedModel, effort: 'high' })
    const text = `Send after manual ${leave}`
    await sendText(text)
    const { model_name, reasoning_effort } = selection((await waitForAttempt(text)).frame)
    expect({ model_name, reasoning_effort }, 'no partial slug is ever sent, and High still applies').toStrictEqual({ model_name: expectedModel, reasoning_effort: 'high' })
  })
})

describe('Keyboard focus follows the active picker control', () => {
  it('moves focus into manual entry and back to the catalogue box', async () => {
    const user = userEvent.setup()
    providersReply = emptyModelLists
    await openPage(SESSION_A)
    // The composer gives its textarea focus on the next animation frame.
    // Let that real handoff happen before moving the keyboard to the picker.
    await waitFor(() => expect(screen.getByTestId('chat-input'), 'the composer has completed its mount focus handoff').toHaveFocus())
    const name = { name: 'Enter manually', exact: true } as const
    if (!screen.queryByRole('button', name)) {
      selector().focus()
      expect(selector(), 'keyboard opening starts with focus on the model picker').toHaveFocus()
      await user.keyboard('{Enter}')
    }
    const manual = await screen.findByRole('button', name)
    manual.focus()
    await user.keyboard('{Enter}')
    expect.soft(await screen.findByRole('textbox', { name: 'Model slug' }), 'keyboard entry places the cursor in the text field').toHaveFocus()
    backToCatalogue().focus()
    await user.keyboard('{Enter}')
    expect(selector(), 'keyboard Back restores focus to the picker trigger').toHaveFocus()
  })

  it('focuses search when Retry recovers the model list', async () => {
    const user = userEvent.setup()
    providersReply = failedList
    await openPage(SESSION_A, { providers: false })
    await expectQuery('providers', 'error')
    selector().focus()
    await user.keyboard('{Enter}')
    const retry = await screen.findByRole('button', { name: /retry|try again|reload/i })
    const requestsBefore = listRequests.providers
    providersReply = okProviders
    retry.focus()
    await user.keyboard('{Enter}')
    await expectQuery('providers', 'success')
    expect(listRequests.providers, 'the successful response was caused by Retry').toBe(requestsBefore + 1)
    expect(await screen.findByPlaceholderText('Search models...'), 'the recovered list puts the cursor in search').toHaveFocus()
  })
})

describe('Choosing Default for a chat whose agent model its own provider does not list', () => {
  const REVERTED = 'Reverted to agent default for next message'
  type Saved = 'effort' | 'model' | 'nothing'

  function offer(otherProviderListsIt: boolean) {
    providersReply = () => Response.json([
      { ...providers[0], models: [FIRST_CHOICE, MODEL_B] },
      { ...providers[1], models: [otherProviderListsIt ? MODEL_A : FIRST_CHOICE] },
    ])
  }

  async function openWith(saved: Saved) {
    if (saved === 'effort') localStorage.setItem(EFFORT_KEY, JSON.stringify({ [SESSION_A]: { effort: 'high' } }))
    if (saved === 'model') localStorage.setItem(PICK_KEY, JSON.stringify({ [SESSION_A]: { model: MODEL_B, provider: 'openrouter', effort: 'high' } }))
    await openPage(SESSION_A)
    await waitFor(() => expect(boxText()).toBe(saved === 'model' ? MODEL_B : MODEL_A))
    expect(app.useChatStore.getState().nextEffort, 'the saved effort is in force before the choice').toBe(saved === 'nothing' ? '' : 'high')
  }

  async function openList() {
    selector().focus()
    fireEvent.click(selector())
    const search = await screen.findByPlaceholderText('Search models...')
    await waitFor(() => expect(search).toHaveFocus())
    return { search, list: screen.getByRole('listbox') }
  }

  async function chooseFirstDefault(how: 'click' | 'Enter') {
    const { list, search } = await openList()
    if (how === 'Enter') fireEvent.change(search, { target: { value: 'glm-5' } })
    const first = within(list).getAllByRole('option')[0]
    expect(within(first).getByText('Default', { exact: true })).toBeVisible()
    await act(async () => {
      if (how === 'click') fireEvent.click(first)
      else {
        fireEvent.keyDown(search, { key: 'Home' })
        fireEvent.keyDown(search, { key: 'Enter' })
      }
    })
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  }

  function stored(key: string) { return JSON.parse(localStorage.getItem(key) ?? '{}') }

  async function expectNoOverrideLeft() {
    const { nextModel, nextModelProvider, nextEffort } = app.useChatStore.getState()
    expect({ nextModel, nextModelProvider, nextEffort }).toEqual({ nextModel: null, nextModelProvider: null, nextEffort: '' })
    expect(stored(EFFORT_KEY)).not.toHaveProperty(SESSION_A)
    expect(stored(PICK_KEY)).not.toHaveProperty(SESSION_A)
    await sendText('Follow the agent')
    const attempt = await waitForAttempt('Follow the agent')
    expect(selection(attempt.frame), 'the next message names no model, provider or effort').toStrictEqual({})
  }

  const resets: { saved: Saved; how: 'click' | 'Enter' }[] = [
    { saved: 'effort', how: 'click' }, { saved: 'effort', how: 'Enter' },
    { saved: 'model', how: 'click' }, { saved: 'model', how: 'Enter' },
  ]
  it.each(resets)('a saved $saved is cleared by $how with one visible notice', async ({ saved, how }) => {
    offer(false)
    await openWith(saved)
    expect(screen.queryByText(REVERTED, { exact: true })).not.toBeInTheDocument()
    await chooseFirstDefault(how)
    const notices = screen.getAllByText(REVERTED, { exact: true })
    expect(notices, 'one visible reset notice, not zero or two').toHaveLength(1)
    expect(notices[0]).toBeVisible()
    await expectNoOverrideLeft()
  })

  it('a saved effort is cleared by the first row when another provider offers the same name', async () => {
    offer(true)
    await openWith('effort')
    await chooseFirstDefault('click')
    expect(screen.getAllByText(REVERTED, { exact: true })).toHaveLength(1)
    await expectNoOverrideLeft()
  })

  it('the other provider’s row of the same name keeps the effort and is not a reset', async () => {
    offer(true)
    await openWith('effort')
    const { list } = await openList()
    const group = within(list).getByRole('group', { name: 'Backup' })
    await act(async () => { fireEvent.click(within(group).getByRole('option')) })
    await waitFor(() => expect(stored(PICK_KEY)[SESSION_A]).toMatchObject({ model: MODEL_A, provider: 'backup', effort: 'high' }))
    expect(screen.queryByText(REVERTED, { exact: true })).not.toBeInTheDocument()
    await sendText('Use the other provider')
    const attempt = await waitForAttempt('Use the other provider')
    expect(selection(attempt.frame)).toStrictEqual({ model_name: MODEL_A, provider: 'backup', reasoning_effort: 'high' })
  })

  it('nothing saved: choosing Default raises no notice and stores nothing', async () => {
    offer(false)
    await openWith('nothing')
    await chooseFirstDefault('click')
    expect(screen.queryByText(REVERTED, { exact: true })).not.toBeInTheDocument()
    await expectNoOverrideLeft()
  })

  it('nothing saved, another provider offers the same name: choosing Default raises no notice and writes no saved choice', async () => {
    offer(true)
    await openWith('nothing')
    const written = vi.spyOn(Storage.prototype, 'setItem')
    const removed = vi.spyOn(Storage.prototype, 'removeItem')
    await chooseFirstDefault('click')
    expect.soft(screen.queryByText(REVERTED, { exact: true })).not.toBeInTheDocument()
    const touched = [...written.mock.calls, ...removed.mock.calls].map(([key]) => key)
    expect.soft(touched.filter((key) => key === PICK_KEY || key === EFFORT_KEY), 'writes to the saved choice').toEqual([])
    await expectNoOverrideLeft()
  })
})
