// Chat message order after a held-back page (#1772, browser rows).
//
// User-facing behaviour under test: after the reader scrolls a long saved
// conversation to its top and back to the end, the messages on screen stand in
// chat order from the top to the end — whatever order the page answers arrive
// in, and with no error message for a page that was only overtaken (the
// issue's acceptance rows for order and for errors on overtaken pages).
//
// Fault shape: reaching the end starts a "latest" read while a "newer" page is
// still on its way (held back here). A late page joined behind the newest
// messages puts an old block below the newest answer and moves the newer edge
// backward, so the screen order breaks and further fills error on 200 answers.
//
// Real layout is required (row heights, the virtualizer, real wheel input and
// the real viewport hook), so these are browser tests against the REAL list,
// store and hook from this checkout's src/, with synthetic rows only — the
// page fakes only window.fetch, the process edge (no gateway), and can hold
// back any page delivery (the scroll-settle harness cannot, so this harness
// exists; see tests/e2e/fixtures/chat-order-harness/main.tsx).
import { test, expect, type Page } from '@playwright/test'
import type http from 'node:http'
// Type-only: the harness page's window.__store (set by the fixture's main.tsx,
// which declares the same type; both files typecheck in one program) IS the
// real chat store. The import is erased at runtime.
import type { useChatStore } from '@/store/chat'

declare global {
  interface Window {
    __store: typeof useChatStore
    __orderHarness: {
      arm: (kind: 'newer' | 'older' | 'latest') => number
      arrived: (token: number) => boolean
      release: (token: number) => void
    }
    __ready: boolean
    __buildId: string
  }
}

const SID = 'order-late-pages'
const LIST_SEL = '[data-testid="virtualized-message-list"]'
const SCROLL_STEP = 800
const SCROLL_PAUSE_MS = 120
const VIEWPORT = { width: 1100, height: 900 }

