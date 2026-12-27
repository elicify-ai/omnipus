// Real saved-answer reflow during uninterrupted upward scrolling must not
// crash React or remove the conversation. Real list/store/virtualizer/highlighter;
// synthetic persisted records and network responses only. Every undeclared
// console/page error fails; the chat must remain covered and come to rest.
// The dense-card and sparse late-resize journeys are guards. The multi-part
// saved-answer journey exercises the original maximum-update-depth failure.
import { test, expect, type Browser } from '@playwright/test'
import type http from 'node:http'
// Type-only: the harness page's window.__store (set by
// tests/e2e/fixtures/chat-scroll-settle-harness/main.tsx) IS the real chat store.
// The import is erased at runtime, so the app is never bundled into this spec.
import type { useChatStore } from '@/store/chat'
import type { useChatPreferencesStore } from '@/store/chatPreferences'

// Verbatim copies of the main spec's settle types and harness-page globals
// (this file typechecks in the same program, so the declarations must stay
// identical to tests/e2e/chat-scroll-settle.spec.ts's).
type SettleRequest = { listSel: string; codeIndex: number | null; colouringTimeoutMs: number; quietTimeoutMs: number; intervalsMs: number; intervals: number }
type SettleResult = {
  phase: 'rest' | 'colouring-missing' | 'never-quiet' | 'list-gone'
  colouringMs?: number
  quietMs?: number
  observedRates?: number[]
  windowMutations?: number[]
  signatureStable?: boolean
  listPresentAtEnd?: boolean
  failedTextPresent?: boolean
  movementCount?: number
  lastMovement?: string | null
}
declare global {
  interface Window {
    __store: typeof useChatStore
    __prefs: typeof useChatPreferencesStore
    __setRowHeight: (index: number, px: number | null) => void
    __scrollSettle: (request: SettleRequest) => Promise<SettleResult>
    __buildId: string
    __crashDrive: boolean
    __crashObserved: { maxCards: number; highlightedDuringDrive: number; untouchedCodeTransitions: number; maxColourHeightChange: number; lateCardGrowthPx: number }
    __openLateCard: () => void
  }
}

const LIST_SEL = '[data-testid="virtualized-message-list"]'
const LIST_H = 749
const LIST_W = 1024
const VIEWPORT = { width: 1100, height: 900 }
// Three natural-height blocks:21 saved rows,14+16+28+22=80 cards per block,
//240 total. The drive asserts more than100 cards are simultaneously drawn.
const CASE_CARDS = { rows: '@crashgrow:3', h: LIST_H, w: LIST_W }
// A sparse guard: open one real saved file card during the drive to grow its
// row after drawing. Colours arrive separately; only 48 cards are in the fixture.
const CASE_HIGHLIGHT = { rows: '@crashfew:3', h: LIST_H, w: LIST_W }

// Console errors and page errors that reach the page during a healthy run.
// Every other error fails: a crash must not pass under a different diagnostic.
const ALLOWED_ERRORS: { prefix: string; why: string }[] = []

let server: http.Server | undefined
let harnessUrl = ''
// This run's identity, compiled into the harness page it builds. Two concurrent
// runs must never share an output folder or a build id — each page then carries
// the marker of the run that built it, and the spec asserts its own marker below.
let runBuildId = ''

