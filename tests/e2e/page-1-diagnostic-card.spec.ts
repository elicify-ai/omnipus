// #2305 approval card on phone and desktop: S-82, S-83 and button widths.
// Real approval panel from this checkout's src/ in a Vite-built harness page;
// expected values come from the #2305 specification, not from the page's text.
import { test, expect, type Browser, type BrowserContext, type CDPSession, type Page } from '@playwright/test'
import type http from 'node:http'

declare global {
  interface Window {
    __buildId: string
  }
}

const TARGETS = Array.from(
  { length: 10 },
  (_, i) => `/srv/customer-archive/2025/quarter-${i + 1}/exports-and-reports`,
)
const LAST_TARGET = `${TARGETS[9]} (with everything in it)`
const LAST_NOTE_LINE = 'This git command can throw work away for good: git clean -fd'
const FIRST_COMMAND = 'rm -rf /srv/customer-archive'
const DESTRUCTIVE_TITLE = 'This command deletes something or throws away git work.'
const PANEL = '[data-testid="tool-approval-panel"]'
const DETAILS = '[data-testid="tool-approval-details"]'
const COMMAND = '[data-testid="tool-approval-command"]'
const WARNING = '[data-testid="auto-escalation-explanation"]'
const LAST_SEGMENT = '[data-testid="command-segment-2"]'
const COMMAND_END = 'git clean -fd'

let server: http.Server | undefined
let harnessUrl = ''
let runBuildId = ''

