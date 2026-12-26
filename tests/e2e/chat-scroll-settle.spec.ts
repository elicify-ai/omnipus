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
import type { useChatPreferencesStore } from '@/store/chatPreferences'

// Globals on the harness page. __store is set by the fixture's main.tsx, which
// declares the same type (both files typecheck in one program, so the two
// declarations must stay identical); __scrollSettle is injected by this spec's
// addInitScript before navigation; __buildId is compiled into the harness page
// from this run's HARNESS_BUILD_ID.
declare global {
  interface Window {
    __store: typeof useChatStore
    __prefs: typeof useChatPreferencesStore
    __setRowHeight: (index: number, px: number | null) => void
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

// C2 (CHECK round 4) — a long list with code blocks must still come to rest
// after the verbose switch, with the reader at the end. Measured on
// 0b74321eb7 (developer log 39f1, confirmed by the lead): 2,000 entries with
// the code block at the last or 11th-last row keep moving; 500 entries moved
// at one position only, so 2,000 with the two end positions is the smallest
// RELIABLE case. Both positions are covered so the verdict does not depend on
// luck.
//
// Real-store shape (measured live at 0b74321eb7): the store's reader window
// holds at most 500 rows (#1452 D1 trim + reading-position protection), so the
// cases drive a 2,000-ENTRY session whose reader window holds the newest 500
// rows (1500..1999) — no store bypass, no seeding. Row indices below are
// absolute entry indices; the reader's window is their tail.
//
// Composition: mostly 24 px user rows; every 4th row a delegate row ("d", the
// one row type the verbose switch re-wraps — its hidden badge appears and the
// unpinned row really grows); code rows ("k0") sprinkled through the list with
// the LAST one at the end or the 11th-last row. Before the switch the last rows
// are asserted drawn, highlighted and inside the viewport, so an empty list
// cannot pass.
function longListRows(lastCodeIndex: number): string {
  // Compact directive, expanded by the harness (tests/e2e/fixtures/
  // chat-scroll-settle-harness/main.tsx): 2,000 rows, a code row at 12 and
  // every 37th row after it and at lastCodeIndex, a delegate row every 4th
  // row, u24 otherwise; the ":kt" tail makes the code row at lastCodeIndex a
  // kt row (code PLUS one successful tool call), so the asserted code row is
  // itself re-wrapped by the verbose switch and the growth proof below can
  // watch THAT row grow. The 2,000 spelled-out tokens encode to an ~18-20 KB
  // URL hash — past Node's default 16 KB request-line limit, so the harness
  // server refused the navigation and every long case died before first paint.
  return `@long:2000:37:12:${lastCodeIndex}:kt`
}
// The virtualizer numbers rows by window index (0..499 for the 500-row reader
// window holding entries 1500..1999), so the code-block positions and the tail
// assertions below are window indices: window 499 = entry 1999 (last),
// window 489 = entry 1989 (11th-last).
const CASE_2000_END = { rows: longListRows(1999), codeIndex: 499, growthProof: 'highlight' as const }
const CASE_2000_11TH_LAST = { rows: longListRows(1989), codeIndex: 489, growthProof: 'unclipped' as const }
// The mid-list reader case never switches the verbose preference, so it needs
// no kt row of its own: it grows a plain row directly through the harness pin.
// It reuses the same 2,000-row composition WITHOUT the kt tail — the kt row's
// hidden tool call is verbose-case machinery and must not ride along (the
// 49p3 run: with the kt tail shared, this case failed its 1 px hold; the kt
// isolation here is part of the bisect evidence).
const CASE_2000_MIDLIST = { rows: '@long:2000:37:12:1999', codeIndex: null }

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
// Waits until the scroller's scrollTop has stopped moving (the anchor
// correction runs in layout effects right after a measurement, so a fixed
// sleep would either race it or waste seconds). Resolves with the settled
// scrollTop, whether quiet or timed out — callers assert the geometry after.
async function waitScrollStable(page: Page, quietMs = 250, timeoutMs = 6000): Promise<number> {
  return page.evaluate(({ sel, quietMs, timeoutMs }) => new Promise<number>(resolve => {
    const list = document.querySelector(sel)
    if (!list) { resolve(-1); return }
    let last = list.scrollTop
    let lastChange = performance.now()
    const started = performance.now()
    const tick = () => {
      const now = performance.now()
      if (Math.abs(list.scrollTop - last) > 0.5) { last = list.scrollTop; lastChange = now }
      if (now - lastChange >= quietMs || now - started > timeoutMs) { resolve(list.scrollTop); return }
      setTimeout(tick, 60)
    }
    tick()
  }), { sel: LIST_SEL, quietMs, timeoutMs })
}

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
  const hash = encodeURIComponent(JSON.stringify({ rows: oneCase.rows, h: LIST_H, w: LIST_W }))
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

/**
 * C2 runner: load a long list, enter history reading, scroll to the very end,
 * prove the last rows are really drawn/highlighted/visible, flip the real
 * verbose preference, then run the same rest check. The scroll and every tail
 * precondition fail HERE — never as a settle verdict.
 */
async function runVerboseCase(page: Page, oneCase: { rows: string; codeIndex: number; growthProof: 'highlight' | 'unclipped' }) {
  const errors: string[] = []
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
  page.on('pageerror', e => errors.push(e.stack || String(e)))
  await page.addInitScript(`window.__scrollSettle = ${SETTLE_PAGE_FN}`)
  const hash = encodeURIComponent(JSON.stringify({ rows: oneCase.rows, h: LIST_H, w: LIST_W }))
  await page.goto(`${harnessUrl}#${hash}`)
  await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
  if (await page.locator('[data-harness-fatal]').count()) {
    const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
    throw new Error(`harness startup failed before the list could render — the fatal state carries the original error: ${fatalText}`)
  }
  const servedBuildId = await page.evaluate(() => window.__buildId)
  expect(servedBuildId, `the page under test is not the build of this run (its marker is ${servedBuildId}, this run is ${runBuildId}) — the harness output folder or build id collided with another run`).toBe(runBuildId)
  // Growth proof (CHECK3 finding T1), part 1 — the 'highlight' variant only,
  // captured at the earliest moment, BEFORE the older fills: the directive's
  // kt tail row (the last code row, with its tool card) exists from the latest
  // page on, and its code block is still unhighlighted. Its data-index SHIFTS
  // while the fills grow the reader window (the newest-100 slice renders it at
  // index 99; the full 500-row window at 499), so the row is tracked by its
  // stable data-history-position instead. Part 2 (after measure + growth
  // assert) runs after the tail asserts below. The real growth mechanism is
  // the highlight: a code block is empty until shiki lands, then it grows —
  // the same height change the crash mechanism turns into the update loop.
  // (The verbose switch is NOT a growth mechanism for this row: read_file is
  // not in toolVisibility's hide-by-default list, so its card renders with
  // verbose off too — an earlier draft asserted switch growth and measured
  // 223.078125 px on both sides, 49p4.) Under the T1 defect the windowed row
  // wears another entry's fixed height:overflow:hidden pin and cannot grow.
  let growthBefore: { position: string; height: number; highlighted: boolean } | null = null
  if (oneCase.growthProof === 'highlight') {
    for (let attempt = 0; attempt < 20; attempt++) {
      growthBefore = await page.evaluate(() => {
        const last = window.__store.getState().messages.at(-1)
        const pos = last?.historyPosition
        if (!pos) return null
        const row = document.querySelector(`[data-testid="virtualized-message-list"] [data-history-position="${pos}"]`)
        if (!row) return null
        return { position: pos, height: row.getBoundingClientRect().height, highlighted: !!row.querySelector('pre.shiki') }
      })
      if (growthBefore) break
      await page.waitForTimeout(100)
    }
    expect(growthBefore, 'setup: the latest page never rendered its last (kt) row before the older fills — the highlight growth proof cannot run').not.toBeNull()
    expect(growthBefore!.highlighted, 'setup: the kt row was already highlighted before the growth proof could measure it — the row grew before the proof started (fixture timing), so the growth assert below would compare two finished states').toBe(false)
  }
  await page.waitForTimeout(400)
  await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
  // The session is served in legal 100-row pages. The reader itself holds the
  // store's own window ceiling of 500 rows (#1452 D1: every page apply trims
  // the union to 500 and defers a fill that would evict a protected drawn row),
  // so the loaded window is exactly the newest 500 rows of the 2,000-entry
  // session — rows 1500..1999 — and no store-bypassing seeding is used. Setup
  // fails loudly if the window never completes.
  // The older fills go through the store's own public loadOlderHistory action
  // (the same action the scroll-up path drives) instead of synthesized scroll
  // events: with the reader pinned at the end, a scroll-to-0 assignment races
  // the anchor correction back to the end and stops triggering fills.
  for (let round = 0; round < 30; round++) {
    const count = await page.evaluate(() => window.__store.getState().messages.length)
    if (count >= 500) break
    await page.evaluate(sid => window.__store.getState().loadOlderHistory(sid, { limit: 100, min_rows: 20 }), SID)
    await page.waitForTimeout(150)
  }
  const filled = await page.evaluate(() => window.__store.getState().messages.length)
  expect(filled, `setup: the older fills never loaded the reader's full 500-row window (loaded ${filled} rows)`).toBe(500)
  const landed = await page.evaluate(sel => {
    const list = document.querySelector(sel)
    if (!list) return null
    const before = list.scrollTop
    list.scrollTop = list.scrollHeight
    return { before, after: list.scrollTop, distanceToEnd: list.scrollHeight - list.scrollTop - list.clientHeight }
  }, LIST_SEL)
  expect(landed, 'message list disappeared during the scroll to the end').not.toBeNull()
  // The reader may already sit at the end (the reading pin holds it through
  // the older fills), so the scroll-to-end can be a small correction; the end
  // position itself is the oracle, not the distance moved.
  expect(landed!.distanceToEnd, 'the reader never reached the end of the list — the settle verdict below would not describe an end reader').toBeLessThanOrEqual(1)
  const tail = await page.evaluate(({ sel, codeIndex }) => {
    const list = document.querySelector(sel)
    if (!list) return null
    const listRect = list.getBoundingClientRect()
    const code = list.querySelector(`[data-index="${codeIndex}"]`)
    const lastRow = [...list.querySelectorAll('[data-index]')].at(-1)
    const inside = (el: Element) => {
      const r = el.getBoundingClientRect()
      return r.height > 0 && r.bottom > listRect.top + 1 && r.top < listRect.bottom - 1
    }
    return {
      drawnCount: list.querySelectorAll('[data-index]').length,
      lastIndexDrawn: lastRow?.getAttribute('data-index') ?? null,
      lastRowVisible: lastRow ? inside(lastRow) : false,
      codeDrawn: !!code,
      codeHighlighted: !!code?.querySelector('pre.shiki'),
      codeVisible: code ? inside(code) : false,
    }
  }, { sel: LIST_SEL, codeIndex: oneCase.codeIndex })
  expect(tail, 'message list disappeared before the tail assertions').not.toBeNull()
  expect(tail!.drawnCount, 'a drawn window is mounted, not an empty list').toBeGreaterThan(0)
  expect(tail!.lastIndexDrawn, 'the very last row of the reader window is drawn (an empty or truncated list cannot pass)').toBe('499')
  expect(tail!.lastRowVisible, 'the last drawn row is inside the viewport').toBe(true)
  expect(tail!.codeDrawn, 'the last code row is drawn').toBe(true)
  expect(tail!.codeVisible, 'the last code row is inside the viewport').toBe(true)
  expect(tail!.codeHighlighted, 'the last code row finished highlighting (pre.shiki present)').toBe(true)
  // Growth proof (CHECK3 finding T1), part 2 — the harness pins must map to
  // the window index so THIS code row carries its own kt shape. Two variants:
  // 'highlight' (the last-row case): the row tracked by its stable
  // data-history-position must have GROWN across its highlight (part 1
  // measured it unhighlighted, before the fills). Under the T1 defect the
  // windowed row wears another entry's fixed 24 px height:overflow:hidden pin
  // and cannot grow at all. 'unclipped' (the 11th-last case): the row mounts
  // mid-fill, so its unhighlighted state cannot be captured honestly; instead
  // the row must carry its own natural shape — no overflow:hidden clip
  // (rect.height ≥ scrollHeight − 2), a real code row's height (the u24-style
  // clip pins 24 px), and its highlighted code fully inside the row box.
  if (oneCase.growthProof === 'highlight') {
    const growthAfter = await page.evaluate(pos => {
      const row = document.querySelector(`[data-testid="virtualized-message-list"] [data-history-position="${pos}"]`)
      if (!row) return null
      return { height: row.getBoundingClientRect().height, highlighted: !!row.querySelector('pre.shiki') }
    }, growthBefore!.position)
    expect(growthAfter, 'the kt row left the drawn set before the growth proof finished').not.toBeNull()
    expect(growthAfter!.highlighted, 'the kt row never finished highlighting — the growth assert would compare two unhighlighted states').toBe(true)
    expect(growthAfter!.height - growthBefore!.height, `the last code row must really grow across its highlight (before ${growthBefore!.height} px, after ${growthAfter!.height} px) — a row that cannot grow is wearing another entry's fixed height:overflow:hidden pin (the T1 defect: entry 1989 got entry 489's height), and the rest verdict below would not describe a list whose code rows re-wrap`).toBeGreaterThan(10)
  } else {
    const own = await page.evaluate(({ sel, codeIdx }) => {
      const row = document.querySelector(`${sel} [data-index="${codeIdx}"]`)
      if (!row) return null
      const rect = row.getBoundingClientRect()
      const pre = row.querySelector('pre.shiki')
      const listRect = document.querySelector(sel)?.getBoundingClientRect()
      return {
        height: rect.height,
        scrollHeight: row.scrollHeight,
        highlighted: !!pre,
        preInsideRow: !!pre && !!listRect && pre.getBoundingClientRect().bottom <= rect.bottom + 1 && rect.height >= 180,
      }
    }, { sel: LIST_SEL, codeIdx: oneCase.codeIndex })
    expect(own, 'the asserted code row (window index) is not drawn — the growth proof cannot run').not.toBeNull()
    expect(own!.highlighted, 'the asserted code row never finished highlighting — the unclipped proof would describe an unfinished row').toBe(true)
    expect(own!.height, `the asserted code row (window ${oneCase.codeIndex}) must be a real code row, not a 24 px clip (the T1 defect: the windowed row wears another entry's fixed height) — measured ${own!.height} px`).toBeGreaterThanOrEqual(180)
    expect(own!.height, `the asserted code row (window ${oneCase.codeIndex}) must not be clipped by overflow:hidden: its box (${own!.height} px) must show its whole content (${own!.scrollHeight} px) — under the T1 defect the row wears another entry's fixed height:overflow:hidden pin and its code cannot grow or render`).toBeGreaterThanOrEqual(own!.scrollHeight - 2)
    expect(own!.preInsideRow, `the asserted code row's highlighted code must sit fully inside the row's own box (window ${oneCase.codeIndex}) — a clipped row hides its code`).toBe(true)
  }
  await page.evaluate(() => window.__prefs.getState().setVerboseChatEnabled(true))
  await page.waitForTimeout(400)
  const settle = await page.evaluate((req: SettleRequest) => window.__scrollSettle(req), {
    listSel: LIST_SEL,
    codeIndex: null, // The last code row's highlighting was proven before the switch.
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

  test('a 2,000-entry session (reader window: newest 500 rows) comes to rest after the verbose switch with the reader at the end (last code block at the last row)', async ({ browser }) => {
    test.setTimeout(180_000)
    const context = await browser.newContext({ viewport: VIEWPORT })
    const page = await context.newPage()
    try {
      const { errors, settle } = await runVerboseCase(page, CASE_2000_END)
      expectAtRest(errors, settle)
    } finally {
      await context.close()
    }
  })

  test('a 2,000-entry session (reader window: newest 500 rows) comes to rest after the verbose switch with the reader at the end (last code block at the 11th-last row)', async ({ browser }) => {
    test.setTimeout(180_000)
    const context = await browser.newContext({ viewport: VIEWPORT })
    const page = await context.newPage()
    try {
      const { errors, settle } = await runVerboseCase(page, CASE_2000_11TH_LAST)
      expectAtRest(errors, settle)
    } finally {
      await context.close()
    }
  })

  test('a person reading mid-list keeps their row in place while a drawn row above them grows to 400 px and shrinks to 120 px (within 1 px)', async ({ browser }) => {
    test.setTimeout(180_000)
    const context = await browser.newContext({ viewport: VIEWPORT })
    const page = await context.newPage()
    try {
      const errors: string[] = []
      page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
      page.on('pageerror', e => errors.push(e.stack || String(e)))
      const hash = encodeURIComponent(JSON.stringify({ rows: CASE_2000_MIDLIST.rows, h: LIST_H, w: LIST_W }))
      await page.goto(`${harnessUrl}#${hash}`)
      await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
      if (await page.locator('[data-harness-fatal]').count()) {
        const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
        throw new Error(`harness startup failed before the list could render — the fatal state carries the original error: ${fatalText}`)
      }
      const servedBuildId = await page.evaluate(() => window.__buildId)
      expect(servedBuildId, `the page under test is not the build of this run (its marker is ${servedBuildId}, this run is ${runBuildId}) — the harness output folder or build id collided with another run`).toBe(runBuildId)
      await page.waitForTimeout(400)
      await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
      // Same fill the C2 cases use: the verdict must describe the reader's
      // full 500-row window of the 2,000-entry session, never a lucky remnant.
      // The older fills go through the store's own public loadOlderHistory
      // action (the same action the scroll-up path drives) instead of
      // synthesized scroll events: with the reader pinned at the end, a
      // scroll-to-0 assignment races the anchor correction back to the end and
      // stops triggering fills.
      for (let round = 0; round < 30; round++) {
        const count = await page.evaluate(() => window.__store.getState().messages.length)
        if (count >= 500) break
        await page.evaluate(sid => window.__store.getState().loadOlderHistory(sid, { limit: 100, min_rows: 20 }), SID)
        await page.waitForTimeout(150)
      }
      const filled = await page.evaluate(() => window.__store.getState().messages.length)
      expect(filled, `setup: the older fills never loaded the reader's full 500-row window (loaded ${filled} rows)`).toBe(500)

      const READER_ROW = 200 // Window index of the row the person reads (entry 1700).
      const CHANGED_ROW = READER_ROW - 8 // A drawn row above them, same shape as the developer's trace 39h1.
      // The read row is placed at the viewport MIDDLE (374 px of the 749 px
      // list), not at its top: virtual-core itself compensates item-size
      // changes for rows ENTIRELY ABOVE the fold (applyScrollAdjustment,
      // virtual-core index.js `itemStart + itemSize <= scrollOffsetWithAdj`),
      // so with the read row at the top the browser would hold the read row
      // through the library's own adjustment and the product's anchor
      // correction would be masked (mutant run 40s2: the anchor mutant passed
      // this test at the top, killed it in jsdom). Mid-viewport keeps the
      // changed row inside the viewport, below the fold, where the product's
      // correction is the live mechanism — the same zone the jsdom anchor
      // tests occupy.
      // The walk below only reaches rows that are already drawn. From the top
      // of the 500-row window row 1700 is not, so jump proportionally first
      // (uniform pinned heights make scrollHeight/rows a fair per-row guess;
      // row 1700 sits 200 rows into the 500-row window), which mounts the
      // neighbourhood and lets the walk refine from there.
      await page.evaluate(sel => {
        const list = document.querySelector(sel)
        if (list) list.scrollTop = Math.floor(list.scrollHeight * (200 / 500))
      }, LIST_SEL)
      await page.waitForTimeout(300)
      const landed = await scrollToAnchorRowTop(page, READER_ROW, 374)
      expect(landed, `setup: reader row ${READER_ROW} never landed at the viewport middle within the walk limit — a geometry problem, not an anchor verdict`).toBe(true)
      await waitScrollStable(page)
      const readRowTop = () => page.evaluate(({ sel, k }) => {
        const list = document.querySelector(sel)
        const row = list?.querySelector(`[data-index="${k}"]`)
        if (!list || !row) return null
        return row.getBoundingClientRect().top - list.getBoundingClientRect().top
      }, { sel: LIST_SEL, k: READER_ROW })
      // The pin's application is proven through the harness stylesheet (the
      // same CSSOM the pin wrote), not through the row's measured box: on the
      // defective path the throw can unmount the changed row itself, and the
      // verdict must then say "thrown", not "pin missing".
      const pinApplied = (px: number) => page.evaluate(({ k, px }) => {
        for (const sheet of document.adoptedStyleSheets) {
          for (const rule of Array.from(sheet.cssRules)) {
            const text = rule.cssText
            if (text.includes(`[data-index="${k}"]`) && text.includes(`height: ${px}px`)) return true
          }
        }
        return false
      }, { k: CHANGED_ROW, px })
      const topBefore = await readRowTop()
      expect(topBefore, 'the read row is drawn before the change').not.toBeNull()
      expect(Math.abs(topBefore! - 374), 'setup: the read row sits at the viewport middle (within 2 px of the walk target)').toBeLessThanOrEqual(2)

      // Grow the row above the reader to 400 px through the harness stylesheet
      // (a real CSS height change — the ResizeObserver and the real layout see
      // it exactly as a user-visible re-wrap), let the list settle, then the
      // read row must be where it was: at most 1 px of drift.
      await page.evaluate(idx => window.__setRowHeight(idx, 400), CHANGED_ROW)
      await waitScrollStable(page)
      expect(await pinApplied(400), `setup: the harness pin did not take effect — row ${CHANGED_ROW} must really be pinned to 400 px before the anchor verdict means anything`).toBe(true)
      const topAfterGrow = await readRowTop()
      expect(topAfterGrow, `the read row (row ${READER_ROW}) is no longer drawn after the row above it grew — the reader was thrown out of view`).not.toBeNull()
      expect(Math.abs(topAfterGrow! - topBefore!), `while reading row ${READER_ROW}, a drawn row ${CHANGED_ROW} above growing 24 -> 400 px must leave the read row within 1 px of where it was (moved ${topAfterGrow! - topBefore!} px) — the reader must not be thrown by another row's re-wrap`).toBeLessThanOrEqual(1)

      // Then the same row shrinks to 120 px; the average drops, the estimated
      // rows above the reader ride it down, and the read row still stays put.
      await page.evaluate(idx => window.__setRowHeight(idx, 120), CHANGED_ROW)
      await waitScrollStable(page)
      expect(await pinApplied(120), `setup: the harness pin did not take effect — row ${CHANGED_ROW} must really be pinned to 120 px after the shrink`).toBe(true)
      const topAfterShrink = await readRowTop()
      expect(topAfterShrink, `the read row (row ${READER_ROW}) is no longer drawn after the row above it shrank — the reader was thrown out of view (the developer's trace: the canvas ends above the reader)`).not.toBeNull()
      expect(Math.abs(topAfterShrink! - topBefore!), `while reading row ${READER_ROW}, the row above shrinking 400 -> 120 px must leave the read row within 1 px of where it was (moved ${topAfterShrink! - topBefore!} px) — the reader must not be thrown far up`).toBeLessThanOrEqual(1)
      const crash = errors.filter(e => /#185|Maximum update depth/i.test(e))
      expect(crash, `React maximum-update-depth crash observed during the height changes (${crash.length} report(s)); first: ${crash[0] ?? '(none captured)'}`).toEqual([])
      // CHECK3 finding T4: not only the #185 diagnostic — EVERY console error
      // and page error fails this case unless it is declared in
      // ALLOWED_ERRORS with a reason. The list is empty: the harness answers
      // every real address with a schema-valid response, so a healthy run
      // emits nothing, and an unexpected error must never pass silently.
      const unexpected = errors.filter(e => !ALLOWED_ERRORS.some(a => e.startsWith(a.prefix)))
      expect(unexpected, `unexpected browser error(s) during the height changes (every console error and page error must be declared in ALLOWED_ERRORS with a reason, or fixed); first: ${unexpected[0] ?? '(none)'}${unexpected.length > 1 ? ` … and ${unexpected.length - 1} more` : ''}`).toEqual([])
    } finally {
      await context.close()
    }
  })
})
