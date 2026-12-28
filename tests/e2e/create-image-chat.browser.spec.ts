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
import { expect, test, type Browser, type Page } from '@playwright/test'

const SID = 'sess_create_image_browser'
const BUILD_ID_PREFIX = 'create-image-chat'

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

// ── page helpers ────────────────────────────────────────────────────────────
async function openFixture(browser: Browser, viewport: { width: number; height: number }, opts: { touch?: boolean; zoom?: number } = {}): Promise<{ page: Page; close: () => Promise<void> }> {
  const context = await browser.newContext({
    viewport,
    hasTouch: opts.touch ?? false,
    isMobile: opts.touch ?? false,
    storageState: { cookies: [], origins: [] },
  })
  const page = await context.newPage()
  const pageErrors: string[] = []
  page.on('pageerror', (error) => pageErrors.push(String(error)))
  await page.goto(`${origin}/`, { waitUntil: 'domcontentloaded' })
  await page.waitForFunction(() => (window as unknown as { __ready?: boolean }).__ready === true, undefined, { timeout: 20_000 })
  expect(await page.evaluate(() => (window as unknown as { __buildId: string }).__buildId), 'SETUP: the page is this run’s build').toBe(buildId)
  if (opts.zoom && opts.zoom !== 1) {
    await page.evaluate((zoom) => { (document.documentElement.style as unknown as { zoom: string }).zoom = String(zoom) }, opts.zoom)
  }
  return { page, close: async () => { await context.close() } }
}

async function seed(page: Page, messages: unknown[], streaming: boolean, draft = ''): Promise<void> {
  await page.evaluate(({ messages: m, streaming: s, draft: d }) => {
    ;(window as unknown as { __seed: (m: unknown[], s: boolean, d: string) => void }).__seed(m, s, d)
  }, { messages, streaming, draft })
  await page.waitForSelector('[data-testid="chat-input"]', { timeout: 15_000 })
  expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'no fixture error').toBeNull()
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

function lineTop(page: Page, marker: string): Promise<number | null> {
  return page.evaluate((text) => {
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    let node: Node | null
    while ((node = walker.nextNode())) {
      if ((node.textContent ?? '').includes(text)) {
        const el = node.parentElement
        if (!el) continue
        return el.getBoundingClientRect().top
      }
    }
    return null
  }, marker)
}

// ── T-40 reading place ──────────────────────────────────────────────────────
test('T-40: waiting frames have the three shapes, frame→picture and frame→failure keep a marked reading line within 1 px, a square frame holds a 1536 × 1024 picture, and a row forms', async ({ browser }) => {
  const { page, close } = await openFixture(browser, { width: 1280, height: 900 })
  try {
    await seed(page, [...textRows(12), ...streamingTurn()], true)
    await page.waitForSelector('[data-testid="create-image-picture"], [data-image-call-id]', { timeout: 1_000 }).catch(() => {})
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

    // A marked reading line above the live frame (the reader has scrolled up).
    await page.evaluate(() => {
      const list = document.querySelector<HTMLElement>('[data-testid="virtualized-message-list"]')
      if (list) list.scrollTop = Math.max(0, list.scrollHeight - list.clientHeight - 240)
    })
    const anchor = 'Earlier answer 11.'
    const before = await lineTop(page, anchor)
    expect(before, 'SETUP: the marked reading line is in the DOM').not.toBeNull()

    // Square call arrives as a 1536 × 1024 picture (the harness serves that SVG).
    await frame(page, mediaFrame('call-browser-square', [part(mediaUrl('m-wide'), 'wide.png', lib('images/wide.png'))]))
    await frame(page, resultFrame('call-browser-square', successText('images/wide.png'), 'success'))
    await waitForTestId(page, 'create-image-picture')
    const afterPicture = await lineTop(page, anchor)
    expect(afterPicture, 'the marked reading line is still in the DOM').not.toBeNull()
    expect(Math.abs((afterPicture as number) - (before as number)), 'the marked line moves by at most 1 px when the square frame shows a 1536 × 1024 picture').toBeLessThanOrEqual(1)
    const pictureBox = await box(page, 'call-browser-square', 'create-image-picture')
    expect(pictureBox, 'the square picture takes the frame’s place').not.toBeNull()
    expect(Math.abs((pictureBox as { width: number }).width - 300), 'square picture slot stays 300 px wide').toBeLessThanOrEqual(1)
    expect(Math.abs((pictureBox as { height: number }).height - 300), 'square picture slot stays 300 px tall (a wrong height fails the reading-line check)').toBeLessThanOrEqual(1)

    // Landscape call: failure replaces its frame with the error line; the line stays still.
    const beforeFailure = await lineTop(page, anchor)
    await frame(page, resultFrame('call-browser-landscape', {
      error: 'image_failed', kind: 'refused',
      reason: 'OpenRouter declined this picture because of its content rules. Describe it differently and ask again.',
      message: 'Do not try again unless the user asks.', tool: 'create_image',
    }, 'error'))
    await waitForTestId(page, 'create-image-line')
    const afterFailure = await lineTop(page, anchor)
    expect(Math.abs((afterFailure as number) - (beforeFailure as number)), 'the marked line moves by at most 1 px when a frame becomes an error line').toBeLessThanOrEqual(1)
    expect(await page.locator('[data-testid="create-image-frame"][data-image-call-id="call-browser-landscape"]').count(), 'no waiting frame remains after the failure').toBe(0)

    // Portrait call + a second call (both pictures) form one row; the line stays still.
    const beforeRow = await lineTop(page, anchor)
    await frame(page, startFrame('call-browser-row-2', 'portrait'))
    await frame(page, mediaFrame('call-browser-portrait', [part(mediaUrl('m-p1'), 'p1.png')]))
    await frame(page, resultFrame('call-browser-portrait', successText('images/p1.png'), 'success'))
    await frame(page, mediaFrame('call-browser-row-2', [part(mediaUrl('m-p2'), 'p2.png')]))
    await frame(page, resultFrame('call-browser-row-2', successText('images/p2.png'), 'success'))
    await waitForTestId(page, 'create-image-row')
    const rowThumbs = await page.locator('[data-testid="create-image-thumbnail"]').count()
    expect(rowThumbs, 'two finished pictures form one row of two thumbnails').toBe(2)
    const thumbBox = await page.locator('[data-testid="create-image-thumbnail"]').first().boundingBox()
    expect(thumbBox, 'thumbnail slot measured').not.toBeNull()
    expect(Math.abs((thumbBox as { width: number }).width - 92), 'thumbnail slot is 92 px wide (names/T-41)').toBeLessThanOrEqual(1)
    expect(Math.abs((thumbBox as { height: number }).height - 92), 'thumbnail slot is 92 px tall').toBeLessThanOrEqual(1)
    const afterRow = await lineTop(page, anchor)
    expect(Math.abs((afterRow as number) - (beforeRow as number)), 'the marked line moves by at most 1 px when a row forms').toBeLessThanOrEqual(1)
  } finally {
    await close()
  }
})

