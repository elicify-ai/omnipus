// Real browser rendering of chat code blocks before and after react-shiki colours
// them. An update of react-shiki needs the browser tests chat-code-block-keeps-place
// and chat-scroll-settle: the unit tests would not notice a changed order of its
// inner elements.
import { createReadStream } from 'node:fs'
import { mkdtemp } from 'node:fs/promises'
import { createServer, type Server } from 'node:http'
import { tmpdir } from 'node:os'
import { extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Browser, type Page, type TestInfo } from '@playwright/test'
import type { SessionHistoryResponse } from '../../src/lib/api/generated/openapi-types'

const SID = 'reduced-scroll-settle'
const LIST = '[data-testid="virtualized-message-list"]'
const ROW = '[data-history-position]'
const COPY = 'button[aria-label="Copy code to clipboard"]'
const THEME = '**/assets/vitesse-dark-*.js'
const DESKTOP = { width: 1440, height: 900 }
const PHONE = { width: 375, height: 812 }
const PAGE_SIZE = 100
const READER_EDGE_PX = 47
const READER_TOLERANCE_PX = 2
const BLOCK_TOLERANCE_PX = 1
const REST_MS = 2000
const TWELVE_LINES = Array.from({ length: 12 }, (_, line) => `const value${line + 1} = ${line + 1};`).join('\n')
const SINGLE_LINE = 'const clipboardMarker = "one copy";'
const SHAPES = [
  { name: 'twelve short lines', code: TWELVE_LINES },
  { name: 'one line with horizontal scrolling', code: `const wide = "${'0123456789'.repeat(60)}";`, wide: true },
  { name: 'a blank last line', code: 'const last = 1;\n' },
  { name: 'quotes, backslashes and emoji', code: String.raw`const input = "\"quoted\" C:\\Work 🌱";` },
  { name: 'tab indents, an interior blank line and a final line break', code: [
    'function sample() {', '\tif (true) {', '',
    '\t\treturn ' + String.raw`"\"quoted\" C:\\Work";`, '\t}', '}', '',
  ].join('\n') },
  { name: 'one short line', code: SINGLE_LINE },
]

let server: Server | undefined
let origin: string
let buildId: string

test.describe.configure({ retries: 0 })

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const out = await mkdtemp(join(tmpdir(), 'chat-code-block-'))
  buildId = out
  process.env.HARNESS_SCROLL_SETTLE_OUT = out
  process.env.HARNESS_BUILD_ID = buildId
  const { build } = await import('vite')
  await build({
    configFile: fileURLToPath(new URL('./fixtures/chat-scroll-settle-harness/vite.config.ts', import.meta.url)),
    logLevel: 'warn',
  })
  const mime: Record<string, string> = {
    '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript',
    '.css': 'text/css', '.woff': 'font/woff', '.woff2': 'font/woff2', '.svg': 'image/svg+xml',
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
  await new Promise<void>(done => server!.listen(0, '127.0.0.1', done))
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('SETUP: chat fixture did not listen on a TCP port')
  origin = `http://127.0.0.1:${address.port}`
})

test.afterAll(async () => {
  await new Promise<void>(done => server ? server.close(() => done()) : done())
})

const position = (i: number) => `hp1_${String(i).padStart(42, '0')}A`
const savedLine = (i: number) => `Saved chat line ${i}.`
const fenced = (code: string) => `\`\`\`typescript\n${code}\n\`\`\``

