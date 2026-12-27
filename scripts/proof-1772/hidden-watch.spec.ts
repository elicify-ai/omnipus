// A copy of tests/e2e/chat-hidden-measurement.spec.ts that also writes down what
// a person sees: every drawn frame for 5 seconds after showing, then after one
// small scroll. It only reports; the demands are those of the original.
// Hiding a chat panel must not turn zero-height layout into permanent row sizes.
// Real list/store/virtualizer; synthetic saved pages and physical CSS heights only.
import { test, expect, type Page } from '@playwright/test'
import type http from 'node:http'
import type { useChatStore } from '@/store/chat'

declare global {
  interface Window {
    __store: typeof useChatStore
    __buildId: string
  }
}

const LIST = '[data-testid="virtualized-message-list"]'
const SID = 'reduced-scroll-settle'
let server: http.Server | undefined
let harnessUrl = ''
let buildId = ''

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const http = await import('node:http')
  const fs = await import('node:fs')
  const { fileURLToPath } = await import('node:url')
  const outDir = path.join(os.tmpdir(), `harness-hidden-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`)
  process.env.HARNESS_SCROLL_SETTLE_OUT = outDir
  buildId = `hidden-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  process.env.HARNESS_BUILD_ID = buildId
  const { build } = await import('vite')
  await build({ configFile: path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'tests', 'e2e', 'fixtures', 'chat-scroll-settle-harness', 'vite.config.ts'), logLevel: 'warn' })
  const types: Record<string, string> = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.map': 'application/json', '.json': 'application/json', '.woff': 'font/woff', '.woff2': 'font/woff2', '.svg': 'image/svg+xml' }
  server = http.createServer((request, response) => {
    const urlPath = decodeURIComponent((request.url || '/').split('?')[0])
    const file = urlPath === '/' ? path.join(outDir, 'index.html') : path.join(outDir, urlPath)
    if (!file.startsWith(outDir)) { response.writeHead(403); response.end(); return }
    fs.readFile(file, (error, data) => {
      if (error) { response.writeHead(404); response.end(); return }
      response.writeHead(200, { 'Content-Type': types[path.extname(file).toLowerCase()] || 'application/octet-stream' })
      response.end(data)
    })
  })
  await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('hidden-chat harness did not listen on a TCP port')
  harnessUrl = `http://127.0.0.1:${address.port}/`
})

test.afterAll(async () => {
  await new Promise<void>(resolve => server ? server.close(() => resolve()) : resolve())
})

type HiddenMount = { position: string; index: string; height: number }
type HideMethod = 'older page' | 'far upward jump'
type SavedReader = { position: string; lineTop: number; scrollTop: number }
type HiddenDrive = {
  method: HideMethod
  gesture: { before: number; after: number } | null
  pendingStatus: string
  beforeSources: number
  afterSources: number
  afterRequest: { status: string; error: string | null }
  hiddenDisplay: string
  mountControl: HiddenMount[]
  mounts: HiddenMount[]
  newPositions: string[]
  heldPosition: string
  heldLineTop: number
  initialDistanceToEnd: number
  mode: string
}

