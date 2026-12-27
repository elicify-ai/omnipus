// A saved chat stays present while a person reaches the oldest message and
// returns through naturally sized tool cards, prose and highlighted code.
import { test, expect, type Page } from '@playwright/test'
import type http from 'node:http'
import type { SavedChatShape } from './fixtures/chat-crash-roundtrip-harness/main'
import { SAVED_LIST, checkSavedRestInstrument, expectSavedRest, observeSavedRest } from './fixtures/chat-crash-roundtrip-harness/rest'

let server: http.Server | undefined
let url = ''
let buildId = ''
const shapes: { shape: SavedChatShape; sources: number; cards: number }[] = [
  { shape: 'mixed saved answers', sources: 122, cards: 126 },
  { shape: 'two large saved answers', sources: 188, cards: 258 },
]

test.describe.configure({ retries: 0 })
test.beforeAll(async () => {
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const fs = await import('node:fs')
  const http = await import('node:http')
  const { fileURLToPath } = await import('node:url')
  const suffix = `${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  const output = path.join(os.tmpdir(), `saved-roundtrip-${suffix}`)
  buildId = `saved-roundtrip-${suffix}`
  process.env.HARNESS_SAVED_ROUNDTRIP_OUT = output
  process.env.HARNESS_BUILD_ID = buildId
  const { build } = await import('vite')
  await build({ configFile: path.join(path.dirname(fileURLToPath(import.meta.url)), 'fixtures/chat-crash-roundtrip-harness/vite.config.ts'), logLevel: 'warn' })
  const types: Record<string, string> = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.map': 'application/json', '.woff': 'font/woff', '.woff2': 'font/woff2' }
  server = http.createServer((request, response) => {
    const relative = decodeURIComponent((request.url || '/').split('?')[0])
    const file = relative === '/' ? path.join(output, 'index.html') : path.join(output, relative)
    if (!file.startsWith(output)) { response.writeHead(403); response.end(); return }
    fs.readFile(file, (error, bytes) => {
      if (error) { response.writeHead(404); response.end(); return }
      response.writeHead(200, { 'Content-Type': types[path.extname(file)] || 'application/octet-stream' })
      response.end(bytes)
    })
  })
  await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve))
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('BLOCKED: saved-chat fixture did not listen')
  url = `http://127.0.0.1:${address.port}/`
})
test.afterAll(async () => { await new Promise<void>(resolve => server ? server.close(() => resolve()) : resolve()) })

// The first case proves the real physical/mutation recorder before a drive.
// A restored endpoint alone must not hide a movement or same-task row churn.
test('the saved-chat rest instrument sees a transient blank strip and same-task row addition and removal', async ({ browser }) => {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, storageState: { cookies: [], origins: [] } })
  try { await checkSavedRestInstrument(await context.newPage()) } finally { await context.close() }
})

async function snapshot(page: Page) {
  return page.evaluate(selector => {
    const list = document.querySelector<HTMLElement>(selector)
    const state = window.__store.getState()
    const input = window.__savedCrashInput
    const rows = list ? [...list.querySelectorAll<HTMLElement>('[data-index]')].map(row => {
      const rect = row.getBoundingClientRect()
      return { key: row.dataset.historyPosition ?? row.dataset.historyAnchor ?? `aux:${row.dataset.index}`, top: rect.top - list.getBoundingClientRect().top, height: rect.height, highlighted: !!row.querySelector('pre.shiki') }
    }) : []
    return { at: performance.now(), listPresent: !!list, fatal: !!document.querySelector('[data-harness-fatal]'), top: list?.scrollTop ?? null,
      height: list?.scrollHeight ?? null, viewportHeight: list?.clientHeight ?? null, width: list?.clientWidth ?? null,
      sources: state.history.readerPositions.length, sourceCards: state.messages.reduce((sum, message) => sum + (message.tool_calls?.length ?? 0), 0),
      oldestLoaded: state.history.readerPositions[0] ?? null, oldestDrawn: !!list?.querySelector(`[data-history-position="${input.oldestPosition}"]`),
      hasEarlier: state.history.hasEarlier, mode: state.history.viewMode, request: state.history.requests.older,
      drawnCards: list?.querySelectorAll('[data-history-tool-row]').length ?? 0,
      physicalMean: rows.length ? rows.reduce((sum, row) => sum + row.height, 0) / rows.length : null, rows }
  }, SAVED_LIST)
}
type SavedSnapshot = Awaited<ReturnType<typeof snapshot>>
type DriveStep = { phase: 'opening' | 'first-up' | 'older-up' | 'before-down' | 'newer-down'; step: number; view: SavedSnapshot }
const physicalMovement = (before: SavedSnapshot, after: SavedSnapshot) => before.rows.some(row => {
  const same = after.rows.find(candidate => candidate.key === row.key)
  return same !== undefined && Math.abs(same.top - row.top) > 1
})

