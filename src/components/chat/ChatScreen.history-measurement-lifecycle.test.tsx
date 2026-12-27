// Spec D5/D-G1b/c/d: measurement lifecycle and estimated-prefix geometry.
// Exact totals below derive from the fixture's drawn heights and retained estimates.
// Probe cases test the REAL viewport hook's DOM-input contract. The final
// case renders the REAL production message list and TanStack virtualizer.
import { useRef } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import type { Message } from '@/lib/api/generated/openapi-types'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { historyAttachSizing } from '@/lib/chat-history-sizing'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { Button } from '@/components/ui/button'
import { VirtualizedMessageList } from './ChatMessageList'
import { useHistoryViewport } from './useHistoryViewport'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { deferred, drainVirtualScrollTimer, entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { expectNoNewDrawnSources, expectSavedReadingPlace, savedReadingPlace } from '../../../tests/chat-history-paging/average-reading'
import { beginFreshLatestReturn, expectFreshLatestEnd, installAverageScroll, jumpWithinHistory, leaveLatestByWheel, measureAbovePageWindow, revisitOldDraws, watchSavedDraws, wheelToHistoryTop } from '../../../tests/chat-history-paging/average-latest'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
let restoreScroll: ReturnType<typeof installAverageScroll>
const path = (sid = MAIN_ID) => `/api/v1/sessions/${sid}/messages`
const sources = (first = 1, count = 100) => Array.from({ length: count }, (_, index) => entry(first + index))

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true })
  restoreScroll = installAverageScroll()
  layout.state.rowHeight = 40
})
afterEach(async () => {
  try {
    await stopStage1App()
    await drainVirtualScrollTimer()
  } finally {
    restoreScroll()
    layout.restore()
  }
  expect(network.unexpected, 'all network edges are declared').toStrictEqual([])
})

async function loadRows(rows: Message[], { sid = MAIN_ID, earlier = false, later = false, drawnRows = rows.length, historical = true } = {}) {
  const limit = Math.max(20, Math.min(100, drawnRows))
  const response = page(rows, { sessionId: sid, earlier, later, rows: drawnRows, info: { limit, min_rows: Math.min(20, limit) } })
  expectValidPage(response, rows.map(row => row.history_position!), drawnRows)
  network.respond('GET', path(sid), () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(sid, { limit, min_rows: Math.min(20, limit) })
    if (historical) useChatStore.getState().enterHistoryReading(sid)
  })
  return response
}

// The average is a value read when needed after #1772 (8fb39cba5b): the probe
// keeps the reader function and the assertion calls it at the moment it runs.
// Rendering the number would show a stale value, because nothing renders again
// when only the average changes.
let readAverage: (() => number) | undefined

// not-wire-format: DOM-input fixture for the viewport hook, not an alternate
// message renderer or virtualizer. Internal isStreaming is an input argument;
// no production store readiness/protection/measurement state is seeded.
function MeasurementProbe({ mounted, unstable = [], hiddenRows = [], ariaHiddenRows = [], liveAnchors = [], controls = false }: {
  mounted?: number[]; unstable?: number[]; hiddenRows?: number[]; ariaHiddenRows?: number[]; liveAnchors?: number[]; controls?: boolean
}) {
  const ref = useRef<HTMLDivElement>(null)
  const stored = useChatStore(state => state.messages)
  const messages = stored.map((message, index) => unstable.includes(index) ? { ...message, isStreaming: true } : message)
  const viewport = useHistoryViewport(ref, messages)
  readAverage = viewport.average
  return <div ref={ref} role="region" aria-label="Conversation history" onScroll={viewport.onScroll}>
    <div data-history-content>
      {controls && <><p role="status">Loading earlier messages…</p><p>History hint</p><Button>Retry</Button></>}
      {messages.map((message, index) => mounted && !mounted.includes(index) ? null : <div
        key={message.id} hidden={hiddenRows.includes(index)} aria-hidden={ariaHiddenRows.includes(index) || undefined}
        data-history-position={liveAnchors.includes(index) ? undefined : message.historyPosition}
        data-history-anchor={liveAnchors.includes(index) ? `live:${message.id}` : message.historyPosition}
      >{message.content}{message.tool_calls?.map(call => <div key={call.id} data-history-tool-row={call.id}>{call.tool}</div>)}</div>)}
    </div>
  </div>
}

function RealVirtualRows() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root>
    <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}

async function resize() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}

