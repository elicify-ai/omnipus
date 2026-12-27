// ModelPicker late-arrival tests — the effort control after opening a chat
// directly (#2162; see tests/e2e/effort.spec.ts S-07/S-08, "effort-chip never
// appears").
//
// Behaviour under test: whatever order the session, agents and providers/catalog
// answers arrive in, the composer ends in the SAME seeded state as the normal
// order, and a late arrival never overwrites a choice the person already made.
//
// Specification source (expected values, NOT the implementation):
//   - What must be true:
//     1 the control appears once agents + catalogue are there, in any arrival
//       order; 2 the seeded value is the chat's stored choice first, then the
//       last model in the chat, then the agent's model WITH its provider;
//       3 a pre-arrival pick (model AND effort) is never overwritten;
//       4 an agent without a model or gone from the list sets nothing, writes
//       repeatedly never; 5 once set, new messages and a reloaded agent list do
//       not change it; 6 the "__pending" and first-message rules stay.
//   - Rows (all with the agents list late): the control appears; a pre-arrival
//     pick stays — the naive "write lastSeedKey later" repair must fail this
//     row; a stored choice wins; after switching chats the RIGHT agent's
//     default; messages arriving late have their own row.
//   - Contracts the oracles cite inside the code (read, not invented): #1436
//     stored-choice precedence; FR-055 effort lives with the model choice;
//     an agent-default seed carries the agent's own provider; S-41 a
//     fresh conversation starts effort Not set.
//
// Unit boundary: REAL ModelPicker, ComposerEffortChip, ModelSelector,
// EffortControl, zustand stores, TanStack Query, localStorage model-choice
// store. Substituted ONLY the HTTP edge (@/lib/api fetchers) with answers the
// test can hold back — the fault IS an arrival order, so the edge must be
// controllable. No application mocks.
//
// Rows on the pre-change code: marked RED where they fail there; the others
// are guards (they pass on the pre-change code and must stay green after the
// repair).
//
// Mechanics: every chat open and switch runs the REAL setActiveSession
// (src/store/session.ts) through the openChat helper — it also runs
// syncForeground, which brings the new chat's bucket to the foreground and
// RELEASES the left chat's history (rows wiped, historyNeedsSnapshot).
// Consequences written into the rows: a transcript fixture planted before an
// open would be wiped by the projection (the transcript-already-read row goes
// through the real read instead), and the three return rows drive the return's
// own re-read (what a real re-entry does) because the transcript genuinely left
// with the release. The "__pending" rows use setActiveSession('__pending') —
// the real mint path (sendMessage's pending session calls it); only the
// unconfirmed record is planted, a real one needs a live server ack. The one
// remaining useChatStore.setState({ messages }) is the live-message freeze
// row's another-model step, put there deliberately: no REAL live path carries a
// model (token frames never set .model), and a page load would conflate the
// step with the "once per chat" rule.
//
// History rows drive the REAL paths: loadLatestHistory/retryHistory/
// loadOlderHistory/loadNewerHistory over a staged fetchSessionMessages seam,
// and live/attach traffic through the REAL handleFrame. Precedence everywhere:
// own pick, stored choice, last model used in the chat, default of the agent;
// "once" applies per chat, not per page.
//
// Mutation notes (failability, verified later):
//   - the naive repair (write lastSeedKey only when the seed lands) must fail
//     the pre-arrival pick rows and must NOT fail the late-control, switched-
//     chat or materialized rows;
//   - dropping the late fill fails the late-control rows; filling from the
//     WRONG agent fails the switched-chat row; filling while a user pick is in
//     force fails the pick rows; restoring a stored choice only after the
//     agents answer fails the stored-choice row's "at once" half;
//   - a repair that re-seeds on ANY historyLoaded flip or any page load fails
//     (c) and the per-chat rows; one that ignores historyLoaded entirely and
//     re-seeds on every message change fails the freeze rows.
//
// Known gaps (deliberate): providers/catalogue-late orders are only covered by
// the browser row (tests/e2e/effort.spec.ts) and EffortControl's own loading
// tests; session-arrives-last is the ordinary navigation path already covered
// by ModelPicker.test.tsx. historyLoaded separates the first load (may re-seed
// a default-seeded chat) from later messages, pages and catch-ups (never).
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, renderHook, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useChatStore, type ChatMessage } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import { modelChoiceNow } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import { PROVIDERS_CATALOG_QUERY_KEY } from '@/lib/providersCatalogQuery'
import { runWebEffortCommand } from '@/lib/effort/chatEffortChoice'
import type { ClientFrame, ServerFrame, WsConnection } from '@/lib/ws'
import type { PendingFirstSend } from '@/store/chat/types'
import type { Agent, ProvidersCatalog, Session, Workspace } from '@/lib/api'
import type { SessionHistoryPage } from '@/lib/api/sessions'
import { fetchAgents, fetchProviders, fetchProvidersCatalog } from '@/lib/api'
// Synthetic history payloads for the REAL load/apply path (loadLatestHistory /
// handleFrame): fixture builders only, never the behaviour oracle.
import { entry, page, snapshot, replay, STAMP } from '../../../../tests/chat-history-paging/fixtures'
import type { Message } from '@/lib/api/generated/openapi-types'

// ── The held-back answers (the one substitution: the HTTP edge) ───────────────

// Each fetcher consumes the OLDEST staged answer for its kind; an un-staged
// fetch throws, so an unexpected extra request fails the test loudly instead
// of hanging a query.
const gates = vi.hoisted(() => {
  type Kind = 'agents' | 'providers' | 'catalog' | 'config' | 'history'
  type Staged = { promise: Promise<unknown>; resolve: (value: unknown) => void; reject: (reason: unknown) => void }
  const staged: Record<Kind, Staged[]> = { agents: [], providers: [], catalog: [], config: [], history: [] }
  function make(): Staged {
    let resolve!: (value: unknown) => void
    let reject!: (reason: unknown) => void
    const promise = new Promise<unknown>((res, rej) => { resolve = res; reject = rej })
    return { promise, resolve, reject }
  }
  return {
    stage(kind: Kind): Staged {
      const answer = make()
      staged[kind].push(answer)
      return answer
    },
    stageResolved(kind: Kind, value: unknown): void {
      const answer = make()
      answer.resolve(value)
      staged[kind].push(answer)
    },
    take(kind: Kind): Promise<unknown> {
      const answer = staged[kind].shift()
      if (!answer) throw new Error(`unexpected extra ${kind} fetch — stage an answer for it`)
      return answer.promise
    },
    reset(): void {
      for (const kind of Object.keys(staged) as Kind[]) staged[kind] = []
    },
  }
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn(() => gates.take('agents')),
    fetchProviders: vi.fn(() => gates.take('providers')),
    fetchProvidersCatalog: vi.fn(() => gates.take('catalog')),
    fetchConfig: vi.fn(() => gates.take('config')),
  }
})

// The history read seam: the REAL loadLatestHistory/retryHistory/loadOlder/
// loadNewerHistory store actions run against staged pages here. Live frames
// (token / session_state / snapshot / replay) go through the REAL handleFrame
// unmocked.
vi.mock('@/lib/api/sessions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions')>()
  return {
    ...actual,
    fetchSessionMessages: vi.fn(() => gates.take('history')),
  }
})

// ── Fixtures (constructed test data, mirrors ModelPicker.test.tsx style) ──────

