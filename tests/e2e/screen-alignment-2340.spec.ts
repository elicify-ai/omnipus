// #2340 R1/R3/R4/R5/R6: real rendered geometry, never screenshot comparison.
// Neighbour convention: a private native gateway, its one login cookie jar and
// scripted external edges. No REST interception, paid turn or product CSS injection.
// CI assignment: ui-chat-links (same native/render character as skills-tools).
// Add this filename once to tests/e2e/shards.json; e2e-shards.sh rejects omissions.
// Browser execution, GREEN and mutation evidence are not claimed by this RED pack.
import fs from 'node:fs'
import path from 'node:path'
import { expect, type Browser, type Locator, type Page, type TestInfo } from '@playwright/test'
import type { PermissionSettingsPatch } from '../../src/lib/api/generated/openapi-types'
import * as wire from '../../src/lib/api/generated/schemas'
import {
  test, disclose, github, localSkill, nativeWrite, openPage, skillsToolsTab, workspaceFor,
  type SkillsToolsNative,
} from './fixtures/skills-tools-native'

test.describe.configure({ retries: 0 })
test.setTimeout(240_000)
const DESKTOP = { width: 1440, height: 900 } // brief §28
const PHONE = { width: 390, height: 844 } // R5 / spec S-68
const EPSILON = 0.5 // CSS subpixel rounding only, not a layout tolerance.
const PROSE = ('Read the permission before using this tool. Review the requested work and keep the result with your notes. ').repeat(8).trim()
// R1 says "near" 65–75 characters. Word wrapping may end a line one word
// early/late; this fixture's longest word bounds that explicit allowance.
const WORD = Math.max(...PROSE.split(/\s+/).map((word) => word.length))

async function usingPage(browser: Browser, native: SkillsToolsNative, viewport: typeof DESKTOP, run: (page: Page) => Promise<void>) {
  // The neighbour's native page fixture fixes its viewport and has no touch
  // option. Create an owned context from the SAME cookie jar; never log in twice.
  const context = await browser.newContext({
    storageState: await native.gateway.browserStorageState(), viewport,
    hasTouch: true, isMobile: viewport.width === PHONE.width, locale: 'en-US', timezoneId: 'UTC',
  })
  try {
    const page = await context.newPage()
    await run(page)
  } finally { await context.close() }
}
async function settled(page: Page) {
  await page.evaluate(async () => { await document.fonts.ready })
}
async function touchReceipt(page: Page) {
  expect(await page.evaluate(() => ({ coarse: matchMedia('(pointer: coarse)').matches, touch: navigator.maxTouchPoints > 0 })),
    'instrument: resizing alone is not touch emulation').toEqual({ coarse: true, touch: true })
}
async function attach(info: TestInfo, name: string, value: unknown) {
  await info.attach(name, { contentType: 'application/json', body: Buffer.from(JSON.stringify(value, null, 2)) })
}
async function box(locator: Locator) {
  await expect(locator).toBeVisible()
  return locator.evaluate((element) => {
    const r = element.getBoundingClientRect()
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }
  })
}

