// The blank-chat control (spec D5): a chat opened again
// holds a place — a row a person reads, the live end, or nothing at all —
// while the list re-estimates its undrawn rows when one more message arrives.
// Whatever the state, what a person must see is the same: the rows drawn
// cover the visible area (no gap from the top edge to the bottom edge),
// compared with the REAL scroll position of the scroll area, never with the
// list's own value. The list's own upper edge (the controls above the
// content) and its tail are not blank areas: coverage is demanded of the
// content the list draws.
//
// The states below are the ones a person can come back to: the held row is
// the first visible one (guard), the held row is row 0 while the view sits
// further down (two row sizes), the view is at the end of the chat (guard),
// and nothing is held at all with the history not marked loaded (scrolled
// down, not at the end), and the browser cutting the real position off when
// content shrinks. A new displayed message loads through the real newer-page
// action in historical mode and the live frame handler when following latest;
// neither path sets an average or calls an internal measurement function.
// A minimal real memory router renders the route. The test emits a legal
// onRendered event so placement delivery stays deterministic in jsdom.
import { afterAll, afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { AssistantRuntimeProvider, ThreadPrimitive } from '@assistant-ui/react'
import { useOmnipusRuntime } from '@/lib/omnipus-runtime'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { historyAttachSizing } from '@/lib/chat-history-sizing'
import { VirtualizedMessageList } from './ChatMessageList'
import { MAIN_ID, json } from '../../../tests/l1-room-ui/harness'
import { resetStage1App, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'
import { drainVirtualScrollTimer, entry, expectValidPage, page, pos } from '../../../tests/chat-history-paging/fixtures'
import { installHistoryLayout } from '../../../tests/chat-history-paging/measurement-layout'
import type { ServerFrame } from '@/lib/ws'

let network: Stage1Network
let layout: ReturnType<typeof installHistoryLayout>
const path = `/api/v1/sessions/${MAIN_ID}/messages`

beforeEach(() => {
  resetStage1App()
  network = new Stage1Network()
  layout = installHistoryLayout({ virtual: true, hidden: true })
  // Browsers emit a later scroll only for an actual position change, and
  // coalesce changes within the same turn. An unchanged scrollTo cannot loop.
  const pendingScroll = new WeakSet<HTMLElement>()
  const notifyScroll = (element: HTMLElement) => {
    if (pendingScroll.has(element)) return
    pendingScroll.add(element)
    queueMicrotask(() => {
      pendingScroll.delete(element)
      if (element.isConnected) element.dispatchEvent(new Event('scroll'))
    })
  }
  // Browsers cut an existing scroll position off when content shrinks, not
  // only on explicit writes. Keep that browser boundary real in jsdom too.
  const scroll = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'scrollTop')!
  Object.defineProperty(HTMLElement.prototype, 'scrollTop', {
    configurable: true,
    get(this: HTMLElement) {
      const current = scroll.get!.call(this) as number
      if (this.getAttribute('aria-label') !== 'Conversation history') return current
      const clamped = Math.max(0, Math.min(current, this.scrollHeight - this.clientHeight))
      if (clamped !== current) { scroll.set!.call(this, clamped); notifyScroll(this) }
      return clamped
    },
    set(this: HTMLElement, value: number) { scroll.set!.call(this, value) },
  })
  // A browser delivers programmatic scroll events after the layout call.
  Object.defineProperty(Element.prototype, 'scrollTo', { configurable: true, value(this: HTMLElement, first: ScrollToOptions | number, second?: number) {
    const before = this.scrollTop
    this.scrollTop = typeof first === 'number' ? second ?? 0 : first.top ?? this.scrollTop
    if (this.scrollTop !== before) notifyScroll(this)
  } })
  vi.stubGlobal('scrollTo', vi.fn()) // The router's window scroller is outside the conversation viewport.
})
afterEach(async () => {
  await stopStage1App()
  layout.restore()
  expect(network.unexpected, 'all process-edge requests are declared').toStrictEqual([])
})
afterAll(async () => { await drainVirtualScrollTimer() })

function RealRows() {
  const runtime = useOmnipusRuntime()
  const messages = useChatStore(state => state.messages)
  return <AssistantRuntimeProvider runtime={runtime}><ThreadPrimitive.Root>
    <VirtualizedMessageList messages={messages} liteMode={false} agentName="Mia" />
  </ThreadPrimitive.Root></AssistantRuntimeProvider>
}

// A minimal real router (the public provider puts it into React context), so
// the list's own subscription exists and the test fires its render event at
// the exact step of the placement sequence.
async function renderWithRouter() {
  // RouterProvider renders its route, not arbitrary children. Loading the real
  // root route gives the list a genuine router subscription before the drive.
  const router = createRouter({ routeTree: createRootRoute({ component: RealRows }), history: createMemoryHistory({ initialEntries: ['/'] }) })
  await act(async () => {
    await router.load()
    render(<QueryClientProvider client={queryClient}><RouterProvider router={router} /></QueryClientProvider>)
  })
  return { emitRendered: () => router.emit({
    type: 'onRendered', fromLocation: router.state.location, toLocation: router.state.location,
    pathChanged: false, hrefChanged: false, hashChanged: false,
  }) }
}

async function observeLayout() {
  await act(async () => {
    fireEvent(window, new Event('resize'))
    layout.flushResize()
  })
}

function assertVisibleCover(region: HTMLElement, content: HTMLElement, label: string) {
  const band = region.getBoundingClientRect()
  const drawn = content.getBoundingClientRect()
  // The list's own upper edge and its tail are not blank areas: coverage is
  // demanded of the content the list draws, inside the real scroll position.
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

const ROWS = 100

/** One hundred saved assistant rows; the first twenty and the rest get their own physical heights. */
function savedRows(topHeight: number, restHeight: number) {
  const sources = Array.from({ length: ROWS }, (_, index) => entry(index + 1, { role: 'assistant' }))
  for (const [index, source] of sources.entries()) {
    layout.state.rowHeights.set(source.history_position!, index < 20 ? topHeight : restHeight)
  }
  return sources
}

async function openReadingList(sources: ReturnType<typeof savedRows>, historical = true) {
  const positions = Array.from({ length: ROWS }, (_, index) => pos(index + 1))
  const response = page(sources, { sessionId: MAIN_ID, later: true, rows: ROWS, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, positions, ROWS)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    if (historical) useChatStore.getState().enterHistoryReading(MAIN_ID)
  })
  const { emitRendered } = await renderWithRouter()
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const mounted = () => [...region.querySelectorAll<HTMLElement>('[data-index]')]
  return { region, content, mounted, emitRendered }
}

/** A displayed load, not a detached live arrival while reading history. */
async function arriveOneMore(id: string) {
  const before = useChatStore.getState().messages.length
  if (useChatStore.getState().history.viewMode === 'historical') {
    const newer = page([entry(101, { id })], { sessionId: MAIN_ID, earlier: true, rows: 1, info: { mode: 'newer', limit: 20, min_rows: 1, stop_reason: 'end' } })
    expectValidPage(newer, [pos(101)], 1)
    network.respond('GET', path, () => json(newer))
    await act(async () => { await useChatStore.getState().loadNewerHistory(MAIN_ID, { limit: 20, min_rows: 1 }) })
    expect(useChatStore.getState().history.requests.newer, 'setup: the saved new message committed').toMatchObject({ status: 'idle', error: null })
  } else {
    await act(async () => {
      useChatStore.getState().handleFrame({
        type: 'user_message', session_id: MAIN_ID, id, client_message_id: id,
        content: 'One more arrived row for the blank-cover control', timestamp: '2026-12-26T13:00:00Z', seq: 101,
      } as ServerFrame)
    })
  }
  expect(useChatStore.getState().messages.length, 'setup: the displayed list actually gained the message').toBe(before + 1)
  expect(useChatStore.getState().messages.at(-1)?.id, 'setup: the displayed new message is the arrival').toBe(id)
}

function firstVisibleRow(region: HTMLElement): HTMLElement | null {
  const top = region.getBoundingClientRect().top
  return [...region.querySelectorAll<HTMLElement>('[data-index]')]
    .filter(row => row.getBoundingClientRect().bottom > top && row.getBoundingClientRect().top < top + region.clientHeight)
    .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)[0] ?? null
}