function savedPage(start: number, end: number, mode: 'latest' | 'older', codeIndex: number, code: string): SessionHistoryResponse {
  const entries = Array.from({ length: end - start }, (_, offset) => {
    const i = start + offset
    return {
      id: `saved-${i}`, history_position: position(i), type: 'message' as const,
      timestamp: new Date(Date.UTC(2026, 9, 21, 10, i)).toISOString(), agent_id: 'mia',
      role: 'assistant' as const, turn_id: `turn-${i}`,
      content: i === codeIndex ? `${savedLine(i)}\n\n${fenced(code)}` :
        `${savedLine(i)}${i % 5 === 0 && i !== codeIndex + 1 ? '\n\nA second short paragraph.' : ''}`,
    }
  })
  const first = entries[0]!.history_position
  const last = entries.at(-1)!.history_position
  const hasEarlier = start > 0
  const hasLater = mode === 'older'
  return {
    session_id: SID, entries, has_earlier: hasEarlier, has_later: hasLater,
    next_before: hasEarlier ? first : undefined, next_after: hasLater ? last : undefined,
    page_info: {
      mode, limit: PAGE_SIZE, min_rows: 20, row_count: entries.length, source_group_count: entries.length,
      soft_byte_budget: 4 * 1024 * 1024, byte_ceiling: 8 * 1024 * 1024,
      projected_bytes: entries.reduce((bytes, entry) => bytes + Buffer.byteLength(JSON.stringify(entry)), 0),
      byte_budget_exceeded: false, stop_reason: 'end', retention_generation: 'g1',
      context: { spans: [], duplicate_ids: [] }, first_position: first, last_position: last,
    },
  }
}

async function routeSavedPages(page: Page, latest: SessionHistoryResponse, older?: SessionHistoryResponse) {
  let release!: () => void
  const held = new Promise<void>(done => { release = done })
  const beforeCursors: string[] = []
  let delivered = 0
  await page.route(url => url.pathname === `/api/v1/sessions/${SID}/messages`, async route => {
    const cursor = new URL(route.request().url()).searchParams.get('before')
    if (cursor === null) { await route.fulfill({ json: latest }); return }
    beforeCursors.push(cursor)
    if (!older || cursor !== latest.next_before) {
      await route.fulfill({ status: 400, body: 'Unexpected earlier conversation cursor' })
      return
    }
    await held
    await route.fulfill({ json: older })
    delivered++
  })
  return { beforeCursors, release, delivered: () => delivered }
}

async function openChat(page: Page, viewport: { width: number; height: number }) {
  const shape = { rows: ['Sfixture:0:1:0'], h: viewport.height - 100, w: viewport.width, routeHistory: true }
  await page.goto(`${origin}/#${encodeURIComponent(JSON.stringify(shape))}`, { waitUntil: 'domcontentloaded' })
  await page.waitForSelector(`${LIST} [data-index], [data-harness-fatal]`, { state: 'attached' })
  const fatal = page.locator('[data-harness-fatal]')
  if (await fatal.count()) throw new Error(`SETUP: ${await fatal.textContent()}`)
  expect(await page.evaluate(() => window.__buildId), 'SETUP: the browser has this run’s compiled chat fixture').toBe(buildId)
}

async function placeReader(page: Page, codePosition: string, initialIndex: number) {
  await page.evaluate(({ list, sid }) => {
    window.__store.getState().enterHistoryReading(sid)
    const scroller = document.querySelector<HTMLElement>(list)!
    // Start near the known row without depending on an estimated row height.
    scroller.scrollTop = 0
  }, { list: LIST, sid: SID })
  await expect.poll(async () => page.evaluate(({ list, row, codePosition, initialIndex, edge }) => {
    const scroller = document.querySelector<HTMLElement>(list)!
    const rows = [...scroller.querySelectorAll<HTMLElement>(`[data-index]${row}`)]
    const code = rows.find(element => element.dataset.historyPosition === codePosition)
    if (!code) {
      const middle = rows[Math.floor(rows.length / 2)]
      if (middle) scroller.scrollTop += Math.sign(initialIndex - Number(middle.dataset.index)) * scroller.clientHeight / 2
      return 'row not drawn'
    }
    if (!code.querySelector('pre.shiki')) return 'code still colouring'
    const offset = code.getBoundingClientRect().bottom - scroller.getBoundingClientRect().top
    if (Math.abs(offset - edge) > 1) {
      scroller.scrollTop += offset - edge
      return `positioning row: ${offset.toFixed(2)} px remain`
    }
    return 'positioned'
  }, { list: LIST, row: ROW, codePosition, initialIndex, edge: READER_EDGE_PX }), {
    message: 'SETUP: position the already-coloured code row with its last 47 px at the top of the chat',
  }).toBe('positioned')
}

