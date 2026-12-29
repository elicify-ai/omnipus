import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Agent, Provider, ProvidersCatalog, SessionHistoryResponse } from '@/lib/api/generated/openapi-types'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import type { ChatMessage } from '@/store/chat/types'
import { deferred, entry, page, STAMP } from '../../../../tests/chat-history-paging/fixtures'
import { agent, installSessionReturnBrowser, installSessionReturnNetwork, providers, WORKSPACE_ID } from '../../../../tests/session-return/fixtures'

const OLD_MODEL = 'example/earlier-model'
const OTHER_SESSION = 'another-saved-chat'
const RELEASED_MODEL_KEY = 'omnipus.sessionModelChoice.v1'
const EFFORT_ONLY_KEY = 'omnipus.sessionEffortChoice.v1'
const CURRENT_MODEL = 'example/current-model'
const SESSION = 'model-box-saved-chat'
const PRIMARY = { ...providers[0], id: 'fixture-primary', name: 'fixture-primary', display_name: 'Primary', models: [CURRENT_MODEL] }
const BACKUP = { ...providers[1], id: 'fixture-backup', name: 'fixture-backup', display_name: 'Backup', models: [OLD_MODEL] }
const SINGLE = [PRIMARY]
const BOTH = [{ ...PRIMARY, models: [CURRENT_MODEL, OLD_MODEL] }, BACKUP]
const THIRD_MODEL = 'example/changed-model'
const WITH_THIRD = [{ ...BOTH[0], models: [...BOTH[0].models, THIRD_MODEL] }, BACKUP]
const RELEASED_PICK = { model: OLD_MODEL, provider: BACKUP.id, effort: 'low' }
const OLD_ANSWER = entry(1, { role: 'assistant', content: 'An earlier answer', model: OLD_MODEL })
const CLEAR_MARKER = entry(2, { role: 'system', content: 'Conversation context cleared' })
const CLEAR_REPLY = entry(3, {
  role: 'assistant', content: 'Context cleared. The conversation and its history are kept; the assistant continues from here with a fresh context.',
})

// Only the server replies and the socket are substituted. Reload starts the
// page again with fresh stores and leaves browser storage intact.
async function loadPageModules() {
  const { ModelPicker } = await import('./ModelPicker')
  const { useChatStore } = await import('@/store/chat')
  const { useConnectionStore } = await import('@/store/connection')
  const { useSessionStore } = await import('@/store/session')
  const { useWorkspacesStore } = await import('@/store/workspacesStore')
  const { enterNewChat } = await import('@/store/session/newChatKey')
  const { useOmnipusRuntime } = await import('@/lib/omnipus-runtime')
  const { fetchAgents, fetchProviders, fetchProvidersCatalog } = await import('@/lib/api')
  const { queryClient } = await import('@/lib/queryClient')
  const { runWebEffortCommand } = await import('@/lib/effort/chatEffortChoice')
  return {
    ModelPicker, useChatStore, useConnectionStore, useSessionStore, useWorkspacesStore,
    enterNewChat, useOmnipusRuntime, fetchAgents, fetchProviders, fetchProvidersCatalog, queryClient, runWebEffortCommand,
  }
}

type Page = Awaited<ReturnType<typeof loadPageModules>>
type MessageFrame = Extract<ClientFrame, { type: 'message' }>
const sent: ClientFrame[] = []
const inquiry = 'Which model is answering this message?'
let current: Page
let restoreBrowser: () => void
let unexpectedRequests: string[]
let offered: Provider[]
let agentModel: string
let historyReply: () => SessionHistoryResponse | Promise<SessionHistoryResponse>
let agentsReply: () => Agent[] | Promise<Agent[]>
let catalogReply: () => ProvidersCatalog | Promise<ProvidersCatalog>

function agents(): Agent[] {
  return [{ ...agent, model: agentModel, provider: PRIMARY.id }]
}

function catalog(): ProvidersCatalog {
  return {
    schema_version: '2.0.0', version: 'v2026.12.28', updated_at: STAMP, source: 'test fixture',
    served_from: 'embedded', stale: false,
    default_resize_limits: { long_edge_px: 2000, max_bytes: 5242880 },
    providers: offered.map((provider) => ({
      id: provider.id, name: provider.display_name!, company: provider.display_name!,
      api: `https://${provider.id}.invalid/v1`, protocol: 'openai-compatible', tier: 'standard',
      auth_methods: ['api_key'], aliases: [], locality: 'cloud',
      models: (provider.models ?? []).map((id) => ({
        id, name: id, context_window: 128000, max_output_tokens: 8192,
        input_modalities: ['text'], tool_call: true, status: 'active',
        ...(id !== OLD_MODEL || provider.id === BACKUP.id ? { reasoning: { levels: ['low', 'high'], switch: false } } : {}),
      })),
    })),
  }
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  sent.length = 0
  offered = SINGLE
  agentModel = CURRENT_MODEL
  historyReply = () => page([OLD_ANSWER], { sessionId: SESSION })
  agentsReply = agents
  catalogReply = catalog
  restoreBrowser = installSessionReturnBrowser()
  unexpectedRequests = installSessionReturnNetwork()
  const elsewhere = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'GET') {
      switch (url.pathname) {
        case '/api/v1/agents': return Response.json(await agentsReply())
        case '/api/v1/providers': return Response.json(offered)
        case '/api/v1/providers/catalog': return Response.json(await catalogReply())
        case `/api/v1/sessions/${SESSION}/messages`: return Response.json(await historyReply())
        case `/api/v1/sessions/${OTHER_SESSION}/messages`: return Response.json(page([], { sessionId: OTHER_SESSION }))
      }
    }
    return elsewhere(input, init)
  }))
})

afterEach(() => {
  cleanup()
  current?.queryClient.clear()
  restoreBrowser()
  vi.unstubAllGlobals()
  expect(unexpectedRequests, 'every HTTP request has a declared reply').toEqual([])
})

