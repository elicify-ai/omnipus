// A controlled browser boundary for the real reader hook. Layout and the
// drawn range are inputs; moving scrollTop does not deliver a scroll event.
import { useRef } from 'react'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { expect, vi } from 'vitest'
import { useHistoryViewport } from '../../src/components/chat/useHistoryViewport'
import { HistoryBoundary } from '@/components/chat/HistoryBoundary'
import { Button } from '@/components/ui/button'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { queryClient } from '@/lib/queryClient'
import { deferred, entry, page, pos, SID } from './fixtures'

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

const olderCount = 8 // Enough full rows for the near-top fill; no preceding page remains.
const earlierRows = Array.from({ length: olderCount }, (_, index) => entry(index - olderCount + 1))
const earlierPositions = earlierRows.map(message => message.history_position!)
const nearEndRow = count - viewHeight / rowHeight
let scrollbarSession = 0

type ReaderProps = {
  range: Range; revision: number; prefix: (index: number) => number; scrollbar: boolean; controls: boolean
}

function Reader({ range, revision, prefix, scrollbar, controls }: ReaderProps) {
  const ref = useRef<HTMLDivElement>(null)
  const messages = useChatStore(state => state.messages)
  const indexOf = (position: string | undefined) => {
    const index = position === undefined ? -1 : positions.indexOf(position)
    if (index >= 0) return index
    const earlier = earlierPositions.findIndex(value => value === position)
    return earlier < 0 ? undefined : earlier - olderCount
  }
  const viewport = useHistoryViewport(ref, messages, position => {
    const index = indexOf(position)
    return index === undefined ? undefined : prefix(index)
  })
  return <div ref={ref} data-testid="jump-scroller" data-revision={revision} onScroll={viewport.onScroll}
    role="region" aria-label="Conversation history" tabIndex={-1}>
    <div data-history-content>
      {(scrollbar ? messages : messages.slice(...range)).map(message =>
        <article key={message.id} data-row={indexOf(message.historyPosition)} data-history-anchor={message.historyPosition} data-history-position={message.historyPosition}>
          {message.content}
          {scrollbar && indexOf(message.historyPosition) === nearEndRow && <>
            <Button>Read more</Button>
            <a href="#saved-details">Read details</a>
            {/* jsdom does not expose the overflow shorthand through computed overflowX/overflowY. */}
            <pre data-testid="scrolling-code" style={{ overflowX: 'auto', overflowY: 'auto' }}><code>Saved code</code></pre>
            <div data-testid="scrolling-table" style={{ overflowX: 'auto', overflowY: 'auto' }}><table><tbody><tr><td>Saved table</td></tr></tbody></table></div>
            <div data-testid="sideways-table" style={{ overflowX: 'auto', overflowY: 'hidden' }}><table><tbody><tr><td>Wide saved table</td></tr></tbody></table></div>
          </>}
        </article>)}
    </div>
    {controls && <HistoryBoundary action="latest" placement="floating" />}
  </div>
}

export function stopReaderJump() {
  const sid = useSessionStore.getState().activeSessionId
  cleanup()
  if (sid) useChatStore.getState().releaseSessionHistory(sid)
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
}

