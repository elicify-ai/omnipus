// Real-Chromium check (#2334): a real mouse click or Enter/Space press on the
// Retry button under "The live view isn't connected." must each start exactly
// one new connection attempt, send no input to the page, ask for no control,
// and leave focus out of the picture text field. On the broken build the
// picture frame around Retry captures the pointer, so the click is delivered
// to the frame and the button never receives it.
import { test, expect, type Page } from '@playwright/test'
import http from 'node:http'
import path from 'node:path'
import os from 'node:os'
import fs from 'node:fs'
import { fileURLToPath } from 'node:url'

const P3 = "The live view isn't connected."
const TEXT_FIELD_LABEL = 'Remote browser text input'

interface Snapshot {
  wsConstructed: number
  wsConnected: number
  inputs: unknown[]
  socketInputs: unknown[]
  controls: string[]
  activeTag: string | null
  activeLabel: string | null
  activeTestId: string | null
}

let server: http.Server | undefined
let harnessUrl = ''
const pageProblems: string[] = []

test.beforeEach(async ({ page }) => {
  pageProblems.length = 0
  page.on('pageerror', (error) => { pageProblems.push(`pageerror: ${error.message}`) })
  page.on('console', (message) => {
    if (message.type() === 'error') pageProblems.push(`console.error: ${message.text()}`)
  })
})

// An uncaught error or a console error at any point of a test fails it.
test.afterEach(() => {
  expect(pageProblems, 'no page error and no console error').toEqual([])
})

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const here = path.dirname(fileURLToPath(import.meta.url))
  const outDir = path.join(os.tmpdir(), `retry-press-out-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`)
  process.env.RETRY_PRESS_OUT = outDir
  const { build } = await import('vite')
  await build({
    configFile: path.join(here, 'retry-press-harness', 'vite.config.ts'),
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
    if (urlPath === '/favicon.ico') { res.writeHead(204); res.end(); return }
    fs.readFile(filePath, (err, data) => {
      if (err) { res.writeHead(404); res.end(); return }
      res.writeHead(200, { 'Content-Type': types[path.extname(filePath).toLowerCase()] || 'application/octet-stream' })
      res.end(data)
    })
  })
  server = listener
  await new Promise<void>((resolve) => listener.listen(0, '127.0.0.1', resolve))
  const address = listener.address()
  if (!address || typeof address === 'string') throw new Error('harness server did not listen on a TCP port')
  harnessUrl = `http://127.0.0.1:${address.port}/`
})

test.afterAll(async () => {
  await new Promise<void>((resolve) => server ? server.close(() => resolve()) : resolve())
})

async function snapshot(page: Page): Promise<Snapshot> {
  return page.evaluate(() => {
    const api = (window as unknown as { __retryPress: { snapshot: () => Snapshot } }).__retryPress
    return api.snapshot()
  })
}

async function breakPicture(page: Page) {
  await page.evaluate(() => {
    const api = (window as unknown as { __retryPress: { breakPicture: () => void } }).__retryPress
    api.breakPicture()
  })
}

async function showRetryNow(page: Page) {
  await page.evaluate(() => {
    const api = (window as unknown as { __retryPress: { showRetryNow: () => void } }).__retryPress
    api.showRetryNow()
  })
}

async function waitReady(page: Page) {
  try {
    await page.waitForFunction(() => {
      const video = document.querySelector('[data-testid="browser-live-video"]') as HTMLVideoElement | null
      const panel = document.querySelector('[data-input-mode]')
      const overlay = document.querySelector('[data-testid="browser-live-waiting-overlay"]')
      return !!video && video.videoWidth > 0 && panel?.getAttribute('data-input-state') === 'ready' && !overlay
    }, undefined, { timeout: 20_000 })
  } catch (error) {
    const diagnostics = await page.evaluate(() => {
      const video = document.querySelector('[data-testid="browser-live-video"]') as HTMLVideoElement | null
      const panel = document.querySelector('[data-input-mode]')
      const overlay = document.querySelector('[data-testid="browser-live-waiting-overlay"]')
      const api = (window as unknown as { __retryPress?: { snapshot: () => unknown } }).__retryPress
      return {
        url: location.href,
        bodyText: document.body.innerText.slice(0, 600),
        video: video ? {
          videoWidth: video.videoWidth,
          videoHeight: video.videoHeight,
          readyState: video.readyState,
          paused: video.paused,
          hasStream: video.srcObject !== null,
        } : null,
        inputMode: panel?.getAttribute('data-input-mode') ?? null,
        inputState: panel?.getAttribute('data-input-state') ?? null,
        overlayText: overlay?.textContent ?? null,
        snapshot: api?.snapshot?.() ?? null,
      }
    })
    throw new Error(
      `${String(error)} | diagnostics=${JSON.stringify(diagnostics)} | problems=${pageProblems.join(' || ')}`,
      { cause: error },
    )
  }
}

