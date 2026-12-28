// #1772: native Chromium thumb input against the real virtual list, viewport
// hook, and chat store. Only the server pages and uneven row heights are fixtures.
import { createReadStream } from 'node:fs'
import { mkdtemp } from 'node:fs/promises'
import { createServer, type Server } from 'node:http'
import { tmpdir } from 'node:os'
import { extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page } from '@playwright/test'
import type { SessionHistoryResponse } from '@/lib/api/generated/openapi-types'

const SID = 'reduced-scroll-settle'
const LIST = '[data-testid="virtualized-message-list"]'
const TRACK_HEIGHT = 753 // The scroller height used in the original browser probe.
const VIEWPORT = { width: 1280, height: 900 }
const ROW_HEIGHTS = [60, 90, 60, 850] as const
// Preserve the measured probe's last 14 short rows and 8 medium rows;
// the first rows of our 100-row page are tall, inflating the initial estimate.
const shrinkingRowHeight = (i: number, total: number) => i >= total - 8 ? 200 : i >= total - 22 ? 60 : 500
const STEPS = 25
const STEP_WAIT_MS = 30 // Give each native mouse movement a chance to lay out and paint.
const HOLD_MS = 1500
const AFTER_RELEASE_MS = 1000
const END_SLACK_PX = 1 // scrollTop can be fractional; scrollHeight/clientHeight are integers.

let server: Server | undefined
let origin: string
let buildId: string

test.describe.configure({ retries: 0 }) // Retrying a held-drag race would hide a real jump.
test.use({ viewport: VIEWPORT, launchOptions: { ignoreDefaultArgs: ['--hide-scrollbars'] } })

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const out = await mkdtemp(join(tmpdir(), 'chat-scrollbar-hold-'))
  buildId = out
  process.env.HARNESS_SCROLL_SETTLE_OUT = out
  process.env.HARNESS_BUILD_ID = buildId
  const { build } = await import('vite')
  await build({ configFile: fileURLToPath(new URL('./fixtures/chat-scroll-settle-harness/vite.config.ts', import.meta.url)), logLevel: 'warn' })
  const mime: Record<string, string> = {
    '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff': 'font/woff', '.woff2': 'font/woff2', '.svg': 'image/svg+xml',
  }
  server = createServer((request, response) => {
    const pathname = new URL(request.url ?? '/', 'http://localhost').pathname
    const file = resolve(out, `.${pathname === '/' ? '/index.html' : pathname}`)
    if (!file.startsWith(`${out}${sep}`)) { response.writeHead(403).end(); return }
    const stream = createReadStream(file)
    stream.on('open', () => { response.writeHead(200, { 'Content-Type': mime[extname(file)] ?? 'application/octet-stream' }); stream.pipe(response) })
    stream.on('error', () => response.writeHead(404).end())
  })
  await new Promise<void>(done => server!.listen(0, '127.0.0.1', done))
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('SETUP: chat fixture did not listen on a TCP port')
  origin = `http://127.0.0.1:${address.port}`
})

test.afterAll(async () => {
  await new Promise<void>(done => server ? server.close(() => done()) : done())
})

const position = (i: number) => `hp1_${String(i).padStart(42, '0')}A`
const toolOutput = Array.from({ length: 60 }, (_, i) => `Saved file line ${i + 1}`).join('\n')
// Enough columns to overflow the chat's 1200 px width without test CSS.
const tableColumns = Array.from({ length: 40 }, (_, i) => `Saved column ${i + 1}`)
const wideTable = [tableColumns, tableColumns.map(() => '---'), tableColumns.map(() => 'Value')]
  .map(cells => `| ${cells.join(' | ')} |`).join('\n')

type PageSlice = {
  start: number; end: number; total: number; limit: number; minRows: number; older: boolean
  withToolOutput: boolean; withWideTable: boolean
}

