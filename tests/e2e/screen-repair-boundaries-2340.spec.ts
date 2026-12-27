// Real native screens and scripted external edges. Bounds are the visible
// viewport requirements; no REST success interception or product CSS injection.
import fs from 'node:fs'
import path from 'node:path'
import { expect, type Browser, type Locator, type Page, type TestInfo } from '@playwright/test'
import type { AuditLogToggleRequest, McpServerCreate, TaskCreateRequest } from '../../src/lib/api/generated/openapi-types'
import * as wire from '../../src/lib/api/generated/schemas'
import { test, nativeGet, nativeWrite, openPage, responseFor, workspaceFor, type SkillsToolsNative } from './fixtures/skills-tools-native'

test.describe.configure({ retries: 0 })
test.setTimeout(120_000)
const LONG_TAG = 'a-rather-long-tag-for-the-customer-relationship-team'
const SERVICE = 'google-workspace-documents'
const STRICT = 'Strictest; some harmless text may be blocked.'
const EPSILON = 0.5 // CSS subpixel rounding only.

async function usingWidth(browser: Browser, native: SkillsToolsNative, width: number, run: (page: Page) => Promise<void>) {
  const context = await browser.newContext({
    storageState: await native.gateway.browserStorageState(), viewport: { width, height: 900 },
    hasTouch: width < 768, isMobile: width < 768, locale: 'en-US', timezoneId: 'UTC', reducedMotion: 'reduce',
  })
  try { await run(await context.newPage()) } finally { await context.close() }
}
async function record(info: TestInfo, name: string, value: unknown) {
  await info.attach(name, { contentType: 'application/json', body: Buffer.from(JSON.stringify(value)) })
}
async function noSidewaysScroll(page: Page, width: number) {
  expect(await page.evaluate(() => ({ viewport: innerWidth, scroll: document.documentElement.scrollWidth })),
    `no sideways scrolling at ${width}px`).toEqual({ viewport: width, scroll: width })
}
async function paintedText(page: Page, locator: Locator, label: string) {
  await expect(locator).toBeVisible()
  await page.evaluate(async () => { await document.fonts.ready })
  const measured = await locator.evaluate((element) => {
    const bounds = element.getBoundingClientRect()
    const walker = document.createTreeWalker(element, NodeFilter.SHOW_TEXT)
    const glyphs: Array<{ char: string; left: number; right: number; top: number; bottom: number }> = []
    let node: Node | null
    while ((node = walker.nextNode())) {
      const value = node.textContent ?? ''
      for (let i = 0; i < value.length; i++) {
        const range = document.createRange()
        range.setStart(node, i); range.setEnd(node, i + 1)
        for (const rect of range.getClientRects()) if (rect.width > 0 && rect.height > 0) {
          glyphs.push({ char: value[i], left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom })
        }
      }
    }
    return { text: element.textContent ?? '', glyphs, bounds: {
      left: bounds.left, right: bounds.right, top: bounds.top, bottom: bounds.bottom,
    } }
  })
  // Collapsed spaces at a line end need not have a painted rectangle.
  expect(measured.glyphs.map((glyph) => glyph.char).join('').replace(/\s/g, ''),
    `${label}: every non-whitespace character is painted`).toBe(measured.text.replace(/\s/g, ''))
  const outside = measured.glyphs.filter((glyph) => glyph.char.trim() && (
    glyph.left < measured.bounds.left - EPSILON || glyph.right > measured.bounds.right + EPSILON ||
    glyph.top < measured.bounds.top - EPSILON || glyph.bottom > measured.bounds.bottom + EPSILON
  ))
  expect(outside, `${label}: glyphs stay inside their own text box`).toEqual([])
  return measured
}
async function menuWithinScreen(page: Page, width: number, trigger: Locator, firstName: string, lastName: string) {
  await expect(trigger).toBeEnabled()
  await trigger.click()
  const menu = page.getByRole('menu')
  await expect(menu).toBeVisible()
  await expect.poll(() => menu.evaluate((element) => element.getBoundingClientRect().left),
    { message: 'filter menu left edge is inside the screen' }).toBeGreaterThanOrEqual(0)
  await expect.poll(() => menu.evaluate((element) => element.getBoundingClientRect().right),
    { message: 'filter menu keeps the required 8px right clearance' }).toBeLessThanOrEqual(width - 8)
  const items = menu.locator('[role="menuitem"], [role="menuitemcheckbox"]')
  await expect.poll(() => items.count(), { message: 'a real populated filter menu is measured' }).toBeGreaterThanOrEqual(2)
  const receipts = []
  for (const [which, item, name] of [
    ['first', items.first(), firstName], ['last', items.last(), lastName],
  ] as const) {
    await expect(item).toHaveAccessibleName(name)
    await item.scrollIntoViewIfNeeded()
    await expect.poll(() => item.evaluate((element) => {
      const rect = element.getBoundingClientRect()
      const owner = document.elementFromPoint((rect.left + rect.right) / 2, (rect.top + rect.bottom) / 2)
      return owner !== null && (owner === element || element.contains(owner))
    }), { message: `${which} filter entry really owns its hit point` }).toBe(true)
    receipts.push({ which, name, box: await item.boundingBox() })
  }
  await noSidewaysScroll(page, width)
  const bounds = await menu.boundingBox()
  await page.keyboard.press('Escape')
  await expect(menu).toBeHidden()
  await noSidewaysScroll(page, width)
  return { width, bounds, entries: receipts }
}

