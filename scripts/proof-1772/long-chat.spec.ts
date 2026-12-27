// Issue #1772: does the page stay when a long saved chat is scrolled by wheel?
//
// long-chat.jsonl has 169 entries with made-up text: answers, tool cards, a
// delegated helper with its result. Up to the top, to the end, up again, five
// speeds in turn; at last the helper line is expanded and collapsed.
// CLICK_ONLY=yes: only the last part, right after opening the chat.
// FROM=0,41,...: leaves out that many entries at the start; with a c also those only the model reads.
// START=n: continue with the speeds from try n + 1.
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { expect, test, type Page } from '@playwright/test'
import { GatewayProcess } from '../../tests/e2e/fixtures/gateway-process'
import { createTerminalSession } from '../../tests/e2e/fixtures/terminal-outcome-acceptance'

const HERE = path.resolve('scripts/proof-1772')
const LIST = '[data-testid="virtualized-message-list"]'
// wheel px and pause in ms
const SPEEDS = [[-700, 250], [-300, 60], [-150, 30], [-1500, 120], [-800, 400]] as const

const look = (page: Page) => page.evaluate(sel => {
  const list = document.querySelector<HTMLElement>(sel)
  if (!list) return null
  const top = list.getBoundingClientRect().top
  const rows = [...list.querySelectorAll<HTMLElement>('[data-index]')].map(row => {
    const box = row.getBoundingClientRect()
    return { k: row.dataset.historyRowKey ?? row.dataset.historyPosition ?? String(row.dataset.index), i: Number(row.dataset.index), y: Math.round(box.top - top), h: Math.round(box.height * 10) / 10, line: !!row.querySelector('[data-testid="helper-event-line"]') }
  })
  const mean = rows.length ? Math.round(rows.reduce((sum, row) => sum + row.h, 0) / rows.length * 10) / 10 : 0
  return { st: Math.round(list.scrollTop), sh: list.scrollHeight, view: list.clientHeight, width: list.clientWidth, drawn: rows.length, mean, rows }
}, LIST)

