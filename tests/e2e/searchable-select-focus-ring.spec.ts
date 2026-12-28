/**
 * The search field inside the timezone picker (a long select that opens a
 * searchable popup) must show its whole focus ring. The central focus ring is
 * drawn outside the field's box, so a container that clips its children can
 * cut the top of the ring off. Geometry is measured in the real browser: the
 * ring band from the field's computed outline, tested against every clipping
 * ancestor and the viewport.
 *
 * A control field on the same screen (Display name) is measured the same way
 * and must pass, so a broken measurement is caught as well.
 */
import { expect, test, type Locator, type Page } from '@playwright/test'

const BASE_URL = process.env.OMNIPUS_URL || 'http://localhost:6060'

type ClipViolation = { selector: string; side: string; hiddenPx: number }

type RingReport = {
  focusVisible: boolean
  outlineStyle: string
  outlineWidth: number
  outlineOffset: number
  ring: { left: number; top: number; right: number; bottom: number }
  clippedBy: ClipViolation[]
  viewport: { left: number; top: number; right: number; bottom: number }
}

async function measureFocusRing(locator: Locator): Promise<RingReport> {
  return locator.evaluate((node) => {
    const el = node as HTMLElement
    const cs = getComputedStyle(el)
    const outlineStyle = cs.outlineStyle
    const outlineWidth = Number.parseFloat(cs.outlineWidth) || 0
    const outlineOffset = Number.parseFloat(cs.outlineOffset) || 0
    const rect = el.getBoundingClientRect()
    // The outline is drawn outside the border box, starting outlineOffset from
    // the edge and outlineWidth thick.
    const band = outlineOffset + outlineWidth
    const ring = {
      left: rect.left - band,
      top: rect.top - band,
      right: rect.right + band,
      bottom: rect.bottom + band,
    }
    const clippedBy: ClipViolation[] = []
    const describe = (n: Element) => {
      const e = n as HTMLElement
      const tag = e.tagName.toLowerCase()
      const cls =
        typeof e.className === 'string' && e.className
          ? '.' + e.className.trim().split(/\s+/).slice(0, 3).join('.')
          : ''
      const marker = e.getAttribute('data-testid') || e.getAttribute('role') || ''
      return `${tag}${cls}${marker ? `[${marker}]` : ''}`
    }
    const clipping = (v: string) =>
      v === 'hidden' || v === 'clip' || v === 'scroll' || v === 'auto'

    let anc: Element | null = el.parentElement
    while (anc) {
      const acs = getComputedStyle(anc)
      const ar = anc.getBoundingClientRect()
      const bl = Number.parseFloat(acs.borderLeftWidth) || 0
      const bt = Number.parseFloat(acs.borderTopWidth) || 0
      const br = Number.parseFloat(acs.borderRightWidth) || 0
      const bb = Number.parseFloat(acs.borderBottomWidth) || 0
      // Overflow clips at the ancestor's padding box (border box inset by its
      // border widths).
      const clip = {
        left: ar.left + bl,
        top: ar.top + bt,
        right: ar.right - br,
        bottom: ar.bottom - bb,
      }
      if (clipping(acs.overflowY)) {
        if (ring.top < clip.top)
          clippedBy.push({ selector: describe(anc), side: 'top', hiddenPx: clip.top - ring.top })
        if (ring.bottom > clip.bottom)
          clippedBy.push({
            selector: describe(anc),
            side: 'bottom',
            hiddenPx: ring.bottom - clip.bottom,
          })
      }
      if (clipping(acs.overflowX)) {
        if (ring.left < clip.left)
          clippedBy.push({ selector: describe(anc), side: 'left', hiddenPx: clip.left - ring.left })
        if (ring.right > clip.right)
          clippedBy.push({
            selector: describe(anc),
            side: 'right',
            hiddenPx: ring.right - clip.right,
          })
      }
      anc = anc.parentElement
    }

    const vw = window.innerWidth
    const vh = window.innerHeight
    if (ring.top < 0) clippedBy.push({ selector: 'viewport', side: 'top', hiddenPx: -ring.top })
    if (ring.bottom > vh)
      clippedBy.push({ selector: 'viewport', side: 'bottom', hiddenPx: ring.bottom - vh })
    if (ring.left < 0)
      clippedBy.push({ selector: 'viewport', side: 'left', hiddenPx: -ring.left })
    if (ring.right > vw)
      clippedBy.push({ selector: 'viewport', side: 'right', hiddenPx: ring.right - vw })

    return {
      focusVisible: el.matches(':focus-visible'),
      outlineStyle,
      outlineWidth,
      outlineOffset,
      ring,
      clippedBy,
      viewport: { left: 0, top: 0, right: vw, bottom: vh },
    }
  })
}

async function expectWholeRing(locator: Locator, label: string): Promise<void> {
  const report = await measureFocusRing(locator)
  expect(report.focusVisible, `${label}: the focused field matches :focus-visible`).toBe(true)
  expect(report.outlineStyle, `${label}: a focus ring is drawn`).not.toBe('none')
  expect(report.outlineWidth, `${label}: the focus ring is visible`).toBeGreaterThanOrEqual(1)
  expect(
    report.clippedBy,
    `${label}: the focus ring is cut off — ${JSON.stringify(report)}`,
  ).toEqual([])
}

async function openTimezoneSearch(page: Page): Promise<Locator> {
  await page.goto(`${BASE_URL}/#/profile`)
  await expect(page).toHaveURL(/\/profile/, { timeout: 10_000 })
  const trigger = page.getByRole('combobox', { name: 'Timezone' })
  await expect(trigger).toBeVisible({ timeout: 10_000 })
  await trigger.click()
  const search = page.locator('[cmdk-input]')
  await expect(search).toBeVisible({ timeout: 5_000 })
  return search
}

test.describe.configure({ retries: 0 })
test.setTimeout(120_000)

test('the search field of the timezone picker shows its whole focus ring', async ({ page }) => {
  const search = await openTimezoneSearch(page)
  await search.click()
  await expectWholeRing(search, 'timezone search field')
})

test('control: the display name field on the same screen shows its whole focus ring', async ({
  page,
}) => {
  await page.goto(`${BASE_URL}/#/profile`)
  await expect(page).toHaveURL(/\/profile/, { timeout: 10_000 })
  const nameField = page.locator('#pref-name')
  await expect(nameField).toBeVisible({ timeout: 10_000 })
  await nameField.click()
  await expectWholeRing(nameField, 'display name field')
})