for (const width of [390, 1280]) test(`Team Kind filter keeps its menu and end entries inside the screen at ${width}px`, async ({ browser, native }, info) => {
  const workspace = await workspaceFor(native, 'mia')
  await usingWidth(browser, native, width, async (page) => {
    await page.goto(`${native.gateway.baseURL}/#/workspaces/${workspace.id}/team`)
    await record(info, 'team-menu-bounds', await menuWithinScreen(page, width,
      page.getByTestId('team-kind-filter').getByRole('button'), 'All kinds active', 'Workers'))
  })
})

for (const width of [320, 375]) test(`Tasks Tags filter keeps a long tag and both end entries reachable at ${width}px`, async ({ browser, native }, info) => {
  const workspace = await workspaceFor(native, 'mia')
  const body: TaskCreateRequest = {
    title: 'Tagged menu sample', action: 'llm', workspace_id: workspace.id, surface: 'user', tags: [LONG_TAG],
    run_isolated: false, priority: 3, // Explicit contract defaults required by the generated request type.
    criteria: [{ kind: 'prose', text: 'The filter can show its tag.', author: { kind: 'user', id: native.gateway.adminUsername }, status: 'pending' }],
    dod: [{ kind: 'prose', text: 'The menu remains inside the screen.', author: { kind: 'user', id: native.gateway.adminUsername }, status: 'pending' }],
  }
  const task = await nativeWrite(native, 'POST', '/api/v1/tasks', body, wire.Task)
  expect(task.tags).toEqual([LONG_TAG])
  await usingWidth(browser, native, width, async (page) => {
    await page.goto(`${native.gateway.baseURL}/#/workspaces/${workspace.id}/board`)
    await record(info, 'tasks-menu-bounds', await menuWithinScreen(page, width,
      page.getByTestId('tasks-tag-filter').getByRole('button'), 'Untagged', LONG_TAG))
  })
})

test('Library Size filter keeps its complete menu and end entries inside a 320px screen', async ({ browser, native }, info) => {
  const workspace = await workspaceFor(native, 'mia')
  const work = path.join(native.gateway.homeDir, 'workspaces', workspace.id, 'work')
  fs.mkdirSync(work, { recursive: true })
  fs.writeFileSync(path.join(work, 'menu-sample.txt'), 'A nonempty workspace exposes its file filters.\n')
  await usingWidth(browser, native, 320, async (page) => {
    await page.goto(`${native.gateway.baseURL}/#/library?workspace=${workspace.id}`)
    await expect(page.getByTestId('library-search-filter-size').getByRole('button')).toBeEnabled()
    await record(info, 'library-menu-bounds', await menuWithinScreen(page, 320,
      page.getByTestId('library-search-filter-size').getByRole('button'), 'Any size active', '100 MB and up'))
  })
})

test('Protection paints the complete Strictest option inside the content at 320px', async ({ browser, native }, info) => {
  await usingWidth(browser, native, 320, async (page) => {
    await page.goto(`${native.gateway.baseURL}/#/settings?tab=protection`)
    const content = page.locator('#settings-content')
    const subtitle = content.getByText(STRICT, { exact: true })
    await expect(subtitle).toHaveCount(1)
    const measured = await paintedText(page,subtitle, 'Strictest option')
    expect(measured.text).toBe(STRICT)
    const bounds = await content.boundingBox()
    expect(bounds, 'the real Settings content is visible').not.toBeNull()
    for (const glyph of measured.glyphs) if (glyph.char.trim()) {
      expect(glyph.left, 'Strictest option stays inside the content').toBeGreaterThanOrEqual(bounds!.x - EPSILON)
      expect(glyph.right, 'Strictest option stays inside the content').toBeLessThanOrEqual(bounds!.x + bounds!.width + EPSILON)
      expect(glyph.right, 'Strictest option stays inside the screen').toBeLessThanOrEqual(320 + EPSILON)
    }
    await noSidewaysScroll(page, 320)
    await record(info, 'protection-text-bounds', { measured, bounds })
  })
})

