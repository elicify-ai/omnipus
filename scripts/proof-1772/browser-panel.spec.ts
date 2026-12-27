// Issue #1772: a short saved chat, a person reads 800 px above the end, no answer
// is running. The Browser panel is opened for eight seconds and closed again.
//
// 375 x 812, real app and server, a real browser behind the panel, made-up text.
// Records every write of the list's position with its call stack, the reading
// mode at that moment and the messages from the server around it.
//
// PANEL=browser|library  CHROME=<browser for the panel>
// DIST=<page files handed to the browser instead of the server's own>
import fs from 'node:fs'
import path from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { GatewayProcess } from '../../tests/e2e/fixtures/gateway-process'
import { E2E_FALLBACK } from '../../tests/e2e/fixtures/e2e-model'
import { startHeldStreamProvider } from '../../tests/e2e/fixtures/held-stream-provider'
import { createTerminalSession } from '../../tests/e2e/fixtures/terminal-outcome-acceptance'
import { openSessionByDeepLink } from '../../tests/e2e/fixtures/session-setup'
import { answer, question, toolCard, writeChat } from './made-up-chat'

const LIST = '[data-testid="virtualized-message-list"]'
const PANEL = process.env.PANEL === 'library' ? 'library' : 'browser'
const TYPES: Record<string, string> = {
  '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.json': 'application/json',
  '.woff2': 'font/woff2', '.wasm': 'application/wasm', '.png': 'image/png',
}
interface Note { at: number; what: string; st: number; to?: string; mode: string; stack?: string }
declare global { interface Window { __notes: Note[]; __mode(): string } }

test.describe.configure({ retries: 0 })
test.use({ viewport: { width: 375, height: 812 }, hasTouch: true, isMobile: true, storageState: { cookies: [], origins: [] } })

function record(sel: string) {
  const notes: Note[] = []
  window.__notes = notes
  const list = () => document.querySelector<HTMLElement>(sel)
  // The reading mode as the list itself holds it.
  window.__mode = () => {
    const element = list() as (HTMLElement & Record<string, unknown>) | null
    const key = element && Object.keys(element).find(name => name.startsWith('__reactFiber$'))
    type Fiber = { memoizedState: unknown; return: Fiber | null }
    let fiber = key ? element[key] as Fiber | null : null
    for (let up = 0; fiber && up < 30; up += 1, fiber = fiber.return) {
      let hook = fiber.memoizedState as { memoizedState?: unknown; next?: unknown } | null
      for (let i = 0; hook && typeof hook === 'object' && i < 80; i += 1, hook = hook.next as typeof hook) {
        const value = hook.memoizedState as { current?: { history?: { viewMode?: string; viewGeneration?: number } } } | null | undefined
        const history = value && typeof value === 'object' ? value.current?.history : undefined
        if (history?.viewMode) return `${history.viewMode} ${history.viewGeneration ?? ''}`
      }
    }
    return '?'
  }
  const note = (what: string, extra: Partial<Note> = {}) => notes.push({ at: Date.now(), what, st: Math.round(list()?.scrollTop ?? -1), mode: window.__mode(), ...extra })
  const stack = () => (new Error().stack ?? '').split('\n').slice(3, 14).map(line => line.trim()).join(' < ')
  const native = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTop')!
  Object.defineProperty(Element.prototype, 'scrollTop', { ...native, set(this: Element, value: number) {
    if (this.matches(sel)) note('write scrollTop', { to: String(value), stack: stack() })
    native.set!.call(this, value)
  } })
  for (const name of ['scrollTo', 'scrollBy', 'scroll', 'scrollIntoView'] as const) {
    const was = Element.prototype[name] as (...args: unknown[]) => void
    ;(Element.prototype as unknown as Record<string, unknown>)[name] = function (this: Element, ...args: unknown[]) {
      if (this.matches(sel) || this.closest(sel)) note(name, { to: JSON.stringify(args), stack: stack() })
      return was.apply(this, args)
    }
  }
  const focus = HTMLElement.prototype.focus
  HTMLElement.prototype.focus = function (options) {
    note(`focus ${this.tagName} ${this.getAttribute('aria-label') ?? this.dataset.testid ?? ''}`, { stack: stack() })
    focus.call(this, options)
  }
  document.addEventListener('scroll', event => { if (event.target === list()) note('scroll event') }, true)
  const Native = window.WebSocket
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      this.addEventListener('message', event => {
        if (typeof event.data !== 'string') return
        let type = '?'
        try { type = String((JSON.parse(event.data) as { type?: string }).type) } catch { /* not JSON: noted as '?' */ }
        note(`from the server: ${type}`)
      })
    }
  }
  let last = ''
  const watch = () => {
    const mode = window.__mode(), element = list()
    const now = `${mode}, ${element?.scrollHeight} high, ${element?.clientWidth} x ${element?.clientHeight}, ${element?.querySelectorAll('[data-index]').length} rows, ${element ? getComputedStyle(element).visibility : 'no list'}, top ${Math.round(element?.scrollTop ?? -1)}`
    if (now !== last) note(`now: ${now}`)
    last = now
    requestAnimationFrame(watch)
  }
  requestAnimationFrame(watch)
}