function historyPage({ start, end, total, limit, minRows, older, withToolOutput, withWideTable }: PageSlice): SessionHistoryResponse {
  const entries = Array.from({ length: end - start }, (_, offset) => {
    const i = start + offset
    return {
      id: `scrollbar-${i}`, history_position: position(i), type: 'message' as const,
      timestamp: new Date(Date.UTC(2026, 9, 21, 10, i)).toISOString(), agent_id: 'mia',
      role: i % 2 ? 'assistant' as const : 'user' as const, turn_id: `scrollbar-turn-${i}`,
      content: withWideTable && i === total - 1 ? wideTable : `Saved chat line ${i}.`,
      ...(withToolOutput && i === total - 1 ? { tool_calls: [{
        id: 'scrollbar-saved-output', tool: 'read_file', status: 'success' as const,
        content_state: 'full' as const, parameters: { path: 'example.txt' }, result: { text: toolOutput },
      }] } : {}),
    }
  })
  const first = position(start), last = position(end - 1)
  const rowCount = entries.length + (withToolOutput ? 1 : 0)
  return {
    session_id: SID, entries, has_earlier: start > 0, has_later: end < total,
    ...(start > 0 ? { next_before: first } : {}), ...(end < total ? { next_after: last } : {}),
    page_info: {
      mode: older ? 'older' : 'latest', limit, min_rows: minRows, row_count: rowCount, source_group_count: entries.length,
      soft_byte_budget: 4 * 1024 * 1024, byte_ceiling: 8 * 1024 * 1024,
      projected_bytes: Buffer.byteLength(JSON.stringify(entries)), byte_budget_exceeded: false,
      stop_reason: start > 0 ? 'row_target' : 'end', retention_generation: 'scrollbar-retained',
      context: { spans: [], duplicate_ids: [] }, first_position: first, last_position: last,
    },
  }
}

async function openChat(page: Page, total: number, { holdOlderAnswer = false, realToolOutput = false, realWideTable = false, shrinkingLayout = false } = {}) {
  let releaseOlder!: () => void
  const pendingOlder = new Promise<void>(done => { releaseOlder = done })
  let releaseFirstPage!: () => void
  const styleReady = new Promise<void>(done => { releaseFirstPage = done })
  const requests: { before: string | null; limit: number }[] = []
  const invalid: string[] = []
  const pageErrors: string[] = []
  page.on('pageerror', error => { pageErrors.push(error.message) })
  await page.route(url => url.pathname === `/api/v1/sessions/${SID}/messages`, async route => {
    const url = new URL(route.request().url())
    const before = url.searchParams.get('before'), after = url.searchParams.get('after')
    const limit = Number(url.searchParams.get('limit')), minRows = Number(url.searchParams.get('min_rows'))
    requests.push({ before, limit })
    const end = before === null ? total : Array.from({ length: total }, (_, i) => position(i)).indexOf(before)
    if (end < 1 || after !== null || !Number.isInteger(limit) || limit < 1 || limit > 100 || minRows < 1 || minRows > limit) {
      invalid.push(url.search)
      await route.fulfill({ status: 400, body: 'Invalid scrollbar fixture page request' })
      return
    }
    // B1 needs the rows styled before the virtualizer measures its first page.
    if (shrinkingLayout && before === null) await styleReady
    if (before !== null && holdOlderAnswer) await pendingOlder
    // A saved answer with an attached tool counts as two drawn rows, not two sources.
    const withToolOutput = realToolOutput && end === total
    const sourceLimit = withToolOutput ? Math.max(1, limit - 1) : limit
    await route.fulfill({ json: historyPage({
      start: Math.max(0, end - sourceLimit), end, total, limit, minRows, older: before !== null, withToolOutput,
      withWideTable: realWideTable,
    }) })
  })
  const shape = { rows: ['Sfixture:0:1:0'], h: TRACK_HEIGHT, w: 1200, routeHistory: true }
  try {
    await page.goto(`${origin}/#${encodeURIComponent(JSON.stringify(shape))}`, { waitUntil: 'domcontentloaded' })
    if (!realToolOutput && !realWideTable) {
      await page.addStyleTag({ content: Array.from({ length: total }, (_, i) => {
        const height = shrinkingLayout ? shrinkingRowHeight(i, total) : ROW_HEIGHTS[i % ROW_HEIGHTS.length]
        return `${LIST} [data-index][data-history-position="${position(i)}"]{box-sizing:border-box;height:${height}px;overflow:hidden}`
      }).join('\n') })
    }
  } finally { releaseFirstPage() }
  await page.waitForSelector(`${LIST} [data-index], [data-harness-fatal]`, { state: 'attached' })
  expect(await page.locator('[data-harness-fatal]').allTextContents(), 'fixture mounted without an app error').toEqual([])
  expect(await page.evaluate(() => window.__buildId), 'fixture runs the source built for this test invocation').toBe(buildId)
  const track = await bar(page)
  expect(track.width, 'Native scrollbar has no width; Chromium must launch without --hide-scrollbars').toBeGreaterThan(0)
  expect(track.range, 'fixture: the native scrollbar has somewhere to travel').toBeGreaterThan(track.height)
  await expect.poll(() => state(page), { message: 'fixture: the chat starts following at the end with no read pending' })
    .toMatchObject({ gap: 0, mode: 'latest', latest: 'idle', older: 'idle' })
  expect(requests, 'fixture: only its initial latest page was read before the gesture').toEqual([{ before: null, limit: 100 }])
  return {
    releaseOlder,
    latest: () => requests.slice(1).filter(request => request.before === null),
    older: () => requests.filter(request => request.before !== null).map(request => request.before),
    check: () => {
      expect(invalid, 'all page requests were valid').toEqual([])
      expect(pageErrors, 'no unrelated browser error interrupted the gesture').toEqual([])
    },
  }
}

