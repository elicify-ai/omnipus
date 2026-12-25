// Chat history scroll-settle (regression pins for the maximum-update-depth crash).
//
// User-facing behaviour under test: scrolling through saved messages never crashes
// the chat, and after one scroll the list comes to rest.
//
// The crash mechanism: a code block changes height every time it is drawn (empty
// until highlighted, then it grows), that changes the drawn-row average, the average
// change makes the virtualized list drop every measured row height and re-measure
// only mounted rows, rows above fall back to estimates, the drawn range moves so the
// code block unmounts, remounts empty, grows again — each pass leaving another update
// pending until React aborts with error #185 (Maximum update depth exceeded).
//
// Real layout is required (row heights, the highlight delay, the virtualizer's
// measurements), so these are browser tests against the REAL list, store,
// virtualizer and highlighter from this checkout's src/, with synthetic rows only
// (made-up text and pinned row heights; the page fakes only window.fetch, the
// process edge — no gateway).
//
// At rest, asserted here as: after the single scroll, and once the code block's
// highlighting has landed (13-row case; the 29-row case draws no code row in range,
// so its rest check starts immediately), the list is watched on EVERY animation
// frame against the signature captured when the quiet stretch began — scrollTop,
// total canvas height, the set of drawn row indexes and each drawn row's real
// on-screen offset (getBoundingClientRect, so style-only transforms count). Any
// movement restarts the stretch. Rest is 3 consecutive 1 s intervals with zero
// childList DOM mutations AND no movement against the anchor — a row that moves
// 8 -> 88 -> 8 px inside the window with matching endpoints and zero mutations
// (pure style) restarts the stretch and is never called rest again.
// Numbers: a 1 s interval cannot be quiet while the runaway update loop runs — it
// emits 65–330 childList changes per second in every observed second — and three
// consecutive quiet seconds leave margin over a single quiet second while keeping
// each test well under a minute. Bounders: colouring wait ≤ 12 s, quiet stretch
// ≤ 8 s (window deadline 8 s + 2 windows); a hit bounder is a loud failure, never
// a settle verdict. The requested scroll is verified to really move the list, and
// the page is verified to be this run's own harness build.
import { test, expect, type Page } from '@playwright/test'
import type http from 'node:http'
// Type-only: the harness page's window.__store (set by
// tests/e2e/fixtures/chat-scroll-settle-harness/main.tsx) IS the real chat store.
// The import is erased at runtime, so the app is never bundled into this spec.
import type { useChatStore } from '@/store/chat'

// Globals on the harness page. __store is set by the fixture's main.tsx, which
// declares the same type (both files typecheck in one program, so the two
// declarations must stay identical); __scrollSettle is injected by this spec's
// addInitScript before navigation; __buildId is compiled into the harness page
// from this run's HARNESS_BUILD_ID.
declare global {
  interface Window {
    __store: typeof useChatStore
    __scrollSettle: (request: SettleRequest) => Promise<SettleResult>
    __buildId: string
  }
}

const LIST_SEL = '[data-testid="virtualized-message-list"]'
// The harness page's session id (main.tsx of the fixture below).
const SID = 'reduced-scroll-settle'
// List box and browser viewport as measured for the reduced cases: the list is
// 749 px high and 1024 px wide inside a 1100×900 window.
const LIST_H = 749
const LIST_W = 1024
const VIEWPORT = { width: 1100, height: 900 }