async function hideDuringDraw(page: Page, method: HideMethod): Promise<HiddenDrive> {
  return page.evaluate(async ({ sel, sid, method }) => {
    const list = document.querySelector<HTMLElement>(sel)!
    const panel = list.parentElement!
    const existing = new Set([...list.querySelectorAll<HTMLElement>('[data-history-position]')].map(row => row.dataset.historyPosition!))
    const beforeSources = window.__store.getState().history.readerPositions.length
    let gesture: { before: number; after: number } | null = null
    if (method === 'far upward jump') {
      window.__store.getState().enterHistoryReading(sid)
      const before = list.scrollTop
      list.scrollTop = before - 800
      gesture = { before, after: list.scrollTop }
    }
    // In the jump case this is still the same task as the scroll: capture an
    // already drawn overscan paragraph at its intended position, then hide
    // before the next frame can draw the newly requested neighbourhood.
    const listTop = list.getBoundingClientRect().top
    const visibleParagraphs = [...list.querySelectorAll<HTMLElement>('[data-history-position] p')]
      .filter(paragraph => { const rect = paragraph.getBoundingClientRect(); return rect.top >= listTop && rect.bottom <= listTop + list.clientHeight })
      .sort((a, b) => Math.abs(a.getBoundingClientRect().top - listTop - list.clientHeight / 2) - Math.abs(b.getBoundingClientRect().top - listTop - list.clientHeight / 2))
    const held = visibleParagraphs[0]
    if (!held) throw new Error('hidden-chat setup has no visible paragraph to hold after the intended gesture')
    const reader: SavedReader = {
      position: held.closest<HTMLElement>('[data-history-position]')!.dataset.historyPosition!,
      lineTop: held.getBoundingClientRect().top - listTop,
      scrollTop: list.scrollTop,
    }
    const initialDistanceToEnd = list.scrollHeight - reader.scrollTop - list.clientHeight
    const collect = (records: MutationRecord[], target: HiddenMount[]) => {
      for (const record of records) for (const node of record.addedNodes) {
        if (!(node instanceof HTMLElement)) continue
        const rows = [...(node.matches('[data-index]') ? [node] : []), ...node.querySelectorAll<HTMLElement>('[data-index]')]
        for (const row of rows) target.push({ position: row.dataset.historyPosition ?? '', index: row.dataset.index!, height: row.getBoundingClientRect().height })
      }
    }
    const mountControl: HiddenMount[] = []
    const mounts: HiddenMount[] = []
    const control = document.createElement('div')
    const observer = new MutationObserver(records => collect(records, mounts))
    observer.observe(control, { childList: true, subtree: true })
    const controlRow = document.createElement('div')
    controlRow.dataset.index = 'control'
    controlRow.dataset.historyPosition = 'control'
    control.append(controlRow)
    collect(observer.takeRecords(), mountControl)
    observer.disconnect()
    const previousDisplay = panel.style.display
    panel.style.display = 'none'
    observer.observe(list, { childList: true, subtree: true })
    const pending = method === 'older page' ? window.__store.getState().loadOlderHistory(sid, { limit: 100, min_rows: 20 }) : null
    const pendingStatus = window.__store.getState().history.requests.older.status
    if (pending) await pending
    await new Promise(resolve => setTimeout(resolve, 100))
    collect(observer.takeRecords(), mounts)
    observer.disconnect()
    const after = window.__store.getState()
    const hiddenDisplay = getComputedStyle(panel).display
    const newPositions = [...new Set(mounts.filter(row => row.height === 0 && row.position && !existing.has(row.position)).map(row => row.position))]
    Object.defineProperty(window, '__hiddenChatPanel', { value: { panel, previousDisplay, heldPosition: reader.position, heldLineTop: reader.lineTop } })
    return { method, gesture, pendingStatus, beforeSources, afterSources: after.history.readerPositions.length, afterRequest: { status: after.history.requests.older.status, error: after.history.requests.older.error }, hiddenDisplay, mountControl, mounts, newPositions, heldPosition: reader.position, heldLineTop: reader.lineTop, initialDistanceToEnd, mode: after.history.viewMode }
  }, { sel: LIST, sid: SID, method })
}

type VisibleRow = { index: number; height: number; cssHeight: string; top: number; bottom: number }
type View = { elapsed: number; rows: VisibleRow[]; gaps: number[]; covered: number; expected: number; contentBand: number; viewport: number; paddingTop: number; paddingBottom: number; atTop: boolean; atEnd: boolean; distanceToEnd: number; heldLineTop: number | null; connected: boolean }
type Rest = { instrument: { childList: number; attributes: number; characterData: number }; mutations: { childList: number; attributes: number; characterData: number }; started: number; ended: number; frames: number; positionChanges: number; maxScrollDrift: number; maxRowDrift: number; rangeChanges: number; view: View; final: View }

