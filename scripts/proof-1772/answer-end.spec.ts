// Issue #1772: does the line a person reads jump when an answer ends close to
// the moment a side panel is closed?
//
// 375 px wide, a saved chat with rows of very different heights and tool cards,
// real app and real server. The model is a local stand-in with made-up text.
// One test is one step: the answer ends STEP ms after the panel is closed
// (negative: before). Two answers finish while the person reads before the first
// measured one. A try whose answer did not end within 25 ms of the wanted moment
// is invalid: it is printed and counted, and another one is made (six at most).
//
// PANEL=browser|library  SECOND=yes|no (a second message waits and goes out when
// the first answer ends)  STEPS=-300,-250,...
//
// "The answer ends" is the moment its last message reaches the page: the frame
// "done", or with a second message waiting the frame with the last words, because
// "done" then comes only after the second answer.

import { expect, test, type Page } from '@playwright/test'
import { GatewayProcess } from '../../tests/e2e/fixtures/gateway-process'
import { E2E_FALLBACK } from '../../tests/e2e/fixtures/e2e-model'
import { startHeldStreamProvider, type HeldStreamProvider } from '../../tests/e2e/fixtures/held-stream-provider'
import { createTerminalSession } from '../../tests/e2e/fixtures/terminal-outcome-acceptance'
import { openSessionByDeepLink } from '../../tests/e2e/fixtures/session-setup'
import { chatInput, openSidebar } from '../../tests/e2e/fixtures/selectors'
import { answer, question, toolCard, writeChat, type Entry } from './made-up-chat'

const LIST = '[data-testid="virtualized-message-list"]'
const LAST_WORD = 'ANSWERENDSHERE'
const PANEL = process.env.PANEL === 'library' ? 'library' : 'browser'
const SECOND = process.env.SECOND === 'yes'
const STEPS = (process.env.STEPS ?? '0').split(',').map(Number)
// CASE=earlier: no answer is running. A panel was open once before while the list
// moved under it, older messages have been loaded since, and the person reads
// below a stretch whose rows were never drawn. The position noted under the first
// panel lies in that stretch.
// TURN=yes: the phone is turned and back before the second panel, so that the
// list forgets every row height and the rows at the noted position are not measured.
const TURN = process.env.TURN === 'yes'
const CASE = process.env.CASE === 'earlier' ? 'earlier' : 'steps'
const WINDOW_MS = 25
const VALID_WANTED = 3
const TRIES_MAX = 6
const READ_ABOVE_END_PX = 4800
const answerPrompt = (n: number) => `stand-in answer ${String(n).padStart(2, '0')}`
const secondPrompt = (n: number) => `stand-in follow-up ${String(n).padStart(2, '0')}`

interface Shot { st: number; sh: number; ch: number; w: number; moved: number | null; drawnRows: number }
interface Recorder {
  frames: { type: string; at: number; last: boolean }[]
  line?: HTMLElement
  lineAt: { id: string; index: number; text: string; top: number }
  run(offset: number, latency: number, second: boolean): Promise<{ close: number; end: number; release: number; done: number | null; firstMove: number | null; maxMove: number; at1: Shot; at5: Shot; lastEvents: string }>
  shot(): Shot
  /** Samples the list from now on, until run() has measured: [time, scrollTop, content height, line moved]. */
  follow(): void
  trace: [number, number, number, number | null][]
  following: boolean
  /** The highest place a row was ever drawn at, counted from the end of the content. */
  drawnFromEnd: number
  /** The last scroll position while the app was not the first thing in the page (a menu or panel lay before it). */
  noted: number | null
  onEnd?: () => void
}
declare global { interface Window { __rec: Recorder; __finishAnswer(): Promise<void> } }

test.describe.configure({ retries: 0 })
test.use({ viewport: { width: 375, height: 812 }, storageState: { cookies: [], origins: [] } })

