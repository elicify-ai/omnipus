// Chat history scroll-settle (regression pins for the maximum-update-depth crash).
//
// User-facing behaviour under test: scrolling through saved messages never crashes
// the chat, and after one scroll the list comes to rest.
//
// The original crash: a late row resize changed the drawn-row average, which
// discarded measurements and moved the drawn range. Repeated remounts and
// re-measurement could keep scheduling updates until React threw #185. Code
// now keeps its height across colouring; this suite still drives the real list.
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
import { test, expect, type Page, type Route } from '@playwright/test'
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
// row 12 (the code block) is then the last extra row below the drawn range.
// This case observes its colouring and waits for the real list to settle.
const CASE_13_ROWS = 'u75,0,0,0,0,0,u800,u800,0,0,0,0,k0'
const CASE_13 = { rows: CASE_13_ROWS, anchorRow: 6, targetY: 40, down: 100, codeIndex: 12 }
// Case 2 — a 29-row list of mixed real row heights (fractional pixel heights are
// numbers measured from ordinary rows, the text itself is synthetic). After the
// single 120 px scroll down the same update loop runs on without ever throwing:
// React's update counter reaches zero once per turn, so the visible defect is not
// the crash but a list that never stops changing. At rest is therefore the oracle.
const CASE_29_ROWS = '0,u247.0625,a433.265625t,a75.578125,0,0,a75.578125,0,0,0,u48,0,0,u24,0,a729.109375t,0,u48,0,0,u24,0,a1110.546875t,u127.625,0,k223.53125t,u147.53125,0,k203.625t'
const CASE_29 = { rows: CASE_29_ROWS, anchorRow: 15, targetY: 40, down: 120, codeIndex: null }

// A long list with code blocks must still come to rest
// after the verbose switch, with the reader at the end. Measured on
// 0b74321eb7: 2,000 entries with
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
  // a natural-height code row we can track through window index changes. The
  // read_file card is present even with verbose off. The spelled-out tokens encode to an ~18-20 KB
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
// hidden tool call is verbose-case machinery and must not ride along (with
// the kt tail shared, this case failed its 1 px hold; the kt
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
        // completes the container shows plain code, with no highlighted <pre>.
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
  // Build identity: the page this test drives must be the build THIS run produced — a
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

// A clean-up fault must neither hang the test nor replace the check's own error;
// waiting for the held theme request and route removal is capped at this limit.
const THEME_CLEANUP_LIMIT_MS = 2_000

// Hold only the real theme asset at the browser transport edge. The production
// highlighter still loads/tokenizes/renders normally after the first height read.
async function holdHighlightTheme(page: Page) {
  let release!: () => void
  const ready = new Promise<void>(resolve => { release = resolve })
  const requests: string[] = []
  const running = new Set<Promise<void>>()
  const handler = (route: Route) => {
    requests.push(route.request().url())
    const task = (async () => {
      const response = await route.fetch()
      await ready
      await route.fulfill({ response })
    })()
    running.add(task)
    void task.catch(() => {}).finally(() => running.delete(task))
    return task
  }
  const pattern = '**/assets/vitesse-dark-*.js'
  await page.route(pattern, handler)
  return {
    requests, release,
    // Reports a clean-up fault instead of throwing it, so the caller can report
    // it beside the check's own failure and never in place of it.
    dispose: async (): Promise<Error | null> => {
      release()
      const cleanup = (async () => {
        // Let the running handler finish before removing the route; otherwise its
        // "Route is already handled!" error hides the check that ended the test.
        while (running.size > 0) await Promise.allSettled([...running])
        await page.unroute(pattern, handler)
      })()
      const outcome = cleanup.then<Error | null, Error | null>(
        () => null,
        (error: unknown) => (error instanceof Error ? error : new Error(String(error))),
      )
      let timer: ReturnType<typeof setTimeout> | undefined
      const limit = new Promise<Error>(resolveLimit => {
        timer = setTimeout(
          () => resolveLimit(new Error(`did not finish within ${THEME_CLEANUP_LIMIT_MS} ms`)),
          THEME_CLEANUP_LIMIT_MS,
        )
      })
      void outcome.finally(() => clearTimeout(timer))
      const fault = await Promise.race([outcome, limit])
      return fault === null ? null : new Error(`held theme route clean-up: ${fault.message}`)
    },
  }
}

// Attach a clean-up fault to a failed check as a secondary error, so the check's
// own error stays first and the clean-up fault is reported in addition.
function withCleanupError(checkError: unknown, cleanupError: Error | null): unknown {
  if (!cleanupError) return checkError
  const primary = checkError instanceof Error ? checkError : new Error(String(checkError))
  const existing = (primary as Error & { errors?: unknown[] }).errors
  ;(primary as Error & { errors?: unknown[] }).errors = [...(Array.isArray(existing) ? existing : []), cleanupError]
  return primary
}

async function readLastCodeRow(page: Page, position?: string, measureNatural = false) {
  return page.evaluate(({ sel, position, measureNatural }) => {
    const pos = position ?? window.__store.getState().messages.at(-1)?.historyPosition
    if (!pos) return null
    const row = document.querySelector<HTMLElement>(`${sel} [data-index][data-history-position="${pos}"]`)
    if (!row) return null
    const box = row.getBoundingClientRect()
    const pre = row.querySelector('pre.shiki')
    const code = pre ?? row.querySelector('[data-testid="shiki-container"]')
    const codeBox = code?.getBoundingClientRect()
    const codeContainer = row.querySelector('[data-testid="shiki-container"]')
    const fallback = codeContainer ? getComputedStyle(codeContainer, '::before') : null
    const scrollHeight = row.scrollHeight
    const plainSource = fallback?.display === 'block' && fallback.visibility === 'visible' ? fallback.content : ''
    const viewport = row.closest(sel)!.getBoundingClientRect()
    let naturalHeight: number | null = null
    if (measureNatural) {
      // Measure a copy at the same width and in the same CSS context, but
      // without the outer height pin. A drawn row's scrollHeight alone cannot
      // detect a too-tall pin: it includes the extra blank space.
      const reference = row.cloneNode(true) as HTMLElement
      reference.removeAttribute('data-history-anchor')
      reference.removeAttribute('data-history-position')
      Object.assign(reference.style, {
        position: 'absolute', top: '0', left: '-10000px', visibility: 'hidden',
        boxSizing: 'border-box', width: `${box.width}px`,
      })
      reference.style.setProperty('height', 'auto', 'important')
      reference.style.setProperty('min-height', '0', 'important')
      reference.style.setProperty('max-height', 'none', 'important')
      row.parentElement!.append(reference)
      try { naturalHeight = reference.getBoundingClientRect().height }
      finally { reference.remove() }
    }
    return {
      position: pos, index: Number(row.dataset.index), height: box.height, scrollHeight, naturalHeight,
      highlighted: !!pre, visible: getComputedStyle(row).visibility === 'visible', plainSource,
      codeInsideRow: !!codeBox && codeBox.height > 0 && codeBox.top >= box.top - 1 && codeBox.bottom <= box.bottom + 1,
      codeInsideViewport: !!codeBox && codeBox.top >= viewport.top - 1 && codeBox.bottom <= viewport.bottom + 1,
    }
  }, { sel: LIST_SEL, position, measureNatural })
}

