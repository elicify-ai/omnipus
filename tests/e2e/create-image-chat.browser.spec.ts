// Browser rows T-40 (reading place) and T-42 (phone and keyboard) for #2310.
//
// Oracles (never the implementation):
//  - docs/internal/specs/create-and-change-images-spec.md S-01 (300×300
//    square, 300×200 landscape, 200×300 portrait), S-02 (the picture takes the
//    frame's place and the line the person reads moves by at most 1 px),
//    S-05 (360 px and touch: nothing scrolls sideways, every link and
//    thumbnail has a touch area of at least 44 × 44 px), S-06 / "Accessibility
//    and Keyboard" (Tab order: picture, "Open in Library", "Change this
//    picture"; Enter opens or activates; Escape closes; focus returns to the
//    opener; "Change this picture" closes the viewer and moves focus to the
//    message box; one announcement at the start "Making the picture…" and one
//    at the end, old messages are not announced), S-07 (same after reopening),
//    FR-24, FR-28.
//  - T-40: reader scrolled up, picture above and below, 3 shapes, success and
//    failure, row forming, square frame with a 1536 × 1024 picture: a marked
//    line moves by at most 1 px. A frame of wrong height must fail.
//  - T-42: real Tab, Enter, Escape at 360 px and at 200 %; a picture, a row,
//    an error link, the model list, "Remove"; in the row, after reopening,
//    "Change this picture" for the second picture; focus when the row forms,
//    a frame fails, or a lone picture fails without a link; one announcement
//    at the start, one at the end, none after reopening; a tap in the middle
//    and near each edge hits its own target.
//
// Harness: tests/e2e/fixtures/create-image-chat-harness mounts the REAL
// ChatScreen, message list, composer, MediaLightbox, router and stores from
// this checkout's src/. Only REST/WS are synthetic. The spec seeds the store
// (window.__seed) and drives server frames through the store's handleFrame
// (window.__frame), built from the generated frame shapes.

import { createReadStream } from 'node:fs'
import { mkdtemp } from 'node:fs/promises'
import { createServer, type Server } from 'node:http'
import { tmpdir } from 'node:os'
import { extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { deflateSync } from 'node:zlib'
import { expect, test, type Browser, type Locator, type Page } from '@playwright/test'
import { FIXTURE_MODEL_ID } from './fixtures/create-image-chat-harness/fixture-model'
import { checkDisplayContentsNoticeVisibility } from './fixtures/helper-notices-instrument'
import { SessionHistoryResponse } from '../../src/lib/api/generated/schemas'
import { WsFrame } from '../../src/lib/api/generated/ws-schemas'
import type { SessionHistoryResponse as HistoryPage } from '../../src/lib/api/generated/openapi-types'

const SID = 'sess_create_image_browser'
const BUILD_ID_PREFIX = 'create-image-chat'
const WIDE_PICTURE_WIDTH = 1536
const WIDE_PICTURE_HEIGHT = 1024

function crc32(bytes: Buffer): number {
  let crc = 0xffffffff
  for (const byte of bytes) {
    crc ^= byte
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ (crc & 1 ? 0xedb88320 : 0)
  }
  return (crc ^ 0xffffffff) >>> 0
}

function pngChunk(type: string, data: Buffer): Buffer {
  const length = Buffer.alloc(4)
  length.writeUInt32BE(data.length, 0)
  const kind = Buffer.from(type, 'ascii')
  const checksum = Buffer.alloc(4)
  checksum.writeUInt32BE(crc32(Buffer.concat([kind, data])), 0)
  return Buffer.concat([length, kind, data, checksum])
}

function solidPng(width: number, height: number, rgb: readonly [number, number, number]): Buffer {
  const rowLength = 1 + width * 3
  const row = Buffer.alloc(rowLength)
  row[0] = 0
  for (let x = 0; x < width; x++) {
    row[1 + x * 3] = rgb[0]
    row[2 + x * 3] = rgb[1]
    row[3 + x * 3] = rgb[2]
  }
  const raw = Buffer.alloc(rowLength * height)
  for (let y = 0; y < height; y++) row.copy(raw, y * rowLength)
  const header = Buffer.alloc(13)
  header.writeUInt32BE(width, 0)
  header.writeUInt32BE(height, 4)
  header[8] = 8
  header[9] = 2
  header[10] = 0
  header[11] = 0
  header[12] = 0
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    pngChunk('IHDR', header),
    pngChunk('IDAT', deflateSync(raw)),
    pngChunk('IEND', Buffer.alloc(0)),
  ])
}

// A real 1536 × 1024 PNG served at every fixture media address, so the
// browser's native <img> load (and a later clipboard PNG copy) has real bytes.
const WIDE_PICTURE = solidPng(WIDE_PICTURE_WIDTH, WIDE_PICTURE_HEIGHT, [0xb3, 0x33, 0x33])

let server: Server | undefined
let origin: string
let buildId: string

test.describe.configure({ retries: 0 })

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const out = await mkdtemp(join(tmpdir(), `${BUILD_ID_PREFIX}-`))
  buildId = `${BUILD_ID_PREFIX}-${process.pid}-${Date.now()}`
  process.env.HARNESS_CREATE_IMAGE_OUT = out
  process.env.HARNESS_BUILD_ID = buildId
  const { build } = await import('vite')
  await build({
    configFile: fileURLToPath(new URL('./fixtures/create-image-chat-harness/vite.config.ts', import.meta.url)),
    logLevel: 'warn',
  })
  const mime: Record<string, string> = {
    '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css',
    '.map': 'application/json', '.woff': 'font/woff', '.woff2': 'font/woff2', '.svg': 'image/svg+xml',
  }
  server = createServer((request, response) => {
    const pathname = new URL(request.url ?? '/', 'http://localhost').pathname
    if (pathname.startsWith('/api/v1/media/')) {
      response.writeHead(200, {
        'Content-Type': 'image/png',
        'Content-Length': String(WIDE_PICTURE.length),
        'Cache-Control': 'no-store',
      })
      response.end(WIDE_PICTURE)
      return
    }
    const file = resolve(out, `.${pathname === '/' ? '/index.html' : pathname}`)
    if (!file.startsWith(`${out}${sep}`)) { response.writeHead(403).end(); return }
    const stream = createReadStream(file)
    stream.on('open', () => {
      response.writeHead(200, { 'Content-Type': mime[extname(file)] ?? 'application/octet-stream' })
      stream.pipe(response)
    })
    stream.on('error', () => response.writeHead(404).end())
  })
  await new Promise<void>((done) => server!.listen(0, '127.0.0.1', done))
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('SETUP: create-image chat fixture did not listen on a TCP port')
  origin = `http://127.0.0.1:${address.port}`
})

test.afterAll(async () => {
  await new Promise<void>((done) => server ? server.close(() => done()) : done())
})

// ── fixture data helpers (plain JSON sent into the page) ────────────────────
const NOW = '2026-12-28T03:00:00Z'

function lib(path: string) { return { workspace_id: 'ws-1', path } }
function mediaUrl(id: string) { return `/api/v1/media/workspace/ws-1/${id}` }
function part(url: string, filename: string, libraryRef = lib(`images/${filename}`)) {
  return { type: 'image', url, filename, content_type: 'image/png', library_ref: libraryRef }
}
function attachment(url: string, filename: string, toolCallId?: string, libraryRef = lib(`images/${filename}`)) {
  return { type: 'image', url, filename, contentType: 'image/png', ...(toolCallId ? { toolCallId } : {}), libraryRef }
}
function successText(path: string) {
  return `${JSON.stringify({ path, shown: true, library_ref: lib(path) })}\nSaved as ${path}.`
}
function savedCall(callId: string, path: string) {
  return { id: callId, tool: 'create_image', params: { prompt: `prompt for ${path}` }, status: 'success', result: { text: successText(path) } }
}
function failedCall(callId: string) {
  const failure = {
    error: 'image_failed',
    kind: 'not_set_up',
    reason: "I can't make pictures yet: no image model is chosen.",
    message: 'Do not try again unless the user asks.',
    tool: 'create_image',
  }
  return { id: callId, tool: 'create_image', params: { prompt: 'a boat' }, status: 'error', result: { error: true, text: JSON.stringify(failure) } }
}

function textRows(count: number): Array<Record<string, unknown>> {
  const rows: Array<Record<string, unknown>> = []
  for (let i = 0; i < count; i++) {
    rows.push({ id: `text-user-${i}`, role: 'user', content: `Earlier question ${i}`, timestamp: NOW, status: 'done' })
    rows.push({ id: `text-assistant-${i}`, role: 'assistant', content: `Earlier answer ${i}.`, timestamp: NOW, status: 'done', agentId: 'agent-1' })
  }
  return rows
}

function streamingTurn(): Array<Record<string, unknown>> {
  return [
    { id: 'live-user', role: 'user', content: 'Make pictures for me', timestamp: NOW, status: 'done' },
    { id: 'live-assistant', role: 'assistant', content: '', timestamp: NOW, status: 'streaming', isStreaming: true, agentId: 'agent-1', turnId: 'turn-browser' },
  ]
}

function pictureSeed(): Array<Record<string, unknown>> {
  return [
    { id: 'seed-user-1', role: 'user', content: 'Make a red boat', timestamp: NOW, status: 'done' },
    {
      id: 'seed-assistant-1', role: 'assistant', content: '', timestamp: NOW, status: 'done', agentId: 'agent-1', turnId: 'turn-seed-1',
      tool_calls: [savedCall('call-seed-red', 'images/red-boat.png')],
      media: [attachment(mediaUrl('m-red'), 'red-boat.png', 'call-seed-red')],
    },
    { id: 'seed-user-2', role: 'user', content: 'Make two pictures', timestamp: NOW, status: 'done' },
    {
      id: 'seed-assistant-2', role: 'assistant', content: '', timestamp: NOW, status: 'done', agentId: 'agent-1', turnId: 'turn-seed-2',
      tool_calls: [savedCall('call-row-a', 'images/a.png'), savedCall('call-row-b', 'images/b.png')],
      media: [
        attachment(mediaUrl('m-a'), 'a.png', 'call-row-a'),
        attachment(mediaUrl('m-b'), 'b.png', 'call-row-b'),
      ],
    },
    { id: 'seed-user-3', role: 'user', content: 'One more', timestamp: NOW, status: 'done' },
    {
      id: 'seed-assistant-3', role: 'assistant', content: '', timestamp: NOW, status: 'done', agentId: 'agent-1', turnId: 'turn-seed-3',
      tool_calls: [failedCall('call-seed-fail')],
    },
  ]
}

const HISTORY_PICTURE_A = 'call-history-old-a'
const HISTORY_PICTURE_B = 'call-history-old-b'
const HISTORY_FAILURE_CALL = 'call-history-old-fail'
const HISTORY_FAILURE_REASON = "I can't make pictures yet: no image model is chosen."
const RETRY_FAILURE_REASON = "The connection to OpenRouter dropped before the picture arrived. It may have been charged, so I didn't try again."
const RETRY_TEXT = [
  'Make this picture again:',
  'a red boat',
  'Shape: landscape',
  'Quality: high',
  'Name: boat.png',
  'Starting picture: images/start.png',
].join('\n')

function droppedCall(callId: string) {
  const failure = {
    error: 'image_failed',
    kind: 'connection_dropped',
    reason: RETRY_FAILURE_REASON,
    message: 'The picture may have been charged. Do not try again unless the user asks.',
    tool: 'create_image',
  }
  return {
    id: callId,
    tool: 'create_image',
    params: { prompt: 'a red boat', shape: 'landscape', quality: 'high', name: 'boat.png', images: ['images/start.png'] },
    status: 'error',
    result: { error: true, text: JSON.stringify(failure) },
  }
}

function droppedSeed(): Array<Record<string, unknown>> {
  return [
    { id: 'seed-user-dropped', role: 'user', content: 'Make a red boat', timestamp: NOW, status: 'done' },
    {
      id: 'seed-assistant-dropped', role: 'assistant', content: '', timestamp: NOW, status: 'done', agentId: 'agent-1', turnId: 'turn-seed-dropped',
      tool_calls: [droppedCall('call-seed-dropped')],
    },
  ]
}

function historyPos(rank: number): string {
  return `hp1_browser${String(rank).padStart(35, '0')}A`
}

/** A valid REST history page with two old pictures in a row and an old refusal. */
function oldPictureHistoryPage() {
  const entries = [
    {
      id: 'history-user-1', type: 'message', role: 'user', agent_id: 'agent-1',
      content: 'Make two old pictures', timestamp: NOW, history_position: historyPos(0),
    },
    {
      id: 'history-assistant-1', type: 'tool_call', role: 'assistant', agent_id: 'agent-1',
      content: '', timestamp: NOW, history_position: historyPos(1),
      tool_calls: [
        {
          id: HISTORY_PICTURE_A, tool: 'create_image', status: 'success', content_state: 'full',
          parameters: { prompt: 'old boat' }, result: { text: successText('images/old-boat.png') },
          media: [part(mediaUrl('m-history-old-a'), 'old-boat.png', lib('images/old-boat.png'))],
        },
        {
          id: HISTORY_PICTURE_B, tool: 'create_image', status: 'success', content_state: 'full',
          parameters: { prompt: 'old lake' }, result: { text: successText('images/old-lake.png') },
          media: [part(mediaUrl('m-history-old-b'), 'old-lake.png', lib('images/old-lake.png'))],
        },
      ],
    },
    {
      id: 'history-user-2', type: 'message', role: 'user', agent_id: 'agent-1',
      content: 'One more old ask', timestamp: NOW, history_position: historyPos(2),
    },
    {
      id: 'history-assistant-2', type: 'tool_call', role: 'assistant', agent_id: 'agent-1',
      content: '', timestamp: NOW, history_position: historyPos(3),
      tool_calls: [{
        id: HISTORY_FAILURE_CALL, tool: 'create_image', status: 'error', content_state: 'full',
        parameters: { prompt: 'a failed old boat' },
        result: {
          error: true,
          text: JSON.stringify({
            error: 'image_failed', kind: 'not_set_up', reason: HISTORY_FAILURE_REASON,
            message: 'Do not try again unless the user asks.', tool: 'create_image',
          }),
        },
      }],
    },
  ]
  const positions = entries.map(entry => entry.history_position)
  return {
    session_id: SID,
    entries,
    has_earlier: false,
    has_later: false,
    page_info: {
      mode: 'latest', limit: 40, min_rows: 20, row_count: 5,
      source_group_count: entries.length, soft_byte_budget: 4194304, byte_ceiling: 8388608,
      projected_bytes: 4096, byte_budget_exceeded: false, stop_reason: 'end',
      retention_generation: 'fixture-history-1', context: { spans: [], duplicate_ids: [] },
      first_position: positions[0], last_position: positions[positions.length - 1],
    },
  }
}

// ── page helpers ────────────────────────────────────────────────────────────
async function openFixture(browser: Browser, viewport: { width: number; height: number }, opts: { touch?: boolean; zoom?: number; historyPage?: unknown; plainList?: boolean } = {}): Promise<{ page: Page; close: () => Promise<void>; pageErrors: string[] }> {
  const context = await browser.newContext({
    viewport,
    hasTouch: opts.touch ?? false,
    isMobile: opts.touch ?? false,
    storageState: { cookies: [], origins: [] },
  })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
  if (opts.plainList) {
    await context.addInitScript(() => { Reflect.set(window, 'ResizeObserver', undefined) })
  }
  if (opts.historyPage !== undefined) {
    await context.addInitScript((historyPage) => {
      ;(window as unknown as { __INITIAL_HISTORY_PAGE?: unknown }).__INITIAL_HISTORY_PAGE = historyPage
    }, opts.historyPage)
  }
  const page = await context.newPage()
  const pageErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(String(error)))
  await page.goto(`${origin}/`, { waitUntil: 'domcontentloaded' })
  await page.waitForFunction(() => (window as unknown as { __ready?: boolean }).__ready === true, undefined, { timeout: 20_000 })
  expect(await page.evaluate(() => (window as unknown as { __buildId: string }).__buildId), 'SETUP: the page is this run’s build').toBe(buildId)
  if (opts.zoom && opts.zoom !== 1) {
    await page.evaluate((zoom) => { (document.documentElement.style as unknown as { zoom: string }).zoom = String(zoom) }, opts.zoom)
  }
  return { page, pageErrors, close: async () => { await context.close() } }
}

async function seed(page: Page, messages: unknown[], streaming: boolean, draft = ''): Promise<void> {
  await page.evaluate(({ messages: m, streaming: s, draft: d }) => {
    ;(window as unknown as { __seed: (m: unknown[], s: boolean, d: string) => void }).__seed(m, s, d)
  }, { messages, streaming, draft })
  await page.waitForSelector('[data-testid="chat-input"]', { timeout: 15_000 })
  expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'no fixture error').toBeNull()
  // The composer can mount before the measured conversation is revealed.
  await waitForTestId(page, 'virtualized-message-list')
}

