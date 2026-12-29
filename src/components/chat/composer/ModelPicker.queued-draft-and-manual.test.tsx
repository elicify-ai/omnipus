// Real queued composer submissions and receipt handling, with the actual
// picker and unsent notice when the result is visible. Only HTTP, the socket
// peer, and browser facilities missing from jsdom are substituted.
import { AssistantRuntimeProvider } from '@assistant-ui/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { Button } from '@/components/ui/button'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import type { DraftFile } from '@/store/chat/draft-state'
import { deferred, page } from '../../../../tests/chat-history-paging/fixtures'
import { agent, DEFAULT_MODEL, LATEST_CHOICE, SESSION_A, SESSION_B, WORKSPACE_ID,
  installSessionReturnBrowser, installSessionReturnNetwork, session } from '../../../../tests/session-return/fixtures'

const PICK_KEY = 'omnipus.sessionModelChoice.v1'
const EXTRA_CHAT = 'unintended-second-chat'
const X = { model_name: LATEST_CHOICE, provider: 'openrouter' } as const
const SAVED_HIGH = { model: DEFAULT_MODEL, provider: 'openrouter', effort: 'high' } as const
const COMPOSER_PICKER_TAB_INDEX = 4 // OmnipusComposer's actual ModelPicker tab stop.
const FILE_NAME = 'queued-device-note.txt'
const FILE_TEXT = 'Attachment kept with the message that was written'
const FILE_REF = `media://workspace/${WORKSPACE_ID}/queued-device-note`
const FILE_RESPONSE = { files: [{
  name: FILE_NAME, path: `uploads/${SESSION_A}/${FILE_NAME}`, size: FILE_TEXT.length,
  content_type: 'text/plain', ref: FILE_REF,
}] }
const EXPECTED_UPLOAD = { session: SESSION_A, workspace: WORKSPACE_ID,
  files: [{ name: FILE_NAME, size: FILE_TEXT.length, type: 'text/plain' }] }
const SECOND_CHAT_FILE_REF = `media://workspace/${WORKSPACE_ID}/second-chat-note`
const SECOND_CHAT_FILE_RESPONSE = { files: [{ ...FILE_RESPONSE.files[0],
  path: `uploads/${SESSION_B}/${FILE_NAME}`, ref: SECOND_CHAT_FILE_REF,
}] }

type MessageFrame = Extract<ClientFrame, { type: 'message' }>

async function loadApp() {
  const { ModelPicker } = await import('./ModelPicker')
  const { UnsentNotice } = await import('./UnsentNotice')
  const { useChatStore } = await import('@/store/chat')
  const { useConnectionStore } = await import('@/store/connection')
  const { useSessionStore } = await import('@/store/session')
  const { enterNewChat } = await import('@/store/session/newChatKey')
  const { useWorkspacesStore } = await import('@/store/workspacesStore')
  const { useUiStore } = await import('@/store/ui')
  const { openDraftKey, updateDraft } = await import('@/store/chat/drafts')
  const { submitDraft, modelChoiceNow, sendToChat } = await import('@/lib/bound-send')
  const { fetchAgents, fetchProviders, fetchProvidersCatalog } = await import('@/lib/api')
  const { queryClient } = await import('@/lib/queryClient')
  return { ModelPicker, UnsentNotice, useChatStore, useConnectionStore, useSessionStore, enterNewChat,
    useWorkspacesStore, useUiStore, openDraftKey, updateDraft, submitDraft, modelChoiceNow, sendToChat,
    fetchAgents, fetchProviders, fetchProvidersCatalog, queryClient }
}

let app: Awaited<ReturnType<typeof loadApp>>
let restoreBrowser: () => void
let unexpected: string[]
let sent: MessageFrame[]
let providersEmpty: boolean
let fullComposerMounted: boolean
let creations: unknown[]
let uploads: unknown[]
let creationId: string
let uploadReply: ReturnType<typeof deferred<Response>> | undefined
let secondChatUploadReply: ReturnType<typeof deferred<Response>> | undefined
let browserListeners: ReturnType<typeof watchBrowserListeners>

function watchBrowserListeners() {
  // Call through to the real EventTarget, tracking only what to tear down
  // after reloading app modules. Stale closures used another page's store.
  return vi.spyOn(window, 'addEventListener')
}

async function freshPage() {
  app?.queryClient.clear()
  vi.resetModules()
  app = await loadApp()
  app.queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity, gcTime: Infinity } })
  const connection = {
    send: (frame: ClientFrame) => {
      if (frame.type === 'message') sent.push(structuredClone(frame))
      return true
    },
    isConnected: true,
    close: () => {},
  } as unknown as WsConnection
  act(() => {
    app.useConnectionStore.setState({ connection, isConnected: true })
    app.useWorkspacesStore.getState().setActiveWorkspaceId(WORKSPACE_ID)
  })
}

beforeEach(async () => {
  localStorage.clear()
  sessionStorage.clear()
  sent = []
  providersEmpty = false
  fullComposerMounted = false
  creations = []
  uploads = []
  creationId = EXTRA_CHAT
  uploadReply = undefined
  secondChatUploadReply = undefined
  document.cookie = 'csrf=queued-draft-fixture; path=/'
  restoreBrowser = installSessionReturnBrowser()
  browserListeners = watchBrowserListeners()
  unexpected = installSessionReturnNetwork({ sessions: [SESSION_A, SESSION_B, EXTRA_CHAT].map((id) => session(id)) })
  const fetchFixture = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    if (url.pathname === '/api/v1/providers' && providersEmpty) {
      return Response.json([])
    }
    if (fullComposerMounted && (!init?.method || init.method === 'GET')) {
      const historyChat = [SESSION_A, SESSION_B].find((id) => url.pathname === `/api/v1/sessions/${id}/messages`)
      if (historyChat) return Response.json(page([], { sessionId: historyChat }))
    }
    if (init?.method === 'POST' && url.pathname === '/api/v1/sessions') {
      creations.push(JSON.parse(String(init.body)))
      return Response.json(session(creationId), { status: 201 })
    }
    if (init?.method === 'POST' && url.pathname === '/api/v1/upload') {
      const data = init.body as FormData
      uploads.push({ session: data.get('session_id'), workspace: data.get('workspace_id'), files: data.getAll('files').map((file) =>
        typeof file === 'string' ? file : { name: file.name, size: file.size, type: file.type }) })
      if (data.get('session_id') === SESSION_B && secondChatUploadReply) return secondChatUploadReply.promise
      return uploadReply?.promise ?? Response.json(FILE_RESPONSE)
    }
    return fetchFixture(input, init)
  }))
  await freshPage()
})