for (const from of (process.env.FROM ?? '0').split(',')) test(`the page stays while a long saved chat is scrolled, from entry ${from}`, async ({ browser }, testInfo) => {
  test.setTimeout(600_000)
  const n = testInfo.repeatEachIndex + 1 + Number(process.env.START ?? 0)
  const version = process.env.PROOF_VERSION ?? '?'
  const [px, pause] = SPEEDS[(n - 1) % SPEEDS.length]!
  const gateway = await GatewayProcess.start({ apiBase: 'http://127.0.0.1:9/v1', model: 'made-up', adminUsername: 'line-reader' })
  try {
    const made = await createTerminalSession(gateway)
    await gateway.kill9()
    gateway.assertStoppedForFixture()
    const place = [path.join(HERE, 'place-chat.py'), path.join(HERE, 'long-chat.jsonl'), path.join(gateway.homeDir, 'sessions', made.session.id, 'transcript.jsonl')]
    console.log('chat:', execFileSync('python3', ['-I', ...place, made.session.id, made.agent.id, from], { encoding: 'utf8' }).trim())
    await gateway.restart()
    const first = await gateway.apiFetch('GET', `/api/v1/sessions/${made.session.id}/messages?limit=20&min_rows=20`)
    expect(first.ok, 'SETUP: the server reads the saved chat').toBe(true)

    const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, storageState: { cookies: [], origins: [] } })
    const signIn = await context.newPage()
    await signIn.goto(gateway.baseURL)
    await signIn.locator('#login-username').pressSequentially(gateway.adminUsername)
    await signIn.locator('#login-password').pressSequentially(gateway.adminPassword)
    await signIn.getByRole('button', { name: 'Sign in' }).click()
    await expect(signIn.locator('#login-username'), 'SETUP: signed in').toBeHidden({ timeout: 60_000 })
    const page = await context.newPage()
    const errors: string[] = []
    const pages: string[] = []
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    page.on('pageerror', error => errors.push(error.stack ?? String(error)))
    page.on('response', async response => {
      const url = new URL(response.url())
      if (!/\/sessions\/[^/]+\/messages$/.test(url.pathname)) return
      const body = await response.json().catch(() => null) as { entries?: unknown[]; has_earlier?: boolean } | null
      pages.push(`limit ${url.searchParams.get('limit')} min ${url.searchParams.get('min_rows')} ${url.searchParams.has('before') ? 'older' : url.searchParams.has('after') ? 'newer' : 'latest'}: ${body?.entries?.length ?? '?'} entries, more ${body?.has_earlier}`)
    })
    const crash = async () => errors.find(error => /#185|Maximum update depth/i.test(error))
      ?? (await page.getByText('Something went wrong loading this page.').count() ? 'the error page is shown' : undefined)
    const receipt: Record<string, unknown> = { version, try: n, px, pause, state: 'stayed', from, pages }
    const heights: Record<string, number> = {}
    const trail: string[] = []
    const clicks: { open?: boolean; height: number }[] = []
    const drive = async (phase: string, by: number, steps: number, until: (view: NonNullable<Awaited<ReturnType<typeof look>>>) => boolean, hold = 1500) => {
      let still = 0
      for (let step = 1; step <= steps; step += 1) {
        receipt.step = `${phase}:${step}`
        await page.mouse.wheel(0, by)
        await page.waitForTimeout(pause)
        const view = await look(page)
        if (!view || await crash()) { trail.push(`${phase}:${step} ${view ? `st ${view.st}` : 'list gone'}`); return false }
        for (const row of view.rows) heights[row.k] = row.h
        if (step % 5 === 1) trail.push(`${phase}:${step} st ${view.st} of ${view.sh}, drawn ${view.drawn}, mean ${view.mean}`)
        receipt.last = view
        still = until(view) ? still + 1 : 0
        if (still > 0 && still * pause >= hold) return true
      }
      throw new Error(`SETUP: ${phase} did not reach its goal in ${steps} steps`)
    }
    let failure: unknown
    try {
      await page.goto(`${gateway.baseURL}/#/sessions/${made.session.id}`)
      await expect(page.locator(`${LIST} [data-index]`).first(), 'SETUP: the chat is open').toBeVisible({ timeout: 120_000 })
      await page.waitForTimeout(2500)
      receipt.opened = await look(page)
      const box = (await page.locator(LIST).boundingBox())!
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
      const line = page.getByTestId('helper-event-line').filter({ hasText: 'A delegated session handed back (final)' }).last()
      let lineSeen = false
      const ok = process.env.CLICK_ONLY === 'yes' || await drive('up', px, 600, view => { lineSeen ||= view.rows.some(row => row.line); return view.st <= 1 })
        && await drive('down', -px, 600, view => view.sh - view.st - view.view <= 1)
        && await drive('up-again', px, 600, view => view.st <= 1)
      receipt.top = await look(page)
      receipt.lineSeen = lineSeen
      if (ok) {
        if (process.env.CLICK_ONLY !== 'yes') await drive('to-line', 250, 80, view => view.rows.some(row => row.line && row.y > 100 && row.y < 600), 0)
        for (let click = 1; click <= 5 && !(await crash()); click += 1) {
          receipt.step = `click:${click}`
          await line.locator('summary').click({ timeout: 8000 })
          await page.waitForTimeout(500)
          if (await crash()) break
          const shown = await line.evaluate(element => { const box = element.closest('details') ?? element.querySelector('details'); return { open: box?.open, height: Math.round(element.getBoundingClientRect().height) } })
          clicks.push(shown)
          expect(shown.open, `click ${click} on the helper line ${click % 2 ? 'opens' : 'closes'} it`).toBe(click % 2 === 1)
        }
      }
    } catch (error) {
      failure = error
    }
    const found = await crash()
    if (found) Object.assign(receipt, { state: 'CRASH', error: found.slice(0, 1500) })
    else if (failure) Object.assign(receipt, { state: 'not finished', error: String(failure).slice(0, 400) })
    receipt.heights = Object.values(heights)
    console.log(`SCROLL ${version} from ${from}${process.env.CLICK_ONLY === 'yes' ? ', clicks only' : ''} try ${n}, wheel ${px} px every ${pause} ms: ${String(receipt.state)} at ${String(receipt.step)}`)
    console.log('SCROLLDATA ' + JSON.stringify({ ...receipt, clicks, trail }))
    expect(found, `the page stays while scrolling, at ${String(receipt.step)}`).toBeUndefined()
    if (failure) throw failure
  } finally {
    await gateway.kill9()
    await gateway.stop()
  }
})