test('a real mouse click and Enter/Space on Retry each start exactly one new connection without input, control or text-field focus', async ({ page }) => {
  await page.goto(harnessUrl)
  await waitReady(page)
  await breakPicture(page)

  const retry = page.getByTestId('browser-live-retry-overlay')
  await expect(page.getByText(P3, { exact: true }), 'the lost-picture message appears after 15 seconds')
    .toBeVisible({ timeout: 25_000 })
  await expect(retry, 'the Retry button is shown').toBeVisible()
  await expect(page.getByRole('button', { name: 'Retry' }), 'exactly one Retry').toHaveCount(1)

  const checkActivation = async (
    label: string,
    run: () => Promise<void>,
    arrange?: () => Promise<void>,
  ): Promise<boolean> => {
    await arrange?.()
    const before = await snapshot(page)
    const problemsBefore = pageProblems.length
    await run()
    // Long enough for a second, unwanted attempt or late input to show up.
    await page.waitForTimeout(500)
    const after = await snapshot(page)
    const newAttempts = after.wsConstructed - before.wsConstructed
    expect.soft(newAttempts, `${label}: starts exactly one new connection attempt`).toBe(1)
    expect.soft(after.wsConnected - before.wsConnected, `${label}: the new connection is started`).toBe(1)
    expect.soft(after.inputs.length - before.inputs.length, `${label}: sends no input to the web page`).toBe(0)
    expect.soft(after.socketInputs.length - before.socketInputs.length, `${label}: sends no input on the socket`).toBe(0)
    expect.soft(
      after.controls.slice(before.controls.length).filter((action) => action === 'take'),
      `${label}: does not take control`,
    ).toEqual([])
    expect.soft(after.activeLabel, `${label}: focus stays out of the picture text field`).not.toBe(TEXT_FIELD_LABEL)
    if (newAttempts === 1) {
      // Count again once the new connection is up: a second attempt or late
      // input that starts after the first look must not slip through.
      await waitReady(page)
      const settled = await snapshot(page)
      expect.soft(settled.wsConstructed - before.wsConstructed, `${label}: still one new attempt once it is up`).toBe(1)
      expect.soft(settled.inputs.length - before.inputs.length, `${label}: still no input to the web page`).toBe(0)
      expect.soft(settled.socketInputs.length - before.socketInputs.length, `${label}: still no input on the socket`).toBe(0)
    }
    expect.soft(pageProblems.slice(problemsBefore), `${label}: no page error`).toEqual([])
    return newAttempts === 1
  }

  const mouseStarted = await checkActivation('mouse press on Retry', async () => {
    await page.mouse.down()
    await page.mouse.up()
  }, async () => {
    // Bring the pointer onto the button before counting: moving there is not
    // part of the press.
    const box = await retry.boundingBox()
    if (!box) throw new Error('Retry button has no bounding box')
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    await page.waitForTimeout(500)
  })
  if (mouseStarted) {
    await waitReady(page)
    await showRetryNow(page)
  }
  await expect(retry, 'Retry is shown again for the keyboard press').toBeVisible()
  await retry.focus()
  const enterStarted = await checkActivation('Enter on the focused Retry button', async () => {
    await page.keyboard.press('Enter')
  })
  if (enterStarted) {
    await waitReady(page)
    await showRetryNow(page)
  }
  await expect(retry, 'Retry is shown again for the Space press').toBeVisible()
  await retry.focus()
  const spaceStarted = await checkActivation('Space on the focused Retry button', async () => {
    await page.keyboard.press('Space')
  })
  if (spaceStarted) await waitReady(page)
})

