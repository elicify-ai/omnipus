import { expect, test, type Locator, type Page, type TestInfo } from '@playwright/test'
import { join } from 'node:path'

const viewports = [[320, 812], [375, 812], [768, 1024], [1280, 720]] as const
const cases = viewports.flatMap(([width, height]) => [false, true].map((touch) => ({ width, height, touch })))
const story = (name: string) => `/iframe.html?id=chat-system-line--${name}&viewMode=story`
// Allow CSS-pixel rounding of font boxes; rows themselves are farther apart.
const rounding = 1

async function geometry(line: Locator, textSelector = 'span:not(.sr-only)') {
  return line.evaluate((el, selector) => {
    const text = el.querySelector(selector)
    const icon = el.querySelector('[data-phosphor-icon]')
    if (!text || !icon) throw new Error('Expected the visible sentence and its sign')
    const walker = document.createTreeWalker(text, NodeFilter.SHOW_TEXT)
    const range = document.createRange()
    const rows: Array<{ left: number; top: number; right: number; bottom: number }> = []
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      range.selectNodeContents(node)
      for (const rect of range.getClientRects()) {
        if (rect.width === 0) continue
        const row = rows.find((item) => Math.abs(item.top - rect.top) < 1)
        if (row) {
          row.left = Math.min(row.left, rect.left)
          row.right = Math.max(row.right, rect.right)
        } else {
          rows.push(rect.toJSON())
        }
      }
    }
    const action = el.querySelector('button, a')?.getBoundingClientRect()
    const cs = getComputedStyle(el)
    const box = el.getBoundingClientRect()
    const contentTop = box.top + parseFloat(cs.paddingTop)
    const canvas = document.createElement('canvas').getContext('2d')!
    canvas.font = `${cs.fontSize} ${cs.fontFamily}`
    return {
      rows,
      icon: icon.getBoundingClientRect().toJSON() as DOMRect,
      action: action ? action.toJSON() as DOMRect : null,
      rightEdge: box.right - parseFloat(cs.paddingRight),
      contentTop,
      contentHeight: box.bottom - parseFloat(cs.paddingBottom) - contentTop,
      textPitch: parseFloat(getComputedStyle(text).lineHeight),
      space: canvas.measureText(' ').width,
      lineOverflow: el.scrollWidth - el.clientWidth,
      pageOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    }
  }, textSelector)
}

function checkGeometry(name: string, g: Awaited<ReturnType<typeof geometry>>) {
  const first = g.rows[0]
  const last = g.rows.at(-1)!
  const mid = (r: { top: number; bottom: number }) => (r.top + r.bottom) / 2
  expect.soft(g.icon.right, `${name}: sign precedes the first word`).toBeLessThan(first.left)
  expect.soft(Math.min(g.icon.bottom, first.bottom) - Math.max(g.icon.top, first.top), `${name}: sign overlaps the first text row`).toBeGreaterThan(0)
  // SVG and font rects use different metrics; allow a small optical difference.
  expect.soft(Math.abs(mid(g.icon) - mid(first)), `${name}: sign is centred on the first text row`).toBeLessThanOrEqual(2)
  for (const row of g.rows.slice(1)) {
    expect.soft(Math.abs(row.left - first.left), `${name}: continuation starts under the text`).toBeLessThanOrEqual(rounding)
  }
  expect.soft(g.lineOverflow, `${name}: no sideways line scroll`).toBeLessThanOrEqual(0)
  expect.soft(g.pageOverflow, `${name}: no sideways page scroll`).toBeLessThanOrEqual(0)
  if (!g.action) return
  const action = g.action
  const fits = last.right + g.space + action.width <= g.rightEdge
  expect.soft(action.right, `${name}: action stays inside the content box`).toBeLessThanOrEqual(g.rightEdge + rounding)
  if (fits) {
    expect.soft(mid(action), `${name}: action fits on the last row`).toBeGreaterThan(last.top)
    expect.soft(mid(action), `${name}: action fits on the last row`).toBeLessThan(last.bottom)
    expect.soft(action.left - last.right, `${name}: action follows the last word without overlap`).toBeGreaterThanOrEqual(-rounding)
    expect.soft(action.left - last.right, `${name}: only a word space between text and action`).toBeLessThanOrEqual(g.space + rounding)
  } else {
    expect.soft(action.top, `${name}: action is on the row immediately after the text`).toBeGreaterThanOrEqual(last.bottom - rounding)
    expect.soft(action.top - last.bottom, `${name}: no empty row before the action`).toBeLessThan(last.bottom - last.top)
    expect.soft(Math.abs(action.left - first.left), `${name}: wrapped action starts at the text edge`).toBeLessThanOrEqual(rounding)
  }
}

