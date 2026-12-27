// A measurement, not a test: one code block grows line by line through the live
// path of the chat (answer frames into the real store, the real message list and
// highlighter). Made-up code only.
// SLOW=4 makes the processor of the page four times slower.
// node stream-measure.mjs LINES ORDER NAME=FOLDER...   e.g. 500 ABBA A=/tmp/a B=/tmp/b
import { createReadStream } from 'node:fs'
import { createServer } from 'node:http'
import { extname, join } from 'node:path'
import { chromium } from '@playwright/test'

const [lineCount, order, ...pairs] = [Number(process.argv[2]), process.argv[3], ...process.argv.slice(4)]
const folders = Object.fromEntries(pairs.map(pair => pair.split('=')))
const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff': 'font/woff', '.woff2': 'font/woff2' }
const serve = folder => new Promise(done => {
  const server = createServer((request, response) => {
    const path = decodeURIComponent(request.url.split('?')[0])
    const file = join(folder, path === '/' ? 'index.html' : path)
    const stream = createReadStream(file)
    stream.on('open', () => { response.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' }); stream.pipe(response) })
    stream.on('error', () => response.writeHead(404).end())
  }).listen(0, '127.0.0.1', () => done({ server, url: `http://127.0.0.1:${server.address().port}/` }))
})

const shapes = [
  i => `func step${i}(input int) int {`, i => `\tvalue := input * ${i}`, i => `\tif value > ${i + 40} {`,
  () => '\t\treturn value - 1', () => '\t}', i => `\t// keep the sum of part ${i}`, i => `\ttotal := value + ${i}`, () => '\treturn total', () => '}', () => '',
]
const lines = Array.from({ length: lineCount }, (_, i) => shapes[i % shapes.length](i))
lines[lineCount - 1] = `// last line ${lineCount}`
const code = lines.join('\n')
const answer = 'Here is the code.\n\n```go\n' + code + '\n```\n'
const pieces = answer.match(/[\s\S]{1,30}/g)

async function run(browser, url) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  try {
    const page = await context.newPage()
    const errors = []
    page.on('pageerror', error => errors.push(String(error).slice(0, 200)))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text().slice(0, 200)) })
    await page.goto(`${url}#${encodeURIComponent(JSON.stringify({ rows: ['u68'], h: 800, w: 1440 }))}`)
    await page.waitForFunction(() => window.__ready && document.querySelector('[data-testid="virtualized-message-list"] [data-index]'))
    await page.waitForTimeout(1500)
    const slow = Number(process.env.SLOW ?? 1)
    if (slow > 1) await (await context.newCDPSession(page)).send('Emulation.setCPUThrottlingRate', { rate: slow })
    const result = await page.evaluate(async ({ pieces, code }) => {
      const list = document.querySelector('[data-testid="virtualized-message-list"]')
      const wait = ms => new Promise(done => setTimeout(done, ms))
      const last = code.slice(code.lastIndexOf('\n') + 1)
      const tasks = [], frames = []
      new PerformanceObserver(found => { for (const e of found.getEntries()) tasks.push([e.startTime, e.duration]) }).observe({ type: 'longtask' })
      let previous = performance.now(), firstColour = null, shownAt = null, colouredAt = null
      const body = () => { const all = list.querySelectorAll('[data-testid="shiki-container"]'); return all[all.length - 1] }
      const tick = () => {
        const now = performance.now()
        frames.push([now, now - previous]); previous = now
        const box = body(), pre = box?.querySelector('pre')
        if (pre && firstColour === null) firstColour = now
        if (box && shownAt === null) {
          const before = getComputedStyle(box, '::before').content
          if ((pre?.textContent ?? '').includes(last) || before.includes(last)) shownAt = now
        }
        if (pre && colouredAt === null && pre.textContent.includes(last)) colouredAt = now
        requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
      // the instrument itself: one block of 200 ms on purpose must be seen, as a long task and as a frame gap
      await wait(300)
      const busy = performance.now()
      while (performance.now() - busy < 200);
      await wait(500)
      const seen = { task: Math.round(Math.max(0, ...tasks.map(task => task[1]))), gap: Math.round(Math.max(...frames.map(frame => frame[1]))) }
      const store = window.__store.getState()
      const base = { session_id: 'reduced-scroll-settle', turn_id: 'live-turn', message_id: 'live-answer' }
      const start = performance.now()
      // one frame per task, due every 40 ms; late ones follow at once, like a queue of network messages
      for (let i = 0; i < pieces.length; i++) {
        await wait(Math.max(0, start + i * 40 - performance.now()))
        store.handleFrame({ type: 'token', ...base, agent_id: 'mia', seq: i + 1, content: pieces[i] })
      }
      const sent = performance.now()
      store.handleFrame({ type: 'done', ...base, seq: pieces.length + 1, stats: { tokens: 1, cost: 0 } })
      while (colouredAt === null && performance.now() - sent < 240000) await wait(50)
      const end = performance.now()
      await wait(3000)
      const box = body(), pre = box?.querySelector('pre'), block = box?.parentElement
      const text = (pre?.textContent ?? '').replace(/\n$/, '')
      const height = element => element ? Number(element.getBoundingClientRect().height.toFixed(2)) : null
      const plain = box ? getComputedStyle(box, '::before') : null
      const gaps = frames.filter(([at]) => at > start && at <= end).map(([, gap]) => gap).sort((a, b) => a - b)
      const during = tasks.filter(([at, length]) => at + length > start && at <= end)
      const round = value => value === null ? null : Math.round(value)
      const biggest = frames.filter(([at]) => at > start && at <= end).sort((a, b) => b[1] - a[1]).slice(0, 3).map(([at, gap]) => `${Math.round(gap)} ms at ${Math.round(at - start)} ms`)
      return {
        seen, biggest,
        longestTask: round(Math.max(0, ...during.map(task => task[1]))), tasksOver50: during.length, sumTasks: round(during.reduce((sum, task) => sum + task[1], 0)),
        longestGap: round(gaps.at(-1)), gap95: Number(gaps[Math.ceil(gaps.length * 0.95) - 1].toFixed(1)), frames: gaps.length,
        lastPieceSent: round(sent - start), lastLineShown: round(shownAt === null ? null : shownAt - start), total: round(colouredAt === null ? null : colouredAt - start),
        firstColour: round(firstColour === null ? null : firstColour - start),
        rest: { blockHeight: height(block), boxHeight: height(box), preHeight: height(pre), lines: pre ? text.split('\n').length : 0, lineElements: pre?.querySelectorAll('.line').length ?? 0,
          exact: text === code, lastLine: text.endsWith(last), pre: !!pre, codeBlocks: list.querySelectorAll('[data-testid="shiki-container"]').length,
          plainPainted: !!plain && plain.content !== 'none' && plain.content !== 'normal' && plain.display !== 'none', fontSize: pre && getComputedStyle(pre).fontSize, lineHeight: pre && getComputedStyle(pre).lineHeight },
      }
    }, { pieces, code })
    return { ...result, errors }
  } finally {
    await context.close()
  }
}

console.log(`${lineCount} lines, ${code.length} characters, ${pieces.length} pieces, order ${order}`)
const browser = await chromium.launch({ headless: true })
console.log(`browser ${browser.version()}`)
let bad = 0
try {
  for (const [i, name] of [...order].entries()) {
    const { server, url } = await serve(folders[name])
    const result = await run(browser, url)
    server.close()
    if (result.total === null || result.errors.length) bad = 1
    console.log(`MEASURE ${i + 1} ${name} ${JSON.stringify(result)}`)
  }
} finally {
  await browser.close()
}
process.exit(bad)
