import assert from 'node:assert/strict'
import { chromium } from 'playwright'
import { createServer } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { resolve } from 'node:path'
import { mkdir } from 'node:fs/promises'

const phase = process.argv[2]
const before = phase === 'before'
const base = resolve('.page-2', `evidence-${phase}`)
await mkdir(base, { recursive: false })
const server = await createServer({
  configFile: false, plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': resolve('src') } },
  define: { __APP_VERSION__: '"visual-probe"' },
  server: { host: '127.0.0.1', port: 4192, strictPort: true },
  cacheDir: resolve('.page-2', `vite-${phase}`),
})
const url = 'http://127.0.0.1:4192/.page-2/'
const one = 'This approval applies to this one request.'
const task = 'If you approve, this task may use this website login now and in later runs of this task.'
const unknown = 'God Mode status could not be loaded. It’s unclear whether these rules apply right now.'
const expectedFailures = []
const errors = []
let browser
const opened = await server.listen()
try {
  browser = await chromium.launch({ args: ['--no-sandbox'] })
  const viewportMatrix = before ? [[375, 812]] : [[375, 812], [768, 1024], [1280, 720]]
  for (const [width, height] of viewportMatrix) {
    const context = await browser.newContext({ viewport: { width, height }, hasTouch: width < 1000 })
    const page = await context.newPage()
    page.on('pageerror', err => errors.push(err.message))
    await page.goto(`${url}?scene=form`)
    const notice = page.getByTestId('tool-approval-reach')
    const seen = await notice.innerText({ timeout: 30_000 })
    if (before && seen === one) expectedFailures.push('nested form shows one-request notice')
    else assert.equal(seen, task)
    const approvalButtons = page.getByRole('button', { name: /^(Approve Once|Deny|Cancel)$/i })
    assert.equal(await approvalButtons.count(), 3)
    const decisions = await approvalButtons.evaluateAll(buttons => buttons.map(button => [button.textContent?.trim(), Math.round(button.getBoundingClientRect().height)]))
    await page.screenshot({ path: `${base}/login-${width}.png` })
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
    console.log('LOGIN', JSON.stringify({ width, touch: await page.evaluate(() => navigator.maxTouchPoints), notice: seen, decisions }))
    if (!before && width === 375) {
      for (const [scene, text] of [['single', task], ...['plain', 'invalid', 'other', 'notArray', 'wrongValue', 'noLocator', 'mixedValues', 'index'].map(name => [name, one])]) {
        await page.goto(`${url}?scene=${scene}`)
        assert.equal(await notice.innerText(), text, scene)
        console.log('LOGIN_CONTROL', scene, text)
      }
      await page.goto(`${url}?scene=timed`)
      await approvalButtons.first().waitFor()
      assert.equal(await notice.count(), 0)
      console.log('LOGIN_CONTROL timed no reach notice')
    }

    let reads = 0
    const apiCalls = []
    await page.route('**/api/v1/**', async route => {
      const path = new URL(route.request().url()).pathname.slice('/api/v1'.length)
      apiCalls.push(`${route.request().method()} ${path}`)
      if (path === '/gateway/god-mode') {
        reads += 1
        return reads === 1
          ? route.fulfill({ status: 503, json: { error: 'God Mode status is temporarily unavailable' } })
          : route.fulfill({ json: { enabled: true, persisted: true, available: true, supported: true } })
      }
      const policy = { send_email: 'ask' }
      const fixtures = {
        '/tools': [{ name: 'send_email', description: 'Send an email.', scope: 'general', category: 'communication', source: 'builtin', visibility: 'full', visibility_locked: false, permission_fixed: false }],
        '/agents/agent-mia/tools': { revision: '0'.repeat(64), override_names: [], config: { builtin: { policies: policy } }, tools: [], skill_entries: [] },
        '/security/permissions': { policies: policy, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask' },
      }
      if (!Object.hasOwn(fixtures, path) || route.request().method() !== 'GET') throw new Error(`Unexpected request: ${apiCalls.at(-1)}`)
      return route.fulfill({ json: fixtures[path] })
    })
    await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/gateway/god-mode') && response.status() === 503),
      page.goto(`${url}?scene=permissions`),
    ])
    await page.getByRole('button', { name: /communication/i }).click({ timeout: 30_000 })
    const row = page.getByTestId('tool-row-send_email')
    const current = row.locator('button[aria-pressed=true]')
    assert.match(await current.innerText({ timeout: 15_000 }), /^Ask$/i)
    const warning = page.getByTestId('agent-god-mode-read-error')
    const observed = await warning.count() ? await warning.innerText() : ''
    const retry = warning.getByRole('button', { name: 'Retry' })
    if (before && !observed) expectedFailures.push('failed status read is silent while stored Ask is shown')
    else {
      assert.match(observed, new RegExp(unknown.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')))
      assert.ok(observed.includes('God Mode status is temporarily unavailable'))
      assert.equal(await retry.isEnabled(), true)
      assert.equal(await warning.evaluate(el => {
        const box = el.getBoundingClientRect()
        return box.left >= 0 && box.right <= innerWidth && el.scrollWidth <= el.clientWidth
      }), true)
    }
    await page.screenshot({ path: `${base}/permissions-${width}.png` })
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
    console.log('PERMISSIONS', JSON.stringify({ width, touch: await page.evaluate(() => navigator.maxTouchPoints), current: await current.innerText(), observed, retryHeight: before ? null : (await retry.boundingBox())?.height }))
    if (!before) {
      await retry.click()
      await page.getByTestId('agent-god-mode-note').waitFor()
      assert.equal(await warning.count(), 0)
      assert.match(await current.innerText(), /^Allow$/i)
      assert.equal(reads, 2)
      assert.equal(apiCalls.filter(request => request === 'GET /gateway/god-mode').length, 2)
      assert.equal(apiCalls.every(request => request.startsWith('GET ')), true)
      await page.screenshot({ path: `${base}/permissions-recovered-${width}.png` })
      console.log('RETRY', JSON.stringify({ width, reads, current: await current.innerText(), warning: await warning.count() }))
    }
    await context.close()
  }
  assert.deepEqual(errors, [], 'Browser exceptions')
  if (before) {
    assert.equal(expectedFailures.length, 2)
    for (const failure of expectedFailures) console.error('BASELINE_MISMATCH', failure)
    process.exitCode = 1
  } else console.log('BROWSER_PROBE_PASS')
} finally {
  await browser?.close()
  await opened.close()
}