async function openPage(chat: 'saved' | 'new' = 'saved', warm = true) {
  vi.resetModules()
  current = await loadPageModules()
  const app = current
  const client = app.queryClient
  const transport = {
    send: (frame: ClientFrame) => { sent.push(structuredClone(frame)); return true },
    close: () => {},
    isConnected: true,
  } as unknown as WsConnection
  act(() => {
    app.useConnectionStore.setState({ connection: transport, isConnected: true })
    app.useWorkspacesStore.getState().setActiveWorkspaceId(WORKSPACE_ID)
    if (chat === 'new') app.enterNewChat(WORKSPACE_ID, agent.id)
    else app.useSessionStore.getState().setActiveSession(SESSION, agent.id)
  })
  // Install providers first; the tests can hold agents and catalogue independently.
  await client.fetchQuery({ queryKey: ['providers'], queryFn: app.fetchProviders })
  if (warm) await Promise.all([
    client.fetchQuery({ queryKey: ['agents'], queryFn: app.fetchAgents }),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: app.fetchProvidersCatalog }),
  ])
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
  return {
    app,
    mount: () => {
      const picker = render(<app.ModelPicker />, { wrapper: Wrapper })
      const runtime = renderHook(() => app.useOmnipusRuntime(), { wrapper: Wrapper })
      // Watch the refreshed list independently of what the picker chooses to show.
      const list = renderHook(() => useQuery({ queryKey: ['agents'], queryFn: app.fetchAgents }), { wrapper: Wrapper })
      return {
        list: list.result,
        refreshAgents: async (model: string) => {
          agentModel = model
          await act(async () => { await client.refetchQueries({ queryKey: ['agents'], exact: true }) })
          await waitFor(() => expect(list.result.current.data?.[0]?.model, 'the refreshed agents list reached the page').toBe(model))
        },
        send: async (content = inquiry) => {
          const count = messagesSent().length
          act(() => { runtime.result.current.thread.composer.setText(content) })
          const shown = boxModel()
          await act(async () => { await runtime.result.current.thread.composer.send() })
          const messages = messagesSent()
          expect(messages, `the composer must send exactly one frame for ${JSON.stringify(content)}`).toHaveLength(count + 1)
          const frame = messages[count]
          expect(frame.content, 'the captured frame is the message just sent').toBe(content)
          return { shown, frame }
        },
        unmount: () => {
          list.unmount()
          runtime.unmount()
          picker.unmount()
          client.clear()
        },
      }
    },
  }
}

function messagesSent(): MessageFrame[] {
  return sent.filter((frame): frame is MessageFrame => frame.type === 'message')
}

function box() {
  return screen.getByTestId('composer-model-selector')
}

function boxModel(): string {
  // The warning badge, when present, is separate from the model text.
  return box().querySelector('span > span')?.textContent?.trim() ?? ''
}

function frameChoiceFields(frame: MessageFrame) {
  return Object.fromEntries(Object.entries(frame.metadata ?? {}).filter(([key]) =>
    key === 'model_name' || key === 'provider' || key === 'reasoning_effort'))
}

function expectAgentSend(
  { shown, frame }: { shown: string; frame: MessageFrame },
  model = CURRENT_MODEL,
  effort?: string,
) {
  expect({ shown, choiceFields: frameChoiceFields(frame) }, 'the box follows the agent and the frame has no model or provider override').toStrictEqual({
    shown: model, choiceFields: effort === undefined ? {} : { reasoning_effort: effort },
  })
}

async function readHistory(app: Page, expectedModel = OLD_MODEL) {
  await act(async () => { await app.useChatStore.getState().loadLatestHistory(SESSION) })
  const state = app.useChatStore.getState()
  expect(state.sessionsById[SESSION]?.history.historyLoaded, 'the saved history was loaded').toBe(true)
  expect(state.messages.find((message) => message.id === OLD_ANSWER.id)?.model, 'the saved answer kept its model').toBe(expectedModel)
}

async function openOptions() {
  fireEvent.click(box())
  return screen.findByRole('listbox')
}

function option(list: HTMLElement, provider: string, model: string) {
  const group = within(list).getByRole('group', { name: provider })
  return within(group).getByRole('option', { name: (name) => name.includes(model) })
}

function expectPickedPair({ shown, frame }: { shown: string; frame: MessageFrame }, model: string, provider: string) {
  expect(shown, 'the box shows the picked model just before sending').toBe(model)
  expect({ model: frame.metadata?.model_name, provider: frame.metadata?.provider }, 'the message carries the exact selected pair').toEqual({ model, provider })
}

async function chooseEffort(name: string | RegExp) {
  fireEvent.click(await screen.findByTestId('effort-chip'))
  fireEvent.click(await screen.findByRole('radio', { name }))
}

async function chooseModel(provider: string, model: string) {
  fireEvent.click(option(await openOptions(), provider, model))
  await screen.findByRole('combobox', { expanded: false })
}

function finishMessage(app: Page, seq: number) {
  act(() => app.useChatStore.getState().handleFrame({
    type: 'done', session_id: SESSION, turn_id: `finished-turn-${seq}`, message_id: `finished-answer-${seq}`, seq,
  }))
}

async function clearViaManualField(app: Page) {
  const previous = offered
  // Manual entry is the existing clear control when the connected-model list is empty.
  offered = []
  try {
    await act(async () => { await app.queryClient.refetchQueries({ queryKey: ['providers'], exact: true }) })
    fireEvent.click(await screen.findByRole('button', { name: 'Enter manually' }))
    const field = screen.getByRole('textbox', { name: 'Model slug' })
    fireEvent.change(field, { target: { value: '' } })
    expect(field, 'the user cleared the editable choice').toHaveValue('')
    fireEvent.keyDown(field, { key: 'Enter', code: 'Enter' })
    fireEvent.click(screen.getByTestId('composer-model-selector-use-catalog'))
  } finally {
    offered = previous
    await act(async () => { await app.queryClient.refetchQueries({ queryKey: ['providers'], exact: true }) })
  }
  // Wait for the list-backed control, not for the value the test is checking.
  await screen.findByRole('combobox', { expanded: false })
}

