/**
 * security-tools.spec.ts — E2E-1: Tool Access grid regression catcher.
 *
 * Traces to: US-1/AC1, AC2, AC4.
 *
 * Boots the REAL gateway (embedded SPA + real Go binary) and asserts:
 *   1. GET /api/v1/tools returns > 41 entries (SC-101 / AC2).
 *   2. The Tool Access category grid is NON-EMPTY (SC-102 / AC1).
 *   3. The grid contains a tool row for "bash" (SC-101 / AC1).
 *   4. The grid contains a tool row for "search_web" (SC-101 / AC1).
 *   5. No tool is listed twice — no duplicate data-testid="tool-row-*" (AC1).
 *   6. No user-facing category label equals the raw key "core" or "system" (AC4).
 *      Raw keys must map to human labels: core → "General", system → "System".
 *
 * Settings redesign FR-009/FR-060 moves this same permission-grid coverage
 * to Skills & Tools. Protection must retain its unavailable notice and link
 * there; a read-only tools overview or a notice alone cannot pass this test.
 * The missing destination/link is a loud BLOCKED failure until that prerequisite
 * lands — never a reason to skip or substitute the per-agent editor.
 *
 * Individual tool rows are also collapsed (per CategorySection); we must expand
 * each category to see its tool-row-* testids. For the non-duplicate check we
 * expand all categories sequentially. For the bash/search_web presence check
 * we use the API directly (SC-101 mandates API returns > 41 entries including
 * those two tools) and also verify the tool rows appear after expansion.
 *
 * Why we use the base @playwright/test `test` rather than the console-errors
 * fixture wrapper:
 *   The console-errors fixture's cancelOnTeardown auto-fixture is harmless here
 *   but the fixture assertion fires after each test. When the SPA talks to a
 *   real gateway that may emit minor WS reconnect messages during the
 *   AdvancedDisclosure expansion (which unmounts/remounts some query-dependent
 *   subtrees), we avoid false-positive console-error failures on benign warnings
 *   that the fixture's allowlist may not yet cover. We use direct assertions as
 *   the source of truth.
 *
 * Constraint: runs only after Wave 0 integrates (depends on the corrected /tools
 * registry). This file is the mandatory regression catcher — it MUST stay green.
 *
 * CLAUDE.md — "E2E tests always target the embedded SPA (Go binary)".
 */

import { expect, test } from '@playwright/test'
import type { ToolRegistryEntry } from '../../src/lib/api/generated/openapi-types'

const BASE_URL = process.env.OMNIPUS_URL || 'http://localhost:6060'

// ── Auth ──────────────────────────────────────────────────────────────────────
//
// ADR-044 / US-5 (2026-07-15): the SPA no longer stores or reads a JS-visible
// bearer token — auth is the browser-managed `omnipus-session` HttpOnly cookie
// (see pkg/gateway/middleware/session_cookie.go). global-setup.ts no longer
// writes an `omnipus_auth_token` entry into the Playwright storageState file
// (there is nothing to write; the cookie is invisible to JS). Playwright's
// `request` fixture is built from the project's `storageState` (see
// playwright.config.ts `use.storageState`), so it automatically carries the
// real `omnipus-session` cookie global-setup captured from a genuine login —
// no Authorization header is needed for this GET. GET is a safe/read method,
// so no CSRF token is needed either (CSRF only gates state-changing verbs —
// see stateChangingMethods in pkg/gateway/middleware/csrf.go).

// ── AC2: API-level assertion (SC-101) ─────────────────────────────────────────
// Independent test against the real /api/v1/tools — not a mock.
// Verifies: count > 41, bash present, search_web present.
//
// BDD:
//   Given a default install
//   When GET /api/v1/tools is called
//   Then it returns > 41 entries including bash and search_web

