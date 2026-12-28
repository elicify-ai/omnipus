import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Provider, ProvidersCatalog } from '@/lib/api/generated/openapi-types'
import type { ClientFrame, WsConnection } from '@/lib/ws'
import { page } from '../../../../tests/chat-history-paging/fixtures'
import { agent, installSessionReturnBrowser, installSessionReturnNetwork, providers, SESSION_A, WORKSPACE_ID } from '../../../../tests/session-return/fixtures'

const DEFAULT = 'example/agent-current'
const PREVIOUS = 'example/previous-pick'
const LISTED = 'example/listed-alternative'
const PARTIAL = 'agent-cur'
const PROVIDER = providers[0]
const OTHER_PROVIDER = providers[1]
const MODEL_KEY = 'omnipus.sessionModelChoice.v1'
const EFFORT_KEY = 'omnipus.sessionEffortChoice.v1'
const REVERTED = 'Reverted to agent default for next message'
const PREVIOUS_PICK = { model: PREVIOUS, provider: PROVIDER.id, effort: 'off' }

const catalog: ProvidersCatalog = {
  schema_version: '2.0.0', version: 'v2026.12.28', updated_at: '2026-12-28T12:00:00Z', source: 'test fixture',
  served_from: 'embedded', stale: false,
  default_resize_limits: { long_edge_px: 2000, max_bytes: 5242880 },
  providers: [{
    id: PROVIDER.id, name: PROVIDER.name, company: PROVIDER.display_name, api: 'https://fixture.invalid/v1',
    protocol: 'openai-compatible', tier: 'standard', auth_methods: ['api_key'], aliases: [], locality: 'cloud',
    // Off is valid for the saved pick. Both other models normally require a
    // decision because neither offers Off, including the agent's Default.
    models: [PREVIOUS, LISTED, DEFAULT].map((id) => ({
      id, name: id, context_window: 128000, max_output_tokens: 8192,
      input_modalities: ['text'], tool_call: true, status: 'active',
      reasoning: { levels: id === PREVIOUS ? ['none', 'high'] : ['high'], switch: false },
    })),
  }],
}

let restoreBrowser: () => void
let releaseApp: (() => void) | undefined
let unexpected: string[]
let offered: Provider[]
let recordedProvider: string | undefined
let catalogue: ProvidersCatalog
let toastMessages: () => string[]

beforeEach(() => {
  offered = [{ ...PROVIDER, models: [PREVIOUS, LISTED] }]
  recordedProvider = PROVIDER.id
  catalogue = catalog
  localStorage.clear()
  sessionStorage.clear()
  vi.resetModules()
  restoreBrowser = installSessionReturnBrowser()
  unexpected = installSessionReturnNetwork()
  const other = globalThis.fetch
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
    if (url.pathname === '/api/v1/agents') return Promise.resolve(Response.json([{ ...agent, model: DEFAULT, provider: recordedProvider }]))
    if (url.pathname === '/api/v1/providers') return Promise.resolve(Response.json(offered))
    if (url.pathname === '/api/v1/providers/catalog') return Promise.resolve(Response.json(catalogue))
    if (url.pathname === `/api/v1/sessions/${SESSION_A}/messages`) return Promise.resolve(Response.json(page([], { sessionId: SESSION_A })))
    return other(input, init)
  })
})

afterEach(() => {
  cleanup()
  releaseApp?.()
  releaseApp = undefined
  restoreBrowser()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  expect(unexpected, 'all backend requests were declared').toEqual([])
})