afterEach(async () => {
  if (uploadReply) await act(async () => uploadReply?.resolve(Response.json(FILE_RESPONSE)))
  if (secondChatUploadReply) await act(async () => secondChatUploadReply?.resolve(Response.json(SECOND_CHAT_FILE_RESPONSE)))
  cleanup()
  app?.queryClient.clear()
  for (const [type, listener] of browserListeners.mock.calls) {
    if (type === 'beforeunload') window.removeEventListener(type, listener)
  }
  browserListeners.mockRestore()
  restoreBrowser()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; max-age=0; path=/'
  expect(unexpected, 'no test reaches an undeclared server endpoint').toEqual([])
})

async function mountSurface(recovery = false, navigation = false) {
  const { ModelPicker, UnsentNotice, queryClient } = app
  await Promise.all([
    queryClient.fetchQuery({ queryKey: ['agents'], queryFn: app.fetchAgents }),
    queryClient.fetchQuery({ queryKey: ['providers'], queryFn: app.fetchProviders }),
    queryClient.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: app.fetchProvidersCatalog }),
  ])
  return render(<QueryClientProvider client={queryClient}>
    {recovery ? <UnsentNotice focusComposer={() => {}} /> : <ModelPicker tabIndex={COMPOSER_PICKER_TAB_INDEX} />}
    {navigation && <>
      <Button tabIndex={0} onClick={() => visit(SESSION_A)}>Open chat A</Button>
      <Button tabIndex={0} onClick={() => visit(SESSION_B)}>Open chat B</Button>
    </>}
  </QueryClientProvider>)
}

function visit(id: string) {
  act(() => app.useSessionStore.getState().setActiveSession(id, agent.id, 'core'))
  expect(app.useSessionStore.getState().activeSessionId).toBe(id)
}

function startDraft() {
  let key = ''
  act(() => { key = app.enterNewChat(WORKSPACE_ID, agent.id, 'core') })
  expect(app.openDraftKey()).toBe(key)
  expect(app.useSessionStore.getState().activeSessionId).toBeNull()
  return key
}

function localFile(): DraftFile {
  return { kind: 'local', id: FILE_NAME, file: new File([FILE_TEXT], FILE_NAME, { type: 'text/plain' }) }
}

function submit(text: string, files: DraftFile[] = []) {
  act(() => {
    app.updateDraft(app.openDraftKey(), (draft) => ({ ...draft, text, files }))
    // This is the action used by both Send and the mid-turn follow-up button.
    expect(app.submitDraft('Composer Send'), `the composer captured ${text}`).toBe(true)
  })
}

function accept(frame: MessageFrame, id: string) {
  expect(frame.client_message_id, 'receipt is tied to the real message ID').toEqual(expect.any(String))
  act(() => app.useChatStore.getState().handleFrame({
    type: 'session_started', session_id: id, agent_id: agent.id, client_message_id: frame.client_message_id,
  }))
}

function finish(id: string) {
  act(() => app.useChatStore.getState().handleFrame({ type: 'done', session_id: id }))
}

function fields(frame: MessageFrame) {
  return Object.fromEntries(Object.entries(frame.metadata ?? {}).filter(([key]) =>
    key === 'model_name' || key === 'provider' || key === 'reasoning_effort'))
}

function stored() {
  return JSON.parse(localStorage.getItem(PICK_KEY) ?? '{}') as Record<string, { model: string; provider?: string; effort?: string }>
}

async function waitForFrame(text: string) {
  return waitFor(() => {
    const matching = sent.filter((frame) => frame.content === text)
    expect(matching, `exactly one frame was sent for ${text}`).toHaveLength(1)
    return matching[0]
  })
}

async function pickX() {
  fireEvent.click(screen.getByTestId('composer-model-selector'))
  await waitFor(() => {
    const list = screen.getByRole('listbox')
    const heading = Array.from(list.querySelectorAll('[cmdk-group-heading]')).find((node) => node.textContent === 'OpenRouter')
    const group = heading?.closest('[cmdk-group]')
    const row = Array.from(group?.querySelectorAll('[role="option"]') ?? []).find((option) =>
      option.getAttribute('data-model') === X.model_name || Array.from(option.querySelectorAll('[title]')).some((label) => label.getAttribute('title') === X.model_name))
    expect(row, 'the real OpenRouter row is visible before clicking').toBeVisible()
    fireEvent.click(row!)
  })
  await waitFor(() => expect(stored()[SESSION_A], 'the person really picked X in A').toMatchObject({ model: X.model_name, provider: X.provider }))
}

async function openRecoveryList() {
  await mountSurface(true)
  const notice = screen.getByTestId('unsent-notice')
  const toggle = within(notice).queryByRole('button', { name: /not sent/i })
  if (toggle && toggle.getAttribute('aria-expanded') !== 'true') fireEvent.click(toggle)
  return within(notice)
}

