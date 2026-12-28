// Chat events reload the shared chat list. Rules: the first event reloads it at
// once and everything within the next second shares one more reload; an approval
// does not wait for that shared one. A reload that is still running is never
// cancelled, and an event during it brings exactly one more. Only fetch and the
// clock are replaced: the frame handler, the query client and the paged read
// are real.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryObserver } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import type { Session } from '@/lib/api'
import { sessionsQueryOptions } from '@/lib/sessionQueries'
import type { ServerFrame } from '@/lib/ws'
import { useSessionStore } from '@/store/session'
import { useChatStore } from './store'

const SID = 'list-refresh-session'
const FIRST_PAGE = '/api/v1/sessions?limit=200'
const SECOND_PAGE = '/api/v1/sessions?limit=200&offset=200'

let requests: string[]
let signals: AbortSignal[]
let running: number
let mostRunning: number
let pageTimeMs: number
let unsubscribe: () => void
let serverTitle: string
let serverNeedsAttention: boolean

const reloads = () => requests.filter((url) => url === FIRST_PAGE).length
const shownMarks = () => queryClient.getQueryData<Session[]>(['sessions'])?.map((session) => session.needs_attention)
const shownTitles = () => queryClient.getQueryData<Session[]>(['sessions'])?.map((session) => session.title)
const finishedReads = () => queryClient.getQueryState(['sessions'])?.dataUpdateCount ?? 0

function chat(title: string) {
  return {
    id: 'chat-1', agent_id: 'mia', title, type: 'chat', status: 'active',
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    needs_attention: serverNeedsAttention, channel: 'webchat', stats: {
      tokens_in: 0, tokens_out: 0, tokens_total: 0, cost: 0, tool_calls: 0, message_count: 1,
    }, partitions: [], agent_ids: ['mia'],
  }
}

function helperChanged(i: number): ServerFrame {
  return {
    type: 'subagent_state', span_id: `span-${i}`, state: 'running',
    created_at: '2026-12-27T08:00:00.000Z', session_id: SID,
  } as ServerFrame
}

const approvalClosed = {
  type: 'tool_approval_resolved', approval_id: 'approval-1', state: 'approved', session_id: SID,
} as unknown as ServerFrame

const approvalOpened = {
  type: 'tool_approval_required', approval_id: 'approval-1', tool_call_id: 'call-1', tool_name: 'bash',
  args: { command: 'ls' }, agent_id: 'mia', session_id: SID, turn_id: 'turn-1', expires_in_ms: 30_000,
  offered_actions: ['allow_once', 'allow_for', 'deny', 'cancel'], allow_durations: ['1h', '3h', '1d'],
} as unknown as ServerFrame

const chatEvent = (frame: ServerFrame) => useChatStore.getState().handleFrame(frame)

function openList(): void {
  unsubscribe = new QueryObserver(queryClient, sessionsQueryOptions).subscribe(() => {})
}

beforeEach(() => {
  vi.useFakeTimers()
  queryClient.clear()
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'mia', activeAgentType: null })
  useChatStore.setState({ sessionsById: {}, messages: [], isStreaming: false, isReplaying: false })
  requests = []
  signals = []
  running = 0
  mostRunning = 0
  pageTimeMs = 5
  serverTitle = 'before'
  serverNeedsAttention = false
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input)
    if (url !== FIRST_PAGE && url !== SECOND_PAGE) throw new Error(`Unexpected request: ${url}`)
    requests.push(url)
    if (init?.signal) signals.push(init.signal)
    running += 1
    mostRunning = Math.max(mostRunning, running)
    // The server lists the chats when the request reaches it, not when it answers.
    const listed = [chat(serverTitle)]
    await new Promise((resolve) => setTimeout(resolve, pageTimeMs))
    running -= 1
    const page = url === FIRST_PAGE ? { sessions: listed, next_cursor: '200' } : { sessions: [] }
    return new Response(JSON.stringify(page), { status: 200, headers: { 'Content-Type': 'application/json' } })
  }))
})

