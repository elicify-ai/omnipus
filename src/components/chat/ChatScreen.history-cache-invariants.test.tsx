// Cache-invariant controls for the two measurement effects of the virtualized
// history list (CHECK round 3, findings F2/F3), on the REAL list through the
// same deterministic jsdom boundary as the neighbouring average tests.
//
// F2 — every stored row height must survive an average-only change, including
// rows outside the drawn range: virtual-core's resizeItem stores a height only
// when it differs from the current estimate, and the average effect rebuilds
// all offsets from the restored map. A partially restored map moves off-screen
// rows onto the new average, which shifts the total and the content under the
// reader even though nothing visible changed.
//
// F3 — a width change and the verbose switch may change every row's height, so
// the stored heights must be DROPPED (not kept): drawn rows are re-measured to
// their new real heights and rows outside the drawn range ride the estimate
// until drawn again. A kept stale height or a skipped re-measure shows up in
// the total and in the position of the first drawn row. A positively silent
// saved row (draws nothing) must keep contributing exactly zero.
//
// Every expected value is computed from the physical heights this file sets in
// the layout boundary, never from what the code gives. The post-change lists
// are uniform on purpose: with every drawn row sampling the same height the
// new average is exactly that height, so an off-screen row's estimate equals
// its real height and the expected total is the sum of the file's own heights.
import { afterAll, afterEach, beforeEach, expect, it, vi } from 'vitest'
import { Profiler } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatPreferencesStore } from '@/store/chatPreferences'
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
    {/* C3: the commit counter wraps the real list; on the healthy path the
        guard's limit stays Infinity and this is pure bookkeeping. */}
    <Profiler id="history-list" onRender={onGuardedRender}>
      <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
    </Profiler>
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}
async function observeLayout() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}
const totalOf = (heights: Map<string, number>) => [...heights.values()].reduce((sum, height) => sum + height, 0)

// C3 (CHECK round 4): with the endless-re-render faults planted, the verbose
// test used to spin the loop for minutes and die in the runner's heap before
// any assertion could report. Two independent signals fail it fast, and both
// are observations the blocked thread still performs — unlike a timer, which a
// blocked thread can never fire:
//   1. React reports the runaway as "Maximum update depth exceeded" (error
//      #185) on console.error while the loop is still spinning; the FIRST
//      report is turned into a thrown failure, breaking out of the act() that
//      started the loop.
//   2. React's Profiler fires onRender for every commit; past the ceiling the
//      test throws, so a loop variant that spins without ever reporting the
//      abort still cannot run on.
// Healthy runs stay far below the ceiling (the switch settles in a handful of
// commits; round-3 green runs never reported the abort), so neither signal can
// fire on the path the geometry checks below verify.
const rerenderGuard = { limit: Number.POSITIVE_INFINITY, count: 0 }
function onGuardedRender(): void {
  rerenderGuard.count++
  const limit = rerenderGuard.limit
  if (rerenderGuard.count > limit) {
    rerenderGuard.limit = Number.POSITIVE_INFINITY
    throw new Error('the endless re-render came back: more than ' + limit + ' commits after the verbose switch — the switch must settle, not loop')
  }
}
async function failFastOnEndlessRerender(run: () => Promise<unknown>): Promise<void> {
  const original = console.error
  const spy = vi.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
    if (args.some(arg => typeof arg === 'string' && /Maximum update depth/.test(arg))) {
      spy.mockRestore()
      throw new Error('the endless re-render came back: React reported "Maximum update depth exceeded" during the verbose switch — the switch must settle, not loop')
    }
    original(...(args as Parameters<typeof console.error>))
  })
  try {
    await run()
  } finally {
    spy.mockRestore()
    rerenderGuard.limit = Number.POSITIVE_INFINITY
  }
}

/**
 * Loads `heights` (keyed by history position, in drawn order) as a page of
 * saved assistant rows, enters history reading, renders the real list and
 * scrolls the earliest rows out of the drawn range. `silentIndex` marks one
 * positively silent saved row (draws nothing, 0 px). All expected geometry is
 * derived only from the `heights` map.
 */