// Each glyph gets a real Range rectangle; DOM text alone cannot reveal an
// ellipsis, line clamp, dash split or painted text outside a shrunken flex item.
async function textGeometry(locator: Locator, substring?: string) {
  return locator.evaluate((element, substring) => {
    const text = element.textContent ?? ''
    const start = substring === undefined ? 0 : text.indexOf(substring)
    if (start < 0) throw new Error(`Instrument: rendered text is missing ${substring}`)
    const end = substring === undefined ? text.length : start + substring.length
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT)
    const glyphs: Array<{ char: string; top: number; left: number; right: number; bottom: number }> = []
    let node: Node | null, offset = 0
    while ((node = walker.nextNode())) {
      const value = node.textContent ?? ''
      // Text offsets include whitespace and inline descendants, even when a
      // collapsed character has no rectangle. Select the substring BEFORE layout.
      for (let i = Math.max(0, start - offset); i < Math.min(value.length, end - offset); i++) {
        const range = document.createRange()
        range.setStart(node, i); range.setEnd(node, i + 1)
        for (const rect of range.getClientRects()) if (rect.width > 0 && rect.height > 0) {
          glyphs.push({ char: value[i], top: rect.top, left: rect.left, right: rect.right, bottom: rect.bottom })
        }
      }
      offset += value.length
    }
    const bounds = element.getBoundingClientRect()
    const lines: Array<{ top: number; text: string }> = []
    for (const glyph of glyphs) {
      let line = lines.find((candidate) => Math.abs(candidate.top - glyph.top) < 0.5)
      if (!line) { line = { top: glyph.top, text: '' }; lines.push(line) }
      line.text += glyph.char
    }
    return {
      text: text.slice(start, end), glyphs, lines,
      bounds: { left: bounds.left, right: bounds.right, top: bounds.top, bottom: bounds.bottom },
      clientWidth: element.clientWidth, scrollWidth: element.scrollWidth,
      overflow: getComputedStyle(element).overflow, textOverflow: getComputedStyle(element).textOverflow,
    }
  }, substring)
}
async function fullyPainted(locator: Locator, label: string, substring?: string) {
  const measured = await textGeometry(locator, substring)
  expect(measured.glyphs.length, `${label}: nonempty rendered text is required`).toBeGreaterThan(0)
  const outside = measured.glyphs.filter((glyph) => glyph.char.trim() && (
    glyph.left < measured.bounds.left - EPSILON || glyph.right > measured.bounds.right + EPSILON ||
    glyph.top < measured.bounds.top - EPSILON || glyph.bottom > measured.bounds.bottom + EPSILON
  ))
  expect(outside, `${label}: every glyph fits its rendered box, not merely its DOM/accessibility name`).toEqual([])
  return measured
}
async function noSidewaysScroll(page: Page, width = PHONE.width) {
  expect(await page.evaluate(() => ({ viewport: innerWidth, scroll: document.documentElement.scrollWidth })),
    `R6: no whole-page horizontal scrolling at ${width}px`).toEqual({ viewport: width, scroll: width })
}
async function contentBox(page: Page) {
  return page.getByRole('heading', { name: 'Skills & Tools', exact: true }).evaluate((heading) => {
    let root = heading.parentElement
    while (root && !root.querySelector('[role="tablist"]')) root = root.parentElement
    if (!root) throw new Error('BLOCKED: Skills & Tools content wrapper is missing — #2340 R1/R5')
    const r = root.getBoundingClientRect()
    return { left: r.left, right: r.right, width: r.width }
  })
}
async function seedProse(native: SkillsToolsNative) {
  // Given inputs in the PRIVATE app data folder, not a working-tree change.
  await localSkill(native, 'alignment-reading-probe', 'research')
  await localSkill(native, 'alignment-short-probe', 'research')
  fs.writeFileSync(path.join(native.gateway.homeDir, 'skills/alignment-reading-probe/SKILL.md'),
    `---\nname: alignment-reading-probe\ndescription: ${PROSE}\n---\n\nLocal layout fixture.\n`)
  const patch: PermissionSettingsPatch = {
    skill_policies: { 'alignment-reading-probe': 'ask', 'alignment-short-probe': 'ask' },
  }
  await nativeWrite(native, 'PATCH', '/api/v1/security/permissions', patch, wire.PermissionSettings)
}

