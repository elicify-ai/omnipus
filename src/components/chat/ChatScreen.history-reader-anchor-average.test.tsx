// Requirement 3 (CHECK round 4): while a person reads older messages and the
// average changes, the row they read stays where it is on the screen — at most
// 1 px; pinned to the end, the list stays at the end. The changed row sits
// ABOVE the rows the person reads, inside the drawn range, so its ResizeObserver
// report updates the average and shifts everything below it: without anchor
// compensation the read content moves on screen by exactly that height change.
//
// "On the screen" is measured against the scrolling viewport (the region rect),
// not against the canvas — a scroll-compensated list keeps viewport-relative
// positions while everything in document space shifts. Every row has a distinct
// height, none equal to the initial 80 px estimate or to their 112.6 px mean,
// so every measured row gets a stored height and the estimate-equal boundary is
// NOT part of this file (the C1 control covers it).
import { afterAll, afterEach, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { drainVirtualScrollTimer, entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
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
const totalOf = (heights: Map<string, number>) => [...heights.values()].reduce((sum, height) => sum + height, 0)

// Distinct heights, none 80 (the initial estimate), none 112.6 (their mean).
const ANCHOR_HEIGHTS = [95, 130, 70, 150, 105, 140, 85, 160, 75, 125, 100, 145, 90, 135, 110, 155, 82, 120, 65, 115]

/** Loads the page, enters history reading, renders the real list. */
async function openReadingList(heights: Map<string, number>) {
  const positions = [...heights.keys()]
  const sources = positions.map((_position, index) => entry(index + 1, { role: 'assistant' }))
  const response = page(sources, { sessionId: MAIN_ID, rows: positions.length, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, positions, positions.length)
  network.respond('GET', path, () => json(response))
  for (const [position, height] of heights) layout.state.rowHeights.set(position, height)
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  render(<QueryClientProvider client={queryClient}><RealRows /></QueryClientProvider>)
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  const rowAt = (index: number) => mounted().find(item => Number(item.dataset.index) === index)
  // On-screen top of a row: viewport-relative (region rect), the quantity the
  // requirement bounds. Includes the virtualizer's translation and the reader's
  // scroll.
  const screenTopOf = (index: number) => {
    const row = rowAt(index)
    expect(row, `row ${index} is drawn`).toBeDefined()
    return row!.getBoundingClientRect().top - region.getBoundingClientRect().top
  }
  // Document offset of a row, the same quantity the viewport hook itself holds
  // anchors at (rect relative to the scroller plus scrollTop).
  const docOffsetOf = (index: number) => {
    const row = rowAt(index)
    expect(row, `row ${index} is drawn`).toBeDefined()
    return row!.getBoundingClientRect().top - region.getBoundingClientRect().top + region.scrollTop
  }
  return { region, mounted, rowAt, screenTopOf, docOffsetOf, heights, positions }
}

it('a +140 px growth above the rows a person reads moves nothing on screen (at most 1 px)', async () => {
  const heights = new Map(ANCHOR_HEIGHTS.map((height, index) => [pos(index + 1), height]))
  const { region, screenTopOf, docOffsetOf } = await openReadingList(heights)
  // Scroll the person's read row (row 9) to the very top of the viewport.
  await act(async () => {
    region.scrollTop = docOffsetOf(9)
    fireEvent.scroll(region)
  })
  await observeLayout()
  expect(Math.abs(screenTopOf(9)), 'setup: row 9, the row the person reads, sits at the top of the viewport').toBeLessThanOrEqual(1)
  const before = { row9: screenTopOf(9), row10: screenTopOf(10), row12: screenTopOf(12), row15: screenTopOf(15) }
  const scrollTopBefore = region.scrollTop

  // Drawn row 6 sits ABOVE the read row and grows by exactly 140 px (85 -> 225):
  // the average changes (the sample for row 6 updates), no width change, no
  // verbose change, no message change, no reader scroll.
  const grown = pos(7)
  const heightsAfter = new Map(heights)
  heightsAfter.set(grown, 225)
  layout.state.rowHeights.set(grown, 225)
  await observeLayout()

  expect(Math.abs(screenTopOf(9)), 'the read row stays at its on-screen position (at most 1 px of drift)').toBeLessThanOrEqual(1)
  expect(Math.abs(screenTopOf(10) - before.row10), 'row 10 stays within 1 px on screen').toBeLessThanOrEqual(1)
  expect(Math.abs(screenTopOf(12) - before.row12), 'row 12 stays within 1 px on screen').toBeLessThanOrEqual(1)
  expect(Math.abs(screenTopOf(15) - before.row15), 'row 15 stays within 1 px on screen').toBeLessThanOrEqual(1)
  expect(region.scrollTop - scrollTopBefore, 'the reader scroll moved by exactly the height change above the read row (+140 px)').toBe(140)
  expect([...heightsAfter.values()].reduce((sum, height) => sum + height, 0), 'setup arithmetic: the grown list is exactly 140 px taller').toBe(totalOf(heights) + 140)
})

it('pinned to the end, the list stays at the end while a drawn row above grows', async () => {
  const heights = new Map(ANCHOR_HEIGHTS.map((height, index) => [pos(index + 1), height]))
  const { region, screenTopOf } = await openReadingList(heights)
  await act(async () => {
    region.scrollTop = 999_999 // Clamped to the end by the layout boundary.
    fireEvent.scroll(region)
  })
  await observeLayout()
  // A real browser re-clamps scrollTop when content above shrinks below the
  // scroll position (synchronous reflow); this boundary clamps only at set
  // time, so the settle pass above can leave the reader a few px past the
  // true end. Setting the end again against the settled canvas is that
  // re-clamp, not a second scroll intent.
  await act(async () => {
    region.scrollTop = 999_999
    fireEvent.scroll(region)
  })
  await observeLayout()
  const distanceToEnd = () => region.scrollHeight - region.scrollTop - region.clientHeight
  expect(distanceToEnd(), 'setup: the reader is at the very end of the list').toBeLessThanOrEqual(1)
  const lastTopBefore = screenTopOf(19)

  // Drawn row 10 (above the anchored rows) grows by exactly 140 px (100 -> 240):
  // the average changes. A reader pinned to the end must stay at the end — the
  // end itself moves down by exactly 140 px.
  const grown = pos(11)
  const heightsAfter = new Map(heights)
  heightsAfter.set(grown, 240)
  layout.state.rowHeights.set(grown, 240)
  await observeLayout()

  expect(distanceToEnd(), 'the list is still at the very end (distance to end at most 1 px)').toBeLessThanOrEqual(1)
  expect(Math.abs(screenTopOf(19) - lastTopBefore), 'the last row stays where it was on screen (within 1 px)').toBeLessThanOrEqual(1)
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the end the reader is pinned to grew by exactly the height change (140 px of new content below the fold would break the pin)').toBeLessThanOrEqual(1)
  expect([...heightsAfter.values()].reduce((sum, height) => sum + height, 0), 'setup arithmetic: the grown list is exactly 140 px taller').toBe(totalOf(heights) + 140)
})

// The file scrolled a virtual list: wait out virtual-core's scrolling-reset
// timer so no timer outlives the file and dies on the torn-down window.
afterAll(async () => {
  await drainVirtualScrollTimer()
})