test.beforeAll(async () => {
  test.setTimeout(240_000)
  const path = await import('node:path')
  const os = await import('node:os')
  const http = await import('node:http')
  const fs = await import('node:fs')
  const { fileURLToPath } = await import('node:url')
  const outDir = path.join(
    os.tmpdir(),
    `harness-approval-card-2305-out-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
  )
  process.env.HARNESS_APPROVAL_CARD_OUT = outDir
  runBuildId = `run-${process.pid}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  process.env.HARNESS_BUILD_ID = runBuildId
  const { build } = await import('vite')
  await build({
    configFile: path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      'fixtures',
      'approval-card-2305-harness',
      'vite.config.ts',
    ),
    logLevel: 'warn',
  })
  const types: Record<string, string> = {
    '.html': 'text/html',
    '.js': 'text/javascript',
    '.mjs': 'text/javascript',
    '.css': 'text/css',
    '.map': 'application/json',
    '.json': 'application/json',
    '.woff': 'font/woff',
    '.woff2': 'font/woff2',
    '.svg': 'image/svg+xml',
  }
  const listener = http.createServer((req, res) => {
    const urlPath = decodeURIComponent((req.url || '/').split('?')[0])
    const filePath = urlPath === '/' ? path.join(outDir, 'index.html') : path.join(outDir, urlPath)
    if (!filePath.startsWith(outDir)) {
      res.writeHead(403)
      res.end()
      return
    }
    fs.readFile(filePath, (err, data) => {
      if (err) {
        res.writeHead(404)
        res.end()
        return
      }
      res.writeHead(200, {
        'Content-Type': types[path.extname(filePath).toLowerCase()] || 'application/octet-stream',
      })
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
  await new Promise<void>((resolve) => (server ? server.close(() => resolve()) : resolve()))
})

async function openScene(
  browser: Browser,
  scene: string,
  width: number,
  height: number,
  touch = false,
): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({
    viewport: { width, height },
    hasTouch: touch,
    isMobile: touch,
  })
  const page = await context.newPage()
  await page.goto(`${harnessUrl}?scene=${scene}`)
  await page.locator(PANEL).waitFor()
  expect(await page.evaluate(() => window.__buildId)).toBe(runBuildId)
  return { context, page }
}

// True only when the text has a real on-screen rectangle inside the viewport
// and is the element hit at that point inside the given root.
async function textVisible(page: Page, selector: string, text: string): Promise<boolean> {
  return page.evaluate(
    ({ selector, text }) => {
      const root = document.querySelector(selector)
      if (!root) return false
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
      const parts: Array<{ node: Node; start: number; end: number }> = []
      let full = ''
      let node: Node | null
      while ((node = walker.nextNode())) {
        const data = node.textContent ?? ''
        parts.push({ node, start: full.length, end: full.length + data.length })
        full += data
      }
      let from = 0
      for (;;) {
        const idx = full.indexOf(text, from)
        if (idx < 0) break
        const end = idx + text.length
        const startPart = parts.find((part) => idx >= part.start && idx < part.end)
        const endPart = parts.find((part) => end > part.start && end <= part.end)
        if (startPart && endPart) {
          const range = document.createRange()
          range.setStart(startPart.node, idx - startPart.start)
          range.setEnd(endPart.node, end - endPart.start)
          const rects = Array.from(range.getClientRects()).filter((rect) => rect.width > 0 && rect.height > 0)
          if (rects.length > 0) {
            const allVisible = rects.every((rect) => {
              if (
                rect.left < 0 ||
                rect.right > window.innerWidth ||
                rect.top < 0 ||
                rect.bottom > window.innerHeight
              ) {
                return false
              }
              const hit = document.elementFromPoint(
                rect.left + Math.min(3, rect.width / 2),
                rect.top + rect.height / 2,
              )
              return Boolean(hit && root.contains(hit))
            })
            if (allVisible) return true
          }
        }
        from = idx + Math.max(1, text.length)
      }
      return false
    },
    { selector, text },
  )
}

async function buttonVisible(page: Page, name: string): Promise<boolean> {
  const locator = page.getByRole('button', { name })
  if ((await locator.count()) === 0) return false
  return locator.first().evaluate((el) => {
    const rect = el.getBoundingClientRect()
    if (
      !(
        rect.width > 0 &&
        rect.height > 0 &&
        rect.top >= 0 &&
        rect.left >= 0 &&
        rect.bottom <= window.innerHeight &&
        rect.right <= window.innerWidth
      )
    ) {
      return false
    }
    const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)
    return Boolean(hit && (hit === el || el.contains(hit)))
  })
}

async function panelPoint(page: Page): Promise<{ x: number; y: number; box: { x: number; y: number; width: number; height: number } }> {
  const box = await page.locator(PANEL).boundingBox()
  if (!box) throw new Error('approval panel has no bounding box')
  return {
    x: box.x + box.width / 2,
    y: box.y + Math.min(Math.max(box.height * 0.45, 80), box.height - 70),
    box,
  }
}

async function elementPoint(page: Page, selector: string) {
  const box = await page.locator(selector).boundingBox()
  if (!box) throw new Error(`${selector} has no bounding box`)
  return { x: box.x + box.width / 2, y: box.y + box.height / 2, box }
}

// The Arguments box in tool-approval-details: the <pre> right after the
// "Arguments" label. These helpers keep the check on the box's own scroll
// position, not only on the label above it.
async function argumentsBox(page: Page) {
  return page.evaluate((detailsSel) => {
    const details = document.querySelector(detailsSel)
    if (!details) return null
    const label = Array.from(details.querySelectorAll('p')).find(
      (p) => (p.textContent ?? '').trim() === 'Arguments',
    )
    const pre = label?.nextElementSibling
    if (!pre || pre.tagName !== 'PRE') return null
    const r = pre.getBoundingClientRect()
    if (!(r.width > 0 && r.height > 0)) return null
    return {
      x: r.left + r.width / 2,
      y: r.top + r.height / 2,
      box: { x: r.left, y: r.top, width: r.width, height: r.height },
    }
  }, DETAILS)
}

async function argumentsPreText(page: Page): Promise<string | null> {
  return page.evaluate((detailsSel) => {
    const details = document.querySelector(detailsSel)
    if (!details) return null
    const label = Array.from(details.querySelectorAll('p')).find(
      (p) => (p.textContent ?? '').trim() === 'Arguments',
    )
    const pre = label?.nextElementSibling
    return pre && pre.tagName === 'PRE' ? (pre.textContent ?? '') : null
  }, DETAILS)
}

async function argumentsBoxUsable(page: Page): Promise<boolean> {
  return page.evaluate((detailsSel) => {
    const details = document.querySelector(detailsSel)
    if (!details) return false
    const label = Array.from(details.querySelectorAll('p')).find(
      (p) => (p.textContent ?? '').trim() === 'Arguments',
    )
    const pre = label?.nextElementSibling
    if (!pre || pre.tagName !== 'PRE') return false
    const panel = document.querySelector('[data-testid="tool-approval-panel"]')
    if (!panel) return false
    const r = pre.getBoundingClientRect()
    const d = details.getBoundingClientRect()
    const p = panel.getBoundingClientRect()
    if (
      !(
        r.width > 0 &&
        r.height > 0 &&
        r.left >= 0 &&
        r.right <= window.innerWidth &&
        r.top >= 0 &&
        r.bottom <= window.innerHeight &&
        r.left >= d.left &&
        r.right <= d.right &&
        r.top >= d.top &&
        r.bottom <= d.bottom &&
        r.left >= p.left &&
        r.right <= p.right &&
        r.top >= p.top &&
        r.bottom <= p.bottom
      )
    ) {
      return false
    }
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)
    return Boolean(hit && (hit === pre || pre.contains(hit)))
  }, DETAILS)
}

async function argumentsEndVisible(page: Page): Promise<boolean> {
  return page.evaluate((detailsSel) => {
    const details = document.querySelector(detailsSel)
    if (!details) return false
    const label = Array.from(details.querySelectorAll('p')).find(
      (p) => (p.textContent ?? '').trim() === 'Arguments',
    )
    const pre = label?.nextElementSibling
    if (!pre || pre.tagName !== 'PRE') return false
    const walker = document.createTreeWalker(pre, NodeFilter.SHOW_TEXT)
    const parts: Array<{ node: Node; start: number; end: number }> = []
    let full = ''
    let node: Node | null
    while ((node = walker.nextNode())) {
      const data = node.textContent ?? ''
      parts.push({ node, start: full.length, end: full.length + data.length })
      full += data
    }
    let end = full.length
    while (end > 0 && /\s/.test(full[end - 1])) end--
    if (end <= 0) return false
    const start = Math.max(0, end - 20)
    const startPart = parts.find((part) => start >= part.start && start < part.end)
    const endPart = parts.find((part) => end > part.start && end <= part.end)
    if (!startPart || !endPart) return false
    const range = document.createRange()
    range.setStart(startPart.node, start - startPart.start)
    range.setEnd(endPart.node, end - endPart.start)
    const rects = Array.from(range.getClientRects()).filter((rect) => rect.width > 0 && rect.height > 0)
    if (rects.length === 0) return false
    return rects.every((rect) => {
      if (
        rect.left < 0 ||
        rect.right > window.innerWidth ||
        rect.top < 0 ||
        rect.bottom > window.innerHeight
      ) {
        return false
      }
      const hit = document.elementFromPoint(
        rect.left + Math.min(3, rect.width / 2),
        rect.top + rect.height / 2,
      )
      return Boolean(hit && (hit === pre || pre.contains(hit)))
    })
  }, DETAILS)
}

async function scrollArgumentsWithWheel(page: Page, predicate: () => Promise<boolean>, max = 80) {
  for (let i = 0; i < max && !(await predicate()); i++) {
    const point = await argumentsBox(page)
    if (!point) return
    await page.mouse.move(point.x, point.y)
    await page.mouse.wheel(0, 120)
    await page.waitForTimeout(60)
  }
}

async function scrollArgumentsWithFinger(
  page: Page,
  context: BrowserContext,
  predicate: () => Promise<boolean>,
  max = 80,
) {
  const cdp = await context.newCDPSession(page)
  for (let i = 0; i < max && !(await predicate()); i++) {
    const point = await argumentsBox(page)
    if (!point) return
    const delta = Math.min(60, Math.max(12, point.box.height - 12))
    const startY = Math.min(point.box.y + point.box.height - 6, (await page.viewportSize())!.height - 6)
    await swipe(cdp, point.x, startY, -delta)
    await page.waitForTimeout(100)
  }
}

async function argumentsPreFocused(page: Page): Promise<boolean> {
  return page.evaluate(
    ({ detailsSel, needle }) => {
      const details = document.querySelector(detailsSel)
      const active = document.activeElement
      if (!(active instanceof HTMLElement) || active.tagName !== 'PRE') return false
      if (active.getAttribute('data-testid') === 'tool-approval-command') return false
      return Boolean(details && details.contains(active) && (active.textContent ?? '').includes(needle))
    },
    { detailsSel: DETAILS, needle: LAST_NOTE_LINE },
  )
}

async function focusArgumentsPreWithTab(page: Page): Promise<boolean> {
  for (let i = 0; i < 12; i++) {
    if (await argumentsPreFocused(page)) return true
    await page.keyboard.press('Tab')
    await page.waitForTimeout(25)
  }
  return argumentsPreFocused(page)
}

async function swipe(cdp: CDPSession, x: number, startY: number, deltaY: number) {
  const steps = 8
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y: startY }] })
  for (let i = 1; i <= steps; i++) {
    await cdp.send('Input.dispatchTouchEvent', {
      type: 'touchMove',
      touchPoints: [{ x, y: startY + (deltaY * i) / steps }],
    })
    await new Promise((resolve) => setTimeout(resolve, 16))
  }
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
}