function expectNaturalLastCodeRow(row: NonNullable<Awaited<ReturnType<typeof readLastCodeRow>>>, phase: string) {
  expect(row.height, `${phase}: the last code row must be at least 180 px, not another entry's 24 px pin (measured ${row.height} px)`).toBeGreaterThanOrEqual(180)
  expect(row.height, `${phase}: the last code row must show its whole content, not clip it with overflow:hidden`).toBeGreaterThanOrEqual(row.scrollHeight - 2)
  expect(row.codeInsideRow, `${phase}: the whole code body must sit inside the last row's own box`).toBe(true)
  if (row.naturalHeight === null) throw new Error(`${phase}: the reference height was not measured`)
  // One CSS pixel is the existing browser geometry envelope, not extra room
  // for a fixed-height row to be either shorter or taller than its own content.
  expect(Math.abs(row.height - row.naturalHeight), `${phase}: ${row.height}px drawn height must match ${row.naturalHeight}px natural height`).toBeLessThanOrEqual(1)
}

/**
 * Load a long list, enter history reading, scroll to the very end,
 * prove the last rows are really drawn/highlighted/visible, flip the real
 * verbose preference, then run the same rest check. The scroll and every tail
 * precondition fail HERE — never as a settle verdict.
 */
async function runVerboseCase(
  page: Page,
  oneCase: { rows: string; codeIndex: number; growthProof: 'highlight' | 'unclipped' },
): Promise<{ errors: string[]; settle: SettleResult }> {
  const themeGate = oneCase.growthProof === 'highlight' ? await holdHighlightTheme(page) : null
  let result: { errors: string[]; settle: SettleResult } | null = null
  let checkError: unknown
  let failed = false
  try {
    const errors: string[] = []
    page.on('console', m => { if (m.type() === 'error') errors.push(m.text()) })
    page.on('pageerror', e => errors.push(e.stack || String(e)))
    await page.addInitScript(`window.__scrollSettle = ${SETTLE_PAGE_FN}`)
    const hash = encodeURIComponent(JSON.stringify({ rows: oneCase.rows, h: LIST_H, w: LIST_W }))
    await page.goto(`${harnessUrl}#${hash}`, { waitUntil: 'domcontentloaded' })
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    if (await page.locator('[data-harness-fatal]').count()) {
      const fatalText = await page.locator('[data-harness-fatal]').first().textContent()
      throw new Error(`harness startup failed before the list could render — the fatal state carries the original error: ${fatalText}`)
    }
    const servedBuildId = await page.evaluate(() => window.__buildId)
    expect(servedBuildId, `the page under test is not the build of this run (its marker is ${servedBuildId}, this run is ${runBuildId}) — the harness output folder or build id collided with another run`).toBe(runBuildId)
    // Follow the same saved row from the latest page into the shifted window.
    // Keep the theme held until the row is measured at its new window index,
    // where it could accidentally pick up a neighbour's fixed-height rule.
    let lastCodePosition: string | undefined
    if (themeGate) {
      await expect.poll(async () => (await readLastCodeRow(page))?.index, {
        message: 'setup: the latest page draws its last code row at index 99 before the older fills',
      }).toBe(99)
      const latest = await readLastCodeRow(page, undefined, true)
      expect(latest, 'setup: the last code row remains drawn before the older fills').not.toBeNull()
      expect(latest!.highlighted, 'setup: the latest code row must start before colouring').toBe(false)
      expect(latest!.index, 'the geometry is sampled at index 99 before fills move the row').toBe(99)
      expect(latest!.visible, 'the original saved code row is visible at index 99').toBe(true)
      expect(latest!.codeInsideViewport, 'the pending code body fits in the viewport at index 99').toBe(true)
      expectNaturalLastCodeRow(latest!, 'latest page at index 99')
      expect(latest!.plainSource, 'at index 99 the pending code shows the original source').toContain('one line')
      lastCodePosition = latest!.position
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
    let pendingCodeRow: Awaited<ReturnType<typeof readLastCodeRow>> = null
    if (themeGate) {
      await expect.poll(async () => {
        const row = await readLastCodeRow(page, lastCodePosition!)
        return row?.visible ? row.index : null
      }, { message: 'setup: the same last code row is visible at its new window index' }).toBe(oneCase.codeIndex)
      pendingCodeRow = await readLastCodeRow(page, lastCodePosition!, true)
      expect(pendingCodeRow, 'setup: the last code row is drawn after the window moves').not.toBeNull()
      expect(pendingCodeRow!.highlighted, 'setup: the row must still be awaiting colouring for the first height measurement').toBe(false)
      expect(themeGate.requests.length, 'setup: the actual highlight theme request is held').toBeGreaterThan(0)
      expectNaturalLastCodeRow(pendingCodeRow!, 'before colouring')
      expect(pendingCodeRow!.plainSource, 'before colouring the row shows the original plain code').toContain('one line')
      themeGate.release()
      await page.locator(`${LIST_SEL} [data-index="${oneCase.codeIndex}"] pre.shiki`).waitFor({ state: 'attached', timeout: 12_000 })
    }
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
    // The last-row case checks its own natural geometry on both sides of
    // colouring. The 11th-last case mounts mid-fill and checks its coloured shape.
    if (themeGate) {
      const after = await readLastCodeRow(page, lastCodePosition!, true)
      expect(after, 'the same last code row stays drawn after colouring').not.toBeNull()
      expect(after!.index, 'the same last code row is still at its shifted window index').toBe(oneCase.codeIndex)
      expect(after!.highlighted, 'the last code row really finished colouring').toBe(true)
      expectNaturalLastCodeRow(after!, 'after colouring')
      expect(after!.plainSource, 'highlighting no longer paints a second copy of the plain source').toBe('')
      const before = pendingCodeRow!.height
      console.log(`last code row at shifted window index ${after!.index}: ${before} → ${after!.height} px across colouring`)
      expect(Math.abs(after!.height - before), 'the last code row keeps its own natural height across colouring (within 1 px)').toBeLessThanOrEqual(1)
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
      expect(own!.height, `the asserted code row (window ${oneCase.codeIndex}) must be a real code row, not a 24 px clip (the windowed row wears another entry's fixed height) — measured ${own!.height} px`).toBeGreaterThanOrEqual(180)
      expect(own!.height, `the asserted code row (window ${oneCase.codeIndex}) must not be clipped by overflow:hidden: its box (${own!.height} px) must show its whole content (${own!.scrollHeight} px) — with a misindexed pin the row wears another entry's fixed height:overflow:hidden pin and its code cannot grow or render`).toBeGreaterThanOrEqual(own!.scrollHeight - 2)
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
    result = { errors, settle }
  } catch (error) {
    failed = true
    checkError = error
  }
  const cleanupError = themeGate
    ? await themeGate.dispose().catch((error: unknown) => (error instanceof Error ? error : new Error(String(error))))
    : null
  if (failed) throw withCleanupError(checkError, cleanupError)
  if (cleanupError) throw cleanupError
  return result!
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

// Measure the union of the actually drawn rows inside the visible content
// band. IntersectionObserver samples browser layout after its normal frame;
// neither the virtualizer's range nor its estimate is consulted by the oracle.
type PhysicalRow = { index: number; position: string; top: number; bottom: number; height: number }
type GestureFrame = {
  elapsed: number; scrollTop: number; scrollHeight: number; viewportHeight: number; distanceToEnd: number
  first: PhysicalRow | null; held: PhysicalRow | null; row95: PhysicalRow | null; last: PhysicalRow | null
  drawn: number[]; connected: boolean; sources: number
}
type GestureGeometry = {
  beforeGeometry: Omit<GestureFrame, 'elapsed'>
  immediate: GestureFrame; heldPosition: string | null; samples: GestureFrame[]; afterOneSecondFrames: number
}

type CoverageFrame = {
  covered: number; expected: number; viewportCovered: number; viewportExpected: number
  scrollTop: number; distanceToEnd: number; viewportHeight: number
  paddingTop: number; paddingBottom: number; rows: number[]
}

async function visibleCoverageFrames(page: Page, count: number) {
  return page.evaluate(async ({ sel, count }) => {
    const list = document.querySelector<HTMLElement>(sel)
    if (!list) throw new Error('conversation list disappeared before coverage sampling')
    const samples: CoverageFrame[] = []
    for (let frame = 0; frame < count; frame++) {
      samples.push(await new Promise<CoverageFrame>(resolve => requestAnimationFrame(() => {
        const drawn = [...list.querySelectorAll<HTMLElement>('[data-index]')]
        const observer = new IntersectionObserver(records => {
          const box = records.find(record => record.target === list)!.boundingClientRect
          const canvas = list.querySelector('[data-history-content]')!.getBoundingClientRect()
          const top = Math.max(box.top, canvas.top)
          const bottom = Math.min(box.top + list.clientHeight, canvas.bottom)
          const bands = records.filter(record => record.target !== list).map(record => record.boundingClientRect)
            .filter(rect => rect.height > 0).map(rect => [Math.max(top, rect.top), Math.min(bottom, rect.bottom)] as const)
            .filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])
          let covered = 0, end = top
          for (const [a, b] of bands) { covered += Math.max(0, b - Math.max(a, end)); end = Math.max(end, b) }
          // Keep the original canvas-clipped oracle above. The additional band
          // cannot excuse a short product canvas: only the real edges allow16/8px.
          const distanceToEnd = list.scrollHeight - list.scrollTop - list.clientHeight
          const viewportTop = box.top + (list.scrollTop <= 1 ? 16 : 0)
          const viewportBottom = box.top + list.clientHeight - (distanceToEnd <= 1 ? 8 : 0)
          const viewportBands = records.filter(record => record.target !== list).map(record => record.boundingClientRect)
            .filter(rect => rect.height > 0).map(rect => [Math.max(viewportTop, rect.top), Math.min(viewportBottom, rect.bottom)] as const)
            .filter(([a, b]) => b > a).sort((a, b) => a[0] - b[0])
          let viewportCovered = 0, viewportEnd = viewportTop
          for (const [a, b] of viewportBands) { viewportCovered += Math.max(0, b - Math.max(a, viewportEnd)); viewportEnd = Math.max(viewportEnd, b) }
          const css = getComputedStyle(list)
          observer.disconnect()
          resolve({ covered, expected: Math.max(0, bottom - top), viewportCovered, viewportExpected: viewportBottom - viewportTop,
            scrollTop: list.scrollTop, distanceToEnd, viewportHeight: list.clientHeight,
            paddingTop: Number.parseFloat(css.paddingTop), paddingBottom: Number.parseFloat(css.paddingBottom), rows: drawn.map(row => Number(row.dataset.index)) })
        })
        observer.observe(list)
        for (const row of drawn) observer.observe(row)
      })))
    }
    return samples
  }, { sel: LIST_SEL, count })
}

function expectFixedViewportCoverage(sample: CoverageFrame, phase: string): void {
  expect(sample.viewportHeight, `${phase}: the actual viewport is800px high`).toBe(800)
  expect(sample.paddingTop, `${phase}: only16px of genuine top padding is specified`).toBe(16)
  expect(sample.paddingBottom, `${phase}: only8px of genuine end padding is specified`).toBe(8)
  expect(sample.viewportExpected, `${phase}: the independent viewport band is nonempty`).toBeGreaterThan(0)
  expect(sample.viewportCovered, `${phase}: fixed viewport coverage${sample.viewportCovered}/${sample.viewportExpected}px; original canvas coverage${sample.covered}/${sample.expected}px`).toBeGreaterThanOrEqual(sample.viewportExpected - 1)
}

async function readPhysicalRowHeights(page: Page) {
  return page.locator(`${LIST_SEL} [data-index]`).evaluateAll(elements => elements.map(element => ({
    index: Number((element as HTMLElement).dataset.index),
    height: element.getBoundingClientRect().height,
    cssHeight: getComputedStyle(element).height,
  })))
}

function expectPhysicalRowHeights(physical: Awaited<ReturnType<typeof readPhysicalRowHeights>>, heights: number[], phase: string) {
  expect(physical.length, `precondition: ${phase} draws real rows whose heights can be measured`).toBeGreaterThan(0)
  for (const row of physical) {
    expect(row.cssHeight, `precondition: ${phase} source${row.index} has its specified CSS height`).toBe(`${heights[row.index]}px`)
    // Transformed coordinates can lose fractional precision when DOMRect subtracts
    // two large positions. Only this fixture check permits1/1024px; coverage does not.
    expect(Math.abs(row.height - heights[row.index]!), `precondition: ${phase} source${row.index} has its specified physical height (${row.height}px)`).toBeLessThanOrEqual(1 / 1024)
  }
}

async function openShortRows(page: Page, mixed: boolean) {
  const errors: string[] = []
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  page.on('pageerror', error => errors.push(error.stack || String(error)))
  const heights = Array.from({ length: 100 }, (_, index) => mixed && index >= 70 ? 80 : 20)
  await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify({ rows: heights.map(height => `a${height}`), h: 800, w: 1180 }))}`)
  await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
  const openedAt = Date.now()
  expect(await page.locator('[data-harness-fatal]').count(), 'opening the synthetic history does not render an error page').toBe(0)
  expect(await page.evaluate(() => window.__buildId), 'the short-row test drives its own build').toBe(runBuildId)
  expect(await page.evaluate(() => window.__store.getState().messages.length), 'all100 saved sources really loaded through the history adapter').toBe(100)
  expectPhysicalRowHeights(await readPhysicalRowHeights(page), heights, 'opening')
  const end = await page.evaluate(sel => {
    const list = document.querySelector<HTMLElement>(sel)!
    return { distance: list.scrollHeight - list.scrollTop - list.clientHeight, last: list.querySelector('[data-index="99"]') !== null }
  }, LIST_SEL)
  expect(end.last, 'precondition: the chat opens with its newest saved row drawn').toBe(true)
  expect(end.distance, 'precondition: the chat opens at its recent end').toBeLessThanOrEqual(1)
  return { errors, heights, openedAt }
}

test('two native clamps at the loaded end keep the saved text in place', async ({ browser }) => {
  const context = await browser.newContext({ viewport: VIEWPORT })
  const page = await context.newPage()
  try {
    const errors: string[] = []
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    page.on('pageerror', error => errors.push(error.stack || String(error)))
    // Use the real normal-flow fallback so the browser clamps directly when
    // content shrinks, without a virtualizer first moving the scroll position.
    await page.addInitScript(() => { Reflect.set(window, 'ResizeObserver', undefined) })
    const count = 40
    const height = 80
    const rows = Array.from({ length: count }, () => 'a80')
    await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify({ rows, h: LIST_H, w: LIST_W }))}`)
    const list = page.locator(LIST_SEL)
    const selector = '[data-history-content] > [data-history-position]'
    await expect(list.locator(selector), 'setup: all saved rows draw in normal flow').toHaveCount(count)
    expect(await page.locator('[data-harness-fatal]').count(), 'no startup error').toBe(0)
    expect(await page.evaluate(() => window.__buildId), 'the clamp test drives its own build').toBe(runBuildId)
    expect(await list.evaluate(node => getComputedStyle(node).overflowAnchor), 'only the native end clamp, not native scroll anchoring').toBe('none')
    await list.evaluate((node, { selector, height }) => {
      for (const row of node.querySelectorAll<HTMLElement>(selector)) {
        Object.assign(row.style, { boxSizing: "border-box", height: `${height}px`, overflow: "hidden" })
      }
    }, { selector, height })
    await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
    const nativeEnd = await list.evaluate(async node => {
      const nextPaint = () => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve())))
      await nextPaint()
      // scrollHeight and clientHeight are independently rounded. Ask the
      // browser to clamp a write beyond the end and keep that exact position
      // as the setup witness instead of subtracting the two rounded sizes.
      node.scrollTop = 2 * node.scrollHeight
      const maximum = node.scrollTop
      await nextPaint()
      return maximum
    })
    expect(await page.evaluate(() => window.__store.getState().history.viewMode), 'setup: an already historical reader').toBe('historical')

    const passes = await list.evaluate(async (node, selector) => {
      const rows = [...node.querySelectorAll<HTMLElement>(selector)]
      const first = rows[0]!
      const view = node.getBoundingClientRect()
      const held = rows.find(row => row.getBoundingClientRect().top >= view.top && row.getBoundingClientRect().bottom <= view.top + node.clientHeight)
      if (!held?.dataset.historyPosition || !held.textContent?.trim()) throw new Error("setup: no complete saved text in the viewport at the loaded end")
      const snapshot = () => ({
        top: node.scrollTop,
        extent: node.scrollHeight,
        gap: node.scrollHeight - node.clientHeight - node.scrollTop,
        source: held.dataset.historyPosition,
        text: held.textContent,
        offset: held.getBoundingClientRect().top - node.getBoundingClientRect().top,
        rows: [...node.querySelectorAll<HTMLElement>(selector)].map(row => row.dataset.historyPosition),
        mode: window.__store.getState().history.viewMode,
      })
      const nextPaint = () => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve())))
      const scrolls: Array<{ top: number; native: boolean }> = []
      const observe = (event: Event) => scrolls.push({ top: node.scrollTop, native: event.isTrusted })
      node.addEventListener('scroll', observe)
      try {
        const initial = snapshot()
        const firstIsAbove = first.getBoundingClientRect().bottom <= view.top
        const steps = []
        for (const [index, shrink] of [16, 24].entries()) {
          const before = snapshot()
          const previousHeight = first.getBoundingClientRect().height
          first.style.height = `${previousHeight - shrink}px`
          // Forced layout reads the native clamp in the same JavaScript turn.
          // There was no scroll write or synthetic scroll event after setup.
          const clamped = snapshot()
          const eventsBeforeDelivery = scrolls.length
          await nextPaint()
          window.dispatchEvent(new Event('resize'))
          await nextPaint()
          const settled = snapshot()
          steps.push({ index, shrink, before, clamped, eventsBeforeDelivery, settled, previousHeight })
        }
        return { initial, firstIsAbove, steps, scrolls }
      } finally { node.removeEventListener('scroll', observe) }
    }, selector)
    console.log(`native end ${nativeEnd}px; clamps ${passes.steps.map(step => `${step.before.top} → ${step.clamped.top} → ${step.settled.top}px`).join(', ')}`)
    expect(passes.initial.rows, 'setup: the scrollable range contains all saved rows').toHaveLength(count)
    expect(nativeEnd, 'setup: the normal-flow conversation overflows').toBeGreaterThan(0)
    expect(passes.initial.top, 'setup: the reader starts exactly at the native scroll maximum').toBe(nativeEnd)
    expect(passes.firstIsAbove, 'both shrinks take place wholly above the visible text').toBe(true)
    expect(passes.initial.source, 'setup: the held text has a saved identity').toBeDefined()
    expect(passes.initial.text, 'setup: the held row contains text').not.toBe('')
    for (const step of passes.steps) {
      const phase = `native clamp ${step.index + 1}`
      expect(step.previousHeight, `${phase}: it starts at the independently dimensioned row height`).toBe(height - (step.index === 0 ? 0 : 16))
      expect(step.eventsBeforeDelivery, `${phase}: the position already changed before its native scroll notification`).toBe(step.index)
      expect(step.clamped, `${phase}: shrinking content clamps exactly once and preserves the same text and saved range`).toStrictEqual({
        ...passes.initial, top: step.before.top - step.shrink, extent: step.before.extent - step.shrink,
      })
      expect(step.settled, `${phase}: neither the scroll notification nor a neutral redraw applies the shrink again`).toStrictEqual(step.clamped)
    }
    expect(passes.scrolls, 'one native scroll notification per shrink and no extra correction movement').toStrictEqual(passes.steps.map(step => ({ top: step.clamped.top, native: true })))
    expect(errors, 'the two clamps do not crash the chat').toStrictEqual([])
  } finally { await context.close() }
})

