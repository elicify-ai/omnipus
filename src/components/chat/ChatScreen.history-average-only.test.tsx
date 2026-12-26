// Spec D5/D-G1d: only the drawn-row average changes; undrawn rows retain
// their taken-over estimate until a real load or first draw.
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
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
const path = `/api/v1/sessions/${MAIN_ID}/messages`

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true })
})
afterEach(async () => {
  await stopStage1App()
  layout.restore()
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

it('keeps undrawn composite estimates through an80→40 average change and takes over the new average on a saved-source load', async () => {
  // Independent dataset:50 complete groups, each narration+one tool =>100
  // drawn rows. Physical outer groups remain80px in BOTH measurement phases.
  const sources = Array.from({ length: 50 }, (_, index) => entry(index + 1, {
    role: 'assistant', tool_calls: [{
      id: `average-only-${index + 1}`, tool: 'bash', content_state: 'full', status: 'success',
      parameters: { command: `printf source-${index + 1}` }, result: { content: 'Complete saved tool output' },
    }],
  }))
  for (const source of sources) {
    layout.state.rowHeights.set(source.history_position!, 80)
    layout.state.toolHeights.set(source.tool_calls![0].id, 80)
  }
  const response = page(sources, { sessionId: MAIN_ID, earlier: true, later: true, rows: 100, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, Array.from({ length: 50 }, (_, index) => pos(index + 1)), 100)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  expect(mounted().length, 'positive instrument: actual virtual items mount').toBeGreaterThan(0)
  expect(mounted().length, 'positive instrument: unmeasured/unmounted source estimates really remain').toBeLessThan(50)
  expect(historyAttachSizing(MAIN_ID), 'only tool80 is positive initially; zero narration residual is excluded').toStrictEqual({ history_limit: 30, history_min_rows: 20 })
  expect(mounted().map(row => row.getBoundingClientRect().height), 'known physical outer item height, not an estimate').toStrictEqual(Array(mounted().length).fill(80))
  expect(Number.parseFloat(content.style.height), 'unmeasured two-row estimates initially use2*80, above physical50*80').toBeGreaterThan(4000)

  const messages = useChatStore.getState().messages
  const positions = useChatStore.getState().history.readerPositions
  const generation = useChatStore.getState().history.viewGeneration
  const verbose = useChatPreferencesStore.getState().verboseChatEnabled
  const initialPrefix = content.getBoundingClientRect().top + region.scrollTop
  const initialWidth = region.getBoundingClientRect().width

  // ONLY the internal drawn-row split changes: tool40 + narration40 instead
  // of tool80 + narration0. Outer resize inputs remain80. Same message array
  // means production useCallback([historicalMessages]) retains the key function.
  for (const source of sources) layout.state.toolHeights.set(source.tool_calls![0].id, 40)
  await observeLayout()
  await observeLayout()
  await waitFor(() => expect(historyAttachSizing(MAIN_ID), 'new stable drawn rows establish A40 without width/Verbose/session/source changes').toStrictEqual({ history_limit: 60, history_min_rows: 40 }))
  expect(useChatStore.getState().messages, 'no message-array identity change can invalidate the key callback').toBe(messages)
  expect(useChatStore.getState().history.readerPositions, 'no source order/count replacement can invalidate estimates').toBe(positions)
  expect(useChatStore.getState().history.viewGeneration).toBe(generation)
  expect(useSessionStore.getState().activeSessionId).toBe(MAIN_ID)
  expect(useChatPreferencesStore.getState().verboseChatEnabled).toBe(verbose)
  expect(region.getBoundingClientRect().width).toBe(initialWidth)
  expect(content.getBoundingClientRect().top + region.scrollTop, 'no boundary-prefix change can rescue the missing dependency').toBe(initialPrefix)
  expect(mounted().map(row => row.getBoundingClientRect().height), 'no outer item-size change can invalidate the virtualizer cache').toStrictEqual(Array(mounted().length).fill(80))

  // Check A (spec D5): right after the change, with the same rows and
  // no loading, the drawn sources carry their own measured heights (the outer
  // 80 each) and every undrawn source still carries the OLD estimate (2 rows
  // at the stuck bootstrap average80 = 160). The count comes from the page;
  // the guards keep the formula from becoming trivial. The old demand of this
  // test (4000, every source at the current average) is met later, at the
  // load in check B.
  const drawnCount = mounted().length
  expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeGreaterThan(0)
  expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeLessThan(50)
  expect(Number.parseFloat(content.style.height), `check A: ${drawnCount} drawn sources at measured80 + ${50 - drawnCount} undrawn sources at the old estimate160 (the old demand was 4000; met at the load below)`).toBe(drawnCount * 80 + (50 - drawnCount) * 160)
  assertVisibleCover(region, content, 'check A')

  // Jump to the same place while the estimate is still old: the drawn rows
  // must cover the visible area — no blank (spec D5).
  await act(async () => {
    region.scrollTop = initialPrefix + 2400 // Independent source30 prefix:30*80.
    fireEvent.scroll(region)
  })
  // The browser delivers a second measurement/draw pass after the jump.
  // Only its frame and ResizeObserver edges are supplied in jsdom; the real
  // list decides the range. Full viewport coverage remains the requirement.
  await act(async () => { await new Promise<void>(resolve => requestAnimationFrame(() => { layout.flushResize(); resolve() })) })
  assertVisibleCover(region, content, 'jump with the old estimate')

  // Check B: a saved source arrives through the real newer-page action, not
  // a detached live message. The load takes over A40: every undrawn source
  // estimates at2*40=80, exactly the old demand4000, plus the new row40.
  await loadOneNewer(40)
  const drawnAfter = mounted().length
  expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeGreaterThan(0)
  expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeLessThan(51)
  expect(Number.parseFloat(content.style.height), `check B: the old demand 4000 is met at the load plus the new row of40 (${drawnAfter} drawn at measured80, ${50 - drawnAfter} undrawn re-estimated80, new row40)`).toBe(drawnAfter * 80 + (50 - drawnAfter) * 80 + 40)

  await act(async () => {
    region.scrollTop = initialPrefix + 2400 // Independent source30 prefix:30*80.
    fireEvent.scroll(region)
  })
  const row30 = region.querySelector<HTMLElement>('[data-index="30"]')
  expect(row30, 'actual recalculated prefix mounts source index30').not.toBeNull()
  expect(row30!.dataset.historyPosition).toBe(pos(31))
  expect(row30!.getBoundingClientRect().top - region.getBoundingClientRect().top, 'actual production translateY places30*80 at scroll2400').toBe(0)
  expect(mounted().length, 'real virtualization remains active after prefix recomputation').toBeLessThan(50)
  expect(network.requests.filter(read => read.path === path), 'only the initial page and the one explicit newer page are read').toHaveLength(2)
})

it('keeps undrawn estimates when only the average changes inside a fixed mounted window, then updates them on a saved-source load', async () => {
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
    // trivial. The old demand of this test (6400, every source at the current
    // average) is met later, at the load in check B.
    const drawnCount = mounted().length
    expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeGreaterThan(0)
    expect(drawnCount, 'positive instrument: sources are drawn and sources are not').toBeLessThan(50)
    expect(Number.parseFloat(content.style.height), `check A: ${drawnCount} drawn sources at measured128 + ${50 - drawnCount} undrawn sources at the old estimate256 (the old demand was 6400; met at the load below)`).toBe(drawnCount * 128 + (50 - drawnCount) * 256)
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
    // Check B: the real newer-page action appends one displayed saved source.
    // At A64,50 two-row sources are50*128=6400, plus the new row64.
    await loadOneNewer(64)
    const drawnAfter = mounted().length
    expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeGreaterThan(0)
    expect(drawnAfter, 'positive instrument: the window still shows some sources and not all').toBeLessThan(51)
    expect(Number.parseFloat(content.style.height), `check B: the old demand 6400 is met at the load plus the new row of64 (${drawnAfter} drawn at measured128, ${50 - drawnAfter} undrawn re-estimated128, new row64)`).toBe(drawnAfter * 128 + (50 - drawnAfter) * 128 + 64)

    expect(network.requests.filter(read => read.path === path), 'only the initial page and the one explicit newer page are read; the detached live frame adds no read').toHaveLength(2)
  } finally {
    mounts.disconnect()
  }
})