async function scrollWithWheel(page: Page, predicate: () => Promise<boolean>, delta: number, max = 40) {
  const { x, y } = await panelPoint(page)
  for (let i = 0; i < max && !(await predicate()); i++) {
    await page.mouse.move(x, y)
    await page.mouse.wheel(0, delta)
    await page.waitForTimeout(80)
  }
}

async function scrollWithFinger(page: Page, context: BrowserContext, predicate: () => Promise<boolean>, down: boolean, max = 30) {
  const cdp = await context.newCDPSession(page)
  for (let i = 0; i < max && !(await predicate()); i++) {
    const { x, box } = await panelPoint(page)
    if (down) {
      // Finger moves down: content goes up (scroll back to the top).
      const start = Math.max(box.y + 20, 30)
      await swipe(cdp, x, start, Math.min(110, box.height - 30))
    } else {
      // Finger moves up: content goes down (scroll towards the note's end).
      const start = Math.min(box.y + box.height - 20, (await page.viewportSize())!.height - 20)
      await swipe(cdp, x, start, -Math.min(110, box.height - 30))
    }
    await page.waitForTimeout(140)
  }
}

async function scrollElementWithWheel(
  page: Page,
  selector: string,
  predicate: () => Promise<boolean>,
  delta: number,
  max = 40,
) {
  for (let i = 0; i < max && !(await predicate()); i++) {
    const { x, y } = await elementPoint(page, selector)
    await page.mouse.move(x, y)
    await page.mouse.wheel(0, delta)
    await page.waitForTimeout(80)
  }
}