for (const shape of ['70 short rows then30 tall rows', '100 short rows'] as const) {
  for (const phase of ['opening', 'one second at rest', 'scrollbar jump'] as const) {
    test(`short20px rows cover the view at ${phase}: ${shape}`, async ({ browser }) => {
      const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
      const page = await context.newPage()
      try {
        const mixed = shape === '70 short rows then30 tall rows'
        const { errors, heights, openedAt } = await openShortRows(page, mixed)
        if (phase !== 'opening') await page.waitForTimeout(Math.max(0, 1000 - (Date.now() - openedAt)))
        if (phase === 'scrollbar jump') {
          const target = mixed ? 400 : 800
          const moved = await page.evaluate(({ sel, top }) => {
            const list = document.querySelector<HTMLElement>(sel)!
            const before = list.scrollTop
            list.scrollTop = top // One ordinary scrollbar jump; the browser emits its own scroll event.
            return { before, after: list.scrollTop }
          }, { sel: LIST_SEL, top: target })
          expect(moved.after, 'precondition: the ordinary jump really reaches its requested position').toBe(target)
          expect(moved.before - moved.after, 'precondition: the jump really moves toward older messages').toBeGreaterThan(100)
        }
        const samples = await visibleCoverageFrames(page, phase === 'opening' ? 4 : 24)
        console.log(`short-row ${shape} ${phase}: ${JSON.stringify(samples)}`)
        const physical = await readPhysicalRowHeights(page)
        expectPhysicalRowHeights(physical, heights, phase)
        if (phase === 'scrollbar jump') {
          // Reaching the short section is part of the product journey: a pull-back
          // must fail as behaviour, not masquerade as an invalid fixture.
          expect(physical.some(row => !mixed || row.index < 70), 'the jump into older short messages draws the short section instead of returning to the recent end').toBe(true)
        }
        for (const [index, sample] of samples.entries()) {
          if (phase === 'one second at rest') {
            expect(sample.rows, `one second after opening, frame${index + 1} has the same drawn range`).toEqual(samples[0]!.rows)
          } else if (index === 0) continue // Permit the browser's normal second observer/draw pass.
          expect(sample.expected, `${phase} frame${index + 1} exposes a nonempty content band`).toBeGreaterThan(0)
          if (phase === 'scrollbar jump') expect(sample.expected, 'the jump is inside a full800px content band').toBe(800)
          expect(sample.covered, `${phase} frame${index + 1}: rows cover all visible content (${sample.covered}/${sample.expected}px; drawn${sample.rows.join(',')})`).toBeGreaterThanOrEqual(sample.expected - 1)
        }
        expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected browser error fails the coverage journey').toEqual([])
      } finally { await context.close() }
    })
  }
}