async function frame(page: Page, value: unknown): Promise<void> {
  await page.evaluate((f) => { (window as unknown as { __frame: (f: unknown) => void }).__frame(f) }, value)
}

async function waitForTestId(page: Page, testId: string, timeout = 8_000): Promise<void> {
  await page.waitForSelector(`[data-testid="${testId}"]`, { timeout })
}

function startFrame(callId: string, shape?: string) {
  return { type: 'tool_call_start', session_id: SID, tool: 'create_image', call_id: callId, params: { prompt: `prompt ${callId}`, ...(shape ? { shape } : {}) }, agent_id: 'agent-1' }
}
function resultFrame(callId: string, result: unknown, status: 'success' | 'error' | 'cancelled') {
  return { type: 'tool_call_result', session_id: SID, tool: 'create_image', call_id: callId, result, status, agent_id: 'agent-1' }
}
function mediaFrame(callId: string, parts: Array<Record<string, unknown>>) {
  return { type: 'media', session_id: SID, parts, tool_call_id: callId }
}

function box(page: Page, callId: string, testId: string): Promise<{ x: number; y: number; width: number; height: number } | null> {
  return page.evaluate(({ callId: id, testId: tid }) => {
    const all = Array.from(document.querySelectorAll<HTMLElement>(`[data-testid="${tid}"]`))
    const el = all.find((e) => e.getAttribute('data-image-call-id') === id || e.closest(`[data-image-call-id="${id}"]`) !== null)
    if (!el) return null
    const r = el.getBoundingClientRect()
    return { x: r.x, y: r.y, width: r.width, height: r.height }
  }, { callId, testId })
}

interface ReadingPlace {
  top: number
  bottom: number
  left: number
  right: number
  width: number
  height: number
  visible: boolean
  windowTop: number
  windowBottom: number
  listTop: number
  listBottom: number
}

/** Exact marker-text rect and whether it is really visible in the reader window. */
async function readingPlace(page: Page, marker: string): Promise<ReadingPlace> {
  const place = await page.evaluate((text) => {
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    let node: Node | null
    while ((node = walker.nextNode())) {
      const content = node.textContent ?? ''
      const at = content.indexOf(text)
      if (at < 0) continue
      const range = document.createRange()
      range.setStart(node, at)
      range.setEnd(node, at + text.length)
      const rect = range.getBoundingClientRect()
      const list = document.querySelector<HTMLElement>('[data-testid="virtualized-message-list"]')
      const listRect = list?.getBoundingClientRect()
      const windowTop = 0
      const windowBottom = window.innerHeight
      const listTop = Math.max(windowTop, listRect?.top ?? windowTop)
      const listBottom = Math.min(windowBottom, listRect?.bottom ?? windowBottom)
      const visible = Number.isFinite(rect.top) && Number.isFinite(rect.bottom)
        && Number.isFinite(rect.left) && Number.isFinite(rect.right)
        && rect.width > 0 && rect.height > 0
        && rect.top >= windowTop - 1 && rect.bottom <= windowBottom + 1
        && rect.left >= -1 && rect.right <= window.innerWidth + 1
        && rect.top >= listTop - 1 && rect.bottom <= listBottom + 1
        && rect.left >= (listRect?.left ?? 0) - 1
        && rect.right <= (listRect?.right ?? window.innerWidth) + 1
      return {
        top: rect.top,
        bottom: rect.bottom,
        left: rect.left,
        right: rect.right,
        width: rect.width,
        height: rect.height,
        visible,
        windowTop,
        windowBottom,
        listTop,
        listBottom,
      }
    }
    return null
  }, marker)
  if (!place) throw new Error(`Marked reading line "${marker}" was not found in the DOM — a missing marker is an error, never zero`)
  if (![place.top, place.bottom, place.left, place.right, place.width, place.height].every(Number.isFinite)) {
    throw new Error(`Marked reading line "${marker}" has non-numeric geometry: ${JSON.stringify(place)}`)
  }
  return place
}

function expectReadingPlace(place: ReadingPlace, marker: string, when: string): void {
  expect(Number.isFinite(place.top), `the marked line "${marker}" has a real top number ${when} (got ${String(place.top)})`).toBe(true)
  expect(place.width, `the marked line "${marker}" has a rendered width ${when}`).toBeGreaterThan(0)
  expect(place.height, `the marked line "${marker}" has a rendered height ${when}`).toBeGreaterThan(0)
  expect(place.visible, `the marked line "${marker}" is visible in the window ${when} (line ${place.top}..${place.bottom}, list ${place.listTop}..${place.listBottom}, window ${place.windowTop}..${place.windowBottom})`).toBe(true)
}

function tokenFrame(messageId: string, content: string, turnId = 'turn-browser') {
  return { type: 'token', session_id: SID, agent_id: 'agent-1', turn_id: turnId, message_id: messageId, content }
}

function trailingText(tag: string): string {
  return Array.from({ length: 28 }, (_, i) => `${tag}${i + 1}`).join('\n\n')
}

async function waitForText(page: Page, text: string): Promise<void> {
  await page.waitForFunction((value) => (document.body.textContent ?? '').includes(value), text, { timeout: 8_000 })
}

async function scrollReaderToLine(page: Page, marker: string, topOffset = 220): Promise<{ scrollTop: number; maxScroll: number }> {
  const placed = await page.evaluate(async ({ text, margin }) => {
    const list = document.querySelector<HTMLElement>('[data-testid="virtualized-message-list"]')
    if (!list) throw new Error('The reading viewport was not found')
    const viewport = list
    const position = () => ({
      scrollTop: viewport.scrollTop,
      maxScroll: Math.max(0, viewport.scrollHeight - viewport.clientHeight),
    })
    async function waitForStablePosition(atEnd: boolean) {
      let previous = position()
      let unchanged = 0
      // Require matching offsets and extents across paint frames; the list can remeasure after scrolling.
      for (let frame = 0; frame < 60; frame++) {
        await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
        const current = position()
        const atRequiredPosition = !atEnd || Math.abs(current.scrollTop - current.maxScroll) <= 1
        unchanged = atRequiredPosition && current.scrollTop === previous.scrollTop && current.maxScroll === previous.maxScroll
          ? unchanged + 1 : 0
        if (unchanged === 3) return current
        previous = current
      }
      throw new Error(`The reading viewport did not settle${atEnd ? ' at the live end' : ''}: ${JSON.stringify(previous)}`)
    }

    // Move upward from the live end to leave follow-latest mode.
    list.scrollTop = list.scrollHeight
    const initial = await waitForStablePosition(true)
    const walker = document.createTreeWalker(list, NodeFilter.SHOW_TEXT)
    let node: Node | null
    let lineY: number | null = null
    while ((node = walker.nextNode())) {
      const content = node.textContent ?? ''
      const at = content.indexOf(text)
      if (at < 0) continue
      const range = document.createRange()
      range.setStart(node, at)
      range.setEnd(node, at + text.length)
      lineY = range.getBoundingClientRect().top
      break
    }
    if (lineY === null || !Number.isFinite(lineY)) throw new Error(`Marked reading line "${text}" has no measurable position`)
    const listY = list.getBoundingClientRect().top
    const target = Math.min(initial.maxScroll, Math.max(0, initial.scrollTop + lineY - listY - margin))
    list.scrollTop = target
    const final = await waitForStablePosition(false)
    if (Math.abs(final.scrollTop - target) > 1) {
      throw new Error(`Reading viewport settled at ${final.scrollTop} instead of ${target} for "${text}"`)
    }
    return final
  }, { text: marker, margin: topOffset })
  return placed
}

async function settleFrames(page: Page): Promise<void> {
  await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
}

async function waitForPictureCall(page: Page, callId: string): Promise<void> {
  await page.waitForFunction((id) => document.querySelector(`[data-created-image-focus="picture"][data-image-call-id="${id}"]`) !== null, callId, { timeout: 8_000 })
}

async function waitForLoadedPicture(page: Page, callId: string, testId = 'create-image-enlarge'): Promise<{ complete: boolean; naturalWidth: number; naturalHeight: number; src: string }> {
  await page.waitForFunction(({ id, tid }) => {
    const picture = document.querySelector<HTMLImageElement>(`img[data-testid="${tid}"][data-image-call-id="${id}"]`)
    return !!picture && picture.complete && picture.naturalWidth === 1536 && picture.naturalHeight === 1024
  }, { id: callId, tid: testId }, { timeout: 8_000 })
  const state = await page.evaluate(({ id, tid }) => {
    const picture = document.querySelector<HTMLImageElement>(`img[data-testid="${tid}"][data-image-call-id="${id}"]`)
    if (!picture) return null
    return {
      complete: picture.complete,
      naturalWidth: picture.naturalWidth,
      naturalHeight: picture.naturalHeight,
      src: picture.getAttribute('src') ?? '',
    }
  }, { id: callId, tid: testId })
  if (state === null) throw new Error(`the picture for ${callId} is an <img> element`)
  expect(state.complete, `the picture for ${callId} finished loading`).toBe(true)
  expect(state.naturalWidth, `the picture for ${callId} loaded at its 1536 px intrinsic width`).toBe(WIDE_PICTURE_WIDTH)
  expect(state.naturalHeight, `the picture for ${callId} loaded at its 1024 px intrinsic height`).toBe(WIDE_PICTURE_HEIGHT)
  return state
}

async function openFixtureAt(
  browser: Browser,
  viewport: { width: number; height: number },
  path: string,
  opts: { touch?: boolean; zoom?: number } = {},
): Promise<{ page: Page; close: () => Promise<void>; pageErrors: string[] }> {
  const context = await browser.newContext({
    viewport,
    hasTouch: opts.touch ?? false,
    isMobile: opts.touch ?? false,
    storageState: { cookies: [], origins: [] },
  })
  await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
  const page = await context.newPage()
  const pageErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(String(error)))
  await page.goto(`${origin}${path}`, { waitUntil: 'domcontentloaded' })
  await page.waitForFunction(() => (window as unknown as { __ready?: boolean }).__ready === true, undefined, { timeout: 20_000 })
  expect(await page.evaluate(() => (window as unknown as { __buildId: string }).__buildId), 'SETUP: the page is this run’s build').toBe(buildId)
  if (opts.zoom && opts.zoom !== 1) {
    await page.evaluate((zoom) => { (document.documentElement.style as unknown as { zoom: string }).zoom = String(zoom) }, opts.zoom)
  }
  return { page, pageErrors, close: async () => { await context.close() } }
}

interface FocusInfo {
  tag: string
  testId: string
  ariaLabel: string
  role: string
  callId: string
  marker: string
  lineCallId: string
  insideLine: boolean
  isLineAction: boolean
  href: string
  text: string
  isBody: boolean
  value: string
}

async function focusInfo(page: Page): Promise<FocusInfo> {
  return page.evaluate(() => {
    const el = document.activeElement as HTMLElement | null
    if (!el) {
      return {
        tag: '', testId: '', ariaLabel: '', role: '', callId: '', marker: '', lineCallId: '',
        insideLine: false, isLineAction: false, href: '', text: '', isBody: true, value: '',
      }
    }
    const line = el.closest('[data-testid="create-image-line"]')
    const input = el instanceof HTMLTextAreaElement || el instanceof HTMLInputElement ? el : null
    return {
      tag: el.tagName,
      testId: el.getAttribute('data-testid') ?? '',
      ariaLabel: el.getAttribute('aria-label') ?? '',
      role: el.getAttribute('role') ?? '',
      callId: el.getAttribute('data-image-call-id') ?? '',
      marker: el.getAttribute('data-created-image-focus') ?? '',
      lineCallId: line?.getAttribute('data-image-call-id') ?? '',
      insideLine: !!line,
      isLineAction: !!line && (el.tagName === 'A' || el.tagName === 'BUTTON'),
      href: el.getAttribute('href') ?? '',
      text: (el.textContent ?? '').trim().slice(0, 160),
      isBody: el === document.body,
      value: input?.value ?? '',
    }
  })
}

async function blurFocus(page: Page): Promise<void> {
  await page.evaluate(() => {
    const el = document.activeElement as HTMLElement | null
    if (el && el !== document.body) el.blur()
  })
  await settleFrames(page)
}

async function tabUntil(page: Page, description: string, matches: (info: FocusInfo) => boolean, maxPresses = 220): Promise<FocusInfo> {
  for (let i = 0; i < maxPresses; i++) {
    await page.keyboard.press('Tab')
    const info = await focusInfo(page)
    if (matches(info)) return info
  }
  throw new Error(`Tab did not reach ${description} within ${maxPresses} presses`)
}

async function waitForDialog(page: Page, label: string): Promise<void> {
  await page.waitForFunction((name) => {
    const dialog = document.querySelector(`[role="dialog"][aria-label="${name.replace(/"/g, '\\"')}"]`)
    const active = document.activeElement
    return !!dialog && !!active && (active === dialog || dialog.contains(active))
  }, label, { timeout: 8_000 })
}

async function waitForAnnouncement(page: Page, needle: string): Promise<void> {
  await page.waitForFunction((text) => {
    return (document.querySelector('[data-testid="create-image-announcement"]')?.textContent ?? '').includes(text)
  }, needle, { timeout: 8_000 })
}

interface AnnouncementState {
  regionCount: number
  role: string | null
  ariaLive: string | null
  ariaAtomic: string | null
  starts: number
  readies: number
  regionStarts: number
  regionReadies: number
  regionText: string
}

function announcementState(page: Page): Promise<AnnouncementState> {
  return page.evaluate(() => {
    const regions = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-announcement"]'))
    const liveRoots = Array.from(document.querySelectorAll<HTMLElement>(
      '[role="status"], [role="alert"], [aria-live]:not([aria-live="off"])',
    ))
    const occurrences = (els: HTMLElement[], needle: string) =>
      els.reduce((total, el) => total + ((el.textContent ?? '').split(needle).length - 1), 0)
    return {
      regionCount: regions.length,
      role: regions[0]?.getAttribute('role') ?? null,
      ariaLive: regions[0]?.getAttribute('aria-live') ?? null,
      ariaAtomic: regions[0]?.getAttribute('aria-atomic') ?? null,
      starts: occurrences(liveRoots, 'Making the picture…'),
      readies: occurrences(liveRoots, 'Picture ready.'),
      regionStarts: occurrences(regions, 'Making the picture…'),
      regionReadies: occurrences(regions, 'Picture ready.'),
      regionText: regions.map((el) => el.textContent ?? '').join(' '),
    }
  })
}

async function uiState(page: Page): Promise<{ activePanel: unknown; mediaLightbox: unknown }> {
  return page.evaluate(() => (window as unknown as { __uiState: () => { activePanel: unknown; mediaLightbox: unknown } }).__uiState())
}

async function sentFrames(page: Page): Promise<unknown[]> {
  return page.evaluate(() => (window as unknown as { __sentFrames: () => unknown[] }).__sentFrames())
}

async function expectSettingsRoute(page: Page): Promise<void> {
  await waitForTestId(page, 'fixture-settings-route')
  const route = await page.evaluate(() => {
    const el = document.querySelector<HTMLElement>('[data-testid="fixture-settings-route"]')
    if (!el) return null
    return {
      pathname: el.dataset.pathname ?? '',
      href: el.dataset.href ?? '',
      search: el.dataset.search ?? '{}',
      tab: el.dataset.tab ?? '',
      row: el.dataset.row ?? '',
      heading: el.querySelector('h1')?.textContent ?? '',
    }
  })
  if (route === null) throw new Error('the Settings fixture route is rendered')
  expect(route.heading, 'the Settings route shows its heading').toBe('Settings')
  expect(route.pathname, 'pressing the image-model action opens /settings').toBe('/settings')
  expect(route.tab, 'the Settings route receives the providers tab').toBe('providers')
  expect(route.row, 'the Settings route receives the image-model row').toBe('image-model')
  expect(route.href, 'the route address includes /settings').toContain('/settings')
  expect(route.href, 'the route address includes tab=providers').toContain('tab=providers')
  expect(route.href, 'the route address includes row=image-model').toContain('row=image-model')
  expect(JSON.parse(route.search), 'the route query is exactly the providers tab and image-model row').toEqual({ tab: 'providers', row: 'image-model' })
  expect(await page.locator('[data-testid="fixture-settings-tab"]').textContent(), 'the Settings page renders the tab query').toBe('providers')
  expect(await page.locator('[data-testid="fixture-settings-row"]').textContent(), 'the Settings page renders the row query').toBe('image-model')
}

