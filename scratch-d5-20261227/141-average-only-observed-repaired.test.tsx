import { installTrace, markTrace, traceMissing, traceReadingPlace, traceRest, traceSizes } from './141-average-diagnostic'
// Spec D5/D-G1d: while a person reads history, a new drawn-row average
// waits. It is taken over when the person returns to the genuine latest end.
// A major width or Verbose change applies the new measurements at once.
// Real production list/TanStack/useHistoryViewport, including its memoized
// getItemKey. No virtualizer hook, effect or internal option is mocked.
import { afterEach, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { historyAttachSizing } from '@/lib/chat-history-sizing'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import type { ServerFrame } from '@/lib/ws'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'
import { MAIN_ID, json } from '../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../tests/l1-room-ui/stage1-harness'
import { deferred, entry, expectValidPage, page, pos } from '../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../tests/chat-history-paging/measurement-layout'
import { beginFreshLatestReturn, installAverageScroll, leaveLatestByWheel, nextAverageScrollFrame, revisitOldDraws, watchSavedDraws } from './141-average-latest-observed-repaired'
import { expectNoNewDrawnSources, expectSavedReadingPlace, savedReadingPlace } from '../tests/chat-history-paging/average-reading'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
let restoreTrace: ReturnType<typeof installTrace>
let restoreScroll: ReturnType<typeof installAverageScroll>
const path = `/api/v1/sessions/${MAIN_ID}/messages`

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true })
  restoreScroll = installAverageScroll()
  restoreTrace = installTrace(position => position === pos(1) ? 1 : 2)
})
afterEach(async () => {
  try {
    await stopStage1App()
  } finally {
    restoreTrace()
    restoreScroll()
    layout.restore()
  }
  expect(network.unexpected, 'all process-edge requests are declared').toStrictEqual([])
})

function RealRows() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root>
    <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}
async function observeLayout() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}

