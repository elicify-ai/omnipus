// Notifications spec §11.2 row 1: a reply that ends in failure is the §11.1
// error line (XCircle, the visually hidden prefix "Error:", no visible "Error"
// word) with at most one action, chosen by the error code (R-SL-7). A reply the
// user stopped is an info line. The server's sentence shows the provider's words
// and host once (§13.3, S-50, S-58). The status and request ID are technical
// details (§12.2 L9, §7.4), and the line is the same live and after a reload
// (S-55). #1604.
//
// Only the history request and the frames are fixtures; the store and the
// chat screen are the real ones. The frames carry the trust flag
// message_assembled (§11.4 item 4) on the contract's fields.
//
// jsdom has no ResizeObserver, so the screen draws its plain (non-virtualized)
// message list, as in ChatScreen.goal-outcome.test.tsx.
import { act, cleanup, render, screen, within } from '@testing-library/react'
import { Info } from '@phosphor-icons/react'
import * as React from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LLMError, ReplayErrorFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { llmErrorUserMessages, type LLMErrorCode } from '@/lib/api/generated/llm-error-messages'
import { parseFrameSafe } from '@/lib/ws'
import { getMessages, makeBucketMessages, useChatStore } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { compactText, errorIcons, iconsOf, LIVE_REGIONS, withoutLiveRegions } from '@/test/errorLine'
import { entry, page, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { emptyHistoryPage, queryDataWithEmptyHistory, type HistoryReadPort } from '../../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock())

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery: (opts: { queryKey?: readonly unknown[] }) => ({ data: queryDataWithEmptyHistory(opts?.queryKey), isError: false, refetch: vi.fn() }),
    useMutation: () => ({ mutate: vi.fn(), isPending: false }),
    useQueryClient: () => ({ invalidateQueries: vi.fn(), removeQueries: vi.fn() }),
  }
})

vi.mock('@tanstack/react-router', () => ({
  useRouter: () => ({ navigate: vi.fn() }),
  useSearch: () => ({}),
  Link: ({ children }: { children: React.ReactNode }) => children,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn().mockResolvedValue([]),
    fetchSessionMessages: vi.fn<HistoryReadPort>(async (sessionId) => emptyHistoryPage(sessionId)),
    fetchAboutInfo: vi.fn().mockResolvedValue({}),
    createSession: vi.fn(),
    uploadFiles: vi.fn(),
    fetchProviders: vi.fn().mockResolvedValue([]),
    isApiError: vi.fn().mockReturnValue(false),
    fetchCommands: vi.fn().mockResolvedValue([]),
    fetchSkills: vi.fn().mockResolvedValue([]),
  }
})

vi.mock('./historical-markdown', () => ({
  HistoricalMessageMarkdown: ({ content }: { content: string }) =>
    React.createElement('div', { 'data-testid': 'historical-markdown' }, content),
}))
vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: 'omnipus-avatar.svg' }))
vi.mock('./RateLimitIndicator', () => ({ RateLimitIndicator: () => null }))
vi.mock('./tools/GenericToolCall', () => ({ GenericToolCall: () => null }))
vi.mock('./markdown-text', () => ({ MarkdownText: () => React.createElement('div', {}) }))
vi.mock('./composer/ModelPicker', () => ({ ModelPicker: () => null }))
vi.mock('./composer/TokenCounter', () => ({ TokenCounter: () => null }))
vi.mock('@/lib/memory-observer', () => ({
  startMemoryObserver: () => ({ dispose: vi.fn(), getCurrentSnapshot: vi.fn() }),
  addMemoryObserver: () => () => {},
  getCurrentSnapshot: () => ({ usedJSHeapSizeBytes: null, level: 'ok', supported: false }),
}))

import { ChatScreen } from './ChatScreen'

const SID = 'failed-reply-chat'
const ENTRY = 'failed-reply-entry'
const AT = '2026-12-24T12:00:00Z'
const ROUTES = ['live', 'after a reload'] as const
type Route = (typeof ROUTES)[number]
type Action = 'Switch model' | 'Open provider settings' | null

