import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type {
  AppState, DefaultModel, ErrorResponse, ImageModel, ImageModelList,
  ImageModelUpdateRequest, NotificationList, PendingRestartEntry, Provider, ProviderDeleteResponse,
  ProvidersCatalog, SessionPage, TokenUsageSummary, ValidateTokenResponse, VersionResponse,
} from '@/lib/api/generated/openapi-types'
import { routeTree } from '@/routeTree.gen'

// #2310 T-10, T-11, T-47. The route, app shell, screens, queries and HTTP
// client are real. Stand in for gateway answers at Fetch, not for UI logic.
const SETTINGS = '/settings?tab=providers'
const IMAGE = '/api/v1/providers/image-model'
const OPTIONS = '/api/v1/providers/image-models'
const REMOVE_PROVIDER = '/api/v1/providers/openrouter'
const UNSET = "Not chosen. Agents can't make pictures yet."
// S-27: the notice is present before and after choosing a provider.
const UNSET_DATA_NOTE = 'Your descriptions and starting pictures are sent to the provider you choose.'
const DATA_NOTE = 'Your descriptions and starting pictures are sent to this provider.'
const SIGNED_OUT = 'OpenRouter is signed out. Sign in again, or choose another image model.'
const UNUSABLE = "Can't be used any more. Choose another image model."
const MISSING = "Not in OpenRouter's list. It may not work."
const BOTH = 'Can create and change pictures'
const CREATE = 'Can create pictures'
const UNCHECKED = 'Not checked'
const LIST_FAILED = "Could not load OpenRouter's list. Enter a model id instead."
const SAVED_NOT_IN_USE = 'Saved, but not in use yet. Restart the gateway to apply it.'
const IMAGE_SETTING_KEY = 'agents.defaults.image_creation_model'
const OPENROUTER_ID = 'openai/gpt-image-2'
const GOOGLE_ID = 'gemini-image-fixture'
const MINIMAX_ID = 'MiniMax-H3-Image'
const CHATGPT_ID = 'gpt-image-2'
const TYPED_ID = 'example/typed-image-v7'
const READY: ImageModel = { provider: 'openrouter', model: OPENROUTER_ID, state: 'ready' }
const LISTED: ImageModelList['groups'][number] = {
  provider: 'openrouter', name: 'OpenRouter', list_failed: false,
  models: [{ id: OPENROUTER_ID, name: OPENROUTER_ID, can_change: true }],
}
const GOOGLE: ImageModelList['groups'][number] = {
  provider: 'google', name: 'Google', list_failed: false,
  models: [{ id: GOOGLE_ID, name: GOOGLE_ID, can_change: true }],
}
const FAILED: ImageModelList['groups'][number] = { ...LISTED, list_failed: true, models: [] }
const DEFAULT: DefaultModel = { provider: 'anthropic', model: 'chat-fixture' }
const APP_STATE: AppState = {
  onboarding_complete: true, identity: { mode: 'platform', edition: 'hosted', signed_in: true },
}
const CATALOG: ProvidersCatalog = {
  schema_version: '2.0.0', version: 'v2026.12.28', updated_at: '2026-12-28T00:00:00Z',
  source: 'test fixture', default_resize_limits: { long_edge_px: 1024, max_bytes: 1048576 },
  providers: [], served_from: 'embedded', stale: false,
}

function provider(id: string, name: string, patch: Partial<Provider> = {}): Provider {
  return { id, name, display_name: name, status: 'connected', auth_method: 'api_key',
    backs_default: false, models: [`${id}-chat-fixture`], dependents: [], ...patch }
}

const DEFAULT_PROVIDER = provider('anthropic', 'Anthropic', { backs_default: true, models: [DEFAULT.model] })
const OPENROUTER = provider('openrouter', 'OpenRouter', { has_models_endpoint: true, has_api_key: true })
const REMOVABLE = provider('openrouter', 'OpenRouter', {
  has_api_key: true, locality: 'cloud',
  dependents: [{ id: 'agents.defaults.image_creation_model', name: 'Image model', role: 'image' }],
})

// Browser platform edges: jsdom has no layout or gateway WebSocket session.
// This idle socket emits no unsolicited chat traffic into Settings or Usage.
class IdleGatewaySocket extends EventTarget {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 3
  readyState = IdleGatewaySocket.CONNECTING
  close() { this.readyState = IdleGatewaySocket.CLOSED }
}
class NoLayoutResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}
class IdleFrameWorker {
  postMessage() {}
  terminate() {}
}
const scrolled: Element[] = []
const scrollDescriptor = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollIntoView')
const clients: QueryClient[] = []
let originalCsrf: string | undefined
beforeEach(() => {
  // The signed-in gateway fixture does not issue browser cookies through Fetch.
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
  document.cookie = 'csrf=image-settings-fixture; Path=/'
  scrolled.length = 0
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  vi.stubGlobal('matchMedia', (media: string) => Object.assign(new EventTarget(), {
    matches: false, media, onchange: null, addListener() {}, removeListener() {},
  }))
  vi.stubGlobal('ResizeObserver', NoLayoutResizeObserver)
  vi.stubGlobal('WebSocket', IdleGatewaySocket)
  vi.stubGlobal('Worker', IdleFrameWorker)
  Object.defineProperty(Element.prototype, 'scrollIntoView', {
    configurable: true, value: function (this: Element) { scrolled.push(this) },
  })
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
  if (scrollDescriptor) Object.defineProperty(Element.prototype, 'scrollIntoView', scrollDescriptor)
  else Reflect.deleteProperty(Element.prototype, 'scrollIntoView')
})

function openPage(url = SETTINGS) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  clients.push(client)
  const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: [url] }) })
  const rendered = render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  return { ...rendered, client }
}