async function watchReader(page: Page, codePosition: string, linePosition: string, lineText: string) {
  await page.evaluate(({ list, row, codePosition, linePosition, lineText, restMs }) => {
    const scroller = document.querySelector<HTMLElement>(list)!
    const findRow = (pos: string) => scroller.querySelector<HTMLElement>(`${row}[data-history-position="${pos}"]`)
    const getCode = () => findRow(codePosition)
    const original = getCode()
    const originalPre = original?.querySelector('pre.shiki')
    const observed = { redrawn: false, pending: false }
    const snapshot = () => {
      const top = scroller.getBoundingClientRect().top
      const drawn = [...scroller.querySelectorAll<HTMLElement>(`[data-index]${row}`)]
      const first = drawn.find(el => el.getBoundingClientRect().bottom > top + 1)?.dataset.historyPosition ?? null
      const code = getCode()
      const line = [...(findRow(linePosition)?.querySelectorAll('p') ?? [])].find(el => el.textContent === lineText)
      return {
        reading: {
          first, codeTop: code ? code.getBoundingClientRect().top - top : null,
          codeBottom: code ? code.getBoundingClientRect().bottom - top : null,
          highlighted: !!code?.querySelector('pre.shiki'), lineTop: line ? line.getBoundingClientRect().top - top : null,
          lineBottom: line ? line.getBoundingClientRect().bottom - top : null,
          viewport: scroller.clientHeight, scrollTop: scroller.scrollTop, scrollHeight: scroller.scrollHeight,
        },
        layout: drawn.map(el => `${el.dataset.historyPosition}:${el.getBoundingClientRect().height}:${el.getBoundingClientRect().top - top}`).join('|'),
      }
    }
    let released = false
    const trackRedraw = () => {
      if (!released) return
      const code = getCode()
      const highlighted = code?.querySelector('pre.shiki')
      observed.redrawn ||= !!code && (code !== original || (!!highlighted && highlighted !== originalPre))
      observed.pending ||= !!code && !highlighted
    }
    new MutationObserver(trackRedraw).observe(scroller, { childList: true, subtree: true })
    let previous = ''
    let stableSince = performance.now()
    let frames = 0
    const tick = (now: number) => {
      trackRedraw()
      const geometry = JSON.stringify(snapshot())
      if (geometry !== previous) { previous = geometry; stableSince = now; frames = 0 }
      frames++
      requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
    Reflect.set(window, '__codeReaderProbe', {
      read: () => {
        const { reading } = snapshot()
        const rest = performance.now() - stableSince
        return { ...reading, ...observed, rest, frames, still: rest >= restMs && frames > 1 }
      },
      markRelease: () => { released = true; stableSince = performance.now(); frames = 0 },
    })
  }, { list: LIST, row: ROW, codePosition, linePosition, lineText, restMs: REST_MS })
}

type ReaderReading = {
  first: string | null; codeTop: number | null; codeBottom: number | null; highlighted: boolean;
  lineTop: number | null; lineBottom: number | null; viewport: number; scrollTop: number;
  scrollHeight: number; redrawn: boolean; pending: boolean; still: boolean; rest: number; frames: number;
}

async function readerAtRest(page: Page, phase: string): Promise<ReaderReading> {
  const read = () => page.evaluate((): ReaderReading => Reflect.get(window, '__codeReaderProbe').read())
  await expect.poll(async () => (await read()).still, { timeout: 20_000,
    message: `SETUP: ${phase} must show two seconds of unchanged list geometry over real frames`,
  }).toBe(true)
  return read()
}

for (const viewport of [DESKTOP, PHONE]) {
  test(`older messages leave the visible line in place at ${viewport.width} px`, async ({ browser }) => {
    test.setTimeout(80_000)
    const context = await browser.newContext({ viewport })
    const page = await context.newPage()
    // Earlier records are not loaded at first. The code row sits well inside the
    // latest page, with many newer messages below it and one short line next.
    const olderCount = 24
    const codeOffset = 16
    const codeIndex = olderCount + codeOffset
    const latest = savedPage(olderCount, olderCount + PAGE_SIZE, 'latest', codeIndex, TWELVE_LINES)
    const older = savedPage(0, olderCount, 'older', codeIndex, TWELVE_LINES)
    const gate = await routeSavedPages(page, latest, older)
    try {
      await openChat(page, viewport)
      await placeReader(page, position(codeIndex), codeOffset)
      // Wheel positioning can trigger prefetch on its own. If the test's chosen
      // reading position is outside that band, ask through the same load action.
      if (gate.beforeCursors.length === 0) {
        await page.evaluate(sid => { void window.__store.getState().loadOlderHistory(sid, { limit: 100, min_rows: 20 }) }, SID)
      }
      await expect.poll(() => gate.beforeCursors, { message: 'SETUP: hold the request for records immediately before the latest page' })
        .toEqual([position(olderCount)])
      await watchReader(page, position(codeIndex), position(codeIndex + 1), savedLine(codeIndex + 1))
      const before = await readerAtRest(page, 'while the older page is held')
      expect(gate.delivered(), 'SETUP: no earlier records have been released while the reader is at rest').toBe(0)
      expect(await page.evaluate(() => {
        const history = window.__store.getState().history
        return [history.viewMode, history.requests.older.status, history.readerPositions.length]
      }), 'SETUP: the reader is historical, with one older request pending and only the latest page loaded').toEqual(['historical', 'loading', PAGE_SIZE])
      expect(before.first, 'SETUP: the code message is the topmost visible row').toBe(position(codeIndex))
      expect(before.codeTop, 'SETUP: the start of the coloured code message is above the viewport').toBeLessThan(0)
      expect(Math.abs((before.codeBottom ?? Infinity) - READER_EDGE_PX), 'SETUP: only the last 47 px of the coloured row are visible').toBeLessThanOrEqual(1)
      expect(before.highlighted, 'SETUP: the code block is already fully coloured at rest').toBe(true)
      expect(before.lineTop ?? -1, 'SETUP: the short line below the code is visible').toBeGreaterThan(READER_EDGE_PX)
      expect(before.lineBottom ?? Infinity, 'SETUP: the short line is fully within the list').toBeLessThanOrEqual(before.viewport)

      await page.evaluate(() => Reflect.get(window, '__codeReaderProbe').markRelease())
      gate.release()
      await expect.poll(() => gate.delivered(), { message: 'SETUP: exactly one held older page was delivered' }).toBe(1)
      await expect.poll(() => page.evaluate(() => {
        const history = window.__store.getState().history
        return { status: history.requests.older.status, positions: history.readerPositions }
      }), { message: 'SETUP: the real history store accepted the new older records, in order' }).toEqual({
        status: 'idle', positions: [...older.entries, ...latest.entries].map(entry => entry.history_position),
      })
      const after = await readerAtRest(page, 'after the older records land')
      console.log(`older page ${viewport.width}px: ${JSON.stringify({ before, after })}`)
      expect(after.redrawn || after.pending, 'SETUP: the top code message neither drew anew nor awaited colouring after release').toBe(true)
      expect(after.lineTop, 'the same line is still drawn after older messages arrive').not.toBeNull()
      const delta = after.lineTop! - before.lineTop!
      expect(Math.abs(delta), `the visible line stays within 2 px: ${before.lineTop!.toFixed(2)} → ${after.lineTop!.toFixed(2)} px (shift ${delta.toFixed(2)} px)`)
        .toBeLessThanOrEqual(READER_TOLERANCE_PX)
    } finally {
      gate.release()
      await context.close()
    }
  })
}

type BlockFrame = {
  height: number; coloured: boolean; text: string; paintedText: string; horizontalScroll: boolean;
  visible: boolean; visibility: string; generatedCharacters: number;
}

async function watchBlockBeforeNavigation(page: Page) {
  await page.addInitScript(({ list, copy }) => {
    const frames: BlockFrame[] = []
    Reflect.set(window, '__codeBlockFrames', frames)
    // CSSOM serializes generated text as a quoted CSS string, not JSON.
    const cssText = (content: string) => {
      if (!content.startsWith('"') || !content.endsWith('"')) return ''
      return content.slice(1, -1).replace(/\\(?:([0-9a-f]{1,6})[\t\n\f\r ]?|(\r\n|[\n\f\r])|(.))/gi,
        (_match, hex: string | undefined, continuation: string | undefined, literal: string | undefined) =>
          hex ? String.fromCodePoint(Number.parseInt(hex, 16)) : continuation ? '' : literal ?? '')
    }
    const visible = (css: CSSStyleDeclaration) =>
      css.display !== 'none' && css.visibility === 'visible' && Number(css.opacity) !== 0 && css.color !== 'rgba(0, 0, 0, 0)'
    const tick = () => {
      const button = document.querySelector(`${list} ${copy}`)
      const header = button?.parentElement
      const block = header?.parentElement
      if (block && header) {
        const walker = document.createTreeWalker(block, NodeFilter.SHOW_TEXT)
        let text = '', paintedText = ''
        for (let node = walker.nextNode(); node; node = walker.nextNode()) {
          if (header.contains(node) || node.parentElement?.closest('[data-slot="language-label"]')) continue
          const source = node.textContent ?? ''
          text += source
          let painted = true
          for (let el = node.parentElement; el; el = el.parentElement) {
            if (!visible(getComputedStyle(el))) { painted = false; break }
            if (el === block) break
          }
          if (painted) {
            const range = document.createRange()
            range.selectNodeContents(node)
            if ([...range.getClientRects()].some(rect => rect.width > 0 && rect.height > 0)) paintedText += source
          }
        }
        const body = block.querySelector('[data-testid="shiki-container"]')
        const generated = body && getComputedStyle(body, '::before')
        const generatedText = generated ? cssText(generated.content) : ''
        if (body && generated && body.getBoundingClientRect().height > 0 && visible(getComputedStyle(body)) && visible(generated)) {
          paintedText = generatedText + paintedText
        }
        const horizontalScroll = [...block.querySelectorAll<HTMLElement>('*')].some(el =>
          /^(auto|scroll)$/.test(getComputedStyle(el).overflowX) && el.clientWidth > 0 && el.scrollWidth > el.clientWidth)
        const bounds = block.getBoundingClientRect()
        const view = block.closest(list)!.getBoundingClientRect()
        const css = getComputedStyle(block)
        const onScreen = css.visibility === 'visible' && Number(css.opacity) !== 0
          && bounds.width > 0 && bounds.bottom > Math.max(0, view.top) && bounds.top < Math.min(innerHeight, view.bottom)
        const sample: BlockFrame = {
          height: bounds.height, coloured: !!block.querySelector('pre.shiki'), text, paintedText, horizontalScroll,
          visible: onScreen, visibility: css.visibility, generatedCharacters: generatedText.length,
        }
        // Include hidden frames for the height measurement, not for what is readable.
        if (sample.height > 0) frames.push(sample)
      }
      requestAnimationFrame(tick)
    }
    requestAnimationFrame(tick)
  }, { list: LIST, copy: COPY })
}

const blockFrames = (page: Page) => page.evaluate((): BlockFrame[] => Reflect.get(window, '__codeBlockFrames'))

function logPendingFrames(frames: BlockFrame[], phase: string) {
  const pending = frames.filter(frame => !frame.coloured)
  const onScreen = pending.filter(frame => frame.visible)
  console.log(`${phase}: ${pending.length - onScreen.length} hidden pending frames, ${onScreen.length} visible pending frames`)
  for (const [index, frame] of pending.entries()) {
    console.log(`${phase} pending frame ${index + 1}: visibility=${frame.visibility}, visible=${frame.visible}, height=${frame.height.toFixed(2)}, generated=${frame.generatedCharacters}, painted=${frame.paintedText.length}`)
  }
  return onScreen
}

function expectPendingSource(frames: BlockFrame[], source: string, phase: string, normalize = (text: string) => text) {
  const visible = logPendingFrames(frames, phase)
  expect.soft(visible.length, `SETUP: ${phase} must include a visible frame before colouring`).toBeGreaterThan(0)
  const expected = normalize(source)
  const displayed = visible.map(frame => {
    const text = normalize(frame.paintedText)
    // Permit only the closing fence's one separator, not missing code or an
    // extra copy. The first visible frame and all later pending frames count.
    return text === `${expected}\n` ? text.slice(0, -1) : text
  })
  expect.soft(displayed, `${phase}: every visible pending frame shows the original code`)
    .toEqual(visible.map(() => expected))
}

async function waitForVisiblePendingCode(page: Page, phase: string) {
  await expect.poll(async () => (await blockFrames(page)).some(frame => frame.visible && !frame.coloured), {
    message: `SETUP: ${phase} must render a visible pending frame`,
  }).toBe(true)
}

async function checkPendingWithThemeHeld(page: Page, source: string, phase: string) {
  let release!: () => void
  const held = new Promise<void>(done => { release = done })
  try {
    let themeRequests = 0
    await page.route(THEME, async route => { themeRequests++; await held; await route.continue() })
    await watchBlockBeforeNavigation(page)
    await routeSavedPages(page, savedPage(0, 1, 'latest', 0, source))
    await openChat(page, DESKTOP)
    await expect.poll(() => themeRequests, { message: `SETUP: ${phase} holds the real colouring asset` }).toBe(1)
    await waitForVisiblePendingCode(page, phase)
    release()
    await lastColouredFrame(page)
    expectPendingSource(await blockFrames(page), source, phase)
  } finally {
    release()
  }
}

async function lastColouredFrame(page: Page) {
  await page.evaluate(() => document.fonts.ready.then(() => undefined))
  await expect.poll(async () => {
    const last = (await blockFrames(page)).slice(-3)
    return last.length === 3 && last.every(frame => frame.coloured && frame.height === last[0]!.height)
  }, { message: 'SETUP: real syntax colouring completed and its height stabilized across frames' }).toBe(true)
  return (await blockFrames(page)).at(-1)!
}

test('a fenced code block is readable and keeps its first-frame height when coloured', async ({ browser }) => {
  test.setTimeout(100_000)
  for (const shape of SHAPES) {
    await test.step(shape.name, async () => {
      const context = await browser.newContext({ viewport: DESKTOP })
      try {
        const page = await context.newPage()
        await watchBlockBeforeNavigation(page)
        await routeSavedPages(page, savedPage(0, 1, 'latest', 0, shape.code))
        // No asset interception here: these are natural first frames and real colouring.
        await openChat(page, DESKTOP)
        const last = await lastColouredFrame(page)
        const frames = await blockFrames(page)
        const first = frames[0]!
        console.log(`${shape.name}: ${first.height.toFixed(2)} px → ${last.height.toFixed(2)} px, ${frames.filter(frame => !frame.coloured).length} pending frames`)
        expect.soft(first.coloured, `SETUP: ${shape.name} must be observed before any colouring, not measured twice after completion`).toBe(false)
        expect.soft(Math.abs(first.height - last.height), `${shape.name}: ${first.height.toFixed(2)} px on the first frame and ${last.height.toFixed(2)} px after colouring`)
          .toBeLessThanOrEqual(BLOCK_TOLERANCE_PX)
        if (shape.wide) expect.soft(last.horizontalScroll, 'the wide line has a real horizontal scrolling area after colouring').toBe(true)
        if (frames.some(frame => frame.visible && !frame.coloured)) {
          expectPendingSource(frames, shape.code, shape.name)
        } else {
          // Colour finished under the opening cover. Keep the unmodified
          // natural-height receipt and separately exercise visible plain code
          // with the real asset held until the cover has lifted.
          logPendingFrames(frames, `${shape.name} (natural height run)`)
          await page.close()
          await checkPendingWithThemeHeld(await context.newPage(), shape.code, `${shape.name} (held theme)`)
        }
      } catch (error) {
        expect.soft(error, `SETUP: ${shape.name} could not reach measurement`).toBeUndefined()
      } finally {
        await context.close()
      }
    })
  }
})

async function expectClipboard(page: Page, phase: string, expected = SINGLE_LINE) {
  const baseline = 'clipboard test control'
  await page.evaluate(text => navigator.clipboard.writeText(text), baseline)
  await page.getByRole('button', { name: 'Copy code to clipboard', exact: true }).click()
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText()), { message: `Copy ${phase} gives exactly one copy of the original source` })
    .toBe(expected)
}