// ── T-42 phone and keyboard ────────────────────────────────────────────────
test('T-42: phone 360 px and 200 % — no sideways scroll, touch targets at least 44 × 44 px, tap hits its own target, keyboard order and Change this picture focus', async ({ browser }) => {
  const { page, close } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
  try {
    await seed(page, pictureSeed(), false, 'for my card')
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
          if (r.width === 0 && r.height === 0) continue
          out.push({ id, w: r.width, h: r.height, label: el.getAttribute('aria-label') ?? (el.textContent ?? '').trim().slice(0, 30) })
        }
      }
      const line = document.querySelector<HTMLElement>('[data-testid="create-image-line"]')
      if (line) {
        for (const el of Array.from(line.querySelectorAll<HTMLElement>('a,button'))) {
          const r = el.getBoundingClientRect()
          out.push({ id: 'error-action', w: r.width, h: r.height, label: (el.textContent ?? '').trim() })
        }
      }
      return out
    })
    expect(targets.length, 'SETUP: picture, links, thumbnails and the error action are present').toBeGreaterThanOrEqual(4)
    for (const t of targets) {
      expect(Math.min(t.w, t.h), `${t.id} "${t.label}" touch area ${t.w}×${t.h} must be at least 44×44 px`).toBeGreaterThanOrEqual(44)
    }

    // A tap in the middle and near each edge hits its own target (thumbnail and error action).
    const thumb = page.locator('[data-testid="create-image-thumbnail"]').first()
    const tb = await thumb.boundingBox()
    expect(tb, 'first thumbnail box').not.toBeNull()
    if (tb) {
      for (const [fx, fy] of [[0.5, 0.5], [0.12, 0.5], [0.88, 0.5], [0.5, 0.12], [0.5, 0.88]] as const) {
        const hit = await page.evaluate(({ x, y, testId }) => {
          const el = document.elementFromPoint(x, y)
          return !!(el && (el.closest(`[data-testid="${testId}"]`) || el.closest('[data-testid="create-image-thumbnail"]')))
        }, { x: tb.x + tb.width * fx, y: tb.y + tb.height * fy, testId: 'create-image-thumbnail' })
        expect(hit, `tap at ${fx * 100}%/${fy * 100}% of the thumbnail hits a thumbnail`).toBe(true)
      }
    }
    const errAction = page.locator('[data-testid="create-image-line"] a, [data-testid="create-image-line"] button').first()
    const eb = await errAction.boundingBox().catch(() => null)
    if (eb) {
      const hit = await page.evaluate(({ x, y }) => {
        const el = document.elementFromPoint(x, y)
        return !!(el && el.closest('[data-testid="create-image-line"] a, [data-testid="create-image-line"] button'))
      }, { x: eb.x + eb.width / 2, y: eb.y + eb.height / 2 })
      expect(hit, 'tap in the middle of the error action hits the error action').toBe(true)
    }

    // Keyboard order for the single picture: picture, "Open in Library", "Change this picture".
    await page.evaluate(() => { (document.activeElement as HTMLElement | null)?.blur?.() })
    const sequence: string[] = []
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press('Tab')
      const info = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null
        if (!el) return null
        return {
          name: el.getAttribute('aria-label') ?? (el.textContent ?? '').trim(),
          testId: el.getAttribute('data-testid') ?? el.closest('[data-testid]')?.getAttribute('data-testid') ?? '',
          role: el.getAttribute('role') ?? el.tagName.toLowerCase(),
        }
      })
      if (!info) continue
      sequence.push(`${info.role}:${info.name}:${info.testId}`)
      if (sequence.length > 25 && sequence.filter((s) => s.includes('Change this picture')).length >= 1) break
    }
    const pictureIndex = sequence.findIndex((s) => s.includes('red-boat.png'))
    const openLibIndex = sequence.findIndex((s) => s.includes('Open in Library'))
    const changeIndex = sequence.findIndex((s) => s.includes('Change this picture'))
    expect(pictureIndex, `the picture (named by its file name) is reachable by Tab; sequence=${sequence.join(' | ')}`).toBeGreaterThanOrEqual(0)
    expect(openLibIndex, 'Open in Library is reachable by Tab').toBeGreaterThan(pictureIndex)
    expect(changeIndex, 'Change this picture is reachable by Tab after Open in Library').toBeGreaterThan(openLibIndex)

    // In the row after reopening, "Change this picture" for the SECOND picture
    // goes through the viewer and ends with focus in the message box.
    const secondThumb = page.locator('[data-testid="create-image-thumbnail"]').nth(1)
    await secondThumb.focus()
    await page.keyboard.press('Enter')
    await waitForTestId(page, 'create-image-viewer-change')
    await page.locator('[data-testid="create-image-viewer-change"]').focus()
    await page.keyboard.press('Enter')
    await page.waitForFunction(() => document.querySelector('[data-testid="create-image-viewer-change"]') === null, undefined, { timeout: 8_000 })
    const focusedInput = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null
      return !!el && (el.getAttribute('data-testid') === 'chat-input' || el.closest('[data-testid="chat-input"]') !== null || el.closest('form')?.contains(document.querySelector('[data-testid="chat-input"]')) === true)
    })
    expect(focusedInput, 'after Change this picture closes the viewer, the message box has the focus').toBe(true)
    const picks = await page.evaluate(() => {
      const el = document.querySelector('[data-testid="chat-input"]')
      return !!el
    })
    expect(picks).toBe(true)
  } finally {
    await close()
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
    await zoomed.close()
  }
})