// What a person sees: the visible band of the scroll area is covered by drawn
// rows — no gap between consecutive drawn rows and no uncovered edge. The
// rects are the fixture's real viewport-relative geometry. The 1px slack is
// float rounding; a real blank area is whole pixels of gap.
function assertVisibleCover(region: HTMLElement, content: HTMLElement, label: string) {
  const band = region.getBoundingClientRect()
  const drawn = content.getBoundingClientRect()
  // The list's own upper edge (the controls above the content) and its tail
  // are not blank areas: coverage is demanded of the content the list draws,
  // inside the real scroll position of the scroll area.
  const top = Math.max(band.top, drawn.top)
  const bottom = Math.min(band.bottom, drawn.top + drawn.height)
  expect(bottom - top, `${label}: the drawn content really spans the view`).toBeGreaterThan(0)
  const rects = [...region.querySelectorAll<HTMLElement>('[data-index]')]
    .map(row => row.getBoundingClientRect()).sort((a, b) => a.top - b.top)
  expect(rects.length, `${label}: rows are drawn at all`).toBeGreaterThan(0)
  for (let i = 1; i < rects.length; i++) {
    expect(rects[i]!.top - rects[i - 1]!.bottom, `${label}: no blank gap between drawn rows ${i - 1} and ${i}`).toBeLessThanOrEqual(1)
  }
  expect(rects[0]!.top, `${label}: the top edge of the view is covered`).toBeLessThanOrEqual(top + 1)
  expect(rects[rects.length - 1]!.bottom, `${label}: the bottom edge of the view is covered`).toBeGreaterThanOrEqual(bottom - 1)
}
function expectAverage(value: number, label: string) {
  expect(readAverage, 'instrument: the probe has rendered and exposed the average reader').toBeTypeOf('function')
  expect(readAverage!(), label).toBe(value)
}

