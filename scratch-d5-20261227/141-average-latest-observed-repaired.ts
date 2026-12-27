import { markTrace, traceReadingPlace, traceRest, traceSizes } from './141-average-diagnostic'
// Physical DOM/source witness and real reader input. No estimate, average,
// range, measurement cache or history mode is injected into the product.
import { act, fireEvent, waitFor } from '@testing-library/react'
import { expect } from 'vitest'
import { useChatStore } from '@/store/chat'
import { expectSavedReadingPlace, savedReadingPlace } from '../tests/chat-history-paging/average-reading'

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

export function watchSavedDraws(physicalHeight: (position: string) => number) {
  const selector = '[data-index][data-history-position]'
  const heights = new Map<string, number>()
  const changed = new Set<string>()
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
    expect(height ?? readRect.call(row).height, 'the DOM witness sees the supplied physical height, never a virtual estimate').toBe(supplied)
    heights.set(position, supplied)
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
  return {
    heights, changed, capture,
    change(changePhysicalInput: () => void) {
      capture()
      phase = 1
      changePhysicalInput()
    },
    total(positions: readonly string[], logicalRows: (position: string) => number) {
      capture()
      return positions.reduce((sum, position) => sum + (heights.get(position) ?? logicalRows(position) * 80), 0)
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

export async function leaveLatestByWheel(region: HTMLElement, observeLayout: () => Promise<void>): Promise<void> {
  traceSizes(region, 'startup before the first wheel')
  await act(nextAverageScrollFrame)
  const startupMode = useChatStore.getState().history.viewMode
  if (startupMode !== 'latest') {
    const first = region.querySelector<HTMLElement>('[data-index]')
    const trace = writesToZero.get(region)?.stack ?? 'no changed write to zero recorded'
    expect(startupMode, `POINT 4: startup mode before the first wheel (wheel count 0); scrollTop=${region.scrollTop}, scrollHeight=${region.scrollHeight}, clientHeight=${region.clientHeight}, first drawn index=${first?.dataset.index}\n${trace}`).toBe('latest')
  }
  await act(async () => { region.scrollTop = region.scrollHeight; await nextAverageScrollFrame() })
  await observeLayout()
  expect(useChatStore.getState().history.viewMode, 'the real list begins following latest, not pre-seeded historical mode').toBe('latest')
  expect(region.scrollHeight, 'the newest-end starting point really overflows').toBeGreaterThan(region.clientHeight)
  expect(region.scrollHeight - region.scrollTop - region.clientHeight, 'the latest starting point is the genuine physical end').toBeLessThanOrEqual(1)
  const end = region.scrollTop
  await act(async () => {
    fireEvent.wheel(region, { deltaY: -400 })
    region.scrollTop = end - 400
    await nextAverageScrollFrame()
  })
  await observeLayout()
  await waitFor(() => expect(useChatStore.getState().history.viewMode, 'actual upward displacement after mount enters historical reading').toBe('historical'))
  expect(region.scrollTop, 'the reader physically left the latest end').toBeLessThan(end)
  await act(async () => {
    fireEvent.wheel(region, { deltaY: -region.scrollTop })
    region.scrollTop = 0
    await nextAverageScrollFrame()
  })
  await observeLayout()
  await observeLayout()
  expect(useChatStore.getState().history.viewMode, 'the explicit upward journey continues to the first loaded source').toBe('historical')
  expect(region.scrollTop, 'no measured row lies above the initial average-change reading place').toBe(0)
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
    const prefix = positions.slice(0, index).reduce((sum, item) => sum + (witness.heights.get(item) ?? logicalRows(item) * 80), 0)
    const controls = content.getBoundingClientRect().top + region.scrollTop
    const target = Math.min(controls + prefix, region.scrollHeight - region.clientHeight - 2)
    const step = `revisit ${position} (index ${index}, top ${target})`
    markTrace(step)
    await act(async () => {
      fireEvent.wheel(region, { deltaY: target - region.scrollTop })
      region.scrollTop = target
      await nextAverageScrollFrame()
    })
    const place = traceReadingPlace(region)
    traceSizes(region, `${step}: after wheel`)
    await observeLayout()
    await observeLayout()
    traceRest(region, step, place)
    traceSizes(region, `${step}: after layout settled`)
    witness.capture()
    expect(useChatStore.getState().history.viewMode, 'revisiting supplied old samples never reaches the genuine latest end').toBe('historical')
  }
  expect([...beforeChange].filter(position => !witness.changed.has(position)), 'all previously drawn old-height inputs were genuinely drawn again under the new input').toStrictEqual([])
  expect(positions.filter(position => !witness.heights.has(position)).length, 'never-drawn sources still exist; the held-estimate oracle is not vacuous').toBeGreaterThan(0)
}

export async function beginFreshLatestReturn(region: HTMLElement, observeLayout: () => Promise<void>): Promise<void> {
  expect(useChatStore.getState().history.viewMode, 'ordinary return starts from historical reading').toBe('historical')
  const positions = useChatStore.getState().history.readerPositions
  await act(async () => {
    fireEvent.wheel(region, { deltaY: region.scrollHeight })
    region.scrollTop = region.scrollHeight
    await nextAverageScrollFrame()
  })
  await observeLayout()
  await waitFor(() => expect(useChatStore.getState().history.requests.latest.status, 'real downward input starts a fresh latest HTTP request').toBe('loading'))
  const reached = savedReadingPlace(region)
  await observeLayout()
  await observeLayout()
  expect(useChatStore.getState().history.readerPositions, 'a pending latest read retains the complete old reader').toBe(positions)
  expectSavedReadingPlace(region, reached, 'while the real latest response is held back')
}