test('code can be read and copied before and after colouring', async ({ browser }, info) => {
  const context = await browser.newContext({ viewport: DESKTOP })
  let release!: () => void
  const pending = new Promise<void>(done => { release = done })
  try {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
    const page = await context.newPage()
    let requested = 0
    await page.route(THEME, async route => { requested++; await pending; await route.continue() })
    await watchBlockBeforeNavigation(page)
    await routeSavedPages(page, savedPage(0, 1, 'latest', 0, SINGLE_LINE))
    await openChat(page, DESKTOP)
    await expect.poll(() => requested, { message: 'SETUP: the browser is waiting for the real colouring asset' }).toBe(1)
    await waitForVisiblePendingCode(page, 'Copy before colouring')
    const first = (await blockFrames(page))[0]!
    expect(first.coloured, 'SETUP: the first block frame is not yet coloured').toBe(false)
    const block = page.locator(`${LIST} ${COPY}`).locator('../..')
    const screenshot = info.outputPath('code-before-colouring.png')
    await block.screenshot({ path: screenshot })
    await info.attach('code-before-colouring', { path: screenshot, contentType: 'image/png' })
    await expectClipboard(page, 'while colouring is pending')
    console.log('Copy while colouring is pending returned exactly the source')
    release()
    const last = await lastColouredFrame(page)
    expectPendingSource(await blockFrames(page), SINGLE_LINE, 'Copy before colouring')
    expect.soft(Math.abs(last.height - first.height), 'the first block frame has the same height as the coloured block').toBeLessThanOrEqual(BLOCK_TOLERANCE_PX)
    expect.soft(last.text.trimEnd(), 'after colouring there is exactly one copy of the source in the block').toBe(SINGLE_LINE)
    expect.soft(last.paintedText.trimEnd(), 'after colouring exactly one copy of the source is painted').toBe(SINGLE_LINE)
    console.log(`After colouring, DOM and painted source each match once: ${last.text.trimEnd() === SINGLE_LINE && last.paintedText.trimEnd() === SINGLE_LINE}`)
    await expectClipboard(page, 'after colouring')
    console.log('Copy after colouring returned exactly the source')
  } finally {
    release()
    await context.close()
  }
})