// Case 1 — the reduced crashing list. Row 6's top lands 40 px below the top of the
// viewport (row 0 just outside the drawn range above), then one 100 px scroll down:
// row 12 (the code block) is then the last extra row below the drawn range, mounts
// empty, highlights, grows — and the update loop runs until React throws #185.
const CASE_13_ROWS = 'u75,0,0,0,0,0,u800,u800,0,0,0,0,k0'
const CASE_13 = { rows: CASE_13_ROWS, anchorRow: 6, targetY: 40, down: 100, codeIndex: 12 }
// Case 2 — a 29-row list of mixed real row heights (fractional pixel heights are
// numbers measured from ordinary rows, the text itself is synthetic). After the
// single 120 px scroll down the same update loop runs on without ever throwing:
// React's update counter reaches zero once per turn, so the visible defect is not
// the crash but a list that never stops changing. At rest is therefore the oracle.
const CASE_29_ROWS = '0,u247.0625,a433.265625t,a75.578125,0,0,a75.578125,0,0,0,u48,0,0,u24,0,a729.109375t,0,u48,0,0,u24,0,a1110.546875t,u127.625,0,k223.53125t,u147.53125,0,k203.625t'
const CASE_29 = { rows: CASE_29_ROWS, anchorRow: 15, targetY: 40, down: 120, codeIndex: null }

// ── Harness build and static server (once per spec file) ──────────────────────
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
  // runs (the F4 proof drives two at once) never build into, or serve from, the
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

// ── In-page settle procedure ───────────────────────────────────────────────────
// Injected once per page before navigation; called with one case's parameters.
// Returns a verdict object instead of throwing, so every failure mode is a named
// assertion in the spec (never a bare timeout that could read as either verdict).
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
        // completes the container holds only the language label, no <pre>.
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

// ── Scroll helpers (same geometry walk the reduced cases were measured with) ──
async function scrollToAnchorRowTop(page: Page, rowIndex: number, targetY: number): Promise<boolean> {
  for (let step = 0; step < 60; step++) {
    const y = await page.evaluate(({ sel, k }) => {
      const list = document.querySelector(sel)
      const row = list ? list.querySelector(`[data-index="${k}"]`) : null
      if (!list || !row) return null
      return row.getBoundingClientRect().top - list.getBoundingClientRect().top
    }, { sel: LIST_SEL, k: rowIndex })
    if (y === null) {
      await page.evaluate(({ sel, d }) => { const list = document.querySelector(sel); if (list) list.scrollTop += d }, { sel: LIST_SEL, d: -200 })
      await page.waitForTimeout(130)
      continue
    }
    if (Math.abs(y - targetY) <= 2) return true
    await page.evaluate(({ sel, d }) => { const list = document.querySelector(sel); if (list) list.scrollTop += d }, { sel: LIST_SEL, d: y - targetY })
    await page.waitForTimeout(130)
  }
  return false
}

async function runScrollCase(page: Page, oneCase: { rows: string; anchorRow: number; targetY: number; down: number; codeIndex: number | null }) {
  const errors: string[] = []
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
  page.on('pageerror', e => errors.push(e.stack || String(e)))
  await page.addInitScript(`window.__scrollSettle = ${SETTLE_PAGE_FN}`)
  const hash = encodeURIComponent(JSON.stringify({ rows: oneCase.rows.split(','), h: LIST_H, w: LIST_W }))
  await page.goto(`${harnessUrl}#${hash}`)
  // Setup guard: either the rows attach or the harness shows its fatal startup
  // state — a startup failure fails HERE, carrying the ORIGINAL error text; it is
  // never swallowed into a log line, a timeout or a settle verdict.
  await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
  if (await page.locator('[data-harness-fatal]').count()) {
    const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
    throw new Error(`harness startup failed before the list could render — the fatal state carries the original error: ${fatalText}`)
  }
  // F4 guard: the page this test drives must be the build THIS run produced — a
  // shared output folder or a stale build shows up here as a marker mismatch.
  const servedBuildId = await page.evaluate(() => window.__buildId)
  expect(servedBuildId, `the page under test is not the build of this run (its marker is ${servedBuildId}, this run is ${runBuildId}) — the harness output folder or build id collided with another run`).toBe(runBuildId)
  await page.waitForTimeout(400)
  await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
  const landed = await scrollToAnchorRowTop(page, oneCase.anchorRow, oneCase.targetY)
  expect(landed, `setup: anchor row ${oneCase.anchorRow} never landed at +${oneCase.targetY} px within the walk limit — a geometry problem, not a settle verdict`).toBe(true)
  await page.waitForTimeout(300)
  // The requested scroll must really move the list: read scrollTop synchronously
  // around the assignment, so a clamped or swallowed scroll fails HERE instead of
  // earning a "rest" verdict for a scroll that never happened.
  const scrolled = await page.evaluate(({ sel, d }) => {
    const list = document.querySelector(sel)
    if (!list) return null
    const before = list.scrollTop
    list.scrollTop += d
    return { before, after: list.scrollTop }
  }, { sel: LIST_SEL, d: oneCase.down })
  expect(scrolled, 'message list disappeared at the settle scroll').not.toBeNull()
  expect(scrolled!.after - scrolled!.before, `the requested ${oneCase.down} px scroll did not move the list by ${oneCase.down} px (moved ${scrolled!.after - scrolled!.before}) — the settle verdict below would describe a scroll that never happened`).toBe(oneCase.down)
  const settle = await page.evaluate((req: SettleRequest) => window.__scrollSettle(req), {
    listSel: LIST_SEL,
    codeIndex: oneCase.codeIndex,
    colouringTimeoutMs: 12_000,
    quietTimeoutMs: 8_000,
    intervalsMs: 1_000,
    intervals: 3,
  })
  return { errors, settle }
}