const AGENT_MIA = {
  figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core',
  status: 'active', model: 'z-ai/glm-5.2', provider: 'openrouter', description: 'Assistant',
}
const AGENT_REX = {
  figure: 'Omnipus', role: 'general', id: 'rex', name: 'Rex', type: 'core',
  status: 'active', model: 'openai/gpt-4o', provider: 'openrouter', description: 'Researcher',
}
const AGENT_JIM = {
  figure: 'Omnipus', role: 'general', id: 'jim', name: 'Jim', type: 'core',
  status: 'idle', description: 'Orchestrator', // no model — point 4's agent without one
}
const DEFAULT_AGENTS = [AGENT_MIA, AGENT_REX, AGENT_JIM]
// The reloaded list's mia default is deliberately DIFFERENT — the seeded value must keep
// its value anyway ("as today").
const RELOADED_AGENTS = [
  { ...AGENT_MIA, model: 'x-ai/renamed-default' },
  AGENT_REX,
  AGENT_JIM,
]
const PROVIDERS = [
  { id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected', models: ['z-ai/glm-5.2', 'openai/gpt-4o'] },
]
const PROVIDERS_EMPTY = [
  { id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected', models: [] },
]

function makeCatalog(models: Record<string, { levels?: string[]; switch?: boolean } | undefined>): ProvidersCatalog {
  return {
    schema_version: '2.0.0',
    version: 'v2026.12.26',
    updated_at: '2026-12-26T00:00:00Z',
    source: 'test',
    served_from: 'embedded',
    stale: false,
    default_resize_limits: { long_edge_px: 2048, max_bytes: 10485760 },
    providers: [
      {
        id: 'openrouter', name: 'openrouter', company: 'OpenRouter',
        api: 'https://openrouter.ai/api/v1',
        protocol: 'openai-compatible',
        protocols: [{ protocol: 'openai-compatible', api: 'https://openrouter.ai/api/v1' }],
        tier: 'popular', auth_methods: ['api_key'], aliases: [], locality: 'cloud',
        models: Object.entries(models).map(([id, reasoning]) => ({
          id, name: id, context_window: 128000, max_output_tokens: 8192,
          input_modalities: ['text'], tool_call: true, status: 'active', reasoning,
        })),
      },
    ],
  } as unknown as ProvidersCatalog
}

const CATALOG = makeCatalog({
  // Radio row names used below: 'High' must be offered by BOTH models.
  'z-ai/glm-5.2': { levels: ['low', 'medium', 'high'], switch: false },
  'openai/gpt-4o': { levels: ['none', 'low', 'high', 'max'], switch: false },
})

// Only `clientMessageId` is read by the seed effect's pending branch; the rest
// of the shape is present so the fixture stays assignable without inventing
// behaviour (point 6 keeps the pending rules unchanged — not exercised further).
const PENDING_FIRST_SEND = {
  clientMessageId: 'cmid-late-1',
  payload: { type: 'message', content: 'first message' },
  workspaceId: null,
  attemptGeneration: 0,
  sessionId: null,
  assistantPlaceholderId: 'placeholder-1',
  status: 'unconfirmed',
} as unknown as PendingFirstSend

function assistantMsg(id: string, model: string): ChatMessage {
  return { id, role: 'assistant', content: 'answered', timestamp: '2026-12-26T00:00:00Z', status: 'done', model }
}

// ── History rows: synthetic pages + the REAL load and frame paths ──────────────

interface PageRow { rank: number; model?: string }

/** A synthetic SessionHistoryPage (SPA-normalized: camelCase historyPosition)
 *  for the staged fetchSessionMessages seam. Rows without `model` are user
 *  rows; rows with `model` are assistant answers. */
function stagedPage(sid: string, rows: PageRow[], opts: { mode?: 'latest' | 'older' | 'newer'; earlier?: boolean; later?: boolean } = {}): SessionHistoryPage {
  const entries: Message[] = rows.map(({ rank, model }) =>
    entry(rank, model
      ? { role: 'assistant', model, content: `Saved answer ${rank}` }
      : {}),
  )
  const wire = page(entries, { sessionId: sid, earlier: opts.earlier, later: opts.later })
  const normalized = {
    ...wire,
    page_info: { ...wire.page_info, mode: opts.mode ?? 'latest' },
    entries: entries.map((e) => ({ ...e, historyPosition: e.history_position! })),
  }
  return normalized as unknown as SessionHistoryPage
}

/** Delivers a chat's history through the REAL attach-replay frame sequence
 *  (snapshot → session_state → replay carriers → done → catch_up_complete) —
 *  the same order the gateway sends when a chat is opened by link. Used for
 *  the reconnect/catch-up rows; loadLatestHistory covers the REST read path. */
function deliverHistorySnapshot(sid: string, rows: PageRow[], seq: number, bootId: string): void {
  const entries: Message[] = rows.map(({ rank, model }) =>
    entry(rank, model
      ? { role: 'assistant', model, content: `Saved answer ${rank}` }
      : {}),
  )
  const wire = page(entries, { sessionId: sid })
  const frames = [
    { ...snapshot(wire, 'unknown_position'), seq, boot_id: bootId },
    { type: 'session_state', session_id: sid, user_id: 'u1', pending_approvals: [], emitted_at: STAMP, history_state: { status: 'available' } },
    ...entries.map((source) => ({ ...replay(source, sid), ...(source.model ? { model: source.model } : {}) })),
    { type: 'done', session_id: sid },
    { type: 'catch_up_complete', session_id: sid, seq, boot_id: bootId, mode: 'snapshot' },
  ] as unknown as ServerFrame[]
  act(() => { frames.forEach((frame) => useChatStore.getState().handleFrame(frame)) })
}

/** A live (model-less — live rows never set .model) assistant token frame. */
function tokenFrame(sid: string, content: string): ServerFrame {
  return {
    type: 'token', session_id: sid, content, message_id: 'live-answer-1', turn_id: 'turn-live', agent_id: 'mia', seq: 1,
  } as unknown as ServerFrame
}

function historyLoaded(sid: string): boolean {
  return useChatStore.getState().sessionsById[sid]?.history.historyLoaded ?? false
}

/** A fake connection so the REAL sendMessage path runs (sent-before-history row). */
function fakeConnection(sent: ClientFrame[]): WsConnection {
  return {
    send: (frame: ClientFrame) => { sent.push(frame); return true },
    disconnect: () => {},
    connect: () => {},
    isConnected: true,
  } as unknown as WsConnection
}

/** The message frames the real send path put on the test socket (exact wire values). */
interface RecordedMessage {
  type?: string
  content?: string
  metadata?: { model_name?: string; provider?: string; reasoning_effort?: string }
}
function recordedMessages(sent: ClientFrame[]): RecordedMessage[] {
  return sent
    .filter((frame) => (frame as { type?: string }).type === 'message')
    .map((frame) => frame as unknown as RecordedMessage)
}

// ── ResizeObserver / scrollIntoView stubs (cmdk inside the popover) ────────────

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}

// Static import after mocks are in place.
import { ModelPicker } from './ModelPicker'
import { useSelectSession } from '@/components/chat/useSelectSession'

const mockNavigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => mockNavigate }
})

// ── Staging helpers — the arrival orders under test ───────────────────────────

const clients: QueryClient[] = []
function makeClient() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  clients.push(client)
  return client
}

/** The "answers are already there" order: the app fetches agents/providers and
 *  the catalogue at boot, before a chat is opened — the cache is warm when the
 *  picker mounts. Used by the normal-order control rows.
 *  TWO answers per kind: the warm-up fetch, and the mount-time refetch
 *  (default staleTime 0 refetches agents/providers on mount;
 *  providersCatalogQueryOptions sets refetchOnMount: 'always'). */
async function stageWarmCache(client: QueryClient) {
  gates.stageResolved('agents', DEFAULT_AGENTS)
  gates.stageResolved('agents', DEFAULT_AGENTS)
  gates.stageResolved('providers', PROVIDERS)
  gates.stageResolved('providers', PROVIDERS)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('config', {})
  await Promise.all([
    client.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents }),
    client.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
}

/** The recorded fault order: providers + catalogue are cached, only the agents
 *  answer is still on the wire (335 ms in the recorded run). Returns the held
 *  agents answer for the test to release. Providers/catalogue get their two
 *  answers (warm-up + mount refetch); the in-flight agents query is not
 *  refetched on mount (nothing cached yet), so one staged answer is exact. */
