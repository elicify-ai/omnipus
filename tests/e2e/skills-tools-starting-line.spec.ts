// #2338: the starting line of a local server at 375 px, group closed and open.
// The existing tests/e2e/fixtures/skills-tools-native.ts starts a slow program
// without a new fixture: a stdio MCP server's command is run by the gateway.
// Private native gateway, its one login cookie jar, a real local program that
// runs 6 s and exits; no REST success interception and no product CSS injection.
import { expect, type Browser, type Locator, type Page, type TestInfo } from '@playwright/test'
import type { McpServerCreate } from '../../src/lib/api/generated/openapi-types'
import * as wire from '../../src/lib/api/generated/schemas'
import { test, nativeWrite, openPage, type SkillsToolsNative } from './fixtures/skills-tools-native'

test.describe.configure({ retries: 0 })
test.setTimeout(120_000)

const WIDTH = 375
const SERVICE = 'slow-starter'
const STARTING = 'Starting. The first download can take up to 2 minutes.'
const EPSILON = 0.5 // CSS subpixel rounding only, not a layout tolerance.
// A real program that starts slowly: 6 s, then exits, so the Test request is
// held back long enough to see the line and measure the header around it.
const SLOW_PROGRAM = { command: '/bin/sh', args: ['-c', 'sleep 6; exit 1'] } as const

async function usingWidth(browser: Browser, native: SkillsToolsNative, width: number, run: (page: Page) => Promise<void>) {
  const context = await browser.newContext({
    storageState: await native.gateway.browserStorageState(), viewport: { width, height: 900 },
    hasTouch: width < 768, isMobile: width < 768, locale: 'en-US', timezoneId: 'UTC', reducedMotion: 'reduce',
  })
  try { await run(await context.newPage()) } finally { await context.close() }
}

async function nothingOverflows(page: Page, width: number, serverId: string) {
  const measured = await page.evaluate((id) => {
    const group = document.querySelector(`[data-group-id="mcp:${id}"]`)
    if (!group) return { missing: true }
    const overflows: Array<{ where: string; scrollWidth: number; clientWidth: number }> = []
    let node: Element | null = group
    while (node && node !== document.documentElement) {
      if (getComputedStyle(node).overflowX !== 'visible') {
        const el = node as HTMLElement
        if (el.scrollWidth > el.clientWidth + 1) {
          overflows.push({ where: node.tagName, scrollWidth: el.scrollWidth, clientWidth: el.clientWidth })
        }
      }
      node = node.parentElement
    }
    return {
      missing: false, viewport: innerWidth, docScroll: document.documentElement.scrollWidth,
      groupRight: group.getBoundingClientRect().right, overflows,
    }
  }, serverId)
  if (measured.missing) throw new Error(`Instrument: no group rendered for ${serverId}`)
  expect(measured.viewport, 'the viewport is the required width').toBe(width)
  expect(measured.docScroll, `no sideways page scroll at ${width}px`).toBeLessThanOrEqual(width + EPSILON)
  expect(measured.groupRight, `the service group stays inside the ${width}px screen`).toBeLessThanOrEqual(width + EPSILON)
  expect(measured.overflows, `nothing around the service group overflows sideways at ${width}px`).toEqual([])
}

// The control's state is named by the row while the Test request runs, never
// guessed from a disabled attribute: Test and the open notice's Retry are
// locked then; switch, Edit and Remove stay enabled.
type LockState = 'enabled' | 'locked'

async function inReach(locator: Locator, width: number, label: string, state: LockState) {
  await expect(locator, `${label}: visible`).toBeVisible()
  await locator.scrollIntoViewIfNeeded()
  const box = await locator.boundingBox()
  expect(box, `${label}: rendered box`).not.toBeNull()
  expect(box!.x, `${label}: left edge on screen`).toBeGreaterThanOrEqual(-EPSILON)
  expect(box!.x + box!.width, `${label}: right edge on screen`).toBeLessThanOrEqual(width + EPSILON)
  const disabled = await locator.isDisabled()
  expect(disabled, `${label}: ${state} while the Test request runs`).toBe(state === 'locked')
  const owns = await locator.evaluate((element, locked) => {
    const rect = element.getBoundingClientRect()
    const hit = document.elementFromPoint((rect.left + rect.right) / 2, (rect.top + rect.bottom) / 2)
    if (hit === null) return false
    // An enabled control owns its centre exactly as before.
    if (hit === element || element.contains(hit)) return true
    // A disabled control carries pointer-events: none (src/components/ui/button.tsx
    // `disabled:pointer-events-none`), so the hit lands on an ancestor around it.
    // Only an element that CONTAINS the locked control may pass; the line, a toast
    // or another button at that point covers it and stays red.
    return locked && hit.contains(element)
  }, state === 'locked')
  expect(owns, `${label}: its centre reaches the control`).toBe(true)
}