afterEach(async () => {
  // Lets a refresh that is still planned finish before the clock is given back.
  await vi.advanceTimersByTimeAsync(60_000)
  unsubscribe()
  queryClient.clear()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('chat events and the shared chat list', () => {
  it('10 events within one second cost two reloads, and the last state is shown', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    expect(reloads()).toBe(1)

    for (let i = 1; i <= 10; i++) {
      serverTitle = `after event ${i}`
      chatEvent(helperChanged(i))
      await vi.advanceTimersByTimeAsync(90)
      if (i === 1) {
        expect(reloads(), 'the first event reloads at once').toBe(2)
        expect(shownTitles()).toEqual(['after event 1'])
      }
    }
    expect(reloads(), '900 ms after the first event the others still wait').toBe(2)

    await vi.advanceTimersByTimeAsync(10_000)
    expect(reloads()).toBe(3)
    expect(shownTitles()).toEqual(['after event 10'])
  })

  it('10 events within one second, one of them an approval, cost three reloads: the approval does not wait', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    for (let i = 1; i <= 10; i++) {
      serverTitle = `after event ${i}`
      chatEvent(i === 5 ? approvalClosed : helperChanged(i))
      await vi.advanceTimersByTimeAsync(90)
      if (i === 4) expect(shownTitles()).toEqual(['after event 1'])
      if (i === 5) expect(shownTitles()).toEqual(['after event 5'])
    }
    await vi.advanceTimersByTimeAsync(10_000)
    expect(shownTitles()).toEqual(['after event 10'])
    expect(reloads() - 1, 'reloads after the opening read').toBe(3)
  })

  it('a single event costs one reload', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    chatEvent(approvalClosed)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(reloads()).toBe(2)
  })

  it('an event that waits for the shared reload marks the list stale at once', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(100)
    expect(queryClient.getQueryState(['sessions'])?.isInvalidated).toBe(false)
    chatEvent(helperChanged(2))
    expect(queryClient.getQueryState(['sessions'])?.isInvalidated).toBe(true)
    expect(reloads()).toBe(2)
  })

  it('a second without an event ends the burst: the next event reloads at once again', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(1_000)
    chatEvent(helperChanged(2))
    await vi.advanceTimersByTimeAsync(0)
    expect(reloads()).toBe(3)
  })

  it.each([
    ['a later read', true],
    ['the very first read', false],
  ])('an event during %s lets it finish and brings exactly one more', async (_name, listAlreadyRead) => {
    if (listAlreadyRead) {
      openList()
      await vi.advanceTimersByTimeAsync(100)
      pageTimeMs = 2_000
      void queryClient.refetchQueries({ queryKey: ['sessions'] })
    } else {
      pageTimeMs = 2_000
      openList()
    }
    const before = reloads()
    const finishedBefore = finishedReads()

    await vi.advanceTimersByTimeAsync(500)
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(3_400)
    expect(reloads(), 'the read still runs, so nothing else starts').toBe(before)

    await vi.advanceTimersByTimeAsync(200)
    expect(finishedReads() - finishedBefore, 'the read finished').toBe(1)
    expect(reloads(), 'one more read started right after it').toBe(before + 1)

    await vi.advanceTimersByTimeAsync(20_000)
    expect(reloads()).toBe(before + 1)
    expect(finishedReads() - finishedBefore).toBe(2)
    expect(signals.some((signal) => signal.aborted)).toBe(false)
  })

  it('approvals during a read share one more, which starts as soon as that read ends', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    pageTimeMs = 150
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(100)
    serverTitle = 'approval closed'
    chatEvent(approvalClosed)
    chatEvent(approvalClosed)
    await vi.advanceTimersByTimeAsync(190)
    expect(reloads(), 'the read still runs, so nothing else starts').toBe(2)
    await vi.advanceTimersByTimeAsync(20)
    expect(reloads(), 'the read ended after 300 ms, long before the second is over').toBe(3)
    await vi.advanceTimersByTimeAsync(310)
    expect(shownTitles()).toEqual(['approval closed'])
    await vi.advanceTimersByTimeAsync(20_000)
    expect(reloads()).toBe(3)
    expect(mostRunning).toBe(1)
    expect(signals.some((signal) => signal.aborted)).toBe(false)
  })

  it('events that never stop still let every slow read finish, one at a time', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    pageTimeMs = 1_500
    for (let i = 0; i < 40; i++) {
      chatEvent(i % 2 ? approvalClosed : helperChanged(i))
      await vi.advanceTimersByTimeAsync(500)
    }
    expect(finishedReads(), '20 seconds are enough for several 3-second reads').toBeGreaterThanOrEqual(5)
    expect(mostRunning).toBe(1)
    expect(signals.some((signal) => signal.aborted)).toBe(false)
  })

  it.each([
    ['opens', approvalOpened, true],
    ['closes', approvalClosed, false],
  ])('an approval that %s in the middle of a burst changes the attention mark at once', async (_name, frame, marked) => {
    serverNeedsAttention = !marked
    openList()
    await vi.advanceTimersByTimeAsync(100)
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(100)
    expect(shownMarks()).toEqual([!marked])

    serverNeedsAttention = marked
    chatEvent(frame)
    await vi.advanceTimersByTimeAsync(20)
    expect(shownMarks(), '120 ms into the burst, long before its second is over').toEqual([marked])
    expect(reloads()).toBe(3)
  })
})