async function openScrolledList(heights: Map<string, number>, silentIndex: number | null, outOfRange: number) {
  const positions = [...heights.keys()]
  const sources = positions.map((_position, index) => {
    if (index === silentIndex) return entry(index + 1, { role: 'assistant', content: '' })
    return entry(index + 1, { role: 'assistant' })
  })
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
  await act(async () => {
    region.scrollTop = 999_999 // Clamped to the end: the earliest rows leave the drawn range.
    fireEvent.scroll(region)
  })
  await observeLayout()
  const drawn = mounted().map(row => Number(row.dataset.index))
  expect(drawn.length, 'setup: the scrolled list draws a window, not everything').toBeGreaterThan(0)
  expect(drawn[0], 'setup: the earliest rows are outside the drawn range').toBeGreaterThan(outOfRange - 1)
  return {
    region, content, mounted, positions,
    expectGeometry(why: string, heightsNow: Map<string, number>) {
      const canvasTop = content.getBoundingClientRect().top
      const rows = mounted()
      let above = 0
      for (let index = 0; index < Number(rows[0]?.dataset.index ?? 0); index++) above += heightsNow.get(positions[index]) ?? 0
      for (const row of rows) {
        expect(row.getBoundingClientRect().top - canvasTop, `${why}: drawn row ${row.dataset.index} sits at the sum of the expected heights above it`).toBeCloseTo(above, 6)
        above += heightsNow.get(positions[Number(row.dataset.index)]) ?? 0
      }
      expect(content.style.height, `${why}: the canvas equals the sum of the expected heights`).toBe(`${totalOf(heightsNow)}px`)
    },
  }
}

// Twenty saved rows, distinct heights, none equal to the initial 80 px
// estimate or to their own mean (116.75), so every row gets a stored height
// when it is measured and no stored height ever equals the average a lost
// height would fall back to.
const F2_HEIGHTS = [120, 90, 140, 110, 160, 85, 130, 100, 150, 70, 105, 95, 135, 125, 115, 145, 65, 155, 75, 165]

it('every stored row height survives an average-only change, including rows outside the drawn range', async () => {
  const heights = new Map(F2_HEIGHTS.map((height, index) => [pos(index + 1), height]))
  const { region, content, mounted, expectGeometry } = await openScrolledList(heights, null, 5)
  expectGeometry('after the scroll, every row measured', heights)
  const drawnBefore = mounted().map(row => Number(row.dataset.index))
  const scrollTop = region.scrollTop
  const firstTop = mounted()[0].getBoundingClientRect().top - content.getBoundingClientRect().top + scrollTop

  // ONLY the drawn row 16's real height changes (65 -> 300): no width change,
  // no verbose change, no message-array change, no scroll. The new average is
  // (2335 - 65 + 300) / 20 = 128.5, equal to no real height.
  const grown = pos(17)
  const heightsAfter = new Map(heights)
  heightsAfter.set(grown, 300)
  layout.state.rowHeights.set(grown, 300)
  await observeLayout()
  expect(region.scrollTop, 'an average-only change never moves the reader').toBe(scrollTop)
  expect(mounted().map(row => Number(row.dataset.index)), 'no row remounts: the drawn window is stable').toStrictEqual(drawnBefore)
  expect(mounted()[0].getBoundingClientRect().top - content.getBoundingClientRect().top + region.scrollTop, 'the content under the reader does not shift: the stored heights of the out-of-range rows still hold').toBe(firstTop)
  expectGeometry('after the average-only change, all stored heights intact', heightsAfter)
})

// Twenty rows with distinct heights plus one positively silent saved row
// (index 3): the silent row draws nothing, measures 0 px and must keep
// contributing exactly zero across a width change.
const F3_HEIGHTS = [120, 90, 140, 0, 110, 160, 85, 130, 100, 150, 70, 105, 95, 135, 125, 115, 145, 65, 155, 75]