// Effective touch regions include the design system's shared ::before hit
// expander. A small visual switch track is NOT automatically a small control.
async function touchTargets(scope: Locator) {
  const controls = scope.locator('button, input:not([type="hidden"]), select, textarea, a[href]')
  const observations: unknown[] = []
  let visible = 0
  for (const control of await controls.all()) {
    if (!await control.isVisible()) continue
    visible++
    await control.scrollIntoViewIfNeeded()
    const target = await control.evaluate((element) => {
      const rect = element.getBoundingClientRect()
      let hit = { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom, width: rect.width, height: rect.height }
      const before = getComputedStyle(element, '::before')
      const offset = (value: string, size: number) => value.endsWith('%') ? Number.parseFloat(value) * size / 100 : Number.parseFloat(value)
      if (before.content !== 'none' && before.content !== 'normal' && before.position === 'absolute' && before.pointerEvents !== 'none') {
        const width = Number.parseFloat(before.width), height = Number.parseFloat(before.height)
        const left = offset(before.left, rect.width), top = offset(before.top, rect.height)
        const transform = new DOMMatrixReadOnly(before.transform === 'none' ? undefined : before.transform)
        if ([width, height, left, top].every(Number.isFinite)) {
          // Absolute offsets start at the padding box, inside the border.
          const border = getComputedStyle(element)
          const x = rect.left + Number.parseFloat(border.borderLeftWidth) + left + transform.e
          const y = rect.top + Number.parseFloat(border.borderTopWidth) + top + transform.f
          hit = { left: Math.min(rect.left, x), right: Math.max(rect.right, x + width),
            top: Math.min(rect.top, y), bottom: Math.max(rect.bottom, y + height),
            width: Math.max(rect.right, x + width) - Math.min(rect.left, x),
            height: Math.max(rect.bottom, y + height) - Math.min(rect.top, y) }
        }
      }
      // Square-box corners can lie outside the button's rounded shape.
      // Keep center and edge-midpoint probes: rounding must not hide a sibling
      // stealing even a narrow strip of the effective touch region.
      const cx = (hit.left + hit.right) / 2, cy = (hit.top + hit.bottom) / 2
      const style = getComputedStyle(element)
      const radius = (value: string) => {
        const [x, y = x] = value.split(/\s+/)
        return { x: Math.min(hit.width / 2, Math.max(1, offset(x, rect.width))),
          y: Math.min(hit.height / 2, Math.max(1, offset(y, rect.height))) }
      }
      const tl = radius(style.borderTopLeftRadius), tr = radius(style.borderTopRightRadius)
      const bl = radius(style.borderBottomLeftRadius), br = radius(style.borderBottomRightRadius)
      const points = [
        { x: cx, y: cy },
        { x: hit.left + 1, y: cy }, { x: hit.right - 1, y: cy },
        { x: cx, y: hit.top + 1 }, { x: cx, y: hit.bottom - 1 },
        { x: hit.left + tl.x, y: hit.top + tl.y }, { x: hit.right - tr.x, y: hit.top + tr.y },
        { x: hit.left + bl.x, y: hit.bottom - bl.y }, { x: hit.right - br.x, y: hit.bottom - br.y },
      ]
      const owns = points.map(({ x, y }) => {
        const node = document.elementFromPoint(x, y)
        return node !== null && (node === element || element.contains(node))
      })
      return { name: element.getAttribute('aria-label') ?? element.textContent?.trim() ?? element.tagName,
        disabled: element.matches(':disabled'), hit, points, owns }
    })
    observations.push(target)
    expect(target.hit.width, `R6 ${target.name}: effective touch width`).toBeGreaterThanOrEqual(44 - EPSILON)
    expect(target.hit.height, `R6 ${target.name}: effective touch height`).toBeGreaterThanOrEqual(44 - EPSILON)
    if (!target.disabled) expect(target.owns, `R6 ${target.name}: center, edges and rounded corners are reachable and not covered by another control`).toEqual([true, true, true, true, true, true, true, true, true])
  }
  expect(visible, 'instrument: at least one real control was measured').toBeGreaterThan(0)
  return observations
}

for (const viewport of [DESKTOP, PHONE, ...[320, 375, 768].map((width) => ({ width, height: PHONE.height }))]) {
  test(`R1/R5: Skills & Tools wrapper and tab content match the reference at ${viewport.width}px`, async ({ browser, native }, info) => {
    await usingPage(browser, native, viewport, async (page) => {
      await openPage(page, native)
      await settled(page); await touchReceipt(page)
      const outer = await contentBox(page)
      const tabs = await box(page.getByRole('tabpanel'))
      await attach(info, 'content-geometry', { outer, tabs, viewport })
      // Wireframe .st-wrap is a border-box 1080px cap including 24px gutters.
      expect(outer.width, 'R1: Skills content stops at the documented 1080px wrapper cap')
        .toBeCloseTo(Math.min(viewport.width, 1080), 0)
      const margin = viewport.width >= 768 ? 24 : 16
      expect(tabs.left - outer.left, 'R5: reference left content gutter').toBeCloseTo(margin, 0)
      expect(outer.right - tabs.right, 'R5: reference right content gutter').toBeCloseTo(margin, 0)
      await noSidewaysScroll(page, viewport.width)
    })
  })
}

