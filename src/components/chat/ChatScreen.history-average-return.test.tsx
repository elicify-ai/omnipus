import { afterEach, beforeAll, beforeEach, expect, it } from 'vitest'
import { act, fireEvent, screen } from '@testing-library/react'
import { useRoomStore } from '@/store/rooms'
import { entry, json, loadRoomScreen, Network, openRoom, resetRealStores, ROOM_ID, snapshot, stopHarness } from '../../../tests/l1-room-ui/harness'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import { installAverageScroll, jumpWithinHistory, watchSavedDraws, wheelToHistoryTop } from '../../../tests/chat-history-paging/average-latest'
import { expectSavedReadingPlace } from '../../../tests/chat-history-paging/average-reading'

const previousHeight = 80
const sampledHeight = 40
const viewportHeight = 36 // Smaller than either physical row; one tail row can cover it.
const lastScroll = 8 // An actual move, but small enough to stay on the last row.
let layout: ReturnType<typeof installHistoryLayout>
let restoreScroll: ReturnType<typeof installAverageScroll>

beforeAll(async () => { await loadRoomScreen() })
beforeEach(() => {
  resetRealStores()
  layout = installHistoryLayout({ virtual: true, hidden: true })
  layout.state.height = viewportHeight
  restoreScroll = installAverageScroll()
})
afterEach(() => {
  try { stopHarness() } finally { restoreScroll(); layout.restore() }
})

const roomState = () => useRoomStore.getState().rooms[ROOM_ID]!
const endGap = (region: HTMLElement) => region.scrollHeight - region.clientHeight - region.scrollTop
const mounted = (region: HTMLElement) => Array.from(region.querySelectorAll<HTMLElement>('[data-index][data-history-position]'))

async function observeLayout() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}