test('(AC2/SC-101) GET /api/v1/tools returns > 41 entries including bash and search_web', async ({
  request,
}) => {
  // No explicit auth header: the `request` fixture's context was created from
  // storageState, which already carries the real omnipus-session cookie
  // global-setup.ts captured from a genuine POST /api/v1/auth/login. We never
  // call POST /api/v1/auth/login here ourselves — doing so would rotate the
  // admin's session_token_hash, invalidating the storageState cookie for all
  // subsequent page tests.
  const toolsRes = await request.get(`${BASE_URL}/api/v1/tools`)
  expect(toolsRes.ok(), `GET /api/v1/tools failed: ${toolsRes.status()}`).toBe(true)

  const tools = (await toolsRes.json()) as ToolRegistryEntry[]
  expect(Array.isArray(tools), 'Tools response must be an array').toBe(true)

  // SC-101: count must be > 41.
  expect(tools.length, `Expected > 41 tools from /api/v1/tools, got ${tools.length}`).toBeGreaterThan(41)

  // SC-101: bash must be present.
  const toolNames = tools.map((t) => t.name)
  expect(toolNames, 'bash must be in /api/v1/tools response').toContain('bash')

  // SC-101: search_web must be present (renamed from web_search in §7).
  expect(toolNames, 'search_web must be in /api/v1/tools response').toContain('search_web')
})

// ── AC1 + AC4 + SC-102: UI-level assertions (real embedded SPA) ───────────────
// Navigation: Protection unavailable notice → Skills & Tools → permissions.
// FR-009/FR-060 require the moved grid, not just the read-only tool inventory.
//
// BDD:
//   Given a default install
//   When the Tool Access editor renders
//   Then the category grid is non-empty
//   And it contains a tool row for bash (after expanding its category)
//   And it contains a tool row for search_web (after expanding its category)
//   And no tool is listed twice
//   And no user-facing category label equals the raw key "core" or "system"