function installRecorder(lastWord: string, listSel: string) {
  const rec = { frames: [] as { type: string; at: number; last: boolean }[], lineAt: { id: '', index: 0, text: '', top: 0 }, trace: [] as [number, number, number, number | null][], following: false } as unknown as Recorder
  window.__rec = rec
  const Native = window.WebSocket
  // Only listens: every socket and every message stays the real one.
  window.WebSocket = class extends Native {
    constructor(url: string | URL, protocols?: string | string[]) {
      super(url, protocols)
      this.addEventListener('message', event => {
        if (typeof event.data !== 'string') return
        const type = /"type":"([a-z_]+)"/.exec(event.data.slice(-4000))?.[1] ?? '?'
        const real = (() => { try { return String((JSON.parse(event.data) as { type?: string }).type) } catch { return type } })()
        rec.frames.push({ type: real, at: performance.now(), last: event.data.includes(lastWord) && real !== 'message' })
        rec.onEnd?.()
      })
    }
  }
  rec.drawnFromEnd = 0
  rec.noted = null
  document.addEventListener('scroll', event => {
    const list = event.target instanceof Element && event.target.matches(listSel) ? event.target : null
    const app = list?.closest('body > *')
    if (list && app && app !== document.body.firstElementChild) rec.noted = list.scrollTop
  }, true)
  const watchDrawn = () => {
    const list = document.querySelector<HTMLElement>(listSel)
    const first = list?.querySelector<HTMLElement>('[data-index]')
    if (list && first) {
      const top = first.getBoundingClientRect().top - list.getBoundingClientRect().top + list.scrollTop
      rec.drawnFromEnd = Math.max(rec.drawnFromEnd, list.scrollHeight - top)
    }
    requestAnimationFrame(watchDrawn)
  }
  requestAnimationFrame(watchDrawn)
  const sleep = (ms: number) => new Promise<void>(resolve => setTimeout(resolve, ms))
  const lineTop = () => {
    let element = rec.line
    if (!element?.isConnected) {
      const message = [...document.querySelectorAll<HTMLElement>(`${listSel} [data-index] [data-message-id]`)].find(row => row.dataset.messageId === rec.lineAt.id)
      element = message ? [...message.querySelectorAll('p')][rec.lineAt.index] : undefined
      if (element && element.textContent !== rec.lineAt.text) element = undefined
    }
    const box = element?.getBoundingClientRect()
    return box && box.height > 0 ? box.top : null
  }
  rec.shot = () => {
    const list = document.querySelector<HTMLElement>(listSel)
    const top = lineTop()
    return { st: list?.scrollTop ?? -1, sh: list?.scrollHeight ?? -1, ch: list?.clientHeight ?? -1, w: list?.clientWidth ?? -1,
      moved: top === null ? null : Math.round((top - rec.lineAt.top) * 100) / 100, drawnRows: list?.querySelectorAll('[data-index]').length ?? 0 }
  }
  rec.follow = () => {
    rec.trace = []
    rec.following = true
    const sample = () => {
      if (!rec.following) return
      const last = rec.trace.at(-1)
      const list = document.querySelector<HTMLElement>(listSel)
      const now = performance.now(), st = list?.scrollTop ?? -1, sh = list?.scrollHeight ?? -1
      // Every jump of the position or shrinking of the list, otherwise four times a second.
      if (!last || Math.abs(st - last[1]) > 1 || sh < last[2] - 1 || now - last[0] >= 250) rec.trace.push([now, st, sh, rec.shot().moved])
      requestAnimationFrame(sample)
    }
    sample()
  }
  rec.run = async (offset, latency, second) => {
    const button = document.querySelector<HTMLElement>('[data-testid="panel-close"]')
    if (!button) throw new Error('SETUP: no close button')
    rec.frames.length = 0
    let close = 0, end = 0, release = 0
    const ended = new Promise<void>(resolve => {
      rec.onEnd = () => {
        const frame = rec.frames.at(-1)!
        if (end || !(second ? frame.last : frame.type === 'done')) return
        end = frame.at
        resolve()
      }
    })
    const click = () => { close = performance.now(); button.click() }
    const finish = () => { release = performance.now(); void window.__finishAnswer() }
    if (offset > 0) {
      const lead = offset - latency
      if (lead >= 0) { click(); await sleep(lead); finish() }
      else { finish(); await sleep(-lead); click() }
      await ended
    } else {
      finish()
      await ended
      await sleep(-offset)
      click()
    }
    let firstMove: number | null = null, maxMove = 0
    const from = Math.max(close, performance.now() - 2000)
    const watch = async (until: number) => {
      while (performance.now() < until) {
        await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
        const top = lineTop()
        if (top === null) continue
        const moved = top - rec.lineAt.top
        if (Math.abs(moved) > Math.abs(maxMove)) maxMove = moved
        if (Math.abs(moved) > 1 && firstMove === null) firstMove = performance.now() - close
      }
    }
    await watch(from + 1000)
    const at1 = rec.shot()
    await watch(from + 5000)
    const at5 = rec.shot()
    rec.onEnd = undefined
    rec.following = false
    const kinds = rec.frames.filter((frame, i, all) => frame.type !== all[i - 1]?.type || frame.last).slice(-12)
    return { close, end, release, done: rec.frames.find(frame => frame.type === 'done')?.at ?? null, firstMove, maxMove: Math.round(maxMove * 100) / 100,
      at1, at5, lastEvents: kinds.map(frame => `${frame.type}${frame.last ? '*' : ''}@${Math.round(frame.at - close)}`).join(' ') }
  }
}