function parkImageRead() {
  let snapshot: ImageModel | undefined
  let responded = false
  let release: () => void = () => { throw new Error('test response gate was not initialized') }
  const wait = new Promise<void>((resolve) => { release = resolve })
  return {
    snapshot: () => snapshot,
    responded: () => responded,
    release,
    async respond(value: ImageModel | undefined) {
      snapshot = value
      await wait
      responded = true
    },
  }
}

function reply<T>(body: T, status = 200) { return Response.json(body, { status }) }

function gateway(options: {
  selected?: ImageModel
  list?: ImageModelList
  providers?: Provider[]
  refreshFailsFor?: 'PUT' | 'DELETE'
  saveReason?: ImageModel['reason']
  usage?: TokenUsageSummary
} = {}) {
  let selected = options.selected
  let refreshFailsFor = options.refreshFailsFor
  let pendingRestart: PendingRestartEntry[] = []
  let imageReadGate: ReturnType<typeof parkImageRead> | undefined
  const storedPair = (model: ImageModel | undefined) => model ? { provider: model.provider, model: model.model } : null
  function savedNotRefreshed(method: 'PUT' | 'DELETE', previouslyApplied: ImageModel | undefined) {
    if (refreshFailsFor !== method) return undefined
    refreshFailsFor = undefined
    pendingRestart = [{
      key: IMAGE_SETTING_KEY, reason: 'apply_failed',
      persisted_value: storedPair(selected), applied_value: storedPair(previouslyApplied),
    }]
    return reply<ErrorResponse>({
      error: `image model ${method === 'PUT' ? 'saved' : 'removed'} but config reload failed: test gateway`,
      code: 'saved_not_refreshed', details: { keys: [IMAGE_SETTING_KEY] },
    }, 500)
  }
  let providers = [...(options.providers ?? [DEFAULT_PROVIDER, OPENROUTER])]
  const list = options.list ?? { groups: [LISTED] }
  const traffic: Array<{ method: string; path: string; body: unknown }> = []
  const outsideGateway: string[] = []
  const fetchAnswer = async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(input instanceof Request ? input.url : String(input), window.location.origin)
    if (url.origin !== window.location.origin) {
      outsideGateway.push(url.origin)
      return reply<ErrorResponse>({ error: 'Unexpected external request in page test' }, 502)
    }
    const method = init?.method?.toUpperCase() ?? 'GET'
    const path = url.pathname
    const body: unknown = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    traffic.push({ method, path, body })
    switch (`${method} ${path}`) {
      case `GET ${IMAGE}`: {
        const snapshot = selected
        const gate = imageReadGate
        imageReadGate = undefined
        if (gate) await gate.respond(snapshot)
        return snapshot ? reply(snapshot) : reply<ErrorResponse>({ error: 'no image model' }, 404)
      }
      case `GET ${OPTIONS}`: return reply(list)
      case `PUT ${IMAGE}`: {
        const pair = body as ImageModelUpdateRequest
        const previouslyApplied = selected
        selected = options.saveReason
          ? { ...pair, state: 'unavailable', reason: options.saveReason }
          : { ...pair, state: 'ready' }
        return savedNotRefreshed('PUT', previouslyApplied) ?? reply(selected)
      }
      case `DELETE ${IMAGE}`: {
        const previouslyApplied = selected
        selected = undefined
        return savedNotRefreshed('DELETE', previouslyApplied) ?? new Response(null, { status: 204 })
      }
      case `DELETE ${REMOVE_PROVIDER}`: {
        const dependents = providers.find((row) => row.id === 'openrouter')?.dependents ?? []
        providers = providers.filter((row) => row.id !== 'openrouter')
        if (selected?.provider === 'openrouter') selected = undefined
        return reply<ProviderDeleteResponse>({ deleted: true, dependents, default_changed: false })
      }
      case 'GET /api/v1/state': return reply(APP_STATE)
      case 'GET /api/v1/auth/validate': return reply<ValidateTokenResponse>({ username: 'image-settings-tester' })
      case 'GET /api/v1/about': return reply({ version: '0.1.1', go_version: 'test', os: 'linux', arch: 'amd64', uptime_seconds: 1 })
      case 'GET /api/v1/version': return reply<VersionResponse>({ version: '0.1.1', build_sha: 'dev' })
      case 'GET /api/v1/notifications': return reply<NotificationList>({ items: [], unread_count: 0, revision: 0 })
      case 'GET /api/v1/providers': return reply(providers)
      case 'GET /api/v1/providers/catalog': return reply(CATALOG)
      case 'GET /api/v1/providers/default-model': return reply(DEFAULT)
      case 'GET /api/v1/sessions': return reply<SessionPage>({ sessions: [] })
      case 'GET /api/v1/stats/tokens':
        if (options.usage) return reply(options.usage)
        return reply<ErrorResponse>({ error: 'Usage fixture not installed' }, 404)
      case 'GET /api/v1/config/pending-restart': return reply(pendingRestart)
      case 'GET /api/v1/workspaces':
      case 'GET /api/v1/tasks':
      case 'GET /api/v1/agents': return reply([])
      default: return reply<ErrorResponse>({ error: 'Unscripted test gateway request' }, 404)
    }
  }
  vi.stubGlobal('fetch', fetchAnswer)
  return {
    traffic,
    outsideGateway,
    imageWrites: () => traffic.filter(({ method, path }) => path === IMAGE && method !== 'GET'),
    providerWrites: () => traffic.filter(({ method, path }) => path === REMOVE_PROVIDER && method !== 'GET'),
    imageReads: () => traffic.filter(({ method, path }) => method === 'GET' && path === IMAGE),
    setFromAgent: (next: ImageModel | undefined) => { selected = next },
    holdNextImageRead: () => {
      imageReadGate = parkImageRead()
      return imageReadGate
    },
  }
}

