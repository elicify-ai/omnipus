// message-order-late-pages.test.ts — #1772, store level: message order,
// error and Retry behaviour when a history page arrives after the reader's
// edges have moved on.
//
// Oracles: issue #1772's acceptance rows (reproduced in the assertions below).
// Every expected value is derived from the fixture construction and those
// rows, never from running the store: a synthetic 604-entry conversation
// (labels 1..604 in chat order), pages of at most 100 entries, and the exact
// position lists the reader must hold after each arrival.
//
// Fault shape under test: a page read with one boundary is joined after a
// "latest" read has already moved that boundary, so the late page lands behind
// the newest messages and every later page continues from the wrong edge.
// Expected behaviour: a page is joined only when it still connects to the
// current edge; an overtaken page never shows an error; Retry asks from the
// current edge; the "Retry n failed" number counts failed attempts in a row.
//
// What is real: the chat store's history slice, fetchSessionMessages →
// parseWireMessageList → the real wire adapter, the real React Query client.
// What is stubbed: the HTTP edge only ('@/lib/api/http' request), answering
// held-back pages from the fixtures; delivery of a matching page can be
// deferred and released by the test, which is how arrival order is controlled.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from './store'
import { useSessionStore } from '@/store/session'
import { useConnectionStore } from '@/store/connection'
import { queryClient } from '@/lib/queryClient'
import { wireHistoryPage, type FixtureHistoryPage } from '../../../tests/chat-history-paging/legacy-wire'
import { seedCanonicalSession } from '../../../tests/unit/fixtures/canonical-session'
import { abortHistoryReads } from './history'

// The ONLY stub: the HTTP edge (GET /sessions/{id}/messages answers here).
// fetchSessionMessages and rawToMessage stay real, so the wire fixtures below
// go through the actual adapter.
const requestMock = vi.hoisted(() => vi.fn())

vi.mock('@/lib/api/http', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/http')>()
  return {
    ...actual,
    request: requestMock,
  }
})

const SID = 'sess-order-late-pages'
const AGENT = 'jim'
const TOTAL = 604
const PAGE = 100
// The exact latest window the fixture serves: the last 100 saved entries.
const LATEST_FIRST = TOTAL - PAGE + 1 // 505

// ── Position encoding: readable, validator-shaped positions ──────────────────
// hp1_ + a 4-digit label + filler to the 43-char body the contract's position
// shape uses, so labelOf() decodes an expected chat rank straight back out.
const pos = (label: number): string => `hp1_${String(label).padStart(4, '0')}${'a'.repeat(39)}`
const labelOf = (position: string): number => Number(position.slice(4, 8))
const labelList = (positions: readonly string[]): number[] => positions.map(labelOf)
/** The fixture's chat order restricted to a window: [from..to], 1-based labels. */
const chatOrder = (from: number, to: number): number[] => Array.from({ length: to - from + 1 }, (_, i) => from + i)

function rawEntry(label: number): Record<string, unknown> {
  return {
    id: `m-${String(label).padStart(4, '0')}`,
    role: label % 2 === 1 ? 'user' : 'assistant',
    content: `synthetic line ${label}`,
    timestamp: '2026-12-26T00:00:00Z',
    agent_id: AGENT,
    status: 'ok',
  }
}
const ALL = Array.from({ length: TOTAL }, (_, i) => ({ ...rawEntry(i + 1), history_position: pos(i + 1) }))
const entryAt = (label: number): Record<string, unknown> => ALL[label - 1]!

// ── Page builder: schema-valid envelopes through the shared fixture helper ────
function pageOf(
  kind: 'latest' | 'older' | 'newer' | 'window_refresh',
  labels: readonly number[],
  opts: { earlier: boolean; later: boolean },
): FixtureHistoryPage {
  return wireHistoryPage(SID, labels.map(label => entryAt(label)), labels.length, {
    earlier: opts.earlier, later: opts.later, info: { mode: kind },
  })
}
/** latest = the last 100 saved entries; earlier ones exist, nothing later. */
const latestPage = (): FixtureHistoryPage => pageOf('latest', chatOrder(LATEST_FIRST, TOTAL), { earlier: true, later: false })
/** older = up to 100 entries strictly older than the given boundary label. */
function olderPage(beforeLabel: number): FixtureHistoryPage {
  const start = Math.max(1, beforeLabel - PAGE)
  const labels = chatOrder(start, beforeLabel - 1)
  return pageOf('older', labels, { earlier: start > 1, later: true })
}
/** newer = up to 100 entries strictly newer than the given boundary label. */
function newerPage(afterLabel: number): FixtureHistoryPage {
  const end = Math.min(TOTAL, afterLabel + PAGE)
  const labels = chatOrder(afterLabel + 1, end)
  return pageOf('newer', labels, { earlier: labels.length > 0, later: end < TOTAL })
}
/** refresh = the saved reader interval, walked in pages of 100, oldest last. */
function refreshPage(range: { start: number; end: number }, beforeLabel?: number): FixtureHistoryPage {
  const end = beforeLabel === undefined ? range.end : beforeLabel - 1
  const start = Math.max(range.start, end - PAGE + 1)
  return pageOf('window_refresh', chatOrder(start, end), { earlier: start > range.start, later: false })
}