function savedPicks(): unknown {
  return JSON.parse(localStorage.getItem(RELEASED_MODEL_KEY) ?? '{}')
}

function writeReleasedPicks(picks: Record<string, { model: string; provider: string; effort?: string }>) {
  localStorage.setItem(RELEASED_MODEL_KEY, JSON.stringify(picks))
}

describe('The model box names the model that will answer', () => {
  it('follows the agent even when two providers offer an earlier model', async () => {
    offered = BOTH
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()

    expectAgentSend(await screenPage.send())
  })

  it('shows and follows the agent when the only provider no longer offers the saved model', async () => {
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()

    expectAgentSend(await screenPage.send())
  })

  it('still shows and follows the agent when unavailable model history arrives late', async () => {
    const opened = await openPage()
    const lateHistory = deferred<SessionHistoryResponse>()
    const requestStarted = deferred<void>()
    historyReply = () => { requestStarted.resolve(); return lateHistory.promise }
    const screenPage = opened.mount()
    const reading = readHistory(opened.app)
    // Keep the response outstanding until the picker has finished opening.
    await requestStarted.promise
    expect(opened.app.useChatStore.getState().messages, 'no history arrived before the picker opened').toEqual([])
    expect(boxModel(), 'before the saved answer arrives the open box shows the current model').toBe(CURRENT_MODEL)
    lateHistory.resolve(page([OLD_ANSWER], { sessionId: SESSION }))
    await reading

    expectAgentSend(await screenPage.send())
  })

  it('shows and follows the agent after reloading a chat with an unavailable saved model', async () => {
    const first = await openPage()
    await readHistory(first.app)
    first.mount().unmount()
    const reloaded = await openPage()
    expect(reloaded.app.useChatStore, 'the reload discarded the old page state').not.toBe(first.app.useChatStore)
    await readHistory(reloaded.app)
    const screenPage = reloaded.mount()

    expectAgentSend(await screenPage.send())
  })

  it('shows and follows the agent on the next ordinary message after /clear', async () => {
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()
    const { frame } = await screenPage.send('/clear')
    expect(frame.session_id, '/clear is sent to the same conversation').toBe(SESSION)
    // The clear reply does not have a model and the fresh view starts at its divider.
    historyReply = () => page([CLEAR_MARKER, CLEAR_REPLY], {
      sessionId: SESSION,
      earlier: true,
      info: {
        stop_reason: 'clear', stopped_at_clear: true,
        latest_clear: { entry_id: CLEAR_MARKER.id, history_position: CLEAR_MARKER.history_position! },
      },
    })
    act(() => opened.app.useChatStore.getState().handleFrame({
      type: 'done', session_id: SESSION, turn_id: 'clear-turn', message_id: CLEAR_REPLY.id, seq: 1,
    }))
    await waitFor(() => {
      const { messages } = opened.app.useChatStore.getState()
      expect(messages[0]?.content, 'the post-clear view was installed').toBe(CLEAR_MARKER.content)
      expect(messages.some((message) => message.id === OLD_ANSWER.id), 'the earlier answer is outside the cleared view').toBe(false)
    })

    expectAgentSend(await screenPage.send())
  })

  it('shows the refreshed agent model on the first send in an empty chat', async () => {
    agentModel = OLD_MODEL
    offered = BOTH
    const opened = await openPage('new')
    const screenPage = opened.mount()
    expect(boxModel(), 'the empty chat opened before the agent model changed').toBe(OLD_MODEL)
    expect(opened.app.useSessionStore.getState().activeSessionId, 'the chat has no server session yet').toBeNull()
    expect(opened.app.useChatStore.getState().messages, 'there is no history to set the model').toEqual([])

    await screenPage.refreshAgents(CURRENT_MODEL)

    // The test ends at the first request, before any server receipt. Keep
    // its delivery deadline on a test clock so it cannot outlive this test.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      const outgoing = await screenPage.send()
      expect(outgoing.frame.origin?.kind, 'the first request belongs to the new chat').toBe('new_chat')
      expectAgentSend(outgoing)
    } finally {
      screenPage.unmount()
      vi.useRealTimers()
    }
  })

  it('sends the picked provider for a shared model both before and after reload', async () => {
    offered = BOTH
    historyReply = () => page([{ ...OLD_ANSWER, model: CURRENT_MODEL }], { sessionId: SESSION })
    const first = await openPage()
    await readHistory(first.app, CURRENT_MODEL)
    const before = first.mount()
    fireEvent.click(option(await openOptions(), BACKUP.display_name, OLD_MODEL))
    await waitFor(() => expect(boxModel(), 'the backup row was picked').toBe(OLD_MODEL))
    expectPickedPair(await before.send(), OLD_MODEL, BACKUP.id)

    before.unmount()
    const reloaded = await openPage()
    expect(reloaded.app.useChatStore, 'the reload discarded the old page state').not.toBe(first.app.useChatStore)
    await readHistory(reloaded.app, CURRENT_MODEL)
    const after = reloaded.mount()
    const list = await openOptions()
    expect(option(list, BACKUP.display_name, OLD_MODEL)).toHaveAttribute('data-chosen', 'true')
    expect(option(list, PRIMARY.display_name, OLD_MODEL)).not.toHaveAttribute('data-chosen', 'true')
    fireEvent.click(box())
    expectPickedPair(await after.send(), OLD_MODEL, BACKUP.id)
  })

  it('keeps the Default row as an own pick when a different saved model arrives', async () => {
    offered = BOTH
    const opened = await openPage()
    const screenPage = opened.mount()
    const row = option(await openOptions(), PRIMARY.display_name, CURRENT_MODEL)
    expect(within(row).getByText('Default', { exact: true })).toBeVisible()
    fireEvent.click(row)
    await screen.findByRole('combobox', { expanded: false })
    await readHistory(opened.app)
    expectPickedPair(await screenPage.send(), CURRENT_MODEL, PRIMARY.id)

    // Reopen after the agent changes: an own pick keeps the row that was
    // chosen, not whichever model now has the Default badge.
    screenPage.unmount()
    agentModel = OLD_MODEL
    const reloaded = await openPage()
    await readHistory(reloaded.app)
    const after = reloaded.mount()
    expectPickedPair(await after.send(), CURRENT_MODEL, PRIMARY.id)
  })
})