type User = ReturnType<typeof userEvent.setup>

async function card() {
  // Positive control: missing product wiring is not a Settings mount failure.
  expect(await screen.findByTestId('default-model-card')).toBeVisible()
  return screen.findByTestId('image-model-card')
}

async function startChoice(user: User, target: HTMLElement, action: 'Choose' | 'Change' = 'Choose') {
  await user.click(within(target).getByRole('button', { name: `${action} image model` }))
  return within(target).findByTestId('image-model-selector-wrap')
}

async function openPicker(user: User, editor: HTMLElement) {
  await user.click(within(editor).getByTestId('image-model-select'))
  return screen.findByRole('dialog', { name: 'Select model' })
}

async function chooseListed(user: User, editor: HTMLElement, id: string) {
  const picker = await openPicker(user, editor)
  await user.click(await within(picker).findByTestId(`image-model-option-${id}`))
}

async function saveSettings(user: User) {
  await user.click(await screen.findByRole('button', { name: 'Save changes' }))
}

async function readPair(target: HTMLElement, providerName: string, model: string) {
  expect((await within(target).findByTestId('image-model-provider')).textContent?.trim()).toBe(providerName)
  expect(within(target).getByTestId('image-model-model').textContent?.trim()).toBe(model)
}

async function providerRemovalDialog(user: User) {
  expect(await screen.findByTestId('provider-row-openrouter')).toBeVisible()
  await user.click(await screen.findByTestId('configure-btn-openrouter'))
  await user.click(await screen.findByTestId('remove-provider-btn-openrouter'))
  return screen.findByRole('alertdialog')
}

