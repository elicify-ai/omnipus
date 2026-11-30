/**
 * security-tools.spec.ts — Settings-side Protection notice and tools registry.
 *
 * Keep the real API regression (US-1/AC2/SC-101) and the Settings side of rows
 * 38/39, FR-009/FR-060: permissions moved out; Protection explains the gap.
 *
 * Founder Q1 A, 2026-11-23:
 * /workspace/omnipus-coordination/decisions/2026-11-23-founder-q1-q2.md
 * Settings lands first, Skills & Tools after; the gap is accepted with no
 * temporary entry. This supersedes FR-060's reverse-order prerequisite.
 * The complete part 55 permission-grid journey is preserved for #1963 in the
 * part 56 handoff, outside this branch; it is not replaced by a notice-only
 * grid PASS. This file makes no claim that the Skills & Tools editor is ready.
 *
 * Real embedded SPA/gateway and shared provider setup are unchanged. CI judges
 * browser behavior; local part 56 checks collect this file and lint/typecheck.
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

// Settings row 38/39: moved controls are absent; Protection keeps its notice.
// The separate #1963 handoff retains the full grid regression unchanged.
test(
  '(FR-009/FR-060, Q1 A) Protection shows the accepted-gap notice and Settings has no old tool grid',
  async ({ page }) => {
    await page.goto(`${BASE_URL}/#/settings`)
    await expect(page).toHaveURL(/settings/, { timeout: 10_000 })

    const securityTab = page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Protection', exact: true })
    await expect(securityTab).toBeVisible({ timeout: 10_000 })
    await securityTab.click()
    await expect(securityTab).toHaveAttribute('aria-current', 'page')

    const tabPanel = page.locator('#settings-content')
    await expect(tabPanel).toBeVisible({ timeout: 10_000 })
    await expect(tabPanel.getByRole('heading', { name: 'Protection', exact: true, level: 2 })).toBeVisible({ timeout: 10_000 })

    const notice = tabPanel.getByTestId('protection-moved-permissions')
    await expect(notice).toBeVisible()
    await expect(notice).toContainText('Tool permissions and skill trust are temporarily unavailable')
    await expect(page.getByTestId('category-grid'), 'Q1 A: the old grid is absent from Settings').toHaveCount(0)
    await expect(page.getByTestId('tool-policy-editor'), 'Q1 A: no temporary permission editor in Settings').toHaveCount(0)
    await expect(page.getByText('Tool Access — Global Policies', { exact: true })).toHaveCount(0)

    // No link assertion either way: founder Q1 A (2026-11-23) accepts the gap
    // and no temporary entry; #1963 lands the Skills & Tools destination later.
    // /workspace/omnipus-coordination/decisions/2026-11-23-founder-q1-q2.md
  },
)
