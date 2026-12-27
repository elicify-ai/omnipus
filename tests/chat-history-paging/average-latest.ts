// Physical DOM/source witness and real reader input. No estimate, average,
// range, measurement cache or history mode is injected into the product.
import { act, fireEvent, waitFor } from '@testing-library/react'
import { expect } from 'vitest'
import { useChatStore } from '@/store/chat'
import { expectSavedReadingPlace, savedReadingPlace } from './average-reading'

const writesToZero = new WeakMap<HTMLElement, Error>()

// Layer on top of the shared physical layout. Both APIs set the clamped
// position immediately; the next frame delivers one event at the final position.
export function installAverageScroll() {
  const scrollTop = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollTop')
  const scrollTo = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTo')
  if (!scrollTop?.get || !scrollTop.set || !scrollTo?.value) throw new Error('Install the history layout before the average scroll stand-in')
  const { get, set } = scrollTop
  const pending = new Map<HTMLElement, number>()
  const isRegion = (element: Element) => element.getAttribute('aria-label') === 'Conversation history'
  Object.defineProperty(HTMLElement.prototype, 'scrollTop', {
    ...scrollTop,
    set(this: HTMLElement, value: number) {
      if (!isRegion(this)) {
        set.call(this, value)
        return
      }
      const before = get.call(this) as number
      set.call(this, value)
      const after = get.call(this) as number
      if (before === after) return
      if (after === 0) writesToZero.set(this, new Error(`scrollTop ${before} → ${after} (requested ${value})`))
      if (pending.has(this)) return
      pending.set(this, requestAnimationFrame(() => {
        pending.delete(this)
        this.dispatchEvent(new Event('scroll'))
      }))
    },
  })
  Object.defineProperty(Element.prototype, 'scrollTo', {
    ...scrollTo,
    value(this: HTMLElement, first: ScrollToOptions | number, second?: number) {
      if (!isRegion(this)) {
        scrollTo.value.call(this, first, second)
        return
      }
      this.scrollTop = typeof first === 'number' ? second ?? 0 : first.top ?? this.scrollTop
    },
  })
  return () => {
    for (const frame of pending.values()) cancelAnimationFrame(frame)
    pending.clear()
    Object.defineProperty(Element.prototype, 'scrollTo', scrollTo)
    Object.defineProperty(HTMLElement.prototype, 'scrollTop', scrollTop)
  }
}

export function nextAverageScrollFrame(): Promise<void> {
  return new Promise(resolve => requestAnimationFrame(() => resolve()))
}

// A wheel event and the browser's subsequent position change are distinct.
// Let wheel-driven work commit before the position changes and emits scroll.
export async function wheelToHistoryTop(region: HTMLElement, top: number, beforeScrollEvent?: () => void): Promise<void> {
  await act(async () => { fireEvent.wheel(region, { deltaY: top - region.scrollTop }) })
  await act(nextAverageScrollFrame)
  await act(async () => {
    region.scrollTop = top
    beforeScrollEvent?.()
    await nextAverageScrollFrame()
  })
}

// Find the saved source covering an offset from fixture order and heights.
function historyPlaceAt(
  positions: readonly string[], height: (position: string) => number, offset: number,
): ReturnType<typeof savedReadingPlace> {
  let prefix = 0
  for (const position of positions) {
    const next = prefix + height(position)
    if (next > offset) return { position, top: prefix - offset }
    prefix = next
  }
  throw new Error(`The fixture has no saved source at offset ${offset}`)
}

// Read height inputs before the wheel. If a truly new measurement shrinks
// the prefix, the requested pixel can cover a different source; in that
// case prove the requested pixel and the resting saved place independently.
export async function jumpWithinHistory(
  region: HTMLElement, content: HTMLElement, positions: readonly string[], witness: ReturnType<typeof watchSavedDraws>,
  height: (position: string) => number, offset: number, observeLayout: () => Promise<void>, label: string,
): Promise<void> {
  witness.capture()
  const before = new Map(positions.map(position => [position, height(position)]))
  const place = historyPlaceAt(positions, position => before.get(position)!, offset)
  const covered = positions.slice(0, positions.indexOf(place.position) + 1)
  const absolute = content.getBoundingClientRect().top - region.getBoundingClientRect().top + region.scrollTop + offset
  await wheelToHistoryTop(region, absolute)
  await observeLayout()
  witness.capture()
  if (!covered.some(position => height(position) < before.get(position)!)) {
    expectSavedReadingPlace(region, place, label)
    return
  }
  expect(region.scrollTop, `${label}: newly measured rows do not move the requested scroll position`).toBe(absolute)
  const rest = savedReadingPlace(region)
  await act(nextAverageScrollFrame)
  await observeLayout()
  expect(region.scrollTop, `${label}: the requested position still holds after settling`).toBe(absolute)
  expectSavedReadingPlace(region, rest, `${label}: the same saved source remains visible after settling`)
}