async function observeStartingLine(page: Page, phase: string, width: number, open: boolean, info: TestInfo) {
  const panel = page.getByRole('tabpanel')
  const group = panel.locator(`[data-group-id="mcp:${SERVICE}"]`)
  const header = group.locator('[data-group-header]')
  const line = page.getByTestId(`service-starting-${SERVICE}`)
  const testButton = group.getByRole('button', { name: `Test ${SERVICE}`, exact: true })

  await expect(header, `${phase}: group state`).toHaveAttribute('aria-expanded', open ? 'true' : 'false')
  await expect(testButton, `${phase}: Test is ready`).toBeEnabled()
  await testButton.click()

  await expect(line, `${phase}: point 3 the starting line is visible while Test is held back`).toBeVisible({ timeout: 4000 })
  await expect(line, `${phase}: point 1 the exact starting sentence`).toHaveText(STARTING)
  await expect(page.getByRole('status').filter({ hasText: STARTING }),
    `${phase}: point 4 read out once as role status`).toHaveCount(1)

  const lineBox = await line.boundingBox()
  expect(lineBox, `${phase}: starting line box`).not.toBeNull()
  expect(lineBox!.x, `${phase}: line left edge on screen`).toBeGreaterThanOrEqual(-EPSILON)
  expect(lineBox!.x + lineBox!.width, `${phase}: line right edge on screen`).toBeLessThanOrEqual(width + EPSILON)
  expect(await line.evaluate((element) => element.scrollWidth <= element.clientWidth + 1),
    `${phase}: the starting sentence is not clipped sideways`).toBe(true)

  await nothingOverflows(page, width, SERVICE)
  const controls: Array<[string, Locator, LockState]> = [
    ['switch', group.getByRole('switch', { name: `${SERVICE} on`, exact: true }), 'enabled'],
    ['Test', testButton, 'locked'],
    ['Edit', group.getByRole('button', { name: `Edit ${SERVICE}`, exact: true }), 'enabled'],
    ['Remove', group.getByRole('button', { name: `Remove ${SERVICE}`, exact: true }), 'enabled'],
  ]
  for (const [name, control, state] of controls) await inReach(control, width, `${phase} ${name}`, state)
  // Every visible button of the group (an open group also draws its notice actions).
  // The lock branch applies only to controls named here: the header Test and the
  // notice's Retry are locked while the Test request runs; every other control
  // (switch, Edit, Remove, notice Edit) must be enabled.
  for (const control of await group.locator('button, [role="switch"]').all()) {
    if (!(await control.isVisible())) continue
    const name = await control.evaluate((el) =>
      (el.getAttribute('aria-label') ?? el.textContent ?? '').replace(/\s+/g, ' ').trim())
    const state: LockState = name === `Test ${SERVICE}` || name === 'Retry' ? 'locked' : 'enabled'
    await inReach(control, width, `${phase} group control "${name}"`, state)
  }
  await nothingOverflows(page, width, SERVICE)
  const boxes = await Promise.all(controls.map(async ([name, control]) => [name, await control.boundingBox()] as const))
  await info.attach(`starting-line-${open ? 'open' : 'closed'}`, {
    contentType: 'application/json',
    body: Buffer.from(JSON.stringify({ phase, open, width, lineBox, controls: boxes })),
  })

  // Point 4: the line goes as soon as the answer is there.
  await expect(line, `${phase}: point 4 the line goes when the answer arrives`).toHaveCount(0, { timeout: 20_000 })
  await nothingOverflows(page, width, SERVICE)
}

test('point 3 at 375 px: the starting line is visible with the group closed and open, nothing overflows and no button leaves reach', async ({ browser, native }, info) => {
  const request: McpServerCreate = {
    name: SERVICE, transport: 'stdio', command: SLOW_PROGRAM.command, args: [...SLOW_PROGRAM.args],
  }
  const server = await nativeWrite(native, 'POST', '/api/v1/mcp-servers', request, wire.McpServer)
  expect(server.id, 'the slow program is configured as a self-started service').toBe(SERVICE)

  await usingWidth(browser, native, WIDTH, async (page) => {
    await openPage(page, native, 'External tools')
    const group = page.getByRole('tabpanel').locator(`[data-group-id="mcp:${SERVICE}"]`)
    const header = group.locator('[data-group-header]')

    await observeStartingLine(page, 'group closed', WIDTH, false, info)
    // Let the failure toast clear so it cannot cover a control in the next measurement.
    // It is the alert about this service; scoping to its text keeps any other alert
    // on the page (an open group's error notice is role="alert" too) out of the count.
    const toast = page.getByRole('alert').filter({ hasText: SERVICE })
    await expect(toast, 'the first failed Test shows its error toast').toHaveCount(1, { timeout: 5000 })
    await expect(toast, 'the toast is gone before the next click').toHaveCount(0, { timeout: 10_000 })

    await expect(header).toHaveAttribute('aria-expanded', 'false')
    await header.click()
    await expect(header).toHaveAttribute('aria-expanded', 'true')
    await observeStartingLine(page, 'group open', WIDTH, true, info)
  })
})
