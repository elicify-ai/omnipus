// ModelPicker pending-path tests — the two first-send paths not covered by
// ModelPicker.late-agents.test.tsx.
//
// Behaviour under test:
//   Row 1 — a chat that passes through the "__pending" state WITHOUT an
//     ordinary first-send record (a kickoff-style materialization) keeps the
//     automatic model it already had, and a LATER AGENT-ONLY change in that
//     same chat then applies the NEW agent's default (nobody picked a model).
//   Row 2 — a person leaves an ordinary pending first send in another chat
//     and opens an EXISTING chat that has no saved explicit choice, a prior
//     live-send timestamp in its bucket and its history still unloaded: when
//     that chat's FIRST successful history arrives with a different last
//     model, the chat derives its own history model — neither the pending
//     draft nor the older timestamp may suppress that initial read.
//   Row 3 (order 106 row 5, turned around by Chief Architect 26 Dec 22:28Z) —
//     a NEW chat with chosen model X = openai/gpt-4o passes through
//     "__pending" with no first-send record, then an EXISTING task chat is
//     opened through the real attachToSession action: the opened chat shows
//     ITS OWN stored model O = anthropic/claude-sonnet-4-5 (neither the agent
//     default z-ai/glm-5.2 nor X) in state, field and next message, never X.
//     Expected: green guard; guard fault named in the row comment. The first
//     version of order 106 row 5 expected X to stay; that was wrong because a
//     pick belongs to the chat it was made in, and attachToSession only opens
//     an EXISTING chat/task — switching chats, not the new chat's first send
//     (report 107, reason and CA direction recorded there).
//
// Specification source (the oracles, NOT the implementation):
//   - The requirement values above are requirements, not observations.
//   - Precedence: own pick, stored choice, last model used in the chat, default
//     of the agent. Row 1 pins "no pick exists, so the default follows the
//     agent"; row 2 pins "no stored choice, so the first loaded transcript
//     model wins".
//   - The unchanged ordinary-first-send behaviour: a real send through
//     startOrdinaryFirstSend mints the draft, switches to '__pending' and
//     writes the bucket timestamp the row 2 fixture reproduces for chat B.
//   - Oracle rule: expected values come from these requirements, never from
//     the seed effect's current guards — the guards were read only to find the
//     real action paths.
//
// Unit boundary: REAL ModelPicker, ComposerEffortChip, zustand stores, real
// setActiveSession / enterNewChat / sendMessage / startOrdinaryFirstSend /
// handleFrame / loadLatestHistory. Substituted: the HTTP edge (@/lib/api and
// the fetchSessionMessages seam, staged answers), the socket sender (a
// send-only stand-in recording frames and returning true), and two documented-
// shape fixtures: row 2's bucket field (lastUserMessageAt) and row 3's stored
// per-chat model choice in browser storage (omnipus.sessionModelChoice.v1).
//
// Rows on the pre-change code:
//   Row 1 is a GUARD — the effect's non-ordinary materialization branch
//   retains the existing pair and the auto source falls through on an
//   agent-only change; both halves must STAY green after the repair.
//   Row 2 is RED — the seed-key guard burns the key while the draft is
//   outstanding, so B's first loaded transcript model never applies (the
//   interim agent default stays). The repair must turn it green.
//   Row 3 (order 106 row 5, turned around) — GUARD: an EXISTING task chat
//   opened from the new chat shows its own stored model, never the new chat's
//   pick; the guard fault is named in the row comment (numbers in report 107).
//
// Mutation notes (failability, verified later):
//   - a repair that treats EVERY pending→real transition as ordinary (seeding
//     over the retained pair) fails row 1's retention half;
//   - one that keeps the source 'user' across an agent-only change, or reads
//     the WRONG agent's default, fails row 1's agent-change half;
//   - one that keeps suppressing B's re-seed while a draft exists anywhere
//     (the current guard's behaviour), or that consults lastUserMessageAt as
//     a suppression reason, fails row 2;
//   - one that re-seeds B from the AGENT default instead of the transcript
//     fails row 2's provider oracle (the default carries 'openrouter');
//   - one that lets a new chat's explicit pick survive opening another chat
//     (skipping the session-change reseed) fails row 3 by showing X there.
//
// Known gaps (deliberate): the ordinary materialization with a record is
// covered by the late-agents file; the deadline itself is the first-send
// deadline suite. Row 2 arms the real 30 s deadline timer and never reaches it
// (no fake clocks — the row's subject is the seed, not the deadline; the timer
// is inert past the test).
//
// Row 1 note: the agent-only change uses the explicit store write the picker
// suite itself uses (ModelPicker.test.tsx: same session, other agent, inside
// act) with an instrument assertion that the agent really changed — because
// setActiveSession KEEPS the current agent when the session is already the
// open one (session.ts keepAttachedOwner), a second setActiveSession call on
// the same session never changes the agent. No expectation changed.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import { modelChoiceNow } from '@/lib/bound-send'
import { enterNewChat } from '@/store/session/newChatKey'
import type { ClientFrame, ServerFrame, WsConnection } from '@/lib/ws'
import type { ProvidersCatalog } from '@/lib/api'
import type { SessionHistoryPage } from '@/lib/api/sessions'
import { fetchAgents, fetchProviders, fetchProvidersCatalog } from '@/lib/api'
import { entry, page } from '../../../../tests/chat-history-paging/fixtures'
import type { Message } from '@/lib/api/generated/openapi-types'