function historyControlsAfter(region: HTMLElement, content: HTMLElement): number {
  return region.scrollHeight - (content.getBoundingClientRect().bottom - region.getBoundingClientRect().top + region.scrollTop)
}

function latestLoadingStatuses(region: HTMLElement) {
  return [...region.querySelectorAll('[role="status"]')].filter(status => status.textContent === 'Loading latest messages…')
}

export function expectFreshLatestEnd(region: HTMLElement): void {
  expect(latestLoadingStatuses(region), 'the completed fresh latest request no longer shows its loading status').toHaveLength(0)
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'takeover is checked at the genuine latest end').toBe(0)
}

function tailPlace(positions: readonly string[], height: (position: string) => number, distanceFromTail: number) {
  let remaining = distanceFromTail
  for (let index = positions.length - 1; index >= 0; index--) {
    const position = positions[index]!
    const span = height(position)
    if (remaining <= span) return { position, top: remaining - span }
    remaining -= span
  }
  throw new Error(`The fixture has no saved source ${distanceFromTail}px from the tail`)
}

export function watchSavedDraws(physicalHeight: (position: string) => number) {
  const selector = '[data-index][data-history-position]'
  const heights = new Map<string, number>()
  const changed = new Set<string>()
  const readWindows = new Set<Map<string, Set<number>>>()
  let phase = 0
  const readRect = HTMLElement.prototype.getBoundingClientRect
  const offsetHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
  if (!offsetHeight?.get) throw new Error('Install the history layout before the drawn-row witness')
  const readOffsetHeight = offsetHeight.get
  const record = (row: HTMLElement, height?: number) => {
    if (!row.isConnected || !row.matches(selector)) return
    const position = row.dataset.historyPosition!
    const supplied = physicalHeight(position)
    expect(supplied, 'every drawn saved identity has an independently supplied physical height').toBeGreaterThan(0)
    const observed = height ?? readRect.call(row).height
    expect(observed, 'the DOM witness sees the supplied physical height, never a virtual estimate').toBe(supplied)
    heights.set(position, observed)
    for (const window of readWindows) {
      const reads = window.get(position) ?? new Set<number>()
      reads.add(observed)
      window.set(position, reads)
    }
    if (phase === 1) changed.add(position)
  }
  // Layout can read a connected row and remove it before the asynchronous
  // observer gets the mutation. Record the original DOM value at read time.
  HTMLElement.prototype.getBoundingClientRect = function () {
    const rect = readRect.call(this)
    record(this, rect.height)
    return rect
  }
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    ...offsetHeight,
    get(this: HTMLElement) {
      const height = readOffsetHeight.call(this) as number
      record(this, height)
      return height
    },
  })
  const rowsWithin = (node: Node) => {
    if (!(node instanceof HTMLElement)) return
    if (node.matches(selector)) record(node)
    for (const row of node.querySelectorAll<HTMLElement>(selector)) record(row)
  }
  const collect = (records: MutationRecord[]) => {
    for (const mutation of records) {
      if (mutation.type === 'attributes') rowsWithin(mutation.target)
      for (const node of mutation.addedNodes) rowsWithin(node)
    }
  }
  const observer = new MutationObserver(collect)
  observer.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-index', 'data-history-position'] })
  const capture = () => {
    collect(observer.takeRecords())
    for (const row of document.querySelectorAll<HTMLElement>(selector)) record(row)
  }
  const heldHeight = (position: string, logicalRows: (position: string) => number) => heights.get(position) ?? logicalRows(position) * 80
  return {
    heights, changed, capture, heldHeight,
    watchReads() {
      const heights = new Map<string, Set<number>>()
      readWindows.add(heights)
      return { heights, stop: () => { readWindows.delete(heights) } }
    },
    change(changePhysicalInput: () => void) {
      capture()
      phase = 1
      changePhysicalInput()
    },
    total(positions: readonly string[], logicalRows: (position: string) => number) {
      capture()
      return positions.reduce((sum, position) => sum + heldHeight(position, logicalRows), 0)
    },
    stop() {
      try { collect(observer.takeRecords()) } finally {
        observer.disconnect()
        Object.defineProperty(HTMLElement.prototype, 'offsetHeight', offsetHeight)
        HTMLElement.prototype.getBoundingClientRect = readRect
      }
    },
  }
}