// Search, usage and the open helper lists are kept under the same first key
// part, but they are lists of their own.
describe('chat events and the other lists of chats', () => {
  const SEARCH = ['sessions', 'flat']
  let searchReads: { release: (rows: string) => void; signal: AbortSignal }[]
  let closeSearch: () => void
  const searchRows = () => queryClient.getQueryData<string>(SEARCH)

  beforeEach(() => {
    searchReads = []
    closeSearch = new QueryObserver(queryClient, {
      queryKey: SEARCH,
      queryFn: ({ signal }) => new Promise<string>((release) => { searchReads.push({ release, signal }) }),
      staleTime: Infinity,
      retry: false,
    }).subscribe(() => {})
  })

  afterEach(() => {
    closeSearch()
    for (const read of searchReads) read.release('late')
  })

  it('a search that never answers does not hold up the attention mark', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    expect(searchReads, 'the search still waits for its answer').toHaveLength(1)
    serverNeedsAttention = true
    chatEvent(approvalOpened)
    await vi.advanceTimersByTimeAsync(20)
    expect(shownMarks()).toEqual([true])
  })

  it('a search read before the events is finished, not cancelled, and read once more', async () => {
    openList()
    await vi.advanceTimersByTimeAsync(100)
    for (let i = 1; i <= 5; i++) {
      chatEvent(helperChanged(i))
      await vi.advanceTimersByTimeAsync(1_000)
    }
    expect(searchReads).toHaveLength(1)
    searchReads[0].release('before the events')
    await vi.advanceTimersByTimeAsync(0)
    expect(searchRows()).toBe('before the events')
    expect(searchReads).toHaveLength(2)
    expect(searchReads[0].signal.aborted).toBe(false)
    searchReads[1].release('after the events')
    await vi.advanceTimersByTimeAsync(5_000)
    expect(searchRows()).toBe('after the events')
    expect(searchReads).toHaveLength(2)
  })

  it('an idle search is read again once per reload of the shared list', async () => {
    openList()
    searchReads[0].release('before')
    await vi.advanceTimersByTimeAsync(100)
    chatEvent(helperChanged(1))
    await vi.advanceTimersByTimeAsync(0)
    expect(searchReads).toHaveLength(2)
  })
})