for (const width of [320, 390]) test(`External tools paints a long service name clear of its switch and actions at ${width}px`, async ({ browser, native }, info) => {
  const request: McpServerCreate = { name: SERVICE, transport: 'http', url: native.edge.url + '/github' }
  const server = await nativeWrite(native, 'POST', '/api/v1/mcp-servers', request, wire.McpServer)
  await expect.poll(async () => (await nativeGet(native, '/api/v1/mcp-servers', wire.McpServer.array()))
    .find((entry) => entry.id === server.id)?.tool_count).toBe(5)
  await usingWidth(browser, native, width, async (page) => {
    await openPage(page, native, 'External tools')
    const panel = page.getByRole('tabpanel')
    const group = panel.locator(`[data-group-id="mcp:${server.id}"]`)
    const header = group.locator('[data-group-header]')
    await expect(header).toHaveAttribute('aria-expanded', 'false')
    await header.click()
    await expect(header).toHaveAttribute('aria-expanded', 'true')
    const name = header.getByText(SERVICE, { exact: true })
    const measured = await paintedText(page,name, 'long service name')
    expect(measured.text).toBe(SERVICE)
    const panelBounds = await panel.boundingBox()
    expect(panelBounds).not.toBeNull()
    const actions = [
      group.getByRole('switch', { name: `${SERVICE} on`, exact: true }),
      group.getByRole('button', { name: `Test ${SERVICE}`, exact: true }),
      group.getByRole('button', { name: `Edit ${SERVICE}`, exact: true }),
      group.getByRole('button', { name: `Remove ${SERVICE}`, exact: true }),
      group.getByRole('button', { name: 'Set all 5', exact: true }),
    ]
    const controls = []
    for (const action of actions) {
      await expect(action).toBeVisible()
      const control = await action.boundingBox()
      expect(control).not.toBeNull()
      const overlap = measured.glyphs.filter((glyph) => glyph.char.trim() &&
        glyph.left < control!.x + control!.width - EPSILON && glyph.right > control!.x + EPSILON &&
        glyph.top < control!.y + control!.height - EPSILON && glyph.bottom > control!.y + EPSILON)
      expect(overlap, 'long service name never paints under a switch or action').toEqual([])
      controls.push(control)
    }
    for (const glyph of measured.glyphs) if (glyph.char.trim()) {
      expect(glyph.left, 'long service name stays inside its panel').toBeGreaterThanOrEqual(panelBounds!.x - EPSILON)
      expect(glyph.right, 'long service name stays inside its panel').toBeLessThanOrEqual(panelBounds!.x + panelBounds!.width + EPSILON)
    }
    await noSidewaysScroll(page, width)
    await record(info, 'external-service-name-bounds', { width, measured, panelBounds, controls })
  })
})

// #2360: observe Settings' own request on a fresh page, not an intercepted
// response or a separate API request that the banner never sees.
async function pendingRestartViaSettings(page: Page, native: SkillsToolsNative) {
  const [response] = await Promise.all([
    responseFor(page, 'GET', '/api/v1/config/pending-restart'),
    page.goto(`${native.gateway.baseURL}/#/settings?tab=sandbox`),
  ])
  expect(response.status(), 'the real Settings pending-restart request succeeds').toBe(200)
  const entries = wire.PendingRestartEntry.array().parse(await response.json())
  await expect(page.getByRole('heading', { name: 'Sandbox & network', exact: true })).toBeVisible()
  await expect(page.getByTestId('settings-restart-banner-error')).toHaveCount(0)
  return entries
}

test('#2360: Settings shows no restart notice on either unchanged boot but names a saved audit-log change', async ({ browser, native }, info) => {
  const auditLog = '/api/v1/security/audit-log'
  for (const phase of ['first boot', 'after restart'] as const) {
    await test.step(phase, async () => {
      await usingWidth(browser, native, 1280, async (page) => {
        const entries = await pendingRestartViaSettings(page, native)
        await record(info, `${phase} pending restart`, entries)
        expect(entries.filter(({ key }) => key === 'sandbox.workspace_path_guard'),
          `${phase}: unchanged Shell workspace limit must not be pending`).toEqual([])
        expect(entries, `${phase}: no pending restart changes on an unchanged boot`).toEqual([])
        await expect(page.getByTestId('settings-restart-banner'), `${phase}: no restart notice`).toHaveCount(0)
      })
      if (phase === 'first boot') {
        // Restart the owned process on the same home/port, then use its fresh login jar.
        await native.gateway.kill9()
        native.gateway.assertStoppedForFixture()
        await native.gateway.restart()
      }
    })
  }
  await test.step('saving an actual restart-gated setting shows the notice', async () => {
    const { enabled } = await nativeGet(native, auditLog, wire.AuditLogToggle)
    const edit: AuditLogToggleRequest = { enabled: !enabled }
    const saved = await nativeWrite(native, 'PUT', auditLog, edit, wire.AuditLogUpdateResponse)
    expect(saved).toMatchObject({ saved: true, requires_restart: true, applied_enabled: enabled })
    await usingWidth(browser, native, 1280, async (page) => {
      const entries = await pendingRestartViaSettings(page, native)
      await record(info, 'positive control pending restart', entries)
      expect(entries).toEqual([{
        key: 'sandbox.audit_log', reason: 'restart_required', applied_value: enabled, persisted_value: edit.enabled,
      }])
      const banner = page.getByTestId('settings-restart-banner')
      await expect(banner).toBeVisible()
      await banner.getByRole('button', { name: 'Show changes', exact: true }).click()
      await expect(banner.getByRole('listitem')).toHaveCount(1)
      await expect(banner.getByText('Audit log', { exact: true })).toBeVisible()
    })
  })
})
