// Diagnostic only, commissioned by the lead 5 Dec 11:36Z. No changed selector.
import fs from 'node:fs'
import path from 'node:path'
import { expect } from '@playwright/test'
import { test, inventory, github, openPage } from '../../../e2e/fixtures/skills-tools-native.ts'

const OUT = '/workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-heading-diagnostic/results'
test.use({ storageState: { cookies: [], origins: [] } })
test.setTimeout(240_000) // Same effective timeout as skills-tools.spec.ts, not a widening.
test.describe.configure({ retries: 0 })

test('C diagnostic: unchanged openPage then default, root12 and root14 heading evidence', async ({ browser, native }, info) => {
  await inventory(native, [['f24-phone', 'tools']])
  await github(native)
  const context = await browser.newContext({
    storageState: await native.gateway.browserStorageState(),
    viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true,
  })
  const page = await context.newPage()
  const captures = []
  let originalStyle
  let openError
  async function capture(label) {
    const dom = await page.evaluate(() => {
      const describe = (element) => {
        const style = getComputedStyle(element)
        const rect = element.getBoundingClientRect()
        return {
          tag: element.tagName, id: element.id, role: element.getAttribute('role'),
          ariaHidden: element.getAttribute('aria-hidden'), hidden: element.hasAttribute('hidden'),
          inert: element.hasAttribute('inert'), ariaLabel: element.getAttribute('aria-label'),
          ariaLabelledBy: element.getAttribute('aria-labelledby'),
          display: style.display, visibility: style.visibility, contentVisibility: style.contentVisibility,
          rect: { x: rect.x, y: rect.y, width: rect.width, height: rect.height },
        }
      }
      return {
        url: location.href, width: innerWidth, height: innerHeight,
        coarse: matchMedia('(pointer: coarse)').matches, touch: navigator.maxTouchPoints,
        root: getComputedStyle(document.documentElement).fontSize,
        rootStyle: document.documentElement.getAttribute('style'),
        headings: [...document.querySelectorAll('h1, [role="heading"]')].map((element) => {
          const ancestors = []
          for (let parent = element.parentElement; parent; parent = parent.parentElement) ancestors.push(describe(parent))
          return { ...describe(element), outerHTML: element.outerHTML, text: element.textContent, ancestors }
        }),
      }
    })
    const visibleRoleCount = await page.getByRole('heading', { name: 'Skills & Tools', exact: true }).count()
    const includingHiddenRoleCount = await page.getByRole('heading', { name: 'Skills & Tools', exact: true, includeHidden: true }).count()
    const aria = await page.locator('body').ariaSnapshot()
    const value = { label, ...dom, visibleRoleCount, includingHiddenRoleCount }
    fs.writeFileSync(path.join(OUT, `${label}.dom.json`), JSON.stringify(value, null, 2) + '\n')
    fs.writeFileSync(path.join(OUT, `${label}.aria.yml`), aria + '\n')
    await info.attach(`${label}-dom`, { contentType: 'application/json', body: Buffer.from(JSON.stringify(value)) })
    await info.attach(`${label}-aria`, { contentType: 'text/plain', body: Buffer.from(aria) })
    await page.screenshot({ path: path.join(OUT, `${label}.png`), fullPage: true })
    captures.push({ label, root: value.root, url: value.url, headings: value.headings.length,
      visibleRoleCount, includingHiddenRoleCount })
    if (label === 'root-12' || label === 'root-14') {
      expect(value.root, 'requested diagnostic root size is actually applied').toBe(`${label.slice(5)}px`)
    }
    expect({ width: value.width, height: value.height, coarse: value.coarse, touch: value.touch > 0 },
      'diagnostic must use the actual commissioned touch phone').toEqual({ width: 390, height: 844, coarse: true, touch: true })
  }
  try {
    try { await openPage(page, native, 'External tools') }
    catch (error) { openError = error }
    originalStyle = await page.evaluate(() => document.documentElement.getAttribute('style'))
    await capture('default-root')
    for (const root of [12, 14]) {
      await page.evaluate((size) => document.documentElement.style.setProperty('--user-font-size', `${size}px`), root)
      await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))))
      await capture(`root-${root}`)
    }
    await page.evaluate((style) => {
      if (style === null) document.documentElement.removeAttribute('style')
      else document.documentElement.setAttribute('style', style)
    }, originalStyle)
    await capture('default-restored')
    fs.writeFileSync(path.join(OUT, 'diagnostic.json'), JSON.stringify({
      candidate: process.env.OMNIPUS_EXPECT_BUILD_SHA,
      originalOpenPage: openError ? { outcome: 'failed', message: String(openError) } : { outcome: 'passed' },
      captures, originalAssertionChanged: false, productPassClaimed: false,
    }, null, 2) + '\n')
    if (openError) throw openError // Preserve the actual unchanged assertion failure after evidence.
  } finally {
    await context.close()
  }
})