test('code remains readable and copyable when the colouring asset cannot load', async ({ browser }, info) => {
  const context = await browser.newContext({ viewport: DESKTOP })
  try {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
    const page = await context.newPage()
    const failed = page.waitForEvent('requestfailed', { predicate: req => /\/assets\/vitesse-dark-[^/]+\.js$/.test(req.url()) })
    await page.route(THEME, route => route.abort('failed'))
    await watchBlockBeforeNavigation(page)
    await routeSavedPages(page, savedPage(0, 1, 'latest', 0, SINGLE_LINE))
    await openChat(page, DESKTOP)
    const request = await failed
    expect(request.failure()?.errorText, 'SETUP: the real colouring asset failed at the browser transport').toBe('net::ERR_FAILED')
    await expect.poll(async () => (await blockFrames(page)).filter(frame => frame.visible && !frame.coloured).length, {
      message: 'SETUP: the failed-asset block is visible across several uncoloured frames',
    }).toBeGreaterThan(2)
    const block = page.locator(`${LIST} ${COPY}`).locator('../..')
    const screenshot = info.outputPath('code-with-colouring-unavailable.png')
    await block.screenshot({ path: screenshot })
    await info.attach('code-with-colouring-unavailable', { path: screenshot, contentType: 'image/png' })
    await expectClipboard(page, 'after colouring failed')
    console.log('Copy after colouring failed returned exactly the source')
    const frames = await blockFrames(page)
    const [first, last] = [frames[0]!, frames.at(-1)!]
    expect.soft(last.coloured, 'SETUP: the aborted asset never yielded coloured code').toBe(false)
    expectPendingSource(frames, SINGLE_LINE, 'after the colouring asset failed')
    expect.soft(Math.abs(last.height - first.height), 'failure to colour does not change the block height').toBeLessThanOrEqual(BLOCK_TOLERANCE_PX)
  } finally {
    await context.close()
  }
})