test('R1: long desktop prose has a readable rendered measure and permission choices stay aligned', async ({ browser, native }, info) => {
  await seedProse(native)
  await usingPage(browser, native, DESKTOP, async (page) => {
    await openPage(page, native)
    await disclose(page, /^Research(?:\s|\d|$)/i)
    await settled(page)
    const long = page.getByTestId('skill-row-alignment-reading-probe')
    const short = page.getByTestId('skill-row-alignment-short-probe')
    const paragraph = long.getByText(PROSE, { exact: true })
    await expect(paragraph).toHaveText(PROSE)
    const geometry = await fullyPainted(paragraph, 'R1 long prose')
    const lengths = geometry.lines.map((line) => line.text.trim().length)
    const choices = long.getByRole('group', { name: 'Permission for alignment-reading-probe' })
    const longControls = await box(choices)
    const shortControls = await box(short.getByRole('group', { name: 'Permission for alignment-short-probe' }))
    await attach(info, 'prose-lines-and-permissions', { geometry, lengths, longControls, shortControls, wordBoundaryAllowance: WORD })
    expect(lengths.length, 'R1: long prose wraps instead of extending across the desktop row').toBeGreaterThan(2)
    expect(Math.max(...lengths), 'R1: near 65–75 characters per line, allowing one word at a wrap').toBeLessThanOrEqual(75 + WORD)
    expect(Math.max(...lengths), 'R1: desktop prose is not needlessly squeezed below its readable measure').toBeGreaterThanOrEqual(65 - WORD)
    expect(longControls.right - shortControls.right, 'R1: long text does not displace the permission column').toBeCloseTo(0, 0)
    expect(geometry.bounds.right, 'R1: prose and permission controls never overlap').toBeLessThanOrEqual(longControls.left + EPSILON)
    await expect(choices.getByRole('button')).toHaveText(['Allow', 'Ask', 'Deny'])
    for (const word of ['Allow', 'Ask', 'Deny']) await fullyPainted(choices.getByRole('button', { name: word, exact: true }), `R1 ${word}`)
  })
})

test('R3: --sandbox is a single rendered line across phone and desktop wrap boundaries', async ({ browser, native }, info) => {
  // 320 is the supported reflow minimum; 389/390/391 straddle the brief's phone
  // width, and 759/760/761 straddle the reference's narrow-layout breakpoint.
  const receipts: unknown[] = []
  for (const width of [320, 389, 390, 391, 759, 760, 761, 1440]) {
    await usingPage(browser, native, { width, height: PHONE.height }, async (page) => {
      await page.goto(`${native.gateway.baseURL}/#/settings?tab=sandbox`)
      await expect(page.getByRole('heading', { name: 'Sandbox & network', exact: true })).toBeVisible()
      // GatewayProcess starts with --sandbox=off, a real operator override.
      const reason = page.locator('#settings-content p').filter({ hasText: 'Omnipus was started with --sandbox=off.' })
      await expect(reason, 'instrument: the real startup override is visible').toHaveCount(1)
      await settled(page)
      const measured = await fullyPainted(reason, `R3 startup flag at ${width}px`, '--sandbox')
      expect(measured.text, 'instrument: measure only the actual flag inside the paragraph').toBe('--sandbox')
      const chars = measured.glyphs
      expect(chars.map((glyph) => glyph.char).join('')).toBe('--sandbox')
      const tops = chars.map((glyph) => glyph.top)
      expect(Math.max(...tops) - Math.min(...tops), `R3: --sandbox never splits into two lines at ${width}px`).toBeLessThanOrEqual(EPSILON)
      if (width === 320) await noSidewaysScroll(page, width)
      receipts.push({ width, flag: chars })
    })
  }
  await attach(info, 'sandbox-flag-lines', receipts)
})

for (const viewport of [DESKTOP, PHONE]) {
  test(`R4: full Calendar period remains painted with touch toolbar controls at ${viewport.width}px`, async ({ browser, native }, info) => {
    const workspace = await workspaceFor(native, 'mia')
    await usingPage(browser, native, viewport, async (page) => {
      const at = Date.UTC(2026, 11, 24, 12)
      await page.goto(`${native.gateway.baseURL}/#/workspaces/${workspace.id}/calendar?at=${at}`)
      const toolbar = page.getByTestId('calendar-toolbar')
      await expect(toolbar).toBeVisible()
      await settled(page); await touchReceipt(page)
      const title = page.getByTestId('calendar-title')
      const receipts: unknown[] = []
      for (const [view, expected] of [
        ['Week', /Dec(?:ember)?\s+21\s*[–—-]\s*27,?\s+2026/],
        ['Month', /December\s+2026/],
        ['Day', /Dec(?:ember)?\s+24,?\s+2026/],
      ] as const) {
        await toolbar.getByRole('button', { name: view, exact: true }).click()
        await expect(title, 'R4: complete selected date range, not a DOM-only short substitute').toHaveText(expected)
        const measured = await fullyPainted(title, `R4 ${view} date range`)
        const bounds = await box(toolbar)
        expect(measured.bounds.left).toBeGreaterThanOrEqual(bounds.left - EPSILON)
        expect(measured.bounds.right).toBeLessThanOrEqual(bounds.right + EPSILON)
        const targets = await touchTargets(toolbar)
        receipts.push({ view, measured, bounds, targets })
      }
      await attach(info, 'calendar-period-geometry', receipts)
    })
  })
}

