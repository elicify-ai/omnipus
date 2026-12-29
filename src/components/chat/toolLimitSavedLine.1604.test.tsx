// #1604 TASK-T A6–A9 and reload parity; notifications spec §11.1 LK-4/LK-7.
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { memo } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RateLimitFrame } from '@/lib/api/generated/asyncapi-types'
import type { Message } from '@/lib/api/generated/openapi-types'
import { rateLimitLabel } from '@/lib/system-line-adapter'
import { useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { entry, expectValidFrame, expectValidPage, page, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { RateLimitIndicator } from './RateLimitIndicator'
import { VirtualSystemMessageRow } from './SystemMessageRows'

const SID = 'tool-limit-1604-chat'
const OLDER_EXEC = 'tool-limit:older-exec'
const NEWER_EXEC = 'tool-limit:newer-exec'
const OTHER_TOOL = 'tool-limit:read-file'
const EXEC_TEXT = 'Tool call rate limited (exec)'
const READ_TEXT = 'Tool call rate limited (read_file)'

function savedWarning(rank: number, id: string, text: string): Message {
  return entry(rank, {
    id, type: 'system', role: 'system', agent_id: '', content: text, system_subtype: 'system_line',
    system_line: { line_id: id, line_type: 'warning', min_level: 'normal', text, created_at: STAMP },
  })
}

// Mount the actual rendered rows; only the HTTP transport and clock are stubbed.
function ChatRows({
  store = useChatStore, SavedRow = VirtualSystemMessageRow, LiveRow = RateLimitIndicator,
}: {
  store?: typeof useChatStore
  SavedRow?: typeof VirtualSystemMessageRow
  LiveRow?: typeof RateLimitIndicator
}) {
  const messages = store((state) => state.messages)
  const notice = store((state) => state.rateLimitEvent)
  const dismiss = store((state) => state.clearRateLimitEvent)
  return <section aria-label="Chat lines">
    {messages.map((message) => <SavedRow key={message.id} message={message} />)}
    {notice && <LiveRow {...notice} onDismiss={dismiss} />}
  </section>
}

function startFreshChatState() {
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useSessionStore.getState().setActiveSession(SID, 'mia')
  })
}

