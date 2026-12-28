// Real queued composer submissions and receipt handling, with the actual
// picker and unsent notice when the result is visible. Only HTTP, the socket
// peer, and browser facilities missing from jsdom are substituted.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import { agent, DEFAULT_MODEL, LATEST_CHOICE, SESSION_A, SESSION_B, WORKSPACE_ID,
  installSessionReturnBrowser, installSessionReturnNetwork, providers, session } from '../../../../tests/session-return/fixtures'

const PICK_KEY = 'omnipus.sessionModelChoice.v1'
const EXTRA_CHAT = 'unintended-second-chat'
const X = { model_name: LATEST_CHOICE, provider: 'openrouter' } as const
const SAVED_HIGH = { model: DEFAULT_MODEL, provider: 'openrouter', effort: 'high' } as const
const COMPOSER_PICKER_TAB_INDEX = 4 // OmnipusComposer's actual ModelPicker tab stop.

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
let emptyList: boolean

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
  emptyList = false
  restoreBrowser = installSessionReturnBrowser()
  unexpected = installSessionReturnNetwork({ sessions: [SESSION_A, SESSION_B, EXTRA_CHAT].map((id) => session(id)) })
  const fetchFixture = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    if (url.pathname === '/api/v1/providers' && emptyList) {
      return Response.json(providers.map((provider) => ({ ...provider, models: [] })))
    }
    return fetchFixture(input, init)
  }))
  await freshPage()
})

afterEach(() => {
  cleanup()
  app?.queryClient.clear()
  restoreBrowser()
  vi.unstubAllGlobals()
  expect(unexpected, 'no test reaches an undeclared server endpoint').toEqual([])
})

async function mountSurface(recovery = false) {
  const { ModelPicker, UnsentNotice, queryClient } = app
  await Promise.all([
    queryClient.fetchQuery({ queryKey: ['agents'], queryFn: app.fetchAgents }),
    queryClient.fetchQuery({ queryKey: ['providers'], queryFn: app.fetchProviders }),
    queryClient.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: app.fetchProvidersCatalog }),
  ])
  return render(<QueryClientProvider client={queryClient}>
    {recovery ? <UnsentNotice focusComposer={() => {}} /> : <ModelPicker tabIndex={COMPOSER_PICKER_TAB_INDEX} />}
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

function submit(text: string) {
  act(() => {
    app.updateDraft(app.openDraftKey(), (draft) => ({ ...draft, text }))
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