for (const shape of ['70 short rows then30 tall rows', '100 short rows'] as const) {
  test(`short20px rows cover784px at the genuine top edge: ${shape}`, async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()
    try {
      const { errors, heights, openedAt } = await openShortRows(page, shape === '70 short rows then30 tall rows')
      await page.waitForTimeout(Math.max(0, 1000 - (Date.now() - openedAt)))
      const moved = await page.evaluate(sel => {
        const list = document.querySelector<HTMLElement>(sel)!
        const before = list.scrollTop
        list.scrollTop = 0 // An ordinary scrollbar jump; no reading flag or range is injected.
        return { before, after: list.scrollTop }
      }, LIST_SEL)
      expect(moved.before, 'the top-edge journey really starts away from the top').toBeGreaterThan(100)
      expect(moved.after, 'the ordinary scrollbar jump physically reaches the top').toBe(0)
      const samples = await visibleCoverageFrames(page, 24)
      console.log(`short-row ${shape} genuine top edge: ${JSON.stringify(samples)}`)
      expectPhysicalRowHeights(await readPhysicalRowHeights(page), heights, 'top edge')
      for (const [index, sample] of samples.entries()) {
        if (index === 0) continue // Permit the same normal second observer/draw pass as other jumps.
        expect(sample.scrollTop, `top-edge frame${index + 1} stays at the genuine top`).toBeLessThanOrEqual(1)
        expect(sample.distanceToEnd, `top-edge frame${index + 1} is not also the latest end`).toBeGreaterThan(1)
        expect(sample.rows, `top-edge frame${index + 1} draws the real oldest saved source`).toContain(0)
        expect(sample.expected, `top-edge frame${index + 1} retains a nonempty original canvas band`).toBeGreaterThan(0)
        expect(sample.covered, `top-edge frame${index + 1} retains the original canvas coverage${sample.covered}/${sample.expected}px`).toBeGreaterThanOrEqual(sample.expected - 1)
        expect(sample.viewportExpected, 'the800px top view excuses exactly16px, never the end padding').toBe(784)
        expectFixedViewportCoverage(sample, `top-edge frame${index + 1}`)
      }
      expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the top-edge coverage journey').toEqual([])
    } finally { await context.close() }
  })
}