async function stageLateAgents(client: QueryClient) {
  gates.stageResolved('providers', PROVIDERS)
  gates.stageResolved('providers', PROVIDERS)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('config', {})
  const agents = gates.stage('agents')
  await Promise.all([
    client.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
  return agents
}

/** Cache warm with a connected provider that advertises no models: the picker
 *  opens in its empty-list state and offers "Enter manually". */
async function stageWarmEmptyModelList(client: QueryClient) {
  gates.stageResolved('agents', DEFAULT_AGENTS)
  gates.stageResolved('agents', DEFAULT_AGENTS)
  gates.stageResolved('providers', PROVIDERS_EMPTY)
  gates.stageResolved('providers', PROVIDERS_EMPTY)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('config', {})
  await Promise.all([
    client.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents }),
    client.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
}

/** The same empty model list while the agents answer is still on the wire. */
async function stageEmptyModelListLateAgents(client: QueryClient) {
  gates.stageResolved('providers', PROVIDERS_EMPTY)
  gates.stageResolved('providers', PROVIDERS_EMPTY)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('catalog', CATALOG)
  gates.stageResolved('config', {})
  const agents = gates.stage('agents')
  await Promise.all([
    client.fetchQuery({ queryKey: ['providers'], queryFn: fetchProviders }),
    client.fetchQuery({ queryKey: ['providers', 'catalog'], queryFn: fetchProvidersCatalog }),
  ])
  return agents
}

/** The worst case, nothing has arrived yet: returns the held
 *  answers so the test releases them in its own order. A later-mounted
 *  EffortControl refetches the catalogue on mount ('always'), so the catalogue
 *  gets a second staged answer for that moment. */
function stageEverythingLate() {
  return {
    agents: gates.stage('agents'),
    providers: gates.stage('providers'),
    catalog: gates.stage('catalog'),
    catalogOnChipMount: gates.stage('catalog'),
    config: gates.stage('config'),
  }
}

function renderPicker(client: QueryClient) {
  return render(
    <QueryClientProvider client={client}>
      <ModelPicker />
    </QueryClientProvider>,
  )
}

/** Opens or switches a chat the way the app does — the REAL setActiveSession
 *  (src/store/session.ts), not a raw activeSessionId setState. That matters:
 *  setActiveSession also runs syncForeground, which brings the NEW chat's
 *  bucket to the foreground (messages/projected fields) and releases the LEFT
 *  chat's history (releaseSessionHistory — rows wiped, historyNeedsSnapshot,
 *  viewGeneration bump). A raw setState would keep the old chat's transcript
 *  in front and test an order that never happens in the app. Entering
 *  '__pending' through it is the real mint path too (sendMessage's
 *  pending-session mint calls setActiveSession with '__pending'). */
function openChat(sessionId: string, agentId: string | null = 'mia'): void {
  act(() => { useSessionStore.getState().setActiveSession(sessionId, agentId) })
}

/** Settles straggler query notifications INSIDE act — a released deferred can
 *  cascade a second store update (React Query's notification scheduling) after
 *  the release act returns; without this flush it lands outside act and warns. */
async function settleWithinAct() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
}

/** Counts setNextModel calls through the REAL store action (a wrapper in the
 *  state, installed before mount so the component reads the counting one).
 *  Point 4: "no repeated writing". */
function countModelSeedWrites(): () => number {
  let writes = 0
  const original = useChatStore.getState().setNextModel
  useChatStore.setState({
    setNextModel: (model: string | null, provider?: string | null, source?: 'user') => {
      writes += 1
      original(model, provider, source)
    },
  })
  return () => writes
}

async function waitForChip(): Promise<HTMLElement> {
  return vi.waitFor(() => {
    const chip = screen.getByTestId('effort-chip')
    expect(chip).toBeInTheDocument()
    return chip
  })
}

async function waitForLoadedTrigger(): Promise<HTMLElement> {
  await vi.waitFor(() => {
    expect(screen.getByTestId('composer-model-selector').getAttribute('role')).toBe('combobox')
  })
  return screen.getByTestId('composer-model-selector')
}

/** Opens the free-text model field from the empty-catalogue state the way a
 *  person does: click "Enter manually", then find the "Model slug" box. */
async function openManualModelField(user: ReturnType<typeof userEvent.setup>): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Enter manually' }))
  return screen.getByRole('textbox', { name: 'Model slug' })
}

function expectRevertedToast(): void {
  expect(useUiStore.getState().toasts.some((t) => t.message === 'Reverted to agent default for next message')).toBe(true)
}

function expectNoRevertedToast(when: string): void {
  expect(
    useUiStore.getState().toasts.some((t) => t.message === 'Reverted to agent default for next message'),
    `no reverted notice appears ${when}`,
  ).toBe(false)
}

function expectClearedChoice(sessionId: string, placeholder: string): void {
  const field = screen.getByRole('textbox', { name: 'Model slug' })
  expect(field).toHaveValue('')
  expect(field).toHaveAttribute('placeholder', placeholder)
  expect(useChatStore.getState().nextModel).toBeNull()
  expect(useChatStore.getState().nextModelProvider).toBeNull()
  const stored = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
  expect(stored[sessionId]).toBeUndefined()
}

// ── Store reset ───────────────────────────────────────────────────────────────

beforeEach(() => {
  // Every test uses its OWN session id: model-choice.ts keeps a module-level
  // page-choice cache, so a reused id could inherit another test's pick.
  localStorage.clear()
  vi.clearAllMocks()
  gates.reset()
  act(() => {
    useSessionStore.setState({ activeAgentId: 'mia', activeSessionId: null })
    useChatStore.setState({
      nextModel: null, nextModelProvider: null, nextEffort: '', nextEffortByCommand: false,
      messages: [], pendingFirstSend: null,
    })
    useUiStore.setState({ modelSelectorOpen: false, toasts: [] })
  })
})

afterEach(() => {
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  for (const client of clients.splice(0)) client.clear()
})

// ── Effort control appears once agents land — RED on pre-change code ─────────

describe('ModelPicker — the agents answer arrives last', () => {
  it('the effort control appears with the agent\'s model and its provider once the list lands', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-late-open')
    renderPicker(client)

    // While the list is outstanding: nothing seeded, chip absent (no model).
    expect(useChatStore.getState().nextModel).toBeNull()
    expect(screen.queryByTestId('effort-chip')).not.toBeInTheDocument()

    // The agents answer lands — from here the state must equal the normal
    // order: the agent's model WITH its provider, effort Not set (S-41), and
    // with the model the effort chip.
    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()
    await waitForChip()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently z-ai/glm-5.2',
    )
  })

  // Guard: control case for the late arrival: the SAME assertions in the normal
  // order (cache warm at mount). Red would mean the harness or fixtures are
  // broken, not the code.
  it('the normal order (cache warm at mount) reaches the same state — control case', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-warm-open')
    renderPicker(client)

    await waitForChip()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently z-ai/glm-5.2',
    )
  })

  // Guard: point 2's transcript clause under the late order: the chat's last
  // model beats the agent default and seeds WITHOUT the agents answer,
  // provider-less (a transcript seed genuinely has none).
  it('with a transcript already read, the value stays the chat\'s last model with no provider row', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-late-transcript')
    // "Transcript already read" through what the app really does — the history
    // read path — not a planted top-level messages array (only the bucket
    // projection writes the foreground transcript).
    gates.stageResolved('history', stagedPage('sess-late-transcript', [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-late-transcript') })
    await settleWithinAct()
    renderPicker(client)

    await waitForChip()
    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()
    // The list landing must not flip the transcript seed to the agent default.
    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    })
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })
})

// ── Picks made before the list arrives stay — GUARD on the pre-change code ────
//
// Guard: the early `seedKey === lastSeedKey.current` return preserves these
// rows by accident. They also pin the repair: a simple repair (write
// lastSeedKey only once the seed can land) would fail BOTH — the release run
// then re-enters, treats the empty key as "a different chat", forces the
// source back to auto and overwrites the pick (and the effort with it). The
// real repair's own conditions — fill only while the source is still auto, no
// model is set and it is the same chat — are exactly what these rows pin.
describe('ModelPicker — a choice made before the agents answer lands', () => {
  it('a model picked from the picker keeps its pair, its stored choice and its "currently" label', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-late-pick')
    renderPicker(client)
    await waitForLoadedTrigger()

    // Real user pick through the real dropdown while the list is outstanding.
    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText('openai/gpt-4o')))
    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
      expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    })

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently openai/gpt-4o',
    )
    // The recorded choice is still the person's pick — no silent rewrite.
    const stored = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
    expect(stored['sess-late-pick']).toEqual({ model: 'openai/gpt-4o', provider: 'openrouter' })
  })

  it('a model and effort picked first keep BOTH, in the page and in storage', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-late-pick-effort')
    renderPicker(client)
    await waitForLoadedTrigger()

    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText('openai/gpt-4o')))
    await vi.waitFor(() => expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o'))

    // The chip is up (model + catalogue in) — the person sets effort High.
    await user.click(await waitForChip())
    await user.click(screen.getByRole('radio', { name: 'High' }))
    await vi.waitFor(() => expect(useChatStore.getState().nextEffort).toBe('high'))

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('high')
    expect(screen.getByTestId('effort-chip')).toHaveTextContent('High')
    const stored = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
    expect(stored['sess-late-pick-effort']).toEqual({
      model: 'openai/gpt-4o', provider: 'openrouter', effort: 'high',
    })
  })
})

// ── A stored choice is restored at once and stays — GUARD on the pre-change code ──

describe('ModelPicker — a chat with a stored choice, answers late', () => {
  it('restores the stored pair and effort at once and keeps them over the late agent default', async () => {
    // Planted directly in the documented storage shape (model-choice.ts
    // isChoice) — reading the REAL store, not its writer.
    localStorage.setItem('omnipus.sessionModelChoice.v1', JSON.stringify({
      'sess-stored-choice': { model: 'openai/gpt-4o', provider: 'openrouter', effort: 'high' },
    }))
    const client = makeClient()
    const held = stageEverythingLate()
    openChat('sess-stored-choice')
    renderPicker(client)

    // At once — before ANY answer arrives ("runs once and at once, as today").
    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    })
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('high')

    await act(async () => {
      held.providers.resolve(PROVIDERS)
      held.agents.resolve(DEFAULT_AGENTS)
      held.catalog.resolve(CATALOG)
    })
    await settleWithinAct()

    // The stored choice outranks the agent default — never re-seeded to mia's.
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('high')
    expect(await waitForChip()).toHaveTextContent('High')
  })
})