test.beforeAll(async () => {
  // The hook builds the harness page with a production Vite build of the real
  // components (~45–60 s). The test bodies themselves stay under a minute.
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const http = await import('node:http')
  const fs = await import('node:fs')
  const { fileURLToPath } = await import('node:url')
  // One output folder per run: pid, clock and a random suffix — two concurrent
  // runs never build into, or serve from, the
  // same folder.
  const outDir = path.join(os.tmpdir(), `harness-scroll-settle-out-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`)
  process.env.HARNESS_SCROLL_SETTLE_OUT = outDir
  runBuildId = `run-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  process.env.HARNESS_BUILD_ID = runBuildId
  const { build } = await import('vite')
  await build({
    // tests/e2e/fixtures/chat-scroll-settle-harness/vite.config.ts
    configFile: path.join(path.dirname(fileURLToPath(import.meta.url)), 'fixtures', 'chat-scroll-settle-harness', 'vite.config.ts'),
    logLevel: 'warn',
  })
  const types: Record<string, string> = {
    '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript',
    '.css': 'text/css', '.map': 'application/json', '.json': 'application/json',
    '.woff': 'font/woff', '.woff2': 'font/woff2', '.svg': 'image/svg+xml',
  }
  const listener = http.createServer((req, res) => {
    const urlPath = decodeURIComponent((req.url || '/').split('?')[0])
    const filePath = urlPath === '/' ? path.join(outDir, 'index.html') : path.join(outDir, urlPath)
    if (!filePath.startsWith(outDir)) { res.writeHead(403); res.end(); return }
    fs.readFile(filePath, (err, data) => {
      if (err) { res.writeHead(404); res.end(); return }
      res.writeHead(200, { 'Content-Type': types[path.extname(filePath).toLowerCase()] || 'application/octet-stream' })
      res.end(data)
    })
  })
  server = listener
  await new Promise<void>(resolve => listener.listen(0, '127.0.0.1', resolve))
  const address = listener.address()
  if (!address || typeof address === 'string') throw new Error('harness server did not listen on a TCP port')
  harnessUrl = `http://127.0.0.1:${address.port}/`
})

test.afterAll(async () => {
  await new Promise<void>(resolve => server ? server.close(() => resolve()) : resolve())
})