// §11.2 row 1, by code. Typed by the contract's codes: a new code fails the
// typecheck until it is given its action, or none. A stop is tested apart.
const ACTION: Record<Exclude<LLMErrorCode, 'turn_canceled'>, Action> = {
  provider_rejected: 'Switch model',
  rate_limited: 'Switch model',
  plan_used_up: 'Switch model',
  model_retired: 'Switch model',
  bad_model: 'Switch model',
  media_unsupported: 'Switch model',
  request_too_large: 'Switch model',
  context_too_long: 'Switch model',
  content_policy: 'Switch model',
  network: 'Switch model',
  provider_error: 'Switch model',
  unknown: 'Switch model',
  provider_auth_failed: 'Open provider settings',
  quota_billing: 'Open provider settings',
  needs_provider: 'Open provider settings',
  model_route_unavailable: 'Open provider settings',
  context_window_unknown: 'Open provider settings',
  media_too_large: null,
  provider_stalled: null,
  provider_empty_reply: null,
  tool_args: null,
  tool_call_truncated: null,
  schema: null,
  agent_not_configured: null,
  workspace_unavailable: null,
  model_unavailable: null,
  model_unassigned: null,
  turn_timed_out: null,
  judge_time_limit: null,
  judge_conclusion_failed: null,
  delegated_task_limit: null,
  provider_request_rejected: null,
  external_cli_invalid_args: null,
  external_cli_model_unavailable: null,
  external_cli_needs_signin: null,
  external_cli_failed: null,
  external_cli_turn_limit: null,
  external_cli_upstream_refused: null,
  agent_request_limit: null,
  tool_assembly_duplicate: null,
  reply_not_saved: null,
  transcript_save_failed: null,
  goal_state_unavailable: null,
  external_cli_not_found: null,
  external_cli_invalid_config: null,
  model_list_unavailable: null,
  delegation_not_resumable: null,
}
const FAILURES = Object.entries(ACTION) as [Exclude<LLMErrorCode, 'turn_canceled'>, Action][]

function openEmptyChat(): void {
  const bucket = { ...emptySessionState(), ...makeBucketMessages([]) }
  useChatStore.setState((state) => ({
    ...state,
    sessionsById: { [SID]: { ...bucket, replayCompletedForSession: SID } },
    messages: [],
    history: bucket.history,
    isStreaming: false,
    isReplaying: false,
    replayCompletedForSession: SID,
  }))
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'mia' })
}

function receive(...frames: ServerFrame[]): void {
  act(() => {
    for (const frame of frames) {
      expect(parseFrameSafe(frame), 'instrument: the fixture is a valid server frame').not.toBeNull()
      useChatStore.getState().handleFrame(frame)
    }
  })
}

function failure(code: LLMErrorCode, message: string, extra: Partial<LLMError> = {}): LLMError {
  return { code, message, retryable: false, message_assembled: true, ...extra }
}

/**
 * A failed reply as it arrives while the chat is open, or as a reload replays
 * it. A saved turn ID, when given, travels as the server sends it: on the saved
 * entry and on the replayed frame's history origin.
 */
function arrive(route: Route, llmError: LLMError, turnId?: string): void {
  if (route === 'live') {
    receive({ type: 'error', session_id: SID, message: llmError.message, payload: { llm_error: llmError } })
    return
  }
  const turn = turnId === undefined ? {} : { turn_id: turnId }
  const saved = entry(1, { id: ENTRY, type: 'system', role: 'system', status: 'error', content: llmError.message, timestamp: AT, ...turn })
  // A reload carries only what is saved (§7.4, §13.7): never the raw detail,
  // the HTTP status or the request ID.
  const { code, message, retryable, provider_says: said } = llmError
  const host = llmError.facts?.host
  const replayed: ReplayErrorFrame = {
    type: 'replay_error', session_id: SID, entry_id: ENTRY, timestamp: AT, kind: 'error', message,
    history_origin: { position: saved.history_position!, entry_id: ENTRY, timestamp: AT, ...turn },
    payload: { llm_error: { code, message, retryable, message_assembled: true, ...(said ? { provider_says: said } : {}), ...(host ? { facts: { host } } : {}) } },
  }
  receive(
    snapshot(page([saved], { sessionId: SID })),
    replayed,
    { type: 'done', session_id: SID, stats: { frames_emitted: 1 } },
    { type: 'catch_up_complete', session_id: SID, seq: 100, boot_id: 'history-boot', mode: 'snapshot' },
  )
}

async function renderScreen(): Promise<void> {
  await act(async () => {
    render(<ChatScreen />)
  })
}