describe('A chat without a model pick follows its agent', () => {
  it('updates the box and omits the model and provider after agents refresh in an open saved chat', async () => {
    offered = WITH_THIRD
    const opened = await openPage()
    const screenPage = opened.mount()
    await readHistory(opened.app)
    await screenPage.refreshAgents(THIRD_MODEL)

    expectAgentSend(await screenPage.send(), THIRD_MODEL)
  })

  it('a completed ordinary send does not freeze the model on the next send', async () => {
    offered = WITH_THIRD
    const opened = await openPage()
    const screenPage = opened.mount()
    const first = await screenPage.send('First ordinary message')
    finishMessage(opened.app, 1)
    await screenPage.refreshAgents(THIRD_MODEL)
    const second = await screenPage.send('Second ordinary message after agent settings change')

    expectAgentSend(second, THIRD_MODEL)
    expectAgentSend(first)
    expect(savedPicks(), 'neither ordinary send wrote a browser model pick').toStrictEqual({})
  })

  it('loads the changed agent model instead of the model on the last answer after reload', async () => {
    offered = WITH_THIRD
    historyReply = () => page([{ ...OLD_ANSWER, model: CURRENT_MODEL }], { sessionId: SESSION })
    const first = await openPage()
    await readHistory(first.app, CURRENT_MODEL)
    const before = first.mount()
    expect(boxModel(), 'the first page showed the agent model that answered previously').toBe(CURRENT_MODEL)
    before.unmount()

    agentModel = THIRD_MODEL
    const reloaded = await openPage()
    expect(reloaded.app.useSessionStore).not.toBe(first.app.useSessionStore)
    await readHistory(reloaded.app, CURRENT_MODEL)
    expectAgentSend(await reloaded.mount().send(), THIRD_MODEL)
  })

  it('does not pin a stale empty tab on its first send and shows the new model after refresh', async () => {
    offered = WITH_THIRD
    const opened = await openPage('new')
    const stale = opened.mount()
    expect(opened.app.useSessionStore.getState().activeSessionId).toBeNull()
    expect(opened.app.useChatStore.getState().messages).toEqual([])
    // Settings were saved elsewhere; this tab has not refreshed its agents list.
    agentModel = THIRD_MODEL
    expect(stale.list.current.data?.[0]?.model, 'the tab still has the old agents response').toBe(CURRENT_MODEL)
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    let outgoing: Awaited<ReturnType<typeof stale.send>>
    try {
      outgoing = await stale.send()
    } finally {
      vi.useRealTimers()
    }
    expect(outgoing.frame.origin?.kind, 'the stale tab sent a genuine first request').toBe('new_chat')
    await stale.refreshAgents(THIRD_MODEL)

    // At send time an older visible model is permitted; only the wire must not pin it.
    expect({ firstFrameChoiceFields: frameChoiceFields(outgoing.frame), boxAfterRefresh: boxModel() }).toStrictEqual({
      firstFrameChoiceFields: {}, boxAfterRefresh: THIRD_MODEL,
    })
  })

  it('distinguishes the agent label and Default badge from a chosen row', async () => {
    // Use the same slug in two groups to make the Default badge's provider observable.
    offered = [{ ...PRIMARY, models: [CURRENT_MODEL, OLD_MODEL] }, { ...BACKUP, models: [CURRENT_MODEL, OLD_MODEL] }]
    const opened = await openPage()
    opened.mount()
    const before = box().getAttribute('aria-label')
    const list = await openOptions()
    const primary = option(list, PRIMARY.display_name, CURRENT_MODEL)
    const backup = option(list, BACKUP.display_name, CURRENT_MODEL)
    const chosen = within(list).getAllByRole('option').filter((row) => row.getAttribute('data-chosen') === 'true')
    expect(within(primary).getByText('Default', { exact: true })).toBeVisible()
    expect(within(backup).queryByText('Default', { exact: true })).toBeNull()
    fireEvent.click(backup)
    await screen.findByRole('combobox', { expanded: false })

    expect({ before, checkedRows: chosen.length, after: box().getAttribute('aria-label') }).toStrictEqual({
      before: `Model selector, ${CURRENT_MODEL}`, checkedRows: 0, after: `Model selector, currently ${CURRENT_MODEL}`,
    })
  })
})

