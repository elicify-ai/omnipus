// C1 (CHECK round 4): a row whose measured height EQUALS its estimate at
// measurement time must keep that measured height for as long as the width and
// the verbose setting stay the same — including when the row has left the
// drawn range and when the average changes afterwards. The trap is that
// virtual-core's resizeItem stores a height only when it differs from the
// current estimate, so an estimate-equal row leaves NO entry in the cache the
// average effect restores from; the requirement says the measurement itself is
// the record, not the cache entry.
//
// Every early row below is exactly the initial 80 px estimate on purpose
// (empty average = 80). One 100 px row gives the list a stored height so the
// restore path itself is exercised, and growing row 16 (a drawn row) changes
// the average to exactly (20*80 + 100 + 280) / 22 = 90 — equal to no real
// height, so any row that falls back to the estimate shows up in the geometry.
//
// Every expected value is the sum of the heights this file sets in the layout
// boundary — after the growth: rows 0..15, 17..19 and 21 at 80 px, row 16 at
// 280 px, row 20 at 100 px → total 1980 px, row 12 at 960 px, row 18 at
// 1640 px. Nothing is read from the list's own cache or measurements.
import { afterEach, beforeEach, expect, it } from 'vitest'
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
  await drainVirtualScrollTimer()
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

// Rows 0..19 and 21 are exactly the initial 80 px estimate; row 20 (100 px) is
// the one row whose measurement differs from the estimate and therefore gets a
// cache entry at all. No width change and no verbose switch happens anywhere in
// this file, so C1's "for as long as width and verbose stay the same" holds.
const C1_HEIGHTS = [80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 80, 100, 80]

it('a measured row keeps its estimate-equal height after leaving the drawn range and across an average-only change', async () => {
  const heights = new Map(C1_HEIGHTS.map((height, index) => [pos(index + 1), height]))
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
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  const drawnSet = () => new Set(mounted().map(row => Number(row.dataset.index)))

  // Positive precondition (the estimate-equal rows were really measured): the
  // bootstrap window draws rows 0..14 and the first five sit at exactly their
  // 80 px physical height — the measurement that must be kept later.
  const drawnAtBootstrap = drawnSet()
  for (const index of [0, 1, 2, 3, 4]) {
    const row = mounted().find(item => Number(item.dataset.index) === index)
    expect(row, `setup: row ${index} is drawn at bootstrap`).toBeDefined()
    expect(row!.getBoundingClientRect().height, `setup: row ${index} was measured at its 80 px height`).toBe(80)
  }

  // The early rows leave the drawn range: scroll to the end. Rows 12..21 are
  // visible afterwards (rows 0..11 outside the drawn window, modulo overscan),
  // so rows 0..5 must now be kept by their measurement alone.
  await act(async () => {
    region.scrollTop = 999_999 // Clamped to the end: the earliest rows leave the drawn range.
    fireEvent.scroll(region)
  })
  await observeLayout()
  const drawnAfterScroll = drawnSet()
  for (const index of [0, 1, 2, 3, 4, 5]) expect(drawnAfterScroll.has(index), `setup: row ${index} has left the drawn range`).toBe(false)
  // Every one of the 22 rows was measured on this journey (bootstrap window
  // 0..14, end window ~7..21): the expected geometry below is a sum over
  // measured heights, not over guesses.
  const measured = new Set([...drawnAtBootstrap, ...drawnAfterScroll])
  for (let index = 0; index < C1_HEIGHTS.length; index++) expect(measured.has(index), `setup: row ${index} was measured on the journey`).toBe(true)
  const rowAt = (index: number) => mounted().find(item => Number(item.dataset.index) === index)
  expect(rowAt(20)!.getBoundingClientRect().height, 'setup: row 20 sits at its measured 100 px (the one stored height)').toBe(100)

  const expectGeometry = (why: string, heightsNow: Map<string, number>) => {
    const canvasTop = content.getBoundingClientRect().top
    const rows = mounted()
    let above = 0
    for (let index = 0; index < Number(rows[0]?.dataset.index ?? 0); index++) above += heightsNow.get(positions[index]) ?? 0
    for (const row of rows) {
      expect(row.getBoundingClientRect().top - canvasTop, `${why}: drawn row ${row.dataset.index} sits at the sum of the expected heights above it`).toBeCloseTo(above, 6)
      above += heightsNow.get(positions[Number(row.dataset.index)]) ?? 0
    }
    expect(content.style.height, `${why}: the canvas equals the sum of the expected heights`).toBe(`${totalOf(heightsNow)}px`)
  }
  expectGeometry('after the scroll, before any other change', heights)

  // ONLY drawn row 16's real height changes (80 -> 280): no width change, no
  // verbose change, no message-array change, no scroll. The new average is
  // (20*80 + 100 + 280) / 22 = 90 — equal to no real height in this list.
  const grown = pos(17)
  const heightsAfter = new Map(heights)
  heightsAfter.set(grown, 280)
  layout.state.rowHeights.set(grown, 280)
  const scrollTopBefore = region.scrollTop
  await observeLayout()
  expect(region.scrollTop, 'an average-only change below the read rows never moves the reader').toBe(scrollTopBefore)
  expectGeometry('after the average-only change, every measured height intact', heightsAfter)
})