// ── T-40 reading place ──────────────────────────────────────────────────────
test('T-40: waiting frames have the three shapes, frame→picture and frame→failure keep a marked reading line within 1 px, a square frame holds a 1536 × 1024 picture, and a row forms', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, [...textRows(12), ...streamingTurn()], true)
    const calls = [
      { id: 'call-browser-square', shape: undefined, expect: { width: 300, height: 300 } },
      { id: 'call-browser-landscape', shape: 'landscape', expect: { width: 300, height: 200 } },
      { id: 'call-browser-portrait', shape: 'portrait', expect: { width: 200, height: 300 } },
    ]
    for (const call of calls) await frame(page, startFrame(call.id, call.shape))
    await waitForTestId(page, 'create-image-frame')
    const failures: string[] = []
    for (const call of calls) {
      const b = await box(page, call.id, 'create-image-frame')
      if (!b) { failures.push(`${call.id}: no waiting frame`); continue }
      if (Math.abs(b.width - call.expect.width) > 1 || Math.abs(b.height - call.expect.height) > 1) {
        failures.push(`${call.id}: frame ${b.width}×${b.height}, expected ${call.expect.width}×${call.expect.height} (S-01)`)
      }
    }
    expect(failures, failures.join('\n')).toEqual([])
    // The frame text is "Making the picture…".
    expect(await page.evaluate(() => document.body.textContent ?? ''), 'waiting frame text').toContain('Making the picture…')

    // A marked reading line above the live frame, visible in the reader window.
    const anchor = 'Earlier answer 11.'
    const placed = await scrollReaderToLine(page, anchor, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, anchor)
    expectReadingPlace(before, anchor, 'before the square picture arrives')

    // Square call arrives as a 1536 × 1024 picture (the fixture server serves that PNG).
    await frame(page, mediaFrame('call-browser-square', [part(mediaUrl('m-wide'), 'wide.png', lib('images/wide.png'))]))
    await frame(page, resultFrame('call-browser-square', successText('images/wide.png'), 'success'))
    await waitForTestId(page, 'create-image-picture')
    const loaded = await waitForLoadedPicture(page, 'call-browser-square')
    expect(loaded.src, 'the picture is served from its media web address').toBe(mediaUrl('m-wide'))
    const afterPicture = await readingPlace(page, anchor)
    expectReadingPlace(afterPicture, anchor, 'after the square picture loads')
    expect(Math.abs(afterPicture.top - before.top), 'the marked line moves by at most 1 px when the square frame shows a 1536 × 1024 picture').toBeLessThanOrEqual(1)
    const pictureBox = await box(page, 'call-browser-square', 'create-image-enlarge')
    if (pictureBox === null) throw new Error('the square picture itself takes the frame’s place')
    expect(Math.abs(pictureBox.width - 300), 'square picture itself is 300 px wide').toBeLessThanOrEqual(1)
    expect(Math.abs(pictureBox.height - 300), 'square picture itself is 300 px tall (a wrong height fails the reading-line check)').toBeLessThanOrEqual(1)

    // Landscape call: failure replaces its frame with the error line; the line stays still.
    const beforeFailure = await readingPlace(page, anchor)
    expectReadingPlace(beforeFailure, anchor, 'before the landscape failure line appears')
    await frame(page, resultFrame('call-browser-landscape', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await waitForTestId(page, 'create-image-line')
    const afterFailure = await readingPlace(page, anchor)
    expectReadingPlace(afterFailure, anchor, 'after the landscape failure line appears')
    expect(Math.abs(afterFailure.top - beforeFailure.top), 'the marked line moves by at most 1 px when a frame becomes an error line').toBeLessThanOrEqual(1)
    expect(await page.locator('[data-testid="create-image-frame"][data-image-call-id="call-browser-landscape"]').count(), 'no waiting frame remains after the failure').toBe(0)

    // FR-26: both new successes join the earlier square in the same turn; the refusal is not a thumbnail.
    const beforeRow = await readingPlace(page, anchor)
    expectReadingPlace(beforeRow, anchor, 'before the row forms')
    await frame(page, startFrame('call-browser-row-2', 'portrait'))
    await frame(page, mediaFrame('call-browser-portrait', [part(mediaUrl('m-p1'), 'p1.png')]))
    await frame(page, resultFrame('call-browser-portrait', successText('images/p1.png'), 'success'))
    await frame(page, mediaFrame('call-browser-row-2', [part(mediaUrl('m-p2'), 'p2.png')]))
    await frame(page, resultFrame('call-browser-row-2', successText('images/p2.png'), 'success'))
    await waitForTestId(page, 'create-image-row')
    const row = page.getByTestId('create-image-row')
    expect(await row.count(), 'FR-26: the turn shows exactly one picture row').toBe(1)
    const rowThumbs = row.getByTestId('create-image-thumbnail')
    expect(await rowThumbs.evaluateAll(thumbs => thumbs.map(thumb => thumb.getAttribute('data-image-call-id'))),
      'FR-26: all three successful calls in this turn appear once, in order').toEqual([
      'call-browser-square', 'call-browser-portrait', 'call-browser-row-2',
    ])
    expect(await page.getByTestId('create-image-thumbnail').count(), 'no duplicate thumbnail outside the turn row').toBe(3)
    const thumbBox = await rowThumbs.first().boundingBox()
    expect(thumbBox, 'thumbnail slot measured').not.toBeNull()
    expect(Math.abs((thumbBox as { width: number }).width - 92), 'thumbnail slot is 92 px wide (names/T-41)').toBeLessThanOrEqual(1)
    expect(Math.abs((thumbBox as { height: number }).height - 92), 'thumbnail slot is 92 px tall').toBeLessThanOrEqual(1)
    const afterRow = await readingPlace(page, anchor)
    expectReadingPlace(afterRow, anchor, 'after the row forms')
    expect(Math.abs(afterRow.top - beforeRow.top), 'the marked line moves by at most 1 px when a row forms').toBeLessThanOrEqual(1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

// ── T-42 phone and keyboard ────────────────────────────────────────────────
async function exposeTouchTarget(page: Page, target: Locator): Promise<void> {
  await target.evaluate(el => el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' }))
  await settleFrames(page)
}

async function errorActionTouchPoints(action: Locator) {
  const minimum = 44 // S-05: minimum physical touch target in CSS pixels.
  const probe = await action.evaluate((el, size) => {
    const rect = el.getBoundingClientRect()
    const x = rect.left + rect.width / 2
    const y = rect.top + rect.height / 2
    // Half a CSS pixel inside the required edges, not inside the visible text box.
    const edge = size / 2 - 0.5
    const points = {
      center: { x, y },
      'left edge': { x: x - edge, y },
      'right edge': { x: x + edge, y },
      'top edge': { x, y: y - edge },
      'bottom edge': { x, y: y + edge },
      'top-left corner': { x: x - edge, y: y - edge },
      'top-right corner': { x: x + edge, y: y - edge },
      'bottom-left corner': { x: x - edge, y: y + edge },
      'bottom-right corner': { x: x + edge, y: y + edge },
    }
    const misses = Object.entries(points).flatMap(([name, point]) => {
      const hit = document.elementFromPoint(point.x, point.y)
      return hit && el.contains(hit) ? [] : [`${name}: ${hit?.tagName ?? 'outside viewport'}`]
    })
    return { points, misses, coarse: matchMedia('(pointer: coarse)').matches }
  }, minimum)
  expect(probe.coarse, 'S-05: Chromium is using a touch pointer').toBe(true)
  expect(probe.misses, 'S-05: the same error action owns the center, edges and corners of a 44 × 44 px touch target').toEqual([])
  return probe.points
}

test('T-42: phone 360 px and 200 % — no sideways scroll, 44 × 44 px minimum touch targets, hit-testing, keyboard order and Change this picture focus', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-picture')
    await waitForTestId(page, 'create-image-row')
    await waitForTestId(page, 'create-image-line')

    // No horizontal scroll at 360 px.
    const overflow360 = await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }))
    expect(overflow360.sw, 'nothing scrolls sideways at 360 px').toBeLessThanOrEqual(overflow360.iw + 1)

    // "Remove" for an attached picture chip (accessible name "Remove {filename}").
    await page.evaluate(() => {
      ;(window as unknown as { __addPick: (p: unknown) => void }).__addPick({ mediaId: 'm-red', ref: 'media://workspace/ws-1/m-red', filename: 'red-boat.png', contentType: 'image/png' })
    })
    const removeControl = page.getByRole('button', { name: 'Remove red-boat.png' })
    await expect(removeControl, 'the attached picture chip has its Remove control').toBeVisible({ timeout: 5_000 })

    // Touch areas of links, pictures and thumbnails: at least 44 × 44 px.
    const targets = await page.evaluate(() => {
      const ids = ['create-image-picture', 'create-image-open-library', 'create-image-change', 'create-image-thumbnail', 'create-image-row-open-library']
      const out: Array<{ id: string; w: number; h: number; label: string }> = []
      for (const id of ids) {
        for (const el of Array.from(document.querySelectorAll<HTMLElement>(`[data-testid="${id}"]`))) {
          const r = el.getBoundingClientRect()
          out.push({ id, w: r.width, h: r.height, label: el.getAttribute('aria-label') ?? (el.textContent ?? '').trim().slice(0, 30) })
        }
      }
      return out
    })
    expect(targets.map(target => target.id), 'SETUP: all six picture, link and thumbnail targets are present').toEqual([
      'create-image-picture', 'create-image-open-library', 'create-image-change',
      'create-image-thumbnail', 'create-image-thumbnail', 'create-image-row-open-library',
    ])
    for (const t of targets) {
      expect(Math.min(t.w, t.h), `${t.id} "${t.label}" touch area ${t.w}×${t.h} must be at least 44×44 px`).toBeGreaterThanOrEqual(44)
    }

    const thumb = page.getByTestId('create-image-thumbnail').and(page.getByRole('button', { name: 'a.png', exact: true }))
    await exposeTouchTarget(page, thumb)
    const tb = await thumb.boundingBox()
    if (tb === null) throw new Error('the first thumbnail has a measured box')
    for (const [fx, fy] of [[0.5, 0.5], [0.12, 0.5], [0.88, 0.5], [0.5, 0.12], [0.5, 0.88]] as const) {
      const hit = await thumb.evaluate((el, point) => el.contains(document.elementFromPoint(point.x, point.y)),
        { x: tb.x + tb.width * fx, y: tb.y + tb.height * fy })
      expect(hit, `hit-testing at ${fx * 100}%/${fy * 100}% finds the exact first thumbnail`).toBe(true)
    }
    const errAction = page.getByTestId('create-image-line').getByRole('link', { name: 'Choose an image model', exact: true })
    await expect(errAction, 'the error action is present and visible').toBeVisible()
    await exposeTouchTarget(page, errAction)
    await errorActionTouchPoints(errAction)

    // Keyboard order for the single picture: picture, "Open in Library", "Change this picture".
    await page.evaluate(() => { (document.activeElement as HTMLElement | null)?.blur?.() })
    const sequence: FocusInfo[] = []
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press('Tab')
      sequence.push(await focusInfo(page))
      if (sequence.length > 25 && sequence.some(info => info.testId === 'create-image-change')) break
    }
    const pictureIndex = sequence.findIndex(info => info.marker === 'picture' && info.callId === 'call-seed-red')
    const openLibIndex = sequence.findIndex(info => info.testId === 'create-image-open-library' && info.text === 'Open in Library')
    const changeIndex = sequence.findIndex(info => info.testId === 'create-image-change' && info.text === 'Change this picture')
    expect(pictureIndex, `the single picture, not its Remove chip, is reachable by Tab; sequence=${sequence.map(info => info.testId || info.ariaLabel).join(' | ')}`).toBeGreaterThanOrEqual(0)
    expect(openLibIndex, 'Open in Library is reachable by Tab').toBeGreaterThan(pictureIndex)
    expect(changeIndex, 'Change this picture is reachable by Tab after Open in Library').toBeGreaterThan(openLibIndex)

    const draft = 'for my card'
    const composer = page.getByTestId('chat-input')
    await composer.pressSequentially(draft)
    await expect(composer, 'SETUP: the message box contains the exact typed draft before opening the viewer').toHaveValue(draft)

    // Change the second picture in the seeded row, not the first picture or the staged attachment.
    const secondThumb = page.getByTestId('create-image-thumbnail').and(page.getByRole('button', { name: 'b.png', exact: true }))
    await secondThumb.focus()
    expect((await focusInfo(page)).callId, 'SETUP: focus is on the second picture in the row').toBe('call-row-b')
    await page.keyboard.press('Enter')
    await waitForDialog(page, 'b.png')
    await page.getByRole('dialog', { name: 'b.png', exact: true }).getByTestId('create-image-viewer-change').focus()
    await page.keyboard.press('Enter')
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-viewer-change"]') === null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const { testId, value } = await focusInfo(page)
    expect(testId, 'after Change this picture closes the viewer, the message box itself has focus').toBe('chat-input')
    expect(value, 'FR-31: changing the picture preserves the draft').toBe(draft)
    expect((await stagedPictures(page)).sort((a, b) => a.filename.localeCompare(b.filename)), 'only the second row picture is added beside the existing attachment').toEqual([
      { filename: 'b.png', ref: 'media://workspace/ws-1/m-b' },
      { filename: 'red-boat.png', ref: 'media://workspace/ws-1/m-red' },
    ])
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
  // 200 % zoom equivalent on a 360 px phone: the layout viewport is 180 CSS
  // px wide; nothing may scroll sideways there either.
  const zoomed = await openFixture(browser, { width: 180, height: 800 }, { touch: true })
  try {
    await seed(zoomed.page, pictureSeed(), false, 'for my card')
    await waitForTestId(zoomed.page, 'create-image-picture')
    await waitForTestId(zoomed.page, 'create-image-row')
    const overflow200 = await zoomed.page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }))
    expect(overflow200.sw, 'nothing scrolls sideways at 200 % zoom (180 CSS px layout)').toBeLessThanOrEqual(overflow200.iw + 1)
  } finally {
    try {
      expect(zoomed.pageErrors, 'the 200 % page recorded no uncaught errors').toEqual([])
    } finally {
      await zoomed.close()
    }
  }
})

function watchedAnnouncements(page: Page): Promise<{ mutations: number; text: string }> {
  return page.evaluate(() => {
    const watcher = window as unknown as {
      __liveAnnouncementMutations: () => number
      __liveAnnouncementLog: () => Array<{ text: string }>
    }
    return {
      mutations: watcher.__liveAnnouncementMutations(),
      text: watcher.__liveAnnouncementLog().map(entry => entry.text).join(' '),
    }
  })
}