test(
  '(AC1/AC4/SC-102) Tool Access grid is non-empty, bash+search_web present, no duplicates, no raw category labels',
  async ({ page }) => {
    // Navigate to Settings. HashRouter: route is /#/settings.
    await page.goto(`${BASE_URL}/#/settings`)
    await expect(page).toHaveURL(/settings/, { timeout: 10_000 })

    // FR-001/003: the former Security tab is the Protection section.
    const securityTab = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Protection', exact: true })
    await expect(securityTab).toBeVisible({ timeout: 10_000 })
    await securityTab.click()
    await expect(securityTab).toHaveAttribute('aria-current', 'page')

    const tabPanel = page.locator('#settings-content')
    await expect(tabPanel).toBeVisible({ timeout: 10_000 })
    await expect(tabPanel.getByRole('heading', { name: 'Protection', exact: true, level: 2 })).toBeVisible({
      timeout: 10_000,
    })

    // The unavailable notice remains in Protection (part 55 ruling); its
    // replacement editor belongs to Skills & Tools (FR-009/FR-060).
    const notice = tabPanel.getByTestId('protection-moved-permissions')
    await expect(notice).toContainText('Tool permissions and skill trust are temporarily unavailable')
    await expect(tabPanel.getByTestId('category-grid'), 'FR-060: the grid no longer lives in Protection').toHaveCount(0)
    const permissionsLink = notice.getByRole('link', { name: /Skills & Tools/i })
    await expect(permissionsLink, 'BLOCKED: Protection link to Skills & Tools permissions not implemented — required by Settings FR-009/FR-060').toBeVisible({ timeout: 10_000 })
    await permissionsLink.click()
    await expect(page.getByRole('heading', { name: 'Skills & Tools', exact: true })).toBeVisible({ timeout: 10_000 })

    // Keep the original permission-editor behavior assertions at their new
    // destination. The current read-only inventory must not stand in for it.
    await expect(page.getByText('Tool Access — Global Policies', { exact: true })).toBeVisible({
      timeout: 10_000,
    })
    const categoryGrid = page.getByTestId('category-grid')
    await expect(categoryGrid, 'BLOCKED: Skills & Tools permission grid not implemented — required by Settings FR-060').toBeVisible({ timeout: 15_000 })

    // ── AC1 (non-empty): the category grid must have at least one category row ─
    // CategorySection renders a <button aria-expanded> for each category. We
    // select ONLY buttons with the aria-expanded attribute to exclude the
    // Allow/Ask/Deny policy buttons that appear inside expanded categories
    // (those policy buttons do not have aria-expanded).
    const categoryToggles = categoryGrid.locator('button[aria-expanded]')
    const categoryCount = await categoryToggles.count()
    expect(
      categoryCount,
      `Expected at least 1 category in the grid, got ${categoryCount}`,
    ).toBeGreaterThan(0)

    // ── AC4: no raw category label "core" or "system" as button text ───────────
    // CATEGORY_LABELS maps core → "General" and system → "System".
    // The raw key "core" must NEVER appear as the full button text content.
    // The raw key "system" must NEVER appear as the sole button text content
    // (though "System" — the human label — is acceptable).
    const allCategoryButtonTexts = await categoryToggles.evaluateAll((buttons: Element[]) =>
      buttons.map((b) => b.textContent?.trim() ?? ''),
    )

    for (const text of allCategoryButtonTexts) {
      expect(
        text.toLowerCase().startsWith('core'),
        `Category button text "${text}" starts with raw key "core" — expected "General" label`,
      ).toBe(false)

      expect(
        text.startsWith('system'),
        `Category button text "${text}" starts with raw key "system" (lowercase) — expected "System" label`,
      ).toBe(false)
    }

    // ── Expand all categories to expose tool-row-* testids ────────────────────
    // tool-row-* testids only appear in the DOM after their category is expanded.
    // Iterate over category toggle buttons (aria-expanded) only — NOT the
    // Allow/Ask/Deny policy buttons inside already-expanded categories.
    const toggleCount = await categoryToggles.count()
    for (let i = 0; i < toggleCount; i++) {
      const btn = categoryToggles.nth(i)
      const isExpanded = await btn.getAttribute('aria-expanded')
      if (isExpanded !== 'true') {
        await btn.click()
        await page.waitForTimeout(150)
      }
    }

    // ── AC1: bash tool row must be present ─────────────────────────────────────
    const bashRow = page.getByTestId('tool-row-bash')
    await expect(
      bashRow,
      'bash tool row must exist in the category grid after expansion',
    ).toBeVisible({ timeout: 10_000 })

    // ── AC1: search_web tool row must be present (renamed from web_search in §7) ─
    const webSearchRow = page.getByTestId('tool-row-search_web')
    await expect(
      webSearchRow,
      'search_web tool row must exist in the category grid after expansion',
    ).toBeVisible({ timeout: 10_000 })

    // ── AC1: no tool listed twice (no duplicate tool-row-* testids) ────────────
    // Collect all data-testid values that match the pattern "tool-row-*" within
    // the ToolPolicyEditor (the whole editor, not just the category grid, so we
    // also catch any hypothetical duplicates that might appear in the MCP section
    // or the Customize defaults section — which the spec says must NOT exist).
    const toolPolicyEditor = page.getByTestId('tool-policy-editor')
    await expect(toolPolicyEditor).toBeVisible({ timeout: 5_000 })

    const allToolRowTestIds = await toolPolicyEditor.evaluate((editorEl: Element) => {
      const rows = editorEl.querySelectorAll('[data-testid^="tool-row-"]')
      return Array.from(rows).map((el) => el.getAttribute('data-testid') ?? '')
    })

    // Sort and detect duplicates.
    const seen = new Set<string>()
    const duplicates: string[] = []
    for (const testId of allToolRowTestIds) {
      if (seen.has(testId)) {
        duplicates.push(testId)
      }
      seen.add(testId)
    }

    expect(
      duplicates,
      `These tools are listed more than once in the Tool Access grid: ${duplicates.join(', ')}`,
    ).toHaveLength(0)

    // ── Negative: system-disclosure-wrapper must NOT exist ─────────────────────
    // The old separate "system" disclosure section was removed (AC5 / FR-103).
    // system.* tools now appear in the category grid under "System".
    await expect(page.getByTestId('system-disclosure-wrapper')).toHaveCount(0)
  },
)