const place = (page: Page) => page.evaluate(sel => {
  const list = document.querySelector<HTMLElement>(sel)!
  return { st: list.scrollTop, sh: list.scrollHeight, gap: list.scrollHeight - list.scrollTop - list.clientHeight }
}, LIST)

async function goToEnd(page: Page) {
  await expect(page.getByTestId('stop-btn'), 'SETUP: no answer is running').toHaveCount(0, { timeout: 30_000 })
  await expect.poll(async () => {
    const button = page.locator(`${LIST} button[aria-label="Return to latest"]`)
    if ((await place(page)).gap > 1 && await button.count()) await button.first().click({ timeout: 2_000 }).catch(() => {})
    return (await place(page)).gap
  }, { message: 'SETUP: back at the end of the chat', timeout: 20_000 }).toBeLessThanOrEqual(1)
}

async function readFurtherUp(page: Page, px: number) {
  const box = (await page.locator(LIST).boundingBox())!
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  for (let i = 0; i < 80 && (await place(page)).gap < px; i += 1) {
    await page.mouse.wheel(0, -400)
    await page.waitForTimeout(50)
  }
  expect((await place(page)).gap, 'SETUP: the person reads further up').toBeGreaterThanOrEqual(px)
}

async function pickLine(page: Page) {
  for (let i = 0; i < 12; i += 1) {
    const picked = await page.evaluate(async sel => {
      const list = document.querySelector<HTMLElement>(sel)!
      const box = list.getBoundingClientRect()
      const middle = (box.top + box.bottom) / 2
      const lines = [...list.querySelectorAll<HTMLElement>('[data-index] [data-message-id]')].flatMap(message =>
        [...message.querySelectorAll('p')].map((p, index) => ({ p, index, id: message.dataset.messageId!, box: p.getBoundingClientRect() })))
        .filter(line => line.box.height > 0 && line.box.top >= box.top && line.box.bottom <= box.bottom)
        .sort((a, b) => Math.abs(a.box.top - middle) - Math.abs(b.box.top - middle))
      const line = lines[0]
      if (!line) return null
      await new Promise(resolve => setTimeout(resolve, 200))
      const top = line.p.getBoundingClientRect().top
      if (!line.p.isConnected || Math.abs(top - line.box.top) > 0.1) return null
      window.__rec.line = line.p
      window.__rec.lineAt = { id: line.id, index: line.index, text: line.p.textContent ?? '', top }
      return { id: line.id, top }
    }, LIST)
    if (picked) return picked
    // Inside one huge row there may be no whole line in view: read a little further.
    if (i % 3 === 2) await page.mouse.wheel(0, -300)
    await page.waitForTimeout(80)
  }
  throw new Error('SETUP: no line held still before the panel was opened')
}