// ── The held-back answers (the one substitution: the HTTP edge) ───────────────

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

vi.mock('@/lib/api/sessions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions')>()
  return {
    ...actual,
    fetchSessionMessages: vi.fn(() => gates.take('history')),
  }
})

// ── Fixtures (mirrors the shapes in ModelPicker.late-agents.test.tsx) ──────────

const AGENT_MIA = {
  figure: 'Omnipus', role: 'general', id: 'mia', name: 'Mia', type: 'core',
  status: 'active', model: 'z-ai/glm-5.2', provider: 'openrouter', description: 'Assistant',
}
const AGENT_REX = {
  figure: 'Omnipus', role: 'general', id: 'rex', name: 'Rex', type: 'core',
  status: 'active', model: 'openai/gpt-4o', provider: 'openrouter', description: 'Researcher',
}
const DEFAULT_AGENTS = [AGENT_MIA, AGENT_REX]
const PROVIDERS = [
  { id: 'openrouter', name: 'openrouter', display_name: 'OpenRouter', status: 'connected', models: ['z-ai/glm-5.2', 'openai/gpt-4o'] },
]

const CATALOG = {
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
      models: [
        { id: 'z-ai/glm-5.2', name: 'z-ai/glm-5.2', context_window: 128000, max_output_tokens: 8192, input_modalities: ['text'], tool_call: true, status: 'active', reasoning: { levels: ['low', 'medium', 'high'], switch: false } },
        { id: 'openai/gpt-4o', name: 'openai/gpt-4o', context_window: 128000, max_output_tokens: 8192, input_modalities: ['text'], tool_call: true, status: 'active', reasoning: { levels: ['none', 'low', 'high', 'max'], switch: false } },
      ],
    },
  ],
} as unknown as ProvidersCatalog

interface PageRow { rank: number; model?: string }

/** A synthetic SessionHistoryPage (SPA-normalized camelCase historyPosition)
 *  for the staged fetchSessionMessages seam — the same shape as the late-agents file. */
function stagedPage(sid: string, rows: PageRow[]): SessionHistoryPage {
  const entries: Message[] = rows.map(({ rank, model }) =>
    entry(rank, model
      ? { role: 'assistant', model, content: `Saved answer ${rank}` }
      : {}),
  )
  const wire = page(entries, { sessionId: sid })
  const normalized = {
    ...wire,
    page_info: { ...wire.page_info, mode: 'latest' },
    entries: entries.map((e) => ({ ...e, historyPosition: e.history_position! })),
  }
  return normalized as unknown as SessionHistoryPage
}