// Console errors and page errors that reach the page during a healthy run.
// Everything else fails the test. Every entry names its EXACT text prefix and
// why it is harmless; with the fixture answering every real address with a
// schema-valid response this list is empty — the harness fails loudly on any
// undeclared request, so a new address must be given a real answer here, not
// silenced on this list.
const ALLOWED_ERRORS: { prefix: string; why: string }[] = []

function expectAtRest(errors: string[], settle: SettleResult): void {
  const crash = errors.filter(e => /#185|Maximum update depth/i.test(e))
  expect(crash, `React maximum-update-depth crash observed (${crash.length} report(s)); first: ${crash[0] ?? '(none captured)'}`).toEqual([])
  const unexpected = errors.filter(e => !ALLOWED_ERRORS.some(a => e.startsWith(a.prefix)))
  expect(unexpected, `unexpected browser error(s) during the run (every console error and page error must be declared in ALLOWED_ERRORS with a reason, or fixed); first: ${unexpected[0] ?? '(none)'}${unexpected.length > 1 ? ` … and ${unexpected.length - 1} more` : ''}`).toEqual([])
  expect(settle.phase, `list did not come to rest after one scroll: phase=${settle.phase}, childList changes per 1 s interval=${JSON.stringify(settle.observedRates ?? settle.windowMutations ?? [])}, movements detected=${settle.movementCount ?? 0}${settle.lastMovement ? `, last movement: ${settle.lastMovement}` : ''}`).toBe('rest')
  expect(settle.windowMutations, 'childList changes per 1 s interval inside the at-rest window must be exactly zero').toEqual([0, 0, 0])
  expect(settle.signatureStable, 'row positions, drawn rows or total height changed inside the at-rest window').toBe(true)
  expect(settle.listPresentAtEnd, 'message list unmounted by the end of the run (error boundary tripped?)').toBe(true)
  expect(settle.failedTextPresent, 'error boundary rendered the FAILED screen').toBe(false)
}

test.describe('chat history scroll settle', () => {
  test('one scroll down over a just-highlighted code block settles the list without a maximum-update-depth crash (13-row reduced case)', async ({ browser }) => {
    const context = await browser.newContext({ viewport: VIEWPORT })
    const page = await context.newPage()
    try {
      const { errors, settle } = await runScrollCase(page, CASE_13)
      expectAtRest(errors, settle)
    } finally {
      await context.close()
    }
  })

  test('one downward scroll over mixed-height saved rows comes to rest (29-row case)', async ({ browser }) => {
    const context = await browser.newContext({ viewport: VIEWPORT })
    const page = await context.newPage()
    try {
      const { errors, settle } = await runScrollCase(page, CASE_29)
      expectAtRest(errors, settle)
    } finally {
      await context.close()
    }
  })
})
