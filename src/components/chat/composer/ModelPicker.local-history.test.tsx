import { QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, renderHook, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Provider, ProvidersCatalog } from '@/lib/api/generated/openapi-types'
import type { ClientFrame, ServerFrame, WsConnection } from '@/lib/ws'
import { entry, expectValidFrame, page, STAMP } from '../../../../tests/chat-history-paging/fixtures'
import {
  agent, DEFAULT_MODEL, installSessionReturnBrowser, installSessionReturnNetwork, providers, SESSION_A, WORKSPACE_ID,
} from '../../../../tests/session-return/fixtures'

const OLLAMA = 'ollama'
const LOCAL_MODEL = 'qwen3:8b'
const OLLAMA_NAME = 'Ollama'
const HISTORY_PATH = `/api/v1/sessions/${SESSION_A}/messages`
const CLOUD = { ...providers[0], locality: 'cloud', models: [DEFAULT_MODEL] } satisfies Provider
const LOCAL = {
  id: OLLAMA, name: OLLAMA, display_name: OLLAMA_NAME, locality: 'local', protocol: 'ollama',
  status: 'connected', auth_method: 'api_key', dependents: [], backs_default: false,
  has_models_endpoint: true, models: [LOCAL_MODEL],
} satisfies Provider

const catalog: ProvidersCatalog = {
  schema_version: '2.0.0', version: 'v2026.12.28', updated_at: STAMP, source: 'test fixture',
  served_from: 'embedded', stale: false,
  default_resize_limits: { long_edge_px: 2000, max_bytes: 5242880 },
  providers: [
    {
      id: CLOUD.id, name: CLOUD.display_name, company: CLOUD.display_name, api: 'https://openrouter.ai/api/v1',
      protocol: 'openai-compatible', tier: 'standard', auth_methods: ['api_key'], aliases: [], locality: 'cloud',
      models: [{
        id: DEFAULT_MODEL, name: DEFAULT_MODEL, context_window: 128000, max_output_tokens: 8192,
        input_modalities: ['text'], tool_call: true, status: 'active',
      }],
    },
    {
      id: OLLAMA, name: OLLAMA_NAME, company: OLLAMA_NAME, api: 'http://localhost:11434/v1',
      protocol: 'ollama', tier: 'popular', auth_methods: ['api_key'], aliases: ['local'], locality: 'local',
      // Ollama lists installed models through /api/tags, not the bundled catalog.
      models: [],
    },
  ],
}

// The archive's provider attribution is separate from the public Message.model:
// saved history exposes the producing model ID, not a routing override.
const SAVED_ANSWER = entry(2, { role: 'assistant', content: 'The answer from this computer', model: LOCAL_MODEL })
const HISTORY = page([entry(1, { content: 'The earlier question' }), SAVED_ANSWER], { sessionId: SESSION_A })
const sent: ClientFrame[] = []
const historyReads: string[] = []
let restoreBrowser: () => void
let unexpectedRequests: string[]
let clearQueryCache: (() => void) | undefined

type OrdinaryMessage = Extract<ClientFrame, { type: 'message' }>

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  sent.length = 0
  historyReads.length = 0
  restoreBrowser = installSessionReturnBrowser()
  unexpectedRequests = installSessionReturnNetwork()
  const elsewhere = globalThis.fetch
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    if (method === 'GET') {
      switch (url.pathname) {
        case '/api/v1/agents': return Response.json([agent])
        case '/api/v1/providers': return Response.json([CLOUD, LOCAL])
        case '/api/v1/providers/catalog': return Response.json(catalog)
        case HISTORY_PATH:
          historyReads.push(url.pathname)
          return Response.json(HISTORY)
      }
    }
    return elsewhere(input, init)
  }))
})

afterEach(() => {
  cleanup()
  clearQueryCache?.()
  clearQueryCache = undefined
  restoreBrowser()
  vi.unstubAllGlobals()
  expect(unexpectedRequests, 'every HTTP request has a declared reply').toEqual([])
})