// ── Another chat opened before the list arrives — RED on the pre-change code ────

describe('ModelPicker — navigation while the agents answer is outstanding', () => {
  it('a chat switched to before the list arrives gets THAT chat\'s agent default', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-nav-from')
    renderPicker(client)
    await waitForLoadedTrigger()

    // The person moves to rex's chat BEFORE the list lands.
    openChat('sess-nav-to', 'rex')

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    await waitForChip()
    // rex's default with rex's provider — not mia's model (the RIGHT agent).
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently openai/gpt-4o',
    )
  })
})

// ── Point 4: nothing to set, nothing written twice — GUARD on the pre-change code ──

describe('ModelPicker — an agent the seed cannot resolve', () => {
  // Guard: passes on the pre-change code and must stay green.
  it('an agent without a model sets nothing and the seed writes stop after the list arrives', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-no-model', 'jim')
    const writes = countModelSeedWrites()
    renderPicker(client)
    const atMount = writes()

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    // jim has no model and the chat has no transcript: nothing is set.
    expect(useChatStore.getState().nextModel).toBeNull()
    expect(screen.queryByTestId('effort-chip')).not.toBeInTheDocument()
    expect(screen.getByTestId('composer-model-selector').textContent).toMatch(/select a model/i)

    // And the arrival does not start a write loop.
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 25)) })
    expect(writes()).toBe(atMount)
  })

  // Guard: passes on the pre-change code and must stay green.
  it('an agent no longer in the list sets nothing and the seed writes stop', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-gone-agent', 'ghost')
    const writes = countModelSeedWrites()
    renderPicker(client)
    const atMount = writes()

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    expect(useChatStore.getState().nextModel).toBeNull()
    expect(screen.queryByTestId('effort-chip')).not.toBeInTheDocument()

    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 25)) })
    expect(writes()).toBe(atMount)
  })
})

// ── Point 5: once set, later data does not change it — RED on pre-change code ──
//
// RED on the pre-change code (first-load half). This case and the history-loads
// case below set up near-identical message arrays with opposite expectations —
// the chat can tell them apart ONLY by history.historyLoaded (set by
// history-merge.ts). Here the history is loaded FIRST (historyLoaded true),
// and the later message is LIVE traffic; the seeded value stays whatever the
// load produced (guard halves: the later steps must stay green).
describe('ModelPicker — the value is set once per chat', () => {
  it('a live message after the history is loaded, and a reloaded agent list, leave the seeded value alone', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-frozen')
    renderPicker(client)
    await waitForChip()

    // First history load through the real read path (historyLoaded false -> true).
    gates.stageResolved('history', stagedPage('sess-frozen', [{ rank: 3, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-frozen') })
    await settleWithinAct()
    expect(historyLoaded('sess-frozen'), 'instrument: the history really loaded').toBe(true)
    // Exact values: the first load must show the chat's last model, provider
    // unset. RED on the pre-change code — the seed-key guard keeps the agent
    // default in place ('z-ai/glm-5.2' with provider 'openrouter').
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // A live message arrives — model-less by design (the 'token' case never
    // sets .model; only replay/history rows carry one).
    act(() => { useChatStore.getState().handleFrame(tokenFrame('sess-frozen', 'live answer ')) })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // A message with ANOTHER model joins the chat while historyLoaded is true —
    // the transcript's last model changes and the value must still not follow
    // it: the freeze holds for any later message, not just model-less frames.
    act(() => {
      useChatStore.setState({
        messages: [...useChatStore.getState().messages, assistantMsg('m-other', 'x-ai/another-model')],
      })
    })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // The agents list reloads — mia's default itself has changed.
    const reloaded = gates.stage('agents')
    await act(async () => {
      const refetch = client.refetchQueries({ queryKey: ['agents'] })
      reloaded.resolve(RELOADED_AGENTS)
      await refetch
    })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })
})

// ── Point 6 — the "__pending" and first-message rules stay ────────────────────

describe('ModelPicker — the __pending first-send rules under late answers', () => {
  // Guard: passes on the pre-change code and must stay green.
  it('the __pending bucket itself writes nothing while the chat is unconfirmed', async () => {
    const client = makeClient()
    await stageLateAgents(client)
    openChat('sess-pending-entry')
    const writes = countModelSeedWrites()
    renderPicker(client)
    const atMount = writes()

    // The __pending bucket through the real mint path — sendMessage's pending
    // session calls setActiveSession('__pending') (src/store/session.ts) —
    // only the unconfirmed record is planted, a real one needs a live ack.
    act(() => { useChatStore.setState({ pendingFirstSend: PENDING_FIRST_SEND }) })
    openChat('__pending')
    expect(writes()).toBe(atMount)

    // Staying in the bucket writes nothing either.
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 25)) })
    expect(writes()).toBe(atMount)
  })

  // RED on the pre-change code.
  it('a materialized first-send chat fills the agent default when the list arrives late', async () => {
    const client = makeClient()
    const lateAgents = await stageLateAgents(client)
    openChat('sess-pending-seed')
    renderPicker(client)
    // Same real mint path as above; the materialization then moves the chat to
    // its real session id through the same real action (the ack's path).
    act(() => { useChatStore.setState({ pendingFirstSend: PENDING_FIRST_SEND }) })
    openChat('__pending')
    openChat('sess-materialized')

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()

    await waitForChip()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
  })
})

// ── The chat's history arrives after the seed — RED on the pre-change code ────
//
// Messages arriving late must not leave the agent default showing instead of
// the last model used in the chat. The load runs through the REAL read path
// (historyLoaded false -> true, history-merge.ts), which is exactly what
// distinguishes this case from the live-message freeze case above. RED on the
// pre-change code: the value stays the default because the seed effect's
// seed-key guard returns before looking at the transcript.
describe('ModelPicker — the chat history arrives after the seed', () => {
  it('the history load replaces the agent default with the chat\'s last model', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-history-late')
    renderPicker(client)

    // No stored choice, no history: the agent default is the interim seed.
    await waitForChip()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')

    // The chat's own history lands — real read path, first load, last model.
    gates.stageResolved('history', stagedPage('sess-history-late', [
      { rank: 1 }, { rank: 2, model: 'openai/gpt-4o' },
    ]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-history-late') })
    await settleWithinAct()
    expect(historyLoaded('sess-history-late'), 'instrument: the history really loaded').toBe(true)

    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    })
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently openai/gpt-4o',
    )
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })
})