async function letSubmissionReachTheBoundary() {
  // The actual file pipeline starts from a chained promise. Flush that turn,
  // rather than checking REST calls in the same stack as the composer click.
  await act(async () => { await Promise.resolve() })
}

function notSaved(frame: MessageFrame) {
  act(() => app.useChatStore.getState().handleFrame({
    type: 'error', client_message_id: frame.client_message_id, first_message_error: 'not_saved', message: 'Not saved',
  }))
}

function expectNoFileRequestYet() {
  expect(creations, 'the waiting attachment must not create another chat').toStrictEqual([])
  expect(uploads, 'the waiting attachment must not upload before confirmation').toStrictEqual([])
}

async function expectAttachedFrame(text: string) {
  const frame = await waitForFrame(text)
  expect(uploads, 'the original local file was uploaded exactly once to chat A').toStrictEqual([EXPECTED_UPLOAD])
  expect(frame, 'the attached message names chat A and that uploaded file').toMatchObject({ session_id: SESSION_A, media: [FILE_REF] })
  return frame
}

describe('Queued local attachments stay in the same chat and preserve send order', () => {
  it.each([false, true])('waits for the plain first message before sending the queued file (following plain message: %s)', async (third) => {
    startDraft()
    const firstText = 'Plain first, waiting for the receipt'
    const attachedText = 'Local note written while the first is waiting'
    const lastText = 'Plain message written after the note'
    submit(firstText)
    const first = await waitForFrame(firstText)
    submit(attachedText, [localFile()])
    if (third) submit(lastText)
    await letSubmissionReachTheBoundary()
    expectNoFileRequestYet()
    expect(sent.map((frame) => frame.content), 'the gateway received only the first message so far').toStrictEqual([firstText])

    accept(first, SESSION_A)
    finish(SESSION_A)
    await expectAttachedFrame(attachedText)
    if (third) {
      finish(SESSION_A)
      expect((await waitForFrame(lastText)).session_id).toBe(SESSION_A)
    }
    expect(creations, 'the original socket receipt was the only chat creation').toStrictEqual([])
    expect(sent.map((frame) => frame.content)).toStrictEqual(third ? [firstText, attachedText, lastText] : [firstText, attachedText])
  })

  it('keeps the queued local file after not-saved and sends it automatically after the first message is retried', async () => {
    startDraft()
    const firstText = 'First message needing one retry'
    const attachedText = 'Waiting message with the original local note'
    submit(firstText)
    const original = await waitForFrame(firstText)
    submit(attachedText, [localFile()])
    notSaved(original)
    await letSubmissionReachTheBoundary()
    expectNoFileRequestYet()
    expect(sent.map((frame) => frame.content)).toStrictEqual([firstText])

    visit(SESSION_B)
    const recovery = await openRecoveryList()
    expect(await recovery.findByText(attachedText, { exact: true }), 'the attached follow-up is still visible as waiting').toBeVisible()
    const originalPreview = await recovery.findByText(firstText, { exact: true })
    const firstRow = originalPreview.closest('[data-slot="callout"]') as HTMLElement
    fireEvent.click(within(firstRow).getByRole('button', { name: 'Open and send' }))
    const retry = await waitFor(() => {
      const attempts = sent.filter((frame) => frame.content === firstText)
      expect(attempts, 'only the first message is retried by the user').toHaveLength(2)
      return attempts[1]
    })
    expect(sent.map((frame) => frame.content), 'the file did not go out before the retry was confirmed').toStrictEqual([firstText, firstText])
    expectNoFileRequestYet()
    accept(retry, SESSION_A)
    finish(SESSION_A)
    await expectAttachedFrame(attachedText)
    expect(creations, 'retrying the original message did not let the attachment open its own chat').toStrictEqual([])
    expect(sent.map((frame) => frame.content)).toStrictEqual([firstText, firstText, attachedText])
  })

  it.each([false, true])('sends the later plain message in A with the first file upload failure set to %s', async (failed) => {
    creationId = SESSION_A
    const key = startDraft()
    uploadReply = deferred<Response>()
    const attachedText = 'First message with a slow local upload'
    const plainText = 'Following plain message during the upload'
    submit(attachedText, [localFile()])
    await waitFor(() => expect(uploads).toStrictEqual([EXPECTED_UPLOAD]))
    expect(app.useSessionStore.getState().activeSessionId, 'the first upload already belongs to saved chat A').toBe(SESSION_A)
    expect(creations).toStrictEqual([{ agent_id: agent.id, workspace_id: WORKSPACE_ID, new_chat_key: key }])
    expect(sent).toStrictEqual([])
    submit(plainText)
    await letSubmissionReachTheBoundary()
    if (!failed) expect.soft(sent, 'the plain message must not overtake the held attachment').toStrictEqual([])
    const reply = failed ? Response.json({ message: 'Fixture upload failed' }, { status: 503 }) : Response.json(FILE_RESPONSE)
    await act(async () => uploadReply?.resolve(reply))

    if (!failed) {
      // The old product may already have handed off the later text. Finish
      // that turn too so the evidence is wrong order, not a harness timeout.
      if (sent[0]?.content === plainText) finish(SESSION_A)
      const attached = await expectAttachedFrame(attachedText)
      expect.soft(sent[0], 'the file message is first on the wire').toBe(attached)
      finish(SESSION_A)
    }
    expect((await waitForFrame(plainText)).session_id, 'the plain message continues in the same saved chat').toBe(SESSION_A)
    expect(creations, 'neither success nor upload failure creates another chat').toStrictEqual([{ agent_id: agent.id, workspace_id: WORKSPACE_ID, new_chat_key: key }])
    expect(sent.map((frame) => frame.content)).toStrictEqual(failed ? [plainText] : [attachedText, plainText])
  })
})