export async function leaveLatestByWheel(
  region: HTMLElement, observeLayout: () => Promise<void>, positions: readonly string[],
): Promise<void> {
  await act(nextAverageScrollFrame)
  const startupMode = useChatStore.getState().history.viewMode
  if (startupMode !== 'latest') {
    const first = region.querySelector<HTMLElement>('[data-index]')
    const trace = writesToZero.get(region)?.stack ?? 'no changed write to zero recorded'
    expect(startupMode, `startup must follow latest before the first wheel (wheel count 0); scrollTop=${region.scrollTop}, scrollHeight=${region.scrollHeight}, clientHeight=${region.clientHeight}, first drawn index=${first?.dataset.index}\n${trace}`).toBe('latest')
  }
  await act(async () => { region.scrollTop = region.scrollHeight; await nextAverageScrollFrame() })
  await observeLayout()
  expect(useChatStore.getState().history.viewMode, 'the real list begins following latest, not pre-seeded historical mode').toBe('latest')
  expect(region.scrollHeight, 'the newest-end starting point really overflows').toBeGreaterThan(region.clientHeight)
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the latest starting point is the genuine physical end').toBeLessThanOrEqual(1)
  const end = region.scrollTop
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  // All three journeys start with physical 80px rows at the recent end.
  // Count backwards from the last fixture source, not forwards through
  // estimates whose heights can change as the wheel draws new rows.
  const firstWheel = tailPlace(positions, () => 80, region.clientHeight + 400 - historyControlsAfter(region, content))
  await wheelToHistoryTop(region, end - 400)
  await observeLayout()
  await waitFor(() => expect(useChatStore.getState().history.viewMode, 'actual upward displacement after mount enters historical reading').toBe('historical'))
  expect(region.scrollTop, 'the reader physically left the latest end').toBeLessThan(end)
  expectSavedReadingPlace(region, firstWheel, 'the first wheel lands at its requested place')
  await wheelToHistoryTop(region, 0)
  await observeLayout()
  await observeLayout()
  expect(useChatStore.getState().history.viewMode, 'the explicit upward journey continues to the first loaded source').toBe('historical')
  expect(region.scrollTop, 'no measured row lies above the initial average-change reading place').toBe(0)
  const place = savedReadingPlace(region)
  expect(place.position, 'the first loaded source is physically first visible').toBe(positions[0])
}

// A first/latest placement can have drawn both end windows. Revisit that
// finite, independently witnessed set once, so old 80px samples are actually
// re-observed at 40 before asserting an exact 40px running average. Stay 2px
// above the genuine end: deliberate movement here is not a return-to-latest.
export async function revisitOldDraws(
  region: HTMLElement, content: HTMLElement, positions: readonly string[], beforeChange: ReadonlySet<string>,
  witness: ReturnType<typeof watchSavedDraws>, logicalRows: (position: string) => number,
  observeLayout: () => Promise<void>,
): Promise<void> {
  for (const position of positions.filter(item => beforeChange.has(item))) {
    witness.capture()
    if (witness.changed.has(position)) continue
    const index = positions.indexOf(position)
    const height = (item: string) => witness.heldHeight(item, logicalRows)
    const prefix = positions.slice(0, index).reduce((sum, item) => sum + height(item), 0)
    const controls = content.getBoundingClientRect().top - region.getBoundingClientRect().top + region.scrollTop
    const target = Math.min(controls + prefix, region.scrollHeight - region.clientHeight - 2)
    await jumpWithinHistory(region, content, positions, witness, height, target - controls, async () => {
      await observeLayout()
      await observeLayout()
    }, 'the revisit lands at its requested place')
    expect(useChatStore.getState().history.viewMode, 'revisiting supplied old samples never reaches the genuine latest end').toBe('historical')
  }
  expect([...beforeChange].filter(position => !witness.changed.has(position)), 'all previously drawn old-height inputs were genuinely drawn again under the new input').toStrictEqual([])
  expect(positions.filter(position => !witness.heights.has(position)).length, 'never-drawn sources still exist; the held-estimate oracle is not vacuous').toBeGreaterThan(0)
}