async function readAndCopySpecialCode(browser: Browser, info: TestInfo, source: string) {
  const context = await browser.newContext({ viewport: DESKTOP })
  let release!: () => void
  const held = new Promise<void>(done => { release = done })
  try {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin })
    const page = await context.newPage()
    let themeRequests = 0
    await page.route(THEME, async route => { themeRequests++; await held; await route.continue() })
    await watchBlockBeforeNavigation(page)
    await routeSavedPages(page, savedPage(0, 1, 'latest', 0, source))
    await openChat(page, DESKTOP)
    await expect.poll(() => themeRequests, { message: 'SETUP: hold the real theme asset while inspecting plain code' }).toBe(1)
    await waitForVisiblePendingCode(page, 'special characters before colouring')
    const first = (await blockFrames(page))[0]!
    expect(first.coloured, 'SETUP: the first block frame is not yet coloured').toBe(false)
    const block = page.locator(`${LIST} ${COPY}`).locator('../..')
    const screenshot = info.outputPath('special-characters-before-colouring.png')
    await block.screenshot({ path: screenshot })
    await info.attach('special-characters-before-colouring', { path: screenshot, contentType: 'image/png' })
    await expectClipboard(page, 'while special characters await colouring', source)
    release()
    const last = await lastColouredFrame(page)
    await expectClipboard(page, 'after special characters are coloured', source)
    return { first, last, pendingFrames: await blockFrames(page) }
  } finally {
    release()
    await context.close()
  }
}