async function openSavedChat(own: 'model' | 'effort' | 'none') {
  if (own === 'model') localStorage.setItem(MODEL_KEY, JSON.stringify({ [SESSION_A]: PREVIOUS_PICK }))
  if (own === 'effort') localStorage.setItem(EFFORT_KEY, JSON.stringify({ [SESSION_A]: { effort: 'high' } }))
  const { ModelPicker } = await import('./ModelPicker')
  const { useUiStore } = await import('@/store/ui')
  const { useChatStore } = await import('@/store/chat')
  const { useSessionStore } = await import('@/store/session')
  const { useWorkspacesStore } = await import('@/store/workspacesStore')
  const { queryClient } = await import('@/lib/queryClient')
  const { fetchAgents, fetchProviders, fetchProvidersCatalog } = await import('@/lib/api')
  releaseApp = () => {
    for (const { id } of useUiStore.getState().toasts) useUiStore.getState().removeToast(id)
    queryClient.clear()
  }
  queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity, gcTime: Infinity } })
  useWorkspacesStore.getState().setActiveWorkspaceId(WORKSPACE_ID)
  useSessionStore.getState().setActiveSession(SESSION_A, agent.id, 'core')
  await Promise.all([
    queryClient.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents }),
    queryClient.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    queryClient.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
  const root = createRootRoute({ component: () => <QueryClientProvider client={queryClient}><ModelPicker /></QueryClientProvider> })
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => { await router.load(); render(<RouterProvider router={router} />) })
  expect(box()).toHaveTextContent(own === 'model' ? PREVIOUS : DEFAULT)
  async function send(content: string) {
    const { useConnectionStore } = await import('@/store/connection')
    const { useOmnipusRuntime } = await import('@/lib/omnipus-runtime')
    const sent: ClientFrame[] = []
    const transport = {
      send: (frame: ClientFrame) => { sent.push(structuredClone(frame)); return true },
      close: () => {},
      isConnected: true,
    } as unknown as WsConnection
    act(() => useConnectionStore.setState({ connection: transport, isConnected: true }))
    await act(async () => { await useChatStore.getState().loadLatestHistory(SESSION_A) })
    function Wrapper({ children }: { children: ReactNode }) {
      return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    }
    const runtime = renderHook(() => useOmnipusRuntime(), { wrapper: Wrapper })
    act(() => runtime.result.current.thread.composer.setText(content))
    await act(async () => { await runtime.result.current.thread.composer.send() })
    const messages = sent.filter((frame) => frame.type === 'message')
    expect(messages, 'the real composer sends one ordinary message').toHaveLength(1)
    expect(messages[0]).toMatchObject({ content, session_id: SESSION_A, agent_id: agent.id })
    return messages[0]
  }
  toastMessages = () => useUiStore.getState().toasts.map(({ message }) => message)
  return { send, store: useChatStore, notices: toastMessages }
}

function box() { return screen.getByTestId('composer-model-selector') }

async function openOptions() {
  box().focus()
  fireEvent.click(box())
  const search = await screen.findByPlaceholderText('Search models...')
  await waitFor(() => expect(search, 'the active list search is ready for input').toHaveFocus())
  const list = screen.getByRole('listbox')
  expect(list).toBeVisible()
  expect(within(list).getByRole('option', { name: (name) => name.includes(LISTED) })).toBeVisible()
  return { list, search }
}

function defaultOption(list: HTMLElement) {
  const rows = within(list).queryAllByRole('option', { name: (name) => name.includes(DEFAULT) })
  expect(rows, 'the open list has one synthetic Default for the agent’s model').toHaveLength(1)
  expect(rows[0]).toBeVisible()
  return rows[0]
}

async function activateDefault(how: 'click' | 'Enter') {
  const { list, search } = await openOptions()
  if (how === 'click') {
    const row = defaultOption(list)
    await act(async () => { fireEvent.click(row) })
  } else {
    fireEvent.change(search, { target: { value: PARTIAL } })
    const row = defaultOption(list)
    expect(within(list).getAllByRole('option'), 'a proper substring leaves only the agent’s Default').toEqual([row])
    await act(async () => {
      fireEvent.keyDown(search, { key: 'Home' })
      fireEvent.keyDown(search, { key: 'Enter' })
    })
  }
  expect(screen.queryByRole('listbox'), 'activating Default closes the picker').not.toBeInTheDocument()
}

// The notices the app has raised. That they are drawn on screen is asserted in
// ModelPicker.delivery-and-recovery.test.tsx, which mounts the notice host.
function revertNotices() { return toastMessages().filter((message) => message === REVERTED) }

function providerRow(list: HTMLElement, provider: string, model = DEFAULT) {
  const group = within(list).getByRole('group', { name: provider })
  return within(group).getByRole('option', { name: (name) => name.includes(model) })
}

function rowsForAgentModel(list: HTMLElement) {
  return within(list).getAllByRole('option', { name: (name) => name.includes(DEFAULT) })
}