it('guard: the held row is the first visible one and keeps its height on screen when a message arrives', async () => {
  const { region, content } = await openReadingList(savedRows(100, 300))
  expect(region.scrollTop, 'setup: the list opens at the top').toBe(0)
  // A scroll event only — no router render event: the row the reader scrolls
  // to becomes the held place itself.
  await act(async () => {
    region.scrollTop = 5000
    fireEvent.scroll(region)
  })
  await observeLayout()
  const held = firstVisibleRow(region)
  expect(held, 'setup: a row is really visible to hold').not.toBeNull()
  const heldHeight = held!.getBoundingClientRect().height
  const heldTop = held!.getBoundingClientRect().top
  await arriveOneMore('blank-cover-held-first-1')
  assertVisibleCover(region, content, 'after the arrival')
  expect(firstVisibleRow(region)?.dataset.historyAnchor, 'the view still holds the same row').toBe(held!.dataset.historyAnchor)
  expect(held!.getBoundingClientRect().height, 'the held row keeps its measured height').toBe(heldHeight)
  expect(held!.getBoundingClientRect().top, 'the held text keeps its place on screen').toBe(heldTop)
  await observeLayout()
  await observeLayout()
  assertVisibleCover(region, content, 'after the settled resizes')
})

it('row 0 held while the view is further down: the rows drawn cover the view when a message arrives', async () => {
  const { region, content, mounted, emitRendered } = await openReadingList(savedRows(100, 300))
  expect(region.scrollTop, 'setup: the list opens at the top with row 0 drawn').toBe(0)
  expect(mounted().length, 'setup: rows are drawn at the top').toBeGreaterThan(0)
  // In one act: the view is placed further down, the router reports the chat
  // rendered, and the scroll event arrives — row 0 stays the held place.
  await act(async () => {
    region.scrollTop = 5000
    emitRendered()
    fireEvent.scroll(region)
  })
  await observeLayout()
  assertVisibleCover(region, content, 'after the view is placed, before the arrival')
  await arriveOneMore('blank-cover-row0-tall-1')
  assertVisibleCover(region, content, 'when the message arrives')
  await observeLayout()
  await observeLayout()
  assertVisibleCover(region, content, 'after the settled resizes')
})