describe('#2310 T-10 — Image model on the real Settings page', () => {
  it('S-27 places the empty card below Default model, saves the exact pair and reads it on cold reopen', async () => {
    const server = gateway()
    const user = userEvent.setup()
    const first = openPage()
    const target = await card()
    const defaultCard = screen.getByTestId('default-model-card')
    expect(defaultCard.nextElementSibling).toBe(target)
    expect(within(target).getByText(UNSET, { exact: true })).toBeVisible()
    expect(within(target).getByText(UNSET_DATA_NOTE, { exact: true })).toBeVisible()
    expect(within(target).queryByText(DATA_NOTE, { exact: true })).not.toBeInTheDocument()
    await chooseListed(user, await startChoice(user, target), OPENROUTER_ID)
    expect(server.imageWrites(), 'choosing a draft must not write it before Save').toEqual([])
    await saveSettings(user)
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: OPENROUTER_ID },
    }])
    first.unmount()
    const readsBeforeReopen = server.traffic.filter(({ method, path }) => method === 'GET' && path === IMAGE).length
    openPage()
    const reopened = await card()
    await readPair(reopened, 'OpenRouter', OPENROUTER_ID)
    expect(within(reopened).getByText(DATA_NOTE, { exact: true })).toBeVisible()
    expect(within(reopened).queryByText(UNSET_DATA_NOTE, { exact: true })).not.toBeInTheDocument()
    expect(within(reopened).getByText(BOTH, { exact: true })).toBeVisible()
    expect(server.traffic.filter(({ method, path }) => method === 'GET' && path === IMAGE).length).toBeGreaterThan(readsBeforeReopen)
  })

  it('S-28 shows the image-list roster only, with one ChatGPT images entry', async () => {
    const server = gateway({
      providers: [DEFAULT_PROVIDER, OPENROUTER, provider('minimax-coding-plan', 'MiniMax'),
        provider('openai-chatgpt', 'ChatGPT', { status: 'signed_in', auth_method: 'sign_in' }),
        provider('google', 'Google', { status: 'disconnected' }),
        provider('openai', 'OpenAI', { custom: true })],
      list: { groups: [LISTED,
        { provider: 'minimax-coding-plan', name: 'MiniMax', list_failed: false,
          models: [{ id: MINIMAX_ID, name: 'MiniMax images', can_change: false }] },
        { provider: 'openai-chatgpt', name: 'ChatGPT', list_failed: false,
          models: [{ id: CHATGPT_ID, name: 'ChatGPT images', can_change: true }] },
      ] },
    })
    const user = userEvent.setup()
    openPage()
    const picker = await openPicker(user, await startChoice(user, await card()))
    expect(within(picker).getAllByRole('option').map((option) => option.dataset.testid).sort())
      .toEqual([OPENROUTER_ID, MINIMAX_ID, CHATGPT_ID].map((id) => `image-model-option-${id}`).sort())
    expect(within(picker).getAllByText('ChatGPT images', { exact: true })).toHaveLength(1)
    expect(within(picker).getByTestId(`image-model-option-${MINIMAX_ID}`)).toBeVisible()
    expect(within(picker).getByTestId(`image-model-option-${OPENROUTER_ID}`)).toBeVisible()
    expect(server.imageWrites()).toEqual([])
  })

  const statuses: Array<{ label: string; selected: ImageModel; group: ImageModelList['groups'][number]; text: string }> = [
    { label: 'signed out takes priority even when list fails', selected: { ...READY, state: 'unavailable', reason: 'not_connected' }, group: FAILED, text: SIGNED_OUT },
    { label: 'own address is unusable even with a listed model', selected: { ...READY, state: 'unavailable', reason: 'address_changed' }, group: LISTED, text: UNUSABLE },
    { label: 'missing provider is unusable', selected: { ...READY, state: 'unavailable', reason: 'provider_missing' }, group: FAILED, text: UNUSABLE },
    { label: 'failed list is not checked', selected: READY, group: FAILED, text: UNCHECKED },
    { label: 'loaded empty list lacks the model', selected: READY, group: { ...LISTED, models: [] }, text: MISSING },
    { label: 'loaded nonempty list also lacks the selected model', selected: READY, group: { ...LISTED, models: [{ id: 'other-model', name: 'Other' }] }, text: MISSING },
    { label: 'restored connection and listed change capability', selected: READY, group: LISTED, text: BOTH },
    { label: 'listed model explicitly cannot change pictures', selected: READY, group: { ...LISTED, models: [{ id: OPENROUTER_ID, name: OPENROUTER_ID, can_change: false }] }, text: CREATE },
    { label: 'listed model with absent change capability', selected: READY, group: { ...LISTED, models: [{ id: OPENROUTER_ID, name: OPENROUTER_ID }] }, text: CREATE },
  ]
  it.each(statuses)('S-29 card precedence: $label', async ({ selected, group, text }) => {
    const server = gateway({ selected, list: { groups: [group] } })
    openPage()
    const target = await card()
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    expect(await within(target).findByText(text, { exact: true })).toBeVisible()
    expect(within(target).getByText(DATA_NOTE, { exact: true })).toBeVisible()
    expect(within(target).queryByText(UNSET_DATA_NOTE, { exact: true })).not.toBeInTheDocument()
    expect(within(target).getByRole('button', { name: 'Change image model' })).toBeEnabled()
    expect(within(target).getByRole('button', { name: 'Remove image model' })).toBeEnabled()
    expect(server.imageWrites()).toEqual([])
  })

  it('S-30 keeps Google selectable while failed OpenRouter accepts a typed ID', async () => {
    const server = gateway({ list: { groups: [FAILED, GOOGLE] }, providers: [DEFAULT_PROVIDER, OPENROUTER, provider('google', 'Google')] })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    const editor = await startChoice(user, target)
    const picker = await openPicker(user, editor)
    const google = await within(picker).findByTestId(`image-model-option-${GOOGLE_ID}`)
    expect(google).toHaveAttribute('aria-disabled', 'false')
    await user.click(google)
    await saveSettings(user)
    await readPair(target, 'Google', GOOGLE_ID)
    await startChoice(user, target, 'Change')
    const input = await within(target).findByTestId('image-model-id-input')
    expect(within(target).getByText(LIST_FAILED, { exact: true })).toBeVisible()
    await user.type(input, TYPED_ID)
    await user.click(within(target).getByTestId('image-model-id-use'))
    await saveSettings(user)
    await readPair(target, 'OpenRouter', TYPED_ID)
    expect(await within(target).findByText(UNCHECKED, { exact: true })).toBeVisible()
    expect(server.imageWrites()).toEqual([
      { method: 'PUT', path: IMAGE, body: { provider: 'google', model: GOOGLE_ID } },
      { method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: TYPED_ID } },
    ])
    expect(server.traffic.every(({ path }) => path.startsWith('/api/v1/'))).toBe(true)
    expect(server.outsideGateway, 'the browser must not contact the image provider when saving').toEqual([])
  })

  it('S-33 displays a server-side set and clear on subsequent independent visits', async () => {
    const server = gateway()
    const first = openPage()
    expect(await within(await card()).findByText(UNSET, { exact: true })).toBeVisible()
    first.unmount()
    server.setFromAgent(READY)
    const second = openPage()
    await readPair(await card(), 'OpenRouter', OPENROUTER_ID)
    second.unmount()
    server.setFromAgent(undefined)
    openPage()
    expect(await within(await card()).findByText(UNSET, { exact: true })).toBeVisible()
    expect(server.imageWrites()).toEqual([])
  })

  it('S-29 clears the visible selection after confirmed removal of its provider', async () => {
    const server = gateway({ selected: READY, providers: [DEFAULT_PROVIDER, REMOVABLE] })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    const dialog = await providerRemovalDialog(user)
    const confirm = within(dialog).getByRole('button', { name: 'Remove' })
    await waitFor(() => expect(confirm).toBeEnabled())
    await user.click(confirm)
    expect(await within(target).findByText(UNSET, { exact: true })).toBeVisible()
    await waitFor(() => expect(screen.queryByTestId('provider-row-openrouter')).not.toBeInTheDocument())
    expect(server.providerWrites().map(({ method, path }) => ({ method, path }))).toEqual([{ method: 'DELETE', path: REMOVE_PROVIDER }])
    expect(server.imageWrites(), 'the provider deletion itself clears the dependent').toEqual([])
  })
})

it('#2310 T-11 / S-29 names Image model before removing its provider', async () => {
  const server = gateway({ selected: READY, providers: [DEFAULT_PROVIDER, REMOVABLE] })
  openPage()
  const dialog = await providerRemovalDialog(userEvent.setup())
  const group = within(dialog).getByTestId('dependent-group-image')
  expect(within(group).getByText(/\bimage model\b/i, { selector: 'p' })).toBeVisible()
  expect(within(group).getByRole('listitem')).toHaveTextContent(/^Image model$/)
  expect(within(dialog).getByRole('button', { name: 'Remove' })).toBeEnabled()
  expect(server.providerWrites(), 'warning appears before the destructive call').toEqual([])
})

// Later #2310 decisions. Tabbing from actual page focus, never calling
// element.focus(), proves the controls are reachable without a pointer.
async function tabTo(user: User, target: HTMLElement) {
  const visited = new Set<Element>()
  while (document.activeElement !== target) {
    const current = document.activeElement
    if (!current || visited.has(current)) {
      throw new Error(`Tab order did not reach ${target.getAttribute('data-testid') ?? target.textContent}`)
    }
    visited.add(current)
    await user.tab()
  }
  expect(target).toHaveFocus()
}

async function activate(user: User, button: HTMLElement, keyboardOnly: boolean) {
  if (keyboardOnly) {
    await tabTo(user, button)
    await user.keyboard('{Enter}')
  } else {
    await user.click(button)
  }
}

