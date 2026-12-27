// A controlled browser boundary for the real reader hook. Layout and the
// drawn range are inputs; moving scrollTop does not deliver a scroll event.
import { useRef } from 'react'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { expect, vi } from 'vitest'
import { useHistoryViewport } from '../../src/components/chat/useHistoryViewport'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { queryClient } from '@/lib/queryClient'
import { entry, page, pos, SID } from './fixtures'

const count = 40
export const rowHeight = 80
export const growth = 24
export const initialRow = 24
const viewHeight = 3 * rowHeight
const scroller = '[data-testid="jump-scroller"]'
const positions = Array.from({ length: count }, (_, index) => pos(index + 1))
type Range = readonly [from: number, to: number]
const oldRange: Range = [initialRow - 3, initialRow + 5]

// Opt-in layout edge: the native maximum changes with the content height.
// This sets the effective browser position without delivering its later event.
function emulateClampedScroll(region: HTMLElement): () => void {
  let top = region.scrollTop
  Object.defineProperty(region, 'scrollTop', {
    configurable: true,
    get: () => top,
    set: (value: number) => { top = Math.max(0, Math.min(value, region.scrollHeight - region.clientHeight)) },
  })
  return () => { region.scrollTop = top }
}

function Reader({ range, revision, prefix }: { range: Range; revision: number; prefix: (index: number) => number }) {
  const ref = useRef<HTMLDivElement>(null)
  const messages = useChatStore(state => state.messages)
  const viewport = useHistoryViewport(ref, messages, position => {
    const index = positions.indexOf(position)
    return index < 0 ? undefined : prefix(index)
  })
  return <div ref={ref} data-testid="jump-scroller" data-revision={revision} onScroll={viewport.onScroll}>
    <div data-history-content>
      {messages.slice(...range).map((message, offset) =>
        <article key={message.id} data-row={range[0] + offset} data-history-anchor={message.historyPosition} data-history-position={message.historyPosition}>
          {message.content}
        </article>)}
    </div>
  </div>
}

export function stopReaderJump() {
  cleanup()
  useChatStore.getState().releaseSessionHistory(SID)
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
}

export async function startReaderJump({ atEnd = false } = {}) {
  const start = atEnd ? count - viewHeight / rowHeight : initialRow
  const startingRange: Range = atEnd ? [start - 3, count] : oldRange
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useSessionStore.getState().setActiveSession(SID, 'mia')
  const response = page(Array.from({ length: count }, (_, index) => entry(index + 1)), { rows: count, info: { limit: count, min_rows: 1 } })
  const fetchPage = vi.fn(async () => new Response(JSON.stringify(response), { headers: { 'Content-Type': 'application/json' } }))
  vi.stubGlobal('fetch', fetchPage)
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(SID, { limit: count, min_rows: 1 })
    useChatStore.getState().enterHistoryReading(SID)
  })
  expect(useChatStore.getState().messages.map(message => message.historyPosition), 'setup: the real history page supplies every saved source').toStrictEqual(positions)
  expect(useChatStore.getState().history.viewMode, 'setup: an already historical reader').toBe('historical')

  const heights = Array<number>(count).fill(rowHeight)
  const prefix = (index: number) => heights.slice(0, index).reduce((sum, size) => sum + size, 0)
  const rect = HTMLElement.prototype.getBoundingClientRect
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.matches(scroller)) return new DOMRect(0, 0, 800, viewHeight)
    const root = this.closest<HTMLElement>(scroller)
    if (root && this.hasAttribute('data-history-content')) return new DOMRect(0, -root.scrollTop, 800, prefix(count))
    if (root && this.dataset.row !== undefined) {
      const index = Number(this.dataset.row)
      return new DOMRect(0, prefix(index) - root.scrollTop, 800, heights[index])
    }
    return rect.call(this)
  })
  const readClientHeight = Object.getOwnPropertyDescriptor(Element.prototype, 'clientHeight')!.get!
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) {
    return this.matches(scroller) ? viewHeight : readClientHeight.call(this)
  })
  const readScrollHeight = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollHeight')!.get!
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function (this: Element) {
    return this.matches(scroller) ? prefix(count) : readScrollHeight.call(this)
  })
  const view = render(<Reader range={startingRange} revision={0} prefix={prefix} />)
  const region = screen.getByTestId('jump-scroller')
  const applyNativeClamp = atEnd ? emulateClampedScroll(region) : undefined
  Object.defineProperty(region, 'scrollTo', { value: ({ top }: ScrollToOptions) => { if (top !== undefined) region.scrollTop = top } })
  await act(async () => {
    region.scrollTop = start * rowHeight
    fireEvent.scroll(region)
  })
  const row = (index: number) => region.querySelector<HTMLElement>(`[data-row="${index}"]`)
  const expectPlace = (index: number, top: number, phase: string, offset = 0) => {
    const first = [...region.querySelectorAll<HTMLElement>('[data-row]')]
      .find(element => element.getBoundingClientRect().bottom > 0 && element.getBoundingClientRect().top < viewHeight)
    expect({ position: first?.dataset.historyPosition, offset: first?.getBoundingClientRect().top, top: region.scrollTop }, phase)
      .toStrictEqual({ position: positions[index], offset, top })
  }
  expectPlace(start, start * rowHeight, 'setup: the old saved row is exactly at the viewport top')
  let revision = 0
  let scrollEvents = 0
  let wheelEvents = 0
  const observed = { events: () => ({ scroll: scrollEvents, wheel: wheelEvents }) }
  region.addEventListener('scroll', () => { scrollEvents++ })
  region.addEventListener('wheel', () => { wheelEvents++ })
  return {
    region, row, expectPlace, ...observed,
    grow(index: number) { heights[index] += growth },
    shrinkAndClamp(index: number) {
      if (!applyNativeClamp) throw new Error('setup: this reader did not opt into native clamping')
      heights[index] -= growth
      applyNativeClamp()
    },
    async redraw(range: Range = startingRange) {
      await act(async () => { view.rerender(<Reader range={range} revision={++revision} prefix={prefix} />) })
      expect(region.dataset.revision, 'the redraw really committed').toBe(String(revision))
    },
    async notifyScroll() { await act(async () => { fireEvent.scroll(region) }) },
    expectOnePage() { expect(fetchPage, 'neither layout nor scrolling requested another page').toHaveBeenCalledTimes(1) },
  }
}
