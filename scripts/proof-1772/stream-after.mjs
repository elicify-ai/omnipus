// A measurement, not a test: how much work the page still does during and after a
// long streaming code answer. Same page, answer frames and made-up code as
// stream-measure.mjs, but nothing reads the page while it is measured.
// SLOW=4 makes the processor of the page four times slower. TRACE=1 records where the time goes.
// V is page A, but this script takes the variable --code-to-come off the box as soon as the coloured code is there.
// node stream-after.mjs ORDER NAME=FOLDER...
import { createReadStream } from 'node:fs'
import { createServer } from 'node:http'
import { extname, join } from 'node:path'
import { chromium } from '@playwright/test'

const [order, ...pairs] = process.argv.slice(2)
const folders = Object.fromEntries(pairs.map(pair => pair.split('=')))
const slow = Number(process.env.SLOW ?? 1), trace = process.env.TRACE === '1'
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

const lineCount = 500
const shapes = [
  i => `func step${i}(input int) int {`, i => `\tvalue := input * ${i}`, i => `\tif value > ${i + 40} {`,
  () => '\t\treturn value - 1', () => '\t}', i => `\t// keep the sum of part ${i}`, i => `\ttotal := value + ${i}`, () => '\treturn total', () => '}', () => '',
]
const lines = Array.from({ length: lineCount }, (_, i) => shapes[i % shapes.length](i))
lines[lineCount - 1] = `// last line ${lineCount}`
const code = lines.join('\n')
const pieces = ('Here is the code.\n\n```go\n' + code + '\n```\n').match(/[\s\S]{1,30}/g)
const sleep = ms => new Promise(done => setTimeout(done, ms))
const names = ['TaskDuration', 'ScriptDuration', 'RecalcStyleDuration', 'LayoutDuration', 'RecalcStyleCount', 'LayoutCount']

