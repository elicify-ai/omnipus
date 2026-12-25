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
// so its rest check starts from the quiet gate), the list first shows one full second
// with zero childList DOM mutations ("reaches rest"), then for 3 consecutive 1 s
// intervals shows zero childList mutations and an identical layout signature —
// scrollTop, total height, the set of drawn row indexes and each drawn row's offset
// from the list top ("stays at rest").
// Numbers: a 1 s interval cannot be quiet while the runaway update loop runs — it
// emits 65–330 childList changes per second in every observed second — and three
// consecutive quiet seconds leave margin over a single quiet second while keeping
// each test well under a minute. Pre-window bounders: colouring wait ≤ 12 s, quiet
// gate ≤ 8 s; a hit bounder is a loud failure, never a settle verdict.
import { test, expect, type Page } from '@playwright/test'
import type http from 'node:http'
// Type-only: the harness page's window.__store (set by
// tests/e2e/fixtures/chat-scroll-settle-harness/main.tsx) IS the real chat store.
// The import is erased at runtime, so the app is never bundled into this spec.
import type { useChatStore } from '@/store/chat'

// Globals on the harness page. __store is set by the fixture's main.tsx, which
// declares the same type (both files typecheck in one program, so the two
// declarations must stay identical); __scrollSettle is injected by this spec's
// addInitScript before navigation.
declare global {
  interface Window {
    __store: typeof useChatStore
    __scrollSettle: (request: SettleRequest) => Promise<SettleResult>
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

test.beforeAll(async () => {
  // The hook builds the harness page with a production Vite build of the real
  // components (~45–60 s). The test bodies themselves stay under a minute.
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const http = await import('node:http')
  const fs = await import('node:fs')
  const { fileURLToPath } = await import('node:url')
  const outDir = path.join(os.tmpdir(), 'harness-scroll-settle-out')
  process.env.HARNESS_SCROLL_SETTLE_OUT = outDir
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
    const snapshot = () => {
      const el = getList()
      if (!el) return null
      const elTop = el.getBoundingClientRect().top
      return {
        scrollTop: el.scrollTop,
        totalHeight: el.scrollHeight,
        rows: Array.from(el.querySelectorAll('[data-index]')).map(e => ({
          index: e.dataset.index || '',
          top: Math.round((e.getBoundingClientRect().top - elTop) * 100) / 100,
        })).sort((a, b) => Number(a.index) - Number(b.index)),
      }
    }
    waitForColouring().then(colouringMs => {
      if (colouringMs === null) { resolve({ phase: 'list-gone' }); return }
      if (colouringMs === -1) { resolve({ phase: 'colouring-missing', colouringMs }); return }
      const list = getList()
      if (!list) { resolve({ phase: 'list-gone' }); return }
      let count = 0
      const observer = new MutationObserver(records => { count += records.filter(r => r.type === 'childList').length })
      observer.observe(list, { childList: true, subtree: true })
      const gateStart = performance.now()
      const observedRates = []
      const startWindow = () => {
        const sig0 = snapshot()
        if (!sig0) { observer.disconnect(); resolve({ phase: 'list-gone', colouringMs }); return }
        const windowMutations = []
        let interval = 0
        const step = () => {
          windowMutations.push(count); count = 0
          interval++
          if (interval < req.intervals) { setTimeout(step, req.intervalsMs); return }
          const sig3 = snapshot()
          observer.disconnect()
          if (!sig3) { resolve({ phase: 'list-gone', colouringMs, windowMutations }); return }
          const stable = JSON.stringify(sig0) === JSON.stringify(sig3)
          const list = getList()
          resolve({
            phase: windowMutations.every(c => c === 0) && stable ? 'rest' : 'never-quiet',
            colouringMs,
            quietMs: Math.round(performance.now() - gateStart),
            observedRates,
            windowMutations,
            signatureStable: stable,
            listPresentAtEnd: !!list,
            failedTextPresent: (document.querySelector('#root > p') || {}).textContent === 'FAILED',
          })
        }
        setTimeout(step, req.intervalsMs)
      }
      const pollGate = () => {
        observedRates.push(count); count = 0
        if (observedRates[observedRates.length - 1] === 0) { startWindow(); return }
        if (performance.now() - gateStart > req.quietTimeoutMs) {
          observer.disconnect()
          resolve({ phase: 'never-quiet', colouringMs, quietMs: Math.round(performance.now() - gateStart), observedRates })
          return
        }
        setTimeout(pollGate, req.intervalsMs)
      }
      setTimeout(pollGate, req.intervalsMs)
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
  // Setup guard: rows must attach; a setup failure below is never a settle verdict.
  await page.waitForSelector(`${LIST_SEL} [data-index]`, { state: 'attached', timeout: 15000 })
  await page.waitForTimeout(400)
  await page.evaluate(sid => window.__store.getState().enterHistoryReading(sid), SID)
  const landed = await scrollToAnchorRowTop(page, oneCase.anchorRow, oneCase.targetY)
  expect(landed, `setup: anchor row ${oneCase.anchorRow} never landed at +${oneCase.targetY} px within the walk limit — a geometry problem, not a settle verdict`).toBe(true)
  await page.waitForTimeout(300)
  await page.evaluate(({ sel, d }) => { const list = document.querySelector(sel); if (list) list.scrollTop += d }, { sel: LIST_SEL, d: oneCase.down })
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

function expectAtRest(errors: string[], settle: SettleResult): void {
  const crash = errors.filter(e => /#185|Maximum update depth/i.test(e))
  expect(crash, `React maximum-update-depth crash observed (${crash.length} report(s)); first: ${crash[0] ?? '(none captured)'}`).toEqual([])
  const other = errors.filter(e => !/#185|Maximum update depth/i.test(e))
  expect(settle.phase, `list did not come to rest after one scroll: phase=${settle.phase}, childList changes per 1 s interval=${JSON.stringify(settle.observedRates ?? settle.windowMutations ?? [])}, other page errors=${JSON.stringify(other.slice(0, 3))}`).toBe('rest')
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