// Presses the key, one real press at a time, until the focus is where `arrived`
// says, or gives up after more presses than the panel has controls.
async function tabUntil(page: Page, arrived: (now: Snapshot) => boolean, key = 'Tab'): Promise<boolean> {
  for (let press = 0; press < 40; press++) {
    await page.keyboard.press(key)
    if (arrived(await snapshot(page))) return true
  }
  return false
}

const onRetry = (now: Snapshot) => now.activeTestId === 'browser-live-retry-overlay'

test('Tab from before the live view reaches Retry, Tab and Shift+Tab leave it, Enter activates it once, and no Tab reaches the web page', async ({ page }) => {
  await page.goto(harnessUrl)
  await waitReady(page)
  await breakPicture(page)
  const retry = page.getByTestId('browser-live-retry-overlay')
  await expect(retry, 'the Retry button is shown').toBeVisible({ timeout: 25_000 })

  await page.keyboard.press('Tab')
  expect((await snapshot(page)).activeTestId, 'the walk starts on the control before the live view')
    .toBe('before-live-view')
  const before = await snapshot(page)
  const expectNothingSent = async (label: string) => {
    await page.waitForTimeout(300)
    const now = await snapshot(page)
    expect.soft(now.inputs.slice(before.inputs.length), `${label}: nothing reaches the web page, so no key is held there`).toEqual([])
    expect.soft(now.socketInputs.slice(before.socketInputs.length), `${label}: nothing is sent on the socket`).toEqual([])
  }

  const reached = await tabUntil(page, onRetry)
  await expectNothingSent('walking to Retry')
  expect(reached, 'Tab reaches the Retry button').toBe(true)

  await page.keyboard.press('Shift+Tab')
  expect((await snapshot(page)).activeTestId, 'Shift+Tab leaves Retry').not.toBe('browser-live-retry-overlay')
  await expectNothingSent('Shift+Tab from Retry')
  expect(await tabUntil(page, onRetry), 'Tab comes back to Retry').toBe(true)

  await page.keyboard.press('Tab')
  expect((await snapshot(page)).activeTestId, 'Tab leaves Retry').not.toBe('browser-live-retry-overlay')
  await expectNothingSent('Tab from Retry')
  expect(await tabUntil(page, onRetry), 'Tab goes round to Retry again').toBe(true)

  const atRetry = await snapshot(page)
  await page.keyboard.press('Enter')
  await page.waitForTimeout(500)
  const after = await snapshot(page)
  expect(after.wsConstructed - atRetry.wsConstructed, 'Enter starts exactly one new connection attempt').toBe(1)
  expect(after.wsConnected - atRetry.wsConnected, 'the new connection is started').toBe(1)
  await expectNothingSent('Enter on Retry')
  // Count again once the new connection is up: a second attempt or late input
  // that starts after the first look must not slip through.
  await waitReady(page)
  const settled = await snapshot(page)
  expect(settled.wsConstructed - atRetry.wsConstructed, 'still one new attempt once it is up').toBe(1)
  await expectNothingSent('once the new connection is up')
})

test('while no Retry is shown, Tab in the picture still goes to the web page as key down and key up', async ({ page }) => {
  await page.goto(harnessUrl)
  await waitReady(page)
  await expect(page.getByRole('button', { name: 'Retry' }), 'no Retry').toHaveCount(0)
  expect(await tabUntil(page, (now) => now.activeLabel === TEXT_FIELD_LABEL), 'the keyboard reaches the picture').toBe(true)
  const before = await snapshot(page)
  await page.keyboard.press('Tab')
  await page.waitForTimeout(300)
  const sent = (await snapshot(page)).inputs.slice(before.inputs.length) as Array<{ kind?: string; key?: string }>
  expect(sent.filter((input) => input.key === 'Tab').map((input) => input.kind)).toEqual(['key_down', 'key_up'])
})