// ── Delivery harness: answers now, or parks a matching answer for later ──────
type ParsedQuery = { before?: string; after?: string; windowStart?: string; windowEnd?: string }
type ParkedHold = {
  match: (query: ParsedQuery) => boolean
  parked?: { resolve: (page: FixtureHistoryPage) => void; query: ParsedQuery } | undefined
  arrive?: (() => void) | undefined
  deliver: () => void
}
let holds: ParkedHold[]
let issuedQueries: { kind: string; before?: string; after?: string }[]
let failNextNewer: boolean

function parseQuery(path: string): ParsedQuery & { kind: string } {
  const url = new URL(String(path), 'https://harness.invalid')
  const get = (key: string) => url.searchParams.get(key) ?? undefined
  const before = get('before'), after = get('after'), windowStart = get('window_start')
  // A refresh continuation carries window_start AND before: the refresh
  // classification must win over the plain older read.
  const kind = after !== undefined ? 'newer' : windowStart !== undefined ? 'refresh' : before !== undefined ? 'older' : 'latest'
  return { kind, before, after, windowStart, windowEnd: get('window_end') }
}
function labelOfPositionParam(value: string | undefined): number {
  expect(value, 'boundary position parameter is a fixture position').toMatch(/^hp1_/)
  return labelOf(value!)
}
function answerFor(query: ParsedQuery): FixtureHistoryPage {
  if (query.after !== undefined) return newerPage(labelOfPositionParam(query.after))
  if (query.windowStart !== undefined && query.windowEnd !== undefined) {
    return refreshPage({ start: labelOfPositionParam(query.windowStart), end: labelOfPositionParam(query.windowEnd) },
      query.before === undefined ? undefined : labelOfPositionParam(query.before))
  }
  if (query.before !== undefined) return olderPage(labelOfPositionParam(query.before))
  return latestPage()
}

beforeEach(() => {
  holds = []
  issuedQueries = []
  failNextNewer = false
  requestMock.mockReset()
  requestMock.mockImplementation(async (path: string) => {
    const query = parseQuery(String(path))
    issuedQueries.push({ kind: query.kind, before: query.before, after: query.after })
    const hold = holds.find(candidate => !candidate.parked && candidate.match(query))
    if (hold) {
      hold.arrive?.()
      return new Promise<FixtureHistoryPage>(resolve => { hold.parked = { resolve, query } })
    }
    if (query.kind === 'newer' && failNextNewer) {
      failNextNewer = false
      throw new Error('upstream 500')
    }
    return answerFor(query)
  })
  queryClient.removeQueries()
  seedCanonicalSession(SID, AGENT)
  abortHistoryReads(SID)
  useSessionStore.setState({ activeSessionId: SID, activeAgentId: AGENT, activeAgentType: null })
  useChatStore.setState({ sessionsById: {}, messages: [], messagesById: {} } as never)
  useConnectionStore.setState({ connection: { send: () => true, close: () => {} } as never, isConnected: true } as never)
})

afterEach(() => {
  abortHistoryReads(SID)
  queryClient.removeQueries()
  vi.restoreAllMocks()
})

// ── Readers over the store (foreground mirrors the active bucket) ────────────
const store = () => useChatStore.getState()
const bucket = () => {
  const b = store().sessionsById[SID]
  expect(b, 'the session bucket exists after a read').toBeTruthy()
  return b!
}
/** The exact reader order as fixture labels — the chat-order oracle. */
const readerOrder = (): number[] => labelList(bucket().history.readerPositions)
const boundaries = () => ({
  older: bucket().history.olderBoundary ? labelOf(bucket().history.olderBoundary!) : null,
  newer: bucket().history.newerBoundary ? labelOf(bucket().history.newerBoundary!) : null,
})
const newerRequest = () => bucket().history.requests.newer
const holdsLater = () => bucket().history.hasLater === true
const hasEarlier = () => bucket().history.hasEarlier === true
/** Park the next matching answer until the test delivers it. Delivery also
 * retires the hold: a later read of the same kind must be answered at once. */