export async function startReaderJump({ atEnd = false, following = false, hasOlder = false, controls = false } = {}) {
  const start = atEnd ? nearEndRow : initialRow
  const startingRange: Range = atEnd ? [start - 3, count] : oldRange
  const sid = following ? `${SID}-scrollbar-${++scrollbarSession}` : SID
  queryClient.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
  useSessionStore.getState().setActiveSession(sid, 'mia')
  const saved = Array.from({ length: count }, (_, index) => entry(index + 1))
  const messagePath = `/api/v1/sessions/${sid}/messages`
  const response = page(saved, { sessionId: sid, earlier: hasOlder, rows: count, info: { limit: count, min_rows: 1 } })
  const older = page(earlierRows, { sessionId: sid, later: true, info: { mode: 'older', limit: 20, min_rows: 20 } })
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  let latestAnswer: Promise<Response> | undefined
  const olderAnswer = deferred<Response>()
  const reads: { path: string; before: string | null; after: string | null; windowStart: string | null }[] = []
  const fetchPage = vi.fn(async (input: string) => {
    const url = new URL(input, location.origin)
    const read = { path: url.pathname, before: url.searchParams.get('before'), after: url.searchParams.get('after'), windowStart: url.searchParams.get('window_start') }
    reads.push(read)
    if (read.path !== messagePath || read.after !== null || read.windowStart !== null || (read.before !== null && (!hasOlder || read.before !== positions[0]))) {
      throw new Error(`Unexpected history fixture request: ${url.pathname}${url.search}`)
    }
    return read.before === null ? latestAnswer ?? json(response) : olderAnswer.promise
  })
  vi.stubGlobal('fetch', fetchPage)
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(sid, { limit: count, min_rows: 1 })
    if (!following) useChatStore.getState().enterHistoryReading(sid)
  })
  expect(useChatStore.getState().messages.map(message => message.historyPosition), 'setup: the real history page supplies every saved source').toStrictEqual(positions)
  expect(useChatStore.getState().history.viewMode, 'setup: the chat starts in the chosen reading mode').toBe(following ? 'latest' : 'historical')

  const heights = Array<number>(count).fill(rowHeight)
  const prefix = (index: number) => {
    const prepended = useChatStore.getState().history.readerPositions[0] === earlierPositions[0] ? olderCount : 0
    return (prepended + Math.min(index, 0)) * rowHeight + heights.slice(0, Math.max(0, index)).reduce((sum, size) => sum + size, 0)
  }
  const rect = HTMLElement.prototype.getBoundingClientRect
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    if (this.matches(scroller)) return new DOMRect(0, 0, 800, viewHeight)
    const root = this.closest<HTMLElement>(scroller)
    if (root && this.hasAttribute('data-history-content')) return new DOMRect(0, -root.scrollTop, 800, prefix(count))
    if (root && this.dataset.row !== undefined) {
      const index = Number(this.dataset.row)
      return new DOMRect(0, prefix(index) - root.scrollTop, 800, index < 0 ? rowHeight : heights[index])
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
  const draw = (range: Range, revision: number) => <Reader range={range} revision={revision} prefix={prefix} scrollbar={following} controls={controls} />
  const view = render(draw(startingRange, 0))
  const region = screen.getByTestId('jump-scroller')
  const applyNativeClamp = atEnd || following ? emulateClampedScroll(region) : undefined
  Object.defineProperty(region, 'scrollTo', { value: ({ top }: ScrollToOptions) => { if (top !== undefined) region.scrollTop = top } })
  if (following) {
    // Model a 16px native gutter on the list's right edge. Bubbled wheel
    // input reaches the list from nested scrollers with known geometry.
    region.style.overflowY = 'scroll'
    Object.defineProperties(region, { clientWidth: { value: 784 }, offsetWidth: { value: 800 }, offsetHeight: { value: viewHeight }, offsetParent: { value: document.body } })
    for (const id of ['scrolling-code', 'scrolling-table', 'sideways-table']) {
      Object.defineProperties(screen.getByTestId(id), {
        clientWidth: { value: 120 }, scrollWidth: { value: 480 }, clientHeight: { value: 40 },
        scrollHeight: { value: id === 'sideways-table' ? 40 : 160 },
      })
    }
  }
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
      await act(async () => { view.rerender(draw(range, ++revision)) })
      expect(region.dataset.revision, 'the redraw really committed').toBe(String(revision))
    },
    async notifyScroll() { await act(async () => { fireEvent.scroll(region) }) },
    expectOnePage() { expect(fetchPage, 'neither layout nor scrolling requested another page').toHaveBeenCalledTimes(1) },
    get end() { return region.scrollHeight - region.clientHeight },
    history: () => useChatStore.getState().history,
    expectReads({ latest, older, reason }: { latest: number; older?: number; reason: string }) {
      const wanted = (before: string | null) => ({ path: messagePath, before, after: null, windowStart: null })
      const subsequent = reads.slice(1) // The first validated request seeded the page; only later starts count.
      expect(subsequent.filter(read => read.before === null), reason).toStrictEqual(Array.from({ length: latest }, () => wanted(null)))
      expect(subsequent.filter(read => read.before !== null), `${reason}: older requests`).toStrictEqual(Array.from({ length: older ?? 0 }, () => wanted(positions[0])))
    },
    holdLatestAnswer() {
      const pending = deferred<Response>()
      latestAnswer = pending.promise
      return async (ok = true) => {
        latestAnswer = undefined
        await act(async () => { pending.resolve(ok ? json(response) : json({ error: 'Test fixture unavailable' }, 503)) })
      }
    },
    showDocument() { hidden.mockReturnValue(false) },
    async answerOlder() { await act(async () => { olderAnswer.resolve(json(older)) }) },
    expectPrependedPage() {
      expect(useChatStore.getState().history.readerPositions, 'older response joins before all previously loaded sources')
        .toStrictEqual([...earlierPositions, ...positions])
    },
  }
}