function state(page: Page) {
  return page.locator(LIST).evaluate(list => {
    const history = window.__store.getState().history
    return {
      top: list.scrollTop,
      gap: Math.abs(list.scrollHeight - list.clientHeight - list.scrollTop) <= 1 ? 0 : list.scrollHeight - list.clientHeight - list.scrollTop,
      mode: history.viewMode, latest: history.requests.latest.status, older: history.requests.older.status,
      first: history.readerPositions[0], loaded: history.readerPositions.length,
    }
  })
}

function bar(page: Page) {
  return page.locator(LIST).evaluate(list => {
    if (!(list instanceof HTMLElement)) throw new Error('fixture: the conversation scroller is not an HTML element')
    const bounds = list.getBoundingClientRect()
    return { top: bounds.top, right: bounds.right, width: list.offsetWidth - list.clientWidth,
      height: list.clientHeight, range: list.scrollHeight, at: list.scrollTop }
  })
}

async function pressThumb(page: Page) {
  const track = await bar(page)
  const thumb = Math.max(18, track.height * track.height / track.range) // Native thumb minimum in the browser probe.
  const x = track.right - track.width / 2
  const y = track.top + (track.height - thumb) * track.at / (track.range - track.height) + thumb / 2
  await page.mouse.move(x, y)
  await page.mouse.down()
  return { x, y, track }
}

// Collect the minimum gap on both frames and scroll notifications: checking
// only after the hold would miss a snap followed by a move back to history.
async function startTrace(page: Page, armWhenMoved = false) {
  await page.locator(LIST).evaluate((list, armWhenMoved) => {
    const trace = {
      checks: 0, movedAway: false, minMovedHeight: Infinity, sawReading: false, returnedToFollowing: false,
      returnsToEnd: [] as { source: string; top: number; height: number }[],
    }
    const loaded = window.__store.getState().history.readerPositions.length
    Object.defineProperty(list, 'readThumbTrace', { value: () => trace })
    // The test sets this marker at the specified step; it never drives scrollTop.
    const note = (source: string) => {
      const gap = list.scrollHeight - list.clientHeight - list.scrollTop
      if (gap > 1) trace.movedAway = true
      if (!(armWhenMoved && trace.movedAway) && !list.hasAttribute('data-test-check-end')) return
      trace.checks++
      const history = window.__store.getState().history
      // Measure the redraw of the same window, not a smaller replacement page.
      if (history.readerPositions.length === loaded) trace.minMovedHeight = Math.min(trace.minMovedHeight, list.scrollHeight)
      if (history.viewMode === 'historical') trace.sawReading = true
      else if (trace.sawReading) trace.returnedToFollowing = true
      if (gap <= 1) trace.returnsToEnd.push({ source, top: list.scrollTop, height: list.scrollHeight })
    }
    list.addEventListener('scroll', () => note('scroll'))
    const frame = () => { if (list.isConnected) { note('frame'); requestAnimationFrame(frame) } }
    requestAnimationFrame(frame)
  }, armWhenMoved)
}