test('CONTROL R4: next/previous still update the complete Calendar range across a year boundary', async ({ browser, native }, info) => {
  const workspace = await workspaceFor(native, 'mia')
  const at = Date.UTC(2026, 11, 24, 12) // Start within the week before the cross-year week.
  const priorWeek = /Dec(?:ember)?\s+21\s*[–—-]\s*27,?\s+2026/
  const workspaceURL = `${native.gateway.baseURL}/#/workspaces/${workspace.id}`
  const viewports = [PHONE, DESKTOP, { width: 320, height: PHONE.height },
    { width: 768, height: DESKTOP.height }, { width: 1280, height: DESKTOP.height }]
  const failures: Error[] = []
  for (const viewport of viewports) {
    for (const entry of ['date-link', 'docked'] as const) {
      const label = `R4 ${entry} ${viewport.width}px`
      await usingPage(browser, native, viewport, async (page) => {
        try {
          if (entry === 'date-link') {
            await page.goto(`${workspaceURL}/calendar?at=${at}`)
          } else {
            // Chat's panel deep link takes no date; control only the browser's clock.
            await page.clock.setFixedTime(at)
            await page.goto(`${workspaceURL}/chat?panel=calendar`)
            await expect(page).toHaveURL(`${workspaceURL}/chat?panel=calendar`)
          }
          const scope = entry === 'docked' ? page.getByRole('complementary', { name: 'Calendar', exact: true }) : page
          const toolbar = scope.getByTestId('calendar-toolbar'), title = scope.getByTestId('calendar-title')
          await expect(toolbar).toBeVisible()
          await touchReceipt(page)
          await expect(title).toHaveText(priorWeek)
          await toolbar.getByRole('button', { name: 'Go to next period', exact: true }).click()
          await expect(title).toHaveText(/Dec(?:ember)?\s+28,?\s+2026\s*[–—-]\s*Jan(?:uary)?\s+3,?\s+2027/)
          await settled(page)
          const measured = await textGeometry(title)
          const bounds = await box(toolbar)
          await attach(info, `${label} date geometry`, { measured, bounds })
          await fullyPainted(title, `${label}: complete year-crossing date`)
          expect(measured.glyphs.map(({ char }) => char).join('').replace(/\s/g, ''),
            `${label}: every date glyph has a nonzero rendered rectangle`).toBe(measured.text.replace(/\s/g, ''))
          const outside = [measured.bounds, ...measured.glyphs.filter(({ char }) => char.trim())].filter((rect) => (
            rect.left < bounds.left - EPSILON || rect.right > bounds.right + EPSILON ||
            rect.top < bounds.top - EPSILON || rect.bottom > bounds.bottom + EPSILON
          ))
          expect(outside, `${label}: the title and every date glyph stay inside the toolbar`).toEqual([])
          await toolbar.getByRole('button', { name: 'Go to previous period', exact: true }).click()
          await expect(title).toHaveText(priorWeek)
        } catch (error) {
          failures.push(new Error(`${label}: ${String(error)}`))
          await info.attach(`${label} failure`, { contentType: 'image/png', body: await page.screenshot() })
        }
      })
    }
  }
  // Visit every width even if one clips. The collected failures still fail the test.
  if (failures.length) throw new AggregateError(failures, failures.map((error) => error.message).join('\n'))
})

