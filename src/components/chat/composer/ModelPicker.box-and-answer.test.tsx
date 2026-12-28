import { QueryClientProvider, useQuery } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Provider, ProvidersCatalog, SessionHistoryResponse } from '@/lib/api/generated/openapi-types'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import { deferred, entry, page, STAMP } from '../../../../tests/chat-history-paging/fixtures'
import { agent, installSessionReturnBrowser, installSessionReturnNetwork, providers, WORKSPACE_ID } from '../../../../tests/session-return/fixtures'

const OLD_MODEL = 'example/earlier-model'
const CURRENT_MODEL = 'example/current-model'
const SESSION = 'model-box-saved-chat'
const PRIMARY = { ...providers[0], id: 'fixture-primary', name: 'fixture-primary', display_name: 'Primary', models: [CURRENT_MODEL] }
const BACKUP = { ...providers[1], id: 'fixture-backup', name: 'fixture-backup', display_name: 'Backup', models: [OLD_MODEL] }
const SINGLE = [PRIMARY]
const BOTH = [{ ...PRIMARY, models: [CURRENT_MODEL, OLD_MODEL] }, BACKUP]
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
  return {
    ModelPicker, useChatStore, useConnectionStore, useSessionStore, useWorkspacesStore,
    enterNewChat, useOmnipusRuntime, fetchAgents, fetchProviders, fetchProvidersCatalog, queryClient,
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
  restoreBrowser = installSessionReturnBrowser()
  unexpectedRequests = installSessionReturnNetwork()
  const elsewhere = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'GET') {
      switch (url.pathname) {
        case '/api/v1/agents': return Response.json([{ ...agent, model: agentModel, provider: PRIMARY.id }])
        case '/api/v1/providers': return Response.json(offered)
        case '/api/v1/providers/catalog': return Response.json(catalog())
        case `/api/v1/sessions/${SESSION}/messages`: return Response.json(await historyReply())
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

async function openPage(chat: 'saved' | 'new' = 'saved') {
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
  // Hold history independently of the already available agent and provider lists.
  await Promise.all([
    client.fetchQuery({ queryKey: ['agents'], queryFn: app.fetchAgents }),
    client.fetchQuery({ queryKey: ['providers'], queryFn: app.fetchProviders }),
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

function expectBoxAgrees(
  { shown, frame }: { shown: string; frame: MessageFrame },
  permittedPairs: { model: string; provider: string }[],
) {
  const metadata = frame.metadata ?? {}
  const model = metadata.model_name
  const provider = metadata.provider
  const noOverride = !Object.hasOwn(metadata, 'model_name') && !Object.hasOwn(metadata, 'provider')
  const validPair = permittedPairs.some((pair) => shown === pair.model && model === pair.model && provider === pair.provider)
  const alternatives = [`box ${CURRENT_MODEL} with neither model nor provider sent`,
    ...permittedPairs.map((pair) => `box ${pair.model} with ${pair.provider}/${pair.model} sent`)]
  expect(
    (noOverride && shown === CURRENT_MODEL) || validPair,
    `Model box/send agreement failed: shown=${JSON.stringify(shown)}, sent model=${JSON.stringify(model)}, provider=${JSON.stringify(provider)}. Expected ${alternatives.join(' or ')}.`,
  ).toBe(true)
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

describe('The model box names the model that will answer', () => {
  it('sends a usable pair or follows the agent when two providers offer an earlier model', async () => {
    offered = BOTH
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()

    expectBoxAgrees(await screenPage.send(), [
      { model: OLD_MODEL, provider: PRIMARY.id }, { model: OLD_MODEL, provider: BACKUP.id },
      { model: CURRENT_MODEL, provider: PRIMARY.id },
    ])
  })

  it('shows and follows the agent when the only provider no longer offers the saved model', async () => {
    const opened = await openPage()
    await readHistory(opened.app)
    const screenPage = opened.mount()

    expectBoxAgrees(await screenPage.send(), [])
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

    expectBoxAgrees(await screenPage.send(), [])
  })

  it('shows and follows the agent after reloading a chat with an unavailable saved model', async () => {
    const first = await openPage()
    await readHistory(first.app)
    first.mount().unmount()
    const reloaded = await openPage()
    expect(reloaded.app.useChatStore, 'the reload discarded the old page state').not.toBe(first.app.useChatStore)
    await readHistory(reloaded.app)
    const screenPage = reloaded.mount()

    expectBoxAgrees(await screenPage.send(), [])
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

    expectBoxAgrees(await screenPage.send(), [])
  })

  it('shows the refreshed agent model on the first send in an empty chat', async () => {
    agentModel = OLD_MODEL
    offered = BOTH
    const opened = await openPage('new')
    const screenPage = opened.mount()
    expect(boxModel(), 'the empty chat opened before the agent model changed').toBe(OLD_MODEL)
    expect(opened.app.useSessionStore.getState().activeSessionId, 'the chat has no server session yet').toBeNull()
    expect(opened.app.useChatStore.getState().messages, 'there is no history to set the model').toEqual([])

    agentModel = CURRENT_MODEL
    await act(async () => { await opened.app.queryClient.refetchQueries({ queryKey: ['agents'] }) })
    await waitFor(() => expect(screenPage.list.current.data?.[0]?.model, 'the refreshed agents list reached the page').toBe(CURRENT_MODEL))

    // The test ends at the first request, before any server receipt. Keep
    // its delivery deadline on a test clock so it cannot outlive this test.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      const outgoing = await screenPage.send()
      expect(outgoing.frame.origin?.kind, 'the first request belongs to the new chat').toBe('new_chat')
      expectBoxAgrees(outgoing, [{ model: CURRENT_MODEL, provider: PRIMARY.id }])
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