async function run(browser, url, name) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
  try {
    const page = await context.newPage()
    const errors = []
    page.on('pageerror', error => errors.push(String(error).slice(0, 200)))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text().slice(0, 200)) })
    await page.goto(`${url}#${encodeURIComponent(JSON.stringify({ rows: ['u68'], h: 800, w: 1440 }))}`)
    await page.waitForFunction(() => window.__ready && document.querySelector('[data-testid="virtualized-message-list"] [data-index]'))
    await sleep(1500)
    const session = await context.newCDPSession(page)
    await session.send('Performance.enable')
    if (slow > 1) await session.send('Emulation.setCPUThrottlingRate', { rate: slow })
    const read = async () => Object.fromEntries((await session.send('Performance.getMetrics')).metrics.filter(metric => names.includes(metric.name)).map(metric => [metric.name, metric.value]))
    const between = (a, b) => {
      const ms = name => Math.round((b[name] - a[name]) * 1000)
      const all = { task: ms('TaskDuration'), script: ms('ScriptDuration'), style: ms('RecalcStyleDuration'), layout: ms('LayoutDuration') }
      return { ...all, other: all.task - all.script - all.style - all.layout, styleCount: b.RecalcStyleCount - a.RecalcStyleCount, layoutCount: b.LayoutCount - a.LayoutCount }
    }
    if (name === 'V') await page.evaluate(() => {
      window.__removed = 0
      const clean = () => {
        for (const box of document.querySelectorAll('[data-testid="shiki-container"]')) {
          if (box.style.getPropertyValue('--code-to-come') && box.querySelector('pre')) { box.style.removeProperty('--code-to-come'); window.__removed++ }
        }
      }
      new MutationObserver(clean).observe(document.querySelector('[data-testid="virtualized-message-list"]'), { subtree: true, childList: true, attributes: true, attributeFilter: ['style'] })
    })
    // the instrument itself: 200 ms of work on purpose must be seen
    const before = await read()
    const seen = await page.evaluate(async () => {
      window.__tasks = []
      new PerformanceObserver(found => { for (const e of found.getEntries()) window.__tasks.push([e.startTime, e.duration]) }).observe({ type: 'longtask' })
      await new Promise(done => setTimeout(done, 300))
      const busy = performance.now()
      while (performance.now() - busy < 200);
      await new Promise(done => setTimeout(done, 500))
      return Math.round(Math.max(0, ...window.__tasks.map(task => task[1])))
    })
    const self = { longTask: seen, script: between(before, await read()).script }
    if (trace) await browser.startTracing(page, { categories: ['devtools.timeline', 'disabled-by-default-devtools.timeline', 'blink.user_timing', 'disabled-by-default-v8.cpu_profiler', 'disabled-by-default-blink.debug', 'v8.execute', 'toplevel', '__metadata'] })
    const m0 = await read()
    const { start, sent } = await page.evaluate(async pieces => {
      const store = window.__store.getState()
      const base = { session_id: 'reduced-scroll-settle', turn_id: 'live-turn', message_id: 'live-answer' }
      performance.mark('proof-start')
      const start = performance.now()
      for (let i = 0; i < pieces.length; i++) {
        await new Promise(done => setTimeout(done, Math.max(0, start + i * 40 - performance.now())))
        store.handleFrame({ type: 'token', ...base, agent_id: 'mia', seq: i + 1, content: pieces[i] })
      }
      store.handleFrame({ type: 'done', ...base, seq: pieces.length + 1, stats: { tokens: 1, cost: 0 } })
      performance.mark('proof-end')
      return { start, sent: performance.now() }
    }, pieces)
    const m1 = await read()
    await sleep(30000)
    const m2 = await read()
    // from the end of the answer to the first 5 s without a task over 50 ms
    let quiet = null
    for (;;) {
      const { now, tasks } = await page.evaluate(() => ({ now: performance.now(), tasks: window.__tasks }))
      let from = sent
      for (const [at, length] of tasks.filter(task => task[0] + task[1] > sent).sort((a, b) => a[0] - b[0])) {
        if (at >= from + 5000) break
        from = Math.max(from, at + length)
      }
      if (now >= from + 5000) { quiet = Math.round(from - sent); break }
      if (now - sent > 120000) break
      await sleep(1000)
    }
    const events = trace ? JSON.parse((await browser.stopTracing()).toString()).traceEvents : null
    const result = await page.evaluate(({ code, start, sent }) => {
      const all = document.querySelectorAll('[data-testid="shiki-container"]'), box = all[all.length - 1], pre = box?.querySelector('pre')
      const sum = list => ({ count: list.length, longest: Math.round(Math.max(0, ...list.map(task => task[1]))), sum: Math.round(list.reduce((total, task) => total + task[1], 0)) })
      const during = window.__tasks.filter(task => task[0] >= start && task[0] < sent), after = window.__tasks.filter(task => task[0] >= sent)
      return { removed: window.__removed, variableLeft: box ? box.style.getPropertyValue('--code-to-come').length : null, over50During: sum(during), over50After: sum(after), exact: (pre?.textContent ?? '').replace(/\n$/, '') === code, boxHeight: box && Number(box.getBoundingClientRect().height.toFixed(2)) }
    }, { code, start, sent })
    return { out: { self, streamMs: Math.round(sent - start), quietAfterMs: quiet, during: between(m0, m1), after30s: between(m1, m2), ...result, errors }, events }
  } finally {
    await context.close()
  }
}