test('special characters and CRLF stay exact without changing the coloured code height', async ({ browser }, info) => {
  // The separators are literal fenced-source characters, not Markdown escapes.
  const source = [
    String.raw`const message = "say \"hello\"";`, '\r\n',
    'note ends with a backslash\\', '\n',
    '\t{ literal </style>; 🌱 }',
  ].join('')
  const { first, last, pendingFrames } = await readAndCopySpecialCode(browser, info, source)
  // CRLF and LF each describe one displayed line break. The separate Copy
  // assertions require the original clipboard bytes, including CRLF.
  const normalize = (text: string) => text.replace(/\r\n/g, '\n')
  const displayed = normalize(source)
  expectPendingSource(pendingFrames, source, 'special characters and CRLF', normalize)
  const coloured = normalize(last.text)
  expect.soft(coloured === `${displayed}\n` ? coloured.slice(0, -1) : coloured,
    'the coloured block contains the exact source at its original displayed line breaks').toBe(displayed)
  expect.soft(Math.abs(last.height - first.height), `special characters keep the same height: ${first.height.toFixed(2)} → ${last.height.toFixed(2)} px`)
    .toBeLessThanOrEqual(BLOCK_TOLERANCE_PX)
})

test('lone CR and form feed preserve readable characters and exact Copy without changing the coloured code height', async ({ browser }, info) => {
  const source = 'before lone CR\rafter lone CR\nbefore form feed\fafter form feed'
  const { first, last, pendingFrames } = await readAndCopySpecialCode(browser, info, source)
  // Line placement for these two separators is not part of this test. All
  // other characters must appear exactly once, in order, and Copy stays exact.
  const withoutSeparators = (text: string) => text.replace(/[\r\n\f]/g, '')
  expectPendingSource(pendingFrames, source, 'lone CR and form feed', withoutSeparators)
  expect.soft(withoutSeparators(last.text), 'every non-separator character remains after colouring').toBe(withoutSeparators(source))
  expect.soft(Math.abs(last.height - first.height), `lone CR and form feed keep the same height: ${first.height.toFixed(2)} → ${last.height.toFixed(2)} px`)
    .toBeLessThanOrEqual(BLOCK_TOLERANCE_PX)
})