test('R5/R6: phone gutters, full labels and reachable 44px targets survive every Skills & Tools tab', async ({ browser, native }, info) => {
  await seedProse(native)
  await github(native)
  await usingPage(browser, native, PHONE, async (page) => {
    const receipts: unknown[] = []
    for (const tab of ['Skills', 'External tools', 'Omnipus tools'] as const) {
      await openPage(page, native, tab)
      await settled(page); await touchReceipt(page)
      await expect(skillsToolsTab(page, tab)).toHaveAttribute('aria-selected', 'true')
      const panel = page.getByRole('tabpanel')
      const initial = await box(panel)
      expect(initial.left, `R5 ${tab}: left margin`).toBeCloseTo(16, 0)
      expect(PHONE.width - initial.right, `R5 ${tab}: right margin`).toBeCloseTo(16, 0)
      for (const button of await panel.locator('[data-group-header]').all()) {
        if (await button.getAttribute('aria-expanded') === 'false') await button.click()
      }
      const rows = panel.getByTestId(/^(skill|tool)-row-/)
      expect(await rows.count(), `instrument: ${tab} has real expanded rows, not an empty viewport`).toBeGreaterThan(0)
      for (const row of await rows.all()) {
        const bounds = await box(row)
        expect(bounds.left).toBeGreaterThanOrEqual(16 - EPSILON)
        expect(bounds.right).toBeLessThanOrEqual(PHONE.width - 16 + EPSILON)
      }
      await noSidewaysScroll(page)
      const targets = await touchTargets(panel)
      receipts.push({ tab, initial, targets })
    }
    await attach(info, 'phone-tab-gutters-and-targets', receipts)
  })
})

test('CONTROL R5: desktop keeps its unchanged 24px inner gutters independently of the wrapper cap', async ({ browser, native }, info) => {
  await usingPage(browser, native, DESKTOP, async (page) => {
    await openPage(page, native)
    await settled(page)
    const outer = await contentBox(page)
    const tabs = await box(page.getByRole('tabpanel'))
    // The supplied reference retains 24px desktop padding. Unlike the new
    // phone gutters or the cap, this invariant must hold on both versions.
    expect(tabs.left - outer.left, 'CONTROL R5: unchanged desktop left gutter').toBeCloseTo(24, 0)
    expect(outer.right - tabs.right, 'CONTROL R5: unchanged desktop right gutter').toBeCloseTo(24, 0)
    await attach(info, 'unchanged-desktop-gutters', { outer, tabs })
  })
})

for (const viewport of [DESKTOP, PHONE]) {
  test(`CONTROL R6: unrelated Settings, Library, Team and Tasks keep their width and margins at ${viewport.width}px`, async ({ browser, native }, info) => {
    // Characterization controls, not new design requirements. These fixed
    // unaffected-page measurements come from the supplied original evidence:
    // Settings 896px outer/16px inner gutters, Library 8px, expanded Team/Tasks
    // full-width. The Skills 1080 cap must not leak into their shared shell.
    const workspace = await workspaceFor(native, 'mia')
    await usingPage(browser, native, viewport, async (page) => {
      await page.goto(`${native.gateway.baseURL}/#/settings?tab=limits`)
      await expect(page.getByRole('heading', { name: 'Limits', exact: true })).toBeVisible()
      const settings = await page.locator('#settings-content').evaluate((element) => {
        let parent = element.parentElement
        while (parent && getComputedStyle(parent).maxWidth === 'none') parent = parent.parentElement
        if (!parent) throw new Error('BLOCKED: Settings reference-width wrapper is missing — #2340 R6 control')
        const r = parent.getBoundingClientRect(), style = getComputedStyle(parent)
        return { width: r.width, leftPadding: Number.parseFloat(style.paddingLeft), rightPadding: Number.parseFloat(style.paddingRight) }
      })
      expect(settings).toEqual({ width: viewport.width === DESKTOP.width ? 896 : PHONE.width, leftPadding: 16, rightPadding: 16 })
      await page.goto(`${native.gateway.baseURL}/#/library`)
      const library = await box(page.getByTestId('library-search-bar'))
      expect(library.left).toBeCloseTo(8, 0)
      expect(viewport.width - library.right).toBeCloseTo(8, 0)
      const panels: unknown[] = []
      for (const kind of ['team', 'tasks']) {
        await page.goto(`${native.gateway.baseURL}/#/panel/${kind}?workspace=${workspace.id}`)
        const panel = kind === 'team' ? page.getByTestId('team-panel-fullscreen') : page.getByTestId('fullscreen-panel')
        const bounds = await box(panel)
        expect(bounds.width, `R6 ${kind}: no inherited Skills maximum`).toBeCloseTo(viewport.width, 0)
        panels.push({ kind, bounds })
        if (viewport.width === PHONE.width) await noSidewaysScroll(page)
      }
      await attach(info, 'unaffected-page-characterization', { settings, library, panels, viewport })
    })
  })
}