describe('Return to the agent model', () => {
  it('puts the unlisted Default first and clears the own pick before and after reload', async () => {
    offered = [{ ...PRIMARY, models: [OLD_MODEL] }, { ...BACKUP, models: [THIRD_MODEL] }]
    const opened = await openPage()
    await readHistory(opened.app)
    const before = opened.mount()
    await chooseModel('Backup', THIRD_MODEL)
    await chooseEffort('High')
    await waitFor(() => expect(screen.getByTestId('effort-chip'), 'the effort popup returned focus before opening the model list').toHaveFocus())
    expect(boxModel(), 'a different model has really been picked').toBe(THIRD_MODEL)
    const chosen = localStorage.getItem(RELEASED_MODEL_KEY)
    expect(savedPicks()).toMatchObject({ [SESSION]: { model: THIRD_MODEL, provider: BACKUP.id, effort: 'high' } })

    const list = await openOptions()
    const rows = within(list).getAllByRole('option')
    const first = rows[0]
    expect(first, 'the first option is the unlisted agent model').toHaveTextContent(CURRENT_MODEL)
    expect(within(first).getByText('Default', { exact: true }), 'the fallback row is labelled Default').toBeVisible()
    expect(first.textContent?.replace(/\s+/g, ''), 'the synthetic row has only the model and mark').toBe(`${CURRENT_MODEL}Default`)
    expect(rows, 'exactly one synthetic row precedes the unchanged provider rows').toEqual([
      first, option(list, PRIMARY.display_name, OLD_MODEL), option(list, BACKUP.display_name, THIRD_MODEL),
    ])
    const namedGroups = within(list).getAllByRole('group', { name: /.+/ })
    expect(namedGroups, 'the synthetic row adds no heading').toEqual([
      within(list).getByRole('group', { name: PRIMARY.display_name }),
      within(list).getByRole('group', { name: BACKUP.display_name }),
    ])
    expect(localStorage.getItem(RELEASED_MODEL_KEY), 'opening the list did not touch the own pick or its effort').toBe(chosen)
    fireEvent.click(first)
    await screen.findByRole('combobox', { expanded: false })
    expect(savedPicks(), 'selecting the synthetic Default clears the chat’s own pick').toStrictEqual({})
    expectAgentSend(await before.send('Send after returning to the agent model'))
    before.unmount()

    const reopened = await openPage()
    await readHistory(reopened.app)
    expectAgentSend(await reopened.mount().send('Send after reloading the cleared chat'))
    expect(savedPicks(), 'reload does not restore the cleared pick').toStrictEqual({})
  })

  it('finds the unlisted Default in search and clears the pick with the keyboard', async () => {
    offered = [{ ...PRIMARY, models: [OLD_MODEL] }, { ...BACKUP, models: [THIRD_MODEL] }]
    const opened = await openPage()
    await readHistory(opened.app)
    const page = opened.mount()
    await chooseModel('Backup', THIRD_MODEL)
    await chooseEffort('High')
    await waitFor(() => expect(screen.getByTestId('effort-chip'), 'the effort popup returned focus before opening the model list').toHaveFocus())
    expect(boxModel(), 'the chat starts with the alternate pick').toBe(THIRD_MODEL)
    expect(savedPicks()).toMatchObject({ [SESSION]: { model: THIRD_MODEL, provider: BACKUP.id, effort: 'high' } })
    const list = await openOptions()
    const search = screen.getByPlaceholderText('Search models...')
    expect(search, 'opening the picker lets the operator type immediately').toHaveFocus()
    fireEvent.change(search, { target: { value: CURRENT_MODEL } })
    const matches = within(list).queryAllByRole('option')
    expect(matches, 'search returns one row for the unlisted agent model').toHaveLength(1)
    expect(matches[0]).toHaveTextContent(CURRENT_MODEL)
    expect(within(matches[0]).getByText('Default', { exact: true })).toBeVisible()
    fireEvent.keyDown(search, { key: 'Home' })
    fireEvent.keyDown(search, { key: 'Enter' })
    await screen.findByRole('combobox', { expanded: false })
    expect(savedPicks(), 'keyboard activation clears the own pick').toStrictEqual({})
    expectAgentSend(await page.send('Send after selecting the Default with the keyboard'))
  })

  it.each([
    { title: 'without a saved effort', effort: false },
    { title: 'with a saved effort only', effort: true },
  ])('does not save or send when choosing the unlisted Default $title', async ({ effort }) => {
    // The effort catalogue may know the agent’s model while connected providers do not offer it.
    offered = WITH_THIRD
    const capabilities = catalog()
    catalogReply = () => capabilities
    offered = [{ ...PRIMARY, models: [THIRD_MODEL] }, BACKUP]
    const opened = await openPage()
    await readHistory(opened.app)
    opened.mount()
    if (effort) await chooseEffort('High')
    const preferences = [RELEASED_MODEL_KEY, EFFORT_ONLY_KEY]
    const initial = preferences.map((key) => localStorage.getItem(key))
    expect(initial, 'there is no own pick; only the declared effort may be saved').toEqual([
      null, effort ? JSON.stringify({ [SESSION]: { effort: 'high' } }) : null,
    ])
    const writes = vi.spyOn(Storage.prototype, 'setItem')
    const removals = vi.spyOn(Storage.prototype, 'removeItem')
    try {
      const list = await openOptions()
      const first = within(list).getAllByRole('option')[0]
      expect(first, 'the first option is the unlisted agent model').toHaveTextContent(CURRENT_MODEL)
      await act(async () => { fireEvent.click(first) })
      expect([...writes.mock.calls, ...removals.mock.calls].filter(([key]) => preferences.includes(key)), 'the no-op never touches either preference key').toEqual([])
      expect(preferences.map((key) => localStorage.getItem(key))).toEqual(initial)
      expect(messagesSent(), 'selecting the already-followed agent sends no message').toEqual([])
      expect(boxModel()).toBe(CURRENT_MODEL)
      if (effort) expect(screen.getByTestId('effort-chip')).toHaveAttribute('aria-label', 'Effort: High')
    } finally {
      writes.mockRestore()
      removals.mockRestore()
    }
  })

  it('counts an agent model offered only by a disconnected provider as unlisted', async () => {
    offered = [{ ...PRIMARY, status: 'disconnected' }, BACKUP]
    const original = JSON.stringify({ [SESSION]: RELEASED_PICK })
    localStorage.setItem(RELEASED_MODEL_KEY, original)
    const opened = await openPage()
    await readHistory(opened.app)
    opened.mount()
    expect(localStorage.getItem(RELEASED_MODEL_KEY), 'opening the saved chat does not rewrite it').toBe(original)

    const list = await openOptions()
    const rows = within(list).getAllByRole('option')
    expect(rows[0], 'the disconnected model still needs a first Default row').toHaveTextContent(CURRENT_MODEL)
    expect(within(rows[0]).getByText('Default', { exact: true })).toBeVisible()
    expect(rows).toEqual([rows[0], option(list, BACKUP.display_name, OLD_MODEL)])
    expect(within(list).queryByRole('group', { name: PRIMARY.display_name })).not.toBeInTheDocument()
    expect(localStorage.getItem(RELEASED_MODEL_KEY), 'opening the list does not rewrite the existing pick').toBe(original)
  })

  it('adds no Default row when the agent has no model', async () => {
    agentModel = ''
    offered = [{ ...PRIMARY, models: [THIRD_MODEL] }, BACKUP]
    const fetchFixture = globalThis.fetch
    vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
      return url.pathname === '/api/v1/config' ? Promise.resolve(Response.json({})) : fetchFixture(input, init)
    })
    const opened = await openPage()
    opened.mount()
    const list = await openOptions()
    expect(within(list).getAllByRole('option')).toEqual([
      option(list, PRIMARY.display_name, THIRD_MODEL), option(list, BACKUP.display_name, OLD_MODEL),
    ])
    expect(within(list).queryByText('Default', { exact: true })).not.toBeInTheDocument()
  })

  it('keeps the connect hint without a Default row when there are no providers', async () => {
    // The global catalogue can advertise models even with no connected providers.
    const capabilities = catalog()
    catalogReply = () => capabilities
    offered = []
    const opened = await openPage()
    opened.mount()
    expect(screen.getByText('Connect a provider to pick a model', { exact: true })).toBeVisible()
    expect(screen.queryAllByRole('option'), 'no providers means no offered rows').toEqual([])
  })

  it('keeps the plain manual field when connected providers offer no model rows', async () => {
    offered = [{ ...PRIMARY, models: [] }]
    const opened = await openPage()
    opened.mount()
    fireEvent.click(box())
    const manual = await screen.findByRole('button', { name: /^Enter manually$/ })
    expect(screen.queryAllByRole('option'), 'an empty model list has no synthetic row').toEqual([])
    fireEvent.click(manual)
    const field = await screen.findByRole('textbox', { name: 'Model slug' })
    const typed = 'example/typed-model'
    fireEvent.change(field, { target: { value: typed } })
    expect(field, 'the existing field remains editable').toHaveValue(typed)
    expect(savedPicks(), 'just typing does not create an own pick').toEqual({})
  })

  it('leaves a listed agent model in place and still saves its real row as an own pick', async () => {
    // A name sorting before the agent’s model makes an accidental move to first observable.
    offered = [{ ...PRIMARY, models: [CURRENT_MODEL, THIRD_MODEL] }, BACKUP]
    const opened = await openPage()
    await readHistory(opened.app)
    const page = opened.mount()
    const list = await openOptions()
    const listedDefault = option(list, PRIMARY.display_name, CURRENT_MODEL)
    const others = [option(list, PRIMARY.display_name, THIRD_MODEL), option(list, BACKUP.display_name, OLD_MODEL)]
    expect(within(list).getAllByRole('option'), 'no duplicate or special first row for a model already listed').toEqual([
      others[0], listedDefault, others[1],
    ])
    expect(within(listedDefault).getByText('Default', { exact: true })).toBeVisible()
    fireEvent.click(listedDefault)
    await screen.findByRole('combobox', { expanded: false })
    expect(savedPicks(), 'the listed row is an own pick, not a clear action').toMatchObject({
      [SESSION]: { model: CURRENT_MODEL, provider: PRIMARY.id },
    })
    expectPickedPair(await page.send('Send using the actual listed agent model'), CURRENT_MODEL, PRIMARY.id)
  })
})