function historyLoaded(sid: string): boolean {
  return useChatStore.getState().sessionsById[sid]?.history.historyLoaded ?? false
}

/** A send-only stand-in for the socket (the deadline suite's boundary): the
 *  row observes delivery through send()'s recorded frames and its true
 *  return, which is what startOrdinaryFirstSend needs ("the send returned"). */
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
  metadata?: { model_name?: string }
}
function recordedMessages(sent: ClientFrame[]): RecordedMessage[] {
  return sent
    .filter((frame) => (frame as { type?: string }).type === 'message')
    .map((frame) => frame as unknown as RecordedMessage)
}

// A plain client-clock epoch one minute before row 2's planted user row
// (2026-12-26T09:00:00.000Z): the field is an epoch number, never compared
// against a frame clock. Declared before its use in row 2.
const STAMP_EARLIER_MS = Date.parse('2026-12-26T08:59:00.000Z')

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

// ── Harness ────────────────────────────────────────────────────────────────────

const clients: QueryClient[] = []
function makeClient() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  clients.push(client)
  return client
}

/** The answers-already-there order: TWO answers per kind — the warm-up fetch
 *  and the mount-time refetch (staleTime 0; the catalogue refetches on mount
 *  'always'). Used by both rows: neither makes an answer arrive late. */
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

function renderPicker(client: QueryClient) {
  return render(
    <QueryClientProvider client={client}>
      <ModelPicker />
    </QueryClientProvider>,
  )
}

/** Opens or switches a chat the way the app does — the REAL setActiveSession
 *  with its syncForeground (the same openChat helper as the late-agents file). */
function openChat(sessionId: string, agentId: string | null = 'mia'): void {
  act(() => { useSessionStore.getState().setActiveSession(sessionId, agentId) })
}

async function settleWithinAct() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0))
  })
}

async function waitForChip(): Promise<HTMLElement> {
  return vi.waitFor(() => {
    const chip = screen.getByTestId('effort-chip')
    expect(chip).toBeInTheDocument()
    return chip
  })
}

beforeEach(() => {
  // Every test uses its OWN session ids (model-choice.ts keeps a module-level
  // page-choice cache). The chat store resets deeper here than in the
  // late-agents file: the draft rows mint real buckets, so containers start fresh.
  localStorage.clear()
  vi.clearAllMocks()
  gates.reset()
  act(() => {
    useSessionStore.setState({
      activeSessionId: null, activeAgentId: 'mia', newChatKey: null,
    })
    useChatStore.setState({
      nextModel: null, nextModelProvider: null, nextEffort: '', nextEffortByCommand: false,
      messages: [], pendingFirstSend: null, sessionsById: {}, firstSendGeneration: 0,
    })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-pending' })
  })
})

afterEach(() => {
  for (const client of clients.splice(0)) client.clear()
})

// ── Row 1 — the non-ordinary pending pass and the agent-only change — GUARD ──