function marks(row: HTMLElement) { return within(row).queryAllByText('Default', { exact: true }) }

function listBothProviders(agentProviderOffersDefault: boolean) {
  offered = [
    { ...PROVIDER, models: [PREVIOUS, LISTED, ...(agentProviderOffersDefault ? [DEFAULT] : [])] },
    { ...OTHER_PROVIDER, models: [DEFAULT] },
  ]
  const main = catalog.providers[0]
  catalogue = { ...catalog, providers: [main, {
    ...main, id: OTHER_PROVIDER.id, name: OTHER_PROVIDER.name, company: OTHER_PROVIDER.display_name,
    models: main.models.filter((row) => row.id === DEFAULT),
  }] }
}

describe('What the person sees when choosing the agent’s Default', () => {
  for (const how of ['click', 'Enter'] as const) {
    it(`shows one revert notice after ${how} returns to the agent model`, async () => {
      await openSavedChat('model')
      expect(revertNotices()).toEqual([])
      await activateDefault(how)
      const notices = revertNotices()
      expect(notices, 'one revert notice, not zero or two').toHaveLength(1)
      expect(box()).toHaveTextContent(DEFAULT)
    })
  }

  it('shows no revert notice when Default is already in use with no saved effort', async () => {
    const page = await openSavedChat('none')
    expect(page.notices()).toEqual([])
    await activateDefault('click')
    expect(page.notices(), 'a no-op does not produce any notice').toEqual([])
    expect(box()).toHaveTextContent(DEFAULT)
  })

  // The person had chosen only an effort: choosing Default now drops it and says so once.
  it('clears a saved effort and says so once when Default is chosen with saved effort only', async () => {
    const page = await openSavedChat('effort')
    expect(page.notices()).toEqual([])
    await activateDefault('click')
    expect(page.notices(), 'exactly one reset notice and nothing else').toEqual([REVERTED])
    expect(page.store.getState().nextEffort, 'no effort stays chosen').toBe('')
    expect(JSON.parse(localStorage.getItem(EFFORT_KEY) ?? '{}'), 'the saved effort is gone').not.toHaveProperty(SESSION_A)
    expect(box()).toHaveTextContent(DEFAULT)
  })

  it('returns to Default without an effort question or intermediate explicit choice', async () => {
    const { store } = await openSavedChat('model')
    const { list } = await openOptions()
    fireEvent.click(within(list).getByRole('option', { name: (name) => name.includes(LISTED) }))
    const question = await screen.findByRole('dialog', { name: `Finish switching to ${LISTED}` })
    expect(question, 'a regular choice with the same effort limits really asks the person').toBeVisible()
    expect(box()).toHaveTextContent(PREVIOUS)
    fireEvent.click(within(question).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => {
      expect(question).not.toBeInTheDocument()
      expect(box()).toHaveFocus()
    })
    expect(revertNotices()).toEqual([])
    const writes = vi.spyOn(Storage.prototype, 'setItem')
    await activateDefault('click')
    expect(screen.queryAllByRole('dialog'), 'Default does not leave any effort question open').toEqual([])
    expect(box()).toHaveTextContent(DEFAULT)
    const { nextModel, nextModelProvider, nextEffort } = store.getState()
    expect({ nextModel, nextModelProvider, nextEffort }, 'no pending choice to finish or effort to decide').toEqual({
      nextModel: null, nextModelProvider: null, nextEffort: '',
    })
    const choicesWritten = writes.mock.calls.filter(([key]) => key === MODEL_KEY).map(([, value]) => JSON.parse(value))
    expect(choicesWritten.filter((choices) => Object.hasOwn(choices, SESSION_A)), 'no write saves a new or intermediate own pick').toEqual([])
    expect(JSON.parse(localStorage.getItem(MODEL_KEY) ?? '{}'), 'the formerly explicit choice is gone').not.toHaveProperty(SESSION_A)
  })
})