// ── Back to the agent default while the history is loading ────────────────────
//
// The person may go back to the agent default by picking the row marked
// Default, or by clearing the model field. Clearing must leave the field
// empty, with the agent's default only as its placeholder, so the person can
// type another name straight away; the message "Reverted to agent default for
// next message" confirms the reset. When the chat's history later lands with
// a different last model, the default choice must stay. The same holds when
// the field is cleared before the agents list has arrived: the list lands,
// then the history lands, and the field stays empty with the agent's default
// as its placeholder.
describe('ModelPicker — back to the agent default while the history is loading', () => {
  it('clearing the typed field keeps it empty with the agent default as placeholder after the history lands', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmEmptyModelList(client)
    openChat('sess-empty-back')
    renderPicker(client)
    await settleWithinAct()

    const field = await openManualModelField(user)
    await user.clear(field)
    await user.type(field, 'typing/initial')
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('typing/initial')
    await user.clear(field)
    await settleWithinAct()

    expectRevertedToast()
    expectClearedChoice('sess-empty-back', 'z-ai/glm-5.2')

    gates.stageResolved('history', stagedPage('sess-empty-back', [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-empty-back') })
    await settleWithinAct()
    expect(historyLoaded('sess-empty-back'), 'instrument: the history really loaded').toBe(true)

    expectClearedChoice('sess-empty-back', 'z-ai/glm-5.2')
    expectRevertedToast()
  })

  it('picking the Default row keeps that model after the chat\'s last model loads', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-default-row')
    renderPicker(client)
    await settleWithinAct()

    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    const dialog = await vi.waitFor(() => screen.getByRole('dialog', { name: 'Select model' }))
    fireEvent.click(within(dialog).getAllByText('z-ai/glm-5.2').at(-1)!)
    await vi.waitFor(() => expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2'))
    await settleWithinAct()
    const stored = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, { model?: string }>
    expect(stored['sess-default-row']?.model, 'instrument: the Default row was stored as a choice').toBe('z-ai/glm-5.2')

    gates.stageResolved('history', stagedPage('sess-default-row', [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-default-row') })
    await settleWithinAct()
    expect(historyLoaded('sess-default-row'), 'instrument: the history really loaded').toBe(true)

    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe('Model selector, currently z-ai/glm-5.2')
  })

  it('clearing the field while the agents list is still missing keeps it empty with the agent default as placeholder after the list and history land', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    const lateAgents = await stageEmptyModelListLateAgents(client)
    openChat('sess-empty-before-agents')
    renderPicker(client)

    const field = await openManualModelField(user)
    await user.type(field, 'typing/before-list')
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('typing/before-list')
    await user.clear(field)
    await settleWithinAct()
    expectRevertedToast()
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveValue('')
    expect(useChatStore.getState().nextModel).toBeNull()
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    const storedAtClear = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
    expect(storedAtClear['sess-empty-before-agents']).toBeUndefined()

    await act(async () => { lateAgents.resolve(DEFAULT_AGENTS) })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBeNull()
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveValue('')
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveAttribute('placeholder', 'z-ai/glm-5.2')

    gates.stageResolved('history', stagedPage('sess-empty-before-agents', [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-empty-before-agents') })
    await settleWithinAct()
    expect(historyLoaded('sess-empty-before-agents'), 'instrument: the history really loaded').toBe(true)

    expect(useChatStore.getState().nextModel).toBeNull()
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveValue('')
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveAttribute('placeholder', 'z-ai/glm-5.2')
    const storedAfterHistory = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
    expect(storedAfterHistory['sess-empty-before-agents']).toBeUndefined()
  })

  it('after clearing, a new name typed letter by letter stays when the history arrives', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmEmptyModelList(client)
    openChat('sess-clear-then-type')
    renderPicker(client)
    await settleWithinAct()

    const field = await openManualModelField(user)
    await user.clear(field)
    await user.type(field, 'typing/first')
    await settleWithinAct()
    await user.clear(field)
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBeNull()

    const typed = 'openai/typed-by-hand'
    for (let i = 0; i < typed.length; i += 1) {
      await user.type(field, typed[i])
      await settleWithinAct()
      expect(field).toHaveValue(typed.slice(0, i + 1))
      expect(useChatStore.getState().nextModel).toBe(typed.slice(0, i + 1))
    }
    const storedAfterTyping = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, { model?: string }>
    expect(storedAfterTyping['sess-clear-then-type']?.model).toBe(typed)

    gates.stageResolved('history', stagedPage('sess-clear-then-type', [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-clear-then-type') })
    await settleWithinAct()
    expect(historyLoaded('sess-clear-then-type'), 'instrument: the history really loaded').toBe(true)

    expect(useChatStore.getState().nextModel).toBe(typed)
    expect(field).toHaveValue(typed)
    const storedAfterHistory = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, { model?: string }>
    expect(storedAfterHistory['sess-clear-then-type']?.model).toBe(typed)
  })
})

// ── Emptying the model field ──────────────────────────────────────────────────
//
// Sources of the expected values (not the implementation):
//   - docs/using-omnipus-ui.md, "Choosing a model and its effort": the chat's
//     effort choice is kept per chat together with the chat's model choice and
//     starts again at Not set; docs/providers-and-models.md, "The model a chat
//     keeps": returning to the agent's default is how a chat stops using a
//     picked model.
//   - The screen requirements for the model/effort picker: emptying the field
//     clears the chosen model and effort, shows the notice "Reverted to agent
//     default for next message", and makes the next message carry no model
//     choice. The notice must not appear without a clear: opening a chat where
//     nothing was picked, or emptying an already-empty field, shows no notice.
describe('ModelPicker — emptying the model field', () => {
  it('drops the chosen effort and the model, so the next message carries neither', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmEmptyModelList(client)
    openChat('sess-empty-drops-effort')
    renderPicker(client)
    await settleWithinAct()

    // Choose a model by its full name (the list is empty, so the manual text
    // field is the way in) and choose effort High.
    const field = await openManualModelField(user)
    await user.clear(field)
    await user.type(field, 'openai/gpt-4o')
    await settleWithinAct()
    expect(useChatStore.getState().nextModel, 'instrument: the typed model is set').toBe('openai/gpt-4o')
    const chip = await waitForChip()
    await user.click(chip)
    await user.click(screen.getByRole('radio', { name: 'High' }))
    await vi.waitFor(() => expect(useChatStore.getState().nextEffort).toBe('high'))
    expect(useChatStore.getState().nextEffortByCommand).toBe(false)
    expect(screen.getByTestId('effort-chip').textContent).toBe('High')

    // Empty the field.
    await user.clear(field)
    await settleWithinAct()
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveValue('')
    expect(useChatStore.getState().nextModel, 'the model is cleared').toBeNull()
    expect(useChatStore.getState().nextModelProvider, 'the model provider is cleared').toBeNull()
    expect(useChatStore.getState().nextEffort, 'the chosen effort is cleared with the model').toBe('')
    expect(useChatStore.getState().nextEffortByCommand, 'no command-set effort is left behind').toBe(false)
    expect(screen.queryByTestId('effort-chip')).not.toBeInTheDocument()

    // Send: the request carries no model and no effort.
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('message after emptying the field', modelChoiceNow()) })
    const messages = recordedMessages(sent)
    expect(messages, 'instrument: the message really went out').toHaveLength(1)
    expect(messages[0].content).toBe('message after emptying the field')
    expect(messages[0].metadata?.model_name, 'the next message names no model').toBeUndefined()
    expect(messages[0].metadata?.provider, 'the next message names no provider').toBeUndefined()
    expect(messages[0].metadata?.reasoning_effort, 'the next message carries no effort').toBeUndefined()
  })

  it('shows the reverted notice and names no model on the next request after a send and emptying the field', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmEmptyModelList(client)
    openChat('sess-empty-after-send')
    renderPicker(client)
    await settleWithinAct()

    // Pick another model than the agent's default and send with it.
    const field = await openManualModelField(user)
    await user.clear(field)
    await user.type(field, 'openai/gpt-4o')
    await settleWithinAct()
    expect(useChatStore.getState().nextModel, 'instrument: another model is chosen').toBe('openai/gpt-4o')
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('first message with another model', modelChoiceNow()) })
    const firstMessages = recordedMessages(sent)
    expect(firstMessages, 'instrument: the first message really went out').toHaveLength(1)
    expect(firstMessages[0].metadata?.model_name, 'instrument: the first request names the chosen model').toBe('openai/gpt-4o')

    // Clear earlier toasts so the check below proves this empty step adds the notice.
    act(() => { useUiStore.setState({ toasts: [] }) })

    await user.clear(field)
    await settleWithinAct()
    expectRevertedToast()
    expect(useChatStore.getState().nextModel, 'the model is cleared').toBeNull()
    expect(screen.getByRole('textbox', { name: 'Model slug' })).toHaveValue('')

    // The next request names no model.
    const nextSent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(nextSent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('next message after the notice', modelChoiceNow()) })
    const nextMessages = recordedMessages(nextSent)
    expect(nextMessages, 'instrument: the next message really went out').toHaveLength(1)
    expect(nextMessages[0].content).toBe('next message after the notice')
    expect(nextMessages[0].metadata?.model_name, 'the next request names no model').toBeUndefined()
    expect(nextMessages[0].metadata?.reasoning_effort, 'the next request carries no effort').toBeUndefined()
  })

  it('shows no reverted notice when a chat opens with nothing picked or when an already-empty field is emptied', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmEmptyModelList(client)

    // Open a chat where nothing was picked: the agent default is seeded, but
    // no reverted notice appears.
    openChat('sess-no-reverted-open')
    renderPicker(client)
    await settleWithinAct()
    expect(useChatStore.getState().nextModel, 'instrument: the chat opened on the agent default').toBe('z-ai/glm-5.2')
    expectNoRevertedToast('when a chat with nothing picked opens')

    // Open a chat whose agent has no model so the manual field starts empty.
    openChat('sess-no-reverted-empty', 'jim')
    await settleWithinAct()
    expect(useChatStore.getState().nextModel, 'instrument: this chat has no model').toBeNull()
    expectNoRevertedToast('when a chat with no model opens')

    const field = await openManualModelField(user)
    expect(field, 'instrument: the field is already empty').toHaveValue('')
    expectNoRevertedToast('when the already-empty field is shown')

    // Emptying a field that is already empty changes nothing and shows no notice.
    await user.clear(field)
    await settleWithinAct()
    expect(field, 'the field is still empty').toHaveValue('')
    expect(useChatStore.getState().nextModel, 'still no model').toBeNull()
    expectNoRevertedToast('when an already-empty field is emptied')
  })
})

// ── The history-load rule set ─────────────────────────────────────────────────
//
// Precedence everywhere: own pick, stored choice, last model used in the chat,
// default of the agent. "Once" applies per chat — only the FIRST successful
// history load may re-seed a default-seeded chat; pages, catch-ups, live
// traffic and picks never do.
describe('ModelPicker — the history-load rule set', () => {
  // Guard: passes on the pre-change code and must stay green.
  it('(a) a history that loads empty keeps the agent default', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-empty-history')
    renderPicker(client)
    await waitForChip()

    gates.stageResolved('history', stagedPage('sess-empty-history', []))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-empty-history') })
    await settleWithinAct()
    expect(historyLoaded('sess-empty-history'), 'instrument: the empty history really loaded').toBe(true)

    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })

  // Guard: passes on the pre-change code and must stay green.
  it('(b) an unavailable history followed by a live message keeps the agent default', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-unavailable')
    renderPicker(client)
    await waitForChip()

    // The server reports its history unavailable (real frame).
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'session_state', session_id: 'sess-unavailable', user_id: 'u1', pending_approvals: [],
        emitted_at: STAMP, history_state: { status: 'unavailable', reason: 'storage_error', message: 'history down' },
      } as unknown as ServerFrame)
    })
    expect(useChatStore.getState().sessionsById['sess-unavailable']?.history.serverState?.status).toBe('unavailable')
    expect(historyLoaded('sess-unavailable')).toBe(false)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()

    // Live traffic in that state changes nothing.
    act(() => { useChatStore.getState().handleFrame(tokenFrame('sess-unavailable', 'live answer ')) })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
  })

  // RED on the pre-change code (the first load must bring 'openai/gpt-4o').
  it('(c) a catch-up snapshot after a reconnect does not re-seed again', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-catchup')
    renderPicker(client)
    await waitForChip()

    // First load through the real read path.
    gates.stageResolved('history', stagedPage('sess-catchup', [{ rank: 4, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-catchup') })
    await settleWithinAct()
    // Exact values: the first load shows the chat's last model, provider unset.
    // RED on the pre-change code — the guard keeps the agent default ('z-ai/glm-5.2').
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // Reconnect catch-up: a SECOND snapshot (new boot) whose transcript ends on
    // a DIFFERENT model — historyLoaded goes false mid-stage, true again here.
    deliverHistorySnapshot('sess-catchup', [{ rank: 8, model: 'z-ai/glm-5.2' }], 200, 'boot-second')
    await settleWithinAct()
    expect(historyLoaded('sess-catchup'), 'instrument: the catch-up history really loaded').toBe(true)
    // "Once" holds: the catch-up never re-seeds, not even onto its own last model.
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()
  })

  // Guard: passes on the pre-change code and must stay green.
  it('(d) a model picked before the history lands keeps the pick through the first load', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-pick-before-history')
    renderPicker(client)
    await waitForLoadedTrigger()

    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText('openai/gpt-4o')))
    await vi.waitFor(() => expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o'))

    // The history lands afterwards and ends on a DIFFERENT model.
    gates.stageResolved('history', stagedPage('sess-pick-before-history', [{ rank: 6, model: 'z-ai/glm-5.2' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-pick-before-history') })
    await settleWithinAct()
    expect(historyLoaded('sess-pick-before-history'), 'instrument: the history really loaded').toBe(true)

    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })

  // Guard: passes on the pre-change code and must stay green.
  it('(e) a live message while the history is still outstanding does not change the value', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-live-early')
    renderPicker(client)
    await waitForChip()
    expect(historyLoaded('sess-live-early')).toBe(false)
    // Exact values: before the first load the chat sits on the agent default.
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')

    act(() => { useChatStore.getState().handleFrame(tokenFrame('sess-live-early', 'live answer ')) })
    await settleWithinAct()
    // The live frame changes nothing while the history is still outstanding.
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(historyLoaded('sess-live-early')).toBe(false)
  })

  // Guard: passes on the pre-change code and must stay green.
  it('a message sent before the history is in counts as a choice — the load does not re-seed', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-sent-first')
    renderPicker(client)
    await waitForChip()
    const sentModel = useChatStore.getState().nextModel
    expect(sentModel).toBe('z-ai/glm-5.2')

    // The person sends while the history is still outstanding (real send path).
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('first message before history', { model_name: sentModel! }) })
    expect(sent.some((frame) => (frame as { type?: string }).type === 'message'), 'instrument: the send really went out').toBe(true)

    // The history then lands, ending on a DIFFERENT model.
    gates.stageResolved('history', stagedPage('sess-sent-first', [{ rank: 7, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-sent-first') })
    await settleWithinAct()
    expect(historyLoaded('sess-sent-first'), 'instrument: the history really loaded').toBe(true)

    // The send counts as a choice: the loaded history must not change the chat.
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
  })

  // RED on the pre-change code (the provider is not cleared on the first load).
  it('returning to a loaded chat re-derives its last model — the transcript, not the default, comes back', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-back-a')
    renderPicker(client)
    await waitForChip()

    // Both chats' histories are loaded BEFORE any navigation. A's transcript
    // ends on the default slug deliberately: the MODEL alone cannot tell a
    // transcript seed from a default seed, the PROVIDER can (transcript seeds
    // have none) — that is this row's oracle on the way back.
    gates.stageResolved('history', stagedPage('sess-back-a', [{ rank: 11, model: 'z-ai/glm-5.2' }]))
    gates.stageResolved('history', stagedPage('sess-back-b', [{ rank: 12, model: 'openai/gpt-4o' }]))
    await act(async () => {
      await useChatStore.getState().loadLatestHistory('sess-back-a')
      await useChatStore.getState().loadLatestHistory('sess-back-b')
    })
    await settleWithinAct()
    expect(historyLoaded('sess-back-a')).toBe(true)
    expect(historyLoaded('sess-back-b')).toBe(true)

    // On A: A's last model, provider-less (transcript-derived).
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    // Navigate to B: B's last model, at once (synchronous — no waiting).
    openChat('sess-back-b')
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // Back to A. The real action RELEASED A's history on leaving (the app
    // always does), so the transcript is gone until the return's own read
    // lands — the same read a real re-entry drives. A's last model must come
    // back from that read, provider-less — NOT the agent default (whose
    // provider would betray it), and never a value frozen from before.
    openChat('sess-back-a')
    gates.stageResolved('history', stagedPage('sess-back-a', [{ rank: 15, model: 'z-ai/glm-5.2' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-back-a') })
    await settleWithinAct()
    expect(historyLoaded('sess-back-a'), 'instrument: the return really re-read the history').toBe(true)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    // Provider null is the oracle: the default seed would carry 'openrouter'.
    expect(useChatStore.getState().nextModelProvider).toBeNull()
  })

  // RED on the pre-change code (the retry's last model never applies).
  it('a failed history leaves the default usable; the successful retry brings the last model', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-retry')
    renderPicker(client)
    await waitForChip()

    // The first read fails (non-TypeError: an action-owned failure with Retry).
    const failing = gates.stage('history')
    await act(async () => {
      const reading = useChatStore.getState().loadLatestHistory('sess-retry')
      failing.reject(new Error('history read failed (fixture)'))
      await reading
    })
    await settleWithinAct()
    expect(useChatStore.getState().sessionsById['sess-retry']?.history.requests.latest.status).toBe('error')
    expect(historyLoaded('sess-retry')).toBe(false)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    // The default stays and can be used: the chip is present and enabled.
    const chip = screen.getByTestId('effort-chip')
    expect(chip).toBeEnabled()
    expect(chip).not.toHaveAttribute('aria-disabled', 'true')

    // The retry succeeds — the first SUCCESSFUL load counts as the first load.
    gates.stageResolved('history', stagedPage('sess-retry', [{ rank: 13, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().retryHistory('sess-retry', 'latest') })
    await settleWithinAct()
    expect(historyLoaded('sess-retry'), 'instrument: the retry really loaded').toBe(true)

    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    })
  })

  // RED on the pre-change code (the first load's last model never applies).
  it('"once" is per chat, not per page — pages never re-seed; a return re-derives the last model', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-pages')
    renderPicker(client)
    await waitForChip()

    // First load, with an older and a newer page still available.
    gates.stageResolved('history', stagedPage('sess-pages', [{ rank: 5, model: 'openai/gpt-4o' }], { earlier: true, later: true }))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-pages') })
    await settleWithinAct()
    // Exact values: the first load shows the chat's last model, provider unset.
    // RED on the pre-change code — the guard keeps the agent default ('z-ai/glm-5.2').
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // An OLDER page (its rows are earlier — the transcript's last model is unchanged).
    gates.stageResolved('history', stagedPage('sess-pages', [{ rank: 2, model: 'z-ai/glm-5.2' }], { mode: 'older' }))
    await act(async () => { await useChatStore.getState().loadOlderHistory('sess-pages') })
    await settleWithinAct()
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // A NEWER page whose row ends on a DIFFERENT model: the transcript's last
    // model changes, the seeded value must not follow it.
    gates.stageResolved('history', stagedPage('sess-pages', [{ rank: 9, model: 'x-ai/newer-model' }], { mode: 'newer' }))
    await act(async () => { await useChatStore.getState().loadNewerHistory('sess-pages') })
    await settleWithinAct()
    const newest = useChatStore.getState().messages.at(-1) as { model?: string } | undefined
    expect(newest?.model, 'instrument: the newer page really landed').toBe('x-ai/newer-model')
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()

    // Leaving and coming back: the real action released this chat's history on
    // leaving, so the return drives its own re-read (what a real re-entry
    // does). The re-derived value follows the transcript's last model — the
    // newer page's 'x-ai/newer-model' — never the agent default, never a
    // value frozen from before the leave. (A released chat's read is a FIRST
    // load again: the once-rule must not swallow it.)
    openChat('sess-pages-other')
    openChat('sess-pages')
    gates.stageResolved('history', stagedPage('sess-pages', [{ rank: 9, model: 'x-ai/newer-model' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-pages') })
    await settleWithinAct()
    expect(historyLoaded('sess-pages'), 'instrument: the return really re-read the history').toBe(true)
    expect(useChatStore.getState().nextModel).toBe('x-ai/newer-model')
    expect(useChatStore.getState().nextModelProvider).toBeNull()
  })

  // Guard: passes on the pre-change code and must stay green.
  it('a picked model and effort survive leaving and returning, over a different history last model', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-return-pick')
    renderPicker(client)
    await waitForLoadedTrigger()

    // The person picks model AND effort through the picker.
    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText('openai/gpt-4o')))
    await vi.waitFor(() => expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o'))
    await user.click(await waitForChip())
    await user.click(screen.getByRole('radio', { name: 'High' }))
    await vi.waitFor(() => expect(useChatStore.getState().nextEffort).toBe('high'))

    // The chat's own history lands before the leave, ending on a DIFFERENT
    // model than the pick — a load must not touch an explicit pick.
    gates.stageResolved('history', stagedPage('sess-return-pick', [{ rank: 14, model: 'z-ai/glm-5.2' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-return-pick') })
    await settleWithinAct()
    expect(historyLoaded('sess-return-pick'), 'instrument: the history really loaded').toBe(true)
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextEffort).toBe('high')

    // Leave for another chat and come back. The real action released this
    // chat's history on leaving; the return drives its own re-read (what a
    // real re-entry does), and that read's transcript ends on 'z-ai/glm-5.2'
    // — a DIFFERENT model than the pick. The pick is still there afterwards:
    // model, provider and effort. Precedence: an own pick outranks the
    // transcript's last model.
    openChat('sess-return-pick-other')
    openChat('sess-return-pick')
    // The pick is back AT ONCE — restored from the stored choice, before the
    // re-read lands (a model the person picked is there from the start and
    // never changes).
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('high')
    gates.stageResolved('history', stagedPage('sess-return-pick', [{ rank: 14, model: 'z-ai/glm-5.2' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-return-pick') })
    await settleWithinAct()
    expect(historyLoaded('sess-return-pick'), 'instrument: the return really re-read the history').toBe(true)
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('high')
    expect(screen.getByTestId('effort-chip')).toHaveTextContent('High')
  })
})

// ── Model and effort fields across history loads and chat changes ────────────
//
// Behaviour under test (source: docs/providers-and-models.md, "The model a chat
// keeps"): a model or effort chosen while the chat's messages are loading is
// kept after the history arrives.
//   A model chosen via `/model` before the chat's history loads stays X after a
//     history with another model arrives — in the field and on the next message
//     sent. "A model or effort you choose, or a model you send a message with,
//     while those messages are loading is kept instead."
//   `/effort high` or the effort field used alone before the history loads
//     keeps High after the history arrives, if the model allows it.
//   A message sent with model X, then only the agent changes in the same chat —
//     X stays.
//
// Action paths: `/model` in the web composer is a client command that opens
// the composer selector (setModelSelectorOpen(true)); the person then picks X.
// The literal string `/model X` is not a web client setter (the selector only
// opens on bare `/model`). Every oracle below is an exact model slug, exact
// aria-label/text, or exact wire field value.

describe('ModelPicker: the model and effort fields', () => {
  // Guard: passes on today's product and must stay green.
  it('the model chosen via /model before the history loads stays X in the field and on the next message', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    const sid = 'sess-row1-model-before-history'
    openChat(sid)
    renderPicker(client)
    await waitForLoadedTrigger()
    expect(historyLoaded(sid), 'instrument: the history has not loaded yet').toBe(false)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')

    // `/model` opens the composer selector; the person picks X = openai/gpt-4o.
    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText('openai/gpt-4o')))
    await vi.waitFor(() => expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o'))
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')

    // The chat's own history arrives afterwards and ends on a DIFFERENT model.
    gates.stageResolved('history', stagedPage(sid, [{ rank: 1, model: 'anthropic/claude-sonnet-4-5' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
    await settleWithinAct()
    expect(historyLoaded(sid), 'instrument: the history really loaded').toBe(true)

    // In the field: exact aria-label and exact model text.
    const trigger = screen.getByTestId('composer-model-selector')
    expect(trigger.getAttribute('aria-label')).toBe('Model selector, currently openai/gpt-4o')
    expect(trigger.textContent).toBe('openai/gpt-4o')

    // On the next message sent: exact wire metadata.
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('row 1 next message', modelChoiceNow()) })
    const messages = recordedMessages(sent)
    expect(messages).toHaveLength(1)
    expect(messages[0].content).toBe('row 1 next message')
    expect(messages[0].metadata?.model_name).toBe('openai/gpt-4o')
  })

  // Effort chip alone: High chosen before the history loads stays High.
  it('High chosen with the effort chip before the history loads stays High after another model\'s history arrives', async () => {
    const user = userEvent.setup()
    const client = makeClient()
    await stageWarmCache(client)
    const sid = 'sess-row2-effort-chip-before-history'
    openChat(sid)
    renderPicker(client)
    await waitForChip()
    expect(historyLoaded(sid), 'instrument: the history has not loaded yet').toBe(false)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextEffort).toBe('')

    await user.click(await waitForChip())
    await user.click(screen.getByRole('radio', { name: 'High' }))
    await vi.waitFor(() => expect(useChatStore.getState().nextEffort).toBe('high'))
    expect(useChatStore.getState().nextEffortByCommand).toBe(false)
    const before = screen.getByTestId('effort-chip')
    expect(before.getAttribute('aria-label')).toBe('Effort: High')
    expect(before.textContent).toBe('High')

    // History arrives afterwards with a DIFFERENT model that also offers High.
    gates.stageResolved('history', stagedPage(sid, [{ rank: 1, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
    await settleWithinAct()
    expect(historyLoaded(sid), 'instrument: the history really loaded').toBe(true)

    expect(useChatStore.getState().nextEffort).toBe('high')
    expect(useChatStore.getState().nextEffortByCommand).toBe(false)
    const after = screen.getByTestId('effort-chip')
    expect(after.getAttribute('aria-label')).toBe('Effort: High')
    expect(after.textContent).toBe('High')

    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('row 2 chip next message', modelChoiceNow()) })
    const messages = recordedMessages(sent)
    expect(messages).toHaveLength(1)
    expect(messages[0].content).toBe('row 2 chip next message')
    expect(messages[0].metadata?.reasoning_effort).toBe('high')
  })

  // /effort command: `/effort high` before the history loads stays High.
  it('/effort high before the history loads stays High after another model\'s history arrives', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    const sid = 'sess-row2-effort-command-before-history'
    openChat(sid)
    renderPicker(client)
    await waitForChip()
    expect(historyLoaded(sid), 'instrument: the history has not loaded yet').toBe(false)
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextEffort).toBe('')

    // The global query cache the web `/effort` command reads (catalog only;
    // the agent setting is unset here, which does not change High on this model).
    queryClient.setQueryData<ProvidersCatalog>(PROVIDERS_CATALOG_QUERY_KEY, CATALOG)
    try {
      const replies: ChatMessage[] = []
      act(() => { runWebEffortCommand('high', (message) => replies.push(message)) })
      expect(replies).toHaveLength(1)
      expect(replies[0]).toMatchObject({
        role: 'system', content: 'Effort for z-ai/glm-5.2: High.', status: 'done',
      })
      await vi.waitFor(() => expect(useChatStore.getState().nextEffort).toBe('high'))
      expect(useChatStore.getState().nextEffortByCommand).toBe(true)
      const before = screen.getByTestId('effort-chip')
      expect(before.getAttribute('aria-label')).toBe('Effort: High, set for this conversation')
      expect(before.textContent).toBe('High')

      // History arrives afterwards with a DIFFERENT model that also offers High.
      gates.stageResolved('history', stagedPage(sid, [{ rank: 1, model: 'openai/gpt-4o' }]))
      await act(async () => { await useChatStore.getState().loadLatestHistory(sid) })
      await settleWithinAct()
      expect(historyLoaded(sid), 'instrument: the history really loaded').toBe(true)

      expect(useChatStore.getState().nextEffort).toBe('high')
      expect(useChatStore.getState().nextEffortByCommand).toBe(true)
      const after = screen.getByTestId('effort-chip')
      expect(after.getAttribute('aria-label')).toBe('Effort: High, set for this conversation')
      expect(after.textContent).toBe('High')

      const sent: ClientFrame[] = []
      act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
      act(() => { useChatStore.getState().sendMessage('row 2 command next message', modelChoiceNow()) })
      const messages = recordedMessages(sent)
      expect(messages).toHaveLength(1)
      expect(messages[0].content).toBe('row 2 command next message')
      expect(messages[0].metadata?.reasoning_effort).toBe('high')
    } finally {
      queryClient.clear()
    }
  })

  // Guard: a message sent with X keeps X when only the agent changes.
  it('a message sent with X, then only the agent changes in the same chat — X stays in the field and on the next message', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    const sid = 'sess-row4-sent-agent-switch'
    openChat(sid, 'mia')
    renderPicker(client)
    await waitForChip()
    expect(historyLoaded(sid), 'instrument: no history loaded yet').toBe(false)
    expect(useChatStore.getState().nextModel, 'instrument: X is the seeded model').toBe('z-ai/glm-5.2')

    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('row 4 sent with X', modelChoiceNow()) })
    const firstMessages = recordedMessages(sent)
    expect(firstMessages).toHaveLength(1)
    expect(firstMessages[0].content).toBe('row 4 sent with X')
    expect(firstMessages[0].metadata?.model_name).toBe('z-ai/glm-5.2')
    expect(typeof useChatStore.getState().sessionsById[sid]?.lastUserMessageAt, 'instrument: the send timestamp landed').toBe('number')
    await settleWithinAct()

    // Only the agent changes in the same chat: mia -> rex (rex default openai/gpt-4o).
    act(() => { useSessionStore.setState({ activeSessionId: sid, activeAgentId: 'rex' }) })
    expect(useSessionStore.getState().activeAgentId, 'instrument: only the agent changed').toBe('rex')
    expect(useSessionStore.getState().activeSessionId, 'instrument: same chat').toBe(sid)
    await settleWithinAct()

    // X = z-ai/glm-5.2 stays — not the new agent default openai/gpt-4o.
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    const trigger = screen.getByTestId('composer-model-selector')
    expect(trigger.getAttribute('aria-label')).toBe('Model selector, currently z-ai/glm-5.2')
    expect(trigger.textContent).toBe('z-ai/glm-5.2')

    const nextSent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(nextSent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('row 4 next message', modelChoiceNow()) })
    const nextMessages = recordedMessages(nextSent)
    expect(nextMessages).toHaveLength(1)
    expect(nextMessages[0].content).toBe('row 4 next message')
    expect(nextMessages[0].metadata?.model_name).toBe('z-ai/glm-5.2')
  })
})

// ── Clearing A's model field, then opening B's chat from the sidebar ──────────
//
// A person can't change the agent of an open chat; clicking an agent in the
// sidebar opens that agent's own main chat. After agent A's saved model choice
// is cleared, opening agent B's chat through the sidebar path (useSelectSession,
// the hook the sidebar's openMain click calls) shows B's own model — here B's
// default, because B's chat has no stored choice and no history — nothing from
// A, and A's saved choice stays cleared.
describe('ModelPicker — opening another agent\'s chat after clearing the model field', () => {
  it('opening agent B\'s chat through useSelectSession shows B\'s own default and leaves A\'s saved choice cleared', async () => {
    const user = userEvent.setup()
    const A_SID = 'sess-clear-a-open-b-a'
    const B_SID = 'sess-clear-a-open-b-b'
    const A_CHOICE = 'anthropic/claude-sonnet-4-5'
    const A_DEFAULT = 'z-ai/glm-5.2'
    const B_DEFAULT = 'openai/gpt-4o'
    const WORKSPACE_ID = 'ws-clear-a-open-b'
    const WORKSPACE = { id: WORKSPACE_ID } as unknown as Workspace
    const agents = DEFAULT_AGENTS as unknown as Agent[]
    const sessionB = {
      id: B_SID, agent_id: 'rex', active_agent_id: 'rex', title: 'Rex main chat',
      type: 'chat', workspace_id: WORKSPACE_ID, created_at: '2026-12-27T00:00:00Z',
      updated_at: '2026-12-27T00:00:00Z', message_count: 0, total_tokens: 0,
    } as unknown as Session

    localStorage.setItem('omnipus.sessionModelChoice.v1', JSON.stringify({
      [A_SID]: { model: A_CHOICE, provider: 'openrouter' },
    }))

    const client = makeClient()
    await stageWarmEmptyModelList(client)
    act(() => { useWorkspacesStore.setState({ activeWorkspaceId: WORKSPACE_ID }) })
    openChat(A_SID, 'mia')
    renderPicker(client)
    await settleWithinAct()

    // Agent A's chat: its saved choice is in the field, then the person empties it.
    const field = await openManualModelField(user)
    expect(useChatStore.getState().nextModel, 'instrument: A saved choice is seeded').toBe(A_CHOICE)
    expect(field).toHaveValue(A_CHOICE)
    await user.clear(field)
    await settleWithinAct()
    expectRevertedToast()
    expectClearedChoice(A_SID, A_DEFAULT)

    // Sidebar path: the real useSelectSession hook, as the sidebar click uses it.
    mockNavigate.mockReset()
    const selectSession = renderHook(() => useSelectSession({
      agents, workspaces: [WORKSPACE], onClose: () => {},
    })).result
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { selectSession.current(sessionB) })
    expect(useSessionStore.getState().activeSessionId, 'instrument: B chat is now active').toBe(B_SID)
    expect(useSessionStore.getState().activeAgentId, 'instrument: B agent is now active').toBe('rex')
    expect(mockNavigate, 'instrument: the sidebar selector navigated to B chat').toHaveBeenCalledWith({
      to: '/workspaces/$workspaceId/chat',
      params: { workspaceId: WORKSPACE_ID },
      search: { open: B_SID },
    })
    expect(sent.some((frame) => (frame as { type?: string }).type === 'attach_session'
      && (frame as { session_id?: string }).session_id === B_SID), 'instrument: attach was sent for B').toBe(true)
    expect(historyLoaded(B_SID), 'instrument: B chat has no loaded history').toBe(false)
    await settleWithinAct()

    // B's own default (no stored choice, no history) — nothing from A.
    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel, 'B state shows B own default openai/gpt-4o').toBe(B_DEFAULT)
    })
    expect(useChatStore.getState().nextModelProvider, 'B default carries B provider').toBe('openrouter')
    const bField = screen.getByRole('textbox', { name: 'Model slug' })
    expect(bField, 'B field shows B own default openai/gpt-4o').toHaveValue(B_DEFAULT)
    expect(bField, 'B placeholder is B own default openai/gpt-4o').toHaveAttribute('placeholder', B_DEFAULT)
    expect(bField, 'nothing from A previous saved choice').not.toHaveValue(A_CHOICE)
    expect(bField, 'nothing from A old agent default').not.toHaveValue(A_DEFAULT)
    expect(useChatStore.getState().nextModel).not.toBe(A_CHOICE)
    expect(useChatStore.getState().nextModel).not.toBe(A_DEFAULT)

    // A's saved choice stays cleared; B has no saved choice of its own.
    const stored = JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}') as Record<string, unknown>
    expect(stored[A_SID], 'A saved choice stays cleared').toBeUndefined()
    expect(stored[B_SID], 'B chat has no saved choice').toBeUndefined()

    // Next message in B uses B's default.
    const nextSent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(nextSent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('opening B next message', modelChoiceNow()) })
    const messages = recordedMessages(nextSent)
    expect(messages).toHaveLength(1)
    expect(messages[0].content).toBe('opening B next message')
    expect(messages[0].metadata?.model_name).toBe(B_DEFAULT)
  })
})