async function scrollElementWithFinger(
  page: Page,
  context: BrowserContext,
  selector: string,
  predicate: () => Promise<boolean>,
  down: boolean,
  max = 40,
) {
  const cdp = await context.newCDPSession(page)
  for (let i = 0; i < max && !(await predicate()); i++) {
    const { x, box } = await elementPoint(page, selector)
    const delta = Math.min(60, Math.max(12, box.height - 12))
    if (down) {
      // Finger moves down: content goes up (scroll back to the top).
      await swipe(cdp, x, box.y + 6, delta)
    } else {
      // Finger moves up: content goes down (scroll towards the end).
      await swipe(cdp, x, box.y + box.height - 6, -delta)
    }
    await page.waitForTimeout(140)
  }
}

async function focusCommandWithTab(page: Page): Promise<boolean> {
  for (let i = 0; i < 20; i++) {
    const active = await page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? '')
    if (active === 'tool-approval-command') return true
    await page.keyboard.press('Tab')
    await page.waitForTimeout(25)
  }
  return (await page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? '')) === 'tool-approval-command'
}

// S-82: deleting card opens with command, warning and buttons visible, no scroll.
for (const [width, height, touch] of [[1280, 900, false], [375, 812, true]] as const) {
  test(`S-82 destructive card shows command, warning and buttons without scrolling at ${width}x${height}`, async ({ browser }) => {
    const { context, page } = await openScene(browser, 'destructive-short', width, height, touch)
    try {
      expect(
        await textVisible(page, COMMAND, 'rm -rf /srv/old'),
        'S-82 must show the start of the command in tool-approval-command when the card opens',
      ).toBe(true)
      expect(
        await textVisible(page, WARNING, DESTRUCTIVE_TITLE),
        'S-82 must show the warning headline in auto-escalation-explanation when the card opens',
      ).toBe(true)
      expect(
        await buttonVisible(page, 'Approve Once'),
        'S-82 must show the Approve Once button in tool-approval-panel when the card opens',
      ).toBe(true)
      expect(
        await buttonVisible(page, 'Deny'),
        'S-82 must show the Deny button in tool-approval-panel when the card opens',
      ).toBe(true)
      expect(
        await buttonVisible(page, 'Cancel'),
        'S-82 must show the Cancel button in tool-approval-panel when the card opens',
      ).toBe(true)
      const commandAboveWarning = await page.evaluate(
        ({ commandSel, warningSel }) => {
          const command = document.querySelector(commandSel)
          const warning = document.querySelector(warningSel)
          return Boolean(
            command &&
              warning &&
              command.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING,
          )
        },
        { commandSel: COMMAND, warningSel: WARNING },
      )
      expect(
        commandAboveWarning,
        'S-82 must place tool-approval-command above auto-escalation-explanation when the card opens',
      ).toBe(true)
    } finally {
      await context.close()
    }
  })
}