function checkRhythm(name: string, g: Awaited<ReturnType<typeof geometry>>, pitch = g.textPitch) {
  const last = g.rows.at(-1)!
  const wraps = !!g.action && last.right + g.space + g.action.width > g.rightEdge
  for (let i = 1; i < g.rows.length; i++) {
    const distance = g.rows[i].top - g.rows[i - 1].top
    expect.soft(Math.abs(distance - pitch), `${name}: row distance ${distance.toFixed(2)}px vs ${pitch.toFixed(2)}px (${i}→${i + 1})`).toBeLessThanOrEqual(rounding)
  }
  const occupiedRows = g.rows.length + Number(wraps)
  expect.soft(Math.abs(g.contentHeight - occupiedRows * pitch), `${name}: row distance across ${occupiedRows} rows (${g.contentHeight.toFixed(2)}px of content, expected ${(occupiedRows * pitch).toFixed(2)}px)`).toBeLessThanOrEqual(rounding)
  if (g.action) {
    const rowIndex = occupiedRows - 1
    const actionTop = g.action.top - g.contentTop
    expect.soft(Math.abs(actionTop - rowIndex * pitch), `${name}: row distance to the action on row ${occupiedRows}`).toBeLessThanOrEqual(rounding)
  }
}

// Storybook ships a bare kit expander that the SPA does not import. Remove
// only that rule so the test below measures the app's scoped hit area.
async function useApplicationHitAreas(page: Page) {
  const removed = await page.evaluate(() => {
    let count = 0
    const walk = (owner: CSSStyleSheet | CSSGroupingRule | CSSStyleRule) => {
      for (let i = owner.cssRules.length - 1; i >= 0; i--) {
        const rule = owner.cssRules[i]
        if (rule instanceof CSSStyleRule) {
          const selectors = rule.selectorText.split(/,\s*/)
          const scoped = selectors.filter((selector) => !/^\[data-ds-action\]:{1,2}before$/.test(selector))
          if (scoped.length !== selectors.length) {
            if (scoped.length) rule.selectorText = scoped.join(', ')
            else owner.deleteRule(i)
            count++
          }
        } else if (rule instanceof CSSGroupingRule) {
          walk(rule)
        }
      }
    }
    for (const sheet of document.styleSheets) walk(sheet)
    return count
  })
  expect(removed, 'app-only probe removed the kit-only fallback').toBeGreaterThan(0)
}

async function checkHitOwnership(page: Page, coarse: boolean, viewport: string) {
  const result = await page.evaluate((minimum) => {
    const controls = ['Upper', 'Lower'].map((name) => {
      const button = document.querySelector(`[data-testid="neighbor-${name}"] [data-ds-action]`)
      if (!button) throw new Error(`Missing ${name} control`)
      const rect = button.getBoundingClientRect()
      const pseudo = getComputedStyle(button, '::before')
      const generated = pseudo.content !== 'none' && pseudo.content !== 'normal'
      return {
        name, x: (rect.left + rect.right) / 2, y: (rect.top + rect.bottom) / 2,
        w: Math.max(rect.width, generated ? parseFloat(pseudo.width) : 0),
        h: Math.max(rect.height, generated ? parseFloat(pseudo.height) : 0),
      }
    })
    const ownerAt = (x: number, y: number) => document.elementFromPoint(x, y)?.closest('[data-line-id]')?.getAttribute('data-line-id') ?? null
    const edge = minimum / 2 - 1
    const targets = controls.map(({ name, x, y, w, h }) => ({
      name, x, y, w, h,
      facingY: y + (name === 'Upper' ? h / 2 - 1 : 1 - h / 2),
      owners: [[x - edge, y], [x + edge, y], [x, y - edge], [x, y + edge]].map(([px, py]) => ownerAt(px, py)),
    }))
    const [upper, lower] = targets
    const gap = lower.y - lower.h / 2 - (upper.y + upper.h / 2)
    const overlapOwner = gap < 0 ? ownerAt(upper.x, upper.y + upper.h / 2 + gap / 2) : null
    return { targets, gap, overlapOwner }
  }, coarse ? 44 : 24)
  const [upper, lower] = result.targets
  console.log(`HIT OWNERS ${viewport}: ${JSON.stringify(result)}`)
  expect.soft(Math.abs(upper.x - lower.x), 'the two targets share the same horizontal centre').toBeLessThanOrEqual(rounding)
  expect.soft(result.gap, `adjacent targets must not overlap; shared point goes to ${result.overlapOwner}`).toBeGreaterThanOrEqual(0)
  const minimum = coarse ? 44 : 24
  for (const target of result.targets) {
    expect.soft(Math.min(target.w, target.h), `${target.name}: minimum target size`).toBeGreaterThanOrEqual(minimum)
    expect.soft(target.owners, `${target.name}: target at all four edges`).toEqual(Array(4).fill(target.name))
    if (coarse) await page.touchscreen.tap(target.x, target.facingY)
    else await page.mouse.click(target.x, target.facingY)
    await expect.soft(page.getByTestId('picked-action'), `input at the facing edge goes to ${target.name}`).toHaveText(target.name)
  }
}

