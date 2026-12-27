// Issue #1772: does the page stay when a helper's collapsed line is expanded?
//
// 1280 x 900, real app and real server, short saved chats with made-up text: a
// few messages of different heights, a delegated helper with its result, the
// person stands at the end. The line is expanded and collapsed three times.
// One test is one pass over all shapes, each in a fresh page.
//
// MESSAGES=8,12,...: messages before the helper  LINES=3,10,...: lines of its result

import { expect, test } from '@playwright/test'
import { GatewayProcess } from '../../tests/e2e/fixtures/gateway-process'
import { E2E_FALLBACK } from '../../tests/e2e/fixtures/e2e-model'
import { startHeldStreamProvider } from '../../tests/e2e/fixtures/held-stream-provider'
import { createTerminalSession } from '../../tests/e2e/fixtures/terminal-outcome-acceptance'
import { openSessionByDeepLink } from '../../tests/e2e/fixtures/session-setup'
import { answer, question, toolCard, writeChat, type Entry } from './made-up-chat'

const LIST = '[data-testid="virtualized-message-list"]'
const numbers = (value: string | undefined, otherwise: string) => (value ?? otherwise).split(',').map(Number)
const SHAPES = numbers(process.env.MESSAGES, '8,12,18,24,30').flatMap(messages =>
  numbers(process.env.LINES, '3,10,25,40').map(lines => ({ messages, lines })))

const helperEvent = (text: string): Entry => ({
  type: 'system', role: 'system', system_subtype: 'helper_event', content: text,
  helper_event: { helper_session_id: 'made-up-helper', helper_title: 'Made-up task', kind: 'finished', text, created_at: '2026-07-01T12:00:00Z' },
})

function chat(messages: number, lines: number): Entry[] {
  const heights = [1, 4, 0, 12, 2, 0, 7, 1, 24, 3]
  const before = Array.from({ length: messages }, (_, i) => {
    if (i % 3 === 0) return question(i)
    return heights[i % 10] === 0 ? toolCard(i) : answer(heights[i % 10]!)
  })
  const result = Array.from({ length: lines }, (_, i) => `- made-up result line ${i + 1} of the helper`).join('\n')
  return [...before, helperEvent(`A delegated session handed back (final): Task complete.\n${result}`), { type: 'system', role: 'system', content: '' }]
}

test('the page stays when the helper line is expanded and collapsed', async ({ browser }, testInfo) => {
  test.setTimeout(600_000)
  const model = await startHeldStreamProvider({ promptIncludes: 'unused', releaseText: 'unused' })
  let gateway: GatewayProcess | undefined
  const crashed: string[] = []
  const unusable: string[] = []
  try {
    gateway = await GatewayProcess.start({ apiBase: model.url, model: E2E_FALLBACK.model, adminUsername: 'line-reader' })
    const sessions: string[] = []
    for (let i = 0; i < SHAPES.length; i += 2) {
      const made = await createTerminalSession(gateway)
      sessions.push(made.session.id, made.otherSession.id)
    }
    await gateway.kill9()
    gateway.assertStoppedForFixture()
    SHAPES.forEach((shape, i) => writeChat(gateway!, sessions[i]!, chat(shape.messages, shape.lines)))
    await gateway.restart()

    const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, storageState: { cookies: [], origins: [] } })
    const signIn = await context.newPage()
    await signIn.goto(gateway.baseURL)
    await signIn.locator('#login-username').pressSequentially(gateway.adminUsername)
    await signIn.locator('#login-password').pressSequentially(gateway.adminPassword)
    await signIn.getByRole('button', { name: 'Sign in' }).click()
    await expect(signIn.locator('#login-username'), 'SETUP: signed in').toBeHidden({ timeout: 20_000 })

    for (const [i, shape] of SHAPES.entries()) {
      const name = `${shape.messages} messages, ${shape.lines} lines`
      const page = await context.newPage()
      const errors: string[] = []
      page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
      page.on('pageerror', error => errors.push(error.stack ?? String(error)))
      const crash = async () => errors.find(error => /#185|Maximum update depth/i.test(error))
        ?? (await page.getByText('Something went wrong loading this page.').count() ? 'the error page is shown' : undefined)
      const receipt = { version: process.env.PROOF_VERSION ?? '?', pass: testInfo.repeatEachIndex + 1, ...shape, state: 'kept', at: '', error: '', heights: [] as number[], list: '' }
      const measure = () => page.evaluate(sel => {
        const list = document.querySelector<HTMLElement>(sel)
        return { top: list?.scrollTop ?? -1, height: list?.scrollHeight ?? -1, view: list?.clientHeight ?? -1, rows: list?.querySelectorAll('[data-index]').length ?? 0 }
      }, LIST)
      let step = 'opening'
      try {
        await openSessionByDeepLink(page, sessions[i]!, gateway.baseURL)
        const line = page.getByTestId('helper-event-line')
        await expect(line, 'SETUP: the helper line is shown').toBeVisible({ timeout: 20_000 })
        await page.waitForTimeout(1500)
        const start = await measure()
        receipt.list = `scrollTop ${Math.round(start.top)}, height ${start.height}, view ${start.view}, rows drawn ${start.rows}`
        for (let round = 1; round <= 3 && !(await crash()); round += 1) {
          for (const action of ['expand', 'collapse']) {
            step = `${action} ${round}`
            await line.locator('summary').click({ timeout: 5_000 })
            await page.waitForTimeout(600)
            receipt.heights.push((await measure()).height)
            if (await crash()) break
          }
        }
      } catch (error) {
        // Without a crash the shape could not be tried: invalid, named below.
        if (!(await crash())) { receipt.state = 'INVALID'; receipt.error = String(error).slice(0, 300); unusable.push(`${name}: ${receipt.error}`) }
      }
      const found = await crash()
      if (found) {
        receipt.state = 'CRASH'
        receipt.at = step
        receipt.error = found.slice(0, 1500)
        crashed.push(`${name} at ${step}`)
      }
      console.log(`EXPAND ${JSON.stringify(receipt)}`)
      await page.close()
    }
    await context.close()
    expect(crashed, 'the page stays in every shape').toEqual([])
    expect(unusable, 'SETUP: every shape could be tried').toEqual([])
  } finally {
    try { if (gateway) { await gateway.kill9(); await gateway.stop() } } finally { await model.close() }
  }
})