async function dragUp(page: Page, allTheWay: boolean) {
  const { x, y, track } = await pressThumb(page)
  try {
    const to = allTheWay ? track.top + 1 : y - track.height * 0.4 // Same 40% move as the original probe.
    for (let step = 1; step <= STEPS; step++) {
      await page.mouse.move(x, y + (to - y) * step / STEPS)
      if (step === 3) await page.locator(LIST).evaluate(list => { list.setAttribute('data-test-check-end', '') })
      await page.waitForTimeout(STEP_WAIT_MS)
    }
    await page.waitForTimeout(HOLD_MS)
    return track
  } catch (error) {
    await page.mouse.up()
    throw error
  }
}

function thumbTrace(page: Page) {
  return page.locator(LIST).evaluate(list => {
    const read = Reflect.get(list, 'readThumbTrace') as () => {
      checks: number; movedAway: boolean; minMovedHeight: number; sawReading: boolean; returnedToFollowing: boolean
      returnsToEnd: { source: string; top: number; height: number }[]
    }
    return read()
  })
}

async function expectNoSnap(page: Page) {
  const trace = await thumbTrace(page)
  expect(trace.movedAway, 'the held thumb really moved the native viewport away from the end').toBe(true)
  expect(trace.checks, 'at least one frame or scroll notification was sampled after recording started').toBeGreaterThan(0)
  expect(trace.returnsToEnd, 'no observed frame or scroll notification returned to the end during the recorded gesture').toEqual([])
}

test('keeps the reader away from the end with the scrollbar held upward', async ({ page }) => {
  const fixture = await openChat(page, 160, { shrinkingLayout: true })
  await startTrace(page, true)
  const pressed = await dragUp(page, false)
  try {
    const trace = await thumbTrace(page)
    expect(trace.movedAway, 'the held thumb really moved the native viewport away from the end').toBe(true)
    expect(trace.minMovedHeight, 'fixture: the same history window got shorter during the held upward drag').toBeLessThan(pressed.range)
    expect(fixture.latest(), 'no latest read started while the upward drag was held').toEqual([])
    // The browser may touch the new end briefly while rows shrink. That is not following.
    expect(trace.sawReading, 'the held thumb put the chat into reading mode').toBe(true)
    expect(trace.returnedToFollowing, 'the chat never resumed following during the held drag').toBe(false)
    const held = await state(page)
    expect(held.mode, 'the held upward drag ends with the chat paused').toBe('historical')
    expect(held.gap, 'the reader is above the end before releasing the thumb').toBeGreaterThan(END_SLACK_PX)
  } finally { await page.mouse.up() }
  await page.waitForTimeout(AFTER_RELEASE_MS)
  expect(fixture.latest(), 'no latest read started after releasing above the press').toEqual([])
  const released = await state(page)
  expect(released.mode, 'the upward release leaves the chat paused').toBe('historical')
  expect(released.gap, 'the reader is still above the end after releasing the thumb').toBeGreaterThan(END_SLACK_PX)
  await expect(page.getByRole('button', { name: 'Return to latest' })).toBeVisible()
  fixture.check()
})