// S-83: long deleting command and a note with ten targets. At each viewport the
// last target starts out of view and can be scrolled into view with the
// specified input; the command stays reachable; the whole note can be reached.
const S83_VIEWPORTS = [
  { width: 1280, height: 900, touch: false },
  { width: 375, height: 812, touch: true },
  { width: 375, height: 667, touch: true },
  { width: 320, height: 568, touch: true },
] as const
const S83_CASES = S83_VIEWPORTS.flatMap(({ width, height, touch }) =>
  [
    { width, height, way: 'wheel' as const, touch },
    { width, height, way: 'keyboard' as const, touch },
    ...(touch ? [{ width, height, way: 'finger' as const, touch }] : []),
  ],
)

for (const { width, height, way, touch } of S83_CASES) {
  test(`S-83 ${width}x${height} ${way} brings the last target and whole note into view and the command stays reachable`, async ({ browser }) => {
    const { context, page } = await openScene(browser, 'destructive-long', width, height, touch)
    try {
      expect(
        await textVisible(page, PANEL, 'Command (scroll to see all)'),
        'S-83 must show the Command (scroll to see all) label in tool-approval-panel when the card opens',
      ).toBe(true)
      const commandText = await page.locator(COMMAND).textContent()
      expect(commandText, 'tool-approval-command must contain the end of the long command').toContain(COMMAND_END)
      expect(commandText?.split('\n'), 'tool-approval-command must contain all 60 lines').toHaveLength(60)
      const noteText = await page.locator(WARNING).textContent()
      for (const target of TARGETS) {
        expect(
          noteText,
          `auto-escalation-explanation must contain the whole note target ${target}`,
        ).toContain(`${target} (with everything in it)`)
      }
      const argumentsContent = await argumentsPreText(page)
      expect(
        argumentsContent,
        'S-83 must show the end of the note in the Arguments box in tool-approval-details',
      ).toContain(LAST_NOTE_LINE)
      // S-83 in the spec is 1280x900 and 375 px width (375x812 here). The
      // 375x667 and 320x568 rows are extra reachability rows: on a low phone
      // screen the product deliberately scrolls the whole card as one, so
      // its buttons sit below the fold when the card opens.
      if ((width === 1280 && height === 900) || (width === 375 && height === 812)) {
        expect(
          await textVisible(page, COMMAND, FIRST_COMMAND),
          `S-83 must show the start of the command in tool-approval-command when the card opens at ${width}x${height}`,
        ).toBe(true)
        expect(
          await textVisible(page, WARNING, DESTRUCTIVE_TITLE),
          `S-83 must show the warning headline in auto-escalation-explanation when the card opens at ${width}x${height}`,
        ).toBe(true)
        expect(
          await buttonVisible(page, 'Approve Once'),
          `S-83 must show the Approve Once button in tool-approval-panel when the card opens at ${width}x${height}`,
        ).toBe(true)
        expect(
          await buttonVisible(page, 'Deny'),
          `S-83 must show the Deny button in tool-approval-panel when the card opens at ${width}x${height}`,
        ).toBe(true)
        expect(
          await buttonVisible(page, 'Cancel'),
          `S-83 must show the Cancel button in tool-approval-panel when the card opens at ${width}x${height}`,
        ).toBe(true)
      }
      const firstCommand = () => textVisible(page, COMMAND, FIRST_COMMAND)
      const commandEnd = () => textVisible(page, COMMAND, COMMAND_END)
      const lastTarget = () => textVisible(page, WARNING, LAST_TARGET)
      const lastNote = () => textVisible(page, WARNING, LAST_NOTE_LINE)
      const lastPart = () => textVisible(page, LAST_SEGMENT, COMMAND_END)
      const argumentsReady = () => argumentsBoxUsable(page)
      const argumentsEnd = () => argumentsEndVisible(page)

      // Precondition from the row: at the start the last target is not visible.
      expect(
        await lastTarget(),
        'S-83 precondition: the last target must start out of view',
      ).toBe(false)

      if (way === 'wheel') {
        await scrollElementWithWheel(page, COMMAND, commandEnd, 60, 40)
        expect(
          await commandEnd(),
          `S-83 ${width}x${height} wheel must bring the end of the command into view in tool-approval-command`,
        ).toBe(true)
        await scrollElementWithWheel(page, COMMAND, firstCommand, -80, 40)
        expect(
          await firstCommand(),
          `S-83 ${width}x${height} wheel must bring the start of the command back into view in tool-approval-command`,
        ).toBe(true)
        await scrollWithWheel(page, lastTarget, 90)
        expect(
          await lastTarget(),
          `S-83 ${width}x${height} wheel must bring the last target into view in auto-escalation-explanation`,
        ).toBe(true)
        await scrollWithWheel(page, lastNote, 90)
        expect(
          await lastNote(),
          `S-83 ${width}x${height} wheel must bring the last note line into view in auto-escalation-explanation`,
        ).toBe(true)
        await scrollWithWheel(page, lastPart, 90, 50)
        expect(
          await lastPart(),
          `S-83 ${width}x${height} wheel must bring the last command part into view in command-segment-2`,
        ).toBe(true)
        await scrollWithWheel(page, argumentsReady, 90, 50)
        expect(
          await argumentsReady(),
          `S-83 ${width}x${height} wheel must bring the Arguments box into view in tool-approval-details`,
        ).toBe(true)
        await scrollArgumentsWithWheel(page, argumentsEnd)
        expect(
          await argumentsEnd(),
          `S-83 ${width}x${height} wheel must bring the end of the Arguments text into view in tool-approval-details`,
        ).toBe(true)
        await scrollWithWheel(page, firstCommand, -120, 60)
        expect(
          await firstCommand(),
          `S-83 ${width}x${height} wheel must bring the start of the command back into view at the end`,
        ).toBe(true)
      } else if (way === 'finger') {
        await scrollElementWithFinger(page, context, COMMAND, commandEnd, false, 40)
        expect(
          await commandEnd(),
          `S-83 ${width}x${height} finger must bring the end of the command into view in tool-approval-command`,
        ).toBe(true)
        await scrollElementWithFinger(page, context, COMMAND, firstCommand, true, 40)
        expect(
          await firstCommand(),
          `S-83 ${width}x${height} finger must bring the start of the command back into view in tool-approval-command`,
        ).toBe(true)
        await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-before.png`})
        const measure = () => page.evaluate(({PANEL, DETAILS}) => {
          const panel = document.querySelector(PANEL)!
          const details = document.querySelector(DETAILS)!
          const p = panel.getBoundingClientRect()
          const d = details.getBoundingClientRect()
          const y = Math.min(p.bottom - 20, innerHeight - 20)
          const x = p.left + p.width / 2
          const hit = document.elementFromPoint(x, y)
          return { touch: navigator.maxTouchPoints, panel: [p.top,p.bottom,panel.scrollTop,panel.scrollHeight,panel.clientHeight],
            details: [d.top,d.bottom,details.scrollTop,details.scrollHeight,details.clientHeight],
            oldStart: {x,y,hit:hit?.tagName, text:hit?.textContent?.trim().slice(0,90), insideDetails:details.contains(hit)} }
        }, {PANEL, DETAILS})
        console.log('CARD-BEFORE', JSON.stringify(await measure()))
        await scrollWithFinger(page, context, lastTarget, false)
        console.log('CARD-ORIGINAL-AFTER', JSON.stringify(await measure()), 'lastTarget', await lastTarget())
        await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-old-swipe.png`})
        try {
        expect(
          await lastTarget(),
          `S-83 ${width}x${height} finger must bring the last target into view in auto-escalation-explanation`,
        ).toBe(true)
        } finally {
          if (!(await lastTarget())) {
            const cdp = await context.newCDPSession(page)
            const d = await page.locator(DETAILS).boundingBox()
            if (!d) throw new Error('details not rendered')
            for (let i = 0; i < 12 && !(await lastNote()); i++) {
              await swipe(cdp, d.x + 8, d.y + d.height - 12, -110)
              await page.waitForTimeout(140)
              if (await lastTarget() && !(await lastNote())) {
                await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-last-target.png`})
              }
            }
            console.log('CARD-DETAILS-SWIPE', JSON.stringify(await measure()), 'lastTarget', await lastTarget(), 'lastNote', await lastNote())
            await page.screenshot({path: `${process.env.PAGE1_EVIDENCE}/375-details-swipe.png`})
          }
        }
        await scrollWithFinger(page, context, lastNote, false)
        expect(
          await lastNote(),
          `S-83 ${width}x${height} finger must bring the last note line into view in auto-escalation-explanation`,
        ).toBe(true)
        await scrollWithFinger(page, context, lastPart, false, 40)
        expect(
          await lastPart(),
          `S-83 ${width}x${height} finger must bring the last command part into view in command-segment-2`,
        ).toBe(true)
        await scrollWithFinger(page, context, argumentsReady, false, 40)
        expect(
          await argumentsReady(),
          `S-83 ${width}x${height} finger must bring the Arguments box into view in tool-approval-details`,
        ).toBe(true)
        await scrollArgumentsWithFinger(page, context, argumentsEnd)
        expect(
          await argumentsEnd(),
          `S-83 ${width}x${height} finger must bring the end of the Arguments text into view in tool-approval-details`,
        ).toBe(true)
        await scrollWithFinger(page, context, firstCommand, true, 60)
        expect(
          await firstCommand(),
          `S-83 ${width}x${height} finger must bring the start of the command back into view at the end`,
        ).toBe(true)
      } else {
        expect(
          await focusCommandWithTab(page),
          `S-83 ${width}x${height} keyboard must reach tool-approval-command with Tab`,
        ).toBe(true)
        await page.keyboard.press('End')
        await page.waitForTimeout(150)
        for (let i = 0; i < 40 && !(await commandEnd()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await commandEnd(),
          `S-83 ${width}x${height} keyboard must bring the end of the command into view in tool-approval-command`,
        ).toBe(true)
        for (let i = 0; i < 140 && !(await lastTarget()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await lastTarget(),
          `S-83 ${width}x${height} keyboard must bring the last target into view in auto-escalation-explanation`,
        ).toBe(true)
        for (let i = 0; i < 40 && !(await lastNote()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await lastNote(),
          `S-83 ${width}x${height} keyboard must bring the last note line into view in auto-escalation-explanation`,
        ).toBe(true)
        for (let i = 0; i < 60 && !(await lastPart()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await lastPart(),
          `S-83 ${width}x${height} keyboard must bring the last command part into view in command-segment-2`,
        ).toBe(true)
        for (let i = 0; i < 60 && !(await argumentsReady()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await argumentsReady(),
          `S-83 ${width}x${height} keyboard must bring the Arguments box into view in tool-approval-details`,
        ).toBe(true)
        expect(
          await focusArgumentsPreWithTab(page),
          `S-83 ${width}x${height} keyboard must reach the Arguments box with Tab`,
        ).toBe(true)
        await page.keyboard.press('End')
        await page.waitForTimeout(150)
        for (let i = 0; i < 80 && !(await argumentsEnd()); i++) {
          await page.keyboard.press('ArrowDown')
          await page.waitForTimeout(20)
        }
        expect(
          await argumentsEnd(),
          `S-83 ${width}x${height} keyboard must bring the end of the Arguments text into view in tool-approval-details`,
        ).toBe(true)
        // The command box is still a keyboard stop: return to it and bring its
        // start back into view.
        let focusedCommand = false
        for (let i = 0; i < 12; i++) {
          const active = await page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? '')
          if (active === 'tool-approval-command') {
            focusedCommand = true
            break
          }
          await page.keyboard.press('Shift+Tab')
          await page.waitForTimeout(40)
        }
        expect(
          focusedCommand,
          `S-83 ${width}x${height} keyboard must return focus to tool-approval-command with Tab`,
        ).toBe(true)
        await page.keyboard.press('Home')
        await page.waitForTimeout(150)
        for (let i = 0; i < 40 && !(await firstCommand()); i++) {
          await page.keyboard.press('ArrowUp')
          await page.waitForTimeout(20)
        }
        expect(
          await firstCommand(),
          `S-83 ${width}x${height} keyboard must bring the start of the command back into view at the end`,
        ).toBe(true)
      }
    } finally {
      await context.close()
    }
  })
}

// Button width rows at 320 and 375 px.
const WIDTH_CASES = [
  { width: 320, height: 568, scene: 'ordinary', key: 'Allow for 3 hours', label: 'ordinary command' },
  { width: 320, height: 568, scene: 'skill', key: 'Approve this version and allow for 3 hours', label: 'skill card' },
  { width: 320, height: 568, scene: 'destructive-short', key: 'Approve Once', label: 'deleting command' },
  { width: 375, height: 812, scene: 'ordinary', key: 'Allow for 3 hours', label: 'ordinary command' },
  { width: 375, height: 812, scene: 'skill', key: 'Approve this version and allow for 3 hours', label: 'skill card' },
  { width: 375, height: 812, scene: 'destructive-short', key: 'Approve Once', label: 'deleting command' },
]

for (const { width, height, scene, key, label } of WIDTH_CASES) {
  test(`${width}px ${label}: no button text wider than its button and no button wider than its row`, async ({ browser }) => {
    const { context, page } = await openScene(browser, scene, width, height, true)
    try {
      await page.evaluate(() => document.fonts?.ready)
      const result = await page.evaluate((panelSel) => {
        const panel = document.querySelector(panelSel)
        if (!panel) return { count: 0, labels: [] as string[], problems: ['no panel'] }
        const problems: string[] = []
        const buttons = Array.from(panel.querySelectorAll('button'))
        const labels = buttons.map((button) => (button.textContent ?? '').replace(/\s+/g, ' ').trim())
        for (const button of buttons) {
          const br = button.getBoundingClientRect()
          const what = `button "${labels[buttons.indexOf(button)]}"`
          const row = button.parentElement
          if (row) {
            const rr = row.getBoundingClientRect()
            if (
              br.width > rr.width + 1 ||
              br.left < rr.left - 1 ||
              br.right > rr.right + 1
            ) {
              problems.push(`${what} is wider than its row (${br.width} > ${rr.width})`)
            }
          }
          if (button.scrollWidth > button.clientWidth + 1) {
            problems.push(`${what} scrolls horizontally (${button.scrollWidth} > ${button.clientWidth})`)
          }
          const walker = document.createTreeWalker(button, NodeFilter.SHOW_TEXT)
          let node: Node | null
          while ((node = walker.nextNode())) {
            const text = (node.textContent ?? '').trim()
            if (!text) continue
            const range = document.createRange()
            range.selectNodeContents(node)
            for (const rect of Array.from(range.getClientRects())) {
              if (rect.width === 0 || rect.height === 0) continue
              if (
                rect.left < br.left - 1 ||
                rect.right > br.right + 1 ||
                rect.top < br.top - 1 ||
                rect.bottom > br.bottom + 1
              ) {
                problems.push(`${what} text "${text.slice(0, 40)}" is outside its button`)
              }
            }
          }
        }
        return { count: buttons.length, labels, problems }
      }, PANEL)
      expect(result.count).toBeGreaterThan(0)
      expect(result.labels.some((text) => text.includes(key))).toBe(true)
      expect(result.problems).toEqual([])
    } finally {
      await context.close()
    }
  })
}