it('row 0 held far down in a much taller list: the rows drawn cover the view when a message arrives', async () => {
  const { region, content, emitRendered } = await openReadingList(savedRows(400, 1400))
  expect(region.scrollTop, 'setup: the list opens at the top').toBe(0)
  await act(async () => {
    region.scrollTop = 36512
    emitRendered()
    fireEvent.scroll(region)
  })
  await observeLayout()
  assertVisibleCover(region, content, 'after the view is placed, before the arrival')
  await arriveOneMore('blank-cover-row0-taller-1')
  assertVisibleCover(region, content, 'when the message arrives')
  await observeLayout()
  await observeLayout()
  assertVisibleCover(region, content, 'after the settled resizes')
})

it('guard: at the end of the chat the rows cover the view when a message arrives', async () => {
  const { region, content, mounted } = await openReadingList(savedRows(100, 300), false)
  expect(useChatStore.getState().history.viewMode, 'setup: the end guard really follows latest').toBe('latest')
  await act(async () => {
    region.scrollTop = region.scrollHeight
    fireEvent.scroll(region)
  })
  await observeLayout()
  expect(mounted().at(-1)?.dataset.index, 'setup: the view really reached the last row').toBe(`${ROWS - 1}`)
  await arriveOneMore('blank-cover-end-1')
  expect(useChatStore.getState().history.viewMode, 'a latest-end arrival does not turn the guard into historical reading').toBe('latest')
  assertVisibleCover(region, content, 'when the message arrives at the end')
  await observeLayout()
  await observeLayout()
  assertVisibleCover(region, content, 'after the settled resizes')
})