async function showAndObserve(page: Page): Promise<Rest> {
  return page.evaluate(sel => new Promise<Rest>(resolve => {
    const saved = Reflect.get(window, '__hiddenChatPanel') as { panel: HTMLElement; previousDisplay: string; heldPosition: string; heldLineTop: number }
    const list = document.querySelector<HTMLElement>(sel)!
    const panel = saved.panel
    type Counts = { childList: number; attributes: number; characterData: number }
    const options = { childList: true, attributes: true, characterData: true, subtree: true }
    const instrument: Counts = { childList: 0, attributes: 0, characterData: 0 }
    const mutations: Counts = { childList: 0, attributes: 0, characterData: 0 }
    let counts = instrument
    const count = (records: MutationRecord[]) => { for (const record of records) counts[record.type]++ }
    const observer = new MutationObserver(count)
    const control = document.createElement('div')
    observer.observe(control, options)
    const text = document.createTextNode('before')
    control.append(text)
    control.setAttribute('data-control', 'after')
    text.data = 'after'
    count(observer.takeRecords())
    observer.disconnect()
    const shownAt = performance.now()
    panel.style.display = saved.previousDisplay
    const seen: string[] = []
    const totals = { frames: 0, short: 0 }
    Object.assign(window, { __seen: seen, __totals: totals })
    const watch = () => {
      const now = view()
      totals.frames++
      if (now.covered < now.expected - 1) totals.short++
      const line = `covered ${now.covered.toFixed(1)} of ${now.expected} px, ${now.distanceToEnd.toFixed(1)} px from the end, rows ${now.rows[0]?.index}-${now.rows.at(-1)?.index} drawn, text at ${now.heldLineTop === null ? 'not drawn' : now.heldLineTop.toFixed(1) + ' px'}`
      if (!seen.at(-1)?.endsWith(line)) seen.push(`${now.elapsed.toFixed(0)} ms: ${line}`)
      requestAnimationFrame(watch)
    }
    requestAnimationFrame(watch)
    const view = (): View => {
      const rect = list.getBoundingClientRect()
      const canvas = list.querySelector<HTMLElement>('[data-history-content]')!
      const content = canvas.getBoundingClientRect()
      const top = Math.max(rect.top, content.top)
      const bottom = Math.min(rect.top + list.clientHeight, content.bottom)
      const rows = [...list.querySelectorAll<HTMLElement>('[data-index]')].map(row => {
        const box = row.getBoundingClientRect()
        return { index: Number(row.dataset.index), height: box.height, cssHeight: getComputedStyle(row).height, top: box.top - rect.top, bottom: box.bottom - rect.top }
      }).sort((a, b) => a.index - b.index)
      const gaps = rows.slice(1).map((row, index) => row.top - rows[index]!.bottom)
      const bands = rows.map(row => [Math.max(top, row.top + rect.top), Math.min(bottom, row.bottom + rect.top)] as const).filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])
      let covered = 0, end = top
      for (const [a, b] of bands) { covered += Math.max(0, b - Math.max(a, end)); end = Math.max(end, b) }
      const held = list.querySelector<HTMLElement>(`[data-history-position="${saved.heldPosition}"] p`)
      const css = getComputedStyle(list)
      const paddingTop = Number.parseFloat(css.paddingTop)
      const paddingBottom = Number.parseFloat(css.paddingBottom)
      const distanceToEnd = list.scrollHeight - list.scrollTop - list.clientHeight
      const atTop = list.scrollTop <= 1
      const atEnd = Math.abs(distanceToEnd) <= 1
      // List padding is intentional space, not missing message content. Exclude
      // it ONLY at the genuine corresponding edge; ordinary reading owes the
      // full viewport. The expected band never comes from the drawn rows.
      const expected = list.clientHeight - (atEnd ? paddingBottom : atTop ? paddingTop : 0)
      return { elapsed: performance.now() - shownAt, rows, gaps, covered, expected, contentBand: Math.max(0, bottom - top), viewport: list.clientHeight, paddingTop, paddingBottom, atTop, atEnd, distanceToEnd, heldLineTop: held ? held.getBoundingClientRect().top - rect.top : null, connected: list.isConnected && panel.isConnected }
    }
    let visible: View
    setTimeout(() => { visible = view() }, 900)
    const begin = () => {
      const remaining = shownAt + 1000 - performance.now()
      if (remaining > 0) { setTimeout(begin, Math.ceil(remaining)); return }
      const started = performance.now() - shownAt
      const canvas = list.querySelector<HTMLElement>('[data-history-content]')!
      const anchor = view()
      const anchorScroll = list.scrollTop
      counts = mutations
      observer.observe(canvas, options)
      observer.observe(canvas.parentElement!, { childList: true })
      let frames = 0, positionChanges = 0, maxScrollDrift = 0, maxRowDrift = 0, rangeChanges = 0
      let finished = false
      const sample = () => {
        const current = view()
        frames++
        const sameRange = current.rows.length === anchor.rows.length && current.rows.every((row, index) => row.index === anchor.rows[index]!.index)
        if (!sameRange) rangeChanges++
        const scrollDrift = Math.abs(list.scrollTop - anchorScroll)
        let rowDrift = 0
        for (const row of current.rows) {
          const previous = anchor.rows.find(held => held.index === row.index)
          if (previous) rowDrift = Math.max(rowDrift, Math.abs(row.top - previous.top))
        }
        maxScrollDrift = Math.max(maxScrollDrift, scrollDrift)
        maxRowDrift = Math.max(maxRowDrift, rowDrift)
        if (!sameRange || scrollDrift !== 0 || rowDrift > 1 / 1024 || !current.connected) positionChanges++
      }
      const frame = () => { if (!finished) { sample(); requestAnimationFrame(frame) } }
      requestAnimationFrame(frame)
      const finish = () => {
        const remaining = shownAt + 2000 - performance.now()
        if (remaining > 0) { setTimeout(finish, Math.ceil(remaining)); return }
        finished = true
        sample()
        count(observer.takeRecords())
        observer.disconnect()
        resolve({ instrument, mutations, started, ended: performance.now() - shownAt, frames, positionChanges, maxScrollDrift, maxRowDrift, rangeChanges, view: visible, final: view() })
      }
      setTimeout(finish, Math.ceil(shownAt + 2000 - performance.now()))
    }
    setTimeout(begin, 1000)
  }), LIST)
}