async function openPanel(page: Page) {
  if (PANEL === 'library') {
    await openSidebar(page)
    await page.getByTestId('sidebar-library-button').click({ timeout: 15_000 })
  } else {
    await page.getByRole('button', { name: 'Open browser', exact: true }).click({ timeout: 15_000 })
  }
  await expect(page.locator(`#side-panel-title-${PANEL}`), 'SETUP: the panel is open').toBeVisible({ timeout: 20_000 })
  await expect(page.getByTestId('panel-close'), 'SETUP: the panel can be closed').toBeVisible()
}

/** Rows of very different heights: one line next to several thousand px. */
const mixedChat = (): Entry[] => Array.from({ length: 160 }, (_, i) =>
  [question(i), toolCard(i), answer(1), question(1000 + i), answer(4), toolCard(1000 + i), answer(12), answer(i % 16 === 7 ? 45 : 2)][i % 8]!)

async function openChat(page: Page, gateway: GatewayProcess, finish: () => void, entries = mixedChat()) {
  const ids = await createTerminalSession(gateway)
  await gateway.kill9()
  gateway.assertStoppedForFixture()
  writeChat(gateway, ids.session.id, entries)
  await gateway.restart()

  await page.exposeFunction('__finishAnswer', finish)
  await page.addInitScript(`(${installRecorder.toString()})(${JSON.stringify(LAST_WORD)}, ${JSON.stringify(LIST)})`)
  await page.goto(gateway.baseURL)
  await page.locator('#login-username').pressSequentially(gateway.adminUsername)
  await page.locator('#login-password').pressSequentially(gateway.adminPassword)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.locator('#login-username'), 'SETUP: signed in').toBeHidden({ timeout: 20_000 })
  await openSessionByDeepLink(page, ids.session.id, gateway.baseURL)
  await expect(page.locator(`${LIST} [data-index]`).first(), 'SETUP: the saved chat is open').toBeVisible({ timeout: 20_000 })
  await page.waitForTimeout(1500)
}

async function startAnswer(page: Page, model: HeldStreamProvider, n: number, second: boolean) {
  const record = model.evidence.promptRecords.find(entry => entry.promptIncludes === answerPrompt(n))!
  await chatInput(page).fill(answerPrompt(n))
  await chatInput(page).press('Enter')
  await expect.poll(() => record.chunksSent, { message: 'SETUP: the answer is being written', timeout: 20_000 }).toBeGreaterThanOrEqual(3)
  if (!second) return
  await chatInput(page).fill(secondPrompt(n))
  await chatInput(page).press('Enter')
  await expect(chatInput(page), 'SETUP: the second message is sent').toHaveValue('')
}