async function mountFullComposer() {
  fullComposerMounted = true
  const { ChatScreen } = await import('../ChatScreen')
  const { useOmnipusRuntime } = await import('@/lib/omnipus-runtime')
  function RealChat() {
    const runtime = useOmnipusRuntime()
    return <QueryClientProvider client={app.queryClient}>
      <AssistantRuntimeProvider runtime={runtime}><ChatScreen /></AssistantRuntimeProvider>
    </QueryClientProvider>
  }
  const root = createRootRoute({ component: RealChat })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load(); render(<RouterProvider router={router} />) })
  await screen.findByTestId('chat-input')
}

const UPLOAD_QUEUE = {
  first: 'Plain first submission of this draft',
  attached: 'Held message with the local note',
  third: 'Plain text already waiting behind the attachment',
  fourth: 'New text submitted during the held upload',
} as const

async function pauseQueuedUpload(withTrailing: boolean) {
  const { first, attached, third } = UPLOAD_QUEUE
  const response = deferred<Response>()
  uploadReply = response
  submit(first)
  const firstFrame = await waitForFrame(first)
  submit(attached, [localFile()])
  if (withTrailing) submit(third)
  await letSubmissionReachTheBoundary()
  expectNoFileRequestYet()
  expect(sent.map((frame) => frame.content), 'the initial follow-ups really waited for the receipt').toStrictEqual([first])
  accept(firstFrame, SESSION_A)
  finish(SESSION_A)
  await waitFor(() => expect(uploads, 'the waiting file has started uploading to A').toStrictEqual([EXPECTED_UPLOAD]))
  expect(app.useSessionStore.getState().activeSessionId).toBe(SESSION_A)
  expect(sent.map((frame) => frame.content), 'the file has not reached the socket while its upload is held').toStrictEqual([first])
  return response
}

describe('An in-flight queued upload owns its place until it settles', () => {
  it('restores a failed queued file and sends the next waiting text in A without reopening or reconnecting', async () => {
    startDraft()
    await mountFullComposer()
    const { first, attached, third } = UPLOAD_QUEUE
    const upload = await pauseQueuedUpload(true)
    const connection = app.useConnectionStore.getState().connection
    await act(async () => upload.resolve(Response.json({ message: 'Fixture upload failed' }, { status: 503 })))

    const notice = await screen.findByText('Upload failed. Try again.', { exact: true })
    expect(notice).toBeVisible()
    await waitFor(() => expect(screen.getByTestId('chat-input'), 'the composer restores the failed attachment text').toHaveValue(attached))
    expect(screen.getByRole('button', { name: `Remove ${FILE_NAME}` }), 'the local file is still in the composer').toBeVisible()
    expect(app.useConnectionStore.getState()).toMatchObject({ connection, isConnected: true })
    expect(app.useSessionStore.getState().activeSessionId).toBe(SESSION_A)
    await waitFor(() => expect(sent.map((frame) => [frame.content, frame.session_id ?? null]),
      'the next held plain text sends once to A without a reconnection, click, route change or manual drain',
    ).toStrictEqual([[first, null], [third, SESSION_A]]))
    expect(creations).toStrictEqual([])
  })

  it('sends an older held text before a fresh fourth message captured during upload', async () => {
    startDraft()
    const { first, attached, third, fourth } = UPLOAD_QUEUE
    const upload = await pauseQueuedUpload(true)
    submit(fourth)
    await letSubmissionReachTheBoundary()
    await act(async () => upload.resolve(Response.json(FILE_RESPONSE)))
    await expectAttachedFrame(attached)

    // Finish actual turns only if the next frame is not out yet. Do not time
    // one message as a proxy for order: read the complete socket sequence.
    for (const count of [3, 4]) {
      if (sent.length < count) finish(SESSION_A)
      await waitFor(() => expect(sent.length, `message ${count} reached the socket`).toBeGreaterThanOrEqual(count))
    }
    expect(sent.map((frame) => [frame.content, frame.session_id ?? null])).toStrictEqual([
      [first, null], [attached, SESSION_A], [third, SESSION_A], [fourth, SESSION_A],
    ])
    expect(creations).toStrictEqual([])
  })

  it('requests the unload warning during the last queued upload but not after file handover', async () => {
    startDraft()
    const { first, attached } = UPLOAD_QUEUE
    const upload = await pauseQueuedUpload(false)
    expectNoUnsubmittedInput()
    expect.soft(beforeUnloadWasPrevented(), 'the in-flight attachment is still at risk even though it has left the waiting queue').toBe(true)
    await act(async () => upload.resolve(Response.json(FILE_RESPONSE)))
    await expectAttachedFrame(attached)
    expect(sent.map((frame) => [frame.content, frame.session_id ?? null])).toStrictEqual([[first, null], [attached, SESSION_A]])
    expect(app.useChatStore.getState()).toMatchObject({ outboundQueue: [], pendingDrainQueue: [] })
    expectNoUnsubmittedInput()
    expect(beforeUnloadWasPrevented(), 'nothing remains to lose after the attachment is handed over').toBe(false)
  })
})

function waitingChipFor(text: string) {
  const row = screen.queryAllByTestId('user-message').find((message) => within(message).queryByText(text, { exact: true }))
  return row ? within(row).queryByLabelText('Not sent yet, will be sent automatically') : null
}