const at = (page: Page) => page.evaluate(sel => {
  const list = document.querySelector<HTMLElement>(sel)!
  return { st: Math.round(list.scrollTop), sh: list.scrollHeight, ch: list.clientHeight, gap: Math.round(list.scrollHeight - list.scrollTop - list.clientHeight), button: list.querySelectorAll('button[aria-label="Return to latest"]').length }
}, LIST)

test(`the ${PANEL} panel over a short chat keeps the place`, async ({ page, context }, testInfo) => {
  test.setTimeout(480_000)
  const model = await startHeldStreamProvider({ promptIncludes: 'unused', releaseText: 'unused' })
  let gateway: GatewayProcess | undefined
  try {
    gateway = await GatewayProcess.start({
      apiBase: model.url, model: E2E_FALLBACK.model, adminUsername: 'panel-reader',
      env: process.env.CHROME ? { OMNIPUS_TOOLS_BROWSER_EXEC_PATH: process.env.CHROME } : {},
    })
    const made = await createTerminalSession(gateway)
    await gateway.kill9()
    gateway.assertStoppedForFixture()
    writeChat(gateway, made.session.id, Array.from({ length: 18 }, (_, i) => [question(i), answer(3), toolCard(i), answer(5)][i % 4]!))
    await gateway.restart()
    const origin = new URL(gateway.baseURL).origin
    const dist = process.env.DIST
    if (dist) {
      await context.route(url => url.origin === origin && !/^\/(api|ws|preview|health|ready)/.test(url.pathname), async route => {
        const name = new URL(route.request().url()).pathname
        const file = path.join(dist, name === '/' ? 'index.html' : name)
        if (!fs.existsSync(file) || !fs.statSync(file).isFile()) return route.continue()
        await route.fulfill({ body: fs.readFileSync(file), contentType: TYPES[path.extname(file)] ?? 'application/octet-stream' })
      })
    }
    await page.addInitScript(`(${record.toString()})(${JSON.stringify(LIST)})`)
    await page.goto(gateway.baseURL)
    await page.locator('#login-username').pressSequentially(gateway.adminUsername)
    await page.locator('#login-password').pressSequentially(gateway.adminPassword)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await expect(page.locator('#login-username'), 'SETUP: signed in').toBeHidden({ timeout: 90_000 })
    await openSessionByDeepLink(page, made.session.id, gateway.baseURL)
    await expect(page.locator(`${LIST} [data-index]`).first(), 'SETUP: the saved chat is open').toBeVisible({ timeout: 90_000 })
    await page.waitForTimeout(3000)
    const start = await at(page)
    const box = (await page.locator(LIST).boundingBox())!
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    for (let i = 0; i < 40 && (await at(page)).gap < 800; i += 1) {
      await page.mouse.wheel(0, -120)
      await page.waitForTimeout(60)
    }
    await page.waitForTimeout(1500)
    const before = await at(page)
    expect(before.gap, 'SETUP: the person reads further up').toBeGreaterThanOrEqual(800)
    await page.evaluate(() => { window.__notes.length = 0 })
    const opened = await page.evaluate(() => Date.now())
    if (PANEL === 'browser') await page.getByRole('button', { name: 'Open browser', exact: true }).click({ timeout: 30_000 })
    else {
      await page.getByRole('button', { name: 'Open panels menu' }).click({ timeout: 30_000 })
      await page.getByRole('menuitem', { name: 'Library', exact: true }).click({ timeout: 30_000 })
    }
    await expect(page.locator(`#side-panel-title-${PANEL}`), 'SETUP: the panel is open').toBeVisible({ timeout: 30_000 })
    await page.waitForTimeout(8000)
    const covered = await at(page)
    const picture = path.join(testInfo.outputDir, 'panel.png')
    await page.screenshot({ path: picture })
    const shown = (await page.getByTestId('side-panel').innerText()).replace(/\s+/g, ' ').slice(0, 300)
    const back = page.locator('[data-testid="panel-back"]:visible')
    await (await back.count() ? back.first() : page.getByTestId('panel-close')).click()
    await page.waitForTimeout(5000)
    const after = await at(page)
    const notes = (await page.evaluate(() => window.__notes)).map(note => ({ ...note, at: note.at - opened }))
    console.log(`PANELPLACE ${process.env.PROOF_VERSION ?? dist ?? '?'} ${PANEL}: ${JSON.stringify({ start, before, covered, after, shown })}`)
    for (const note of notes) console.log(`NOTE ${note.at} ms | ${note.what}${note.to ? ` to ${note.to}` : ''} | st ${note.st} | ${note.mode}${note.stack ? ` | ${note.stack}` : ''}`)
    expect(Math.abs(covered.st - before.st), 'the list does not move while the panel is open').toBeLessThanOrEqual(1)
    expect(Math.abs(after.st - before.st), 'the list is where it was after the panel is closed').toBeLessThanOrEqual(1)
  } finally {
    try { if (gateway) { await gateway.kill9(); await gateway.stop() } } finally { await model.close() }
  }
})