describe('Provider-specific defaults and the old effort note', () => {
  it('returns to the agent pair even when another provider lists its model', async () => {
    listBothProviders(false)
    const chat = await openSavedChat('model')
    const original = JSON.parse(localStorage.getItem(MODEL_KEY) ?? '{}')
    expect(original[SESSION_A]).toStrictEqual(PREVIOUS_PICK)
    const { list } = await openOptions()
    const otherRow = providerRow(list, OTHER_PROVIDER.display_name)
    expect(otherRow).toBeVisible()
    expect(marks(otherRow), 'the other provider is not the agent’s Default').toEqual([])
    const first = within(list).getAllByRole('option')[0]
    expect(first, 'the agent pair is the first Default even if another provider lists the same name').toHaveTextContent(DEFAULT)
    expect(rowsForAgentModel(list), 'one synthetic option and one real option').toEqual([first, otherRow])
    expect(within(first).getByText('Default', { exact: true })).toBeVisible()

    await act(async () => { fireEvent.click(first) })
    expect(JSON.parse(localStorage.getItem(MODEL_KEY) ?? '{}')).not.toHaveProperty(SESSION_A)
    expect(box()).toHaveTextContent(DEFAULT)
    const frame = await chat.send('Follow the agent pair')
    expect(Object.fromEntries(Object.entries(frame.metadata ?? {}).filter(([key]) =>
      ['model_name', 'provider', 'reasoning_effort'].includes(key))), 'the next message supplies no model, provider or effort override').toStrictEqual({})

    const reopened = await openOptions()
    const actualChoice = providerRow(reopened.list, OTHER_PROVIDER.display_name)
    expect(marks(actualChoice)).toEqual([])
    await act(async () => { fireEvent.click(actualChoice) })
    expect(JSON.parse(localStorage.getItem(MODEL_KEY) ?? '{}')[SESSION_A], 'the explicit choice uses the other provider, not the agent provider').toMatchObject({
      model: DEFAULT, provider: OTHER_PROVIDER.id,
    })
  })

  it('marks just the agent provider’s listed row for a model offered twice', async () => {
    listBothProviders(true)
    await openSavedChat('none')
    const { list } = await openOptions()
    const primary = providerRow(list, PROVIDER.display_name)
    const backup = providerRow(list, OTHER_PROVIDER.display_name)
    expect(rowsForAgentModel(list), 'no additional synthetic option').toEqual([primary, backup])
    expect(within(primary).getByText('Default', { exact: true })).toBeVisible()
    expect(marks(backup)).toEqual([])
    expect(within(list).getAllByText('Default', { exact: true })).toHaveLength(1)
  })

  it('matches by model name when the agent provider is unknown', async () => {
    recordedProvider = undefined
    listBothProviders(true)
    await openSavedChat('none')
    const { list } = await openOptions()
    const primary = providerRow(list, PROVIDER.display_name)
    const backup = providerRow(list, OTHER_PROVIDER.display_name)
    expect(rowsForAgentModel(list), 'no synthetic option when the name is listed').toEqual([primary, backup])
    expect(within(primary).getByText('Default', { exact: true })).toBeVisible()
    expect(within(backup).getByText('Default', { exact: true })).toBeVisible()
    expect(within(list).getAllByText('Default', { exact: true })).toHaveLength(2)
  })

  it('removes the effort mapping note and Change link on return to Default', async () => {
    const main = catalog.providers[0]
    catalogue = { ...catalog, providers: [{ ...main, models: main.models.map((row) => row.id === LISTED
      ? { ...row, reasoning: { levels: ['low'], switch: false } }
      : row) }] }
    await openSavedChat('model')
    fireEvent.click(screen.getByTestId('effort-chip'))
    fireEvent.click(await screen.findByRole('radio', { name: 'High' }))
    await waitFor(() => expect(screen.getByTestId('effort-chip')).toHaveFocus())
    const { list } = await openOptions()
    await act(async () => { fireEvent.click(providerRow(list, PROVIDER.display_name, LISTED)) })
    const note = `Effort set to Low. ${LISTED} doesn't offer High.`
    expect(screen.getByText(note, { exact: true })).toBeVisible()
    expect(screen.getByRole('button', { name: /^Change$/ })).toBeVisible()
    await waitFor(() => expect(box()).toHaveFocus())

    await activateDefault('click')
    expect(box()).toHaveTextContent(DEFAULT)
    expect(screen.queryByText(note, { exact: true }), 'the old effort mapping note is gone').not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Change$/ }), 'the old note’s Change link is gone').not.toBeInTheDocument()
  })
})