for (const step of CASE === 'steps' ? STEPS : []) {
  test(`${PANEL}, second message ${SECOND ? 'waiting' : 'none'}, answer ends ${step} ms after closing`, async ({ page }) => {
    test.setTimeout(420_000)
    const total = 2 + TRIES_MAX
    const model = await startHeldStreamProvider({
      promptIncludes: 'unused',
      chunkIntervalMs: 100,
      chunkText: '\n\nA made-up paragraph of the running answer, long enough to wrap over several lines on a narrow screen and to make the chat longer.',
      releaseText: `\n\n${LAST_WORD}`,
      scripts: Array.from({ length: total }, (_, i) => i + 1).flatMap(n => [
        { promptIncludes: answerPrompt(n), behavior: 'hold' as const },
        { promptIncludes: secondPrompt(n), behavior: 'answer' as const, answerText: 'A short made-up second answer. '.repeat(24) },
      ]),
    })
    let gateway: GatewayProcess | undefined
    try {
      gateway = await GatewayProcess.start({ apiBase: model.url, model: E2E_FALLBACK.model, adminUsername: 'panel-reader' })
      let current = 0
      await openChat(page, gateway, () => model.release(answerPrompt(current)))
      const loaded = await place(page)
      await goToEnd(page)

      const latencies: number[] = []
      const latency = () => [...latencies].sort((a, b) => a - b)[Math.floor(latencies.length / 2)]!
      for (let warm = 1; warm <= 2; warm += 1) {
        current = warm
        await startAnswer(page, model, warm, SECOND)
        await readFurtherUp(page, 2000)
        await page.waitForTimeout(1500)
        latencies.push(await page.evaluate(async second => {
          const rec = window.__rec
          rec.frames.length = 0
          const from = performance.now()
          const end = new Promise<number>(resolve => { rec.onEnd = () => { const f = rec.frames.at(-1)!; if (second ? f.last : f.type === 'done') resolve(f.at) } })
          void window.__finishAnswer()
          const at = await end
          rec.onEnd = undefined
          return at - from
        }, SECOND))
        await page.waitForTimeout(500)
        await goToEnd(page)
      }
      console.log(`setup: loaded ${loaded.sh} px, before the first try ${(await place(page)).sh} px, answer end arrives after ${latencies.map(Math.round).join(' and ')} ms`)

      let valid = 0
      const jumps: string[] = []
      for (let n = 3; n <= total && valid < VALID_WANTED; n += 1) {
        current = n
        const record = model.evidence.promptRecords.find(entry => entry.promptIncludes === answerPrompt(n))!
        await startAnswer(page, model, n, SECOND)
        await readFurtherUp(page, READ_ABOVE_END_PX)
        await pickLine(page)
        const before = await page.evaluate(() => window.__rec.shot())
        await page.evaluate(() => window.__rec.follow())
        await openPanel(page)
        const opened = await page.evaluate(() => performance.now())
        await page.waitForTimeout(400)
        const held = record.held
        const got = await page.evaluate(([offset, ms, second]) => window.__rec.run(offset as number, ms as number, second as boolean), [step, latency(), SECOND] as const)
        latencies.push(got.end - got.release)
        const trace = (await page.evaluate(() => window.__rec.trace)).map(([at, st, sh, moved]) => [Math.round(at - got.close), Math.round(st), sh, moved])
        const reached = Math.round(got.end - got.close)
        const why = !held ? 'the answer had ended before' : Math.abs(reached - step) > WINDOW_MS ? `ended at ${reached} ms`
          : before.moved !== 0 ? 'the line moved before the panel was opened' : ''
        const jumped = [got.at1, got.at5].some(shot => shot.moved === null || Math.abs(shot.moved) > 1)
        if (!why) { valid += 1; if (jumped) jumps.push(`try ${n - 2}: ${got.at1.moved ?? 'line gone'} / ${got.at5.moved ?? 'line gone'} px`) }
        console.log(`TRY ${JSON.stringify({ version: process.env.PROOF_VERSION ?? '?', panel: PANEL, second: SECOND, step, reached, try: n - 2, invalid: why || undefined, jumped,
          before, at1: got.at1, at5: got.at5, firstMove: got.firstMove, maxMove: got.maxMove, done: got.done === null ? null : Math.round(got.done - got.close), events: got.lastEvents, opened: Math.round(opened - got.close), trace })}`)
        await goToEnd(page)
      }
      console.log(`model: ${JSON.stringify({ errors: model.evidence.errors.slice(0, 5), unmatched: model.evidence.unmatchedStreams })}`)
      expect(jumps, 'the line a person reads stays where it was within 1 px').toEqual([])
      expect(valid, `SETUP: ${VALID_WANTED} valid tries`).toBe(VALID_WANTED)
    } finally {
      try { if (gateway) { await gateway.kill9(); await gateway.stop() } } finally { await model.close() }
    }
  })
}