describe('ModelPicker — a kickoff-style pending pass without a first-send record', () => {
  it('keeps the automatic model through the pending pass and the materialization, then an agent-only change applies the new agent\'s default', async () => {
    const client = makeClient()
    await stageWarmCache(client)
    openChat('sess-nonordinary-start')
    renderPicker(client)

    // The chat started on the agent's automatic model — no picker choice was
    // made (instrument: nothing stored for this chat).
    await waitForChip()
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(useChatStore.getState().nextEffort).toBe('')
    expect(localStorage.getItem('omnipus.sessionModelChoice.v1'), 'instrument: nobody picked').toBeNull()

    // Through "__pending" WITHOUT an ordinary first-send record — the real
    // mint path's session id, but no record exists (the kickoff shape).
    openChat('__pending')
    expect(useChatStore.getState().pendingFirstSend, 'instrument: no ordinary record').toBeNull()
    // The pass itself changes nothing.
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')

    // Materialize its real chat (the kickoff's attach: attachedSessionType is
    // null — instrument the precondition). The existing model must remain.
    expect(useSessionStore.getState().attachedSessionType, 'instrument: the kickoff precondition').toBeNull()
    openChat('sess-nonordinary')
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()

    // Now change ONLY the agent in that same real chat. setActiveSession
    // KEEPS the current agent when the session id is already the open one
    // (session.ts keepAttachedOwner), so the agent-only change uses the
    // explicit store write the picker suite itself uses (ModelPicker.test.tsx:
    // same session, other agent, inside act) — the write an attach re-assert
    // also performs.
    act(() => {
      useSessionStore.setState({ activeSessionId: 'sess-nonordinary', activeAgentId: 'rex' })
    })
    expect(useSessionStore.getState().activeAgentId, 'instrument: the agent really changed').toBe('rex')
    // Nobody picked a model, so the NEW agent's default must apply — model
    // and provider.
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    // S-41: an effort value does not carry over with the agent change either.
    expect(useChatStore.getState().nextEffort).toBe('')
    expect(screen.getByTestId('composer-model-selector').getAttribute('aria-label')).toBe(
      'Model selector, currently openai/gpt-4o',
    )
  })
})

// ── Row 2 — a draft left elsewhere must not stop another chat's first read — RED ──

describe('ModelPicker — a pending draft in another chat, and an existing chat without a saved choice', () => {
  it('derives the chat\'s own first loaded history model although a draft is outstanding and an older send timestamp sits in the bucket', async () => {
    const client = makeClient()
    // Chat B exists, inactive, built through the real reducers: one saved
    // user row (no model — the transcript has no last MODEL yet) delivered
    // the way background frames arrive while another chat is open.
    act(() => {
      useChatStore.getState().handleFrame({
        type: 'user_message', session_id: 'sess-draft-left', id: 'msg-b-1', content: 'an older exchange',
        timestamp: '2026-12-26T09:00:00.000Z', agent_id: 'mia',
      } as unknown as ServerFrame)
    })
    // The prior live-send timestamp in B's bucket: the field the ordinary
    // first-send path writes (startOrdinaryFirstSend, first-send.ts) — B's
    // own earlier live send predates this scenario, so it is planted at its
    // documented shape. (Verified write-only in src today: the field guards
    // nothing yet; this row pins that the repair must not make it suppress
    // the first read.)
    act(() => {
      useChatStore.setState((state) => ({
        sessionsById: {
          ...state.sessionsById,
          'sess-draft-left': {
            ...state.sessionsById['sess-draft-left'],
            lastUserMessageAt: STAMP_EARLIER_MS,
          },
        },
      }))
    })
    await stageWarmCache(client)
    openChat('sess-draft-left')
    renderPicker(client)

    // An ordinary pending first send starts ELSEWHERE — the real new-chat
    // and send pipeline (enterNewChat → sendMessage → startOrdinaryFirstSend).
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    act(() => { enterNewChat('ws-pending', 'mia') })
    act(() => { useChatStore.getState().sendMessage('the draft\'s first message') })
    expect(useChatStore.getState().pendingFirstSend?.status, 'instrument: the draft\'s send really went out').toBe('sending')
    expect(sent.some((frame) => (frame as { type?: string }).type === 'message'), 'instrument: the frame left').toBe(true)

    // The person opens B while that receipt is still outstanding. No saved
    // choice, no loaded history: the interim value is the agent default.
    openChat('sess-draft-left')
    expect(useChatStore.getState().nextModel).toBe('z-ai/glm-5.2')
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    expect(historyLoaded('sess-draft-left')).toBe(false)

    // B's FIRST successful history arrives, ending on a DIFFERENT model.
    gates.stageResolved('history', stagedPage('sess-draft-left', [{ rank: 1 }, { rank: 2, model: 'openai/gpt-4o' }]))
    await act(async () => { await useChatStore.getState().loadLatestHistory('sess-draft-left') })
    await settleWithinAct()
    expect(historyLoaded('sess-draft-left'), 'instrument: the first read really loaded').toBe(true)

    // The requirement: B derives its OWN history model — neither the draft
    // nor the older timestamp suppresses the initial read. Provider null is
    // the oracle that it came from the transcript, not from the agent default.
    expect(useChatStore.getState().nextModel).toBe('openai/gpt-4o')
    expect(useChatStore.getState().nextModelProvider).toBeNull()
    expect(screen.getByTestId('effort-chip')).toBeInTheDocument()
  })
})