test('short20px mixed-height chat keeps a small upward scroll instead of pulling the reader back to the end', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  const errors: string[] = []
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  page.on('pageerror', error => errors.push(error.stack || String(error)))
  try {
    const heights = Array.from({ length: 100 }, (_, index) => index < 70 ? 20 : 80)
    const rows = heights.map(height => `a${height}`)
    await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify({ rows, h: 800, w: 1180 }))}`)
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    expect(await page.locator('[data-harness-fatal]').count(), 'precondition: opening draws the chat, not a fatal page').toBe(0)
    expect(await page.evaluate(() => window.__buildId), 'the small-scroll test drives its own build').toBe(runBuildId)
    expect(await page.evaluate(() => window.__store.getState().messages.length), 'precondition: all100 saved sources really loaded').toBe(100)
    await page.waitForTimeout(1000)
    expectPhysicalRowHeights(await readPhysicalRowHeights(page), heights, 'before the small upward gesture')
    const moved = await page.evaluate(sel => {
      const list = document.querySelector<HTMLElement>(sel)!
      let heldPosition: string | null = null
      const read = () => {
        const box = list.getBoundingClientRect()
        const rows = [...list.querySelectorAll<HTMLElement>('[data-index]')].map(row => {
          const rect = row.getBoundingClientRect()
          return { index: Number(row.dataset.index), position: row.dataset.historyPosition ?? '', top: rect.top - box.top, bottom: rect.bottom - box.top, height: rect.height }
        }).sort((a, b) => a.top - b.top)
        const first = rows.find(row => row.height > 0 && row.bottom > 0 && row.top < list.clientHeight) ?? null
        return {
          scrollTop: list.scrollTop, scrollHeight: list.scrollHeight,
          viewportHeight: list.clientHeight,
          distanceToEnd: list.scrollHeight - list.scrollTop - list.clientHeight,
          first, held: rows.find(row => row.position === heldPosition) ?? null,
          row95: rows.find(row => row.index === 95) ?? null,
          last: rows.find(row => row.index === 99) ?? null,
          drawn: rows.map(row => row.index), connected: list.isConnected,
          sources: window.__store.getState().history.readerPositions.length,
        }
      }
      const before = list.scrollTop
      const distanceToEnd = list.scrollHeight - before - list.clientHeight
      const beforeGeometry = read()
      list.scrollTop = before - 120
      const after = list.scrollTop
      const gestureAt = performance.now()
      heldPosition = read().first?.position ?? null
      const immediate = { elapsed: 0, ...read() }
      const samples = [immediate]
      const recording = new Promise(resolve => {
        let afterOneSecondFrames = 0
        const frame = () => {
          const elapsed = performance.now() - gestureAt
          samples.push({ elapsed, ...read() })
          if (elapsed >= 1000) afterOneSecondFrames++
          if (afterOneSecondFrames >= 24) resolve({ beforeGeometry, immediate, heldPosition, samples, afterOneSecondFrames })
          else requestAnimationFrame(frame)
        }
        requestAnimationFrame(frame)
      })
      Reflect.set(window, '__smallScrollGeometry', recording)
      return { before, after, distanceToEnd }
    }, LIST_SEL)
    expect(moved.distanceToEnd, 'precondition: this gesture starts at the recent end').toBeLessThanOrEqual(1)
    expect(moved.before - moved.after, 'precondition: the ordinary upward scrollbar gesture really moves120px').toBe(120)
    await page.waitForTimeout(1000)
    const held = await visibleCoverageFrames(page, 24)
    console.log(`short-row small upward gesture: ${JSON.stringify({ moved, held })}`)
    const geometry = await page.evaluate(() => Reflect.get(window, '__smallScrollGeometry')) as GestureGeometry
    console.log(`small-scroll physical geometry: ${JSON.stringify(geometry)}`)
    expect(geometry.beforeGeometry.first, 'the gesture starts with an actual visible entry').not.toBeNull()
    expect(geometry.immediate.first, 'the gesture immediately exposes an actual visible entry').not.toBeNull()
    const beforeFirst = geometry.beforeGeometry.first!
    const first = geometry.immediate.first!
    expect(first.position !== beforeFirst.position || Math.abs(first.top - beforeFirst.top - 120) <= 1,
      'the120px actually arrive: another entry becomes first visible, or the same entry moves120px lower').toBe(true)
    expect(geometry.samples.length, 'the hold is watched on real animation frames, not just at the endpoint').toBeGreaterThan(1)
    expect(geometry.samples.at(-1)!.elapsed, 'recording includes a full second after the gesture').toBeGreaterThanOrEqual(1000)
    expect(geometry.afterOneSecondFrames, 'recording also includes24 frames after that second').toBe(24)
    for (const sample of geometry.samples) {
      expect(sample.connected, `at${sample.elapsed}ms the list remains attached`).toBe(true)
      expect(sample.held, `at${sample.elapsed}ms the same first-visible entry remains drawn`).not.toBeNull()
      expect(sample.held!.position, 'the hold follows the entry, not a recycled window index').toBe(first.position)
      expect(Math.abs(sample.held!.top - first.top),
        `at${sample.elapsed}ms entry${first.index} stays within1px (top${sample.held!.top}, scrollTop${sample.scrollTop}, scrollHeight${sample.scrollHeight})`).toBeLessThanOrEqual(1)
      expect(sample.last, `at${sample.elapsed}ms the actual last entry is still measurable`).not.toBeNull()
      expect(sample.last!.bottom, `at${sample.elapsed}ms the latest end has not returned into the view`).toBeGreaterThan(sample.viewportHeight + 1)
    }
    for (const [index, sample] of held.entries()) {
      expect(sample.covered, `after the small upward gesture, frame${index + 1} covers the visible content`).toBeGreaterThanOrEqual(sample.expected - 1)
    }
    expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the small-scroll journey').toEqual([])
  } finally { await context.close() }
})

test('mixed68px and131px rows do no new drawing and keep their positions from one to two seconds after opening', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  const errors: string[] = []
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  page.on('pageerror', error => errors.push(error.stack || String(error)))
  try {
    await page.addInitScript(({ sel }) => {
      type Signature = { scrollTop: number; height: number; rows: { index: string; top: number }[] }
      type Counts = { childList: number; attributes: number; characterData: number }
      const options = { childList: true, attributes: true, characterData: true, subtree: true }
      const count = (records: MutationRecord[], counts: Counts) => {
        for (const record of records) counts[record.type]++
      }
      const instrument: Counts = { childList: 0, attributes: 0, characterData: 0 }
      const control = document.createElement('div')
      let activeCounts = instrument
      const observer = new MutationObserver(records => count(records, activeCounts))
      observer.observe(control, options)
      const controlText = document.createTextNode('before')
      control.append(controlText)
      control.setAttribute('data-instrument', 'after')
      controlText.data = 'after'
      count(observer.takeRecords(), instrument)
      observer.disconnect()
      const observation = new Promise(resolve => {
        const attach = () => {
          const list = document.querySelector<HTMLElement>(sel)
          const canvas = list?.querySelector<HTMLElement>('[data-history-content]')
          if (!list || !canvas?.querySelector('[data-index]')) return false
          const openedAt = performance.now()
          const begin = () => {
            const remaining = openedAt + 1000 - performance.now()
            if (remaining > 0) { setTimeout(begin, Math.ceil(remaining)); return }
            const startedAt = performance.now()
            const signature = (): Signature => {
              const top = list.getBoundingClientRect().top
              return { scrollTop: list.scrollTop, height: canvas.getBoundingClientRect().height,
                rows: [...canvas.querySelectorAll<HTMLElement>('[data-index]')].map(row => ({ index: row.dataset.index!, top: row.getBoundingClientRect().top - top })) }
            }
            const anchor = signature()
            const mutations: Counts = { childList: 0, attributes: 0, characterData: 0 }
            activeCounts = mutations
            observer.observe(canvas, options)
            observer.observe(canvas.parentElement!, { childList: true })
            let frames = 0, positionChanges = 0, maxScrollDrift = 0, maxRowDrift = 0
            let rowSetChanges = 0, maxHeightDrift = 0
            const sample = () => {
              const current = signature()
              frames++
              const scrollDrift = Math.abs(current.scrollTop - anchor.scrollTop)
              const heightDrift = Math.abs(current.height - anchor.height)
              maxScrollDrift = Math.max(maxScrollDrift, scrollDrift)
              maxHeightDrift = Math.max(maxHeightDrift, heightDrift)
              const sameRows = current.rows.length === anchor.rows.length && current.rows.every((row, index) => row.index === anchor.rows[index]!.index)
              if (!sameRows) rowSetChanges++
              let rowDrift = 0
              for (const row of current.rows) {
                const held = anchor.rows.find(previous => previous.index === row.index)
                if (held) rowDrift = Math.max(rowDrift, Math.abs(row.top - held.top))
              }
              maxRowDrift = Math.max(maxRowDrift, rowDrift)
              if (!sameRows || scrollDrift !== 0 || heightDrift > 1 / 1024 || rowDrift > 1 / 1024) positionChanges++
            }
            let finished = false
            const frame = () => {
              if (finished) return
              sample()
              requestAnimationFrame(frame)
            }
            requestAnimationFrame(frame)
            // Fixed opening+1s to opening+2s: activity never restarts the window.
            const finish = () => {
              const remaining = openedAt + 2000 - performance.now()
              if (remaining > 0) { setTimeout(finish, Math.ceil(remaining)); return }
              finished = true
              sample()
              count(observer.takeRecords(), mutations)
              observer.disconnect()
              resolve({ openedAt, startedAt, endedAt: performance.now(), instrument, mutations, frames,
                positionChanges, rowSetChanges, maxScrollDrift, maxRowDrift, maxHeightDrift,
                first: anchor, last: signature(), connected: list.isConnected && canvas.isConnected })
            }
            setTimeout(finish, Math.max(0, Math.ceil(openedAt + 2000 - performance.now())))
          }
          setTimeout(begin, 1000)
          return true
        }
        const startup = new MutationObserver(() => { if (attach()) startup.disconnect() })
        startup.observe(document, { childList: true, subtree: true })
        if (attach()) startup.disconnect()
      })
      Object.defineProperty(window, '__fixedOpeningRest', { value: observation })
    }, { sel: LIST_SEL })
    const heights = Array.from({ length: 100 }, (_, index) => index < 70 ? 68 : 131)
    await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify({ rows: heights.map(height => `a${height}`), h: 800, w: 1180 }))}`)
    await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
    expect(await page.locator('[data-harness-fatal]').count(), 'opening the mixed-height history draws rows, not an error page').toBe(0)
    expect(await page.evaluate(() => window.__buildId), 'the fixed rest window drives its own build').toBe(runBuildId)
    expect(await page.evaluate(() => window.__store.getState().messages.length), 'all100 saved sources really loaded').toBe(100)
    const rest = await page.evaluate(async () => await Reflect.get(window, '__fixedOpeningRest') as {
      openedAt: number; startedAt: number; endedAt: number; instrument: { childList: number; attributes: number; characterData: number };
      mutations: { childList: number; attributes: number; characterData: number }; frames: number; positionChanges: number;
      rowSetChanges: number; maxScrollDrift: number; maxRowDrift: number; maxHeightDrift: number;
      first: { scrollTop: number; rows: { index: string; top: number }[] }; last: { scrollTop: number; rows: { index: string; top: number }[] }; connected: boolean;
    })
    console.log(`mixed68px131px fixed opening rest: ${JSON.stringify(rest)}`)
    expect(rest.instrument, 'the same observer/options detect every kind of change on a separate detached control').toEqual({ childList: 1, attributes: 1, characterData: 1 })
    expect(rest.startedAt - rest.openedAt, 'the observation starts no earlier than one second after the first real row attaches').toBeGreaterThanOrEqual(1000)
    expect(rest.endedAt - rest.openedAt, 'the observation includes the second second after opening').toBeGreaterThanOrEqual(2000)
    expect(rest.frames, 'real animation frames were sampled inside the fixed observation window').toBeGreaterThan(1)
    expect(rest.connected, 'the same real list and row container remain attached').toBe(true)
    expectPhysicalRowHeights(await readPhysicalRowHeights(page), heights, 'after the fixed rest window')
    expect(rest.mutations, 'from one to two seconds after opening there is no new drawing, even when it would finish with the same range').toEqual({ childList: 0, attributes: 0, characterData: 0 })
    expect(rest.positionChanges, `the list keeps its position for the whole fixed second (scroll drift${rest.maxScrollDrift}px, row drift${rest.maxRowDrift}px, height drift${rest.maxHeightDrift}px, changed ranges${rest.rowSetChanges})`).toBe(0)
    const covered = await visibleCoverageFrames(page, 4)
    for (const [index, sample] of covered.entries()) expect(sample.covered, `after resting, frame${index + 1} covers the whole visible content`).toBeGreaterThanOrEqual(sample.expected - 1)
    expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the fixed-time rest journey').toEqual([])
  } finally { await context.close() }
})