function holdNext(match: ParkedHold['match']): { requested: Promise<void>; deliver: () => void } {
  const hold: ParkedHold = {
    match,
    deliver: () => {
      const parked = hold.parked
      expect(parked, 'the held read was requested before it is delivered').toBeTruthy()
      hold.parked = undefined
      holds = holds.filter(candidate => candidate !== hold)
      parked!.resolve(answerFor(parked!.query))
    },
  }
  hold.arrive = () => { /* replaced below */ }
  const requested = new Promise<void>(done => { hold.arrive = done })
  holds.push(hold)
  return { requested, deliver: () => hold.deliver() }
}

// ── Journeys — the store calls in the order the viewport fires them ──────────
async function openChat(): Promise<void> {
  await store().loadLatestHistory(SID, { limit: PAGE, min_rows: 20 })
}
/** The reader walks up: older fills until the first message is loaded. */
async function scrollToTop(): Promise<void> {
  while (hasEarlier()) await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
}
/** The live tail: a message is sent while a read is in flight (the send path
 * mints the pending row and hands the frame to the stubbed connection). */
function sendLiveMessage(content: string): string {
  const sent: unknown[] = []
  useConnectionStore.setState({
    connection: { send: (frame: unknown) => { sent.push(frame); return true }, close: () => {} } as never,
    isConnected: true,
  } as never)
  store().sendMessage(content)
  const clientMessageId = (sent[0] as { client_message_id?: string } | undefined)?.client_message_id
  expect(clientMessageId, 'the send carried a client_message_id').toBeTruthy()
  return clientMessageId!
}

// ── Shared assertions ─────────────────────────────────────────────────────────
/** chat order, nothing doubled, no gap inside the loaded part.
 * Live tail rows (no historyPosition) are allowed to trail the loaded part. */
function expectChatOrder(expectedWindow: number[]): void {
  expect(readerOrder()).toEqual(expectedWindow)
  expect(new Set(readerOrder()).size, 'no doubled position').toBe(readerOrder().length)
  const ids = bucket().messageOrder.filter(id => bucket().messagesById[id]?.historyPosition)
  expect(ids, 'the drawn order of loaded rows equals the reader order').toEqual(expectedWindow.map(label => `m-${String(label).padStart(4, '0')}`))
}
/** The window is the unbroken label range between its own claimed edges:
 * nothing lost, nothing doubled, no gap inside the loaded part. */
function expectChatOrderBetweenEdges(): void {
  const { older, newer } = boundaries()
  expect(older, 'the older edge is set').not.toBeNull()
  expect(newer, 'the newer edge is set').not.toBeNull()
  expectChatOrder(chatOrder(older!, newer!))
}
function expectNoErrors(): void {
  for (const [kind, request] of Object.entries(bucket().history.requests)) {
    expect(request.error, `${kind} shows no error`).toBeNull()
    expect(request.status, `${kind} is idle`).toBe('idle')
  }
  expect(store().historyNotice, 'no history notice').toBeUndefined()
}