const history = () => screen.getByRole('region', { name: 'Conversation history' })
const linesOfType = (type: 'error' | 'info') => Array.from(history().querySelectorAll<HTMLElement>(`[data-line-type="${type}"]`))
const hiddenTexts = (line: Element) =>
  Array.from(line.querySelectorAll('.sr-only')).filter((node) => !node.matches(LIVE_REGIONS)).map((node) => node.textContent?.trim())
const buttonsOf = (line: HTMLElement) => within(line).queryAllByRole('button').map((button) => button.textContent?.trim())

function expectFailedReply(sentence: string, action: Action): HTMLElement {
  expect(within(history()).queryAllByText('Error', { exact: true }), 'no visible "Error" word').toHaveLength(0)
  const lines = linesOfType('error')
  expect(lines, 'the failed reply is one error line').toHaveLength(1)
  const line = lines[0]!
  expect(errorIcons(line), 'the XCircle icon').toHaveLength(1)
  expect(hiddenTexts(line), 'one visually hidden "Error:" prefix').toEqual(['Error:'])
  expect(buttonsOf(line), 'the one action this code offers').toEqual(action ? [action] : [])
  expect(withoutLiveRegions(line), 'the prefix, the sentence, then the action').toBe(compactText(`Error:${sentence}${action ?? ''}`))
  return line
}