const SETTLE_PAGE_FN = `
  (req) => new Promise(resolve => {
    const getList = () => document.querySelector(req.listSel)
    const started = performance.now()
    const waitForColouring = () => new Promise(done => {
      if (req.codeIndex === null) { done(0); return }
      const poll = () => {
        const list = getList()
        if (!list) { done(null); return }
        // Colouring-arrival marker: react-shiki renders the HIGHLIGHTED output as a
        // <pre class="shiki <theme>"> element inside its container; before it
        // completes the container has no highlighted <pre>.
        if (list.querySelector('[data-index="' + req.codeIndex + '"] pre.shiki')) { done(performance.now() - started); return }
        if (performance.now() - started > req.colouringTimeoutMs) { done(-1); return }
        setTimeout(poll, 100)
      }
      poll()
    })
    // One frame's real on-screen view of the list — not DOM bookkeeping.
    // getBoundingClientRect() includes style-only transforms, so a row moved purely
    // by CSS shows up here even though no childList mutation ever fires: the blind
    // spot of the earlier check, which compared snapshots only at the window's two
    // 1 s boundaries and called a row oscillating 8 -> 88 -> 8 px inside the window
    // "rest" because its endpoints matched and its mutations were zero.
    const signature = () => {
      const el = getList()
      if (!el) return null
      const elTop = el.getBoundingClientRect().top
      return {
        scrollTop: Math.round(el.scrollTop * 10) / 10,
        totalHeight: el.scrollHeight,
        rows: Array.from(el.querySelectorAll('[data-index]')).map(e => ({
          i: e.dataset.index || '',
          top: Math.round(e.getBoundingClientRect().top - elTop),
        })).sort((a, b) => Number(a.i) - Number(b.i)),
      }
    }
    // Movement is judged against the STRETCH ANCHOR (the signature captured when
    // the quiet stretch began), not against the previous frame — a slow drift
    // under 1 px per frame still accumulates against the anchor. Tolerance is
    // 1 px: a virtualized list at rest does not drift by more than a pixel
    // without DOM work, while the style-only fault this check exists for moves a
    // row by 80 px (8 -> 88 -> 8). Returns a string describing the movement, or
    // null when the frame matches the anchor.
    const moved = (anchor, sig) => {
      if (!anchor || !sig) return 'no signature'
      if (Math.abs(anchor.scrollTop - sig.scrollTop) > 1) return 'scrollTop ' + anchor.scrollTop + ' -> ' + sig.scrollTop
      if (Math.abs(anchor.totalHeight - sig.totalHeight) > 1) return 'totalHeight ' + anchor.totalHeight + ' -> ' + sig.totalHeight
      if (anchor.rows.length !== sig.rows.length) return 'drawn rows ' + anchor.rows.length + ' -> ' + sig.rows.length
      for (let k = 0; k < anchor.rows.length; k++) {
        if (anchor.rows[k].i !== sig.rows[k].i) return 'row set changed at drawn slot ' + k
        if (Math.abs(anchor.rows[k].top - sig.rows[k].top) > 1) return 'row ' + anchor.rows[k].i + ' top ' + anchor.rows[k].top + ' -> ' + sig.rows[k].top
      }
      return null
    }
    waitForColouring().then(colouringMs => {
      if (colouringMs === null) { resolve({ phase: 'list-gone' }); return }
      if (colouringMs === -1) { resolve({ phase: 'colouring-missing', colouringMs }); return }
      const list = getList()
      if (!list) { resolve({ phase: 'list-gone' }); return }
      let count = 0
      let tickTimer = 0
      let windowMutations = []
      let anchor = null
      let quietStart = performance.now()
      let movementCount = 0
      let lastMovement = null
      const observer = new MutationObserver(records => { count += records.filter(r => r.type === 'childList').length })
      observer.observe(list, { childList: true, subtree: true })
      const windowDeadline = performance.now() + req.quietTimeoutMs + 2 * req.intervals * req.intervalsMs
      // A quiet stretch begins (or restarts, on movement or on a mutated second)
      // here: the anchor and the per-second childList buckets reset with it, so a
      // verdict is always earned inside ONE uninterrupted stretch and a restart
      // can never inherit a stale bucket or a stale anchor. A second with
      // childList mutations restarts the stretch exactly like the old quiet gate
      // did — a quiet stretch is mutation-free by definition, and DOM work with
      // or without movement is the thing being waited out.
      const startStretch = sig => {
        quietStart = performance.now()
        count = 0
        windowMutations = []
        anchor = sig || signature()
        clearTimeout(tickTimer)
        const tick = () => {
          const bucket = count
          if (bucket > 0) { startStretch(signature()); return }
          windowMutations.push(bucket)
          tickTimer = setTimeout(tick, req.intervalsMs)
        }
        tickTimer = setTimeout(tick, req.intervalsMs)
      }
      startStretch(signature())
      const finish = phase => {
        observer.disconnect()
        clearTimeout(tickTimer)
        const sig = signature()
        resolve({
          phase,
          colouringMs,
          quietMs: Math.round(performance.now() - quietStart),
          observedRates: windowMutations.slice(-req.intervals),
          windowMutations: windowMutations.slice(-req.intervals),
          signatureStable: sig ? !moved(anchor, sig) : false,
          listPresentAtEnd: !!getList(),
          failedTextPresent: (document.querySelector('#root > p') || {}).textContent === 'FAILED',
          movementCount,
          lastMovement,
        })
      }
      // Watch EVERY frame of the whole window. Movement of any kind restarts the
      // stretch; rest is 3 consecutive seconds with no movement against the
      // anchor and zero childList mutations in every one of those seconds.
      const frame = () => {
        const sig = signature()
        if (!sig) { finish('list-gone'); return }
        const movement = moved(anchor, sig)
        if (movement) {
          movementCount++
          lastMovement = movement
          startStretch(sig)
          if (performance.now() > windowDeadline) { finish('never-quiet'); return }
          requestAnimationFrame(frame)
          return
        }
        if (windowMutations.length >= req.intervals && windowMutations.every(c => c === 0) && performance.now() - quietStart >= req.intervals * req.intervalsMs) { finish('rest'); return }
        if (performance.now() - quietStart > req.quietTimeoutMs || performance.now() > windowDeadline) {
          finish('never-quiet')
          return
        }
        requestAnimationFrame(frame)
      }
      requestAnimationFrame(frame)
    })
  })
`