async function openPage() {
  // Recreate the real page stores and query client without clearing browser storage.
  vi.resetModules()
  const { ModelPicker } = await import('./ModelPicker')
  const { useChatStore } = await import('@/store/chat')
  const { useConnectionStore } = await import('@/store/connection')
  const { useSessionStore } = await import('@/store/session')
  const { useWorkspacesStore } = await import('@/store/workspacesStore')
  const { useOmnipusRuntime } = await import('@/lib/omnipus-runtime')
  const { fetchAgents, fetchProviders, fetchProvidersCatalog } = await import('@/lib/api')
  const { queryClient } = await import('@/lib/queryClient')
  clearQueryCache = () => queryClient.clear()
  const transport = {
    send: (frame: ClientFrame) => { sent.push(structuredClone(frame)); return true },
    close: () => {},
    isConnected: true,
  } as unknown as WsConnection
  act(() => {
    useConnectionStore.setState({ connection: transport, isConnected: true })
    useWorkspacesStore.getState().setActiveWorkspaceId(WORKSPACE_ID)
    useSessionStore.getState().setActiveSession(SESSION_A, agent.id)
  })
  await Promise.all([
    queryClient.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents }),
    queryClient.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    queryClient.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  }
  const picker = render(<ModelPicker />, { wrapper: Wrapper })
  const runtime = renderHook(() => useOmnipusRuntime(), { wrapper: Wrapper })
  return {
    store: useChatStore,
    queryClient,
    loadHistory: async () => {
      await act(async () => { await useChatStore.getState().loadLatestHistory(SESSION_A) })
      const answer = useChatStore.getState().messages.find((message) => message.id === SAVED_ANSWER.id)
      expect(answer?.model, 'the real store loaded the recorded local model from history').toBe(LOCAL_MODEL)
    },
    send: async (content: string) => {
      const count = messagesSent().length
      act(() => { runtime.result.current.thread.composer.setText(content) })
      const shown = box().querySelector('span > span')?.textContent?.trim()
      await act(async () => { await runtime.result.current.thread.composer.send() })
      const messages = messagesSent()
      expect(messages, 'the composer sent exactly one additional ordinary message').toHaveLength(count + 1)
      const frame = messages[count]
      expect([frame.session_id, frame.content], 'the new frame belongs to the saved chat and this send')
        .toStrictEqual([SESSION_A, content])
      return { shown, frame }
    },
    unmount: () => {
      runtime.unmount()
      picker.unmount()
      queryClient.clear()
    },
  }
}

function box() {
  return screen.getByTestId('composer-model-selector')
}

function messagesSent(): OrdinaryMessage[] {
  return sent.filter((frame): frame is OrdinaryMessage => frame.type === 'message')
}

function expectAgentDefault({ shown, frame }: { shown: string | undefined; frame: OrdinaryMessage }) {
  // Keep the wire check running even if the visible label was already wrong.
  expect.soft(shown, 'the unpicked box shows the cloud agent model, not the saved local model').toBe(DEFAULT_MODEL)
  const metadata = frame.metadata ?? {}
  expect([Object.hasOwn(metadata, 'model_name'), Object.hasOwn(metadata, 'provider')],
    'the unpicked message omits both model and provider overrides').toStrictEqual([false, false])
}

function expectLocalPick({ shown, frame }: { shown: string | undefined; frame: OrdinaryMessage }) {
  expect(shown, 'the box shows the explicitly picked local model').toBe(LOCAL_MODEL)
  expect([frame.metadata?.model_name, frame.metadata?.provider], 'the message carries the exact selected local pair')
    .toStrictEqual([LOCAL_MODEL, OLLAMA])
}

function finishFirstReply(store: Awaited<ReturnType<typeof openPage>>['store']) {
  const ids = { session_id: SESSION_A, turn_id: 'first-local-turn', message_id: 'first-local-reply' }
  const frames: ServerFrame[] = [
    { ...ids, type: 'token', agent_id: agent.id, content: 'The new reply', seq: 1 },
    { ...ids, type: 'done', seq: 2 },
  ]
  frames.forEach(expectValidFrame)
  act(() => { frames.forEach((frame) => store.getState().handleFrame(frame)) })
  expect(store.getState().isStreaming, 'the first reply ended before the next ordinary message').toBe(false)
}

describe('The model box after an answer from this computer', () => {
  it('follows the cloud agent without sending overrides when nothing was picked', async () => {
    const chat = await openPage()
    await chat.loadHistory()
    expect(historyReads, 'the saved answer came from the server').toStrictEqual([HISTORY_PATH])
    expectAgentDefault(await chat.send('Follow the cloud agent'))
  })

  it('keeps an explicit local pick on the first and next messages', async () => {
    const chat = await openPage()
    await chat.loadHistory()
    fireEvent.click(box())
    const list = await screen.findByRole('listbox')
    const group = within(list).getByRole('group', { name: OLLAMA_NAME })
    fireEvent.click(within(group).getByRole('option', { name: LOCAL_MODEL }))
    await screen.findByRole('combobox', { expanded: false })

    expectLocalPick(await chat.send('Use my local model'))
    finishFirstReply(chat.store)
    expectLocalPick(await chat.send('Keep using my local model'))
  })

  it('still follows the cloud agent after reloading the saved local answer from the server', async () => {
    const first = await openPage()
    await first.loadHistory()
    expect(historyReads, 'the first page fetched the saved chat').toStrictEqual([HISTORY_PATH])
    first.unmount()

    const reloaded = await openPage()
    expect(reloaded.store, 'reloading replaced the in-memory chat store').not.toBe(first.store)
    expect(reloaded.queryClient, 'reloading replaced the query cache').not.toBe(first.queryClient)
    expect(reloaded.store.getState().messages, 'the new page has not reused the old transcript').toStrictEqual([])
    await reloaded.loadHistory()
    expect(historyReads, 'the reloaded page fetched the same chat again').toStrictEqual([HISTORY_PATH, HISTORY_PATH])
    expectAgentDefault(await reloaded.send('Follow the cloud agent after reload'))
  })
})