function isolatedWindowStorage(): Storage {
  const values = new Map<string, string>()
  return {
    get length() { return values.size },
    clear: () => { values.clear() },
    getItem: (key) => values.get(key) ?? null,
    key: (index) => [...values.keys()][index] ?? null,
    removeItem: (key) => { values.delete(key) },
    setItem: (key, value) => { values.set(key, value) },
  }
}

describe('Each browser window keeps its own model choice', () => {
  it('keeps an own pick in the first window without changing how a window with empty storage sends', async () => {
    offered = BOTH
    const firstWindow = isolatedWindowStorage()
    const otherWindow = isolatedWindowStorage()
    vi.stubGlobal('localStorage', firstWindow)
    const first = await openPage()
    await readHistory(first.app)
    const original = first.mount()
    await chooseModel('Backup', OLD_MODEL)
    const chosen = firstWindow.getItem(RELEASED_MODEL_KEY)
    expect(savedPicks(), 'the first window stores the chosen model and provider').toMatchObject({
      [SESSION]: { model: OLD_MODEL, provider: BACKUP.id },
    })
    original.unmount()

    vi.stubGlobal('localStorage', otherWindow)
    const second = await openPage()
    await readHistory(second.app)
    const other = second.mount()
    expect(otherWindow.getItem(RELEASED_MODEL_KEY), 'the second window starts without a pick').toBeNull()
    expectAgentSend(await other.send('Send from the window without a pick'))
    expect(otherWindow.getItem(RELEASED_MODEL_KEY), 'sending with the agent does not create an own pick').toBeNull()
    other.unmount()

    vi.stubGlobal('localStorage', firstWindow)
    const reloaded = await openPage()
    expect(reloaded.app.useChatStore, 'reloading the first window starts a fresh page').not.toBe(first.app.useChatStore)
    await readHistory(reloaded.app)
    expect(firstWindow.getItem(RELEASED_MODEL_KEY), 'the original choice was not replaced').toBe(chosen)
    expectPickedPair(await reloaded.mount().send('Send from the reloaded first window'), OLD_MODEL, BACKUP.id)
  })
})

function agentAndSavedAnswerShareModel() {
  offered = [PRIMARY, { ...BACKUP, models: [CURRENT_MODEL] }]
  historyReply = () => page([{ ...OLD_ANSWER, model: CURRENT_MODEL }], { sessionId: SESSION })
}