async function readAboveReaderGeometry(page: Page) {
  return page.evaluate(sel => {
    const list = document.querySelector<HTMLElement>(sel)
    const line = list?.querySelector<HTMLElement>('[data-index="50"] p')
    if (!list || !line) throw new Error('the paragraph being read is not drawn')
    const top = list.getBoundingClientRect().top
    const above = list.querySelector<HTMLElement>('[data-index="42"]')?.getBoundingClientRect()
    return { lineTop: line.getBoundingClientRect().top - top, lineText: line.textContent, viewportHeight: list.clientHeight,
      above: above ? { height: above.height, bottom: above.bottom - top } : null }
  }, LIST_SEL)
}

async function readerLineFrames(page: Page) {
  return page.evaluate(async sel => {
    const samples: { lineTop: number; aboveHeight: number; aboveBottom: number }[] = []
    for (let frame = 0; frame < 24; frame++) {
      samples.push(await new Promise<{ lineTop: number; aboveHeight: number; aboveBottom: number }>((resolve, reject) => requestAnimationFrame(() => {
        const list = document.querySelector<HTMLElement>(sel)
        const line = list?.querySelector<HTMLElement>('[data-index="50"] p')
        const above = list?.querySelector<HTMLElement>('[data-index="42"]')
        if (!list || !line || !above) { reject(new Error('the reader or the above-viewport row left the drawn range')); return }
        const observer = new IntersectionObserver(records => {
          const box = records.find(record => record.target === list)!.boundingClientRect
          const paragraph = records.find(record => record.target === line)!.boundingClientRect
          const changed = records.find(record => record.target === above)!.boundingClientRect
          observer.disconnect()
          resolve({ lineTop: paragraph.top - box.top, aboveHeight: changed.height, aboveBottom: changed.bottom - box.top })
        })
        observer.observe(list)
        observer.observe(line)
        observer.observe(above)
      })))
    }
    return samples
  }, LIST_SEL)
}