// ── Harness build and static server (once per spec file) ──────────────────────
let server: http.Server | undefined
let harnessUrl = ''
let runBuildId = ''

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const http = await import('node:http')
  const fs = await import('node:fs')
  const { fileURLToPath } = await import('node:url')
  const outDir = path.join(os.tmpdir(), `harness-order-out-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`)
  process.env.HARNESS_ORDER_OUT = outDir
  runBuildId = `run-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  process.env.HARNESS_BUILD_ID = runBuildId
  const { build } = await import('vite')
  await build({
    configFile: path.join(path.dirname(fileURLToPath(import.meta.url)), 'fixtures', 'chat-order-harness', 'vite.config.ts'),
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

// ── In-page readers ───────────────────────────────────────────────────────────
/** The on-screen order: every drawn saved row's history position, in DOM order. */
async function onScreenPositions(page: Page): Promise<string[]> {
  return page.evaluate(sel => [...document.querySelectorAll(`${sel} [data-history-position]`)]
    .map(element => element.getAttribute('data-history-position')!), LIST_SEL)
}
/** Decoded chat labels of the on-screen order; fixture positions carry the label. */
const labelOf = (position: string): number => Number(position.slice(4, 8))
/** Strictly the fixture's chat order: increasing labels, none repeated. */
function expectChatOrderOnScreen(positions: string[], note: string): void {
  const labels = positions.map(labelOf)
  expect(labels.length, `${note}: rows are drawn`).toBeGreaterThan(0)
  for (let i = 1; i < labels.length; i++) {
    expect(labels[i], `${note}: screen order follows chat order at drawn row ${i} (${labels[i - 1]} followed by ${labels[i]})`)
      .toBe(labels[i - 1]! + 1)
  }
  expect(new Set(labels).size, `${note}: no message is on screen twice`).toBe(labels.length)
}
const historyState = (page: Page) => page.evaluate(sid => {
  const bucket = window.__store.getState().sessionsById[sid]
  return bucket ? {
    hasEarlier: bucket.history.hasEarlier, hasLater: bucket.history.hasLater,
    olderBoundary: bucket.history.olderBoundary, newerBoundary: bucket.history.newerBoundary,
    newerRequest: bucket.history.requests.newer, rowCount: bucket.messageOrder.length,
  } : null
}, SID)

/** Forward the page's own voice: console errors and uncaught exceptions reach
 * the run log, so a broken harness page diagnoses itself in the output. */
function attachPageDiagnostics(page: Page): void {
  page.on('console', message => {
    if (message.type() === 'error' || message.type() === 'warning') console.log(`[page:${message.type()}] ${message.text().slice(0, 600)}`)
  })
  page.on('pageerror', error => console.log(`[pageerror] ${String(error).slice(0, 800)}`))
}

/** One-line state of the page for the run log: boot outcome, store contents,
 * scroll-area geometry and what the root actually holds. */
async function dumpHarnessState(page: Page, note: string): Promise<void> {
  const info = await page.evaluate((sel) => {
    const list = document.querySelector(sel)
    const fatal = document.querySelector('[data-harness-fatal]')
    const bucket = window.__store?.getState().sessionsById['order-late-pages']
    const root = document.getElementById('root')
    return {
      hasFatal: fatal !== null,
      fatalText: fatal?.textContent?.slice(0, 500) ?? null,
      showsBoundaryFailure: (document.body.textContent ?? '').includes('FAILED'),
      listExists: list !== null,
      listHeight: list ? list.getBoundingClientRect().height : null,
      drawnRows: document.querySelectorAll(`${sel} [data-history-position]`).length,
      storeRows: bucket?.messageOrder.length ?? null,
      storeEdges: bucket ? { hasEarlier: bucket.history.hasEarlier, hasLater: bucket.history.hasLater, older: bucket.history.olderBoundary, newer: bucket.history.newerBoundary } : null,
      rootChildren: root?.children.length ?? null,
      rootSnippet: root?.innerHTML.slice(0, 300) ?? null,
    }
  }, LIST_SEL).catch((error: unknown) => ({ dumpError: String(error).slice(0, 300) }))
  console.log(`[harness-diag] ${note}: ${JSON.stringify(info)}`)
}

async function openHarness(page: Page): Promise<void> {
  attachPageDiagnostics(page)
  await page.goto(harnessUrl)
  await expect(page.locator('[data-harness-fatal]')).toHaveCount(0)
  await expect.poll(() => page.evaluate(() => window.__ready === true), { message: 'the harness page is ready' }).toBe(true)
  const servedBuildId = await page.evaluate(() => window.__buildId)
  expect(servedBuildId, 'the page is this run\'s own build').toBe(runBuildId)
  await dumpHarnessState(page, 'page ready')
  // A module constant does not exist inside the browser: the selector travels
  // as the evaluate argument.
  await expect.poll(() => page.evaluate(sel => document.querySelectorAll(`${sel} [data-history-position]`).length, LIST_SEL), { message: 'rows are drawn' }).toBeGreaterThan(0)
}

/** Wheel up to the very top; every older page loaded, the first message on top. */
async function wheelToTop(page: Page): Promise<void> {
  const scroller = page.locator(LIST_SEL)
  await scroller.hover()
  for (let round = 0; round < 60; round++) {
    const state = await historyState(page)
    if (state?.hasEarlier === false) break
    await page.mouse.wheel(0, -SCROLL_STEP)
    await page.waitForTimeout(SCROLL_PAUSE_MS)
  }
  await expect.poll(async () => (await historyState(page))?.hasEarlier, { message: 'the walk reached the first message' }).toBe(false)
  await expect.poll(async () => (await historyState(page))?.olderBoundary, { message: 'the older edge is the first message' })
    .toBe('hp1_0001' + 'a'.repeat(38) + 'A')
}

/** Wheel down to the very end; the newest page loaded, the reader at the end. */
async function wheelToEnd(page: Page): Promise<void> {
  const scroller = page.locator(LIST_SEL)
  await scroller.hover()
  for (let round = 0; round < 60; round++) {
    const state = await historyState(page)
    if (state?.hasLater === false) break
    await page.mouse.wheel(0, SCROLL_STEP)
    await page.waitForTimeout(SCROLL_PAUSE_MS)
  }
  await expect.poll(async () => (await historyState(page))?.hasLater, { message: 'the walk reached the newest message' }).toBe(false)
}

test.describe.configure({ retries: 0 }) // Deterministic fixture; never retry an assertion into green.

// The synthetic page owns its context. Explicit empty storage state overrides
// the shared gateway auth inherited even by manually created contexts; the
// absolute harness URL never relies on the shared base URL.
test('a newer page held back until after the return to the end never breaks the screen order', async ({ browser }) => {
  test.setTimeout(300_000)
  const context = await browser.newContext({
    viewport: VIEWPORT,
    storageState: { cookies: [], origins: [] },
  })
  const page = await context.newPage()
  try {
    await openHarness(page)

    // The reader's own way up (wheel), to the first message.
    await wheelToTop(page)
    expectChatOrderOnScreen(await onScreenPositions(page), 'at the top before the way back')

    // Hold the next newer page: its answer is computed, its delivery waits.
    const holdToken = await page.evaluate(() => window.__orderHarness.arm('newer'))

    // The reader's own way back down, to the end. The newer fill parks on the
    // hold; reaching the end fires the fresh latest read.
    await wheelToEnd(page)
    await expect.poll(() => page.evaluate(token => window.__orderHarness.arrived(token), holdToken),
      { message: 'the held newer page was requested on the way down' }).toBe(true)
    const stateAfterReturn = await historyState(page)
    expect(stateAfterReturn?.newerRequest.status, 'the latest read committed without an error').not.toBe('error')

    // Only now does the overtaken page arrive — the fault's decisive moment.
    // A bounded settle so any consequence of the delivery (a follow-up fill, an
    // error banner) has mounted before the assertions look.
    await page.evaluate(token => window.__orderHarness.release(token), holdToken)
    await page.waitForTimeout(1500)

    // Expected (issue #1772 row 1): the newest page stands alone on
    // screen, in chat order, with no error for the overtaken page.
    expectChatOrderOnScreen(await onScreenPositions(page), 'after the late page')
    await expect(page.getByText('Could not load newer messages'), 'no error for the overtaken page').toHaveCount(0)
    const finalState = await historyState(page)
    expect(finalState?.newerRequest.error, 'the store holds no newer error').toBeNull()
  } finally {
    await context.close()
  }
})

test('control: the same way up and back without a held page keeps the screen order', async ({ browser }) => {
  test.setTimeout(300_000)
  const context = await browser.newContext({
    viewport: VIEWPORT,
    storageState: { cookies: [], origins: [] },
  })
  const page = await context.newPage()
  try {
    await openHarness(page)
    await wheelToTop(page)
    expectChatOrderOnScreen(await onScreenPositions(page), 'at the top before the way back')
    await wheelToEnd(page)
    expectChatOrderOnScreen(await onScreenPositions(page), 'at the end after the way back')
    const state = await historyState(page)
    expect(state?.newerRequest.error, 'no newer error on the plain journey').toBeNull()
  } finally {
    await context.close()
  }
})
