import { installTrace, markTrace, traceMissing, traceReadingPlace, traceRest, traceSizes } from './141-average-diagnostic'
// Spec D5/D-G1d: a new average waits while a historical reader is near the
// recent end, including through a saved-page load. Only a deliberate return
// to the genuine latest end takes it over. Real list, virtualizer and viewport;
// only the browser layout and HTTP boundary are deterministic.
import { afterEach, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { historyAttachSizing } from '@/lib/chat-history-sizing'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from '@/components/chat/ChatMessageList'
import { MAIN_ID, json } from '../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../tests/l1-room-ui/stage1-harness'
import { deferred, drainVirtualScrollTimer, entry, expectValidPage, page, pos } from '../tests/chat-history-paging/fixtures'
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
    await drainVirtualScrollTimer()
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

// Physical outer heights stay 80 throughout; only internal logical samples
// change. Never-drawn sources above the reader make the held estimate visible.
it('keeps above-reader estimates through a split change and older page, then takes the exact fresh latest total', async () => {
  const sources = Array.from({ length: 50 }, (_, index) => entry(index + 2, {
    role: 'assistant', tool_calls: [{
      id: `above-reader-${index + 2}`, tool: 'bash', content_state: 'full', status: 'success',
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
    const response = page(sources, { sessionId: MAIN_ID, earlier: true, rows: 100, info: { limit: 100, min_rows: 20 } })
    expectValidPage(response, sources.map(source => source.history_position!), 100)
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'genuine newest opening query').toStrictEqual({ limit: '100', min_rows: '20' })
      return json(response)
    })
    await act(async () => { await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 }) })
    render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
    await observeLayout()
    const region = screen.getByRole('region', { name: 'Conversation history' })
    const content = region.querySelector<HTMLElement>('[data-history-content]')!
    const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
    const total = () => Number.parseFloat(content.style.height)
    await leaveLatestByWheel(region, observeLayout)
    witness.capture()
    const oldSamples = new Set(witness.heights.keys())
    const positions = useChatStore.getState().history.readerPositions
    expect(oldSamples.size, 'old positive samples were physically drawn').toBeGreaterThan(0)
    expect(oldSamples.size, 'never-drawn sources still use the initial two-row estimate').toBeLessThan(50)
    expect(historyAttachSizing(MAIN_ID), 'initial positive tool samples are 80; zero narration is excluded').toStrictEqual({ history_limit: 30, history_min_rows: 20 })

    // Preparation is already historical: the newest tool stays 80 while the
    // others become 40+40. Even here, pending averages cannot reprice sources.
    markTrace('80 to 40 preparation except newest')
    witness.change(() => {
      for (const source of sources.slice(0, -1)) layout.state.toolHeights.set(source.tool_calls![0].id, 40)
    })
    await observeLayout()
    await observeLayout()
    expect(total(), 'preparation preserves every held estimate, not merely the later precondition').toBe(witness.total(positions, () => 2))
    const controls = content.getBoundingClientRect().top + region.scrollTop
    markTrace('approach first historical band')
    await act(async () => {
      fireEvent.wheel(region, { deltaY: controls + 10 * 80 - region.scrollTop })
      region.scrollTop = controls + 10 * 80
      await nextAverageScrollFrame()
    })
    const afterWheel106 = traceReadingPlace(region)
    traceSizes(region, 'approach first historical band: after wheel')
    await observeLayout()
    await observeLayout()
    traceRest(region, 'approach first historical band', afterWheel106)
    traceSizes(region, 'approach first historical band: after layout settled')
    await revisitOldDraws(region, content, positions, oldSamples, witness, () => 2, observeLayout)
    markTrace('approach recent end, stop 2px short')
    await act(async () => {
      const target = region.scrollHeight - region.clientHeight - 2
      fireEvent.wheel(region, { deltaY: target - region.scrollTop })
      region.scrollTop = target
      await nextAverageScrollFrame()
    })
    const afterWheel119 = traceReadingPlace(region)
    traceSizes(region, 'approach recent end, stop 2px short: after wheel')
    await observeLayout()
    await observeLayout()
    traceRest(region, 'approach recent end, stop 2px short', afterWheel119)
    traceSizes(region, 'approach recent end, stop 2px short: after layout settled')
    witness.capture()
    const sampled = sources.filter(source => witness.heights.has(source.history_position!))
    expect(sampled.length, 'finite physical visits sample at least 32 complete groups').toBeGreaterThanOrEqual(32)
    expect(sampled.length, 'at least one whole source remains never drawn').toBeLessThan(50)
    expect(mounted().some(row => row.dataset.historyPosition === pos(51)), 'the sole remaining 80px tool is genuinely drawn').toBe(true)
    const beforePlace = savedReadingPlace(region)
    const firstVisible = positions.indexOf(beforePlace.position)
    expect(positions.slice(0, firstVisible).filter(position => !witness.heights.has(position)).length, 'held estimates exist above the physically visible reader').toBeGreaterThan(0)
    // n sampled groups supply (2*n-1) positive logical rows totalling 80*n:
    // two 40s per group except one 80. For n>=32, page sizing is 60/40.
    expect(historyAttachSizing(MAIN_ID), 'the independent positive samples give a 60-row target and 40-row floor before the final split').toStrictEqual({ history_limit: 60, history_min_rows: 40 })
    expect(useChatStore.getState().history.viewMode, 'preparation has not returned to latest').toBe('historical')
    markTrace('retained-total assertion')
    witness.capture()
    traceMissing(positions, witness.heights, () => 2)
    expect(total(), 'all retained estimates still come from the independent old-height witness').toBe(witness.total(positions, () => 2))
    expect(total(), 'precondition: never-drawn groups above the reader carry more than their physical 80').toBeGreaterThan(4000)
    const totalBeforeChange = total()
    const drawnSetBefore = mounted().map(row => row.dataset.index)
    const messages = useChatStore.getState().messages
    const newest = sources.at(-1)!
    expect(layout.state.toolHeights.get(newest.tool_calls![0].id), 'only the newest remaining positive 80 sample changes').toBe(80)
    markTrace('final tool split')
    layout.state.toolHeights.set(newest.tool_calls![0].id, 40)
    await observeLayout()
    await observeLayout()
    traceSizes(region, 'after final tool split')
    expect(historyAttachSizing(MAIN_ID), 'all retained positive logical samples are now 40').toStrictEqual({ history_limit: 60, history_min_rows: 40 })
    expect(useChatStore.getState().messages, 'no message-array replacement rescues the estimates').toBe(messages)
    expect(mounted().map(row => row.getBoundingClientRect().height), 'physical outer heights do not change').toStrictEqual(Array(mounted().length).fill(80))
    expect(mounted().map(row => row.dataset.index), 'check A: the exact drawn set stays the same through the final split').toStrictEqual(drawnSetBefore)
    // Floating per-row sums allow at most 0.01px; never whole-pixel drift.
    expect(Math.abs(total() - totalBeforeChange), 'check A: pending average does not move the held total').toBeLessThanOrEqual(0.01)
    expect(total(), 'check A also equals the independent physical/held estimate formula').toBe(witness.total(positions, () => 2))
    expectSavedReadingPlace(region, beforePlace, 'through the final above-reader average change')

    const older = page([entry(1)], { sessionId: MAIN_ID, later: true, rows: 1, info: { mode: 'older', limit: 20, min_rows: 1, stop_reason: 'end' } })
    expectValidPage(older, [pos(1)], 1)
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'the older request uses the actual first-position boundary').toStrictEqual({ before: pos(2), limit: '20', min_rows: '1' })
      return json(older)
    })
    const beforePage = savedReadingPlace(region)
    await expectNoNewDrawnSources(region, async () => {
      await act(async () => { await useChatStore.getState().loadOlderHistory(MAIN_ID, { limit: 20, min_rows: 1 }) })
      await observeLayout()
      await observeLayout()
      expect(useChatStore.getState().history.viewMode, 'a page commit cannot take over a pending average').toBe('historical')
      expect(Math.abs(total() - (totalBeforeChange + 80)), 'the undrawn ordinary source adds held 80, not its as-yet-unmeasured physical 40').toBeLessThanOrEqual(0.01)
    })
    expect(useChatStore.getState().history.requests.older, 'the older page actually committed').toMatchObject({ status: 'idle', error: null })
    expect(useChatStore.getState().messages.length, 'exactly one saved source joins the reader').toBe(51)
    expect(useChatStore.getState().history.readerPositions[0], 'the displayed new source is the response source').toBe(pos(1))
    expectSavedReadingPlace(region, beforePage, 'after the historical page')

    // A legal 60-logical-row latest page selects 30 complete groups, 22..51.
    const latestSources = sources.slice(-30)
    const latest = page(latestSources, { sessionId: MAIN_ID, earlier: true, rows: 60, info: { mode: 'latest', limit: 60, min_rows: 40 } })
    expectValidPage(latest, Array.from({ length: 30 }, (_, index) => pos(index + 22)), 60)
    const held = deferred<Response>()
    network.respond('GET', path, request => {
      expect(Object.fromEntries(new URLSearchParams(request.query)), 'ordinary latest return requests its declared bounded fresh page').toStrictEqual({ limit: '60', min_rows: '40' })
      return held.promise
    })
    await beginFreshLatestReturn(region, observeLayout)
    await act(async () => { held.resolve(json(latest)) })
    await observeLayout()
    await observeLayout()
    await waitFor(() => expect(useChatStore.getState().history.viewMode, 'only a successful fresh latest commit resumes following').toBe('latest'))
    expect(useChatStore.getState().history.requests.latest).toMatchObject({ status: 'idle', error: null })
    expect(useChatStore.getState().history.readerPositions, 'final reader contains exactly the legal fresh page').toStrictEqual(latestSources.map(source => source.history_position!))
    expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'takeover is checked at the genuine latest end').toBeLessThanOrEqual(1)
    expect(mounted().length, 'latest still draws a real nonempty window').toBeGreaterThan(0)
    expect(mounted().length, 'latest does not draw the full fresh page').toBeLessThan(30)
    expect(total(), 'latest takes exactly 30 complete physical 80px groups').toBe(30 * 80)
    expect(network.requests.filter(read => read.path === path), 'only the opening, one older page and fresh latest return are read').toHaveLength(3)
  } finally { witness.stop() }
})