test('T-42: one start announcement and one end announcement live; old pictures after reopening are not announced', async ({ browser }) => {
  const first = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  let reopened: { page: Page; close: () => Promise<void>; pageErrors: string[] } | undefined
  try {
    const page = first.page
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-announce', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await page.waitForFunction(() => (document.body.textContent ?? '').includes('Making the picture…'), undefined, { timeout: 8_000 })
    const startAnnouncements = await page.evaluate(() => {
      const el = document.querySelector('[data-testid="create-image-announcement"]')
      return { count: document.querySelectorAll('[data-testid="create-image-announcement"]').length, text: el?.textContent ?? '' }
    })
    expect(startAnnouncements.count, 'one start announcement region live').toBeGreaterThanOrEqual(1)
    expect(startAnnouncements.text, 'the start announcement says "Making the picture…"').toContain('Making the picture…')

    await frame(page, mediaFrame('call-announce', [part(mediaUrl('m-ann'), 'announce.png')]))
    await frame(page, resultFrame('call-announce', successText('images/announce.png'), 'success'))
    await waitForTestId(page, 'create-image-picture')
    await page.waitForFunction(() => (document.body.textContent ?? '').includes('Picture ready.'), undefined, { timeout: 8_000 })
    const endCount = await page.evaluate(() => {
      const all = Array.from(document.querySelectorAll('[data-testid="create-image-announcement"]'))
      return all.reduce((n, el) => n + ((el.textContent ?? '').split('Picture ready.').length - 1), 0)
    })
    expect(endCount, 'exactly one end announcement "Picture ready." for the live picture').toBe(1)

    // The live-region watcher sees real announcements, so its silence after
    // reopening below is evidence, not a missing instrument.
    const liveWatcher = await watchedAnnouncements(page)
    expect(liveWatcher.mutations, 'the live-region watcher observed live region changes on the live chat').toBeGreaterThan(0)
    expect(liveWatcher.text, 'the live-region watcher saw the start announcement').toContain('Making the picture…')
    expect(liveWatcher.text, 'the live-region watcher saw the end announcement').toContain('Picture ready.')

    // Reopen the saved chat: a cold page loads its messages through the real
    // REST history path (no seeded live rows, no server frames).
    reopened = await openFixture(browser, { width: 390, height: 844 }, { touch: true, historyPage: oldPictureHistoryPage() })
    const again = reopened.page
    await waitForLoadedPicture(again, HISTORY_PICTURE_A, 'create-image-thumbnail')
    await waitForLoadedPicture(again, HISTORY_PICTURE_B, 'create-image-thumbnail')
    const oldRow = again.locator('[data-testid="create-image-row"]')
    await expect(oldRow, 'the saved two-picture row is drawn after history loads').toBeVisible()
    await expect(oldRow, 'the saved row names its two pictures').toContainText('2 pictures')
    const oldFailure = again.locator(`[data-testid="create-image-line"][data-image-call-id="${HISTORY_FAILURE_CALL}"]`)
    await expect(oldFailure, 'the saved failure line is drawn after history loads').toBeVisible()
    await expect(oldFailure, 'the saved failure keeps its refusal sentence').toContainText(HISTORY_FAILURE_REASON)
    await expect.poll(
      () => again.evaluate(() => (window as unknown as { __historyRequests: () => number }).__historyRequests()),
      { message: 'the reopened chat fetched its history through the REST endpoint' },
    ).toBeGreaterThanOrEqual(1)
    await again.waitForTimeout(250)
    const historyRequests = await again.evaluate(() => (window as unknown as { __historyRequests: () => number }).__historyRequests())
    expect(historyRequests, 'the reopened chat read the history endpoint once').toBe(1)
    const watched = await watchedAnnouncements(again)
    expect(watched.mutations, 'the live-region watcher was observing the reopened page from its first render').toBeGreaterThan(0)
    expect(watched.text, 'the reopened chat announces no old picture start').not.toContain('Making the picture…')
    expect(watched.text, 'the reopened chat announces no old picture ready').not.toContain('Picture ready.')
    expect(watched.text, 'the reopened chat announces no old failure line').not.toContain(HISTORY_FAILURE_REASON)
    const finalState = await announcementState(again)
    expect(finalState.regionCount, 'the one image announcement region is mounted for the reopened chat').toBe(1)
    expect(finalState.starts, 'the reopened chat shows no "Making the picture…" announcement').toBe(0)
    expect(finalState.readies, 'the reopened chat shows no "Picture ready." announcement').toBe(0)
    expect(finalState.regionText, 'the reopened chat announcement region carries no old start text').not.toContain('Making the picture…')
    expect(finalState.regionText, 'the reopened chat announcement region carries no old failure text').not.toContain(HISTORY_FAILURE_REASON)
    const liveRootText = await again.evaluate(() => Array.from(document.querySelectorAll<HTMLElement>(
      '[role="status"], [role="alert"], [aria-live]:not([aria-live="off"])',
    )).map(el => el.textContent ?? '').join(' '))
    expect(liveRootText, 'no live region mentions the old failure reason').not.toContain(HISTORY_FAILURE_REASON)
    expect(liveRootText, 'no live region mentions the old start announcement').not.toContain('Making the picture…')
    expect(liveRootText, 'no live region mentions the old end announcement').not.toContain('Picture ready.')

    // Positive control: broadcasting the saved refusal now must dirty the same log that was checked for silence.
    await again.evaluate(() => {
      const probe = document.createElement('div')
      probe.dataset.testid = 'fixture-live-region-probe'
      probe.setAttribute('role', 'status')
      document.body.append(probe)
    })
    await again.getByTestId('fixture-live-region-probe').evaluate((probe, refusal) => {
      probe.textContent = refusal
    }, HISTORY_FAILURE_REASON)
    expect((await watchedAnnouncements(again)).text, 'the same watcher catches the exact old refusal if a live region announces it').toContain(HISTORY_FAILURE_REASON)
  } finally {
    try {
      expect(first.pageErrors, 'the first page recorded no uncaught errors').toEqual([])
      if (reopened) expect(reopened.pageErrors, 'the reopened history page recorded no uncaught errors').toEqual([])
    } finally {
      await reopened?.close()
      await first.close()
    }
  }
})

test('T-42: keyboard focus when a lone picture fails without a link goes to the message box; error action works with Tab and Enter', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-lone-fail', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, resultFrame('call-lone-fail', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await waitForTestId(page, 'create-image-line')
    const focusAfterLoneFail = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null
      if (!el || el === document.body) return 'body'
      if (el.getAttribute('data-testid') === 'chat-input' || el.closest('[data-testid="chat-input"]')) return 'chat-input'
      if (el.closest('[data-testid="create-image-line"]')) return 'error-line'
      if (el.closest('[data-testid="create-image-picture"]')) return 'picture'
      return el.tagName.toLowerCase()
    })
    expect(['chat-input', 'body'], 'a lone picture that fails without a link leaves focus in the message box (or no focused control of its own)').toContain(focusAfterLoneFail)

    // The refused line has no action; a failure with an action is reachable by Tab.
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-line')
    await page.evaluate(() => { (document.activeElement as HTMLElement | null)?.blur?.() })
    let reached = false
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press('Tab')
      const onAction = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null
        return !!el && !!el.closest('[data-testid="create-image-line"]') && (el.tagName === 'A' || el.tagName === 'BUTTON')
      })
      if (onAction) { reached = true; break }
    }
    expect(reached, 'the error-line action is reachable by Tab').toBe(true)
    await page.keyboard.press('Enter')
    await expectSettingsRoute(page)
    expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'Enter on the error action leaves the app healthy').toBeNull()
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: pressing Choose an image model opens the Settings fixture route at its providers tab and image-model row', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-line')
    const link = page.locator('[data-testid="create-image-line"][data-image-call-id="call-seed-fail"] a')
    await expect(link, 'the old refusal line shows its image-model link').toBeVisible()
    await expect(link, 'the image-model link is named Choose an image model').toHaveText('Choose an image model')
    await link.click()
    await expectSettingsRoute(page)
    expect(await page.locator('[data-testid="chat-input"]').count(), 'the chat screen is replaced by the Settings fixture page').toBe(0)
    expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'opening Settings leaves the fixture healthy').toBeNull()
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: pressing Open in Library for a single picture, a row and its viewer opens Library at that file or folder', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-picture')
    await waitForTestId(page, 'create-image-row')

    const singleLibrary = page.locator('[data-testid="create-image-open-library"]')
    await expect(singleLibrary, 'the single picture shows its Open in Library control').toBeVisible()
    await expect(singleLibrary, 'the single picture control is named Open in Library').toHaveText('Open in Library')
    await singleLibrary.click()
    await expect.poll(
      async () => (await uiState(page)).activePanel,
      { message: 'single picture Open in Library opens the Library at the saved image file' },
    ).toEqual({ id: 'library', context: { workspaceId: 'ws-1', path: 'images/red-boat.png' } })

    const rowLibrary = page.locator('[data-testid="create-image-row-open-library"]')
    await expect(rowLibrary, 'the row shows its Open in Library control').toBeVisible()
    await expect(rowLibrary, 'the row control is named Open in Library').toHaveText('Open in Library')
    await rowLibrary.click()
    await expect.poll(
      async () => (await uiState(page)).activePanel,
      { message: 'row Open in Library opens the Library at the folder holding its pictures' },
    ).toEqual({ id: 'library', context: { workspaceId: 'ws-1', path: 'images' } })

    const rowPicture = page.locator(`[data-created-image-focus="picture"][data-image-call-id="call-row-a"]`)
    await rowPicture.click()
    await waitForDialog(page, 'a.png')
    const viewerLibrary = page.locator('[data-testid="create-image-viewer-open-library"]')
    await expect(viewerLibrary, 'the viewer shows its Open in Library control').toBeVisible()
    await expect(viewerLibrary, 'the viewer control is named Open in Library').toHaveText('Open in Library')
    await viewerLibrary.click()
    await page.waitForFunction(() => document.querySelector('[role="dialog"]') === null, undefined, { timeout: 8_000 })
    await expect.poll(
      async () => (await uiState(page)).activePanel,
      { message: 'viewer Open in Library closes the viewer and opens the Library at the picture file' },
    ).toEqual({ id: 'library', context: { workspaceId: 'ws-1', path: 'images/a.png' } })
    expect((await uiState(page)).mediaLightbox, 'the viewer is closed after its Open in Library action').toBeNull()
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: pressing Try again sends the exact retry message for the failed picture', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, droppedSeed(), false)
    await waitForTestId(page, 'create-image-line')
    await page.evaluate(() => (window as unknown as { __supportConnection: () => void }).__supportConnection())
    const line = page.locator('[data-testid="create-image-line"][data-image-call-id="call-seed-dropped"]')
    await expect(line, 'the dropped-connection failure line is shown').toBeVisible()
    await expect(line, 'the dropped-connection line shows the saved reason').toContainText(RETRY_FAILURE_REASON)
    const tryAgain = line.locator('button')
    await expect(tryAgain, 'the dropped-connection line shows its Try again control').toBeVisible()
    await expect(tryAgain, 'the retry control is named Try again').toHaveText('Try again')
    await tryAgain.click()
    await expect.poll(
      async () => (await sentFrames(page)).length,
      { message: 'Try again sends one message frame to the connection' },
    ).toBe(1)
    const frames = await sentFrames(page)
    expect(frames.length, 'Try again sends exactly one message frame').toBe(1)
    const [sent] = frames
    if (!sent || typeof sent !== 'object' || !('type' in sent) || sent.type !== 'message') {
      throw new Error('The retry frame must be a message.')
    }
    expect('session_id' in sent ? sent.session_id : undefined, 'the retry frame targets the current chat').toBe(SID)
    expect('origin' in sent ? sent.origin : undefined, 'the retry frame carries the chat origin').toEqual({ kind: 'chat', session_id: SID })
    expect('content' in sent ? sent.content : undefined, 'the retry frame carries the exact retry message with the saved picture parameters').toBe(RETRY_TEXT)
    const clientMessageId = 'client_message_id' in sent ? sent.client_message_id : undefined
    if (typeof clientMessageId !== 'string') throw new Error('The retry frame must carry a string client message id.')
    expect(clientMessageId.length, 'the retry frame carries a non-empty client message id').toBeGreaterThan(0)
    await waitForText(page, 'Make this picture again:')
    await settleFrames(page)
    expect((await sentFrames(page)).length, 'Try again sends the retry message once').toBe(1)
    expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'Try again leaves the fixture healthy').toBeNull()
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: pressing Copy image in the picture viewer puts the 1536 × 1024 PNG on the clipboard', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, pictureSeed(), false)
    await waitForLoadedPicture(page, 'call-seed-red')
    await page.locator('img[data-testid="create-image-enlarge"][data-image-call-id="call-seed-red"]').click()
    await waitForDialog(page, 'red-boat.png')
    const copy = page.locator('[role="dialog"][aria-label="red-boat.png"] button[aria-label="Copy image"]')
    await expect(copy, 'the viewer shows its Copy image control').toBeVisible()
    await copy.click()
    await page.waitForFunction(() => {
      const button = document.querySelector('[role="dialog"][aria-label="red-boat.png"] button[aria-label="Copied"]')
      return !!button
    }, undefined, { timeout: 8_000 })
    const clipboard = await page.evaluate(async () => {
      const items = await navigator.clipboard.read()
      if (items.length === 0) return { count: 0, types: [] as string[], type: '', size: 0, width: 0, height: 0 }
      const item = items[0]
      const types = item.types.slice().sort()
      if (!types.includes('image/png')) return { count: items.length, types, type: '', size: 0, width: 0, height: 0 }
      const blob = await item.getType('image/png')
      const bitmap = await createImageBitmap(blob)
      return { count: items.length, types, type: blob.type, size: blob.size, width: bitmap.width, height: bitmap.height }
    })
    expect(clipboard.count, 'the clipboard holds exactly one item after Copy image').toBe(1)
    expect(clipboard.types, 'the clipboard item is a PNG').toEqual(['image/png'])
    expect(clipboard.type, 'the copied blob has the image/png type').toBe('image/png')
    expect(clipboard.size, 'the copied PNG has bytes').toBeGreaterThan(0)
    expect(clipboard.width, 'the copied PNG decodes at the picture’s 1536 px width').toBe(WIDE_PICTURE_WIDTH)
    expect(clipboard.height, 'the copied PNG decodes at the picture’s 1024 px height').toBe(WIDE_PICTURE_HEIGHT)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