describe('actual viewport measurement lifecycle — D5/D-G1c', () => {
  it('major width change drops old unmounted samples before measuring the new width', async () => {
    await loadRows(sources())
    const view = render(<MeasurementProbe />)
    expectAverage(40, 'positive control:100 stable40px samples in the old width')
    layout.state.width = 1200
    layout.state.rowHeight = 120
    view.rerender(<MeasurementProbe mounted={[0]} />)
    await resize()
    // Only one row is now mounted. The99 old-width samples must NOT dilute120.
    expectAverage(120, 'D5 width generation resets old unmounted samples, not only observed rows')
    expect(historyAttachSizing(MAIN_ID), 'ceil(2400/120)=20; ceil(1600/120)=14').toStrictEqual({ history_limit: 20, history_min_rows: 14 })
  })

  it('Verbose presentation change drops prior unmounted samples, even at the same width', async () => {
    await loadRows(sources())
    const view = render(<MeasurementProbe />)
    expectAverage(40, 'positive control: stable old-presentation samples exist')
    const previous = useChatPreferencesStore.getState().detailLevel
    layout.state.rowHeight = 160
    view.rerender(<MeasurementProbe mounted={[0]} />)
    await act(async () => useChatPreferencesStore.getState().setDetailLevel(previous === 'normal' ? 'verbose' : 'normal'))
    await resize()
    expectAverage(160, 'D5 presentation generation resets all99 unmounted old samples')
    expect(historyAttachSizing(MAIN_ID), '2400/160=15 clamped20;1600/160=10').toStrictEqual({ history_limit: 20, history_min_rows: 10 })
  })

  it('session change forgets old attach geometry and starts80 when no new stable row is measured', async () => {
    await loadRows(sources())
    render(<MeasurementProbe />)
    expectAverage(40, 'positive control: outgoing session has measured geometry')
    expect(historyAttachSizing(MAIN_ID), 'known outgoing H800/A40 geometry').toStrictEqual({ history_limit: 60, history_min_rows: 40 })
    const next = 'viewport-next-session'
    await loadRows(sources(1001), { sid: next })
    layout.state.rowHeight = 0
    await act(async () => useSessionStore.getState().setActiveSession(next, 'mia'))
    await resize()
    expectAverage(80, 'D5 new session with no positive measurements uses the seed, not outgoing40')
    expect(historyAttachSizing(MAIN_ID), 'leaving the session clears its ephemeral attach geometry').toStrictEqual({})
    expect(historyAttachSizing(next), 'new H800/A80 uses opening30/floor20').toStrictEqual({ history_limit: 30, history_min_rows: 20 })
  })

  it('excludes zero/negative/nonfinite, unstable, hidden, aria-hidden, live anchors and loader/hint/Retry nodes', async () => {
    await loadRows(sources(1, 9))
    layout.state.rowHeights = new Map([
      [pos(1), 40], [pos(2), 0], [pos(3), -1], [pos(4), Number.NaN],
      [pos(5), Number.POSITIVE_INFINITY], [pos(6), 400], [pos(7), 400], [pos(8), 400], [pos(9), 400],
    ])
    render(<MeasurementProbe unstable={[5]} hiddenRows={[6]} ariaHiddenRows={[7]} liveAnchors={[8]} controls />)
    expectAverage(40, 'only the one stable positive visible recorded row contributes')
    expect(historyAttachSizing(MAIN_ID), 'excluded objects do not bias actual request geometry').toStrictEqual({ history_limit: 60, history_min_rows: 40 })
  })

  it('measures actual tool children once, not wrapper plus children', async () => {
    const tools = [entry(1, { role: 'assistant', content: '', tool_calls: [
      { id: 'child40', tool: 'bash', content_state: 'full', status: 'success', parameters: { command: 'printf first' } },
      { id: 'child80', tool: 'bash', content_state: 'full', status: 'success', parameters: { command: 'printf second' } },
    ] })]
    await loadRows(tools, { drawnRows: 2 })
    layout.state.rowHeights.set(pos(1), 120)
    layout.state.toolHeights.set('child40', 40)
    layout.state.toolHeights.set('child80', 80)
    render(<MeasurementProbe />)
    expectAverage(60, 'D5(40+80)/2, never(120+40+80)/3')
    expect(historyAttachSizing(MAIN_ID), '2400/60=40;ceil(1600/60)=27').toStrictEqual({ history_limit: 40, history_min_rows: 27 })
  })

  it.each(['hidden', 'zero-height'] as const)('%s suppresses real automatic HTTP reads; a visible positive viewport resumes them', async mode => {
    layout.state.hidden = mode === 'hidden'
    layout.state.height = mode === 'zero-height' ? 0 : 800
    await loadRows(sources(61, 40), { earlier: true, historical: false })
    const held = deferred<Response>()
    network.respond('GET', path(), () => held.promise)
    render(<MeasurementProbe />)
    const region = screen.getByRole('region', { name: 'Conversation history' })
    await resize()
    await act(async () => { fireEvent.scroll(region); fireEvent.scroll(region) })
    expect(network.requests.filter(read => read.path === path()), 'D5 hidden/H0 cannot issue an opening or scroll-prefetch read').toHaveLength(1)
    await act(async () => {
      layout.state.height = 800
      layout.visibility(false)
      fireEvent.scroll(region)
    })
    await waitFor(() => expect(network.requests.filter(read => read.path === path()), 'positive instrument: visible viewport actually asks for missing3H coverage').toHaveLength(2))
    const reads = network.requests.filter(read => read.path === path())
    expect(Object.fromEntries(new URLSearchParams(reads[1].query)), '40 initial40px rows cover1600; opening needs800 more, so20/20').toStrictEqual({ before: pos(61), limit: '20', min_rows: '20' })
    const response = page(sources(41, 20), { sessionId: MAIN_ID, later: true, info: { mode: 'older', limit: 20, min_rows: 20 } })
    expectValidPage(response, Array.from({ length: 20 }, (_, index) => pos(41 + index)), 20)
    await act(async () => held.resolve(json(response)))
    await waitFor(() => expect(useChatStore.getState().history.readerPositions, 'real adapter commits the resumed contiguous page').toStrictEqual(Array.from({ length: 60 }, (_, index) => pos(41 + index))))
    expect(network.requests.filter(read => read.path === path()), 'one-screen remainder completes3H with no concurrent duplicate').toHaveLength(2)
  })
})