// Own time (without the time of nested events) by kind of work, on the page's main thread.
function explain(name, events) {
  const mark = label => events.find(event => event.name === label && event.cat.includes('blink.user_timing'))
  const first = mark('proof-start'), last = mark('proof-end')
  if (!first || !last) { console.log(`TRACE ${name} INVALID: marks missing`); return false }
  const on = events.filter(event => event.pid === first.pid && event.tid === first.tid && event.ph === 'X' && event.dur).sort((a, b) => a.ts - b.ts || b.dur - a.dur)
  const parts = { during: {}, after: {} }, stack = []
  for (const event of on) {
    while (stack.length && stack.at(-1).ts + stack.at(-1).dur <= event.ts) stack.pop()
    const part = event.ts < first.ts ? null : event.ts < last.ts ? 'during' : 'after'
    if (part) {
      parts[part][event.name] = (parts[part][event.name] ?? 0) + event.dur
      if (stack.length && stack.at(-1).ts >= first.ts) parts[stack.at(-1).ts < last.ts ? 'during' : 'after'][stack.at(-1).name] -= event.dur
    }
    stack.push(event)
  }
  const top = (table, count) => Object.entries(table).sort((a, b) => b[1] - a[1]).slice(0, count).map(([key, us]) => `${Math.round(us / 1000)} ms ${key}`)
  for (const part of ['during', 'after']) console.log(`TRACE ${name} ${part}: ${JSON.stringify(top(parts[part], 14))}`)
  for (const part of ['during', 'after']) {
    const styles = on.filter(event => event.name === 'UpdateLayoutTree' && (part === 'during' ? event.ts >= first.ts && event.ts < last.ts : event.ts >= last.ts))
    const counts = styles.map(event => event.args.elementCount ?? event.args.beginData?.elementCount ?? 0).sort((a, b) => b - a)
    console.log(`TRACE ${name} restyled ${part}: ${styles.length} times, ${counts.reduce((sum, count) => sum + count, 0)} elements in all, most at once ${counts.slice(0, 3).join(', ')}, middle ${counts[counts.length >> 1] ?? 0}, ${Math.round(styles.reduce((sum, event) => sum + event.dur, 0) / 1000)} ms`)
  }
  const rules = {}
  for (const event of events) for (const rule of event.args?.selector_stats?.selector_timings ?? []) {
    const key = rule.selector
    rules[key] ??= { us: 0, tries: 0, hits: 0 }
    rules[key].us += rule['elapsed (us)'] ?? 0; rules[key].tries += rule.match_attempts ?? 0; rules[key].hits += rule.match_count ?? 0
  }
  const list = Object.entries(rules).sort((a, b) => b[1].us - a[1].us)
  console.log(`TRACE ${name} style rules: ${list.length}, all together ${Math.round(list.reduce((sum, rule) => sum + rule[1].us, 0) / 1000)} ms`)
  for (const [key, rule] of [...list.slice(0, 8), ...list.filter(([key]) => /has\(|code-to-come|before/.test(key)).slice(0, 8)]) console.log(`TRACE ${name} rule ${(rule.us / 1000).toFixed(1)} ms, tried ${rule.tries}, matched ${rule.hits}: ${key.slice(0, 200)}`)
  const nodes = {}, own = { during: {}, after: {} }
  const profile = events.find(event => event.name === 'Profile' && event.pid === first.pid && event.tid === first.tid) ?? events.find(event => event.name === 'Profile' && event.pid === first.pid)
  let clock = profile?.args.data.startTime ?? 0
  for (const event of events.filter(event => event.name === 'ProfileChunk' && event.pid === first.pid && event.id === profile?.id).sort((a, b) => a.ts - b.ts)) {
    const data = event.args.data
    for (const node of data.cpuProfile?.nodes ?? []) nodes[node.id] = `${node.callFrame.functionName || '(no name)'} ${(node.callFrame.url || '').split('/').at(-1)}:${node.callFrame.lineNumber ?? ''}`
    ;(data.cpuProfile?.samples ?? []).forEach((id, i) => {
      const step = data.timeDeltas[i]
      clock += step
      if (clock < first.ts) return
      const part = clock < last.ts ? 'during' : 'after'
      own[part][nodes[id]] = (own[part][nodes[id]] ?? 0) + step
    })
  }
  for (const part of ['during', 'after']) console.log(`TRACE ${name} functions ${part}: ${JSON.stringify(top(own[part], 16))}`)
  return true
}

console.log(`${lineCount} lines, ${code.length} characters, ${pieces.length} pieces, order ${order}, processor slowed down ${slow} times`)
const browser = await chromium.launch({ headless: true })
console.log(`browser ${browser.version()}`)
let bad = 0
try {
  for (const [i, name] of [...order].entries()) {
    const { server, url } = await serve(folders[name])
    const { out, events } = await run(browser, url, name)
    server.close()
    if (!out.exact || out.errors.length || out.self.longTask < 190 || (name === 'V') !== (out.removed > 0)) bad = 1
    console.log(`AFTER ${i + 1} ${name} ${JSON.stringify(out)}`)
    if (events && !explain(name, events)) bad = 1
  }
} finally {
  await browser.close()
}
process.exit(bad)