function expectPhysicalView(view: View, phase: string) {
  expect(view.connected, `${phase}: the actual list is still attached`).toBe(true)
  expect(view.rows.length, `${phase}: real rows are drawn`).toBeGreaterThan(0)
  for (const row of view.rows) {
    const height = row.index % 2 === 0 ? 80 : 131
    expect(row.cssHeight, `${phase}: row${row.index} keeps its specified CSS height`).toBe(`${height}px`)
    expect(Math.abs(row.height - height), `${phase}: row${row.index} has its real height, not its hidden zero-height reading`).toBeLessThanOrEqual(1 / 1024)
  }
  for (const [index, gap] of view.gaps.entries()) expect(Math.abs(gap), `${phase}: adjacent drawn rows${index}/${index + 1} have neither overlap nor gap (${gap}px)`).toBeLessThanOrEqual(1)
  expect(view.viewport, `${phase}: the actual list view is800px high`).toBe(800)
  expect(view.paddingBottom, `${phase}: intentional bottom padding is exactly8px`).toBe(8)
  expect(view.paddingTop, `${phase}: intentional top padding is exactly16px`).toBe(16)
  expect(view.atTop && view.atEnd, `${phase}: this long-chat row must not show both ends at once`).toBe(false)
  const expected = 800 - (view.atEnd ? 8 : view.atTop ? 16 : 0)
  expect(view.expected, `${phase}: expected coverage comes only from the viewport and verified edge padding`).toBe(expected)
  expect(Math.abs(view.contentBand - expected), `${phase}: the visible content band has no extra empty area beyond the intentional edge padding`).toBeLessThanOrEqual(1)
  expect(view.covered, `${phase}: rows cover the independently required content band`).toBeGreaterThanOrEqual(expected - 1)
}