describe('#1772 message order with held-back pages (store rows)', () => {
  it('row 1: the late newer page after latest is not joined behind the newest messages', async () => {
    await openChat()
    await scrollToTop()
    expect(holdsLater(), 'the trimmed window offers later pages').toBe(true)
    expect(boundaries().newer).toBe(500)
    const held = holdNext(query => query.after !== undefined)
    const lateNewer = store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    held.deliver()
    await lateNewer
    // Expected (issue #1772 row 1): the newest page stands alone, in chat order.
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
    expect(boundaries(), 'edges point at the loaded window').toEqual({ older: LATEST_FIRST, newer: TOTAL })
    expectNoErrors()
  })

  it('row 2: the late earlier page after latest is not joined in front of a moved edge', async () => {
    await openChat()
    await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(readerOrder()).toEqual(chatOrder(TOTAL - 2 * PAGE + 1, TOTAL))
    const held = holdNext(query => query.before !== undefined)
    const lateOlder = store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    held.deliver()
    await lateOlder
    // Expected (issue #1772 row 2): the newest page stands alone, in chat order —
    // a page asked before the old top edge must not reopen a gap below it.
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
    expect(boundaries(), 'edges point at the loaded window').toEqual({ older: LATEST_FIRST, newer: TOTAL })
    expectNoErrors()
  })

  it('row 3 (newer first): a newer page that arrives before latest loses nothing', async () => {
    await openChat()
    await scrollToTop()
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    // The intermediate commit is in chat order too (row 1 at every arrival).
    expectChatOrder(chatOrder(101, 600))
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
    expectNoErrors()
  })

  it('row 3 (earlier first): an earlier page that arrives before latest loses nothing', async () => {
    await openChat()
    await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(TOTAL - 3 * PAGE + 1, TOTAL))
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
    expectNoErrors()
  })

  it('row 5: loading goes on after the late page, all 604 reachable, none twice', async () => {
    await openChat()
    await scrollToTop()
    const held = holdNext(query => query.after !== undefined)
    const lateNewer = store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    held.deliver()
    await lateNewer
    // Walk up to the first message and down to the last (rows 4–5).
    const loaded = new Set<number>()
    let guard = 0
    while (hasEarlier() && guard++ < 20) {
      await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
      const order = readerOrder()
      const fresh = order.filter(label => !loaded.has(label))
      fresh.forEach(label => loaded.add(label))
      expect(new Set(fresh).size, 'no position entered the window twice in one step').toBe(fresh.length)
      expectChatOrderBetweenEdges() // every intermediate commit stays in chat order
    }
    // Walking up reaches the first message before the walk down starts.
    expect(boundaries().older, 'the walk up reaches the first message').toBe(1)
    guard = 0
    while (holdsLater() && guard++ < 20) {
      await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
      const order = readerOrder()
      const fresh = order.filter(label => !loaded.has(label))
      fresh.forEach(label => loaded.add(label))
      expect(new Set(fresh).size, 'no position entered the window twice in one step').toBe(fresh.length)
      expectChatOrderBetweenEdges()
      expectNoErrors() // no page that was only overtaken may error
    }
    // The reader keeps at most 500 rows: the walk down ends on the newest
    // with the trimmed window (the last 500 of the 604).
    expect(boundaries(), 'the walk down ends on the newest under the 500 cap').toEqual({ older: 105, newer: TOTAL })
    expect([...loaded].sort((a, b) => a - b), 'all 604 messages were reachable').toEqual(chatOrder(1, TOTAL))
  })

  it('row 6: a live message arriving while a page is in flight is there with the page', async () => {
    await openChat()
    await scrollToTop()
    const held = holdNext(query => query.after !== undefined)
    const lateNewer = store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    const liveId = sendLiveMessage('live while paging')
    held.deliver()
    await lateNewer
    const order = bucket().messageOrder
    expect(bucket().messagesById[liveId], 'the live message is present').toBeTruthy()
    // The live tail trails every loaded history row, in the reader's order.
    const liveStart = order.indexOf(liveId)
    expect(liveStart, 'the live row is on the reader').toBeGreaterThan(-1)
    expect(order.slice(liveStart + 1).every(id => !bucket().messagesById[id]?.historyPosition), 'no history row follows the live row').toBe(true)
    // Hand-worked window: the walk up left 1..500, the late newer page
    // (501..600) joins at the unchanged edge 500, and the 500-row cap trims
    // the head — 101..600, with the live row trailing outside this check.
    expectChatOrder(chatOrder(101, 600))
    expectNoErrors()
  })

  it('refresh row: a refresh started while a newer page is in flight', async () => {
    await openChat()
    await scrollToTop()
    const held = holdNext(query => query.after !== undefined)
    const lateNewer = store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    // Refresh while the newer page is still in flight; its later delivery
    // must keep the loaded messages in chat order.
    await store().refreshLoadedHistory(SID)
    held.deliver()
    await lateNewer
    // Hand-worked window: refresh keeps 1..500 with both edges, the late
    // newer page (501..600) still connects at edge 500, the 500-row cap
    // trims the head — 101..600.
    expectChatOrder(chatOrder(101, 600))
    expectNoErrors()
  })

  it('refresh overtaken by an older page repeats the current range once, loads fresh saved text and then stops', async () => {
    // D6/D7 of chat-history-paging-spec: revalidate the current reader without
    // jumping to latest. The 100-row fixture pages make the request count exact:
    // one abandoned 505..604 refresh, then two pages for enlarged 405..604.
    await openChat()
    store().enterHistoryReading(SID)
    expectChatOrder(chatOrder(505, 604))
    const answerRequest = requestMock.getMockImplementation()
    if (!answerRequest) throw new Error('the test HTTP edge has not been initialized')
    const refreshQueries: ParsedQuery[] = []
    requestMock.mockImplementation(async (path: string) => {
      const query = parseQuery(path)
      if (query.kind === 'refresh') refreshQueries.push(query)
      const response: FixtureHistoryPage = await answerRequest(path)
      if (query.kind !== 'refresh') return response
      // Only refreshed server answers carry these fresh saved values. Merely
      // issuing another request cannot satisfy the real-store assertions below.
      const entries = response.entries.map(entry => {
        const row = entry as Record<string, unknown>
        return row.id === 'm-0405' || row.id === 'm-0604'
          ? { ...row, content: `refreshed saved line ${row.id}` }
          : row
      })
      const { projected_bytes, ...info } = response.page_info
      void projected_bytes // Recompute the fixture's advertised bytes after editing text.
      return wireHistoryPage(SID, entries, entries.length, {
        earlier: response.has_earlier, later: response.has_later, info,
      })
    })

    // The older read starts first. Its late arrival changes the reader while
    // the original refresh of 505..604 is still waiting at the HTTP edge.
    const olderHold = holdNext(query => query.before !== undefined && query.windowStart === undefined)
    const olderRead = store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    await olderHold.requested
    const refreshHold = holdNext(query => query.windowStart !== undefined)
    const refreshing = store().refreshLoadedHistory(SID)
    await refreshHold.requested
    olderHold.deliver()
    await olderRead
    expectChatOrder(chatOrder(405, 604))
    expect(bucket().messagesById['m-0604']?.content, 'the newest cached text is initially old').toBe('synthetic line 604')

    // No second refresh/Retry is driven by the test. The overtaken refresh must
    // restart itself for the current range and commit the server's fresh state.
    refreshHold.deliver()
    await refreshing
    await vi.waitFor(() => {
      expect(bucket().messagesById['m-0604']?.content, 'the automatic repeat publishes the newest saved text').toBe('refreshed saved line m-0604')
      expect(bucket().messagesById['m-0405']?.content, 'the newly included older row is revalidated too').toBe('refreshed saved line m-0405')
      expectNoErrors()
    })
    expectChatOrder(chatOrder(405, 604))
    expect(boundaries(), 'refresh preserves the enlarged historical reader').toEqual({ older: 405, newer: 604 })
    expect(refreshQueries.map(query => ({ start: query.windowStart, end: query.windowEnd, before: query.before })),
      'one stale read plus exactly two newest-to-oldest pages of the current range').toEqual([
      { start: pos(505), end: pos(604), before: undefined },
      { start: pos(405), end: pos(604), before: undefined },
      { start: pos(405), end: pos(604), before: pos(505) },
    ])
    expect(issuedQueries, 'one latest, one older, one stale refresh and two replacement pages').toHaveLength(5)
    // Drain queued microtasks through the next task, not a timed quiet-window
    // heuristic: a successful refresh must not schedule another request.
    await new Promise<void>(resolve => setTimeout(resolve, 0))
    expect(refreshQueries, 'the successful interval is not refreshed again').toHaveLength(3)
    expect(issuedQueries, 'success starts no extra history request').toHaveLength(5)
    expectNoErrors()
  })
})