describe('Effort without a model pick', () => {
  it('offers effort for an unpicked saved chat when two providers offer the agent’s model', async () => {
    agentAndSavedAnswerShareModel()
    const opened = await openPage()
    await readHistory(opened.app, CURRENT_MODEL)
    expect(savedPicks(), 'the saved chat starts without a user pick').toStrictEqual({})
    const before = opened.mount()

    expect(screen.queryByTestId('effort-chip'), 'the effort control is visible with two providers for the agent’s model').toBeVisible()
    await chooseEffort('High')
    expectAgentSend(await before.send('Send with High in the saved chat'), CURRENT_MODEL, 'high')
    before.unmount()

    const reloaded = await openPage()
    expect(reloaded.app.useChatStore, 'a reload opens a fresh chat store').not.toBe(opened.app.useChatStore)
    await readHistory(reloaded.app, CURRENT_MODEL)
    reloaded.mount()
    const chip = screen.getByTestId('effort-chip')
    expect(chip, 'the effort control is still visible after reload').toBeVisible()
    expect(chip).toHaveAttribute('aria-label', 'Effort: High')
  })

  it('keeps the saved effort and does not rewrite a pick without a provider', async () => {
    agentAndSavedAnswerShareModel()
    const legacyChoice = { [SESSION]: { model: CURRENT_MODEL, provider: null, effort: 'high' } }
    localStorage.setItem(RELEASED_MODEL_KEY, JSON.stringify(legacyChoice))
    const opened = await openPage()
    await readHistory(opened.app, CURRENT_MODEL)
    const screenPage = opened.mount()
    const chip = screen.queryByTestId('effort-chip')

    expect.soft(chip, 'the provider-less choice still has a visible effort control').toBeVisible()
    expect.soft(chip?.getAttribute('aria-label'), 'the effort control shows the stored level').toBe('Effort: High')
    expect.soft(savedPicks(), 'opening does not assign a provider or rewrite the saved choice').toStrictEqual(legacyChoice)
    const outgoing = await screenPage.send('Send with the restored effort')
    expect(outgoing.frame.metadata?.reasoning_effort, 'the next message carries the saved effort').toBe('high')
  })

  it('shows only the saved model when two providers offer it but neither was picked', async () => {
    // Both rows support effort; arbitrarily choosing either provider must not look correct.
    offered = [{ ...PRIMARY, models: [CURRENT_MODEL, THIRD_MODEL] }, { ...BACKUP, models: [THIRD_MODEL] }]
    historyReply = () => page([{ ...OLD_ANSWER, model: THIRD_MODEL }], { sessionId: SESSION })
    const legacyChoice = { [SESSION]: { model: THIRD_MODEL, provider: null } }
    const stored = JSON.stringify(legacyChoice)
    localStorage.setItem(RELEASED_MODEL_KEY, stored)
    const opened = await openPage()
    await readHistory(opened.app, THIRD_MODEL)
    opened.mount()

    expect(boxModel(), 'the box names the saved model, not the agent’s model').toBe(THIRD_MODEL)
    expect(box().textContent?.trim(), 'no provider is named in the closed box').toBe(THIRD_MODEL)
    expect(screen.queryByTestId('effort-chip'), 'no effort controls are offered for an ambiguous choice').not.toBeInTheDocument()
    expect(localStorage.getItem(RELEASED_MODEL_KEY), 'opening the chat does not rewrite the saved record').toBe(stored)
  })

  it('sends effort alone and keeps it across reload and returning to the same chat only', async () => {
    const opened = await openPage()
    const before = opened.mount()
    await chooseEffort('High')
    const first = await before.send('Set High in this chat')
    const persistedPicks = savedPicks()
    before.unmount()

    const reloaded = await openPage()
    const after = reloaded.mount()
    const reloadedLabel = screen.queryByTestId('effort-chip')?.getAttribute('aria-label')
    const second = await after.send('Send after reload')
    finishMessage(reloaded.app, 1)
    act(() => reloaded.app.useSessionStore.getState().setActiveSession(OTHER_SESSION, agent.id))
    const elsewhere = await after.send('Send in another chat')
    act(() => reloaded.app.useSessionStore.getState().setActiveSession(SESSION, agent.id))
    const returned = await after.send('Send when back in the first chat')

    expect(second.frame.session_id).toBe(SESSION)
    expect(elsewhere.frame.session_id).toBe(OTHER_SESSION)
    expect(returned.frame.session_id).toBe(SESSION)
    expectAgentSend(first, CURRENT_MODEL, 'high')
    expectAgentSend(second, CURRENT_MODEL, 'high')
    expectAgentSend(elsewhere)
    expectAgentSend(returned, CURRENT_MODEL, 'high')
    expect(reloadedLabel).toBe('Effort: High')
    expect(persistedPicks, 'effort alone is not a model pick in the existing key').toStrictEqual({})
  })

  it('accepts a level supported by the agent, not the last answer, and rejects an unknown level exactly', async () => {
    // The historical model is routable but deliberately offers no reasoning.
    offered = [BOTH[0]]
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()
    const replies: Pick<ChatMessage, 'role' | 'content' | 'status'>[] = []
    act(() => {
      const record = ({ role, content, status }: ChatMessage) => { replies.push({ role, content, status }) }
      opened.app.runWebEffortCommand('high', record)
      opened.app.runWebEffortCommand('ultrahigh', record)
    })
    expect(messagesSent(), 'both commands reply locally rather than sending a message frame').toEqual([])
    const outgoing = await screenPage.send()

    expect(replies).toStrictEqual([
      { role: 'system', content: `Effort for ${CURRENT_MODEL}: High.`, status: 'done' },
      { role: 'system', content: "That isn't a valid effort level.", status: 'done' },
    ])
    expectAgentSend(outgoing, CURRENT_MODEL, 'high')
  })

  it('follows the current agent immediately after clearing a pick and after settings change', async () => {
    offered = WITH_THIRD
    const opened = await openPage()
    const screenPage = opened.mount()
    await chooseModel(BACKUP.display_name, OLD_MODEL)
    expect(box(), 'the choice is explicit before the clear').toHaveAttribute('aria-label', `Model selector, currently ${OLD_MODEL}`)
    await clearViaManualField(opened.app)
    const cleared = box().getAttribute('aria-label')
    await screenPage.refreshAgents(THIRD_MODEL)

    expectAgentSend(await screenPage.send(), THIRD_MODEL)
    expect(cleared).toBe(`Model selector, ${CURRENT_MODEL}`)
    expect(savedPicks()).toStrictEqual({})
  })

  it('does not bring an old effort-only value back after choosing and then clearing a model', async () => {
    offered = BOTH
    const opened = await openPage()
    const before = opened.mount()
    await chooseEffort('High')
    before.unmount()
    const reloaded = await openPage()
    const after = reloaded.mount()
    expect(await screen.findByTestId('effort-chip')).toHaveAttribute('aria-label', 'Effort: High')
    const modelKeyWhileOnlyEffortWasSelected = savedPicks()
    await chooseModel(BACKUP.display_name, OLD_MODEL)
    expect(box()).toHaveAttribute('aria-label', `Model selector, currently ${OLD_MODEL}`)
    await clearViaManualField(reloaded.app)
    const cleared = await after.send('Send just after the model choice was cleared')
    after.unmount()
    const reopened = await openPage()
    const finalPage = reopened.mount()

    const afterReload = await finalPage.send()
    expect({
      modelKeyWhileOnlyEffortWasSelected,
      immediatelyAfterClear: cleared.frame.metadata?.reasoning_effort,
      afterReload: afterReload.frame.metadata?.reasoning_effort,
    }, 'High was stored without a model pick, then did not return after clearing the pick').toStrictEqual({
      modelKeyWhileOnlyEffortWasSelected: {}, immediatelyAfterClear: undefined, afterReload: undefined,
    })
    expectAgentSend(afterReload)
    expectAgentSend(cleared)
    expect(savedPicks()).toStrictEqual({})
  })

  it('restores a released model/provider/effort record as an exact own pick', async () => {
    offered = BOTH
    writeReleasedPicks({ [SESSION]: RELEASED_PICK })
    const opened = await openPage()
    const screenPage = opened.mount()
    expect(box()).toHaveAttribute('aria-label', `Model selector, currently ${OLD_MODEL}`)
    expect(await screen.findByTestId('effort-chip')).toHaveAttribute('aria-label', 'Effort: Low')
    const outgoing = await screenPage.send()

    expectPickedPair(outgoing, OLD_MODEL, BACKUP.id)
    expect(outgoing.frame.metadata?.reasoning_effort).toBe('low')
    expect(savedPicks()).toStrictEqual({ [SESSION]: RELEASED_PICK })
  })

  it('a released tab still reads and writes its model key without dropping unrelated picks', async () => {
    const released = await import('../../../../tests/session-return/released-model-choice')
    const thirdChat = 'third-saved-chat'
    const laterPick = { model: CURRENT_MODEL, provider: PRIMARY.id }
    writeReleasedPicks({ [OTHER_SESSION]: RELEASED_PICK })
    const opened = await openPage()
    opened.mount()
    await chooseEffort('High')

    const existing = released.readSessionModelChoice(OTHER_SESSION)
    const effortOnly = released.readSessionModelChoice(SESSION)
    const writeFailure = released.writeSessionModelChoice(thirdChat, laterPick)
    expect({ existing, effortOnly, writeFailure, picksAfterWrite: savedPicks() }).toStrictEqual({
      existing: { choice: RELEASED_PICK, failure: undefined },
      effortOnly: { choice: null, failure: undefined },
      writeFailure: null,
      picksAfterWrite: { [OTHER_SESSION]: RELEASED_PICK, [thirdChat]: laterPick },
    })
  })

  it('setting effort then Not set in an older tab does not erase the other tab’s model pick', async () => {
    offered = BOTH
    const opened = await openPage()
    const stale = opened.mount()
    expect(savedPicks()).toStrictEqual({})
    // Another tab writes browser storage after this tab already opened the chat.
    const released = await import('../../../../tests/session-return/released-model-choice')
    expect(released.writeSessionModelChoice(SESSION, RELEASED_PICK)).toBeNull()
    expect(boxModel(), 'the stale tab has not adopted the other tab’s pick').toBe(CURRENT_MODEL)
    await chooseEffort('High')
    await chooseEffort(/^Not set:/)
    stale.unmount()
    const reloaded = await openPage()
    const outgoing = await reloaded.mount().send()

    expect(savedPicks(), 'the other tab’s own choice survived both effort saves').toStrictEqual({ [SESSION]: RELEASED_PICK })
    expectPickedPair(outgoing, OLD_MODEL, BACKUP.id)
    expect(outgoing.frame.metadata?.reasoning_effort).toBe('low')
  })

  it.each([
    'agents/catalog/history', 'agents/history/catalog', 'catalog/agents/history',
    'catalog/history/agents', 'history/agents/catalog', 'history/catalog/agents',
  ])('shows the agent’s effort controls after %s arrive in that order', async (order) => {
    offered = [BOTH[0]]
    const lateAgents = deferred<Agent[]>()
    const lateCatalog = deferred<ProvidersCatalog>()
    const lateHistory = deferred<SessionHistoryResponse>()
    agentsReply = () => lateAgents.promise
    catalogReply = () => lateCatalog.promise
    historyReply = () => lateHistory.promise
    const opened = await openPage('saved', false)
    const screenPage = opened.mount()
    const client = opened.app.queryClient
    let history: Promise<void> | undefined
    act(() => { history = opened.app.useChatStore.getState().loadLatestHistory(SESSION) })
    expect(client.getQueryState(['agents'])?.status).toBe('pending')
    expect(client.getQueryState(['providers', 'catalog'])?.status).toBe('pending')
    expect(opened.app.useChatStore.getState().messages).toEqual([])
    const release = {
      agents: async () => {
        await act(async () => { lateAgents.resolve(agents()) })
        await waitFor(() => expect(screenPage.list.current.data?.[0]?.model).toBe(CURRENT_MODEL))
      },
      catalog: async () => {
        await act(async () => { lateCatalog.resolve(catalog()) })
        await waitFor(() => expect(client.getQueryState(['providers', 'catalog'])?.status).toBe('success'))
      },
      history: async () => {
        await act(async () => {
          lateHistory.resolve(page([OLD_ANSWER], { sessionId: SESSION }))
          await history
        })
        expect(opened.app.useChatStore.getState().messages.map((message) => message.model)).toEqual([OLD_MODEL])
      },
    }
    for (const stage of order.split('/') as (keyof typeof release)[]) await release[stage]()

    expect(screen.queryByTestId('effort-chip'), 'the agent model offers effort even though the saved answer’s model does not').toBeVisible()
    await chooseEffort('High')
    expect(screen.getByTestId('effort-chip')).toHaveAttribute('aria-label', 'Effort: High')
  })
})
