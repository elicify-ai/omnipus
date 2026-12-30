import assert from 'node:assert/strict'
import { chromium } from 'playwright'
import { createServer } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { resolve } from 'node:path'
import { mkdir } from 'node:fs/promises'
const phase = process.argv[2]
const before = phase === 'before'
const output = resolve('.page-3', `evidence-${phase}`)
await mkdir(output)
const server = await createServer({ configFile: false, plugins: [react(), tailwindcss()], resolve: { alias: { '@': resolve('src') } }, define: { __APP_VERSION__: '"approval-visual"' }, server: { host: '127.0.0.1', port: 4193, strictPort: true }, cacheDir: resolve('.page-3', `vite-${phase}`) })
const url = 'http://127.0.0.1:4193/.page-3/'
const taskNotice = 'If you approve, this task may use this website login now and in later runs of this task.'
const oneNotice = 'This approval applies to this one request.'
const limit = 'At most 20 website logins can be approved for one task. Nothing was saved.'
const rows = before ? [[375, 812]] : [[375, 812], [768, 1024], [1280, 720]]
let browser, mismatches = 0
const errors = []
await server.listen()
try {
  browser = await chromium.launch({ args: ['--no-sandbox'] })
  for (const [width, height] of rows) {
    const context = await browser.newContext({ viewport: { width, height }, hasTouch: width < 1000 })
    // The local fixture has no gateway or account; this cookie is not a real token.
    await context.addCookies([{ name: 'csrf', value: 'visual-fixture-only', url }])
    for (const surface of ['panel', 'modal']) {
      for (const scene of ['login', 'ordinary']) {
        const page = await context.newPage()
        const posts = []
        page.on('pageerror', err => errors.push(err.message))
        await page.route('**/api/v1/tool-approvals/a1', route => {
          posts.push({ method: route.request().method(), body: route.request().postDataJSON() })
          return route.fulfill({ status: 400, json: { error: posts.length === 2 ? limit : 'This choice is no longer offered. Choose Approve Once or a time limit.' } })
        })
        await page.goto(`${url}?surface=${surface}&scene=${scene}`)
        const card = page.getByRole(surface === 'panel' ? 'region' : 'dialog', { name: 'Tool Approval Required', exact: true })
        const notice = await card.getByTestId('tool-approval-reach').innerText({ timeout: 20_000 })
        assert.equal(notice, scene === 'login' ? taskNotice : oneNotice)
        const expected = scene === 'login' && !before ? 'Approve' : 'Approve Once'
        const primary = card.getByRole('button', { name: expected, exact: true })
        await primary.waitFor()
        const decisionNames = (await card.getByRole('button', { name: /^(Approve|Approve Once|Deny|Cancel)$/ }).allTextContents()).map(text => text.trim())
        assert.deepEqual(decisionNames, [expected, 'Deny', 'Cancel'])
        const focused = await page.evaluate(() => document.activeElement?.textContent?.trim().slice(0, 60))
        if (surface === 'modal') assert.equal(focused, 'Deny')
        if (surface === 'panel') assert.equal(await primary.evaluate(el => document.activeElement === el), false)
        const size = await primary.boundingBox()
        const touch = await page.evaluate(() => navigator.maxTouchPoints)
        if (width < 1000) assert.ok(touch > 0 && size.height >= 44)
        await page.screenshot({ path: `${output}/${surface}-${scene}-${width}.png` })
        if (before && scene === 'login') { mismatches += 1; console.error('BASELINE_MISMATCH', surface, 'task-wide notice and Approve Once') }
        await primary.click()
        const refusal = card.getByTestId('tool-approval-refused')
        const reason = await refusal.innerText({ timeout: 8_000 })
        assert.ok(reason.includes('The request is still waiting for your answer.'))
        if (!before && scene === 'login') {
          assert.ok(reason.includes('Choose Approve or Deny.') && !reason.includes('Approve Once') && !reason.includes('time limit'))
          await page.screenshot({ path: `${output}/${surface}-login-refused-${width}.png` })
          await primary.click()
          await refusal.filter({ hasText: limit }).waitFor({ timeout: 8_000 })
          await page.screenshot({ path: `${output}/${surface}-login-limit-${width}.png` })
        } else assert.ok(reason.includes('Choose Approve Once or a time limit.'))
        for (const post of posts) assert.deepEqual(post, { method: 'POST', body: { action: 'allow_once' } })
        assert.equal(posts.length, !before && scene === 'login' ? 2 : 1)
        console.log('CARD', JSON.stringify({ width, touch, surface, scene, notice, decisionNames, focus: surface === 'modal' ? focused : 'not primary', primaryHeight: size.height, posts, reason, finalRefusal: await refusal.innerText() }))
        await page.close()
      }
    }
    await context.close()
  }
  assert.deepEqual(errors, [])
  if (before) { assert.equal(mismatches, 2); process.exitCode = 1 }
  else console.log('BROWSER_PROBE_PASS')
} finally { await browser?.close(); await server.close() }