test('follows only after releasing the native scrollbar at the end', async ({ page }) => {
  const fixture = await openChat(page, 80)
  await page.locator(LIST).hover()
  await page.mouse.wheel(0, -TRACK_HEIGHT)
  await expect.poll(() => state(page), { message: 'fixture: wheel moved up into paused history before taking the thumb' })
    .toMatchObject({ mode: 'historical' })
  expect((await state(page)).gap, 'fixture: the thumb starts above the end').toBeGreaterThan(END_SLACK_PX)
  const { x, y, track } = await pressThumb(page)
  try {
    for (let step = 1; step <= STEPS; step++) {
      await page.mouse.move(x, y + (track.top + track.height - 1 - y) * step / STEPS)
      await page.waitForTimeout(STEP_WAIT_MS)
    }
    await expect.poll(async () => (await state(page)).gap, { message: 'the native thumb reached the end while still held' }).toBe(0)
    expect(fixture.latest(), 'no latest read started before the native mouse button was released').toEqual([])
    expect((await state(page)).mode, 'the chat is still paused with the thumb held at the end').toBe('historical')
  } finally { await page.mouse.up() }
  await expect.poll(() => state(page), { message: 'the released thumb lets the fresh answer restore follow mode' })
    .toMatchObject({ mode: 'latest', gap: 0, latest: 'idle' })
  expect(fixture.latest().map(request => request.before), 'release started exactly one latest read').toEqual([null])
  await expect(page.getByRole('button', { name: 'Return to latest' })).toHaveCount(0)
  fixture.check()
})

test('loads earlier messages near the top without snapping to the end while the scrollbar is held', async ({ page }) => {
  // This guard checks that older messages still load while the thumb is held.
  // The initial request loads the last 100 of 108; eight older sources remain.
  const fixture = await openChat(page, 108, { holdOlderAnswer: true })
  await startTrace(page, true)
  try {
    await dragUp(page, true)
    await expect.poll(() => state(page), { message: 'the real thumb reaches the top while the earlier page is still pending' })
      .toMatchObject({ top: 0, loaded: 100, older: 'loading', mode: 'historical' })
    expect(fixture.older(), 'the older request uses the first position of the initial page').toEqual([position(8)])
    fixture.releaseOlder()
    await expect.poll(() => state(page), { message: 'the older page joins the retained window before releasing the thumb' })
      .toMatchObject({ loaded: 108, first: position(0), older: 'idle', mode: 'historical' })
    expect(fixture.latest(), 'the held drag to the top never starts a latest read').toEqual([])
  } finally { fixture.releaseOlder(); await page.mouse.up() }
  await page.waitForTimeout(AFTER_RELEASE_MS)
  await expectNoSnap(page)
  expect(fixture.latest(), 'the release after loading older messages never starts a latest read').toEqual([])
  expect((await state(page)).mode, 'the reader stays paused when the earlier messages arrive').toBe('historical')
  fixture.check()
})