it.each([
  { scenario: 'after an upload settles in another chat', otherUpload: true },
  { scenario: 'with no upload in another chat', otherUpload: false },
])('holds the next waiting message until its own chat finishes answering $scenario', async ({ otherUpload }) => {
  // jsdom gives the history viewport zero area; the real virtual list needs
  // a viewport to mount the waiting bubbles and their delivery chips.
  const viewportGeometry = (dimension: 'offsetHeight' | 'offsetWidth') => {
    const original = Object.getOwnPropertyDescriptor(HTMLElement.prototype, dimension)?.get
    if (!original) throw new Error(`Missing browser geometry getter: ${dimension}`)
    return vi.spyOn(HTMLElement.prototype, dimension, 'get').mockImplementation(function (this: HTMLElement) {
      return this.dataset.testid === 'virtualized-message-list' ? 800 : original.call(this)
    })
  }
  const height = viewportGeometry('offsetHeight')
  const width = viewportGeometry('offsetWidth')
  onTestFinished(() => { height.mockRestore(); width.mockRestore() })

  const otherText = 'Saved conversation message with a device file'
  const firstText = 'Start the new conversation answer'
  const attachedText = 'File follow-up waiting for the first answer'
  const waitingText = 'Text follow-up behind the file'
  const otherReply = otherUpload ? deferred<Response>() : undefined
  const attachedReply = deferred<Response>()
  uploadReply = otherReply
  secondChatUploadReply = attachedReply
  const wireOrder = () => sent.map((frame) => [frame.content, frame.session_id ?? null])

  if (otherReply) {
    visit(SESSION_A)
    submit(otherText, [localFile()])
    await waitFor(() => expect(uploads, 'the first conversation is already uploading').toStrictEqual([EXPECTED_UPLOAD]))
  }
  startDraft()
  await mountFullComposer()
  submit(firstText)
  const first = await waitForFrame(firstText)
  // Before the new chat's first receipt, these are waiting follow-ups, not
  // steering messages injected mid-turn into an already-established chat.
  submit(attachedText, [localFile()])
  submit(waitingText)
  await waitFor(() => {
    expect(waitingChipFor(attachedText), 'the file follow-up visibly waits before the first receipt').toBeVisible()
    expect(waitingChipFor(waitingText), 'the text follow-up visibly waits behind the file').toBeVisible()
  })
  expect(wireOrder()).toStrictEqual([[firstText, null]])
  accept(first, SESSION_B)
  finish(SESSION_B)
  const expectedRequests = [...(otherReply ? [EXPECTED_UPLOAD] : []), { ...EXPECTED_UPLOAD, session: SESSION_B }]
  await waitFor(() => expect(uploads, 'the file has left the waiting queue and is uploading to the second chat').toStrictEqual(expectedRequests))
  await waitFor(() => expect(waitingChipFor(waitingText), 'the text waits while its own upload starts').toBeVisible())
  expect(wireOrder()).toStrictEqual([[firstText, null]])

  if (otherReply) {
    await act(async () => otherReply.resolve(Response.json(FILE_RESPONSE)))
    const notice = screen.getByTestId('unsent-notice')
    const toggle = within(notice).queryByRole('button', { name: /not sent/i })
    if (toggle && toggle.getAttribute('aria-expanded') !== 'true') fireEvent.click(toggle)
    expect(await within(notice).findByText(otherText, { exact: true }), 'the other upload has settled and its message was recovered after the switch').toBeVisible()
    expect.soft(wireOrder(), 'settling the other upload does not send the waiting text').toStrictEqual([[firstText, null]])
    expect.soft(waitingChipFor(waitingText), 'the text still visibly waits after the other upload settles').toBeVisible()
  }

  await act(async () => attachedReply.resolve(Response.json(SECOND_CHAT_FILE_RESPONSE)))
  expect(await waitForFrame(attachedText)).toMatchObject({ session_id: SESSION_B, media: [SECOND_CHAT_FILE_REF] })
  expect(await screen.findByRole('button', { name: 'Stop generation' }), 'the file message has started an answer').toBeVisible()
  expect.soft(wireOrder(), 'only the file follow-up is sent before its answer ends').toStrictEqual([[firstText, null], [attachedText, SESSION_B]])
  expect.soft(waitingChipFor(waitingText), 'the text remains visibly waiting through the file answer').toBeVisible()
  finish(SESSION_B)
  expect((await waitForFrame(waitingText)).session_id).toBe(SESSION_B)
  expect(wireOrder(), 'the text sends exactly once, in its original chat').toStrictEqual([
    [firstText, null], [attachedText, SESSION_B], [waitingText, SESSION_B],
  ])
  expect(uploads).toStrictEqual(expectedRequests)
  expect(creations, 'the socket receipt is the only chat creation').toStrictEqual([])
})