describe('real virtualizer estimated-prefix invalidation — D5/D-G1d', () => {
  it('holds ordinary estimates through an 80→40 change and older page, then gives the named source its exact fresh-page prefix', async () => {
    layout.state.rowHeight = 80
    layout.state.rowHeights.set(pos(1), 40)
    const openingSources = sources(2)
    const positions = openingSources.map(source => source.history_position!)
    // Ordinary ranks 30–34 lie beyond the first window and before the older-page previsit.
    const untouched = positions.slice(28, 33)
    const logicalRows = () => 1
    const witness = watchSavedDraws(position => layout.state.rowHeights.get(position) ?? layout.state.rowHeight)
    const heldHeight = (position: string) => witness.heldHeight(position, logicalRows)
    try {
      await loadRows(openingSources, { earlier: true, historical: false })
      expect(useChatStore.getState().history.readerPositions, 'opening reader contains the exact saved source range').toStrictEqual(positions)
      render(<QueryClientProvider client={queryClient}><RealVirtualRows /></QueryClientProvider>)
      await resize()
      const region = screen.getByRole('region', { name: 'Conversation history' })
      const content = region.querySelector<HTMLElement>('[data-history-content]')!
      await leaveLatestByWheel(region, resize, positions)
      witness.capture()
      const beforeChange = new Set(witness.heights.keys())
      const mounted = region.querySelectorAll('[data-index]')
      expect(mounted.length, 'real virtual rows are mounted').toBeGreaterThan(0)
      expect(mounted.length, 'some sources are unmounted estimates').toBeLessThan(100)
      expect(beforeChange.size, 'previously drawn sources are positively witnessed').toBeGreaterThan(0)
      expect(beforeChange.size, 'never-drawn sources make the held-average demand nontrivial').toBeLessThan(100)
      expect(content.style.height, '100 ordinary rows at physical/estimated80 initially occupy8000').toBe('8000px')
      expect(historyAttachSizing(MAIN_ID), 'initial stable measured samples are80').toStrictEqual({ history_limit: 30, history_min_rows: 20 })
      expect(Object.fromEntries(new URLSearchParams(network.requests.filter(read => read.path === path())[0]!.query)), 'declared real newest opening query').toStrictEqual({ limit: '100', min_rows: '20' })
      const readingIndex = region.querySelector<HTMLElement>('[data-index]')!.dataset.index
      const readingTop = region.querySelector<HTMLElement>(`[data-index="${readingIndex}"]`)!.getBoundingClientRect().top
      const readingBeforeChange = savedReadingPlace(region)
      const scrollTopBeforeChange = region.scrollTop
      witness.change(() => { layout.state.rowHeight = 40 })
      await resize()
      await resize()
      witness.capture()
      const drawnCount = region.querySelectorAll('[data-index]').length
      expect(drawnCount, 'there are actually drawn physical40px rows').toBeGreaterThan(0)
      expect(drawnCount, 'undrawn held estimates remain').toBeLessThan(100)
      expect(positions.filter(position => !witness.heights.has(position)).length, 'the exact held total includes never-drawn ordinary sources').toBeGreaterThan(0)
      expect(untouched.filter(position => witness.heights.has(position)), 'the reserved fixture block has never been drawn before the held total').toStrictEqual([])
      expect(Number.parseFloat(content.style.height), 'historical total includes retained heights of every witnessed source; a never-drawn source keeps80').toBe(witness.total(positions, logicalRows))
      const readingRowAfter = region.querySelector<HTMLElement>(`[data-index="${readingIndex}"]`)
      expect(readingRowAfter, 'the source being read is still drawn').not.toBeNull()
      expect(readingRowAfter!.getBoundingClientRect().top, 'the text being read keeps its exact physical place').toBe(readingTop)
      expect(region.scrollTop, 'at the first loaded source no above-reader resize needs scroll compensation').toBe(scrollTopBeforeChange)
      expectSavedReadingPlace(region, readingBeforeChange, 'through the ordinary physical height change')
      assertVisibleCover(region, content, 'held historical layout')

      await revisitOldDraws(region, content, positions, beforeChange, witness, logicalRows, resize)
      await waitFor(() => expect(historyAttachSizing(MAIN_ID), 'all old80px samples were physically reobserved at40; not a copied product total').toStrictEqual({ history_limit: 60, history_min_rows: 40 }))
      expect(Number.parseFloat(content.style.height), 'explicit history scrolling never takes over never-drawn estimates').toBe(witness.total(positions, logicalRows))
      await jumpWithinHistory(region, content, positions, witness, heldHeight, 2400,
        async () => { await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => { layout.flushResize(); resolve() })) }) },
        'the 2400px wheel lands at its requested ordinary source')
      witness.capture()
      expect(positions.filter(position => !witness.heights.has(position)).length, 'never-drawn ordinary sources remain after the2400px old-estimate jump').toBeGreaterThan(0)
      assertVisibleCover(region, content, 'jump with the old estimate')
      await measureAbovePageWindow(region, content, positions, witness, heldHeight, resize)

      const older = page([entry(1)], { sessionId: MAIN_ID, later: true, rows: 1, info: { mode: 'older', limit: 20, min_rows: 1, stop_reason: 'end' } })
      expectValidPage(older, [pos(1)], 1)
      network.respond('GET', path(), request => {
        expect(Object.fromEntries(new URLSearchParams(request.query)), 'real older load uses the actual first-position boundary').toStrictEqual({ before: pos(2), limit: '20', min_rows: '1' })
        return json(older)
      })
      const beforePage = savedReadingPlace(region)
      const before = useChatStore.getState().messages.length
      const beforePageIndex = positions.indexOf(beforePage.position)
      witness.capture()
      expect(positions.slice(0, beforePageIndex).filter(position => !witness.heights.has(position)).length, 'never-drawn estimates remain above the reader immediately before loading').toBeGreaterThan(0)
      expect(untouched.filter(position => witness.heights.has(position)), 'the reserved fixture block is still undrawn immediately before the page load').toStrictEqual([])
      const totalBeforePage = witness.total(positions, logicalRows)
      expect(Number.parseFloat(content.style.height), 'the page load starts at the independent held total').toBe(totalBeforePage)
      await expectNoNewDrawnSources(region, async () => {
        await act(async () => { await useChatStore.getState().loadOlderHistory(MAIN_ID, { limit: 20, min_rows: 1 }) })
        await resize()
        await resize()
        expect(useChatStore.getState().history.viewMode, 'a page commit cannot resume following latest').toBe('historical')
        expect(Number.parseFloat(content.style.height), 'historical page adds only the new source at heldA80, no existing estimate changes').toBe(totalBeforePage + 80)
      }, witness)
      expect(useChatStore.getState().history.requests.older, 'the older page actually committed').toMatchObject({ status: 'idle', error: null })
      expect(useChatStore.getState().messages.length, 'one saved source was added to the actual reader').toBe(before + 1)
      expect(useChatStore.getState().history.readerPositions, 'only the response source is prepended to the exact prior reader').toStrictEqual([pos(1), ...positions])
      expectSavedReadingPlace(region, beforePage, 'after the saved page')
      assertVisibleCover(region, content, 'historical ordinary-row page load')

      // Fresh 60-row selection, not the old 101-source window: 42..101.
      const latestSources = sources(42, 60)
      const latest = page(latestSources, { sessionId: MAIN_ID, earlier: true, rows: 60, info: { mode: 'latest', limit: 60, min_rows: 40 } })
      expectValidPage(latest, Array.from({ length: 60 }, (_, index) => pos(index + 42)), 60)
      const held = deferred<Response>()
      network.respond('GET', path(), request => {
        expect(Object.fromEntries(new URLSearchParams(request.query)), 'ordinary return declares a fresh latest60/40 query with no historical boundary').toStrictEqual({ limit: '60', min_rows: '40' })
        return held.promise
      })
      await beginFreshLatestReturn(region, resize, [pos(1), ...positions], witness, heldHeight, layout.state.controlHeight)
      await act(async () => { held.resolve(json(latest)) })
      await resize()
      await resize()
      await waitFor(() => expect(useChatStore.getState().history.viewMode, 'only a successful fresh latest commit resumes following').toBe('latest'))
      expect(useChatStore.getState().history.requests.latest).toMatchObject({ status: 'idle', error: null })
      expect(useChatStore.getState().history.readerPositions, 'the reader is exactly the legal fresh latest page').toStrictEqual(latestSources.map(source => source.history_position!))
      expectFreshLatestEnd(region)
      const drawnAfter = region.querySelectorAll('[data-index]').length
      expect(drawnAfter, 'latest still draws a real nonempty window').toBeGreaterThan(0)
      expect(drawnAfter, 'latest does not draw the full selected page').toBeLessThan(60)
      expect(Number.parseFloat(content.style.height), 'latest takeover:60 ordinary rows at40=2400').toBe(60 * 40)
      const latestControls = content.getBoundingClientRect().top + region.scrollTop
      await wheelToHistoryTop(region, latestControls + 760)
      expectSavedReadingPlace(region, { position: pos(61), top: 0 }, 'the 760px wheel reaches the named fresh-page source')
      const named = region.querySelector<HTMLElement>(`[data-index="19"][data-history-position="${pos(61)}"]`)
      expect(named, 'named source61 is index19 after the fresh page starts at42').not.toBeNull()
      expect(named!.getBoundingClientRect().top - region.getBoundingClientRect().top, 'independent19*40=760 prefix places source61 exactly at the viewport top').toBe(0)
      expect(region.querySelectorAll('[data-index]').length, 'real virtualization remains active after the exact prefix check').toBeLessThan(60)
      expect(network.requests.filter(read => read.path === path()), 'only opening, one older page and the declared fresh latest return are read').toHaveLength(3)
    } finally { witness.stop() }
  })
})