// A historical reader does not display a distant live tail. Append a saved
// source through the real newer-page action instead, and prove both the wire
// query and the displayed identity before checking the geometry.
async function loadOneNewer(height: number) {
  const before = useChatStore.getState().messages.length
  const response = page([entry(51)], { sessionId: MAIN_ID, earlier: true, rows: 1, info: { mode: 'newer', limit: 20, min_rows: 1, stop_reason: 'end' } })
  expectValidPage(response, [pos(51)], 1)
  layout.state.rowHeights.set(pos(51), height)
  network.respond('GET', path, () => json(response))
  await act(async () => { await useChatStore.getState().loadNewerHistory(MAIN_ID, { limit: 20, min_rows: 1 }) })
  expect(Object.fromEntries(new URLSearchParams(network.requests.filter(read => read.path === path).at(-1)!.query)), 'one saved source is requested beyond the current reader boundary').toStrictEqual({ after: pos(50), limit: '20', min_rows: '1' })
  expect(useChatStore.getState().history.requests.newer, 'the validated newer page actually committed').toMatchObject({ status: 'idle', error: null })
  expect(useChatStore.getState().messages.length, 'one more saved source really loaded into the displayed reader').toBe(before + 1)
  expect(useChatStore.getState().messages.at(-1)?.historyPosition, 'the new displayed source is the one the page returned').toBe(pos(51))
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

it('holds composite estimates while reading through an 80→40 split and an older page, then takes over on a fresh latest return', async () => {
  // 50 complete two-row groups; physical outer heights remain 80 in both
  // phases. Position 1 is one older ordinary source at physical 40.
  const sources = Array.from({ length: 50 }, (_, index) => entry(index + 2, {
    role: 'assistant', tool_calls: [{
      id: `average-only-${index + 2}`, tool: 'bash', content_state: 'full', status: 'success',
      parameters: { command: `printf source-${index + 2}` }, result: { content: 'Complete saved tool output' },
    }],
  }))
  for (const source of sources) {
    layout.state.rowHeights.set(source.history_position!, 80)
    layout.state.toolHeights.set(source.tool_calls![0].id, 80)
  }
  layout.state.rowHeights.set(pos(1), 40)
  const witness = watchSavedDraws(position => layout.state.rowHeights.get(position)!)
  try {
    // Negative instrument control: a valid saved identity on a node that
    // never joined the document does not count as a physical measurement.
    const neverDrawn = document.createElement('div')
    neverDrawn.dataset.index = '24'
    neverDrawn.dataset.historyPosition = pos(26)
    expect(neverDrawn.offsetHeight, 'the detached saved row has no layout box').toBe(0)
    expect(neverDrawn.getBoundingClientRect().height, 'the detached saved row has no physical rectangle').toBe(0)
    expect(witness.heights.has(pos(26)), 'boundary reads do not count a saved row that was never drawn').toBe(false)
    const response = page(sources, { sessionId: MAIN_ID, earlier: true, rows: 100, info: { limit: 100, min_rows: 20 } })
    expectValidPage(response, sources.map(source => source.history_position!), 100)
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'declared genuine newest opening query').toStrictEqual({ limit: '100', min_rows: '20' })
      return json(response)
    })
    await act(async () => { await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 }) })
    render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
    await observeLayout()
    const region = screen.getByRole('region', { name: 'Conversation history' })
    const content = region.querySelector<HTMLElement>('[data-history-content]')!
    const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
    await leaveLatestByWheel(region, observeLayout)
    witness.capture()
    const beforeChange = new Set(witness.heights.keys())
    expect(mounted().length, 'actual virtual items mount').toBeGreaterThan(0)
    expect(mounted().length, 'unmounted source estimates remain').toBeLessThan(50)
    expect(beforeChange.size, 'previously drawn sources are positively witnessed').toBeGreaterThan(0)
    expect(beforeChange.size, 'never-drawn sources make held estimates observable').toBeLessThan(50)
    expect(historyAttachSizing(MAIN_ID), 'tool80 is positive; zero narration residual is excluded').toStrictEqual({ history_limit: 30, history_min_rows: 20 })
    expect(mounted().map(row => row.getBoundingClientRect().height), 'physical outer item height, not an estimate').toStrictEqual(Array(mounted().length).fill(80))
    expect(Number.parseFloat(content.style.height), 'unmeasured two-row estimates exceed physical50*80').toBeGreaterThan(4000)
    const readingBeforeChange = savedReadingPlace(region)
    const messages = useChatStore.getState().messages
    const positions = useChatStore.getState().history.readerPositions
    const generation = useChatStore.getState().history.viewGeneration
    const verbose = useChatPreferencesStore.getState().verboseChatEnabled
    const initialPrefix = content.getBoundingClientRect().top + region.scrollTop
    const initialWidth = region.getBoundingClientRect().width

    markTrace('composite 80 to 40 split')
    witness.change(() => { for (const source of sources) layout.state.toolHeights.set(source.tool_calls![0].id, 40) })
    await observeLayout()
    await observeLayout()
    witness.capture()
    expect(useChatStore.getState().messages, 'no message-array replacement invalidates the key callback').toBe(messages)
    expect(useChatStore.getState().history.readerPositions, 'source order/count is unchanged by the split').toBe(positions)
    expect(useChatStore.getState().history.viewGeneration).toBe(generation)
    expect(useSessionStore.getState().activeSessionId).toBe(MAIN_ID)
    expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(verbose)
    expect(region.getBoundingClientRect().width).toBe(initialWidth)
    expect(content.getBoundingClientRect().top + region.scrollTop, 'no boundary-prefix change can rescue the average dependency').toBe(initialPrefix)
    expect(mounted().map(row => row.getBoundingClientRect().height), 'outer sizes remain80 despite the40+40 internal split').toStrictEqual(Array(mounted().length).fill(80))
    expectSavedReadingPlace(region, readingBeforeChange, 'through the internal average-only change')
    expect(Number.parseFloat(content.style.height), 'check A includes every physically witnessed retained80, not only currently drawn rows; never-drawn two-row estimates stay160').toBe(witness.total(positions, () => 2))
    assertVisibleCover(region, content, 'check A')

    await revisitOldDraws(region, content, positions, beforeChange, witness, () => 2, observeLayout)
    await waitFor(() => expect(historyAttachSizing(MAIN_ID), 'all prior samples were genuinely reobserved; stable logical rows are now40').toStrictEqual({ history_limit: 60, history_min_rows: 40 }))
    markTrace('retained-total assertion')
    witness.capture()
    traceMissing(positions, witness.heights, () => 2)
    expect(Number.parseFloat(content.style.height), 'explicit reader movements do not take over estimates of never-drawn sources').toBe(witness.total(positions, () => 2))
    await act(async () => {
      fireEvent.wheel(region, { deltaY: initialPrefix + 2400 - region.scrollTop })
      region.scrollTop = initialPrefix + 2400
      await nextAverageScrollFrame()
    })
    await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => { layout.flushResize(); resolve() })) })
    witness.capture()
    expect(positions.filter(position => !witness.heights.has(position)).length, 'never-drawn composite estimates remain after the2400px old-estimate jump').toBeGreaterThan(0)
    assertVisibleCover(region, content, 'jump with the old estimate')

    const older = page([entry(1)], { sessionId: MAIN_ID, later: true, rows: 1, info: { mode: 'older', limit: 20, min_rows: 1, stop_reason: 'end' } })
    expectValidPage(older, [pos(1)], 1)
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'one older source is fetched before the actual retained boundary').toStrictEqual({ before: pos(2), limit: '20', min_rows: '1' })
      return json(older)
    })
    const beforePage = savedReadingPlace(region)
    const totalBeforePage = Number.parseFloat(content.style.height)
    await expectNoNewDrawnSources(region, async () => {
      await act(async () => { await useChatStore.getState().loadOlderHistory(MAIN_ID, { limit: 20, min_rows: 1 }) })
      await observeLayout()
      await observeLayout()
      expect(useChatStore.getState().history.viewMode, 'a page commit cannot resume following latest').toBe('historical')
      expect(Number.parseFloat(content.style.height), 'historical page adds only the new undrawn source at heldA80').toBe(totalBeforePage + 80)
    })
    expect(useChatStore.getState().history.requests.older, 'the valid older page committed').toMatchObject({ status: 'idle', error: null })
    expect(useChatStore.getState().messages.length, 'one saved source was added, not a detached live message').toBe(51)
    expect(useChatStore.getState().history.readerPositions[0], 'the new displayed source is the response source').toBe(pos(1))
    expectSavedReadingPlace(region, beforePage, 'after the saved page')
    assertVisibleCover(region, content, 'historical page load')

    // Fresh 60-row selection: 30 whole composite groups, positions 22..51.
    // The old 51-source reader must not be smuggled into this bounded page.
    const latestSources = sources.slice(-30)
    const latest = page(latestSources, { sessionId: MAIN_ID, earlier: true, rows: 60, info: { mode: 'latest', limit: 60, min_rows: 40 } })
    expectValidPage(latest, Array.from({ length: 30 }, (_, index) => pos(index + 22)), 60)
    const held = deferred<Response>()
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'ordinary return declares a fresh latest60/40 query with no historical boundary').toStrictEqual({ limit: '60', min_rows: '40' })
      return held.promise
    })
    await beginFreshLatestReturn(region, observeLayout)
    await act(async () => { held.resolve(json(latest)) })
    await observeLayout()
    await observeLayout()
    await waitFor(() => expect(useChatStore.getState().history.viewMode, 'a successfully committed fresh latest page resumes following').toBe('latest'))
    expect(useChatStore.getState().history.requests.latest).toMatchObject({ status: 'idle', error: null })
    expect(useChatStore.getState().history.readerPositions, 'the final reader is exactly the legal fresh page').toStrictEqual(latestSources.map(source => source.history_position!))
    expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'takeover is checked standing at the real latest end').toBeLessThanOrEqual(1)
    expect(mounted().length, 'latest still draws a real nonempty window').toBeGreaterThan(0)
    expect(mounted().length, 'latest does not render all selected groups').toBeLessThan(30)
    expect(Number.parseFloat(content.style.height), 'latest takeover:30 complete two-row groups at80=2400').toBe(30 * 80)
    const latestPrefix = content.getBoundingClientRect().top + region.scrollTop
    await act(async () => {
      fireEvent.wheel(region, { deltaY: latestPrefix + 720 - region.scrollTop })
      region.scrollTop = latestPrefix + 720
      await nextAverageScrollFrame()
    })
    const named = region.querySelector<HTMLElement>(`[data-index="9"][data-history-position="${pos(31)}"]`)
    expect(named, 'named source31 is index9 after the fresh page starts at22').not.toBeNull()
    expect(named!.getBoundingClientRect().top - region.getBoundingClientRect().top, 'independent9*80=720 prefix places source31 exactly at the viewport top').toBe(0)
    expect(mounted().length, 'real virtualization remains active after the exact prefix check').toBeLessThan(30)
    expect(network.requests.filter(read => read.path === path), 'only opening, one older page and the declared fresh latest return are read').toHaveLength(3)
  } finally { witness.stop() }
})