async function removeImageModel(user: User, target: HTMLElement, hasWritten: () => boolean, keyboardOnly = false) {
  await activate(user, within(target).getByRole('button', { name: 'Remove image model' }), keyboardOnly)
  const next = await waitFor(() => {
    if (hasWritten()) return { kind: 'sent' as const }
    const confirm = screen.queryByRole('alertdialog')
    const save = screen.queryByRole('button', { name: 'Save changes' })
    if (confirm) return { kind: 'confirm' as const, dialog: confirm }
    if (save && !save.hasAttribute('disabled')) return { kind: 'save' as const, button: save }
    throw new Error('Remove neither sent DELETE nor offered an enabled confirmation or Save')
  })
  if (next.kind === 'confirm') {
    await activate(user, within(next.dialog).getByRole('button', { name: 'Remove' }), keyboardOnly)
    await waitFor(() => {
      if (!hasWritten()) expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled()
    })
    if (!hasWritten()) await activate(user, screen.getByRole('button', { name: 'Save changes' }), keyboardOnly)
  } else if (next.kind === 'save') {
    await activate(user, next.button, keyboardOnly)
  }
}

async function savedButNotApplied(user: User) {
  const modal = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(modal).getByRole('button', { name: 'Restart now' })).toBeEnabled()
  // The lead's correction to late decision 1 uses the usual Settings restart
  // flow. Choosing Later allows checking the saved card without restarting.
  await user.click(within(modal).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(modal).not.toBeInTheDocument())
  expect(await screen.findByText(SAVED_NOT_IN_USE, { exact: true })).toBeVisible()
  expect(screen.queryByText(/^\d+ unsaved changes?$/i)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Save changes' })).not.toBeInTheDocument()
}

describe('#2310 later Settings decisions', () => {
  it('late 1 / save: ends the draft, offers the usual restart, and displays the newly saved pair', async () => {
    const server = gateway({ refreshFailsFor: 'PUT' })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await chooseListed(user, await startChoice(user, target), OPENROUTER_ID)
    expect(await screen.findByText(/^1 unsaved change$/i)).toBeVisible()
    await saveSettings(user)
    await savedButNotApplied(user)
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: OPENROUTER_ID },
    }])
  })

  it('late 1 / remove: ends the draft, offers the usual restart, and displays the saved clearing', async () => {
    const server = gateway({ selected: READY, refreshFailsFor: 'DELETE' })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    await removeImageModel(user, target, () => server.imageWrites().length > 0)
    await savedButNotApplied(user)
    expect(await within(target).findByText(UNSET, { exact: true })).toBeVisible()
    expect(server.imageWrites()).toEqual([{ method: 'DELETE', path: IMAGE, body: undefined }])
  })

  it('late 2: saves a signed-out provider and displays the not_connected reason, not the listed capability', async () => {
    const server = gateway({ saveReason: 'not_connected', providers: [DEFAULT_PROVIDER, { ...OPENROUTER, status: 'disconnected', has_api_key: false }] })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await chooseListed(user, await startChoice(user, target), OPENROUTER_ID)
    await saveSettings(user)
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    expect(await within(target).findByText(SIGNED_OUT, { exact: true })).toBeVisible()
    expect(within(target).queryByText(BOTH, { exact: true })).not.toBeInTheDocument()
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: OPENROUTER_ID },
    }])
  })

  it('late 3: cold URL highlights and requests scrolling on Image model, not Default model', async () => {
    gateway()
    openPage(`${SETTINGS}&row=image-model`)
    const target = await card()
    const row = target.closest('[data-settings-row="image-model"]')
      ?? target.querySelector('[data-settings-row="image-model"]')
    expect(row, 'settings row marker belongs to the image card').not.toBeNull()
    expect(row).toHaveAttribute('data-settings-row-target')
    expect(row).toHaveAttribute('aria-current', 'true')
    expect(scrolled).toContain(row)
    expect(screen.getByTestId('default-model-card')).not.toHaveAttribute('data-settings-row-target')
  })

  it('late 4: a provider without a served list can save typed ID and reports Not checked', async () => {
    const server = gateway({
      providers: [DEFAULT_PROVIDER, { ...OPENROUTER, has_models_endpoint: false, models: [] }],
      list: { groups: [FAILED] },
    })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await user.click(await within(target).findByRole('button', { name: 'Choose image model' }))
    await user.type(await within(target).findByTestId('image-model-id-input'), TYPED_ID)
    await user.click(within(target).getByTestId('image-model-id-use'))
    await saveSettings(user)
    await readPair(target, 'OpenRouter', TYPED_ID)
    expect(await within(target).findByText(UNCHECKED, { exact: true })).toBeVisible()
    expect(within(target).queryByText(MISSING, { exact: true })).not.toBeInTheDocument()
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: TYPED_ID },
    }])
  })

  it('late 5 and T-10: keyboard-only choose, type, Save, Remove, and return focus to a usable Choose control', async () => {
    const server = gateway({ list: { groups: [FAILED] } })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await activate(user, await within(target).findByRole('button', { name: 'Choose image model' }), true)
    const input = await within(target).findByTestId('image-model-id-input')
    await tabTo(user, input)
    await user.keyboard(TYPED_ID)
    expect(input).toHaveValue(TYPED_ID)
    await activate(user, within(target).getByTestId('image-model-id-use'), true)
    await activate(user, await screen.findByRole('button', { name: 'Save changes' }), true)
    await readPair(target, 'OpenRouter', TYPED_ID)
    await removeImageModel(user, target, () => server.imageWrites().some(({ method }) => method === 'DELETE'), true)
    expect(await within(target).findByText(UNSET, { exact: true })).toBeVisible()
    await waitFor(() => expect(within(target).getByRole('button', { name: 'Choose image model' })).toHaveFocus())
    expect(server.imageWrites()).toEqual([
      { method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: TYPED_ID } },
      { method: 'DELETE', path: IMAGE, body: undefined },
    ])
  })
})