it('takes over the group history average on an ordinary return without a page read or a new drawn row', async () => {
  // One stable logical row per saved group entry, no tool or streaming rows.
  const entryCount = 60
  const entries = Array.from({ length: entryCount }, (_, index) => {
    const seq = index + 1
    return entry({ id: `return-message-${seq}`, seq, client_message_id: `return-client-${seq}`, text: `Saved group message ${seq}` })
  })
  const positions = entries.map(({ seq }) => `room:${seq}`)
  const last = positions.at(-1)!
  for (const position of positions) layout.state.rowHeights.set(position, previousHeight)
  const network = new Network()
  // The shared list fetches these catalogs on mount, before reading history.
  network.respond('GET', '/api/v1/skills', () => json([]))
  network.respond('GET', '/api/v1/commands', () => json([]))
  const witness = watchSavedDraws(position => layout.state.rowHeights.get(position)!)
  try {
    const { socket } = await openRoom(network, snapshot({ seq: entryCount, entries, has_older: false }))
    await observeLayout()
    await observeLayout()
    const region = screen.getByRole('region', { name: 'Conversation history' })
    const content = region.querySelector<HTMLElement>('[data-history-content]')!
    const total = () => Number.parseFloat(content.style.height)
    expect(roomState().entries.map(({ id, seq }) => [id, seq]), 'the real room snapshot loaded the exact complete sequence').toStrictEqual(entries.map(({ id, seq }) => [id, seq]))
    expect(roomState().hasOlder, 'the room snapshot fully covers the saved range').toBe(false)
    expect(screen.queryByRole('button', { name: 'Return to latest' }), 'the group starts following latest before any test input').toBeNull()
    expect(endGap(region), 'the starting point is the physical latest end').toBe(0)
    expect(total(), 'sixty one-row sources at 80px measured or estimated').toBe(entryCount * previousHeight)
    expectSavedReadingPlace(region, { position: last, top: viewportHeight - previousHeight }, 'at latest before reading')

    // Wheel intent commits a frame before changing scrollTop. This deliberately
    // excludes an unrelated redraw between the position write and its scroll event.
    await wheelToHistoryTop(region, region.scrollTop - 24)
    await observeLayout()
    expect(roomState().viewMode, 'a real upward scroll leaves latest-following').toBe('historical')
    expect(endGap(region), 'the history reader is away from the latest edge').toBeGreaterThan(lastScroll)
    expectSavedReadingPlace(region, { position: last, top: viewportHeight - previousHeight + 24 }, 'after scrolling upward')
    const originalDraws = new Set(witness.heights.keys())
    const originalSources = roomState().entries
    const physical = (position: string) => witness.heights.get(position) ?? previousHeight
    witness.change(() => { for (const position of positions) layout.state.rowHeights.set(position, sampledHeight) })
    await observeLayout()
    await observeLayout()

    // Re-observe the finite set of old, larger samples at their new physical
    // size. The undrawn middle must not be used to manufacture a new average.
    const prefixControls = () => content.getBoundingClientRect().top + region.scrollTop - region.getBoundingClientRect().top
    for (const [index, position] of positions.entries()) {
      if (!originalDraws.has(position) || witness.changed.has(position)) continue
      const prefix = positions.slice(0, index).reduce((sum, item) => sum + physical(item), 0)
      const target = Math.min(prefix, region.scrollHeight - region.clientHeight - lastScroll - prefixControls())
      await jumpWithinHistory(region, content, positions, witness, physical, target, observeLayout, 'revisit a previously drawn group entry')
    }
    await wheelToHistoryTop(region, region.scrollHeight - region.clientHeight - lastScroll)
    await observeLayout()
    await observeLayout()
    witness.capture()
    expect(roomState().viewMode, 'all sampling finished while the reader was still historical').toBe('historical')
    expect(endGap(region), 'stop exactly eight pixels short before returning').toBe(lastScroll)
    expectSavedReadingPlace(region, { position: last, top: viewportHeight - layout.state.controlHeight + lastScroll - sampledHeight }, 'while the end is still short')
    expect([...originalDraws].filter(position => !witness.changed.has(position)), 'no old 80px sample was left unobserved').toStrictEqual([])
    expect([...witness.heights.values()].every(height => height === sampledHeight), 'all physically witnessed one-row samples are 40px').toBe(true)
    const undrawn = positions.filter(position => !witness.heights.has(position))
    expect(undrawn.length, 'never-drawn entries make the held estimate observable').toBeGreaterThan(0)
    const drawnCount = positions.length - undrawn.length
    expect(drawnCount, 'there are real physical samples for the new average').toBeGreaterThan(0)
    expect(total(), 'before returning: measured 40px rows plus never-drawn rows at the old 80px estimate').toBe(drawnCount * sampledHeight + undrawn.length * previousHeight)

    const oldWindow = mounted(region)
    expect(oldWindow.map(row => row.dataset.historyPosition), 'the last row plus five overscan rows are drawn').toStrictEqual(positions.slice(-6))
    const httpCount = network.requests.length
    const socketCount = socket.sent.length
    // Group chat keeps its live tail in the window. Ordinary wheel input is
    // the only trigger here: no fresh snapshot, click, mode write or resize.
    await wheelToHistoryTop(region, region.scrollHeight, () => {
      expect(endGap(region), 'the downward move reaches the real old end').toBe(0)
      expectSavedReadingPlace(region, { position: last, top: viewportHeight - layout.state.controlHeight - sampledHeight }, 'at the requested end before the scroll event')
    })
    expect(roomState().viewMode, 'ordinary scrolling alone resumes latest-following').toBe('latest')
    expect(total(), 'at latest: all sixty one-row sources are measured or estimated at 40px, exactly 2400px').toBe(entryCount * sampledHeight)
    // Let the virtualizer's 150ms browser scroll-end debounce finish before
    // proving that the settled return still issued no request.
    await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 150)) })
    expect(total(), 'the latest total stays exact after scroll settles').toBe(entryCount * sampledHeight)
    expect(roomState().entries, 'the original saved source list was not replaced or extended').toBe(originalSources)
    expect(network.requests.slice(httpCount), 'no additional HTTP request during the return').toStrictEqual([])
    expect(socket.sent.slice(socketCount), 'no additional socket request during the return').toStrictEqual([])
    expect(network.unexpected).toStrictEqual([])
    const latestWindow = mounted(region)
    expect(latestWindow).toHaveLength(oldWindow.length)
    for (const [index, row] of oldWindow.entries()) expect(latestWindow[index], 'the same physical node remains drawn').toBe(row)
    expect(undrawn.filter(position => witness.heights.has(position)), 'the same undrawn entries still need estimates').toStrictEqual([])
    expect(endGap(region), 'the recomputed list settles at the genuine latest end').toBe(0)
    expectSavedReadingPlace(region, { position: last, top: viewportHeight - sampledHeight }, 'following latest with the new estimate')
  } finally { witness.stop() }
})