it('a width change re-measures the drawn rows and drops the stored heights, keeping the silent saved row at zero', async () => {
  const heights = new Map(F3_HEIGHTS.map((height, index) => [pos(index + 1), height]))
  const { region, content, mounted, expectGeometry } = await openScrolledList(heights, 3, 5)
  expectGeometry('after the scroll, every drawn row measured at the old width', heights)
  expect(mounted().some(row => Number(row.dataset.index) === 3), 'setup: the silent saved row is outside the drawn range').toBe(false)
  expect(mounted().some(row => Number(row.dataset.index) === 19), 'setup: the last row is drawn').toBe(true)

  // A narrower window re-wraps every saved row taller: each row becomes exactly
  // 170 px and the silent row stays 0. The new average is exactly 170, so the
  // out-of-range rows' estimates equal their new real heights.
  const heightsAfter = new Map([...heights].map(([position, height]) => [position, height === 0 ? 0 : 170]))
  layout.state.width = 640
  for (const [position, height] of heightsAfter) layout.state.rowHeights.set(position, height)
  await observeLayout()
  await observeLayout()
  expect(region.scrollTop, 'the reader keeps a scrolled position across the width change').toBeGreaterThan(0)
  const drawnAfterWidth = mounted().map(row => Number(row.dataset.index))
  for (const index of [0, 1, 2, 3, 4, 5]) expect(drawnAfterWidth, `row ${index} stays out of the drawn range, so its stored height is still the only record of it`).not.toContain(index)
  expect(content.style.height, 'the canvas equals the new heights: drawn rows re-measured, out-of-range rows riding an estimate equal to their new real height, silent row zero').toBe(`${totalOf(heightsAfter)}px`)
  expectGeometry('after the width change', heightsAfter)
})

// The verbose switch re-lays out revealed content; every drawn row re-wraps to
// exactly 170 px and the silent row stays 0. The switch is the store-level
// trigger of the list's second measurement effect; the physical re-wrap is a
// layout-boundary input, exactly as for the width change above. (Saved rows
// carrying delegate tool calls are not used here: in this boundary such rows
// drew no rows at all, which is a fixture surface of its own, not part of this
// cache-invariant control.)
it('the verbose switch re-measures the drawn rows and drops the stored heights, keeping the silent saved row at zero', async () => {
  const heights = new Map(F3_HEIGHTS.map((height, index) => [pos(index + 1), height]))
  const { content, mounted, expectGeometry } = await openScrolledList(heights, 3, 5)
  expectGeometry('after the scroll, every drawn row measured without verbose', heights)

  const heightsAfter = new Map([...heights].map(([position, height]) => [position, height === 0 ? 0 : 170]))
  for (const [position, height] of heightsAfter) layout.state.rowHeights.set(position, height)
  // C3: armed only around the switch and its re-measure; a healthy switch
  // settles in a handful of commits, far below the ceiling.
  rerenderGuard.count = 0
  rerenderGuard.limit = 300
  await failFastOnEndlessRerender(async () => {
    await act(async () => {
      useChatPreferencesStore.getState().setVerboseChatEnabled(true)
    })
    await observeLayout()
    await observeLayout()
  })
  const drawnAfterVerbose = mounted().map(row => Number(row.dataset.index))
  for (const index of [0, 1, 2, 3, 4, 5]) expect(drawnAfterVerbose, `row ${index} stays out of the drawn range, so its stored height is still the only record of it`).not.toContain(index)
  expect(content.style.height, 'the canvas equals the new heights after the verbose switch: drawn rows re-measured, out-of-range rows riding an estimate equal to their new real height, silent row zero').toBe(`${totalOf(heightsAfter)}px`)
  expectGeometry('after the verbose switch', heightsAfter)
})

// The file scrolled a virtual list: wait out virtual-core's scrolling-reset
// timer so no timer outlives the file and dies on the torn-down window.
afterAll(async () => {
  await drainVirtualScrollTimer()
})