// Learn300px from real tall rows BEFORE loading the short tail. Reading mode
// keeps that learned estimate; it does not promise to grow the bootstrap80px
// estimate to300. The physical heights stay20*300+80*40=9200 throughout.
async function openTallEstimateBeforeShortTail() {
  const sources = savedRows(300, 40)
  const initial = page(sources.slice(0, 20), { sessionId: MAIN_ID, later: true, rows: 20, info: { limit: 20, min_rows: 20 } })
  expectValidPage(initial, Array.from({ length: 20 }, (_, index) => pos(index + 1)), 20)
  network.respond('GET', path, () => json(initial))
  await act(async () => { await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 20, min_rows: 20 }) })
  const { emitRendered } = await renderWithRouter()
  await observeLayout()
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  const tallRows = [...region.querySelectorAll<HTMLElement>('[data-index]')]
  expect(tallRows.length, 'setup: real tall rows draw before the short tail is loaded').toBeGreaterThan(0)
  expect(tallRows.map(row => row.getBoundingClientRect().height), 'setup: every initially drawn physical source is300px').toStrictEqual(Array(tallRows.length).fill(300))
  expect(historyAttachSizing(MAIN_ID), 'setup: measured A300 gives ceil(2*800/300)=6, with limit20').toStrictEqual({ history_limit: 20, history_min_rows: 6 })
  await act(async () => {
    useChatStore.getState().enterHistoryReading(MAIN_ID)
    region.scrollTop = 0
    fireEvent.scroll(region)
  })
  await observeLayout()
  const tail = page(sources.slice(20), { sessionId: MAIN_ID, earlier: true, later: true, rows: 80, info: { mode: 'newer', limit: 80, min_rows: 20, stop_reason: 'row_target' } })
  expectValidPage(tail, Array.from({ length: 80 }, (_, index) => pos(index + 21)), 80)
  network.respond('GET', path, () => json(tail))
  await act(async () => { await useChatStore.getState().loadNewerHistory(MAIN_ID, { limit: 80, min_rows: 20 }) })
  await observeLayout()
  expect(useChatStore.getState().messages.map(message => message.historyPosition), 'setup: the real saved-page action loaded the same100 ordered sources').toStrictEqual(sources.map(source => source.history_position))
  expect(useChatStore.getState().history.requests.newer, 'setup: the short-tail page committed without error').toMatchObject({ status: 'idle', error: null })
  expect([...region.querySelectorAll<HTMLElement>('[data-index]')].every(row => Number(row.dataset.index) < 20), 'setup: the short tail is still undrawn before the jump').toBe(true)
  return { region, content, emitRendered }
}

it('the browser clamps a stale position after the canvas shrinks and the drawn rows still cover the reachable end', async () => {
  const { region, content, emitRendered } = await openTallEstimateBeforeShortTail()
  const requestedTop = 25000
  expect(region.scrollHeight - region.clientHeight, 'setup: the initial estimate permits the requested position').toBeGreaterThan(requestedTop)
  await act(async () => {
    region.scrollTop = requestedTop
    emitRendered()
    fireEvent.scroll(region)
  })
  await observeLayout()
  await arriveOneMore('blank-cover-clamped-1')
  await observeLayout()
  await observeLayout()
  expect(region.scrollTop, 'the browser really cut off the stale position after the measured canvas shrank').toBeLessThan(requestedTop)
  expect(region.scrollTop, 'the actual position stays inside the browser scroll range').toBeLessThanOrEqual(region.scrollHeight - region.clientHeight)
  assertVisibleCover(region, content, 'after the browser cut off the position')
})

it('nothing held and not at the end: the rows drawn cover the view when a message arrives', async () => {
  const sources = savedRows(100, 300)
  const positions = Array.from({ length: ROWS }, (_, index) => pos(index + 1))
  const response = page(sources, { sessionId: MAIN_ID, later: true, rows: ROWS, info: { limit: 100, min_rows: 20 } })
  expectValidPage(response, positions, ROWS)
  network.respond('GET', path, () => json(response))
  await act(async () => {
    await useChatStore.getState().loadLatestHistory(MAIN_ID, { limit: 100, min_rows: 20 })
    // The real live-only completion leaves drawn rows but does not certify
    // their history as loaded. Nothing is held in that state.
    useChatStore.getState().handleFrame({ type: 'catch_up_complete', session_id: MAIN_ID, mode: 'live_only', seq: 100, boot_id: 'blank-cover-boot' } as ServerFrame)
  })
  await renderWithRouter()
  await observeLayout()
  const region = screen.getByRole('region', { name: 'Conversation history' })
  const content = region.querySelector<HTMLElement>('[data-history-content]')!
  await act(async () => {
    region.scrollTop = 5000
    fireEvent.scroll(region)
  })
  await observeLayout()
  expect(region.scrollTop, 'setup: the view is scrolled down').toBeGreaterThan(0)
  expect(region.scrollTop, 'setup: the view is not at the end').toBeLessThan(region.scrollHeight - region.clientHeight)
  assertVisibleCover(region, content, 'after the view is placed, before the arrival')
  expect(useChatStore.getState().history.historyLoaded, 'setup: live-only completion leaves the history uncertified').toBe(false)
  await arriveOneMore('blank-cover-nothing-1')
  assertVisibleCover(region, content, 'when the message arrives')
  await observeLayout()
  await observeLayout()
  assertVisibleCover(region, content, 'after the settled resizes')
})
