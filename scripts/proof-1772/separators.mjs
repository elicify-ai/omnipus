// A measurement, not a test: the height of a code block with a lone carriage return
// and a form feed, before and after it is coloured. node separators.mjs NAME=FOLDER...
import { createReadStream } from 'node:fs'
import { createServer } from 'node:http'
import { extname, join } from 'node:path'
import { chromium } from '@playwright/test'

const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css' }
const codes = {
  'plain, two lines': 'first line\nsecond line',
  'lone carriage return': 'before the mark\rafter the mark\nlast line',
  'form feed': 'before the mark\fafter the mark\nlast line',
  'both': 'before one\rafter one\nbefore two\fafter two',
}
const browser = await chromium.launch({ headless: true })
let bad = 0
for (const pair of process.argv.slice(2)) {
  const [name, folder] = pair.split('=')
  const server = createServer((request, response) => {
    const path = decodeURIComponent(request.url.split('?')[0]), file = join(folder, path === '/' ? 'index.html' : path)
    const stream = createReadStream(file)
    stream.on('open', () => { response.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' }); stream.pipe(response) })
    stream.on('error', () => response.writeHead(404).end())
  })
  await new Promise(done => server.listen(0, '127.0.0.1', done))
  for (const [label, code] of Object.entries(codes)) {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
    await page.goto(`http://127.0.0.1:${server.address().port}/#${encodeURIComponent(JSON.stringify({ rows: ['u68'], h: 800, w: 1440 }))}`)
    await page.waitForFunction(() => window.__ready && document.querySelector('[data-testid="virtualized-message-list"] [data-index]'))
    await page.waitForTimeout(1000)
    const heights = await page.evaluate(async code => {
      const seen = { before: [], after: [] }
      let open = true
      const tick = () => {
        const box = document.querySelector('[data-testid="shiki-container"]')
        if (box) seen[box.querySelector('pre') ? 'after' : 'before'].push(Number(box.getBoundingClientRect().height.toFixed(2)))
        if (open) requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
      const store = window.__store.getState(), base = { session_id: 'reduced-scroll-settle', turn_id: 'live-turn', message_id: 'live-answer' }
      store.handleFrame({ type: 'token', ...base, agent_id: 'mia', seq: 1, content: '```go\n' + code + '\n```\n' })
      await new Promise(done => setTimeout(done, 200))
      store.handleFrame({ type: 'done', ...base, seq: 2, stats: { tokens: 1, cost: 0 } })
      await new Promise(done => setTimeout(done, 4000))
      open = false
      const text = document.querySelector('[data-testid="shiki-container"] pre')?.textContent ?? null
      return { before: [...new Set(seen.before)], after: [...new Set(seen.after)], coloured: JSON.stringify(text) }
    }, code)
    if (!heights.before.length || !heights.after.length) bad = 1
    console.log(`SEPARATOR ${name} ${label}: ${JSON.stringify(heights)}${heights.before.length && heights.after.length ? '' : ' INCOMPLETE'}`)
    await page.close()
  }
  server.close()
}
await browser.close()
process.exit(bad)