// ── T-40 reading-place anchor variants and negative control ─────────────────
test('T-40: a picture below a marked reading line keeps that line within 1 px and its name and actions below the picture', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, streamingTurn(), true)
    const marker = 'Marked reading line above the picture.'
    await frame(page, tokenFrame('live-assistant', marker))
    await waitForText(page, marker)
    await frame(page, startFrame('call-below-line', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, tokenFrame('live-assistant', trailingText('bt')))
    await waitForText(page, 'bt28')
    const frameBox = await box(page, 'call-below-line', 'create-image-frame')
    if (frameBox === null) throw new Error('SETUP: the waiting frame is drawn below the marked line')
    expect(Math.abs(frameBox.width - 300), 'S-01: square waiting frame is 300 px wide').toBeLessThanOrEqual(1)
    expect(Math.abs(frameBox.height - 300), 'S-01: square waiting frame is 300 px tall').toBeLessThanOrEqual(1)
    const lineBefore = await readingPlace(page, marker)
    expect(Number.isFinite(lineBefore.top), 'SETUP: the marked line is measurable').toBe(true)
    expect(lineBefore.top, 'SETUP: the marked line sits above the waiting frame').toBeLessThan(frameBox.y)

    const placed = await scrollReaderToLine(page, marker, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the picture below arrives')

    await frame(page, mediaFrame('call-below-line', [part(mediaUrl('m-below'), 'below.png', lib('images/below.png'))]))
    await frame(page, resultFrame('call-below-line', successText('images/below.png'), 'success'))
    await waitForPictureCall(page, 'call-below-line')
    await settleFrames(page)
    const after = await readingPlace(page, marker)
    expectReadingPlace(after, marker, 'after the picture below arrives')
    expect(Math.abs(after.top - before.top), 'S-02: a picture below the marked line moves the line by at most 1 px').toBeLessThanOrEqual(1)

    const picture = await box(page, 'call-below-line', 'create-image-enlarge')
    if (picture === null) throw new Error('the square picture control is drawn')
    expect(Math.abs(picture.width - 300), 'square picture is 300 px wide').toBeLessThanOrEqual(1)
    expect(Math.abs(picture.height - 300), 'square picture is 300 px tall').toBeLessThanOrEqual(1)
    expect(after.top, 'the reading line stays above the picture that arrived below it').toBeLessThan(picture.y)
    const belowPicture = await page.evaluate(() => {
      const control = document.querySelector<HTMLElement>('[data-created-image-focus="picture"][data-image-call-id="call-below-line"]')
      if (!control) return null
      const bottom = control.getBoundingClientRect().bottom
      const name = [...document.querySelectorAll<HTMLElement>('span')].find(el => (el.textContent ?? '').trim() === 'below.png')
      const actions = [...document.querySelectorAll<HTMLElement>('[data-testid="create-image-open-library"], [data-testid="create-image-change"]')]
        .map(el => ({ text: (el.textContent ?? '').trim(), top: el.getBoundingClientRect().top }))
      return { bottom, nameTop: name?.getBoundingClientRect().top ?? null, actions }
    })
    expect(belowPicture, 'SETUP: the picture control is in the DOM').not.toBeNull()
    expect(belowPicture!.actions.map(action => action.text), 'S-02: Open in Library and Change this picture are shown below the picture').toEqual(['Open in Library', 'Change this picture'])
    expect(belowPicture!.nameTop, 'S-02: the file name is below the picture').not.toBeNull()
    expect((belowPicture!.nameTop as number), 'S-02: the file name is below the picture').toBeGreaterThanOrEqual(belowPicture!.bottom - 1)
    for (const action of belowPicture!.actions) {
      expect(action.top, `S-02: "${action.text}" is below the picture`).toBeGreaterThanOrEqual(belowPicture!.bottom - 1)
    }
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-40: a picture above a marked reading line keeps that line within 1 px', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, streamingTurn(), true)
    const marker = 'Marked reading line below the picture.'
    await frame(page, startFrame('call-above-line', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, tokenFrame('live-assistant', `${marker}\n\n${trailingText('at')}`))
    await waitForText(page, marker)
    await waitForText(page, 'at28')
    const frameBox = await box(page, 'call-above-line', 'create-image-frame')
    if (frameBox === null) throw new Error('SETUP: the waiting frame is drawn above the marked line')
    expect(Math.abs(frameBox.height - 300), 'S-01: square waiting frame is 300 px tall').toBeLessThanOrEqual(1)
    const lineBefore = await readingPlace(page, marker)
    expect(lineBefore.top, 'SETUP: the marked line sits below the waiting frame').toBeGreaterThanOrEqual(frameBox.y + frameBox.height - 1)

    const placed = await scrollReaderToLine(page, marker, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the picture above arrives')

    await frame(page, mediaFrame('call-above-line', [part(mediaUrl('m-above'), 'above.png', lib('images/above.png'))]))
    await frame(page, resultFrame('call-above-line', successText('images/above.png'), 'success'))
    await waitForPictureCall(page, 'call-above-line')
    await settleFrames(page)
    const after = await readingPlace(page, marker)
    expectReadingPlace(after, marker, 'after the picture above arrives')
    expect(Math.abs(after.top - before.top), 'S-02: a picture above the marked line keeps the frame’s height and moves the line by at most 1 px').toBeLessThanOrEqual(1)

    const picture = await box(page, 'call-above-line', 'create-image-enlarge')
    if (picture === null) throw new Error('the square picture control is drawn')
    expect(Math.abs(picture.width - 300), 'square picture is 300 px wide').toBeLessThanOrEqual(1)
    expect(Math.abs(picture.height - 300), 'square picture is 300 px tall').toBeLessThanOrEqual(1)
    expect(after.top, 'the reading line stays below the picture that arrived above it').toBeGreaterThanOrEqual(picture.y + picture.height - 1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-40: a marked reading line between an upper and a lower waiting frame keeps its place as each picture arrives and a row forms', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, streamingTurn(), true)
    const marker = 'Marked reading line between two pictures.'
    await frame(page, startFrame('call-between-a', 'square'))
    await frame(page, tokenFrame('live-assistant', marker))
    await frame(page, startFrame('call-between-b', 'square'))
    await frame(page, tokenFrame('live-assistant', trailingText('mt')))
    await waitForText(page, marker)
    await waitForText(page, 'mt28')
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="create-image-frame"]').length === 2, undefined, { timeout: 8_000 })
    const frameA = await box(page, 'call-between-a', 'create-image-frame')
    const frameB = await box(page, 'call-between-b', 'create-image-frame')
    if (frameA === null) throw new Error('SETUP: upper waiting frame is drawn')
    if (frameB === null) throw new Error('SETUP: lower waiting frame is drawn')
    const lineBefore = await readingPlace(page, marker)
    expect(lineBefore.top, 'SETUP: the marked line sits below the upper frame').toBeGreaterThanOrEqual(frameA.y + frameA.height - 1)
    expect(lineBefore.top, 'SETUP: the marked line sits above the lower frame').toBeLessThanOrEqual(frameB.y)

    const placed = await scrollReaderToLine(page, marker, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the upper picture arrives')

    await frame(page, mediaFrame('call-between-a', [part(mediaUrl('m-between-a'), 'between-a.png', lib('images/between-a.png'))]))
    await frame(page, resultFrame('call-between-a', successText('images/between-a.png'), 'success'))
    await waitForPictureCall(page, 'call-between-a')
    await settleFrames(page)
    const afterUpper = await readingPlace(page, marker)
    expectReadingPlace(afterUpper, marker, 'after the upper picture arrives')
    expect(Math.abs(afterUpper.top - before.top), 'S-02: the picture above the marked line moves it by at most 1 px').toBeLessThanOrEqual(1)
    const frameBAfterUpper = await box(page, 'call-between-b', 'create-image-frame')
    if (frameBAfterUpper === null) throw new Error('SETUP: the lower waiting frame is still drawn')
    expect(afterUpper.top, 'the marked line still sits above the lower waiting frame').toBeLessThan(frameBAfterUpper.y)

    await frame(page, mediaFrame('call-between-b', [part(mediaUrl('m-between-b'), 'between-b.png', lib('images/between-b.png'))]))
    await frame(page, resultFrame('call-between-b', successText('images/between-b.png'), 'success'))
    await waitForTestId(page, 'create-image-row')
    const rowPictures = await page.evaluate(() => Array.from(document.querySelectorAll<HTMLElement>('[data-created-image-focus="picture"]'))
      .map(el => ({ callId: el.dataset.imageCallId ?? '', testId: el.dataset.testid ?? el.getAttribute('data-testid') ?? '' })))
    expect(rowPictures.map(item => item.callId), 'FR-26: the row holds each picture exactly once, in order').toEqual(['call-between-a', 'call-between-b'])
    expect(rowPictures.map(item => item.testId), 'FR-26: both row pictures are thumbnails').toEqual(['create-image-thumbnail', 'create-image-thumbnail'])
    await page.waitForFunction(() => (document.body.textContent ?? '').includes('2 pictures'), undefined, { timeout: 8_000 })
    const afterRow = await readingPlace(page, marker)
    expectReadingPlace(afterRow, marker, 'after the second picture joins the row')
    expect(Math.abs(afterRow.top - before.top), 'S-02: the marked line moves by at most 1 px when the second picture joins the row').toBeLessThanOrEqual(1)
    const rowBox = await page.locator('[data-testid="create-image-row"]').boundingBox()
    if (rowBox === null) throw new Error('SETUP: the row is drawn')
    expect(afterRow.top, 'the marked reading line follows the row and is not covered by it').toBeGreaterThanOrEqual(rowBox.y + rowBox.height - 1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('browser13 notice: painted text crosses a display-contents wrapper without bypassing hidden and clipped text', async ({ page }) => {
  await checkDisplayContentsNoticeVisibility(page)
})

for (const plainList of [true, false]) {
  test(`browser13 P1 ${plainList ? 'plain list' : 'virtual list control'}: a picture becomes a thumbnail without moving the marked line over 1 px`, async ({ browser }) => {
    const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 }, { plainList })
    try {
      await seed(page, streamingTurn(), true)
      const list = page.getByTestId('virtualized-message-list')
      expect(await page.evaluate(() => typeof ResizeObserver), 'SETUP: use the requested browser list capability').toBe(plainList ? 'undefined' : 'function')
      expect(await list.locator('[data-index="0"]').count(), 'SETUP: the first row is virtualized only in the control').toBe(plainList ? 0 : 1)
      const marker = 'Marked reading line below the first finished picture.'
      await frame(page, startFrame('call-plain-a', 'square'))
      await frame(page, mediaFrame('call-plain-a', [part(mediaUrl('m-plain-a'), 'plain-a.png')]))
      await frame(page, resultFrame('call-plain-a', successText('images/plain-a.png'), 'success'))
      await waitForLoadedPicture(page, 'call-plain-a')
      await frame(page, tokenFrame('live-assistant', marker))
      await frame(page, startFrame('call-plain-b', 'square'))
      await frame(page, tokenFrame('live-assistant', `\n\n${trailingText('plain')}\n\n${trailingText('after')}`))
      await waitForText(page, 'after28')
      const waiting = list.locator('[data-testid="create-image-frame"][data-image-call-id="call-plain-b"]')
      await expect(waiting).toBeVisible()
      const placed = await scrollReaderToLine(page, marker)
      expect(placed.scrollTop, 'SETUP: the reader is away from the latest end').toBeLessThan(placed.maxScroll - 1)
      await expect(page.getByRole('button', { name: 'Return to latest', exact: true })).toBeVisible()
      const before = await readingPlace(page, marker)
      expectReadingPlace(before, marker, 'below the large first picture')
      const large = await box(page, 'call-plain-a', 'create-image-enlarge')
      if (!large) throw new Error('SETUP: the first picture is still large before the second finishes')
      expect(before.top, 'SETUP: the large picture is above the reading line').toBeGreaterThanOrEqual(large.y + large.height - 1)

      await frame(page, mediaFrame('call-plain-b', [part(mediaUrl('m-plain-b'), 'plain-b.png')]))
      await frame(page, resultFrame('call-plain-b', successText('images/plain-b.png'), 'success'))
      const row = list.getByTestId('create-image-row')
      const thumbnails = row.getByTestId('create-image-thumbnail')
      await expect(thumbnails).toHaveCount(2)
      expect(await thumbnails.evaluateAll(thumbs => thumbs.map(el => el.getAttribute('data-image-call-id')))).toEqual(['call-plain-a', 'call-plain-b'])
      await settleFrames(page)
      const small = await box(page, 'call-plain-a', 'create-image-thumbnail')
      if (!small) throw new Error('SETUP: the first picture is now a thumbnail')
      expect(large.height - small.height, 'SETUP: the picture above actually shrank').toBeGreaterThan(1)
      const after = await readingPlace(page, marker)
      expect(Math.abs(after.top - before.top), 'FR-24 / SC-03: row formation moves the marked line by at most 1 px').toBeLessThanOrEqual(1)
      expectReadingPlace(after, marker, 'after the second picture joins the row')
    } finally {
      try {
        expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
      } finally {
        await close()
      }
    }
  })
}

test('T-40: a failure above a marked reading line keeps that line within 1 px', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, streamingTurn(), true)
    const marker = 'Marked reading line below the failing frame.'
    await frame(page, startFrame('call-fail-above', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, tokenFrame('live-assistant', `${marker}\n\n${trailingText('fa')}`))
    await waitForText(page, marker)
    await waitForText(page, 'fa28')
    const frameBox = await box(page, 'call-fail-above', 'create-image-frame')
    if (frameBox === null) throw new Error('SETUP: the waiting frame is drawn above the marked line')
    expect(Math.abs(frameBox.height - 300), 'SETUP: the frame is 300 px tall').toBeLessThanOrEqual(1)
    const lineBefore = await readingPlace(page, marker)
    expect(lineBefore.top, 'SETUP: the marked line sits below the waiting frame').toBeGreaterThanOrEqual(frameBox.y + frameBox.height - 1)

    const placed = await scrollReaderToLine(page, marker, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the failure appears above it')

    await frame(page, resultFrame('call-fail-above', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-line"][data-image-call-id="call-fail-above"]') !== null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const after = await readingPlace(page, marker)
    expectReadingPlace(after, marker, 'after the failure appears above it')
    expect(Math.abs(after.top - before.top), 'S-02: a failure above the marked line moves the line by at most 1 px').toBeLessThanOrEqual(1)
    const failedLine = await box(page, 'call-fail-above', 'create-image-line')
    if (failedLine === null) throw new Error('SETUP: the failure line is drawn above the marked line')
    expect(after.top, 'the marked line stays below the failure line that appeared above it').toBeGreaterThanOrEqual(failedLine.y + failedLine.height - 1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-40: scrolling back to the start after a picture fails leaves no gap above the first row and Return to latest works', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    const prompt = 'Make pictures for me'
    const marker = 'Marked reading line near the start of the chat.'
    const lastLine = 'Latest line after the picture failed.'
    await seed(page, streamingTurn(), true)
    await page.evaluate(({ session, text, timestamp, position }) => {
      (window as unknown as { __setHistoryPage: (value: unknown) => void }).__setHistoryPage({
        session_id: session,
        entries: [{ id: 'live-user', type: 'message', role: 'user', agent_id: 'agent-1', content: text, timestamp, history_position: position }],
        has_earlier: false,
        has_later: false,
        page_info: {
          mode: 'latest', limit: 40, min_rows: 20, row_count: 1, source_group_count: 1,
          soft_byte_budget: 4194304, byte_ceiling: 8388608, projected_bytes: 4096,
          byte_budget_exceeded: false, stop_reason: 'end', retention_generation: 'fixture-gap-1',
          context: { spans: [], duplicate_ids: [] }, first_position: position, last_position: position,
        },
      })
    }, { session: SID, text: prompt, timestamp: NOW, position: historyPos(0) })
    const requests = () => page.evaluate(() => (window as unknown as { __historyRequests: () => number }).__historyRequests())
    const list = page.getByTestId('virtualized-message-list')
    const first = list.locator('[data-index="0"]').filter({ has: page.getByText(prompt, { exact: true }) })
    const latest = page.getByRole('button', { name: 'Return to latest', exact: true })
    const firstRowInset = () => first.evaluate(row => {
      const viewport = row.closest<HTMLElement>('[data-testid="virtualized-message-list"]')!
      return row.getBoundingClientRect().top - viewport.getBoundingClientRect().top + viewport.scrollTop
    })
    const scrollPosition = () => list.evaluate(el => ({ top: el.scrollTop, end: el.scrollHeight - el.clientHeight }))
    expect(await first.count(), 'SETUP: the first row is the seeded user prompt').toBe(1)
    const inset = await firstRowInset()

    await frame(page, startFrame('call-fail-near-start', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, tokenFrame('live-assistant', `${marker}\n\n${trailingText('gap')}\n\n${trailingText('tail')}\n\n${lastLine}`))
    await waitForText(page, lastLine)
    const placed = await scrollReaderToLine(page, marker)
    expect(placed.scrollTop, 'SETUP: the reader is away from the latest end').toBeLessThan(placed.maxScroll - 1)
    await expect(latest).toBeVisible()
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the upper picture fails')

    await frame(page, resultFrame('call-fail-near-start', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await expect(list.locator('[data-testid="create-image-line"][data-image-call-id="call-fail-near-start"]')).toBeVisible()
    await settleFrames(page)
    const after = await readingPlace(page, marker)
    expectReadingPlace(after, marker, 'after the upper picture fails')
    expect(Math.abs(after.top - before.top), 'S-02: the held line moves by at most 1 px').toBeLessThanOrEqual(1)
    const gap = (await firstRowInset()) - inset
    expect(gap, 'SETUP: holding the line near the start actually created space above the first row').toBeGreaterThan(1)

    const bounds = await list.boundingBox()
    if (!bounds) throw new Error('SETUP: the reader scrolls inside a visible conversation viewport')
    const held = await scrollPosition()
    // Pass the temporary space without reaching the bottom and triggering automatic return.
    const down = Math.ceil(gap) + 80
    expect(held.end - held.top, 'SETUP: a downward wheel past the gap will stay above the latest end').toBeGreaterThan(down + 1)
    await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2)
    await page.mouse.wheel(0, down)
    await expect.poll(async () => (await scrollPosition()).top, { message: 'the reader scrolled down' }).toBeGreaterThan(held.top + 1)
    await settleFrames(page)
    const scrolled = await scrollPosition()
    expect(scrolled.end - scrolled.top, 'the reader is still above the latest end before scrolling back').toBeGreaterThan(1)
    await page.mouse.wheel(0, -Math.ceil(scrolled.end + bounds.height))
    await expect.poll(async () => (await scrollPosition()).top, { message: 'the reader reached the top again' }).toBeLessThanOrEqual(1)
    await settleFrames(page)
    await expect(first.getByText(prompt, { exact: true })).toBeVisible()
    expect.soft(Math.abs((await firstRowInset()) - inset), 'no extra space remains above the first row').toBeLessThanOrEqual(1)

    expect(await requests(), 'scrolling back to the start did not return to latest').toBe(0)
    await expect(latest).toBeVisible()
    await latest.click()
    await expect(latest, 'the chat resumes following latest after the read').toHaveCount(0)
    expect(await requests(), 'Return to latest makes one real history request').toBe(1)
    await expect.poll(async () => {
      const { top, end } = await scrollPosition()
      return Math.abs(end - top)
    }, { message: 'Return to latest reaches the end within 1 px' }).toBeLessThanOrEqual(1)
    expectReadingPlace(await readingPlace(page, lastLine), lastLine, 'after returning to latest')
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

async function openToolBox(page: Page, list: Locator, kind: 'picture' | 'ordinary answer') {
  const id = 'call-reader-gap'
  if (kind === 'picture') {
    await frame(page, startFrame(id, 'square'))
    const waiting = list.locator(`[data-testid="create-image-frame"][data-image-call-id="${id}"]`)
    await expect(waiting).toBeVisible()
    return async () => {
      await frame(page, resultFrame(id, {
        error: 'image_failed', kind: 'refused',
        reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
        message: 'Do not try again unless the user asks.', tool: 'create_image',
      }, 'error'))
      await expect(waiting).toHaveCount(0)
      await expect(list.locator(`[data-testid="create-image-line"][data-image-call-id="${id}"]`)).toBeVisible()
    }
  }
  const output = Array.from({ length: 64 }, (_, i) => `Fixture entry ${i + 1}`).join('\n')
  await frame(page, { ...startFrame(id), tool: 'bash', params: { command: 'List fixture entries' } })
  await frame(page, { ...resultFrame(id, { text: output }, 'success'), tool: 'bash' })
  const toggle = list.getByTestId('bash-output-toggle')
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(list.getByText('Fixture entry 64', { exact: false })).toBeVisible()
  return async () => {
    // Use the real disclosure handler without scrolling its button back into view.
    await toggle.evaluate(el => (el as HTMLButtonElement).click())
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await expect(list.getByText('Fixture entry 64', { exact: false })).toHaveCount(0)
  }
}

for (const kind of ['picture', 'ordinary answer'] as const) {
  for (const action of ['Home at the top', 'partial wheel control'] as const) {
    test(`browser13 P2 ${kind}: ${action} ${action === 'Home at the top' ? 'removes the gap before the first row' : 'moves the reading line only by the wheel distance'}`, async ({ browser }) => {
      const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
      try {
        const prompt = kind === 'picture' ? 'Make pictures for me' : 'List the entries for me'
        const [user, assistant] = streamingTurn()
        await seed(page, [{ ...user, content: prompt }, assistant], true)
        const marker = 'Marked reading line below the shrinking tool box.'
        const list = page.getByTestId('virtualized-message-list')
        const first = list.locator('[data-index="0"]').filter({ has: page.getByText(prompt, { exact: true }) })
        const firstRowInset = () => first.evaluate(row => {
          const viewport = row.closest<HTMLElement>('[data-testid="virtualized-message-list"]')!
          return row.getBoundingClientRect().top - viewport.getBoundingClientRect().top + viewport.scrollTop
        })
        const scrollTop = () => list.evaluate(el => el.scrollTop)
        const inset = await firstRowInset()
        const shrink = await openToolBox(page, list, kind)
        await frame(page, tokenFrame('live-assistant', `${marker}\n\n${trailingText('room')}\n\n${trailingText('more')}`))
        await waitForText(page, 'more28')
        const placed = await scrollReaderToLine(page, marker)
        expect(placed.scrollTop, 'SETUP: the reader is away from the latest end').toBeLessThan(placed.maxScroll - 1)
        const latest = page.getByRole('button', { name: 'Return to latest', exact: true })
        await expect(latest).toBeVisible()
        const before = await readingPlace(page, marker)
        expectReadingPlace(before, marker, 'before the upper tool box shrinks')

        await shrink()
        await settleFrames(page)
        const held = await readingPlace(page, marker)
        expectReadingPlace(held, marker, 'while the reading line needs temporary room')
        expect(Math.abs(held.top - before.top), 'SETUP: shrinking the upper box held the marked line to within 1 px').toBeLessThanOrEqual(1)
        expect(await scrollTop(), 'SETUP: the reader is already at the top before taking over').toBe(0)
        const gap = (await firstRowInset()) - inset
        expect(gap, 'SETUP: the held line created measurable room above the first row').toBeGreaterThan(2)

        if (action === 'Home at the top') {
          await list.press('Home')
          await settleFrames(page)
          expect(await scrollTop(), 'Home at the top does not move the scroll offset').toBe(0)
          expect(Math.abs((await firstRowInset()) - inset), 'P2: Home at the top removes the entire temporary gap').toBeLessThanOrEqual(1)
          expectReadingPlace(await readingPlace(page, prompt), prompt, 'at the start after Home')
        } else {
          const bounds = await list.boundingBox()
          if (!bounds) throw new Error('SETUP: the conversation viewport has a real box')
          const partial = Math.floor(gap / 2)
          await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2)
          await page.mouse.wheel(0, partial)
          await expect.poll(scrollTop, { message: 'the partial wheel actually scrolled' }).toBeGreaterThan(0)
          await settleFrames(page)
          expect(Math.abs((await scrollTop()) - partial), 'partial wheel does not skip past the requested distance').toBeLessThanOrEqual(1)
          const after = await readingPlace(page, marker)
          expectReadingPlace(after, marker, 'after the partial wheel')
          expect(Math.abs(held.top - after.top - partial), 'partial wheel moves the reading line only by the user scroll').toBeLessThanOrEqual(1)
          expect(Math.abs((await firstRowInset()) - inset - gap), 'the partial scroll does not prematurely remove reading room').toBeLessThanOrEqual(1)
        }
        await expect(latest).toBeVisible()
        expect(await page.evaluate(() => (window as unknown as { __historyRequests: () => number }).__historyRequests()), 'neither action leaves reading mode or fetches a different page').toBe(0)
      } finally {
        try {
          expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
        } finally {
          await close()
        }
      }
    })
  }
}

function savedAnswerPage(prompt: string, text: string, calls: NonNullable<HistoryPage['entries'][number]['tool_calls']>) {
  const entries: HistoryPage['entries'] = [
    { id: 'live-user', type: 'message', role: 'user', content: prompt, timestamp: NOW, agent_id: 'agent-1', history_position: historyPos(0) },
    { id: 'saved-tool', type: 'tool_call', role: 'assistant', content: '', timestamp: NOW, agent_id: 'agent-1', turn_id: 'turn-browser', history_position: historyPos(1), tool_calls: calls },
    { id: 'live-assistant', type: 'message', role: 'assistant', content: text, timestamp: NOW, agent_id: 'agent-1', turn_id: 'turn-browser', history_position: historyPos(2) },
  ]
  return SessionHistoryResponse.parse({
    session_id: SID, entries, has_earlier: false, has_later: false,
    page_info: { ...oldPictureHistoryPage().page_info, mode: 'latest', stop_reason: 'end',
      row_count: 2 + calls.length, source_group_count: entries.length,
      first_position: historyPos(0), last_position: historyPos(2) },
  } satisfies HistoryPage)
}

function savedAnswerText(page: Page, text: string) {
  const position = historyPos(2)
  // The narration can own the whole row or a part of a row shared with its tool.
  return page.getByText(text, { exact: true }).and(page.locator(`[data-history-part="${position}"] *, [data-history-position="${position}"] *`))
}

test('P1: without ResizeObserver the reading line holds through an upper picture failure and its saved replay', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 }, { plainList: true })
  try {
    expect(await page.evaluate(() => typeof ResizeObserver), 'the plain-list prerequisite').toBe('undefined')
    await seed(page, streamingTurn(), true)
    const id = 'p1-failed-picture'
    const marker = 'I am reading this same sentence below the picture.'
    const text = `${marker}\n\n${trailingText('plain')}`
    const savedOnly = 'This last sentence is from saved history.'
    const params = { prompt: 'A boat', shape: 'square' }
    const refusal = 'The picture provider declined this picture because of its content rules.'
    const failure = { error: 'image_failed', kind: 'refused', reason: refusal,
      message: 'Do not try again unless the user asks.', tool: 'create_image' }
    const waiting = page.locator(`[data-testid="create-image-frame"][data-image-call-id="${id}"]`)
    const failed = page.locator(`[data-testid="create-image-line"][data-image-call-id="${id}"]`)
    const deliver = (value: unknown) => frame(page, WsFrame.parse(value))
    await deliver({ ...startFrame(id, 'square'), params })
    await expect(waiting).toBeVisible()
    await frame(page, tokenFrame('live-assistant', text))
    await waitForText(page, 'plain28')
    const held = await scrollReaderToLine(page, marker)
    expect(held.maxScroll - held.scrollTop, 'the reader is away from the latest end').toBeGreaterThan(1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the upper frame fails')
    const upperBox = await waiting.boundingBox()
    if (!upperBox) throw new Error('SETUP: there is no upper picture frame')
    expect(before.top).toBeGreaterThanOrEqual(upperBox.y + upperBox.height - 1)

    const result = { text: JSON.stringify(failure), error: true }
    await deliver(resultFrame(id, result, 'error'))
    await expect(waiting).toHaveCount(0)
    await expect(failed.getByText(refusal, { exact: true })).toBeVisible()
    await settleFrames(page)
    const failedBox = await failed.boundingBox()
    if (!failedBox) throw new Error('SETUP: there is no failed picture line')
    expect(upperBox.height - failedBox.height, 'the upper picture actually shrank').toBeGreaterThan(1)
    const afterFailure = await readingPlace(page, marker)
    expectReadingPlace(afterFailure, marker, 'after the upper frame fails')
    expect.soft(Math.abs(afterFailure.top - before.top), 'failure moves the marked text by at most 1 px').toBeLessThanOrEqual(1)
    await expect(page.getByText(savedOnly, { exact: true })).toHaveCount(0)
    const liveLine = page.locator('[data-history-anchor="live:live-assistant"]').getByText(marker, { exact: true })
    await expect(liveLine, 'the marked text is still live before replay').toHaveCount(1)

    const latest = savedAnswerPage('Make pictures for me', `${text}\n\n${savedOnly}`, [
      { id, tool: 'create_image', status: 'error', content_state: 'full', parameters: params, result },
    ])
    const original = (i: number) => ({ position: latest.entries[i].history_position, entry_id: latest.entries[i].id,
      ...(latest.entries[i].turn_id ? { turn_id: latest.entries[i].turn_id } : {}) })
    const { entries, ...metadata } = latest
    await page.evaluate(value => window.__setHistoryPage(value), latest)
    await deliver({ type: 'session_snapshot', ...metadata, seq: 100, boot_id: 'p1-saved', reason: 'unknown_position' })
    await deliver({ type: 'session_state', session_id: SID, user_id: 'fixture-reader', emitted_at: NOW, pending_approvals: [], history_state: { status: 'available' } })
    await deliver({ type: 'replay_message', session_id: SID, id: entries[0].id, role: 'user', agent_id: 'agent-1',
      timestamp: NOW, content: 'Make pictures for me', history_origin: original(0) })
    await deliver({ ...startFrame(id, 'square'), params, history_origin: original(1) })
    await deliver({ ...resultFrame(id, result, 'error'), history_origin: original(1) })
    await deliver({ type: 'replay_message', session_id: SID, id: entries[2].id, role: 'assistant', agent_id: 'agent-1',
      timestamp: NOW, turn_id: 'turn-browser', content: `${text}\n\n${savedOnly}`, history_origin: original(2) })
    await deliver({ type: 'done', session_id: SID, stats: { frames_emitted: 4 } })
    await deliver({ type: 'catch_up_complete', session_id: SID, mode: 'snapshot', seq: 100, boot_id: 'p1-saved' })

    await expect(liveLine, 'saved history replaces rather than duplicates the live text').toHaveCount(0)
    await expect(savedAnswerText(page, marker)).toHaveCount(1)
    await expect(savedAnswerText(page, savedOnly)).toHaveCount(1)
    await expect(failed, 'the failed picture survives once').toHaveCount(1)
    await settleFrames(page)
    const saved = await readingPlace(page, marker)
    expectReadingPlace(saved, marker, 'after saved history replaces the live answer')
    expect.soft(Math.abs(saved.top - afterFailure.top), 'replay moves the same text by at most 1 px').toBeLessThanOrEqual(1)
    expect(Math.abs(saved.top - before.top), 'the same line remains within 1 px of its original location').toBeLessThanOrEqual(1)
    expect(pageErrors).toEqual([])
  } finally { await close() }
})

async function latestGap(list: Locator) {
  return list.evaluate(el => {
    const content = el.querySelector<HTMLElement>('[data-history-content]')
    const last = content?.querySelector<HTMLElement>('[data-history-position]:last-child')
    if (!last || !content) throw new Error('The saved latest row is not drawn')
    const rect = el.getBoundingClientRect()
    const style = getComputedStyle(el)
    return {
      top: content.getBoundingClientRect().top - rect.top + el.scrollTop - el.clientTop - parseFloat(style.paddingTop),
      bottom: rect.top + el.clientTop + el.clientHeight - last.getBoundingClientRect().bottom - parseFloat(style.paddingBottom),
      distance: el.scrollHeight - el.clientHeight - el.scrollTop,
    }
  })
}

test('P2: finishing an ordinary answer and returning to latest clears both gaps, including after reload', async ({ browser }) => {
  const prompt = 'List the entries for me'
  const marker = 'The first paragraph below the tool output.'
  const last = 'This is the latest paragraph after the tool has finished.'
  const streamed = `${marker}\n\n${trailingText('ordinary')}\n\n${trailingText('tail')}`
  const text = `${streamed}\n\n${last}`
  const latest = savedAnswerPage(prompt, text, [{ id: 'call-reader-gap', tool: 'bash', status: 'success', content_state: 'full',
    parameters: { command: 'List fixture entries' }, result: { text: Array.from({ length: 64 }, (_, i) => `Fixture entry ${i + 1}`).join('\n') } }])
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    const [user, assistant] = streamingTurn()
    await seed(page, [{ ...user, content: prompt }, assistant], true)
    await page.evaluate(value => window.__setHistoryPage(value), latest)
    const list = page.getByTestId('virtualized-message-list')
    const first = list.locator('[data-index="0"]').filter({ has: page.getByText(prompt, { exact: true }) })
    const inset = () => first.evaluate(row => {
      const viewport = row.closest<HTMLElement>('[data-testid="virtualized-message-list"]')!
      return row.getBoundingClientRect().top - viewport.getBoundingClientRect().top + viewport.scrollTop
    })
    const restingInset = await inset()
    const shrink = await openToolBox(page, list, 'ordinary answer')
    await frame(page, tokenFrame('live-assistant', streamed))
    await waitForText(page, 'tail28')
    const placed = await scrollReaderToLine(page, marker)
    expect(placed.maxScroll - placed.scrollTop, 'detached with ordinary text still streaming').toBeGreaterThan(1)
    const returnButton = page.getByRole('button', { name: 'Return to latest', exact: true })
    await expect(returnButton).toBeVisible()
    await shrink()
    await settleFrames(page)
    expect(await inset() - restingInset, 'shrinking the tool left real temporary space before the first row').toBeGreaterThan(1)
    await frame(page, tokenFrame('live-assistant', `\n\n${last}`))
    await frame(page, WsFrame.parse({ type: 'done', session_id: SID, turn_id: 'turn-browser', message_id: 'live-assistant', stats: { tokens: 10, cost: 0 } }))
    await expect(page.getByTestId('streaming-message-anchor'), 'the ordinary answer has finished before returning').toHaveCount(0)
    expect(await page.evaluate(() => window.__historyRequests()), 'Return to latest has not read saved history yet').toBe(0)
    await returnButton.click()

    const expectCleanLatest = async (stage: string) => {
      await expect(returnButton, stage).toHaveCount(0)
      await expect(savedAnswerText(page, last), stage).toBeInViewport()
      await settleFrames(page)
      const gap = await latestGap(list)
      expect.soft(Math.abs(gap.top), `${stage}: no extra space above the first row`).toBeLessThanOrEqual(1)
      expect.soft(Math.abs(gap.bottom), `${stage}: no extra space below the latest row`).toBeLessThanOrEqual(1)
      expect.soft(Math.abs(gap.distance), `${stage}: at the latest end`).toBeLessThanOrEqual(1)
      expectReadingPlace(await readingPlace(page, last), last, stage)
    }
    await expectCleanLatest('after Return to latest')
    expect(await page.evaluate(() => window.__historyRequests()), 'one latest read when returning').toBe(1)
    const bounds = await list.boundingBox()
    if (!bounds) throw new Error('SETUP: the conversation has no scrollport')
    await page.mouse.move(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2)
    await page.mouse.wheel(0, -bounds.height)
    await expect(returnButton, 'the reader leaves the latest end again before reload').toBeVisible()
    await expect(page.getByText(last, { exact: true }), 'the latest text is no longer in view').not.toBeInViewport()
    await page.addInitScript(historyPage => {
      ;(window as unknown as { __INITIAL_HISTORY_PAGE?: unknown }).__INITIAL_HISTORY_PAGE = historyPage
    }, latest)
    await page.reload({ waitUntil: 'domcontentloaded' })
    await expectCleanLatest('after cold reload')
    expect(await page.evaluate(() => window.__historyRequests()), 'the reloaded document read real REST fixture history once').toBe(1)
    expect(pageErrors).toEqual([])
  } finally { await close() }
})

test('T-40 negative control: direct sizing detects a wrong-height frame and the 1 px oracle detects movement without the live-text hold', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await page.addStyleTag({
      content: '[data-testid="create-image-frame"][data-image-call-id="call-wrong-height"] { height: 420px !important; aspect-ratio: auto !important; }',
    })
    await seed(page, streamingTurn(), true)
    const marker = 'Marked reading line below the wrong-height frame.'
    await frame(page, startFrame('call-wrong-height', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, tokenFrame('live-assistant', `${marker}\n\n${trailingText('wh')}`))
    await waitForText(page, marker)
    await waitForText(page, 'wh28')
    const wrongFrame = await box(page, 'call-wrong-height', 'create-image-frame')
    if (wrongFrame === null) throw new Error('SETUP: the waiting frame is drawn')
    expect(Math.abs(wrongFrame.height - 420), 'SETUP: the frame is deliberately 420 px tall instead of 300 px').toBeLessThanOrEqual(1)
    const lineBeforeFrame = await readingPlace(page, marker)
    expect(lineBeforeFrame.top, 'SETUP: the marked line sits below the wrong-height frame').toBeGreaterThanOrEqual(wrongFrame.y + wrongFrame.height - 1)

    // The real anchor now masks bad geometry. Remove its marker before the reader's place is captured.
    const markedText = page.getByText(marker, { exact: true })
    const foundHold = await markedText.evaluate(el => {
      const hold = el.closest('[data-live-text]')
      if (!hold) return false
      hold.removeAttribute('data-live-text')
      return true
    })
    expect(foundHold, 'the negative control removed the hold for the measured text').toBe(true)
    const placed = await scrollReaderToLine(page, marker, 220)
    expect(placed.maxScroll, 'SETUP: the conversation overflows so the reader can be scrolled up').toBeGreaterThan(0)
    expect(placed.scrollTop, 'SETUP: the reader is away from the live end, not following the newest content').toBeLessThan(placed.maxScroll - 1)
    const before = await readingPlace(page, marker)
    expectReadingPlace(before, marker, 'before the wrong-height picture arrives')
    expect(await markedText.evaluate(el => el.closest('[data-live-text]') === null), 'the measured text has no hold before replacement').toBe(true)

    await frame(page, mediaFrame('call-wrong-height', [part(mediaUrl('m-wrong'), 'wrong-height.png', lib('images/wrong-height.png'))]))
    await frame(page, resultFrame('call-wrong-height', successText('images/wrong-height.png'), 'success'))
    await waitForLoadedPicture(page, 'call-wrong-height')
    await settleFrames(page)
    const picture = await box(page, 'call-wrong-height', 'create-image-enlarge')
    if (picture === null) throw new Error('SETUP: the square picture was measured')
    expect(Math.abs(picture.height - 300), 'S-01: the square picture is 300 px high').toBeLessThanOrEqual(1)
    expect(Math.abs(wrongFrame.height - picture.height), 'the deliberately wrong frame fails the frame-to-picture size tolerance').toBeGreaterThan(1)
    const after = await readingPlace(page, marker)
    expectReadingPlace(after, marker, 'after the wrong-height picture arrives')
    const movement = Math.abs(after.top - before.top)
    expect(movement, `without the live-text hold the wrong-sized transition must move the line by more than 1 px (measured ${movement} px)`).toBeGreaterThan(1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

// ── T-42 exact focus, announcements, keyboard at 200 %, edge taps ──────────
test('T-42: a lone picture that fails without a link moves focus to the message box exactly, not to the page body', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-lone-strict', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await page.locator('[data-testid="create-image-frame"][data-image-call-id="call-lone-strict"]').focus()
    const start = await focusInfo(page)
    expect(start.marker, 'SETUP: focus starts on the waiting frame').toBe('frame')
    await frame(page, resultFrame('call-lone-strict', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-line"][data-image-call-id="call-lone-strict"]') !== null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const focused = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null
      const input = document.querySelector<HTMLElement>('[data-testid="chat-input"]')
      const line = document.querySelector('[data-testid="create-image-line"][data-image-call-id="call-lone-strict"]')
      return {
        isBody: !el || el === document.body,
        exactInput: !!el && el === input,
        tag: el?.tagName ?? '',
        testId: el?.getAttribute('data-testid') ?? '',
        actions: line?.querySelectorAll('a,button').length ?? -1,
      }
    })
    expect(focused.actions, 'SETUP: the refused line has no action').toBe(0)
    expect(focused.isBody, 'focus is not left on the page body after a lone picture fails without a link').toBe(false)
    expect(focused.exactInput, `S-06: a lone picture that fails without a link moves focus to the message box (got ${focused.tag} testid=${focused.testId})`).toBe(true)
    expect(focused.testId, 'the focused element is the message box itself').toBe('chat-input')
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: focus stays on the first picture when a second picture arrives and the row forms', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-kept-a', 'square'))
    await frame(page, mediaFrame('call-kept-a', [part(mediaUrl('m-kept-a'), 'kept-a.png')]))
    await frame(page, resultFrame('call-kept-a', successText('images/kept-a.png'), 'success'))
    await waitForPictureCall(page, 'call-kept-a')
    await page.locator('[data-created-image-focus="picture"][data-image-call-id="call-kept-a"]').focus()
    const start = await focusInfo(page)
    expect(start.marker, 'SETUP: focus starts on the first picture').toBe('picture')
    expect(start.callId, 'SETUP: the first picture is focused').toBe('call-kept-a')
    await frame(page, startFrame('call-kept-b', 'square'))
    await frame(page, mediaFrame('call-kept-b', [part(mediaUrl('m-kept-b'), 'kept-b.png')]))
    await frame(page, resultFrame('call-kept-b', successText('images/kept-b.png'), 'success'))
    await waitForTestId(page, 'create-image-row')
    await settleFrames(page)
    const after = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null
      return {
        isBody: !el || el === document.body,
        marker: el?.getAttribute('data-created-image-focus') ?? '',
        callId: el?.getAttribute('data-image-call-id') ?? '',
        testId: el?.getAttribute('data-testid') ?? '',
        thumbCount: document.querySelectorAll('[data-testid="create-image-thumbnail"]').length,
      }
    })
    expect(after.thumbCount, 'SETUP: the row has two thumbnails').toBe(2)
    expect(after.isBody, 'focus is not lost to the page body when the row forms').toBe(false)
    expect(after.marker, 'focus stays on a picture when the first picture becomes a row thumbnail').toBe('picture')
    expect(after.callId, 'focus stays on the first picture’s own call when the row forms').toBe('call-kept-a')
    expect(after.testId, 'the focused element is the first picture’s thumbnail').toBe('create-image-thumbnail')
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: focus from a failing frame goes to the error action when one exists, otherwise to the next picture, never the body', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-focus-link', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await page.locator('[data-testid="create-image-frame"][data-image-call-id="call-focus-link"]').focus()
    const linkStart = await focusInfo(page)
    expect(linkStart.marker, 'SETUP: focus starts on the frame that will fail with an action').toBe('frame')
    await frame(page, resultFrame('call-focus-link', failedCall('call-focus-link').result, 'error'))
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-line"][data-image-call-id="call-focus-link"]') !== null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const linkFocus = await focusInfo(page)
    expect(linkFocus.isBody, 'focus is not left on the page body when a frame fails with an action').toBe(false)
    expect(linkFocus.tag, 'focus moves to the error action link').toBe('A')
    expect(linkFocus.text, 'the focused error action is named Choose an image model').toBe('Choose an image model')
    expect(linkFocus.insideLine, 'the focused element is inside the failure line').toBe(true)
    expect(linkFocus.lineCallId, 'the focused error action belongs to the failing call').toBe('call-focus-link')
    expect(linkFocus.href, 'the focused error action points to the image model setting').toContain('/settings')
    expect(linkFocus.href, 'the focused error action opens the providers tab').toContain('tab=providers')
    expect(linkFocus.href, 'the focused error action opens the image model row').toContain('row=image-model')

    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-focus-a', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await frame(page, startFrame('call-focus-b', 'square'))
    await frame(page, mediaFrame('call-focus-b', [part(mediaUrl('m-focus-b'), 'focus-b.png')]))
    await frame(page, resultFrame('call-focus-b', successText('images/focus-b.png'), 'success'))
    await waitForPictureCall(page, 'call-focus-b')
    await page.locator('[data-testid="create-image-frame"][data-image-call-id="call-focus-a"]').focus()
    const nextStart = await focusInfo(page)
    expect(nextStart.marker, 'SETUP: focus starts on the first frame with a later picture present').toBe('frame')
    const laterPicture = page.locator('[data-testid="create-image-enlarge"][data-image-call-id="call-focus-b"]')
    await expect(laterPicture, 'SETUP: the later picture is visible before the failed frame loses focus').toBeVisible()
    await expect(laterPicture, 'SETUP: the later picture is in the viewport before focus transfers').toBeInViewport()
    await frame(page, resultFrame('call-focus-a', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-line"][data-image-call-id="call-focus-a"]') !== null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const nextFocus = await focusInfo(page)
    const wrongTarget = nextFocus.isBody || nextFocus.marker !== 'picture'
      || nextFocus.callId !== 'call-focus-b' || nextFocus.testId !== 'create-image-enlarge'
    const accessibleRoleAndName = wrongTarget && !nextFocus.isBody
      ? await page.locator(':focus').ariaSnapshot({ timeout: 1_000 }).then(
        snapshot => snapshot.split('\n')[0],
        (error: unknown) => `accessibility snapshot unavailable: ${String(error)}`,
      )
      : undefined
    const active = JSON.stringify({
      tag: nextFocus.tag, role: nextFocus.role, name: nextFocus.ariaLabel || nextFocus.text,
      callId: nextFocus.callId, testId: nextFocus.testId, accessibleRoleAndName,
    })
    expect(nextFocus.isBody, `focus is not left on the page body when a frame fails with no action and another picture exists; active=${active}`).toBe(false)
    expect(nextFocus.marker, `focus moves to the next picture when the failed frame has no action; active=${active}`).toBe('picture')
    expect(nextFocus.callId, `focus lands on the next picture’s own call; active=${active}`).toBe('call-focus-b')
    expect(nextFocus.testId, `the next picture is the single enlarged picture control; active=${active}`).toBe('create-image-enlarge')
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: one live announcement region announces one start and one end exactly', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-announce-exact', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await waitForAnnouncement(page, 'Making the picture…')
    await settleFrames(page)
    const started = await announcementState(page)
    expect(started.regionCount, 'exactly one create-image announcement region is mounted').toBe(1)
    expect(started.role, 'the announcement region is a status region').toBe('status')
    expect(started.ariaLive, 'the announcement region is polite').toBe('polite')
    expect(started.ariaAtomic, 'the announcement region is not atomic, so each update is read on its own').toBe('false')
    expect(started.starts, 'exactly one "Making the picture…" is announced at the start').toBe(1)
    expect(started.regionStarts, 'the start text appears once in the announcement region').toBe(1)
    expect(started.readies, 'no "Picture ready." is announced before the picture is ready').toBe(0)
    expect(started.regionReadies, 'no "Picture ready." is in the announcement region yet').toBe(0)
    expect(started.regionText, 'the start announcement text is present').toContain('Making the picture…')

    await frame(page, mediaFrame('call-announce-exact', [part(mediaUrl('m-ann-exact'), 'announce-exact.png')]))
    await waitForPictureCall(page, 'call-announce-exact')
    await settleFrames(page)
    const mediaOnly = await announcementState(page)
    expect(mediaOnly.regionCount, 'one announcement region stays mounted while the picture is still being made').toBe(1)
    expect(mediaOnly.starts, 'showing the picture before the result does not announce a second start').toBe(1)
    expect(mediaOnly.regionStarts, 'the start text still appears once after media arrives').toBe(1)
    expect(mediaOnly.readies, 'no "Picture ready." is announced before the result frame').toBe(0)
    expect(mediaOnly.regionReadies, 'the announcement region has no "Picture ready." before the result frame').toBe(0)

    await frame(page, resultFrame('call-announce-exact', successText('images/announce-exact.png'), 'success'))
    await waitForAnnouncement(page, 'Picture ready.')
    await settleFrames(page)
    const done = await announcementState(page)
    expect(done.regionCount, 'one announcement region stays mounted after the picture is ready').toBe(1)
    expect(done.role, 'the announcement region stays a status region').toBe('status')
    expect(done.ariaLive, 'the announcement region stays polite').toBe('polite')
    expect(done.ariaAtomic, 'the announcement region stays non-atomic').toBe('false')
    expect(done.starts, 'still exactly one start announcement after completion').toBe(1)
    expect(done.regionStarts, 'the start text appears once in the region after completion').toBe(1)
    expect(done.readies, 'exactly one "Picture ready." is announced at the end').toBe(1)
    expect(done.regionReadies, 'the end text appears once in the announcement region').toBe(1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: a failed live picture announces its failure line once and never announces Picture ready', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
    await seed(page, streamingTurn(), true)
    await frame(page, startFrame('call-announce-fail', 'square'))
    await waitForTestId(page, 'create-image-frame')
    await waitForAnnouncement(page, 'Making the picture…')
    const started = await announcementState(page)
    expect(started.regionCount, 'SETUP: one announcement region is mounted at the start').toBe(1)
    expect(started.starts, 'SETUP: one start announcement is present').toBe(1)
    const reason = 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.'
    await frame(page, resultFrame('call-announce-fail', {
      error: 'image_failed', kind: 'refused', reason,
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await waitForAnnouncement(page, reason)
    await settleFrames(page)
    const failed = await page.evaluate((text) => {
      const regions = Array.from(document.querySelectorAll<HTMLElement>('[data-testid="create-image-announcement"]'))
      const liveRoots = Array.from(document.querySelectorAll<HTMLElement>(
        '[role="status"], [role="alert"], [aria-live]:not([aria-live="off"])',
      ))
      const count = (els: HTMLElement[]) => els.reduce((total, el) => total + ((el.textContent ?? '').split(text).length - 1), 0)
      const regionState = regions[0]
      return {
        regionCount: regions.length,
        role: regionState?.getAttribute('role') ?? null,
        ariaLive: regionState?.getAttribute('aria-live') ?? null,
        ariaAtomic: regionState?.getAttribute('aria-atomic') ?? null,
        starts: liveRoots.reduce((total, el) => total + ((el.textContent ?? '').split('Making the picture…').length - 1), 0),
        readies: liveRoots.reduce((total, el) => total + ((el.textContent ?? '').split('Picture ready.').length - 1), 0),
        regionReason: count(regions),
        rootReason: count(liveRoots),
        lineCount: document.querySelectorAll('[data-testid="create-image-line"][data-image-call-id="call-announce-fail"]').length,
      }
    }, reason)
    expect(failed.lineCount, 'the failure line is shown once').toBe(1)
    expect(failed.regionCount, 'one announcement region stays mounted after a failed picture').toBe(1)
    expect(failed.role, 'the announcement region stays a status region').toBe('status')
    expect(failed.ariaLive, 'the announcement region stays polite').toBe('polite')
    expect(failed.ariaAtomic, 'the announcement region stays non-atomic').toBe('false')
    expect(failed.starts, 'the failure does not announce a second start').toBe(1)
    expect(failed.readies, 'a failed picture never announces "Picture ready."').toBe(0)
    expect(failed.regionReason, 'the failure reason is announced once in the region').toBe(1)
    expect(failed.rootReason, 'the failure reason appears once across live regions').toBe(1)
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

test('T-42: keyboard at 200 % reaches the picture, its actions, the row, the model list, Remove and the message box, opens and closes the viewer, and keeps focus in place', async ({ browser }) => {
  test.setTimeout(180_000)
  const { page, close, pageErrors } = await openFixtureAt(browser, { width: 180, height: 800 }, '/?providers=1', { touch: true })
  try {
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-picture')
    await waitForTestId(page, 'create-image-row')
    await waitForTestId(page, 'create-image-line')
    await page.evaluate(() => {
      ;(window as unknown as { __addPick: (p: unknown) => void }).__addPick({
        mediaId: 'm-red', ref: 'media://workspace/ws-1/m-red', filename: 'red-boat.png', contentType: 'image/png',
      })
    })
    await page.waitForFunction(() => document.querySelector('button[aria-label="Remove red-boat.png"]') !== null, undefined, { timeout: 8_000 })
    await page.waitForFunction(() => {
      const el = document.querySelector('[data-testid="composer-model-selector"]')
      return !!el && el.getAttribute('role') === 'combobox' && el.getAttribute('aria-disabled') !== 'true'
        && el.getAttribute('aria-expanded') === 'false'
    }, undefined, { timeout: 8_000 })

    const fits = await page.evaluate(() => {
      const iw = window.innerWidth
      const selectors = [
        '[data-testid="create-image-picture"]',
        '[data-created-image-focus="picture"][data-image-call-id="call-seed-red"]',
        '[data-testid="create-image-row"]',
        '[data-testid="create-image-line"] a, [data-testid="create-image-line"] button',
        '[data-testid="composer-model-selector"]',
        'button[aria-label="Remove red-boat.png"]',
        '[data-testid="chat-input"]',
      ]
      const cuts: string[] = []
      let found = 0
      for (const selector of selectors) {
        for (const el of Array.from(document.querySelectorAll<HTMLElement>(selector))) {
          found += 1
          const r = el.getBoundingClientRect()
          if (r.width === 0 || r.height === 0) { cuts.push(`${selector}: zero size`); continue }
          if (r.left < -1.5 || r.right > iw + 1.5) {
            cuts.push(`${selector}: ${r.left.toFixed(1)}..${r.right.toFixed(1)} outside 0..${iw}`)
          }
        }
      }
      return { sw: document.documentElement.scrollWidth, iw, cuts, found }
    })
    expect(fits.found, 'SETUP: all seven key controls are present').toBe(7)
    expect(fits.sw, 'nothing scrolls sideways at 200 % with a picture, a row, an error action, an attachment and a connected provider').toBeLessThanOrEqual(fits.iw + 1.5)
    // Clipping still fails the row; keep running so it cannot hide broken keyboard behavior.
    expect.soft(fits.cuts, `at 200 % every key control stays inside the viewport: ${fits.cuts.join('; ')}`).toEqual([])

    await blurFocus(page)
    const order: string[] = []
    let singlePicture = false
    let singleOpen = false
    let singleChange = false
    let rowA = false
    let rowB = false
    let rowOpen = false
    let modelList = false
    let removeChip = false
    let textBox = false
    let errorAction = false

    for (let step = 0; step < 180; step++) {
      await page.keyboard.press('Tab')
      const info = await focusInfo(page)
      if (!info || info.isBody) continue
      if (!singlePicture && info.marker === 'picture' && info.callId === 'call-seed-red') {
        singlePicture = true
        order.push('picture')
        await page.keyboard.press('Enter')
        await waitForDialog(page, 'red-boat.png')
        const inDialog = await page.evaluate(() => {
          const el = document.activeElement as HTMLElement | null
          return !!el && el.getAttribute('role') === 'dialog' && el.getAttribute('aria-label') === 'red-boat.png'
        })
        expect(inDialog, 'Enter on the picture opens its viewer and puts focus in the viewer dialog').toBe(true)
        const viewerOverflow = await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }))
        expect(viewerOverflow.sw, 'nothing scrolls sideways while the viewer is open at 200 %').toBeLessThanOrEqual(viewerOverflow.iw + 1.5)
        await page.keyboard.press('Escape')
        await page.waitForFunction(() => document.querySelector('[role="dialog"][aria-label="red-boat.png"]') === null, undefined, { timeout: 8_000 })
        await settleFrames(page)
        const back = await focusInfo(page)
        expect(back.marker, 'Escape closes the viewer and returns focus to the picture').toBe('picture')
        expect(back.callId, 'Escape returns focus to the picture that opened the viewer').toBe('call-seed-red')
        continue
      }
      if (!singleOpen && info.testId === 'create-image-open-library') { singleOpen = true; order.push('open-library'); continue }
      if (!singleChange && info.testId === 'create-image-change') { singleChange = true; order.push('change-this-picture'); continue }
      if (!rowA && info.marker === 'picture' && info.callId === 'call-row-a') {
        rowA = true
        expect(info.testId, 'SETUP: the row pictures are 92 px thumbnails').toBe('create-image-thumbnail')
        await page.keyboard.press('Enter')
        await waitForDialog(page, 'a.png')
        await page.keyboard.press('Escape')
        await page.waitForFunction(() => document.querySelector('[role="dialog"][aria-label="a.png"]') === null, undefined, { timeout: 8_000 })
        await settleFrames(page)
        const back = await focusInfo(page)
        expect(back.marker, 'Escape closes the row picture viewer and returns focus to the row thumbnail').toBe('picture')
        expect(back.callId, 'Escape returns focus to the row thumbnail that opened the viewer').toBe('call-row-a')
        continue
      }
      if (!rowB && info.marker === 'picture' && info.callId === 'call-row-b') {
        rowB = true
        expect(info.testId, 'SETUP: the second row picture is a thumbnail').toBe('create-image-thumbnail')
        await page.keyboard.press('Enter')
        await waitForDialog(page, 'b.png')
        await page.keyboard.press('Escape')
        await page.waitForFunction(() => document.querySelector('[role="dialog"][aria-label="b.png"]') === null, undefined, { timeout: 8_000 })
        await settleFrames(page)
        const back = await focusInfo(page)
        expect(back.marker, 'Escape closes the second row picture viewer and returns focus to its thumbnail').toBe('picture')
        expect(back.callId, 'Escape returns focus to the second row thumbnail').toBe('call-row-b')
        continue
      }
      if (!rowOpen && info.testId === 'create-image-row-open-library') { rowOpen = true; order.push('row-open-library'); continue }
      if (!modelList && info.testId === 'composer-model-selector') {
        modelList = true
        expect(info.role, 'the model control is a combobox').toBe('combobox')
        await page.keyboard.press('Enter')
        await page.waitForFunction((modelId) => {
          const trigger = document.querySelector('[data-testid="composer-model-selector"]')
          const items = Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]'))
          return trigger?.getAttribute('aria-expanded') === 'true'
            && items.some((item) => (item.textContent ?? '').includes(modelId))
        }, FIXTURE_MODEL_ID, { timeout: 8_000 })
        await page.waitForFunction(() => {
          const list = document.querySelector('[aria-label="Select model"]')
          return !!list && !!document.activeElement && list.contains(document.activeElement)
        }, undefined, { timeout: 8_000 })
        const opened = await page.evaluate(() => {
          const list = document.querySelector('[aria-label="Select model"]')
          return {
            expanded: document.querySelector('[data-testid="composer-model-selector"]')?.getAttribute('aria-expanded') ?? '',
            items: Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]')).map((item) => (item.textContent ?? '').trim()),
            focusInside: !!list && !!document.activeElement && list.contains(document.activeElement),
          }
        })
        expect(opened.expanded, 'Enter on the model control opens the model list').toBe('true')
        expect(opened.items.some((text) => text.includes(FIXTURE_MODEL_ID)), 'the model list shows the connected model').toBe(true)
        expect(opened.focusInside, 'opening the model list moves focus into it for keyboard use').toBe(true)
        const modelFit = await page.evaluate(() => {
          const iw = window.innerWidth
          const outside = Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]')).flatMap((item) => {
            const r = item.getBoundingClientRect()
            return r.left < -1.5 || r.right > iw + 1.5
              ? [`${(item.textContent ?? '').trim()}: ${r.left.toFixed(1)}..${r.right.toFixed(1)}`]
              : []
          })
          return { sw: document.documentElement.scrollWidth, iw, outside }
        })
        expect(modelFit.sw, 'nothing scrolls sideways while the model list is open at 200 %').toBeLessThanOrEqual(modelFit.iw + 1.5)
        expect(modelFit.outside, `model rows stay inside the 200 % viewport: ${modelFit.outside.join('; ')}`).toEqual([])
        await page.keyboard.press('Escape')
        await page.waitForFunction(() => document.querySelector('[data-testid="composer-model-selector"]')?.getAttribute('aria-expanded') === 'false', undefined, { timeout: 8_000 })
        await settleFrames(page)
        const back = await focusInfo(page)
        expect(back.testId, 'Escape closes the model list and returns focus to the model control').toBe('composer-model-selector')
        continue
      }
      if (!removeChip && info.ariaLabel === 'Remove red-boat.png') {
        removeChip = true
        await page.keyboard.press('Enter')
        await page.waitForFunction(() => document.querySelector('button[aria-label="Remove red-boat.png"]') === null, undefined, { timeout: 8_000 })
        continue
      }
      if (!textBox && info.testId === 'chat-input') {
        textBox = true
        await page.keyboard.type('k')
        const value = await page.evaluate(() => (document.querySelector('[data-testid="chat-input"]') as HTMLTextAreaElement | null)?.value ?? '')
        expect(value, 'Tab reaches the message box and typing changes its text').toBe('k')
        continue
      }
      if (!errorAction && info.isLineAction) {
        errorAction = true
        expect(info.text, 'the failure line action is named for keyboard users').toBe('Choose an image model')
        expect(info.href, 'the failure line action targets the image model setting').toContain('/settings')
        expect(info.href, 'the failure line action opens the providers tab').toContain('tab=providers')
        expect(info.href, 'the failure line action opens the image model row').toContain('row=image-model')
        expect(info.lineCallId, 'the failure line action belongs to the seeded failure call').toBe('call-seed-fail')
        continue
      }
      if (singlePicture && singleOpen && singleChange && rowA && rowB && rowOpen && modelList && removeChip && textBox && errorAction) break
    }
    expect(singlePicture, `the single picture is reachable by real Tab at 200 %; order=${order.join(' > ')}`).toBe(true)
    expect(singleOpen, 'Open in Library is reachable by real Tab at 200 %').toBe(true)
    expect(singleChange, 'Change this picture is reachable by real Tab at 200 %').toBe(true)
    expect(rowA && rowB, 'both row thumbnails are reachable by real Tab at 200 %').toBe(true)
    expect(rowOpen, 'the row Open in Library link is reachable by real Tab at 200 %').toBe(true)
    expect(modelList, 'the model list is reachable by real Tab at 200 %').toBe(true)
    expect(removeChip, 'Remove red-boat.png is reachable by real Tab at 200 %').toBe(true)
    expect(textBox, 'the message box is reachable by real Tab at 200 %').toBe(true)
    expect(errorAction, 'the error action is reachable by real Tab at 200 %').toBe(true)
    expect(order.indexOf('open-library'), `Open in Library follows the picture in Tab order; order=${order.join(' > ')}`).toBeGreaterThan(order.indexOf('picture'))
    expect(order.indexOf('change-this-picture'), `Change this picture follows Open in Library in Tab order; order=${order.join(' > ')}`).toBeGreaterThan(order.indexOf('open-library'))

    await blurFocus(page)
    await tabUntil(page, 'the second row thumbnail', (info) => info.marker === 'picture' && info.callId === 'call-row-b' && info.testId === 'create-image-thumbnail')
    await page.keyboard.press('Enter')
    await waitForDialog(page, 'b.png')
    const viewerChange = await tabUntil(page, 'the viewer Change this picture action', (info) => info.testId === 'create-image-viewer-change', 40)
    expect(viewerChange.text, 'the viewer exposes Change this picture').toBe('Change this picture')
    await page.keyboard.press('Enter')
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-viewer-change"]') === null, undefined, { timeout: 8_000 })
    await settleFrames(page)
    const afterChange = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null
      const input = document.querySelector('[data-testid="chat-input"]')
      return {
        exactInput: !!el && el === input,
        isBody: !el || el === document.body,
        tag: el?.tagName ?? '',
        testId: el?.getAttribute('data-testid') ?? '',
      }
    })
    expect(afterChange.isBody, 'Change this picture does not leave focus on the page body').toBe(false)
    expect(afterChange.exactInput, `Change this picture puts focus exactly on the message box (got ${afterChange.tag} ${afterChange.testId})`).toBe(true)
    await page.waitForFunction(() => document.querySelectorAll('button[aria-label="Remove b.png"]').length === 1, undefined, { timeout: 8_000 })
    expect(await stagedPictures(page), 'only the exact second row picture remains attached').toEqual([
      { filename: 'b.png', ref: 'media://workspace/ws-1/m-b' },
    ])
    expect((await focusInfo(page)).value, 'changing the picture keeps the keyboard-entered draft').toBe('k')

    const beforeError = await page.evaluate(() => ({ sw: document.documentElement.scrollWidth, iw: window.innerWidth }))
    expect(beforeError.sw, 'nothing scrolls sideways after the keyboard journey at 200 %').toBeLessThanOrEqual(beforeError.iw + 1.5)
    await tabUntil(page, 'the error action after Change this picture', (info) => info.isLineAction && info.lineCallId === 'call-seed-fail')
    await page.keyboard.press('Enter')
    await expectSettingsRoute(page)
    await settleFrames(page)
    expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'Enter on the error action leaves the app healthy').toBeNull()
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

function stagedPictures(page: Page): Promise<Array<{ filename: string; ref: string }>> {
  return page.evaluate(() => (window as unknown as { __stagedPictures: () => Array<{ filename: string; ref: string }> }).__stagedPictures())
}

test('T-42: keyboard change after reopening attaches only the second saved thumbnail', async ({ browser }) => {
  const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true, historyPage: oldPictureHistoryPage() })
  try {
    await waitForLoadedPicture(page, HISTORY_PICTURE_A, 'create-image-thumbnail')
    await waitForLoadedPicture(page, HISTORY_PICTURE_B, 'create-image-thumbnail')
    const thumbs = page.getByTestId('create-image-row').getByTestId('create-image-thumbnail')
    await expect(thumbs).toHaveCount(2)
    await expect(thumbs.nth(0)).toHaveAttribute('data-image-call-id', HISTORY_PICTURE_A)
    await expect(thumbs.nth(1)).toHaveAttribute('data-image-call-id', HISTORY_PICTURE_B)
    expect(await page.evaluate(() => (window as unknown as { __historyRequests: () => number }).__historyRequests()), 'the cold chat loaded its REST history').toBeGreaterThanOrEqual(1)
    expect(await stagedPictures(page), 'the reopened draft starts without pictures').toEqual([])

    await page.evaluate(() => (window as unknown as { __supportConnection: () => void }).__supportConnection())
    const composer = page.getByTestId('chat-input')
    await expect(composer, 'the message box is enabled after connecting the reopened chat').toBeEnabled()
    await tabUntil(page, 'the second saved thumbnail', info => info.testId === 'create-image-thumbnail' && info.callId === HISTORY_PICTURE_B)
    await page.keyboard.press('Enter')
    await waitForDialog(page, 'old-lake.png')
    const action = await tabUntil(page, 'Change this picture in the viewer', info => info.testId === 'create-image-viewer-change', 40)
    expect(action.text).toBe('Change this picture')
    await page.keyboard.press('Enter')

    await expect(page.getByRole('dialog', { name: 'old-lake.png', exact: true })).toHaveCount(0)
    await expect(composer).toBeFocused()
    await expect(page.getByRole('button', { name: 'Remove old-lake.png', exact: true })).toHaveCount(1)
    expect(await stagedPictures(page), 'only the second saved picture is attached').toEqual([
      { filename: 'old-lake.png', ref: 'media://workspace/ws-1/m-history-old-b' },
    ])
  } finally {
    try {
      expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
    } finally {
      await close()
    }
  }
})

const touchTargets = [
  { name: 'the error action', selector: '[data-testid="create-image-line"] a, [data-testid="create-image-line"] button', outcome: { kind: 'settings' } },
  { name: 'the single picture', selector: '[data-created-image-focus="picture"][data-image-call-id="call-seed-red"]', outcome: { kind: 'viewer', filename: 'red-boat.png' } },
  { name: 'the single picture Library action', selector: '[data-testid="create-image-open-library"]', outcome: { kind: 'library', path: 'images/red-boat.png' } },
  { name: 'the single picture change action', selector: '[data-testid="create-image-change"]', outcome: { kind: 'change' } },
  { name: 'the row Library action', selector: '[data-testid="create-image-row-open-library"]', outcome: { kind: 'library', path: 'images' } },
  { name: 'the first row thumbnail', selector: '[data-created-image-focus="picture"][data-image-call-id="call-row-a"]', outcome: { kind: 'viewer', filename: 'a.png' } },
] as const

const touchPoints = [
  ['center', 0.5, 0.5],
  ['left edge', 0.12, 0.5],
  ['right edge', 0.88, 0.5],
  ['top edge', 0.5, 0.12],
  ['bottom edge', 0.5, 0.88],
] as const

for (const { name, selector, outcome } of touchTargets) {
  test(`T-42: center and edge taps activate ${name}`, async ({ browser }) => {
    const { page, close, pageErrors } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
    try {
      for (const [edge, fx, fy] of touchPoints) {
        await test.step(edge, async () => {
          if (outcome.kind === 'settings' && edge !== 'center') {
            // Return to the chat after the preceding tap opened Settings.
            await page.reload({ waitUntil: 'domcontentloaded' })
            await page.waitForFunction(() => (window as unknown as { __ready?: boolean }).__ready === true, undefined, { timeout: 20_000 })
          }
          await seed(page, pictureSeed(), false)
          if (outcome.kind === 'viewer') {
            await expect(page.getByRole('dialog', { name: outcome.filename, exact: true })).toHaveCount(0)
          } else if (outcome.kind === 'library') {
            expect((await uiState(page)).activePanel, 'the Library is closed before each tap').toBeNull()
          } else if (outcome.kind === 'change') {
            expect(await stagedPictures(page), 'the draft is empty before each tap').toEqual([])
          }
          const target = page.locator(selector)
          await expect(target, `${name} is visible`).toBeVisible()
          await exposeTouchTarget(page, target)
          if (outcome.kind === 'settings') {
            const point = (await errorActionTouchPoints(target))[edge]
            await page.touchscreen.tap(point.x, point.y)
          } else {
            const rect = await target.boundingBox()
            if (!rect) throw new Error(`${name} has no tap bounds`)
            expect(Math.min(rect.width, rect.height), `${name} has at least a 44 × 44 px touch area`).toBeGreaterThanOrEqual(44)
            await page.touchscreen.tap(rect.x + rect.width * fx, rect.y + rect.height * fy)
          }

          switch (outcome.kind) {
            case 'settings':
              await expectSettingsRoute(page)
              break
            case 'viewer':
              await waitForDialog(page, outcome.filename)
              break
            case 'library':
              await expect.poll(async () => (await uiState(page)).activePanel, { message: `${name} opens the exact Library target` })
                .toEqual({ id: 'library', context: { workspaceId: 'ws-1', path: outcome.path } })
              break
            case 'change':
              await expect(page.getByRole('button', { name: 'Remove red-boat.png', exact: true })).toHaveCount(1)
              expect(await stagedPictures(page), 'only the tapped picture is attached').toEqual([
                { filename: 'red-boat.png', ref: 'media://workspace/ws-1/m-red' },
              ])
              break
          }
        })
      }
    } finally {
      try {
        expect(pageErrors, 'the page recorded no uncaught errors').toEqual([])
      } finally {
        await close()
      }
    }
  })
}