function beforeUnloadWasPrevented() {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

function expectNoUnsubmittedInput() {
  const state = app.useChatStore.getState().draftState
  expect(state.unsent, 'there is no separate unsent recovery record').toStrictEqual([])
  for (const draft of Object.values(state.drafts)) {
    expect(draft, 'the composer and all other drafts have no leftover input').toMatchObject({ text: '', files: [], libraryPicks: [] })
  }
}

describe('Queued messages ask the browser to warn before a reload', () => {
  it.each([false, true])('prevents unload for a waiting follow-up (has local file: %s)', async (hasFile) => {
    startDraft()
    uploadReply = deferred<Response>()
    const firstText = 'First message still waiting for its receipt'
    const followText = 'Follow-up already submitted and waiting'
    submit(firstText)
    await waitForFrame(firstText)
    // Lose the connection while waiting for the receipt: both real submitted
    // types enter the queue, without the old file path starting a REST upload.
    act(() => app.useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' }))
    submit(followText, hasFile ? [localFile()] : [])
    await letSubmissionReachTheBoundary()
    expect(sent.map((frame) => frame.content), 'the follow-up has not been handed to the gateway').toStrictEqual([firstText])
    expectNoFileRequestYet()
    expectNoUnsubmittedInput()
    const { outboundQueue, pendingDrainQueue } = app.useChatStore.getState()
    expect([...outboundQueue, ...pendingDrainQueue]).toEqual([expect.objectContaining({ content: followText })])
    expect(beforeUnloadWasPrevented(), 'the warning covers submitted work still waiting to go out').toBe(true)
  })

  it('does not prevent unload with empty queues, drafts and unsent list', () => {
    const key = startDraft()
    expect(app.useChatStore.getState()).toMatchObject({ outboundQueue: [], pendingDrainQueue: [] })
    expectNoUnsubmittedInput()
    expect(beforeUnloadWasPrevented()).toBe(false)
    // Prove the same event would observe an actual, registered warning.
    act(() => app.updateDraft(key, (draft) => ({ ...draft, text: 'Not submitted' })))
    expect(beforeUnloadWasPrevented(), 'unsubmitted input exercises the already-registered listener').toBe(true)
    act(() => app.updateDraft(key, (draft) => ({ ...draft, text: '' })))
    expect(beforeUnloadWasPrevented()).toBe(false)
  })

  it('does not prevent unload once the submitted follow-up has gone out', async () => {
    visit(SESSION_A)
    const followText = 'Message submitted while this saved chat is disconnected'
    act(() => app.useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' }))
    submit(followText)
    await letSubmissionReachTheBoundary()
    expect(sent, 'the socket has not received the submitted message while disconnected').toStrictEqual([])
    expect(app.useChatStore.getState().outboundQueue).toEqual([expect.objectContaining({ content: followText })])
    expectNoUnsubmittedInput()
    expect.soft(beforeUnloadWasPrevented(), 'the event warns before the queue drains').toBe(true)
    act(() => {
      app.useConnectionStore.setState({ isConnected: true, reconnectPhase: null })
      app.useChatStore.getState().drainOutboundQueue()
    })
    expect((await waitForFrame(followText)).session_id).toBe(SESSION_A)
    expect(app.useChatStore.getState()).toMatchObject({ outboundQueue: [], pendingDrainQueue: [] })
    expectNoUnsubmittedInput()
    expect(beforeUnloadWasPrevented(), 'the warning goes away after the last waiting message is sent').toBe(false)
  })
})

async function manualEntryButton() {
  const byName = { name: 'Enter manually', exact: true } as const
  if (!screen.queryByRole('button', byName)) fireEvent.click(screen.getByTestId('composer-model-selector'))
  return screen.findByRole('button', byName)
}

async function switchProviderList(empty: boolean) {
  providersEmpty = empty
  await act(async () => { await app.queryClient.invalidateQueries({ queryKey: ['providers'] }) })
}

function manualField() { return screen.queryByRole('textbox', { name: 'Model slug' }) }

const UNFINISHED = 'openrouter/not-yet-confirmed'

describe('Leaving a manual entry unconfirmed does not change the chat choice', () => {
  it('lets Tab reach Back in the composer tab order and Enter cancel the manual text', async () => {
    providersEmpty = true
    localStorage.setItem(PICK_KEY, JSON.stringify({ [SESSION_A]: SAVED_HIGH }))
    visit(SESSION_A)
    await mountSurface()
    const user = userEvent.setup()
    const enter = await screen.findByRole('button', { name: /^Enter manually$/ })
    expect(enter).toHaveAttribute('tabindex', String(COMPOSER_PICKER_TAB_INDEX))
    await user.tab()
    expect(enter, 'the keyboard starts on the actual manual-entry control').toHaveFocus()
    await user.keyboard('{Enter}')
    const field = await screen.findByRole('textbox', { name: 'Model slug' })
    expect(field).toHaveFocus()
    await user.clear(field)
    await user.keyboard(UNFINISHED)
    expect(field).toHaveValue(UNFINISHED)
    expect(stored()).toStrictEqual({ [SESSION_A]: SAVED_HIGH })
    await user.tab()
    expect.soft(stored(), 'Tab itself must not save the unfinished name').toStrictEqual({ [SESSION_A]: SAVED_HIGH })
    const back = screen.getByRole('button', { name: /Back to catalogue picker/i })
    expect(back, 'Tab from the field reaches the real Back control').toHaveFocus()
    await user.keyboard('{Enter}')
    expect(manualField(), 'Enter activated Back and closed the field').not.toBeInTheDocument()
    expect(stored()).toStrictEqual({ [SESSION_A]: SAVED_HIGH })
    expect(app.modelChoiceNow(SESSION_A)).toStrictEqual({ model_name: SAVED_HIGH.model, provider: SAVED_HIGH.provider, reasoning_effort: SAVED_HIGH.effort })
  })

  it('does not restore, save or focus unfinished text after the list recovers and becomes empty again', async () => {
    providersEmpty = true
    visit(SESSION_A)
    await mountSurface()
    const user = userEvent.setup()
    await user.click(await manualEntryButton())
    const field = await screen.findByRole('textbox', { name: 'Model slug' })
    await user.type(field, UNFINISHED)
    expect(field).toHaveValue(UNFINISHED)
    expect(stored(), 'the typed text is unconfirmed before recovery').toStrictEqual({})
    await switchProviderList(false)
    await waitFor(() => expect(manualField(), 'the working list replaced the manual field').not.toBeInTheDocument())
    await switchProviderList(true)
    const control = await waitFor(() => manualField() ?? screen.getByRole('button', { name: /^Enter manually$/ }))
    let displayed: HTMLElement
    if (control instanceof HTMLInputElement) {
      displayed = control
      expect.soft(displayed, 'the input must not take focus by itself').not.toHaveFocus()
    } else {
      await user.click(control)
      displayed = await screen.findByRole('textbox', { name: 'Model slug' })
    }
    expect.soft(displayed, 'not even an explicit reopen recovers the unfinished value').toHaveValue('')
    expect(stored(), 'list recovery did not save any unfinished name').toStrictEqual({})
  })

  it('confirms the focused text for old chat A on navigation without opening or saving it in B', async () => {
    providersEmpty = true
    visit(SESSION_A)
    await mountSurface(false, true)
    const user = userEvent.setup()
    await user.click(await manualEntryButton())
    const field = await screen.findByRole('textbox', { name: 'Model slug' })
    await user.type(field, UNFINISHED)
    expect(field).toHaveFocus()
    expect(field).toHaveValue(UNFINISHED)
    expect(stored(), 'the name is not saved until leaving the focused field').toStrictEqual({})

    // Clicking an actual focusable navigation control generates blur before
    // navigation; directly changing the store would not model this action.
    const openB = screen.getByRole('button', { name: 'Open chat B' })
    await user.pointer({ keys: '[MouseLeft>]', target: openB })
    await user.pointer({ keys: '[/MouseLeft]', target: openB })
    expect(app.useSessionStore.getState().activeSessionId).toBe(SESSION_B)
    expect.soft(manualField(), 'B does not inherit the open manual field').not.toBeInTheDocument()
    expect.soft(screen.getByTestId('composer-model-selector')).not.toHaveTextContent(UNFINISHED)
    expect.soft(stored()[SESSION_A]?.model, 'the blur confirmed the name for A').toBe(UNFINISHED)
    expect.soft(Object.keys(stored()), 'only old chat A received a saved name').toStrictEqual([SESSION_A])
    await user.click(screen.getByRole('button', { name: 'Open chat A' }))
    expect(app.useSessionStore.getState().activeSessionId).toBe(SESSION_A)
    expect.soft(manualField(), 'A shows no resurrected editing field on return').not.toBeInTheDocument()
    expect(stored()[SESSION_B], 'neither navigation saved a choice for B').toBeUndefined()
  })
})

describe('The waiting-message list opens the conversation that owns the message', () => {
  it('uses the saved chat name and opens that chat after its first message was confirmed while away', async () => {
    startDraft()
    const firstText = 'First message for a newly named chat'
    const followText = 'Waiting message shown in the recovery list'
    const laterText = 'New message after opening that named chat'
    submit(firstText)
    const first = await waitForFrame(firstText)
    submit(followText)
    visit(SESSION_B)
    accept(first, SESSION_A)
    finish(SESSION_A)
    expect(app.useSessionStore.getState().activeSessionId).toBe(SESSION_B)
    await letSubmissionReachTheBoundary()
    expect(sent.map((frame) => frame.content), 'the waiting message has not been sent behind the person’s back').toStrictEqual([firstText])

    const recovery = await openRecoveryList()
    await waitFor(() => expect(app.queryClient.getQueryState(['sessions'])?.status, 'the real session list loaded the saved title').toBe('success'))
    const preview = await recovery.findByText(followText, { exact: true })
    const row = within(preview.closest('[data-slot="callout"]') as HTMLElement)
    expect.soft(row.queryByText(session(SESSION_A).title!, { exact: true }), 'the waiting row names the saved chat').toBeVisible()
    expect.soft(row.queryByText(/New chat with .* not saved yet/i), 'a saved conversation is not labelled as a new draft').not.toBeInTheDocument()
    await userEvent.setup().click(row.getByRole('button', { name: 'Open and send' }))
    expect(app.useSessionStore.getState().activeSessionId, 'the recovery action opens the saved chat, not another draft').toBe(SESSION_A)
    expect((await waitForFrame(followText)).session_id).toBe(SESSION_A)
    finish(SESSION_A)
    submit(laterText)
    expect((await waitForFrame(laterText)).session_id).toBe(SESSION_A)
    expect(sent.map((frame) => [frame.content, frame.session_id ?? null])).toStrictEqual([
      [firstText, null], [followText, SESSION_A], [laterText, SESSION_A],
    ])
    expect(creations, 'recovering a saved chat does not create another one').toStrictEqual([])
  })

  it('keeps the not-saved label and reopens the original draft while the first message is unconfirmed', async () => {
    const key = startDraft()
    const firstText = 'First message whose confirmation is still pending'
    const followText = 'Waiting follow-up for the original draft'
    submit(firstText)
    await waitForFrame(firstText)
    submit(followText)
    visit(SESSION_B)
    const recovery = await openRecoveryList()
    const preview = await recovery.findByText(followText, { exact: true })
    const row = within(preview.closest('[data-slot="callout"]') as HTMLElement)
    expect(row.getByText(`New chat with ${agent.name}, not saved yet`, { exact: true })).toBeVisible()
    await userEvent.setup().click(row.getByRole('button', { name: 'Open and send' }))
    expect(app.openDraftKey(), 'the action returned to the original unconfirmed draft key').toBe(key)
    expect(sent.map((frame) => frame.content), 'the waiting message is not a second first message').toStrictEqual([firstText])
    expect(creations).toStrictEqual([])
  })
})

describe('Named sends read the saved chat choice without a picker', () => {
  it.each([
    { kind: 'saved model, provider and effort', row: SAVED_HIGH,
      expected: { model_name: SAVED_HIGH.model, provider: SAVED_HIGH.provider, reasoning_effort: SAVED_HIGH.effort }, warnings: 0 },
    { kind: 'damaged row', row: { model: 42, provider: null }, expected: {}, warnings: 1 },
  ])('sends to the saved chat with $kind before any model box is shown', async ({ row, expected, warnings }) => {
    visit(SESSION_A)
    expect(app.useChatStore.getState(), 'a picker never populated the working copy').toMatchObject({
      nextChoiceKey: null, nextModel: null,
    })
    expect(screen.queryByTestId('composer-model-selector')).not.toBeInTheDocument()
    localStorage.setItem(PICK_KEY, JSON.stringify({ [SESSION_A]: row }))
    const storageWarnings = () => app.useUiStore.getState().toasts.filter((toast) => toast.testId === 'model-choice-storage-warning')
    expect(storageWarnings()).toHaveLength(0)

    const text = 'Mark and ask in the saved chat'
    await act(async () => {
      await app.sendToChat('Mark & ask', {
        text, sessionId: SESSION_A, agentId: agent.id, workspaceId: WORKSPACE_ID, files: [], model: app.modelChoiceNow(SESSION_A),
      })
    })
    const frame = await waitForFrame(text)
    expect(sent.map((message) => message.session_id), 'the send continued in the named chat only').toStrictEqual([SESSION_A])
    expect.soft(fields(frame), 'the outgoing choice comes from the saved row, not the empty working copy').toStrictEqual(expected)
    expect(storageWarnings(), 'one visible warning for damaged storage, no warning for a valid row').toHaveLength(warnings)
  })
})

describe('Queued messages continue the conversation that received the first message', () => {
  it.each([2, 3])('keeps %i quick messages in one chat in the order written', async (count) => {
    const draft = startDraft()
    const firstText = 'First message of the draft'
    const waiting = ['Second message typed before receipt', 'Third message typed before receipt'].slice(0, count - 1)
    submit(firstText)
    const first = await waitForFrame(firstText)
    expect(first).toMatchObject({ origin: { kind: 'new_chat', new_chat_key: draft } })
    expect(first).not.toHaveProperty('session_id')
    expect(fields(first)).toStrictEqual({})
    for (const text of waiting) submit(text)
    expect(sent.map((frame) => frame.content), 'the follow-ups are genuinely held before receipt').toStrictEqual([firstText])
    accept(first, SESSION_A)
    expect(app.useSessionStore.getState().activeSessionId, 'the receipt opens the same saved chat').toBe(SESSION_A)
    expect(app.useChatStore.getState().isStreaming, 'pick X before the first answer ends').toBe(true)
    const page = await mountSurface()
    await pickX()
    expect(sent.map((frame) => frame.content), 'the older follow-ups are still waiting while A answers').toStrictEqual([firstText])
    finish(SESSION_A)
    for (const [index, text] of waiting.entries()) {
      const follow = await waitForFrame(text)
      expect.soft(follow.session_id, 'a follow-up must not start a second chat').toBe(SESSION_A)
      expect.soft(fields(follow), 'the model picked after submission does not alter this queued message').toStrictEqual({})
      if (!follow.session_id) {
        // A missing session id requests a new chat at the socket boundary.
        // Give that erroneous request an ID to expose preference leaks too.
        const unintended = `${EXTRA_CHAT}-${index}`
        accept(follow, unintended)
        finish(unintended)
      } else {
        finish(SESSION_A)
      }
    }
    expect.soft(sent.map((frame) => frame.content), 'wire order matches composer order').toStrictEqual([firstText, ...waiting])
    expect.soft(Object.keys(stored()), 'only the real first chat may keep the later model pick').toStrictEqual([SESSION_A])
    page.unmount()
    const oldStore = app.useChatStore
    await freshPage()
    expect(app.useChatStore).not.toBe(oldStore)
    visit(SESSION_A)
    await mountSurface()
    expect(screen.getByTestId('composer-model-selector')).toHaveTextContent(X.model_name)
    expect(app.modelChoiceNow(SESSION_A)).toStrictEqual(X)
    expect(Object.keys(stored()), 'reloading must not recover a model pick in another chat').toStrictEqual([SESSION_A])
  })

  it('keeps the follow-up in A when its receipt arrives while B is open', async () => {
    startDraft()
    const firstText = 'First message confirmed while another chat is open'
    const followText = 'Follow-up waiting to return to A'
    submit(firstText)
    const first = await waitForFrame(firstText)
    submit(followText)
    visit(SESSION_B)
    accept(first, SESSION_A)
    expect(app.useSessionStore.getState().activeSessionId, 'the background receipt does not pull the person out of B').toBe(SESSION_B)
    act(() => app.useChatStore.getState().drainOutboundQueue())
    await letSubmissionReachTheBoundary()
    expect(sent.map((frame) => frame.content), 'the follow-up does not leave while B is open').toStrictEqual([firstText])

    visit(SESSION_A)
    await mountSurface()
    await pickX()
    finish(SESSION_A)
    const follow = await waitForFrame(followText)
    expect.soft(follow.session_id, 'the queued follow-up continues A, never B or a new chat').toBe(SESSION_A)
    expect.soft(fields(follow), 'the choice was frozen before X was picked').toStrictEqual({})
    expect(sent.map((frame) => frame.content)).toStrictEqual([firstText, followText])
  })

  it('keeps a follow-up visible and held when the first message was not saved', async () => {
    startDraft()
    const firstText = 'First message the server did not save'
    const followText = 'Follow-up waiting for the first message'
    submit(firstText)
    const first = await waitForFrame(firstText)
    submit(followText)
    act(() => app.useChatStore.getState().handleFrame({
      type: 'error', client_message_id: first.client_message_id, first_message_error: 'not_saved', message: 'Not saved',
    }))
    visit(SESSION_B)
    act(() => app.useChatStore.getState().drainOutboundQueue())
    expect(sent.map((frame) => frame.content), 'the held text did not become a new first message').toStrictEqual([firstText])
    await mountSurface(true)
    const notice = screen.getByTestId('unsent-notice')
    const listToggle = within(notice).queryByRole('button', { name: /not sent/i })
    if (listToggle && listToggle.getAttribute('aria-expanded') !== 'true') fireEvent.click(listToggle)
    const preview = await within(notice).findByText(followText, { exact: true })
    expect(preview).toBeVisible()
    const recoveryRow = preview.closest('[data-slot="callout"]') as HTMLElement
    expect(within(recoveryRow).getByRole('button', { name: 'Open and send' }), 'held text has a recovery action').toBeEnabled()
    expect(sent.map((frame) => frame.content), 'showing recovery does not trigger a new chat').toStrictEqual([firstText])
  })
})