async function driveAndAssert(browser: Browser, rows: string): Promise<void> {
  const context = await browser.newContext({ viewport: VIEWPORT })
  const page = await context.newPage()
  const errors: string[] = []
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
  page.on('pageerror', e => errors.push(e.stack || String(e)))
  try {
    await page.addInitScript(`window.__scrollSettle = ${SETTLE_PAGE_FN}`)
    // Sample actual mounted row geometry from document load, so colouring
    // before wheel input cannot be credited as a change during the drive.
    const sparse = rows === CASE_HIGHLIGHT.rows
    await page.addInitScript(({ sparse }) => {
      window.__crashDrive = false
      const observed = window.__crashObserved = {
        maxCards: 0, highlightedDuringDrive: 0, untouchedCodeTransitions: 0, maxColourHeightChange: 0, lateCardGrowthPx: 0,
      }
      let openRequested = false
      let opened: { row: HTMLElement; toggle: HTMLButtonElement; height: number } | null = null
      window.__openLateCard = () => { openRequested = true }
      const previous = new WeakMap<HTMLElement, { pendingHeight: number | undefined; colouredBlocks: number }>()
      const sample = () => {
        const list = document.querySelector('[data-testid="virtualized-message-list"]')
        if (list) {
          observed.maxCards = Math.max(observed.maxCards, list.querySelectorAll('[data-history-tool-row]').length)
          const viewport = openRequested && !opened ? list.getBoundingClientRect() : null
          for (const row of list.querySelectorAll<HTMLElement>('[data-index]')) {
            const height = row.getBoundingClientRect().height
            const colouredBlocks = row.querySelectorAll('pre.shiki').length
            const before = previous.get(row)
            if (window.__crashDrive && before && colouredBlocks > before.colouredBlocks) {
              if (before.colouredBlocks === 0) observed.highlightedDuringDrive++
              if (sparse && opened?.row !== row && before.pendingHeight !== undefined) {
                if (colouredBlocks === 2) observed.untouchedCodeTransitions++
                observed.maxColourHeightChange = Math.max(observed.maxColourHeightChange, Math.abs(height - before.pendingHeight))
              }
            }
            if (window.__crashDrive && opened?.row === row && opened.toggle.getAttribute('aria-expanded') === 'true'
                && opened.toggle.closest('[data-history-tool-row]')?.querySelector('pre')) {
              observed.lateCardGrowthPx = Math.max(observed.lateCardGrowthPx, height - opened.height)
            }
            // Both fixture fences must already be coloured on the growth row.
            if (sparse && window.__crashDrive && viewport && !opened && before && colouredBlocks === 2) {
              const toggle = [...row.querySelectorAll<HTMLButtonElement>('[data-testid="file-read-toggle"][aria-expanded="false"]')].find(button => {
                const rect = button.getBoundingClientRect()
                return rect.height > 0 && rect.top >= viewport.top && rect.bottom <= viewport.bottom && getComputedStyle(button).visibility === 'visible'
              })
              if (toggle) {
                // Open the existing saved file preview, not a test height pin.
                // Its content enters the real row and the list measures the resize.
                opened = { row, toggle, height }
                toggle.click()
              }
            }
            previous.set(row, { pendingHeight: colouredBlocks === 0 ? height : before?.pendingHeight, colouredBlocks })
          }
        }
        requestAnimationFrame(sample)
      }
      requestAnimationFrame(sample)
    }, { sparse })
    const hash = encodeURIComponent(JSON.stringify({ rows, h: LIST_H, w: LIST_W }))
    await page.goto(`${harnessUrl}#${hash}`)
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    if (await page.locator('[data-harness-fatal]').count()) {
      const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
      throw new Error(`harness startup failed before the list could render - the fatal state carries the original error: ${fatalText}`)
    }
    const servedBuildId = await page.evaluate(() => window.__buildId)
    expect(servedBuildId, `the page under test is not the build of this run (its marker is ${servedBuildId}, this run is ${runBuildId}) - the harness output folder or build id collided with another run`).toBe(runBuildId)
    // The hands-on repro: reload, then wheel up while highlighting is still in
    // flight - no wait for shiki, no settle pauses anywhere in the drive.
    await page.reload()
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    if (await page.locator('[data-harness-fatal]').count()) {
      const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
      throw new Error(`harness startup failed after the reload - the fatal state carries the original error: ${fatalText}`)
    }
    await page.evaluate(() => { window.__crashDrive = true })
    // Reading position before the drive: the row at the viewport top and its
    // on-screen offset (compared again at the very end).
    const beforeDrive = await page.evaluate(sel => {
      const list = document.querySelector(sel)
      if (!list) return null
      const rows = [...list.querySelectorAll('[data-index]')]
      const top = rows.find(row => { const r = row.getBoundingClientRect(); return r.bottom > list.getBoundingClientRect().top + 1 })
      return top ? { index: top.getAttribute('data-index'), top: top.getBoundingClientRect().top - list.getBoundingClientRect().top } : null
    }, LIST_SEL)
    expect(beforeDrive, 'message list disappeared before the drive').not.toBeNull()
    await page.mouse.move(550, 450)
    // Phase 1 - five 800 px wheel steps.
    for (let step = 0; step < 5; step++) {
      await page.mouse.wheel(0, -800)
      if (sparse && step === 0) await page.evaluate(() => window.__openLateCard())
      await page.waitForTimeout(300)
    }
    // Phase 2 - 700 px every 250 ms, ten steps (the crash hit the 3rd-6th).
    for (let step = 0; step < 10; step++) {
      await page.mouse.wheel(0, -700)
      await page.waitForTimeout(250)
    }
    if (sparse) await page.evaluate(() => { window.__crashDrive = false })
    // ---- The verdict -------------------------------------------------------
    const crash185 = errors.filter(e => /#185|Maximum update depth/i.test(e))
    expect(crash185, `React maximum-update-depth crash observed during the drive (${crash185.length} report(s)); first: ${crash185[0] ?? '(none captured)'}`).toEqual([])
    const unexpected = errors.filter(e => !ALLOWED_ERRORS.some(a => e.startsWith(a.prefix)))
    expect(unexpected, `unexpected browser error(s) during the drive (every console error and page error must be declared in ALLOWED_ERRORS with a reason, or fixed); first: ${unexpected[0] ?? '(none)'}${unexpected.length > 1 ? ` ... and ${unexpected.length - 1} more` : ''}`).toEqual([])
    expect(await page.locator('[data-harness-fatal]').count(), 'the harness error boundary tripped during the drive - the page was replaced by an error screen').toBe(0)
    expect(await page.locator(LIST_SEL).count(), 'the message list unmounted during the drive (error boundary tripped?)').toBe(1)
    const observed = await page.evaluate(() => window.__crashObserved)
    console.log(`drive observations ${rows}: ${JSON.stringify(observed)}`)
    if (rows.startsWith('@crashgrow')) expect(observed.maxCards, 'the dense-card drive actually drew more than100 cards at once').toBeGreaterThan(100)
    else {
      expect(observed.maxCards, 'the height-change guard does not accidentally use the dense-card condition').toBeLessThan(100)
      expect(observed.highlightedDuringDrive, 'code highlighting completed after the rows were drawn, during the wheel drive').toBeGreaterThan(0)
      expect(observed.lateCardGrowthPx, 'at least one already-drawn row really grew when its saved file card opened during the wheel drive').toBeGreaterThan(0)
      expect(observed.untouchedCodeTransitions, 'at least one drawn code row changed colour without opening a file card').toBeGreaterThan(0)
      expect(observed.maxColourHeightChange, 'colouring alone changes a drawn code row height by at most 1 px').toBeLessThanOrEqual(1)
    }
    const afterDrive = await page.evaluate(sel => {
      const list = document.querySelector(sel)
      if (!list) return null
      const rows = [...list.querySelectorAll('[data-index]')]
      const top = rows.find(row => { const r = row.getBoundingClientRect(); return r.bottom > list.getBoundingClientRect().top + 1 })
      const listRect = list.getBoundingClientRect()
      // Coverage includes both edges, not just gaps between existing rows.
      // Controls outside the content canvas are not missing history rows.
      const canvas = list.querySelector('[data-history-content]')?.getBoundingClientRect()
      if (!canvas) return null
      const bandTop = Math.max(listRect.top, canvas.top)
      const bandBottom = Math.min(listRect.bottom, canvas.bottom)
      const rects = rows.map(row => row.getBoundingClientRect()).filter(r => r.height > 0 && r.bottom > bandTop && r.top < bandBottom)
      rects.sort((a, b) => a.top - b.top)
      let gap = rects.length ? Math.max(0, rects[0]!.top - bandTop, bandBottom - rects.at(-1)!.bottom) : bandBottom - bandTop
      for (let i = 1; i < rects.length; i++) gap = Math.max(gap, rects[i]!.top - rects[i - 1]!.bottom)
      return top ? { index: top.getAttribute('data-index'), top: top.getBoundingClientRect().top - listRect.top, gap } : null
    }, LIST_SEL)
    expect(afterDrive, 'message list disappeared at the end of the drive').not.toBeNull()
    expect(afterDrive!.gap, `a blank area opened inside the viewport during the drive (largest gap between drawn rows: ${afterDrive!.gap} px) - the reader must never see whitespace where rows should be`).toBeLessThanOrEqual(1)
    // After the drive the list must come to rest on its own; without the
    // repair the measuring loop keeps mutating for seconds.
    const settle = await page.evaluate(req => window.__scrollSettle(req), {
      listSel: LIST_SEL,
      codeIndex: null, // Highlighting is not the verdict here; rest is.
      colouringTimeoutMs: 12000,
      quietTimeoutMs: 10000,
      intervalsMs: 1000,
      intervals: 3,
    })
    expect(settle.phase, `list did not come to rest after the drive: phase=${settle.phase}, childList changes per 1 s interval=${JSON.stringify(settle.observedRates ?? settle.windowMutations ?? [])}, movements detected=${settle.movementCount ?? 0}${settle.lastMovement ? `, last movement: ${settle.lastMovement}` : ''}`).toBe('rest')
    expect(settle.windowMutations, 'childList changes per 1 s interval inside the at-rest window must be exactly zero').toEqual([0, 0, 0])
    expect(settle.signatureStable, 'row positions, drawn rows or total height changed inside the at-rest window').toBe(true)
    expect(settle.listPresentAtEnd, 'message list unmounted by the end of the run (error boundary tripped?)').toBe(true)
    expect(settle.failedTextPresent, 'error boundary rendered the FAILED screen').toBe(false)
    // The row at the end of the drive keeps its on-screen place through the
    // rest window. One pixel is browser layout rounding, not a row-sized jump.
    const atRest = await page.evaluate(({ sel, index }) => {
      const list = document.querySelector(sel)
      const row = list?.querySelector(`[data-index="${index}"]`)
      if (!list || !row) return null
      return row.getBoundingClientRect().top - list.getBoundingClientRect().top
    }, { sel: LIST_SEL, index: afterDrive!.index })
    expect(atRest, `the row the reader was on (window row ${afterDrive!.index}) left the drawn range during the at-rest window - the reading position did not hold`).not.toBeNull()
    expect(Math.abs(atRest! - afterDrive!.top), `the row the reader was on moved ${(atRest! - afterDrive!.top).toFixed(1)} px inside the at-rest window (${afterDrive!.top} -> ${atRest}) - the message being read must stay in place`).toBeLessThanOrEqual(1)
    expect(errors.filter(e => !ALLOWED_ERRORS.some(a => e.startsWith(a.prefix))), 'no later browser error is hidden by a drive-only error check').toEqual([])
  } finally {
    await context.close()
  }
}

test('two105-card saved answers do not lose the message list or crash while scrolling upward300px every60ms', async ({ browser }) => {
  test.setTimeout(180_000)
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  const errors: string[] = []
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  page.on('pageerror', error => errors.push(error.stack || String(error)))
  try {
    await page.addInitScript(() => {
      // Diagnostic only: delegate unchanged to the browser. These are native
      // tool-row computed-style calls per microtask batch, not private average
      // observations or an exact count of the product's cached sampling passes.
      const reads = { batches: [] as number[], maxMountedCards: 0 }
      let pending = 0, queued = false
      const original = window.getComputedStyle
      window.getComputedStyle = (element, pseudo) => {
        if (element instanceof HTMLElement && element.hasAttribute('data-history-tool-row')) {
          pending++
          if (!queued) {
            queued = true
            queueMicrotask(() => {
              reads.batches.push(pending)
              reads.maxMountedCards = Math.max(reads.maxMountedCards, document.querySelectorAll('[data-history-tool-row]').length)
              pending = 0; queued = false
            })
          }
        }
        return original.call(window, element, pseudo)
      }
      Object.defineProperty(window, '__savedTurnPhysicalReads', { value: reads })
    })
    const shape = { rows: '@savedanswers', h: 749, w: 1180, olderDelayMs: 100 }
    await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify(shape))}`)
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    expect(await page.evaluate(() => window.__buildId), 'the saved-turn journey drives its own build').toBe(runBuildId)
    await page.waitForTimeout(2000)
    const opening = await page.evaluate(() => {
      const state = window.__store.getState()
      const newest = state.messages.find(message => message.turnId === 'long1')
      return { sources: state.history.readerPositions.length, displayRows: state.messages.length,
        newestCards: newest?.tool_calls?.length, newestParts: newest?.historyParts?.length }
    })
    await page.mouse.move(590, 374)
    const positions: { step: number; top: number; height: number; sources: number }[] = []
    let topSteps = 0, stepsAttempted = 0
    for (let step = 1; step <= 140; step++) {
      if (await page.locator(LIST_SEL).count() === 0) break
      stepsAttempted = step
      await page.mouse.wheel(0, -300)
      await page.waitForTimeout(60)
      const position = await page.evaluate(sel => {
        const list = document.querySelector<HTMLElement>(sel)
        return list ? { top: list.scrollTop, height: list.scrollHeight, sources: window.__store.getState().history.readerPositions.length } : null
      }, LIST_SEL)
      if (!position) break
      positions.push({ step, ...position })
      topSteps = position.top <= 1 ? topSteps + 1 : 0
      if (topSteps >= 5) break
    }
    const reads = await page.evaluate(() => Reflect.get(window, '__savedTurnPhysicalReads') as { batches: number[]; maxMountedCards: number })
    const listPresent = await page.locator(LIST_SEL).count() === 1
    const fatal = await page.locator('[data-harness-fatal]').count() !== 0
    const crash = errors.filter(error => /#185|Maximum update depth/i.test(error))
    console.log(`saved answers physical-read diagnostic: ${JSON.stringify({ opening, reads, stepsAttempted, completedSteps: positions.length, positions, topSteps, listPresent, fatal, crash })}`)
    expect(crash, `the saved answers never cause React maximum-update-depth failure; listPresent=${listPresent}, fatal=${fatal}`).toEqual([])
    expect(listPresent, 'the real message list remains drawn after the uninterrupted upward wheel drive').toBe(true)
    expect(fatal, 'the wheel drive never replaces the conversation with the fatal page').toBe(false)
    expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the saved-turn journey').toEqual([])
    expect(opening.newestCards, 'setup: the complete newest answer has105 actual saved tools, not105 unrelated display rows').toBe(105)
    expect(opening.newestParts, 'setup: the actual history adapter folded62 same-turn source records into the newest answer').toBe(62)
    expect(positions.some((position, index) => index > 0 && position.top < positions[index - 1]!.top), 'the ordinary wheel input really moves toward older messages').toBe(true)
    expect(topSteps, 'the reader reaches the oldest end and stays there for five wheel steps').toBe(5)
    expect(positions.at(-1)!.sources, 'the ordinary scroll path loads all186 source records through actual older-page requests').toBe(186)
    const covered = await page.evaluate(sel => {
      const list = document.querySelector<HTMLElement>(sel)!
      const box = list.getBoundingClientRect()
      const canvas = list.querySelector('[data-history-content]')!.getBoundingClientRect()
      const top = Math.max(box.top, canvas.top), bottom = Math.min(box.top + list.clientHeight, canvas.bottom)
      const bands = [...list.querySelectorAll('[data-index]')].map(row => row.getBoundingClientRect())
        .map(row => [Math.max(top, row.top), Math.min(bottom, row.bottom)] as const).filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])
      let covered = 0, end = top
      for (const [a, b] of bands) { covered += Math.max(0, b - Math.max(a, end)); end = Math.max(end, b) }
      return { covered, expected: Math.max(0, bottom - top) }
    }, LIST_SEL)
    expect(covered.expected, 'the final reading position has a nonempty content band').toBeGreaterThan(0)
    expect(covered.covered, 'drawn rows cover the whole visible content after the upward drive').toBeGreaterThanOrEqual(covered.expected - 1)
  } finally { await context.close() }
})

test('(a) more than 100 cards drawn at once: a reloaded chat scrolled up while code blocks still highlight never enters the measuring loop', async ({ browser }) => {
  test.setTimeout(180_000)
  await driveAndAssert(browser, CASE_CARDS.rows)
})

test('(b) sparse late-resize guard: changing a drawn row’s height during scrolling keeps the visible area covered', async ({ browser }) => {
  test.setTimeout(180_000)
  await driveAndAssert(browser, CASE_HIGHLIGHT.rows)
})