async function shot(page: Page, info: TestInfo, file: string) {
  if (process.env.SYSTEM_LINE_SHOTS) {
    await page.screenshot({ path: join(process.env.SYSTEM_LINE_SHOTS, `${info.project.name}-${file}.png`), fullPage: true, animations: 'disabled' })
  }
}

for (const { width, height, touch } of cases) {
  const viewport = `${width}-${touch ? 'touch' : 'mouse'}`
  test.describe(`System line layout at ${viewport}`, () => {
    test.use({
      viewport: { width, height },
      hasTouch: touch,
      // Chromium's mobile mode enables its coarse-pointer media query; Firefox
      // rejects mobile mode but can still run the CSS-width layout assertions.
      isMobile: async ({ browserName }, use) => { await use(touch && browserName !== 'firefox') },
    })
    test.beforeEach(async ({ page, browserName }) => {
      await page.emulateMedia({ reducedMotion: 'reduce' })
      const coarse = await page.evaluate(() => matchMedia('(pointer: coarse)').matches)
      // Firefox cannot use isMobile. Keep its touch cases when hasTouch alone
      // exposes a coarse pointer; never count a fine-pointer run as touch proof.
      test.skip(browserName === 'firefox' && touch && !coarse,
        'Firefox cannot emulate isMobile, and hasTouch alone did not expose a coarse pointer')
      expect(coarse, `requested pointer at ${viewport}`).toBe(touch)
    })

    test('sign hangs beside the text and the action flows after the last word', async ({ page }, info) => {
      await page.goto(story('layout'))
      expect(await page.evaluate(() => window.innerWidth), 'story uses the requested CSS width').toBe(width)
      await expect(page.getByTestId('layout-5-action')).toBeVisible()
      await page.evaluate(() => document.fonts.ready)
      await shot(page, info, `layout-${viewport}`)
      const plain = await geometry(page.getByTestId('layout-2-plain'), '[data-testid="layout-2-plain-text"]')
      const plainPitch = plain.rows[1].top - plain.rows[0].top
      for (const count of [1, 2, 5]) {
        for (const withAction of [false, true]) {
          const id = `layout-${count}-${withAction ? 'action' : 'plain'}`
          const line = page.getByTestId(id)
          const g = await geometry(line, `[data-testid="${id}-text"]`)
          expect.soft(g.rows, `${id}: fixture text occupies exactly ${count} rows`).toHaveLength(count)
          await expect.soft(line.getByRole('button', { name: 'Switch model' })).toHaveCount(withAction ? 1 : 0)
          checkGeometry(id, g)
          checkRhythm(id, g, plainPitch)
        }
      }
      for (const id of ['natural-wrap', 'long-word']) {
        const g = await geometry(page.getByTestId(id), `[data-testid="${id}-text"]`)
        expect.soft(g.rows.length, `${id}: the text wraps without manual breaks`).toBeGreaterThan(1)
        checkGeometry(id, g)
        checkRhythm(id, g)
      }
      const link = page.getByRole('link', { name: 'Open settings' })
      await expect(link).toHaveAttribute('href', '#settings')
      await page.getByTestId('layout-5-action').getByRole('button').focus()
      await page.keyboard.press('Tab')
      await expect(page.getByRole('button', { name: 'Generate again' })).toBeFocused()
      await expect(page.getByRole('tooltip')).toHaveText('This may repeat work from the previous answer.')
      await shot(page, info, `tooltip-${viewport}`)
    })

    test('a control alone on the next row keeps normal spacing and adjacent actions own their tap areas', async ({ page, browserName }, info) => {
      await page.goto(story('rhythm'))
      expect(await page.evaluate(() => window.innerWidth)).toBe(width)
      await expect(page.getByTestId('picked-action')).toHaveText('None')
      await page.evaluate(() => document.fonts.ready)
      await useApplicationHitAreas(page)
      const wrap = await geometry(page.getByTestId('wrap-action'))
      expect.soft(wrap.rows, 'wrap fixture has two text rows before the action').toHaveLength(2)
      expect.soft(wrap.action?.top, 'wrap fixture places the link on its own row').toBeGreaterThan(wrap.rows.at(-1)!.bottom - rounding)
      checkGeometry('wrap-action', wrap)
      checkRhythm('wrap-action', wrap)
      const coarse = await page.evaluate(() => matchMedia('(pointer: coarse)').matches)
      if (browserName === 'chromium') expect(coarse, `requested pointer at ${viewport}`).toBe(touch)
      await shot(page, info, `rhythm-${viewport}`)
      await checkHitOwnership(page, coarse, viewport)
    })

    test('callers keep their controls, live text and disclosures in the same flow', async ({ page, browserName }, info) => {
      // App CSS locks body scrolling; give the stacked fixture enough height
      // to capture all callers even with both disclosures open on a phone.
      if (width < 768) await page.setViewportSize({ width, height: 1280 })
      await page.goto(story('callers'))
      expect(await page.evaluate(() => window.innerWidth), 'story uses the requested CSS width').toBe(width)
      const connection = page.getByTestId('connection-status-line')
      const limit = page.getByTestId('rate-limit-line')
      const retry = page.getByTestId('provider-retry-indicator')
      const helper = page.getByTestId('helper-event-line')
      const goal = page.getByTestId('goal-outcome-line')
      await expect(connection.getByRole('button', { name: 'Try again' })).toBeVisible()
      await expect(limit).toContainText(/Retry in \d+m? ?\d*s/)
      await expect(limit.getByRole('status')).not.toContainText('Retry in')
      await expect(retry).toContainText('Retrying automatically')
      await page.evaluate(() => document.fonts.ready)
      await shot(page, info, `callers-closed-${viewport}`)
      const headline = page.getByTestId('helper-event-system-line')
      const closed = await headline.locator('span:not(.sr-only)').evaluate((span) => ({
        ellipsis: getComputedStyle(span).textOverflow,
        clipped: span.scrollWidth > span.clientWidth,
      }))
      expect.soft(closed, 'closed helper shows only the first row with an ellipsis').toEqual({ ellipsis: 'ellipsis', clipped: true })
      for (const disclosure of [helper, goal]) {
        const summary = disclosure.locator('summary')
        await summary.focus()
        await summary.press('Enter')
        await expect(disclosure).toHaveJSProperty('open', true)
      }
      await shot(page, info, `callers-open-${viewport}`)
      await useApplicationHitAreas(page)
      const dismiss = page.getByTestId('rate-limit-indicator').getByRole('button', { name: 'Dismiss rate limit notice' })
      await expect(dismiss).toBeVisible()
      const { coarse, hits } = await dismiss.evaluate((el) => {
        const coarse = matchMedia('(pointer: coarse)').matches
        const { x, y, width, height } = el.getBoundingClientRect()
        const dx = x + width / 2
        const dy = y + height / 2
        // Probe one CSS pixel inside the 44px touch or 24px pointer target.
        // Unlike a border-box measurement, this includes the kit's hit area.
        const half = coarse ? 21 : 11
        const hits = [[dx - half, dy], [dx + half, dy], [dx, dy - half], [dx, dy + half]]
          .map(([px, py]) => el.contains(document.elementFromPoint(px, py)))
        return { coarse, hits }
      })
      if (browserName === 'chromium') expect.soft(coarse, `requested pointer at ${viewport}`).toBe(touch)
      expect.soft(hits, 'dismiss is hittable at all four edges of the minimum target').toEqual([true, true, true, true])
      for (const id of ['rate-limit-line', 'connection-status-line', 'provider-retry-indicator', 'delegation-event-line', 'helper-event-system-line', 'goal-outcome-headline', 'system-line', 'room-working-line-mia', 'room-working-line-jim']) {
        const g = await geometry(page.getByTestId(id))
        if (id === 'rate-limit-line') g.action = await dismiss.evaluate((el) => el.getBoundingClientRect().toJSON() as DOMRect)
        if (id === 'helper-event-system-line') expect.soft(g.rows.length, 'open helper wraps its full text').toBeGreaterThan(1)
        checkGeometry(id, g)
        checkRhythm(id, g)
      }
      await dismiss.focus()
      await page.keyboard.press('Enter')
      await expect(page.getByTestId('rate-limit-indicator')).toHaveCount(0)
    })
  })
}
