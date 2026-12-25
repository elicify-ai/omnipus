// Notifications spec §11.1 look rules LK-2 to LK-8 on the chat's own lines,
// #1604: the two Omnipus limits (LK-7), the server connection before and after
// the page stops trying, online and offline, in the chat line and the app-wide
// indicator (LK-8), a failed reply once the chat has carried on (LK-6), and
// the server's Stop line and information line (LK-3, LK-4).
//
// The store, the frames and the chat screen are real; jsdom has no
// ResizeObserver, so the screen draws its plain message list.
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import * as React from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { LLMError, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { parseFrameSafe } from '@/lib/ws'
import { makeBucketMessages, useChatStore } from '@/store/chat'
import { emptySessionState } from '@/store/chat/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useSystemLinesStore } from '@/store/chat/system-lines'
import { LIVE_REGIONS } from '@/test/errorLine'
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
import { AppConnectionBanner, ChatNoticeLines } from './ConnectionStatus'
import { RateLimitIndicator } from './RateLimitIndicator'
import { ChatSystemLines } from './SystemLine'

const SID = 'look-chat'
const AT = '2026-12-25T09:00:00Z'
const UNREACHABLE = "Can't reach the server right now. This page reconnects on its own when it's back."
const OFFLINE = "Your device isn't connected to the internet. This page reconnects on its own when it's back — your messages and your agents' work are kept."
const STOPPED_TRYING = "Can't reach the server, and this page has stopped trying. Check that Omnipus is running, then try again."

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

const failureFrame = (llm: LLMError): ServerFrame => ({ type: 'error', session_id: SID, message: llm.message, payload: { llm_error: llm } })
const failed = (code: LLMError['code'], message: string): LLMError => ({ code, message, retryable: false, message_assembled: true })

/** The text colour class that applies to `node`: its own, else the nearest one up to `root`. */
function colourOf(node: Element, root: Element): string | undefined {
  for (let current: Element | null = node; current; current = current.parentElement) {
    const colour = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/.exec(current.getAttribute('class') ?? '')?.[1]
    if (colour) return colour
    if (current === root) break
  }
  return undefined
}

const signColour = (line: Element) => colourOf(line.querySelector('svg')!, line)
const textColour = (line: Element, text: string) => colourOf(within(line as HTMLElement).getByText(text), line)

/** What a sighted person reads in the sentence element: nothing added after it. */
const drawnSentence = (line: Element, text: string) => within(line as HTMLElement).getByText(text).textContent

const hiddenPrefixes = (line: Element) =>
  Array.from(line.querySelectorAll('.sr-only')).filter((node) => !node.matches(LIVE_REGIONS)).map((node) => node.textContent?.trim())

/** LK-2: elements of the line, outside its link, that draw a frame or a background. */
const framed = (line: Element) =>
  [line, ...line.querySelectorAll('*')]
    .filter((element) => !element.closest('button'))
    .filter((element) => /(^|\s)(border|bg)(-|\[|\s|$)/.test(element.getAttribute('class') ?? ''))

function expectLinkAction(button: HTMLElement): void {
  // LK-5: the existing link-style button, not a framed, filled or ghost one.
  expect(button.className).toContain('underline-offset-4')
  expect(button.className).toContain('hover:underline')
  expect(button.className).not.toMatch(/hover:bg-|(^|\s)border/)
}

/**
 * Watches for `text` being put into a live region from now on, which is what a
 * screen reader speaks. Text that only leaves a region is not spoken. Returns a
 * function that stops the watch and gives what was put in.
 */
function watchAnnouncements(text: string): () => string[] {
  const spoken: string[] = []
  const collect = (records: MutationRecord[]) => {
    for (const record of records) {
      for (const node of record.type === 'characterData' ? [record.target] : Array.from(record.addedNodes)) {
        const own = node instanceof Element ? node : node.parentElement
        const region = own?.closest(LIVE_REGIONS)
        const inside = node instanceof Element ? Array.from(node.querySelectorAll(LIVE_REGIONS)) : []
        for (const element of [...(region ? [node] : []), ...inside]) {
          if (element.textContent?.includes(text)) spoken.push(element.textContent)
        }
      }
    }
  }
  const observer = new MutationObserver(collect)
  observer.observe(document.body, { childList: true, subtree: true, characterData: true })
  return () => {
    collect(observer.takeRecords())
    observer.disconnect()
    return spoken
  }
}

beforeEach(() => {
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useSystemLinesStore.setState({ bySession: {} })
  useConnectionStore.setState({ isConnected: true, liteMode: false, reconnectPhase: null, reconnectAttempt: 0, connectionError: null, connection: null })
  vi.stubGlobal('ResizeObserver', undefined)
  openEmptyChat()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe("Omnipus's own limits (LK-7)", () => {
  it('the hourly model-request limit shows exactly one line: the failed reply', async () => {
    const sentence = "I've reached my limit of model requests for this hour. I can continue in 30 minutes, or you can raise the limit in Settings."
    await act(async () => {
      render(<ChatScreen />)
    })

    receive(
      { type: 'rate_limit', session_id: SID, scope: 'agent', resource: 'llm_call', policy_rule: 'agent_max_llm_calls_per_hour', retry_after_seconds: 1800 },
      failureFrame(failed('agent_request_limit', sentence)),
    )

    const lines = Array.from(document.body.querySelectorAll('[data-line-type]'))
    expect(lines, 'one line').toHaveLength(1)
    expect(lines[0]).toHaveAttribute('data-line-type', 'error')
    expect(lines[0]!.textContent).toContain(sentence)
    expect(screen.queryByRole('button', { name: 'Dismiss rate limit notice' })).toBeNull()
  })

  it('the tool-call limit is an amber warning with dismiss, and grey but still a warning after its countdown', () => {
    vi.useFakeTimers()
    const onDismiss = vi.fn()
    render(<RateLimitIndicator scope="agent" resource="tool_call" policyRule="agent_max_tool_calls_per_minute" retryAfterSeconds={3} onDismiss={onDismiss} />)

    const waiting = screen.getByTestId('rate-limit-line')
    expect(waiting).toHaveAttribute('data-line-type', 'warning')
    expect(signColour(waiting)).toBe('--color-warning')
    expect(colourOf(waiting.querySelector('span')!, waiting), 'muted text').toBe('--color-muted')
    expect(framed(waiting)).toEqual([])
    expect(screen.getByRole('button', { name: 'Dismiss rate limit notice' })).toBeInTheDocument()

    for (let second = 0; second < 4; second += 1) {
      act(() => vi.advanceTimersByTime(1000))
    }

    const cleared = screen.getByTestId('rate-limit-line')
    expect(cleared.textContent).toContain('Retry available — rate limit cleared')
    expect(cleared, 'always a warning line').toHaveAttribute('data-line-type', 'warning')
    expect(hiddenPrefixes(cleared)).toEqual(['Warning:'])
    expect(signColour(cleared)).toBe('--color-muted')
    act(() => vi.advanceTimersByTime(600_000))
    expect(screen.getByTestId('rate-limit-line'), 'stays until dismissed').toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss rate limit notice' }))
    expect(onDismiss).toHaveBeenCalledTimes(1)
  })
})

describe('the server connection, before and after the page stops trying (LK-8)', () => {
  function lose(online: boolean): void {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(AT))
    vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(online)
    useConnectionStore.setState({
      isConnected: false, reconnectPhase: 'reconnecting', disconnectedAt: Date.now(), reconnectedAt: null,
      lastDisconnectDurationMs: null, lastDisconnectWasTerminal: false,
    })
    render(
      <>
        <AppConnectionBanner />
        <ChatNoticeLines />
      </>,
    )
    act(() => vi.advanceTimersByTime(121_000))
  }
  const chatLine = () => screen.getByTestId('connection-status-line')
  const banner = () => screen.getByTestId('connection-loss-banner')

  it('online: amber while reconnecting, then a red line and the same stopped-trying words in both places', () => {
    lose(true)
    expect(drawnSentence(chatLine(), UNREACHABLE)).toBe(UNREACHABLE)
    expect(signColour(chatLine())).toBe('--color-warning')
    expect(textColour(chatLine(), UNREACHABLE)).toBe('--color-muted')
    expectLinkAction(within(chatLine()).getByRole('button', { name: 'Try again' }))

    act(() => useConnectionStore.setState({ reconnectPhase: 'gave_up' }))

    expect(chatLine()).toHaveAttribute('data-line-type', 'error')
    expect(drawnSentence(chatLine(), STOPPED_TRYING)).toBe(STOPPED_TRYING)
    expect(signColour(chatLine())).toBe('--color-error')
    expect(textColour(chatLine(), STOPPED_TRYING)).toBe('--color-secondary')
    expect(framed(chatLine())).toEqual([])
    expectLinkAction(within(chatLine()).getByRole('button', { name: 'Try again' }))
    expect(banner()).toHaveTextContent(STOPPED_TRYING)
  })

  it("offline: after the page stops trying the offline sentence stays, on a red line, in both places", () => {
    lose(false)

    act(() => useConnectionStore.setState({ reconnectPhase: 'gave_up' }))

    expect(chatLine()).toHaveAttribute('data-line-type', 'error')
    expect(drawnSentence(chatLine(), OFFLINE)).toBe(OFFLINE)
    expect(signColour(chatLine())).toBe('--color-error')
    expect(chatLine().textContent).not.toContain('has stopped trying')
    expect(banner()).toHaveTextContent(OFFLINE)
    expect(banner()).not.toHaveTextContent('has stopped trying')
  })
})

describe('a failed reply once the chat has carried on (LK-6)', () => {
  it('turns its sign and text muted and loses its link; the hidden prefix stays', async () => {
    const sentence = 'Fixture sentence for a retired model.'
    await act(async () => {
      render(<ChatScreen />)
    })
    receive(failureFrame(failed('model_retired', sentence)))

    const line = () => screen.getByTestId('failed-reply-line')
    expect(signColour(line())).toBe('--color-error')
    expect(textColour(line(), sentence)).toBe('--color-secondary')
    expectLinkAction(within(line()).getByRole('button', { name: 'Switch model' }))
    const spoken = watchAnnouncements(sentence)

    receive({ type: 'user_message', session_id: SID, id: 'next', content: 'Next question', timestamp: AT })
    await act(async () => {})

    expect(signColour(line())).toBe('--color-muted')
    expect(textColour(line(), sentence)).toBe('--color-muted')
    expect(within(line()).queryAllByRole('button')).toEqual([])
    expect(hiddenPrefixes(line())).toEqual(['Error:'])
    expect(spoken(), 'settling announces nothing new').toEqual([])
  })
})

describe("the server's own lines (LK-3, LK-4)", () => {
  const systemLine = (line_type: 'info' | 'warning', text: string): ServerFrame => ({
    type: 'system_line', session_id: SID, seq: 1,
    line: { line_id: `line-${line_type}`, line_type, text, min_level: 'normal', created_at: AT },
  })

  it('the Stop-did-not-fully-work line has an amber sign and brighter text', () => {
    const text = 'Stop did not fully work: one tool is still running.'
    render(<ChatSystemLines sessionId={SID} />)

    receive(systemLine('warning', text))

    const line = screen.getByText(text).closest('[data-line-type]')!
    expect(signColour(line)).toBe('--color-warning')
    expect(textColour(line, text)).toBe('--color-secondary')
    expect(framed(line)).toEqual([])
  })

  it('an information line has a muted sign and muted text', () => {
    const text = 'Your request is being handled.'
    render(<ChatSystemLines sessionId={SID} />)

    receive(systemLine('info', text))

    const line = screen.getByText(text).closest('[data-line-type]')!
    expect(signColour(line)).toBe('--color-muted')
    expect(textColour(line, text)).toBe('--color-muted')
    expect(framed(line)).toEqual([])
  })
})