async function readLatestHistoryFrom(store: typeof useChatStore, sources: Message[]) {
  const history = page(sources, { sessionId: SID })
  expectValidPage(history, sources.map((source) => source.history_position!), sources.length)
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    if (url.pathname !== `/api/v1/sessions/${SID}/messages`) throw new Error(`Unexpected history request: ${url.pathname}`)
    return new Response(JSON.stringify(history), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await act(async () => { await store.getState().loadLatestHistory(SID) })
  expect(fetchHistory, 'real latest history read').toHaveBeenCalledTimes(1)
  const state = store.getState()
  expect(state.sessionsById[SID]?.history.historyLoaded, 'history committed').toBe(true)
  expect(state.messages.map((message) => message.id), 'the store holds all saved rows even when one is hidden').toEqual(sources.map((source) => source.id))
}

const readLatestHistory = (...sources: Message[]) => readLatestHistoryFrom(useChatStore, sources)

function showLiveExecNotice(retryAfterSeconds = 30) {
  const frame: RateLimitFrame = {
    type: 'rate_limit', session_id: SID, scope: 'agent', resource: 'tool_call',
    policy_rule: 'tool-budget-fixture', retry_after_seconds: retryAfterSeconds, tool: 'exec',
  }
  expectValidFrame(frame)
  act(() => { useChatStore.getState().handleFrame(frame) })
}

function savedRow(rendered: HTMLElement, id: string) {
  return rendered.querySelector<HTMLElement>(`[data-line-id="${id}"]`)
}

function visibleExecCopies() {
  // The announcement repeats the message for screen readers, not on screen.
  return within(screen.getByRole('region', { name: 'Chat lines' })).queryAllByText(
    /^Tool call rate limited \(exec\)(?: — Retry in .+)?$/,
    { ignore: '.sr-only, .sr-only *' },
  )
}

function liveSentence() {
  const row = screen.getByTestId('rate-limit-line')
  expect(row).toBeVisible()
  const copy = within(row).getByText(/ — Retry in \d+s$/)
  expect(copy).toBeVisible()
  return copy.textContent!.trim().replace(/ — Retry in \d+s$/, '')
}

function textColour(sentence: HTMLElement, row: HTMLElement) {
  for (let node: HTMLElement | null = sentence; node && row.contains(node); node = node.parentElement) {
    const token = /(?:^|\s)text-\[var\((--color-[a-z-]+)\)\](?=\s|$)/.exec(node.className)?.[1]
    if (token) return token
  }
  return undefined
}

const originalPreferences = useChatPreferencesStore.getState()

beforeEach(() => {
  vi.useFakeTimers()
  useChatPreferencesStore.setState({ detailLevel: 'normal' })
  startFreshChatState()
})

afterEach(() => {
  cleanup()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(originalPreferences, true)
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('saved tool-call limit warning', () => {
  it('history alone shows one muted warning without a model provider error', async () => {
    const { container } = render(<ChatRows />)
    await readLatestHistory(savedWarning(1, NEWER_EXEC, EXEC_TEXT))

    const row = savedRow(container, NEWER_EXEC)!
    expect(row).toBeVisible()
    expect(row).toHaveAttribute('data-line-type', 'warning')
    const sentence = within(row).getByText(EXEC_TEXT, { exact: true })
    expect(textColour(sentence, row), 'the sentence is muted, not just its sign').toBe('--color-muted')
    expect(visibleExecCopies()).toEqual([sentence])
    expect(container.querySelector('[data-line-type="error"]')).toBeNull()
    expect(screen.queryByText(/model provider/i)).not.toBeInTheDocument()
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
  })

  it('a refetch shows one live copy and dismissing it uncovers one saved copy', async () => {
    const { container } = render(<ChatRows />)
    await readLatestHistory()
    showLiveExecNotice()
    expect(liveSentence()).toBe(EXEC_TEXT)

    await readLatestHistory(savedWarning(1, NEWER_EXEC, EXEC_TEXT))
    const live = screen.getByTestId('rate-limit-line')
    expect(visibleExecCopies()).toHaveLength(1)
    expect(live).toContainElement(visibleExecCopies()[0]!)
    expect(savedRow(container, NEWER_EXEC)).toBeNull()

    fireEvent.click(within(live).getByRole('button', { name: 'Dismiss rate limit notice' }))
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
    const saved = savedRow(container, NEWER_EXEC)!
    expect(saved).toBeVisible()
    expect(visibleExecCopies()).toEqual([within(saved).getByText(EXEC_TEXT, { exact: true })])
  })

  it('hides only the newest matching exec row, preserving earlier exec and other tools', async () => {
    const { container } = render(<ChatRows />)
    await readLatestHistory()
    showLiveExecNotice()
    await readLatestHistory(
      savedWarning(1, OLDER_EXEC, EXEC_TEXT),
      savedWarning(2, NEWER_EXEC, EXEC_TEXT),
      savedWarning(3, OTHER_TOOL, READ_TEXT),
    )

    const older = savedRow(container, OLDER_EXEC)!
    const other = savedRow(container, OTHER_TOOL)!
    expect(older).toBeVisible()
    expect(other).toBeVisible()
    expect(within(older).getByText(EXEC_TEXT, { exact: true })).toBeVisible()
    expect(within(other).getByText(READ_TEXT, { exact: true })).toBeVisible()
    expect(liveSentence()).toBe(EXEC_TEXT)
    expect(savedRow(container, NEWER_EXEC)).toBeNull()
    expect(visibleExecCopies()).toHaveLength(2)
  })

  it('the real live label keeps the tool name when present and has no placeholder otherwise', () => {
    expect(rateLimitLabel('tool_call', 'exec')).toBe('Tool call rate limited (exec)')
    expect(rateLimitLabel('tool_call')).toBe('Tool call rate limited')
  })

  it('after reload the single saved sentence matches the single live sentence without its countdown', async () => {
    const livePage = render(<ChatRows />)
    showLiveExecNotice()
    expect(visibleExecCopies()).toHaveLength(1)
    const before = liveSentence()
    expect(before).toBe(EXEC_TEXT)
    livePage.unmount()

    // A reload starts new store modules and real rows bound to those modules.
    // Only the addressed history read is replayed; no live frame is sent again.
    vi.resetModules()
    const { useChatStore: freshChat } = await import('@/store/chat')
    const { useSessionStore: freshSession } = await import('@/store/session')
    const { VirtualSystemMessageRow: FreshSavedRow } = await import('./SystemMessageRows')
    const { RateLimitIndicator: FreshLiveRow } = await import('./RateLimitIndicator')
    expect(freshChat, 'reload uses a different store instance').not.toBe(useChatStore)
    act(() => { freshSession.getState().setActiveSession(SID, 'mia') })
    expect(freshChat.getState().rateLimitEvent).toBeNull()
    expect(freshChat.getState().messages).toEqual([])
    const reloaded = render(<ChatRows store={freshChat} SavedRow={FreshSavedRow} LiveRow={FreshLiveRow} />)
    await readLatestHistoryFrom(freshChat, [savedWarning(1, NEWER_EXEC, EXEC_TEXT)])
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
    const row = savedRow(reloaded.container, NEWER_EXEC)!
    expect(row).toBeVisible()
    const after = within(row).getByText(EXEC_TEXT, { exact: true })
    expect(visibleExecCopies()).toEqual([after])
    expect(after.textContent).toBe(before)
  })
})

// LK-7: one live notice suppresses its own saved copy, not an earlier denial.
describe('saved tool-call warning identity', () => {
  it('keeps an earlier exec line visible when a new live notice appears', async () => {
    const { container } = render(<ChatRows />)
    await readLatestHistory(savedWarning(1, OLDER_EXEC, EXEC_TEXT))
    const earlier = savedRow(container, OLDER_EXEC)!
    expect(earlier).toBeVisible()

    showLiveExecNotice()

    expect(liveSentence()).toBe(EXEC_TEXT)
    expect(savedRow(container, OLDER_EXEC)).toBeVisible()
    expect(savedRow(container, NEWER_EXEC)).toBeNull()
    expect(visibleExecCopies()).toHaveLength(2)
  })

  it('a history refetch hides only the new copy and Dismiss shows both saved lines', async () => {
    const { container } = render(<ChatRows />)
    const earlier = savedWarning(1, OLDER_EXEC, EXEC_TEXT)
    await readLatestHistory(earlier)
    showLiveExecNotice()
    expect(savedRow(container, OLDER_EXEC)).toBeVisible()
    expect(liveSentence()).toBe(EXEC_TEXT)

    await readLatestHistory(earlier, savedWarning(2, NEWER_EXEC, EXEC_TEXT))
    expect(savedRow(container, OLDER_EXEC)).toBeVisible()
    expect(savedRow(container, NEWER_EXEC)).toBeNull()
    expect(liveSentence()).toBe(EXEC_TEXT)
    expect(visibleExecCopies()).toHaveLength(2)

    fireEvent.click(within(screen.getByTestId('rate-limit-line')).getByRole('button', { name: 'Dismiss rate limit notice' }))
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
    expect(savedRow(container, OLDER_EXEC)).toBeVisible()
    expect(savedRow(container, NEWER_EXEC)).toBeVisible()
    expect(visibleExecCopies()).toHaveLength(2)
  })

  it('a repeated exec denial in the same turn keeps its saved copy hidden', async () => {
    const { container } = render(<ChatRows />)
    showLiveExecNotice()
    await readLatestHistory(savedWarning(1, OLDER_EXEC, EXEC_TEXT))
    expect(savedRow(container, OLDER_EXEC)).toBeNull()
    expect(liveSentence()).toBe(EXEC_TEXT)

    showLiveExecNotice(20)

    expect(within(screen.getByTestId('rate-limit-line')).getByText(`${EXEC_TEXT} — Retry in 20s`)).toBeVisible()
    expect(savedRow(container, OLDER_EXEC)).toBeNull()
    expect(visibleExecCopies()).toHaveLength(1)
  })

  it('an exec denial after a new message leaves the previous turn’s copy visible', async () => {
    const { container } = render(<ChatRows />)
    showLiveExecNotice()
    await readLatestHistory(savedWarning(1, OLDER_EXEC, EXEC_TEXT))
    expect(savedRow(container, OLDER_EXEC)).toBeNull()
    expect(liveSentence()).toBe(EXEC_TEXT)

    const connectionBefore = useConnectionStore.getState()
    const send = vi.fn().mockReturnValue(true)
    const content = 'Try this again with the next file.'
    const userId = 'tool-limit-t11-follow-up'
    try {
      act(() => {
        useConnectionStore.setState({
          connection: { send } as unknown as typeof connectionBefore.connection,
          isConnected: true,
        })
        useChatStore.getState().sendMessage(content, { clientMessageId: userId })
      })
      expect(send.mock.calls).toEqual([[expect.objectContaining({ type: 'message', session_id: SID, content, client_message_id: userId })]])
      const messages = useChatStore.getState().messages
      const earlier = messages.findIndex((message) => message.id === OLDER_EXEC)
      expect(earlier).toBeGreaterThanOrEqual(0)
      expect(messages.slice(earlier + 1).filter((message) => message.role === 'user')).toEqual([
        expect.objectContaining({ id: userId, content }),
      ])

      showLiveExecNotice(20)

      expect(within(screen.getByTestId('rate-limit-line')).getByText(`${EXEC_TEXT} — Retry in 20s`)).toBeVisible()
      expect(savedRow(container, OLDER_EXEC)).toBeVisible()
      expect(visibleExecCopies()).toHaveLength(2)
    } finally {
      act(() => { useConnectionStore.setState(connectionBefore, true) })
    }
  })

  it('Dismiss reveals an isolated saved row without a parent redraw', async () => {
    showLiveExecNotice()
    await readLatestHistory(savedWarning(1, NEWER_EXEC, EXEC_TEXT))
    const message = useChatStore.getState().messages[0]!
    const parentRendered = vi.fn()
    const StableRowParent = memo(function StableRowParent() {
      parentRendered()
      return <VirtualSystemMessageRow message={message} />
    })
    function LiveNotice() {
      const notice = useChatStore((state) => state.rateLimitEvent)
      const dismiss = useChatStore((state) => state.clearRateLimitEvent)
      return notice ? <RateLimitIndicator {...notice} onDismiss={dismiss} /> : null
    }
    const { container } = render(<section aria-label="Chat lines"><StableRowParent /><LiveNotice /></section>)
    expect(liveSentence()).toBe(EXEC_TEXT)
    expect(savedRow(container, NEWER_EXEC)).toBeNull()
    const initialParentRenders = parentRendered.mock.calls.length
    expect(initialParentRenders).toBeGreaterThan(0)

    fireEvent.click(within(screen.getByTestId('rate-limit-line')).getByRole('button', { name: 'Dismiss rate limit notice' }))

    expect(parentRendered).toHaveBeenCalledTimes(initialParentRenders)
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
    const saved = savedRow(container, NEWER_EXEC)!
    expect(saved).toBeVisible()
    expect(visibleExecCopies()).toEqual([within(saved).getByText(EXEC_TEXT, { exact: true })])
  })
})