it('keeps undrawn estimates through an average change inside a fixed mounted window and a newer page while reading', async () => {
  // D5:50 two-row sources. H80 is smaller than the initial default estimate
  // (2*80), every outer item128, and both measured composite estimates.
  // Bootstrap and both phases keep ONLY index0 plus the SAME five overscan
  // rows: no retained sample from a formerly mounted source can pollute A.
  layout.state.height = 80
  const sources = Array.from({ length: 50 }, (_, index) => entry(index + 1, {
    role: 'assistant', tool_calls: [{
      id: `average-fixed-window-${index + 1}`, tool: 'bash', content_state: 'full', status: 'success',
      parameters: { command: `printf source-${index + 1}` }, result: { content: 'Complete saved tool output' },
    }],
  }))
  for (const source of sources) {
    layout.state.rowHeights.set(source.history_position!, 128)
    layout.state.toolHeights.set(source.tool_calls![0].id, 128)
  }
  const response = page(sources, { sessionId: MAIN_ID, earlier: true, later: true, rows: 100, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, Array.from({ length: 50 }, (_, index) => pos(index + 1)), 100)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  // An ancestor insertion can report the same indexed descendant again.
  // Deduplicate by Element identity, never by index: a replacement node
  // with the same index must still count as a separate physical mount.
  const initialMounts = new Set<Element>()
  const bootstrap = new MutationObserver(records => {
    for (const record of records) for (const node of record.addedNodes) {
      if (!(node instanceof Element)) continue
      const indexed = [...(node.matches('[data-index]') ? [node] : []), ...node.querySelectorAll('[data-index]')]
      for (const row of indexed) initialMounts.add(row)
    }
  })
  bootstrap.observe(document.body, { subtree: true, childList: true })
  try {
    render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
    await observeLayout()
    // Initial split: tool128 + narration0 (excluded) => A128.
    await waitFor(() => expect(historyAttachSizing(MAIN_ID)).toStrictEqual({ history_limit: 20, history_min_rows: 2 }))
    await observeLayout()
  } finally {
    bootstrap.disconnect()
  }
  expect([...initialMounts].map(row => row.getAttribute('data-index')), 'bootstrap never samples a source outside the fixed six-node window').toStrictEqual(['0', '1', '2', '3', '4', '5'])
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  expect(mounted().map(row => row.dataset.index)).toStrictEqual(['0', '1', '2', '3', '4', '5'])
  const originalRows = mounted()
  expect(originalRows.map(row => row.getBoundingClientRect().height)).toStrictEqual(Array(6).fill(128))
  expect(Number.parseFloat(content.style.height), 'positive control: unmeasured two-row A128 estimates exceed50 actual128px sources').toBeGreaterThan(6400)

  const messages = useChatStore.getState().messages
  const positions = useChatStore.getState().history.readerPositions
  const generation = useChatStore.getState().history.viewGeneration
  const verbose = useChatPreferencesStore.getState().verboseChatEnabled
  const initialPrefix = content.getBoundingClientRect().top + region.scrollTop
  const initialWidth = region.getBoundingClientRect().width
  const initialTop = region.scrollTop
  const additions: Element[] = []
  const removals: Element[] = []
  const collectMountChanges = (records: MutationRecord[]) => {
    for (const record of records) {
      for (const [nodes, changes] of [[record.addedNodes, additions], [record.removedNodes, removals]] as const) {
        for (const node of nodes) {
          if (!(node instanceof Element)) continue
          if (node.matches('[data-index]')) changes.push(node)
          changes.push(...node.querySelectorAll('[data-index]'))
        }
      }
    }
  }
  const mounts = new MutationObserver(collectMountChanges)
  mounts.observe(region, { subtree: true, childList: true })
  try {
    // ONLY the tool/narration split changes. Outer128, messages, key owners,
    // source count/order, session, width and presentation remain unchanged.
    for (const source of sources) layout.state.toolHeights.set(source.tool_calls![0].id, 64)
    await observeLayout()
    await observeLayout()
    // New split: tool64 + narration64 => A64. D5 floors are2→3.
    await waitFor(() => expect(historyAttachSizing(MAIN_ID)).toStrictEqual({ history_limit: 20, history_min_rows: 3 }))
    collectMountChanges(mounts.takeRecords())
    expect(additions, 'no indexed row mounted, even transiently, during the average change').toStrictEqual([])
    expect(removals, 'no indexed row unmounted during the average change').toStrictEqual([])
    expect(mounted().map(row => row.dataset.index), 'same virtual window, not merely the same mounted count').toStrictEqual(['0', '1', '2', '3', '4', '5'])
    for (const [index, row] of originalRows.entries()) {
      expect(mounted()[index], 'same physical row node and key, not a replacement').toBe(row)
      expect(row.isConnected).toBe(true)
    }
    expect(screen.getByRole('region', { name: 'Conversation history' })).toBe(region)
    expect(region.querySelector('[data-history-content]')).toBe(content)
    expect(useChatStore.getState().messages).toBe(messages)
    expect(useChatStore.getState().history.readerPositions).toBe(positions)
    expect(useChatStore.getState().history.viewGeneration).toBe(generation)
    expect(useSessionStore.getState().activeSessionId).toBe(MAIN_ID)
    expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(verbose)
    expect(region.getBoundingClientRect().width).toBe(initialWidth)
    expect(region.getBoundingClientRect().height).toBe(80)
    expect(region.scrollTop).toBe(initialTop)
    expect(content.getBoundingClientRect().top + region.scrollTop).toBe(initialPrefix)
    expect(mounted().map(row => row.getBoundingClientRect().height), 'no physical item-size change can invalidate the cache').toStrictEqual(Array(6).fill(128))

    // Check A (spec D5): the 6 drawn sources carry their own measured
    // heights (the outer 128 each); all 44 undrawn sources still carry the
    // OLD estimate (2 rows at the stuck bootstrap average128 = 256). The
    // count comes from the page; the guards keep the formula from becoming
    // trivial. Neither a pending average nor a saved-page load takes over
    // these estimates while the person continues historical reading.
    const drawnCount = mounted().length
    expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeGreaterThan(0)
    expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeLessThan(50)
    expect(Number.parseFloat(content.style.height), `check A: ${drawnCount} drawn sources at measured128 + ${50 - drawnCount} undrawn sources at the held estimate256`).toBe(drawnCount * 128 + (50 - drawnCount) * 256)
    assertVisibleCover(region, content, 'check A')

    // A live arrival in historical mode is real but remains detached from
    // the displayed reader. Keep this negative guard so a future test cannot
    // accidentally treat an unseen live message as a displayed page load.
    const messagesBefore = useChatStore.getState().messages.length
    await act(async () => {
      useChatStore.getState().handleFrame({
        type: 'user_message', session_id: MAIN_ID, id: 'average-fixed-window-load-1', client_message_id: 'average-fixed-window-load-1',
        content: 'One more arrived row for the exact total', timestamp: '2026-12-26T13:00:00Z', seq: 101,
      } as ServerFrame)
    })
    expect(useChatStore.getState().messages.length, 'historical mode keeps the50 displayed sources despite a live arrival').toBe(messagesBefore)
    expect(useChatStore.getState().sessionsById[MAIN_ID]?.historyLiveOrder, 'the real live handler retained the arrival outside the reader').toContain('average-fixed-window-load-1')
    // Check B: a real newer page joins one saved source while reading.
    // The undrawn ordinary source adds held 128 to 6*128+44*256=12032.
    // Its physical 64 is not measured unless it is genuinely drawn.
    const beforePage = savedReadingPlace(region)
    await expectNoNewDrawnSources(region, async () => {
      await loadOneNewer(64)
      await observeLayout()
      await observeLayout()
      expect(useChatStore.getState().history.viewMode, 'a newer saved page keeps the reader historical').toBe('historical')
    })
    expectSavedReadingPlace(region, beforePage, 'after the newer saved page')
    const drawnAfter = mounted().length
    expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeGreaterThan(0)
    expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeLessThan(51)
    expect(Number.parseFloat(content.style.height), 'check B: the newer undrawn ordinary source adds held 128 to the unchanged 12032').toBe(6 * 128 + 44 * 256 + 128)

    expect(network.requests.filter(read => read.path === path), 'only the initial page and the one explicit newer page are read; the detached live frame adds no read').toHaveLength(2)
  } finally {
    mounts.disconnect()
  }
})