async function driveWheels(page: Page, errors: string[], steps: DriveStep[], phase: 'first-up' | 'older-up' | 'newer-down', count: number, pixels: number, pause: number): Promise<void> {
  for (let step = 1; step <= count; step++) {
    if (errors.some(error => /#185|Maximum update depth/i.test(error)) || steps.at(-1)?.view.listPresent === false) return
    await page.mouse.wheel(0, pixels)
    await page.waitForTimeout(pause)
    const view = await snapshot(page)
    steps.push({ phase, step, view })
    if (!view.listPresent || view.fatal) return
  }
}
function assertNoSavedCrash(errors: string[], steps: DriveStep[], opened: boolean): void {
  const crash = errors.filter(error => /#185|Maximum update depth/i.test(error))
  const last = steps.at(-1)
  expect(crash, `no React maximum-update-depth failure at ${last?.phase}:${last?.step}; first=${crash[0] ?? '(none)'}`).toEqual([])
  expect(opened && last?.view.listPresent, `the successfully opened message list remains present at ${last?.phase}:${last?.step}`).toBe(true)
  expect(last?.view.fatal, 'a successful saved-chat opening is never replaced by the fatal page').toBe(false)
}

for (const fixture of shapes) {
  test(`${fixture.shape} stay on the page and come to rest after reaching the oldest message and scrolling back`, async ({ browser }, testInfo) => {
    test.setTimeout(180_000)
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, storageState: { cookies: [], origins: [] } })
    const page = await context.newPage()
    const errors: string[] = []
    const steps: DriveStep[] = []
    let opened = false
    let downMoved = false
    let rest: Awaited<ReturnType<typeof observeSavedRest>> | null = null
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    page.on('pageerror', error => errors.push(error.stack || String(error)))
    try {
      await page.goto(`${url}#${encodeURIComponent(JSON.stringify({ shape: fixture.shape }))}`)
      await page.waitForSelector(`${SAVED_LIST} [data-index], [data-harness-fatal]`, { state: 'attached', timeout: 15000 })
      expect(await page.locator('[data-harness-fatal]').count(), 'BLOCKED: saved chat must open before the wheel path is tested').toBe(0)
      expect(await page.evaluate(() => window.__buildId), 'the page is this invocation’s uniquely built fixture').toBe(buildId)
      opened = await page.locator(SAVED_LIST).count() === 1
      expect(opened, 'BLOCKED: the real saved message list opened successfully').toBe(true)
      const input = await page.evaluate(() => ({ sources: window.__savedCrashInput.totalSources, cards: window.__savedCrashInput.totalCards,
        oldest: window.__savedCrashInput.oldestPosition, verbose: window.__savedCrashInput.verbose(), requests: window.__savedCrashInput.requests.slice() }))
      expect({ sources: input.sources, cards: input.cards, verbose: input.verbose }, 'independent saved-record counts and Verbose-off input').toEqual({ sources: fixture.sources, cards: fixture.cards, verbose: 'normal' })
      expect(input.requests[0], 'the initial request has40 saved sources and at least20 rows').toMatchObject({ mode: 'latest', limit: 40, minRows: 20 })
      await page.waitForTimeout(2500)
      const opening = await snapshot(page)
      steps.push({ phase: 'opening', step: 0, view: opening })
      assertNoSavedCrash(errors, steps, opened)
      expect({ height: opening.viewportHeight, width: opening.width }, 'the natural browser list has its specified749x1180 physical viewport').toEqual({ height: 749, width: 1180 })
      expect(opening.height! - opening.top! - opening.viewportHeight!, 'BLOCKED: opening starts at the real latest end').toBeLessThanOrEqual(1)
      const box = await page.locator(SAVED_LIST).boundingBox()
      expect(box, 'BLOCKED: the mouse target is the actual saved list').not.toBeNull()
      await page.mouse.move(box!.x + box!.width / 2, box!.y + box!.height / 2)
      await driveWheels(page, errors, steps, 'first-up', 5, -800, 400)
      assertNoSavedCrash(errors, steps, opened)
      await page.waitForTimeout(2000)
      await driveWheels(page, errors, steps, 'older-up', 50, -700, 250)
      assertNoSavedCrash(errors, steps, opened)
      const beforeDown = await snapshot(page)
      steps.push({ phase: 'before-down', step: 0, view: beforeDown })
      expect(beforeDown.sources, 'BLOCKED: ordinary older paging loads the complete specified saved source sequence').toBe(fixture.sources)
      expect(beforeDown.sourceCards, 'BLOCKED: the loaded real chat adapter has all specified saved tool cards').toBe(fixture.cards)
      expect({ position: beforeDown.oldestLoaded, hasEarlier: beforeDown.hasEarlier, drawn: beforeDown.oldestDrawn, top: beforeDown.top }, 'BLOCKED: position0 is loaded and drawn at the oldest edge before scrolling down').toEqual({ position: input.oldest, hasEarlier: false, drawn: true, top: 0 })
      expect(steps.some((entry, index) => index > 0 && physicalMovement(steps[index - 1]!.view, entry.view)), 'BLOCKED: real wheel input physically moved saved rows toward older messages').toBe(true)
      await driveWheels(page, errors, steps, 'newer-down', 25, 1500, 200)
      downMoved = steps.some((entry, index) => entry.phase === 'newer-down' && index > 0 && physicalMovement(steps[index - 1]!.view, entry.view))
      assertNoSavedCrash(errors, steps, opened)
      expect(downMoved, 'BLOCKED: at least one downward step physically moves a saved row instead of staying at the oldest edge').toBe(true)
      expect(errors, 'every unexpected console or page error fails the saved-chat wheel journey').toEqual([])
      rest = await observeSavedRest(page)
      assertNoSavedCrash(errors, steps, opened)
      expectSavedRest(rest)
      expect(await page.locator(SAVED_LIST).count(), 'the real saved list remains on the page after the full rest observation').toBe(1)
      expect(errors, 'errors arriving during rest are not hidden by a drive-only check').toEqual([])
    } finally {
      const diagnostic = { fixture, retry: testInfo.retry, repeat: testInfo.repeatEachIndex, opened, downMoved,
        maximumLoadedSources: Math.max(0, ...steps.map(entry => entry.view.sources)), maximumLoadedCards: Math.max(0, ...steps.map(entry => entry.view.sourceCards)),
        crash185: errors.filter(error => /#185|Maximum update depth/i.test(error)), errors, steps, rest }
      console.log(`saved round-trip diagnostic: ${JSON.stringify(diagnostic)}`)
      await testInfo.attach('saved-roundtrip-observations', { body: JSON.stringify(diagnostic, null, 2), contentType: 'application/json' })
      await context.close()
    }
  })
}