const hiddenCases: { start: string; reading: boolean; method: HideMethod }[] = [
  { start: 'latest end', reading: false, method: 'older page' },
]
for (const { start, reading, method } of hiddenCases) {
  test(`chat hidden during ${method} restores real heights, coverage, rest and the reader from ${start}`, async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()
    const errors: string[] = []
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    page.on('pageerror', error => errors.push(error.stack || String(error)))
    try {
      const shape = { rows: Array.from({ length: 200 }, (_, index) => `a${index % 2 === 0 ? 80 : 131}`), h: 800, w: 1180, olderDelayMs: 100 }
      await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify(shape))}`)
      await page.waitForSelector(`${LIST} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
      expect(await page.locator('[data-harness-fatal]').count(), 'opening does not render a fatal page').toBe(0)
      expect(await page.evaluate(() => window.__buildId), 'the hidden-chat journey drives its own build').toBe(buildId)
      if (reading && method === 'older page') {
        await page.evaluate(({ sel, sid }) => {
          window.__store.getState().enterHistoryReading(sid)
          document.querySelector<HTMLElement>(sel)!.scrollTop -= 320
        }, { sel: LIST, sid: SID })
        await page.waitForTimeout(100)
      }
      const hidden = await hideDuringDraw(page, method)
      console.log(`hidden-chat ${start} hidden: ${JSON.stringify(hidden)}`)
      // Always re-show and inspect the person's result, even if hiding prevented
      // new mounts. Zero hidden mounts are an instrument finding, not evidence
      // that zero-height measurement recovery was exercised.
      const result = await showAndObserve(page)
      await page.waitForTimeout(3000)
      const report = async (when: string) => {
        const { seen, totals } = await page.evaluate(() => {
          const kept = window as unknown as { __seen: string[]; __totals: { frames: number; short: number } }
          return { seen: kept.__seen.splice(0, kept.__seen.length - 1), totals: { ...kept.__totals, last: kept.__seen[0] } }
        })
        console.log(`SEEN ${when}: text was at ${hidden.heldLineTop.toFixed(1)} px before hiding; ${totals.short} of ${totals.frames} frames not fully covered\n  ${[...seen, totals.last].join('\n  ')}`)
      }
      await report('in the first 5 seconds after showing')
      await page.screenshot({ path: `${process.env.RUNNER_TEMP ?? '/tmp'}/seen.png` })
      await page.locator(LIST).hover()
      await page.mouse.wheel(0, -100)
      await page.waitForTimeout(1000)
      await report('until 1 second after scrolling up by 100 px (counts from the start)')
      console.log(`hidden draw reachability: ${JSON.stringify({ method, mounts: hidden.mounts.length, zeroHeightMounts: hidden.mounts.filter(row => row.height === 0).length, newZeroHeightPositions: hidden.newPositions.length })}`)
      expect(hidden.mountControl, 'the row-mount observer detects a separate actual zero-height control node').toEqual([{ position: 'control', index: 'control', height: 0 }])
      expect(hidden.pendingStatus, 'the actual older-read status matches the chosen journey').toBe(method === 'older page' ? 'loading' : 'idle')
      expect(hidden.hiddenDisplay, 'the actual list parent stayed display:none through the attempted draw').toBe('none')
      expect(hidden.beforeSources, 'the latest page loaded100 real saved sources').toBe(100)
      expect(hidden.afterSources, 'the actual source count matches the chosen journey').toBe(method === 'older page' ? 200 : 100)
      expect(hidden.afterRequest, 'there is no hidden read error').toEqual({ status: 'idle', error: null })
      if (method === 'far upward jump') {
        expect(hidden.gesture, 'the distant jump was performed in the same task as hiding').not.toBeNull()
        expect(hidden.gesture!.before - hidden.gesture!.after, 'the distant upward gesture really moved800px').toBe(800)
      }
      if (reading) {
        expect(hidden.mode, 'this starting point is genuinely historical reading').toBe('historical')
        expect(hidden.initialDistanceToEnd, 'the person really left the latest end').toBeGreaterThan(100)
      } else expect(hidden.initialDistanceToEnd, 'this starting point genuinely follows the latest end').toBeLessThanOrEqual(1)
      expect(result.view.elapsed, 'the visible result is checked no later than one second after showing').toBeLessThanOrEqual(1000)
      expectPhysicalView(result.view, 'within one second of showing')
      expectPhysicalView(result.final, 'after the fixed rest second')
      if (reading) {
        expect(result.view.heldLineTop, 'the same paragraph remains drawn after showing').not.toBeNull()
        expect(Math.abs(result.view.heldLineTop! - hidden.heldLineTop), 'showing keeps the paragraph within1px of its original visible position').toBeLessThanOrEqual(1)
        expect(result.final.heldLineTop, 'the same paragraph remains drawn at rest').not.toBeNull()
        expect(Math.abs(result.final.heldLineTop! - hidden.heldLineTop), 'the paragraph is still held within1px at rest').toBeLessThanOrEqual(1)
      } else {
        expect(result.view.distanceToEnd, 'latest-end following resumes within one second of showing').toBeLessThanOrEqual(1)
        expect(result.final.distanceToEnd, 'the latest end remains held at rest').toBeLessThanOrEqual(1)
      }
      expect(result.instrument, 'the same fixed-rest observer detects all three kinds of changes on a separate control').toEqual({ childList: 1, attributes: 1, characterData: 1 })
      expect(result.started, 'rest starts no earlier than showing+1s').toBeGreaterThanOrEqual(1000)
      expect(result.ended, 'rest includes showing+2s').toBeGreaterThanOrEqual(2000)
      expect(result.frames, 'real animation frames were sampled inside the fixed second').toBeGreaterThan(1)
      expect(result.mutations, 'the real row container does no new drawing from showing+1s to+2s').toEqual({ childList: 0, attributes: 0, characterData: 0 })
      expect(result.positionChanges, `the whole fixed second keeps the same positions and range (scroll${result.maxScrollDrift}px,row${result.maxRowDrift}px,ranges${result.rangeChanges})`).toBe(0)
      expect(errors, 'every unexpected console or page error fails the hidden-chat journey').toEqual([])
    } finally { await context.close() }
  })
}