beforeEach(() => {
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useConnectionStore.setState({ isConnected: true, liteMode: false, reconnectPhase: null, reconnectAttempt: 0, connectionError: null, connection: null })
  vi.stubGlobal('ResizeObserver', undefined)
  openEmptyChat()
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe.each(FAILURES)('a reply that failed with %s', (code, action) => {
  it.each(ROUTES)('%s: is an error line with its action', async (route) => {
    const sentence = `Fixture sentence for a ${code.replace(/_/g, ' ')} failure.`
    await renderScreen()
    arrive(route, failure(code, sentence))
    expectFailedReply(sentence, action)
  })
})

// §11.2 (2026-12-24): a stopped turn is an information line with the one plain
// sentence, on the live frame and after a reload; never an error line.
const STOPPED = llmErrorUserMessages.turn_canceled

describe('a stopped turn', () => {
  it.each(ROUTES)('%s: is an info line with the plain sentence, not an error', async (route) => {
    await renderScreen()
    arrive(route, failure('turn_canceled', STOPPED))
    expect(linesOfType('error'), 'a stop is not an error').toHaveLength(0)
    expect(errorIcons(history())).toHaveLength(0)
    const lines = linesOfType('info')
    expect(lines, 'one info line').toHaveLength(1)
    const line = lines[0]!
    expect(iconsOf(line, Info), 'the Info icon').toHaveLength(1)
    expect(line.querySelector('svg')?.getAttribute('class'), 'a muted sign (§11.1 LK-3)').toContain('var(--color-muted)')
    expect(hiddenTexts(line), 'one visually hidden "Info:" prefix').toEqual(['Info:'])
    expect(buttonsOf(line), 'a stop offers no action').toEqual([])
    expect(withoutLiveRegions(line)).toBe(compactText(`Info:${STOPPED}`))
  })
})

// The server's finished sentences already quote the provider (S-50) and name
// the host (§13.2 final forms, S-58); neither is repeated beside them.
const SERVER_SENTENCES: { name: string; code: LLMErrorCode; action: Action; sentence: string; said?: string; host?: string }[] = [
  { name: 'a rejected key (S-50)', code: 'provider_auth_failed', action: 'Open provider settings', said: 'Incorrect API key provided: [redacted]',
    sentence: 'OpenRouter rejected the API key: "Incorrect API key provided: [redacted]". Update the key in Settings → Providers.' },
  { name: 'a provider error naming its host', code: 'provider_error', action: 'Switch model', said: 'Upstream is overloaded', host: 'openrouter.ai',
    sentence: 'OpenRouter (openrouter.ai) answered with an error: "Upstream is overloaded". Fix: retry in a moment; if it repeats, switch model.' },
  { name: 'a final network failure (S-58)', code: 'network', action: 'Switch model', host: 'openrouter.ai',
    sentence: "I couldn't reach OpenRouter (openrouter.ai): connection refused. Fix: check your network or proxy." },
]

describe.each(SERVER_SENTENCES)('the server sentence for $name', ({ code, action, sentence, said, host }) => {
  it.each(ROUTES.flatMap((route) => (['normal', 'verbose'] as const).map((level) => [route, level] as const)))(
    '%s at %s: shows the sentence with its words and host once',
    async (route, level) => {
      act(() => { useChatPreferencesStore.getState().setDetailLevel(level) })
      await renderScreen()
      arrive(route, failure(code, sentence, { ...(said ? { provider_says: said } : {}), ...(host ? { facts: { host } } : {}) }))
      expectFailedReply(sentence, action)
      const shown = withoutLiveRegions(history())
      if (said) expect(shown.split(compactText(said)), 'the provider\'s words appear once').toHaveLength(2)
      if (host) expect(shown.split(host), 'the host appears once, in the sentence, with no line of its own').toHaveLength(2)
    },
  )
})

// §12.2 L9 and §7.4: Verbose shows the details collapsed, Debug open, Normal
// not at all. The HTTP status comes first, then the request ID, above the raw
// detail. Neither is ever on the main line.
describe('the technical details of a failed reply', () => {
  const SENTENCE = 'Fixture sentence for a provider failure.'
  const RAW = 'upstream answered: service unavailable'
  const STATUS = 'HTTP status: 503'
  const REQUEST = 'Request ID: req-503-fixture'
  const BOTH = { http_status: 503, request_id: 'req-503-fixture' }
  const failed = (facts: LLMError['facts'], raw?: string) =>
    failure('provider_error', SENTENCE, { failure_class: 'api', facts, ...(raw ? { detail: raw } : {}) })

  async function arriveAt(level: 'normal' | 'verbose' | 'debug', route: Route, llmError: LLMError, turnId?: string): Promise<void> {
    act(() => { useChatPreferencesStore.getState().setDetailLevel(level) })
    await renderScreen()
    arrive(route, llmError, turnId)
  }
  const blocks = () => within(history()).queryAllByTestId('error-detail-disclosure') as HTMLDetailsElement[]
  const bodyOf = (block: HTMLDetailsElement) => {
    const copy = block.cloneNode(true) as HTMLElement
    copy.querySelector('summary')?.remove()
    return copy.textContent ?? ''
  }
  const outsideDetails = () => {
    const copy = history().cloneNode(true) as HTMLElement
    copy.querySelectorAll('details').forEach((node) => node.remove())
    return copy.textContent ?? ''
  }
  // Instrument for the "no block" cases: the failed reply really is on screen.
  const expectFailedReplyDrawn = () => {
    const failedRows = getMessages(useChatStore.getState().sessionsById[SID]).filter((row) => row.status === 'error')
    expect(failedRows, 'instrument: the store holds one failed reply').toHaveLength(1)
    expect(compactText(history().textContent ?? ''), 'instrument: the failed reply is drawn').toContain(compactText(failedRows[0]!.content))
  }

  it.each([['verbose', false], ['debug', true]] as const)('%s: HTTP status, then request ID, above the detail (open: %s)', async (level, open) => {
    await arriveAt(level, 'live', failed(BOTH, RAW))
    expect(blocks(), 'one technical details block').toHaveLength(1)
    const block = blocks()[0]!
    expect(block.open, 'open only at Debug').toBe(open)
    const body = bodyOf(block)
    expect(body.split(STATUS), 'the HTTP status, once').toHaveLength(2)
    expect(body.split(REQUEST), 'the request ID, once').toHaveLength(2)
    expect(body, 'the raw detail stays').toContain(RAW)
    expect(body.indexOf(STATUS), 'the status comes first').toBeLessThan(body.indexOf(REQUEST))
    expect(body.indexOf(REQUEST), 'both sit above the raw detail').toBeLessThan(body.indexOf(RAW))
    expect(body, 'no failure class line').not.toContain('Failure class')
    expect(outsideDetails(), 'the number stays off the main line').not.toContain('503')
  })

  it('normal: shows no technical details', async () => {
    await arriveAt('normal', 'live', failed(BOTH, RAW))
    expectFailedReplyDrawn()
    expect(blocks()).toHaveLength(0)
    expect(outsideDetails()).not.toContain('503')
    expect(outsideDetails()).not.toContain('Request ID')
  })

  it.each([
    { name: 'both facts', facts: BOTH, shows: [STATUS, REQUEST], hides: [] as string[] },
    { name: 'the status alone', facts: { http_status: 503 }, shows: [STATUS], hides: ['Request ID'] },
    { name: 'the request ID alone', facts: { request_id: 'req-503-fixture' }, shows: [REQUEST], hides: ['HTTP status'] },
  ])('facts with no detail text ($name) still make the block', async ({ facts, shows, hides }) => {
    await arriveAt('verbose', 'live', failed(facts))
    expect(blocks(), 'the block shows for facts alone').toHaveLength(1)
    const body = bodyOf(blocks()[0]!)
    for (const text of shows) expect(body).toContain(text)
    for (const text of hides) expect(body).not.toContain(text)
    expect(outsideDetails()).not.toContain('503')
  })

  // S-64: a reloaded failed reply has no stored details. At Verbose the part
  // stays away; at Debug it holds the chat ID and the turn ID, and no live fact.
  const TURN = 'turn-63'
  async function reloaded(level: 'verbose' | 'debug'): Promise<void> {
    await arriveAt(level, 'after a reload', failed({ ...BOTH, host: 'openrouter.ai' }, RAW), TURN)
    expectFailedReplyDrawn()
    const row = getMessages(useChatStore.getState().sessionsById[SID]).find((message) => message.status === 'error')
    expect(row?.turnId, 'instrument: the saved turn reached the reloaded row').toBe(TURN)
  }

  it('verbose: after a reload there are no live facts, so no block', async () => {
    await reloaded('verbose')
    expect(blocks()).toHaveLength(0)
    expect(outsideDetails()).not.toContain('503')
  })

  it('debug: after a reload the block holds the chat ID and the turn ID, and nothing else', async () => {
    await reloaded('debug')
    expect(blocks(), 'one technical details block').toHaveLength(1)
    const block = blocks()[0]!
    const body = bodyOf(block)
    const chatLine = new RegExp(`Chat ID\\W+${SID}`, 'i')
    const turnLine = new RegExp(`Turn ID\\W+${TURN}`, 'i')
    expect(body).toMatch(chatLine)
    expect(body).toMatch(turnLine)
    expect(body.replace(chatLine, '').replace(turnLine, '').trim(), 'nothing besides the two ids').toBe('')
    for (const liveFact of ['503', 'HTTP status', 'Request ID', 'req-503-fixture', RAW]) {
      expect(block.textContent, `no live fact after a reload: ${liveFact}`).not.toContain(liveFact)
    }
    expect(outsideDetails()).not.toContain('503')
  })

  // S-64: a line whose ID is not known is left out, never shown empty. A failed
  // reply saved without a turn ID shows the chat ID alone.
  it('debug: a failed reply saved without a turn ID shows the chat ID and no turn line', async () => {
    await arriveAt('debug', 'after a reload', failed({ ...BOTH, host: 'openrouter.ai' }, RAW))
    expectFailedReplyDrawn()
    const row = getMessages(useChatStore.getState().sessionsById[SID]).find((message) => message.status === 'error')
    expect(row?.turnId, 'instrument: the saved reply names no turn').toBeUndefined()
    expect(blocks(), 'one technical details block').toHaveLength(1)
    const block = blocks()[0]!
    expect(within(block).getByTestId('error-detail-ids').textContent).toBe(`Chat ID: ${SID}`)
    expect(block.textContent, 'no turn line, empty or filled').not.toMatch(/turn id/i)
  })
})

describe('a failed reply read from a history page', () => {
  it('is the same error line', async () => {
    // The history endpoint's saved entry has no role and no error code, so no
    // action is asserted on this path.
    const sentence = 'Fixture sentence for a saved failed reply.'
    const saved = entry(1, { id: ENTRY, type: 'system', role: undefined, status: 'error', content: sentence, timestamp: AT })
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(page([saved], { sessionId: SID })), { headers: { 'Content-Type': 'application/json' } })))
    await act(async () => {
      await useChatStore.getState().loadLatestHistory(SID)
    })
    expect(useChatStore.getState().sessionsById[SID]?.history.historyLoaded, 'instrument: the history page was accepted').toBe(true)
    await renderScreen()
    const lines = linesOfType('error')
    expect(lines, 'the saved failed reply is one error line').toHaveLength(1)
    const line = lines[0]!
    expect(errorIcons(line), 'the XCircle icon').toHaveLength(1)
    expect(hiddenTexts(line), 'one visually hidden "Error:" prefix').toEqual(['Error:'])
    expect(withoutLiveRegions(line).startsWith(compactText(`Error:${sentence}`)), 'the prefix, then the sentence').toBe(true)
  })
})