// ── Order 106 row 5 (turned around by CA 26 Dec 22:28Z) — opening another chat shows its own model ──
//
// Contract (CA 26 Dec 22:28Z; order 106 row 5 was mistaken when it expected X
// to stay): a pick belongs to the chat it was made in. `attachToSession` only
// runs when an EXISTING chat or task is opened, so the transition from the new
// chat (chosen X = openai/gpt-4o) to `sess-row5-typed-arrival` is switching to
// another chat, not the new chat's first send. The opened chat shows its OWN
// model, never X.
//
// The opened chat is given its own stored pick in the documented model-choice
// shape: O = anthropic/claude-sonnet-4-5, neither the agent default
// z-ai/glm-5.2 nor the new chat's pick X, so the test tells "own model" from
// "default".
//
// Real action paths: enterNewChat mints the new-chat key and seeds the agent
// default; the selector is what `/model` opens and the person picks X; the
// pending pass has pendingFirstSend === null (the non-ordinary shape of this
// file's row 1); attachToSession is the real action that opens a REAL session
// id and sets attachedSessionType = 'task' in the same transition. The only
// planted value is the documented stored choice for the opened chat's id.
//
// Guard fault for the checker (if this row is green): remove the
// `activeSessionId !== prevSession` session-change reseed in ModelPicker's
// seed effect (or keep `modelSelectionSource.current = 'user'` across the
// session change / return before reading the opened chat's stored choice) —
// the new chat's X = openai/gpt-4o then comes along into the opened chat,
// turning the state, field aria-label/text and next-message metadata red.
describe('ModelPicker — order 106 row 5 (turned around): a model picked in a new chat stays there; opening another chat shows that chat\'s own model', () => {
  it('shows the opened task chat\'s own stored model anthropic/claude-sonnet-4-5 after attach and never the new chat pick openai/gpt-4o', async () => {
    const CHOSEN_X = 'openai/gpt-4o'
    const OWNED_O = 'anthropic/claude-sonnet-4-5'
    const OPENED_SID = 'sess-row5-typed-arrival'
    localStorage.setItem('omnipus.sessionModelChoice.v1', JSON.stringify({
      [OPENED_SID]: { model: OWNED_O, provider: null },
    }))

    const client = makeClient()
    await stageWarmCache(client)
    act(() => { enterNewChat('ws-pending', 'mia') })
    renderPicker(client)
    await waitForChip()
    expect(useSessionStore.getState().activeSessionId, 'instrument: new chat has no session yet').toBeNull()
    expect(useSessionStore.getState().newChatKey, 'instrument: the new-chat key was minted').not.toBeNull()
    expect(useChatStore.getState().nextModel, 'instrument: default seeded before the pick').toBe('z-ai/glm-5.2')

    // Choose X = openai/gpt-4o in the new chat before it is real; X is shown
    // there and stays there (a pick belongs to the chat it was made in).
    act(() => { useUiStore.getState().setModelSelectorOpen(true) })
    fireEvent.click(await vi.waitFor(() => screen.getByText(CHOSEN_X)))
    await vi.waitFor(() => {
      expect(useChatStore.getState().nextModel).toBe(CHOSEN_X)
      expect(useChatStore.getState().nextModelProvider).toBe('openrouter')
    })
    const draftTrigger = screen.getByTestId('composer-model-selector')
    expect(draftTrigger.getAttribute('aria-label'), 'instrument: new chat field shows X').toBe(`Model selector, currently ${CHOSEN_X}`)
    expect(draftTrigger.textContent, 'instrument: new chat text shows X').toBe(CHOSEN_X)
    expect(JSON.parse(localStorage.getItem('omnipus.sessionModelChoice.v1') ?? '{}'), 'instrument: opened chat own stored pick intact').toEqual({
      [OPENED_SID]: { model: OWNED_O, provider: null },
    })

    // Pass through the pending state WITHOUT a first-send record, keeping X.
    openChat('__pending', 'mia')
    expect(useChatStore.getState().pendingFirstSend, 'instrument: no first-send record exists').toBeNull()
    expect(useChatStore.getState().nextModel).toBe(CHOSEN_X)
    expect(useChatStore.getState().nextModelProvider).toBe('openrouter')

    // Open an EXISTING task chat through the real attach action — the opened
    // chat's own stored model O must show, NOT the new chat's X.
    const sent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(sent), isConnected: true }) })
    let attached = false
    act(() => {
      attached = useSessionStore.getState().attachToSession(OPENED_SID, 'task', 'Row 5 task', 'mia')
    })
    expect(attached, 'instrument: the typed attach succeeded').toBe(true)
    expect(useSessionStore.getState().activeSessionId, 'instrument: the real chat is open').toBe(OPENED_SID)
    expect(useSessionStore.getState().attachedSessionType, 'instrument: a chat type is attached').toBe('task')
    expect(useChatStore.getState().pendingFirstSend, 'instrument: still no first-send record').toBeNull()
    await settleWithinAct()

    // Opened chat's own model O — in state and field, explicitly NOT X.
    const trigger = screen.getByTestId('composer-model-selector')
    expect.soft(useChatStore.getState().nextModel, 'opened chat state shows its own model anthropic/claude-sonnet-4-5').toBe(OWNED_O)
    expect.soft(trigger.getAttribute('aria-label'), 'opened chat field shows its own model anthropic/claude-sonnet-4-5').toBe(`Model selector, currently ${OWNED_O}`)
    expect.soft(trigger.textContent, 'opened chat field text shows its own model anthropic/claude-sonnet-4-5').toBe(OWNED_O)
    expect.soft(useChatStore.getState().nextModel, 'never the new chat pick openai/gpt-4o').not.toBe(CHOSEN_X)
    expect.soft(trigger.getAttribute('aria-label'), 'field never shows the new chat pick openai/gpt-4o').not.toContain(CHOSEN_X)
    expect.soft(trigger.textContent, 'field text never shows the new chat pick openai/gpt-4o').not.toContain(CHOSEN_X)

    // And on the next message sent in the opened chat.
    const nextSent: ClientFrame[] = []
    act(() => { useConnectionStore.setState({ connection: fakeConnection(nextSent), isConnected: true }) })
    act(() => { useChatStore.getState().sendMessage('row 5 opened chat next message', modelChoiceNow()) })
    const messages = recordedMessages(nextSent)
    expect.soft(messages, 'one message frame sent').toHaveLength(1)
    const message = messages[0]
    expect.soft(message?.content).toBe('row 5 opened chat next message')
    expect.soft(message?.metadata?.model_name, 'opened chat next message uses its own model anthropic/claude-sonnet-4-5').toBe(OWNED_O)
    expect.soft(message?.metadata?.model_name, 'next message never uses the new chat pick openai/gpt-4o').not.toBe(CHOSEN_X)
  })
})