test('scrolls tool output without following until the wheel turns over plain chat text', async ({ page }) => {
  const total = 80
  const fixture = await openChat(page, total, { realToolOutput: true })
  const list = page.locator(LIST)
  const plainText = list.getByText(`Saved chat line ${total - 2}.`, { exact: true })
  await plainText.hover()
  await page.mouse.wheel(0, -160)
  await expect.poll(() => state(page), { message: 'fixture: the reader has moved up into earlier messages' })
    .toMatchObject({ mode: 'historical' })
  expect((await state(page)).gap, 'fixture: the upward wheel physically moved the list').toBeGreaterThan(END_SLACK_PX)

  // Model layout reaching the end without a downward reader gesture. The only
  // user inputs that could resume following are the two real wheel actions below.
  const placeAtEnd = () => list.evaluate(el => { el.scrollTop = el.scrollHeight })
  await placeAtEnd()
  const toolRow = list.locator('[data-history-tool-row="scrollbar-saved-output"]')
  await toolRow.getByTestId('file-read-toggle').click()
  const output = toolRow.locator('pre')
  await expect(output).toBeVisible()
  await expect(output).toContainText('Saved file line 1')
  await placeAtEnd()
  await output.hover()
  await expect.poll(() => state(page), { message: 'fixture: the expanded tool output is visible at the paused chat end' })
    .toMatchObject({ mode: 'historical', gap: 0, latest: 'idle' })
  expect(fixture.latest(), 'fixture: returning without downward input has made no latest request').toEqual([])
  const outerTop = (await state(page)).top
  const inner = await output.evaluate(el => ({ top: el.scrollTop, max: el.scrollHeight - el.clientHeight, overflow: getComputedStyle(el).overflowY }))
  expect(inner.overflow, 'the real tool output CSS allows vertical scrolling').toBe('auto')
  expect(inner.max - inner.top, 'the real tool output has remaining scroll range').toBeGreaterThan(END_SLACK_PX)

  await page.mouse.wheel(0, 40)
  await expect.poll(() => output.evaluate(el => el.scrollTop), { message: 'the wheel really moved the nested tool output' })
    .toBeGreaterThan(inner.top)
  expect(await state(page), 'nested wheel leaves the outer viewport at the same end position in reading mode')
    .toMatchObject({ top: outerTop, mode: 'historical', gap: 0, latest: 'idle' })
  expect(fixture.latest(), 'wheel in the real tool output starts no latest request').toEqual([])
  await expect(page.getByRole('button', { name: 'Return to latest' })).toBeVisible()

  await plainText.hover()
  expect(await state(page), 'plain text is under the pointer while the paused viewport is still at the end')
    .toMatchObject({ mode: 'historical', gap: 0 })
  await page.mouse.wheel(0, 40)
  await expect.poll(() => state(page), { message: 'the same downward wheel on the message list resumes following' })
    .toMatchObject({ mode: 'latest', gap: 0, latest: 'idle' })
  expect(fixture.latest().map(request => request.before), 'the plain-text wheel alone starts one latest request').toEqual([null])
  fixture.check()
})

test('scrolls a wide table sideways without following at the end of chat', async ({ page }) => {
  const fixture = await openChat(page, 80, { realWideTable: true })
  const list = page.locator(LIST)
  await list.hover()
  await page.mouse.wheel(0, -160)
  await expect.poll(() => state(page), { message: 'fixture: the reader scrolled up and paused' }).toMatchObject({ mode: 'historical' })
  expect((await state(page)).gap, 'fixture: the first wheel turn moved the outer chat').toBeGreaterThan(END_SLACK_PX)
  // Place the viewport at the end without giving the chat any downward input.
  await list.evaluate(el => { el.scrollTop = el.scrollHeight })
  const tableBox = list.locator('div.overflow-x-auto:has(> table)')
  await tableBox.hover()
  const paused = await state(page)
  expect(paused, 'fixture: the table is under the pointer at the paused end').toMatchObject({ gap: 0, mode: 'historical', latest: 'idle' })
  expect(fixture.latest(), 'fixture: positioning has not started a fresh read').toEqual([])
  const box = await tableBox.evaluate(el => ({
    left: el.scrollLeft, room: el.scrollWidth - el.clientWidth - el.scrollLeft,
    verticalRange: el.scrollHeight - el.clientHeight, overflowX: getComputedStyle(el).overflowX,
  }))
  expect(box, 'fixture: the real Markdown table scrolls only sideways').toMatchObject({ verticalRange: 0, overflowX: 'auto' })
  expect(box.room, 'fixture: the table can consume the horizontal part of the reviewed turn').toBeGreaterThanOrEqual(80)
  await page.mouse.wheel(80, 81)
  await expect.poll(() => tableBox.evaluate(el => el.scrollLeft), { message: 'the browser really moved the table sideways' }).toBeGreaterThan(box.left)
  expect(fixture.latest(), 'a diagonal turn that scrolls the table sideways starts no latest read').toEqual([])
  expect(await state(page), 'the chat stays paused at the same end position after the diagonal turn')
    .toMatchObject({ top: paused.top, gap: 0, mode: 'historical', latest: 'idle' })
  fixture.check()
})