describe('#2310 follow-up Settings rows (before/after bae60a62bd)', () => {
  it('reselecting the persisted model leaves no draft, even when a later server read clears the pair', async () => {
    const server = gateway({ selected: READY })
    const user = userEvent.setup()
    const { client } = openPage()
    const target = await card()
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    await chooseListed(user, await startChoice(user, target, 'Change'), OPENROUTER_ID)
    expect(screen.queryByText(/^1 unsaved change$/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save changes' })).not.toBeInTheDocument()
    expect(server.imageWrites()).toEqual([])

    const readsBefore = server.imageReads().length
    server.setFromAgent(undefined)
    // Ask the real page queries to reread while keeping the same mounted UI.
    await act(async () => { await client.refetchQueries({ type: 'active' }) })
    expect(server.imageReads().length).toBeGreaterThan(readsBefore)
    const current = await card()
    expect(await within(current).findByText(UNSET, { exact: true })).toBeVisible()
    expect(within(current).queryByTestId('image-model-model')).not.toBeInTheDocument()
    expect(screen.queryByText(/^1 unsaved change$/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save changes' })).not.toBeInTheDocument()
    expect(server.imageWrites()).toEqual([])
  })

  it('an old read arriving after a saved_not_refreshed write cannot replace the newly saved model', async () => {
    const server = gateway({ selected: READY, refreshFailsFor: 'PUT', list: {
      groups: [{ ...LISTED, models: [...LISTED.models, { id: TYPED_ID, name: TYPED_ID, can_change: true }] }],
    } })
    const user = userEvent.setup()
    const { client } = openPage()
    const target = await card()
    await readPair(target, 'OpenRouter', OPENROUTER_ID)
    const stale = server.holdNextImageRead()
    let read = Promise.resolve()
    act(() => { read = client.refetchQueries({ type: 'active' }) })

    const seenAfterWrite: string[] = []
    const observer = new MutationObserver(() => {
      const model = within(target).queryByTestId('image-model-model')?.textContent?.trim()
      if (model) seenAfterWrite.push(model)
    })
    try {
      await waitFor(() => expect(stale.snapshot(), 'the in-flight answer captured the OLD pair').toEqual(READY))
      await chooseListed(user, await startChoice(user, target, 'Change'), TYPED_ID)
      await saveSettings(user)
      await savedButNotApplied(user)
      await readPair(target, 'OpenRouter', TYPED_ID)
      expect(server.imageWrites()).toEqual([{
        method: 'PUT', path: IMAGE, body: { provider: 'openrouter', model: TYPED_ID },
      }])
      expect(stale.responded(), 'the old response must still be held after the write was handled').toBe(false)
      observer.observe(target, { childList: true, characterData: true, subtree: true })
      await act(async () => { stale.release(); await read })
      expect(stale.responded(), 'the server sent the captured old answer').toBe(true)
      expect(seenAfterWrite, 'the card must not flash the superseded pair').not.toContain(OPENROUTER_ID)
      await readPair(target, 'OpenRouter', TYPED_ID)
      expect(screen.queryByText(/^1 unsaved change$/i)).not.toBeInTheDocument()
    } finally {
      observer.disconnect()
      await act(async () => { stale.release(); await read })
    }
  })
})

const MIXED_MODEL = 'fixture-text-and-pictures'
const PICTURE_MODEL = 'fixture-pictures-only'
const TOKEN_MODEL = 'fixture-tokens-only'
const ZERO_MODEL = 'fixture-no-usage'
const NO_TOKENS = 'tokens not reported'
const PERIOD = { period_start: '2026-12-01T00:00:00Z', period_end: '2027-01-01T00:00:00Z' }

const PICTURES_ONLY: TokenUsageSummary = {
  ...PERIOD,
  agents: [{
    agent_id: 'a', agent_name: 'Agent A', tokens_in: 0, tokens_out: 0, tokens_total: 0,
    by_model: { [PICTURE_MODEL]: { total: 0, pictures: 1 } },
  }],
}

const MIXED_USAGE: TokenUsageSummary = {
  ...PERIOD,
  agents: [
    {
      agent_id: 'a', agent_name: 'Agent A', tokens_in: 47, tokens_out: 50, tokens_total: 97,
      by_model: {
        [MIXED_MODEL]: { in: 20, out: 50, total: 70, pictures: 2 },
        [TOKEN_MODEL]: { in: 27, total: 27 },
        // S-36 dataset: input may be present even when total is not reported.
        [PICTURE_MODEL]: { in: 10, total: 0, pictures: 1 },
        [ZERO_MODEL]: { total: 0 },
      },
    },
    {
      agent_id: 'b', agent_name: 'Agent B', tokens_in: 0, tokens_out: 0, tokens_total: 53,
      // Reported total need not equal input + output for images.
      by_model: { [MIXED_MODEL]: { total: 53, pictures: 1 } },
    },
  ],
}

async function usageByModel(user: User) {
  await screen.findByRole('heading', { name: 'Usage' })
  const byAgent = await screen.findByRole('tab', { name: 'By agent' })
  await tabTo(user, byAgent)
  await user.keyboard('{ArrowRight}{Enter}')
  expect(screen.getByRole('tab', { name: 'By model' })).toHaveAttribute('aria-selected', 'true')
  return screen.findByTestId('tab-content-model')
}

function modelRow(table: HTMLElement, name: string) {
  const rows = within(table).getAllByRole('listitem').filter((row) => within(row).queryByText(name, { exact: true }) !== null)
  expect(rows, `one visible model row for ${name}`).toHaveLength(1)
  expect(rows[0]).toBeVisible()
  return rows[0]!
}

describe('#2310 T-47 — real Usage page', () => {
  it('S-35 and S-36: keyboard opens the model table, aggregating tokens and pictures across two agents', async () => {
    const server = gateway({ usage: MIXED_USAGE })
    openPage('/usage')
    const table = await usageByModel(userEvent.setup())
    const mixed = modelRow(table, MIXED_MODEL)
    expect(within(mixed).getByText('123', { exact: true })).toBeVisible() // 70 + 53 reported totals.
    expect(within(mixed).getByText('3 pictures', { exact: true })).toBeVisible() // 2 + 1 pictures.
    expect(within(mixed).queryByText(NO_TOKENS, { exact: true })).not.toBeInTheDocument()
    const tokens = modelRow(table, TOKEN_MODEL)
    expect(within(tokens).getByText('27', { exact: true })).toBeVisible()
    expect(within(tokens).queryByText(/^\d+ pictures?$/)).not.toBeInTheDocument()
    const picture = modelRow(table, PICTURE_MODEL)
    expect(within(picture).getByText('1 picture', { exact: true })).toBeVisible()
    expect(within(picture).getByText(NO_TOKENS, { exact: true })).toBeVisible()
    expect(within(picture).queryByText('0', { exact: true })).not.toBeInTheDocument()
    expect(within(table).queryByText(ZERO_MODEL, { exact: true })).not.toBeInTheDocument()
    expect(within(table).getAllByRole('listitem')).toHaveLength(3)
    expect(server.traffic.some(({ method, path }) => method === 'GET' && path === '/api/v1/stats/tokens')).toBe(true)
  })

  it('S-36: a pictures-only snapshot is not the Usage empty state and the model row is reachable by keyboard', async () => {
    gateway({ usage: PICTURES_ONLY })
    openPage('/usage')
    await screen.findByRole('heading', { name: 'Usage' })
    await waitFor(() => expect(screen.queryByTestId('usage-skeleton')).not.toBeInTheDocument())
    expect(screen.queryByTestId('usage-empty'), 'a valid picture is data even with no tokens').not.toBeInTheDocument()
    const table = await usageByModel(userEvent.setup())
    const picture = modelRow(table, PICTURE_MODEL)
    expect(within(picture).getByText('1 picture', { exact: true })).toBeVisible()
    expect(within(picture).getByText(NO_TOKENS, { exact: true })).toBeVisible()
    expect(within(table).getAllByRole('listitem')).toEqual([picture])
  })

  it('late 6: no picture row shows money and only positive picture count with zero total shows tokens not reported', async () => {
    gateway({ usage: MIXED_USAGE })
    openPage('/usage')
    const table = await usageByModel(userEvent.setup())
    const mixed = modelRow(table, MIXED_MODEL)
    const picture = modelRow(table, PICTURE_MODEL)
    const tokenOnly = modelRow(table, TOKEN_MODEL)
    expect(within(mixed).getByText('3 pictures', { exact: true })).toBeVisible()
    expect(within(picture).getByText('1 picture', { exact: true })).toBeVisible()
    // No ModelTokens wire field for monetary cost; reject visible monetary
    // vocabulary even if the UI invented a cost or a zero-price placeholder.
    const money = /\p{Sc}|\b(?:USD|EUR|GBP|price|cost|dollars?|cents?|free|billed)\b/iu
    expect(mixed).not.toHaveTextContent(money)
    expect(picture).not.toHaveTextContent(money)
    expect(within(mixed).queryByText(NO_TOKENS, { exact: true })).not.toBeInTheDocument()
    expect(within(tokenOnly).queryByText(NO_TOKENS, { exact: true })).not.toBeInTheDocument()
    expect(within(table).getAllByText(NO_TOKENS, { exact: true })).toEqual([within(picture).getByText(NO_TOKENS, { exact: true })])
  })
})

const HERO_LABELS = ['Total tokens', 'Cached', 'Uncached'] as const

function heroCard(row: HTMLElement, label: typeof HERO_LABELS[number]) {
  const cards = Array.from(row.children).filter((child): child is HTMLElement =>
    child instanceof HTMLElement && within(child).queryByText(label, { exact: true }) !== null)
  expect(cards, `exactly one top stat card named ${label}`).toHaveLength(1)
  return within(cards[0]!)
}

describe('#2310 follow-up Usage top cards (US-6.3, before/after bae60a62bd)', () => {
  it('picture-only usage shows a dash, not zero, and names the unreported total, cached and uncached values', async () => {
    gateway({ usage: PICTURES_ONLY })
    openPage('/usage')
    const hero = await screen.findByTestId('usage-hero-row')
    for (const label of HERO_LABELS) {
      const stat = heroCard(hero, label)
      const dash = stat.getByText('—', { exact: true })
      expect(dash, `${label} uses the visible unreported marker`).toBeVisible()
      expect(dash, `${label} hides the visual dash from screen readers`).toHaveAttribute('aria-hidden', 'true')
      const spoken = stat.getByText('not reported', { exact: true })
      expect(spoken, `${label} gives screen readers the unreported value`).toBeInTheDocument()
      expect(spoken, `${label} does not hide the spoken value from screen readers`).not.toHaveAttribute('aria-hidden')
      expect(spoken.closest('[aria-hidden="true"]'), `${label} spoken value has no hidden ancestor`).toBeNull()
      expect(stat.queryByText(/^0(?:\s+(?:tokens|of total))?$/), `${label} must not present zero as reported`).not.toBeInTheDocument()
    }
  })

  it('control: no pictures and no tokens still uses the existing Usage empty state', async () => {
    gateway({ usage: { ...PERIOD, agents: [] } })
    openPage('/usage')
    const blank = await screen.findByTestId('usage-empty')
    expect(within(blank).getByText('No usage yet', { exact: true })).toBeVisible()
    expect(screen.queryByTestId('usage-hero-row')).not.toBeInTheDocument()
  })

  it('control: with pictures and reported tokens the top cards keep the real totals', async () => {
    const [a, b] = MIXED_USAGE.agents
    gateway({ usage: {
      ...MIXED_USAGE, tokens_cache_read: 11, tokens_cache_write: 7,
      agents: [{ ...a!, tokens_in: 29, tokens_cache_read: 11, tokens_cache_write: 7, by_model: {
        ...a!.by_model, [MIXED_MODEL]: { in: 2, out: 50, cache_read: 11, cache_write: 7, total: 70, pictures: 2 },
      } }, b!],
    } })
    openPage('/usage')
    const hero = await screen.findByTestId('usage-hero-row')
    const reported = [['Total tokens', '150'], ['Cached', '18'], ['Uncached', '132']] as const // 97 + 53, 11 + 7, 150 - 18.
    for (const [label, value] of reported) {
      const stat = heroCard(hero, label)
      const number = stat.getByText(value, { exact: true })
      expect(number, `${label} shows the reported number`).toBeVisible()
      expect(number, `${label} reads the reported number, not a decorative value`).not.toHaveAttribute('aria-hidden')
      expect(number.closest('[aria-hidden="true"]'), `${label} reported number has no hidden ancestor`).toBeNull()
      expect(stat.queryByText('not reported', { exact: true }), `${label} reports a real number`).not.toBeInTheDocument()
      expect(stat.queryByText('—', { exact: true }), `${label} does not use the unreported marker`).not.toBeInTheDocument()
    }
  })
})

const OPENAI_DIRECT_MODELS = [
  'gpt-image-2.6-flare',
  'gpt-image-2.6-sunburst',
  'gpt-image-2.5-flare',
  'gpt-image-2.5-sunburst',
] as const
const GOOGLE_DOC_ID = 'gemini-nano-banana-3'
const ORIGIN_BADGE_WORDING = /\b(?:documentation|documented|not tried|untried|unverified|untested|origin|warning)\b/i

function directProviders(): Provider[] {
  return [
    DEFAULT_PROVIDER,
    provider('openai', 'OpenAI'),
    // A known provider row carries its full catalog label as display_name.
    provider('minimax', 'minimax', { display_name: 'MiniMax (minimax.io)' }),
    provider('google', 'Google'),
  ]
}

function directGroups(): ImageModelList['groups'] {
  return [
    {
      provider: 'openai',
      name: 'OpenAI',
      list_failed: false,
      models: OPENAI_DIRECT_MODELS.map((id) => ({ id, name: id, can_change: true })),
    },
    {
      provider: 'minimax',
      name: 'MiniMax (minimax.io)',
      list_failed: false,
      models: [{ id: MINIMAX_ID, name: MINIMAX_ID, can_change: true }],
    },
    {
      provider: 'google',
      name: 'Google',
      list_failed: false,
      models: [{ id: GOOGLE_DOC_ID, name: 'Nano Banana 3', can_change: true }],
    },
  ]
}

function expectNoOriginBadge(root: HTMLElement): void {
  for (const node of [root, ...Array.from(root.querySelectorAll<HTMLElement>('*'))]) {
    const text = [
      node.textContent,
      node.getAttribute('aria-label'),
      node.getAttribute('title'),
      node.getAttribute('data-origin'),
      node.getAttribute('data-origin-badge'),
    ].filter(Boolean).join(' ')
    expect(text, 'fixed-list rows carry no origin badge or warning').not.toMatch(ORIGIN_BADGE_WORDING)
  }
}

describe('#2310 T-10/S-27/S-28 documented provider rows', () => {
  it('S-28: connected direct OpenAI and normal MiniMax rows appear with their own list names and no origin badge', async () => {
    gateway({ providers: directProviders(), list: { groups: directGroups() } })
    const user = userEvent.setup()
    openPage()
    const picker = await openPicker(user, await startChoice(user, await card()))
    const options = within(picker).getAllByRole('option').map((option) => option.dataset.testid)
    expect(options.sort()).toEqual([
      ...OPENAI_DIRECT_MODELS.map((id) => `image-model-option-${id}`),
      `image-model-option-${MINIMAX_ID}`,
      `image-model-option-${GOOGLE_DOC_ID}`,
    ].sort())
    expect(within(picker).getAllByTestId('model-selector-vendor-heading').map((heading) => heading.textContent?.trim()))
      .toEqual(['OpenAI', 'MiniMax (minimax.io)', 'Google'])
    expectNoOriginBadge(picker)
  })

  it('S-27: picking the direct OpenAI row saves and shows provider, model and capability with no origin badge', async () => {
    const server = gateway({ providers: directProviders(), list: { groups: directGroups() } })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await chooseListed(user, await startChoice(user, target), 'gpt-image-2.6-flare')
    await saveSettings(user)
    await readPair(target, 'OpenAI', 'gpt-image-2.6-flare')
    expect(await within(target).findByText(BOTH, { exact: true })).toBeVisible()
    expectNoOriginBadge(target)
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'openai', model: 'gpt-image-2.6-flare' },
    }])
  })

  it('S-27: picking the normal MiniMax row saves and shows the short provider name, model and capability with no origin badge', async () => {
    const server = gateway({ providers: directProviders(), list: { groups: directGroups() } })
    const user = userEvent.setup()
    openPage()
    const target = await card()
    await chooseListed(user, await startChoice(user, target), MINIMAX_ID)
    await saveSettings(user)
    await readPair(target, 'MiniMax', MINIMAX_ID)
    expect(await within(target).findByText(BOTH, { exact: true })).toBeVisible()
    expectNoOriginBadge(target)
    expect(server.imageWrites()).toEqual([{
      method: 'PUT', path: IMAGE, body: { provider: 'minimax', model: MINIMAX_ID },
    }])
  })
})