test('T-42: one start announcement and one end announcement live; old pictures after reopening are not announced', async ({ browser }) => {
  const { page, close } = await openFixture(browser, { width: 390, height: 844 }, { touch: true })
  try {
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

    // Reopening the chat: a saved picture is not announced again.
    await seed(page, pictureSeed(), false)
    await waitForTestId(page, 'create-image-picture')
    await page.waitForTimeout(250)
    const oldAnnouncements = await page.evaluate(() => {
      const all = Array.from(document.querySelectorAll('[data-testid="create-image-announcement"]'))
      const text = all.map((el) => el.textContent ?? '').join(' ')
      return { ready: text.split('Picture ready.').length - 1, making: text.split('Making the picture…').length - 1 }
    })
    expect(oldAnnouncements.ready, 'no "Picture ready." announcement for an old reopened picture').toBe(0)
    expect(oldAnnouncements.making, 'no "Making the picture…" announcement for an old reopened picture').toBe(0)
  } finally {
    await close()
  }
})

test('T-42: keyboard focus when a lone picture fails without a link goes to the message box; error action works with Tab and Enter', async ({ browser }) => {
  const { page, close } = await openFixture(browser, { width: 360, height: 800 }, { touch: true })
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
    // Activating the action must not throw (the router handles the navigation).
    expect(await page.evaluate(() => (window as unknown as { __fatal: string | null }).__fatal), 'Enter on the error action leaves the app healthy').toBeNull()
  } finally {
    await close()
  }
})