// Previsit the few rows that the real list may briefly draw above its old
// window while making room for the incoming source. Leave the far prefix alone.
export async function measureAbovePageWindow(
  region: HTMLElement, content: HTMLElement, positions: readonly string[], witness: ReturnType<typeof watchSavedDraws>,
  height: (position: string) => number, observeLayout: () => Promise<void>,
): Promise<void> {
  const place = savedReadingPlace(region)
  const index = positions.indexOf(place.position)
  expect(index, 'the reader is far enough inside the window to previsit five earlier rows').toBeGreaterThanOrEqual(5)
  const prefix = (end: number) => positions.slice(0, end).reduce((sum, position) => sum + height(position), 0)
  const controls = () => content.getBoundingClientRect().top - region.getBoundingClientRect().top + region.scrollTop
  const higher = prefix(index - 5)
  await jumpWithinHistory(region, content, positions, witness, height, higher, async () => {
    await observeLayout()
    await observeLayout()
  }, 'the previsit lands above the historical page-load window')
  const target = prefix(index) - place.top
  await wheelToHistoryTop(region, controls() + target)
  await observeLayout()
  await observeLayout()
  witness.capture()
  expectSavedReadingPlace(region, place, 'the previsit returns to the same historical page-load place')
}

export async function beginFreshLatestReturn(
  region: HTMLElement, observeLayout: () => Promise<void>, positions: readonly string[], witness: ReturnType<typeof watchSavedDraws>,
  height: (position: string) => number, loadingStatusHeight: number,
): Promise<void> {
  expect(useChatStore.getState().history.viewMode, 'ordinary return starts from historical reading').toBe('historical')
  const reader = useChatStore.getState().history.readerPositions
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  // Draw the last viewport before the final two-pixel move. That lets us see
  // the saved line at the requested end before the scroll event starts a read.
  const nearEnd = region.scrollHeight - region.clientHeight - 2
  if (region.scrollTop !== nearEnd) {
    const controls = content.getBoundingClientRect().top - region.getBoundingClientRect().top + region.scrollTop
    await jumpWithinHistory(region, content, positions, witness, height, nearEnd - controls, observeLayout,
      'the reader reaches two pixels above the historical end without a latest read')
  }
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the reader stops two pixels short before requesting latest').toBe(2)
  expect(useChatStore.getState().history.requests.latest.status, 'the near-end stop did not request latest').toBe('idle')
  const trailingBefore = historyControlsAfter(region, content)
  const expectedEnd = tailPlace(positions, height, region.clientHeight - trailingBefore)
  await wheelToHistoryTop(region, region.scrollHeight, () => {
    expect(latestLoadingStatuses(region), 'the loading status has not appeared before scroll is delivered').toHaveLength(0)
    expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the wheel reaches the old window end before loading starts').toBe(0)
    expectSavedReadingPlace(region, expectedEnd, 'first visible saved line before the latest request starts')
  })
  await observeLayout()
  await waitFor(() => expect(useChatStore.getState().history.requests.latest.status, 'real downward input starts a fresh latest HTTP request').toBe('loading'))
  expect(latestLoadingStatuses(region), 'exactly one pending latest status extends the scroller').toHaveLength(1)
  expect(historyControlsAfter(region, content) - trailingBefore, 'the extra space comes only from the latest loading status').toBe(loadingStatusHeight)
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the pending loading status is the entire gap below the old end').toBe(loadingStatusHeight)
  expectSavedReadingPlace(region, expectedEnd, 'the loading status does not move the saved line')
  await observeLayout()
  await observeLayout()
  expect(useChatStore.getState().history.readerPositions, 'a pending latest read retains the complete old reader').toBe(reader)
  expectSavedReadingPlace(region, expectedEnd, 'while the real latest response is held back')
}