/** The way a person opens it on a phone: the panels menu of the workspace, or the browser button below the message box. */
async function openLikeAPerson(page: Page, panel: 'library' | 'browser') {
  if (panel === 'browser') {
    await page.getByRole('button', { name: 'Open browser', exact: true }).click({ timeout: 15_000 })
  } else {
    await page.getByRole('button', { name: 'Open panels menu' }).click({ timeout: 15_000 })
    await page.waitForTimeout(400)
    await page.getByRole('menuitem', { name: 'Library', exact: true }).click({ timeout: 15_000 })
  }
  await expect(page.locator(`#side-panel-title-${panel}`), 'SETUP: the panel is open').toBeVisible({ timeout: 20_000 })
}

async function closeLikeAPerson(page: Page) {
  const back = page.locator('[data-testid="panel-back"]:visible')
  await (await back.count() ? back.first() : page.getByTestId('panel-close')).click()
  await expect(page.getByTestId('side-panel'), 'SETUP: the panel is closed').toHaveCount(0)
}

test.describe('a panel was open before', () => {
  test.use({ hasTouch: true, isMobile: true })
  if (CASE !== 'earlier') return
  test(`${PANEL}, noted position in a stretch never drawn`, async ({ page }, testInfo) => {
    test.setTimeout(240_000)
    const model = await startHeldStreamProvider({
      promptIncludes: 'unused', chunkIntervalMs: 40,
      chunkText: '\n\nA made-up paragraph of the running answer.',
      releaseText: `\n\n${LAST_WORD}`,
      scripts: [{ promptIncludes: answerPrompt(1), behavior: 'hold' as const }],
    })
    let gateway: GatewayProcess | undefined
    try {
      gateway = await GatewayProcess.start({ apiBase: model.url, model: E2E_FALLBACK.model, adminUsername: 'panel-reader' })
      // From old to new: very tall answers, then rows of very different heights, then short ones.
      await openChat(page, gateway, () => {}, [
        ...Array.from({ length: 60 }, () => answer(40)),
        ...Array.from({ length: 72 }, (_, i) => [question(i), answer(3), toolCard(i), answer(18)][i % 4]!),
        ...Array.from({ length: 45 }, (_, i) => [question(i), toolCard(100 + i), answer(1)][i % 3]!),
      ])
      await goToEnd(page)

      // The first panel, through the menu: an answer comes in and ends while it covers the chat.
      await startAnswer(page, model, 1, false)
      await openLikeAPerson(page, 'library')
      await page.waitForTimeout(1000)
      model.release(answerPrompt(1))
      await page.waitForTimeout(700)
      await closeLikeAPerson(page)
      await goToEnd(page)
      const noted = await page.evaluate(() => window.__rec.noted)
      expect(noted, 'SETUP: the list moved while a menu or panel lay before it').not.toBeNull()

      // Up through the chat until enough is loaded and the noted position lies in a stretch never drawn.
      const fresh = () => page.evaluate(sel => {
        const list = document.querySelector<HTMLElement>(sel)!
        return { end: list.scrollHeight - window.__rec.drawnFromEnd, sh: list.scrollHeight, st: list.scrollTop, ch: list.clientHeight }
      }, LIST)
      const enough = (at: { end: number; sh: number; ch: number }) => at.sh >= 50_000 && noted! + at.ch + 1500 < at.end
      const box = (await page.locator(LIST).boundingBox())!
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
      for (let i = 0; i < 500 && !enough(await fresh()); i += 1) {
        await page.mouse.wheel(0, -300)
        await page.waitForTimeout(40)
      }
      await page.waitForTimeout(800)
      const top = await fresh()
      console.log(`setup: noted ${noted}, never drawn above ${Math.round(top.end)}, height ${top.sh}, reading at ${Math.round(top.st)}`)
      expect(enough(top), 'SETUP: the noted position lies in a stretch never drawn').toBe(true)
      // Down again by hand, to a place clearly below that stretch.
      for (let i = 0; i < 12; i += 1) {
        await page.mouse.wheel(0, 400)
        await page.waitForTimeout(50)
      }
      if (TURN) {
        await page.setViewportSize({ width: 812, height: 375 })
        await page.waitForTimeout(1000)
        await page.setViewportSize({ width: 375, height: 812 })
      }
      await page.waitForTimeout(1500)
      const line = await pickLine(page)
      const last = await fresh()
      expect(enough(last), 'SETUP: the noted position still lies in a stretch never drawn').toBe(true)
      if (TURN) console.log(`setup: after turning, height ${last.sh}, reading at ${Math.round(last.st)}, never drawn above ${Math.round(last.end)}`)
      expect(last.st, 'SETUP: the person reads below that stretch').toBeGreaterThan(last.end)
      expect(await page.evaluate(() => window.__rec.noted), 'SETUP: the noted position is still the one from the first panel').toBe(noted)

      const before = await page.evaluate(() => window.__rec.shot())
      await page.evaluate(() => window.__rec.follow())
      await openLikeAPerson(page, PANEL)
      const opened = await page.evaluate(() => performance.now())
      await page.waitForTimeout(2500)
      const open = await page.evaluate(() => window.__rec.shot())
      const close = await page.evaluate(() => performance.now())
      await closeLikeAPerson(page)
      await page.waitForTimeout(1000)
      const at1 = await page.evaluate(() => window.__rec.shot())
      await page.waitForTimeout(4000)
      const at5 = await page.evaluate(() => window.__rec.shot())
      const trace = (await page.evaluate(() => { window.__rec.following = false; return window.__rec.trace })).map(([at, st, sh, moved]) => [Math.round(at - close), Math.round(st), sh, moved] as const)
      const movedOpen = Math.max(0, ...trace.filter(([at]) => at <= 0).map(([, st]) => Math.abs(st - Math.round(before.st))))
      const jumped = movedOpen > 1 || [at1, at5].some(shot => shot.moved === null || Math.abs(shot.moved) > 1)
      // Only now: how much taller are the rows at the noted position than the list had assumed?
      const heights = await page.evaluate(async ([sel, target]) => {
        const list = document.querySelector<HTMLElement>(sel)!
        const heightBefore = list.scrollHeight
        list.scrollTop = target
        await new Promise(resolve => setTimeout(resolve, 1000))
        const rows = [...list.querySelectorAll('[data-index]')].map(row => Math.round(row.getBoundingClientRect().height))
        return { rows, grown: list.scrollHeight - heightBefore }
      }, [LIST, noted!] as [string, number])
      console.log(`TRY ${JSON.stringify({ version: process.env.PROOF_VERSION ?? '?', earlier: true, panel: `${PANEL}${TURN ? ', phone turned before' : ''}`, try: testInfo.repeatEachIndex + 1, jumped, noted: Math.round(noted!), neverDrawnAbove: Math.round(last.end), movedOpen, heights,
        line: line.id, before, open, at1, at5, opened: Math.round(opened - close), trace })}`)
      expect(model.evidence.errors, 'SETUP: the stand-in model saw only its own prompts').toEqual([])
      expect(movedOpen, 'the list does not move while the panel is open').toBeLessThanOrEqual(1)
      expect([at1.moved, at5.moved].map(moved => moved === null ? 'line gone' : Math.abs(moved) > 1 ? `${moved} px` : 'kept'), 'the line a person reads stays where it was within 1 px').toEqual(['kept', 'kept'])
      // Only for the second step: without it the rows' real heights are known already, which is no obstacle to the first.
      if (TURN) expect(Math.abs(at5.sh - before.sh) + Math.abs(heights.grown), 'SETUP: the rows at the noted position were not measured before').toBeGreaterThan(1000)
    } finally {
      try { if (gateway) { await gateway.kill9(); await gateway.stop() } } finally { await model.close() }
    }
  })
})