for (const state of ['unmounted then drawn again'] as ReadonlyArray<'still drawn' | 'unmounted then drawn again'>) {
  test(`a row wholly above the reader grows by50px while ${state}, and the paragraph stays within1px`, async ({ browser }) => {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()
    try {
      const errors: string[] = []
      page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
      page.on('pageerror', error => errors.push(error.stack || String(error)))
      const heights = Array<number>(100).fill(80)
      await page.goto(`${harnessUrl}#${encodeURIComponent(JSON.stringify({ rows: heights.map(height => `a${height}`), h: 800, w: 1180 }))}`)
      await page.waitForSelector(`${LIST_SEL} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
      expect(await page.locator('[data-harness-fatal]').count(), 'setup: real chat rows load without a fatal page').toBe(0)
      expect(await page.evaluate(() => window.__buildId), 'the above-reader journey drives its own build').toBe(runBuildId)
      expect(await page.evaluate(() => window.__store.getState().messages.length), 'setup: all100 saved sources really loaded').toBe(100)
      expect(await page.locator(LIST_SEL).evaluate(element => getComputedStyle(element).overflowAnchor), 'native browser scroll anchoring is disabled, so it cannot hide a missing product correction').toBe('none')
      await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
      await page.evaluate(sel => { document.querySelector<HTMLElement>(sel)!.scrollTop = 3600 }, LIST_SEL)
      expect(await scrollToAnchorRowTop(page, 50, 400), 'setup: the reader row is physically in the middle of the viewport').toBe(true)
      await waitScrollStable(page)
      expect(await page.evaluate(() => window.__store.getState().history.viewMode), 'setup: this is historical reading, not live-end following').toBe('historical')
      const before = await readAboveReaderGeometry(page)
      expect(before.lineText, 'setup: the held target is the actual paragraph line').toBe('line 1')
      expect(before.lineTop, 'setup: the paragraph is visible').toBeGreaterThan(0)
      expect(before.lineTop, 'setup: the paragraph is inside the viewport').toBeLessThan(before.viewportHeight)
      expect(before.above, 'setup: row42 has really been drawn and measured before the change').not.toBeNull()
      expect(before.above!.height, 'setup: the above row initially has its fixture80px height').toBe(80)
      expect(before.above!.bottom, 'setup: the whole changed row is above the visible area, not spanning its top').toBeLessThanOrEqual(0)
      let expectedLineTop = before.lineTop
      if (state === 'unmounted then drawn again') {
        // Move320px toward recent messages: row42 leaves the five-row overscan,
        // while row50 and its paragraph are still visible. No range is injected.
        const away = await page.evaluate(sel => {
          const list = document.querySelector<HTMLElement>(sel)!
          const before = list.scrollTop
          list.scrollTop += 320
          return list.scrollTop - before
        }, LIST_SEL)
        expect(away, 'setup: the ordinary scroll away really moves320px').toBe(320)
        await waitScrollStable(page)
        expect(await page.locator(`${LIST_SEL} [data-index="42"]`).count(), 'setup: the previously drawn row really unmounts').toBe(0)
        const offscreen = await readAboveReaderGeometry(page)
        expect(offscreen.lineTop, 'setup: the reader paragraph stays visible while the earlier row is unmounted').toBeGreaterThan(0)
        expect(offscreen.lineTop, 'setup: the reader paragraph stays inside the viewport').toBeLessThan(offscreen.viewportHeight)
        await page.evaluate(() => window.__setRowHeight(42, 130))
        expect(await page.locator(`${LIST_SEL} [data-index="42"]`).count(), 'setup: changing the physical CSS height does not mount the row').toBe(0)
        const pin = await page.evaluate(() => Array.from(document.adoptedStyleSheets).some(sheet => Array.from(sheet.cssRules)
          .some(rule => rule.cssText.includes('[data-index="42"]') && rule.cssText.includes('height: 130px'))))
        expect(pin, 'setup: the unmounted row has its130px physical-height rule before it returns').toBe(true)
        const returned = await page.evaluate(sel => {
          const list = document.querySelector<HTMLElement>(sel)!
          const before = list.scrollTop
          list.scrollTop -= 160 // Bring row42 back into overscan, still wholly above the viewport.
          return { delta: list.scrollTop - before }
        }, LIST_SEL)
        expect(returned.delta, 'setup: the ordinary return scroll really moves160px upward').toBe(-160)
        expectedLineTop = offscreen.lineTop - returned.delta
        await page.waitForSelector(`${LIST_SEL} [data-index="42"]`, { state: 'attached', timeout: 5000 })
      } else {
        await page.evaluate(() => window.__setRowHeight(42, 130))
      }
      heights[42] = 130
      expectPhysicalRowHeights(await readPhysicalRowHeights(page), heights, 'after the above-row growth')
      const samples = await readerLineFrames(page)
      console.log(`above-reader50px ${state}: ${JSON.stringify({ before, expectedLineTop, samples })}`)
      for (const [index, sample] of samples.entries()) {
        expect(Math.abs((sample.aboveHeight - before.above!.height) - 50), `frame${index + 1}: the same physical row really grew by50px`).toBeLessThanOrEqual(1 / 1024)
        expect(sample.aboveBottom, `frame${index + 1}: the grown row remains wholly above the visible area`).toBeLessThanOrEqual(0)
        expect(Math.abs(sample.lineTop - expectedLineTop), `frame${index + 1}: the paragraph stays within1px after the above-row growth (wanted${expectedLineTop}, actual${sample.lineTop})`).toBeLessThanOrEqual(1)
      }
      expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the above-reader journey').toEqual([])
    } finally { await context.close() }
  })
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

  for (const location of ['inside the view', 'partly visible first entry'] as ReadonlyArray<'inside the view' | 'wholly above the view' | 'partly visible first entry'>) {
    test(`a drawn entry ${location} grows to400px and shrinks to120px: ${location === 'partly visible first entry' ? 'records positions without a hold promise' : 'holds the first visible entry within1px'}`, async ({ browser }) => {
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
        // Use the same legal page fills: the verdict must describe the reader's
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

        const READER_ROW = 200
        await page.evaluate(sel => {
          const list = document.querySelector(sel)
          if (list) list.scrollTop = Math.floor(list.scrollHeight * (200 / 500))
        }, LIST_SEL)
        await page.waitForTimeout(300)
        const landed = await scrollToAnchorRowTop(page, READER_ROW, 374)
        expect(landed, `setup: reader row ${READER_ROW} never landed at the viewport middle within the walk limit — a geometry problem, not an anchor verdict`).toBe(true)
        await waitScrollStable(page)
        const changedIndex = location === 'inside the view' ? 192 : location === 'wholly above the view' ? 190 : 191
        const positions = await page.evaluate(({ changedIndex, readerIndex }) => {
          const messages = window.__store.getState().messages
          return { changed: messages[changedIndex]?.historyPosition ?? null, middle: messages[readerIndex]?.historyPosition ?? null }
        }, { changedIndex, readerIndex: READER_ROW })
        expect(positions.changed, 'the changed entry belongs to the actual loaded500-row window').not.toBeNull()
        expect(positions.middle, 'the middle entry belongs to the actual loaded500-row window').not.toBeNull()
        const read = (heldPosition: string | null = null) => page.evaluate(({ sel, positions, heldPosition }) => {
          const list = document.querySelector<HTMLElement>(sel)!
          const top = list.getBoundingClientRect().top
          const rows = [...list.querySelectorAll<HTMLElement>('[data-history-position]')].map(row => {
            const rect = row.getBoundingClientRect()
            return { index: Number(row.dataset.index), position: row.dataset.historyPosition!, top: rect.top - top, bottom: rect.bottom - top, height: rect.height, cssHeight: getComputedStyle(row).height }
          }).sort((a, b) => a.top - b.top)
          return {
            scrollTop: list.scrollTop, viewportHeight: list.clientHeight, nativeAnchor: getComputedStyle(list).overflowAnchor,
            first: rows.find(row => row.height > 0 && row.bottom > 0 && row.top < list.clientHeight) ?? null,
            held: rows.find(row => row.position === heldPosition) ?? null,
            changed: rows.find(row => row.position === positions.changed) ?? null,
            middle: rows.find(row => row.position === positions.middle) ?? null,
          }
        }, { sel: LIST_SEL, positions, heldPosition })
        const before = await read()
        console.log(`reader height ${location} before: ${JSON.stringify({ positions, before })}`)
        expect(before.first, 'a real first-visible entry is drawn before the change').not.toBeNull()
        expect(before.changed, 'the changed entry is actually drawn before its height changes').not.toBeNull()
        expect(before.middle, 'the independently held middle entry is actually drawn').not.toBeNull()
        expect(before.nativeAnchor, 'native browser anchoring cannot silently hold the view for the product').toBe('none')
        if (location === 'inside the view') {
          expect(before.changed!.top, 'the growing entry really starts inside the view').toBeGreaterThanOrEqual(0)
          expect(before.changed!.bottom, 'the growing entry initially ends inside the view').toBeLessThanOrEqual(before.viewportHeight)
        } else if (location === 'wholly above the view') {
          expect(before.changed!.bottom, 'the growing entry is wholly above the view, not an in-view reflow').toBeLessThanOrEqual(0)
        } else {
          expect(before.changed!.position, 'the diagnostic grows the first visible entry itself').toBe(before.first!.position)
          expect(before.changed!.top, 'the first entry is clipped at the top').toBeLessThan(0)
          expect(before.changed!.bottom, 'the first entry is partly visible').toBeGreaterThan(0)
        }
        const first = before.first!
        let previous = before
        for (const height of [400, 120]) {
          const samples = await page.evaluate(async ({ sel, positions, firstPosition, height }) => {
            const list = document.querySelector<HTMLElement>(sel)!
            const row = list.querySelector<HTMLElement>(`[data-history-position="${positions.changed}"]`)
            if (!row) throw new Error('the chosen entry is no longer drawn before its physical size change')
            const read = () => {
              const top = list.getBoundingClientRect().top
              const rows = [...list.querySelectorAll<HTMLElement>('[data-history-position]')].map(entry => {
                const rect = entry.getBoundingClientRect()
                return { index: Number(entry.dataset.index), position: entry.dataset.historyPosition!, top: rect.top - top, bottom: rect.bottom - top, height: rect.height, cssHeight: getComputedStyle(entry).height }
              }).sort((a, b) => a.top - b.top)
              return {
                scrollTop: list.scrollTop, viewportHeight: list.clientHeight, nativeAnchor: getComputedStyle(list).overflowAnchor,
                first: rows.find(entry => entry.height > 0 && entry.bottom > 0 && entry.top < list.clientHeight) ?? null,
                held: rows.find(entry => entry.position === firstPosition) ?? null,
                changed: rows.find(entry => entry.position === positions.changed) ?? null,
                middle: rows.find(entry => entry.position === positions.middle) ?? null,
              }
            }
            window.__setRowHeight(Number(row.dataset.index), height)
            const samples = []
            // IntersectionObserver runs after the browser's layout/resize pass;
            // no wait-for-quiet can hide a painted move that later comes back.
            for (let frame = 0; frame < 24; frame++) {
              samples.push(await new Promise<ReturnType<typeof read>>(resolve => requestAnimationFrame(() => {
                const observer = new IntersectionObserver(() => {
                  observer.disconnect()
                  resolve(read())
                })
                observer.observe(list)
              })))
            }
            return samples
          }, { sel: LIST_SEL, positions, firstPosition: first.position, height })
          console.log(`reader height ${location} ${height}px: ${JSON.stringify(samples)}`)
          for (const sample of samples) {
            expect(sample.changed, 'the chosen entry, not another window index, stays drawn').not.toBeNull()
            expect(sample.changed!.position, 'the same saved entry actually received the height change').toBe(positions.changed)
            expect(sample.changed!.cssHeight, 'the browser applied the real requested CSS height').toBe(`${height}px`)
            expect(Math.abs(sample.changed!.height - height), 'the chosen entry has its actual new physical height').toBeLessThanOrEqual(1 / 1024)
            if (location === 'partly visible first entry') continue // No position promise for growth of this partly visible entry itself.
            expect(sample.held, 'the same first-visible saved entry stays drawn').not.toBeNull()
            expect(Math.abs(sample.held!.top - first.top), 'the first-visible entry stays within1px during the size change').toBeLessThanOrEqual(1)
            expect(sample.middle, 'the chosen middle saved entry stays drawn').not.toBeNull()
            if (location === 'inside the view') {
              const delta = height - previous.changed!.height
              expect(Math.abs(sample.middle!.top - previous.middle!.top - delta), 'entries below an in-view change move by exactly its physical growth or shrink').toBeLessThanOrEqual(1)
            } else {
              expect(sample.changed!.bottom, 'the growing entry remains wholly above the view').toBeLessThanOrEqual(0)
              expect(Math.abs(sample.middle!.top - before.middle!.top), 'a wholly-above size change also holds the middle entry within1px').toBeLessThanOrEqual(1)
            }
          }
          previous = samples.at(-1)!
        }
        expect(errors.filter(error => !ALLOWED_ERRORS.some(allowed => error.startsWith(allowed.prefix))), 'every unexpected error fails the physical height journey').toEqual([])
      } finally { await context.close() }
    })
  }
})