describe('#1772 message order with held-back pages (failures, retry and controls)', () => {
  it('row 4: a newer page that really failed stops erroring once latest superseded it', async () => {
    await openChat()
    await scrollToTop()
    failNextNewer = true
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().status, 'the real failure is visible').toBe('error')
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    // Expected (issue #1772 row 4): the newest read supersedes the failed page — error gone.
    expect(newerRequest().error, 'the superseded failure is cleared').toBeNull()
    expect(newerRequest().status, 'the newer request is idle again').toBe('idle')
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
  })

  it('no-overlap run, superseded failure: Retry sends no request from an old edge', async () => {
    await openChat()
    await scrollToTop()
    failNextNewer = true
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().status, 'the failure is recorded first').toBe('error')
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(boundaries().newer, 'latest moved the newer edge while newer was failed').toBe(TOTAL)
    // Once latest superseded the failed page, no Retry request may go out
    // from the old edge — none at all is fine; if one goes out, only from the
    // current edge (after the newest message).
    const issuedBeforeRetry = issuedQueries.length
    await store().retryHistory(SID, 'newer')
    const retryQueries = issuedQueries.slice(issuedBeforeRetry)
    expect(retryQueries.every(query => query.kind !== 'newer' || query.after === pos(TOTAL)),
      'no retry request repeats an old boundary').toBe(true)
    expectChatOrder(chatOrder(LATEST_FIRST, TOTAL))
    expectNoErrors()
  })

  it('no-overlap run, visible Retry: Retry asks from the current edge, not the stale one', async () => {
    await openChat()
    store().enterHistoryReading(SID)
    // Five earlier loads: window 5..504 (the sixth's trim has not run yet).
    for (let step = 0; step < 5; step++) await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(5, 504))
    const issuedBeforeFailure = issuedQueries.length
    failNextNewer = true
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().status, 'the failure stays visible over the walk').toBe('error')
    // One more earlier load trims the window to 1..500 and moves the newer
    // edge backward; the failed read's saved query still points past the
    // released tail.
    await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(1, 500))
    expect(newerRequest().error, 'the real failure keeps its error and Retry').toBeTruthy()
    const failureQuery = issuedQueries[issuedBeforeFailure]
    expect(failureQuery, 'the failing read went out from the then-current edge').toMatchObject({ kind: 'newer', after: pos(504) })
    const issuedBeforeRetry = issuedQueries.length
    await store().retryHistory(SID, 'newer')
    const retryQuery = issuedQueries[issuedBeforeRetry]
    expect(retryQuery?.kind, 'the retry issued a newer read').toBe('newer')
    expect(retryQuery?.after, 'Retry asks from the current edge 0500, not the stale 0504').toBe(pos(500))
    // The result, not only the request: the complete window 101..600, every
    // message exactly once, in chat order, no gap between the two parts.
    expectChatOrder(chatOrder(101, 600))
    expectNoErrors()
  })

  it('retry count: Retry n failed counts failed attempts in a row, not normal page loads', async () => {
    await openChat()
    await scrollToTop()
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().attempt, 'a successful load starts no failure count').toBe(0)
    failNextNewer = true
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().attempt, 'the first failure counts one').toBe(1)
    // A success ends the count: the window now holds the whole tail, so one
    // earlier load reopens later pages for the next round.
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().attempt, 'a success ends the count').toBe(0)
    await store().loadOlderHistory(SID, { limit: PAGE, min_rows: 20 })
    failNextNewer = true
    await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expect(newerRequest().attempt, 'the next failure counts one again').toBe(1)
    failNextNewer = true
    await store().retryHistory(SID, 'newer')
    expect(newerRequest().attempt, 'a failed retry counts two').toBe(2)
  })

  it('sent message: a message sent in the late-page state stands at the end', async () => {
    await openChat()
    await scrollToTop()
    const held = holdNext(query => query.after !== undefined)
    const lateNewer = store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    await held.requested
    await store().returnToLatestHistory(SID, { limit: PAGE, min_rows: 20 })
    held.deliver()
    await lateNewer
    const liveId = sendLiveMessage('sent after the late page')
    const order = bucket().messageOrder
    const liveStart = order.indexOf(liveId)
    expect(liveStart, 'the sent message is on the reader').toBeGreaterThan(-1)
    expect(order.slice(liveStart).every(id => !bucket().messagesById[id]?.historyPosition), 'the sent message stands at the end: only live rows follow it').toBe(true)
  })

  // ── Green controls: nothing changes without an overtaken page ──────────
  it('control: the plain way up and down keeps chat order, cap and edges', async () => {
    await openChat()
    await scrollToTop()
    expect(bucket().history.readerPositions.length, 'the reader holds at most 500').toBeLessThanOrEqual(500)
    expectChatOrder(chatOrder(1, 500))
    while (holdsLater()) await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    expectChatOrder(chatOrder(105, TOTAL))
    expect(boundaries()).toEqual({ older: 105, newer: TOTAL })
    expectNoErrors()
  })

  it('control: a refresh of the loaded window changes no order', async () => {
    await openChat()
    await scrollToTop()
    while (holdsLater()) await store().loadNewerHistory(SID, { limit: PAGE, min_rows: 20 })
    const before = readerOrder()
    await store().refreshLoadedHistory(SID)
    expect(readerOrder(), 'refresh keeps the exact window').toEqual(before)
    expectNoErrors()
  })
})
