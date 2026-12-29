/**
 * settings-redesign.spec.ts — Settings redesign #1519, RED.
 *
 * Test Implementation Order row 29: E2E for the hands-on rows marked
 * "stable" that can run against a real gateway with the declared seams only.
 * Targeted file only (spec, Test Implementation Order row 29).
 *
 * Rows covered here (spec "Hands-on UAT rows"):
 *   - G-01 (US-1 AS1, AS2; amended by #1096 FR-103): 13 sections in 3
 *     groups, Sign-in after Programs in Security; the open
 *     section survives a reload.
 *   - G-02 (US-1 AS3–AS7, spot-check incl. devices): D-3 links land per D-3.
 *   - G-03 (US-1 AS8–AS10): "web search" → Providers; Tool permissions /
 *     Skill trust → temporarily unavailable with no destination; "zzqx"
 *     → "No settings match". Revised by Q1 A in
 *     /workspace/omnipus-coordination/decisions/2026-11-23-founder-q1-q2.md
 *     and team-lead ruling 2026-11-23 implementing Q1 A (part 32).
 *     This revision has static checks only; browser execution is deferred
 *     to the cut, not claimed as observed RED or GREEN.
 *   - G-04 (US-1 AS9, US-9 AS5; FR-008, FR-070): at 390 px the list shows
 *     first, every spot-checked section is reached from the list and
 *     returns to it (R2-05), with the Settings back button, no sideways
 *     scroll, controls ≥ 44 px — section controls AND the chrome (nav,
 *     search, global controls).
 *   - G-05 (US-2 AS1–AS5, Port 80 only): the bar counts follow the values;
 *     80 blocks Save with the range text; a valid port saves.
 *   - G-07(a) (US-2 AS7): the DECLARED seam — Playwright route interception
 *     of PUT /settings/context answering 400 (the spec names this seam),
 *     method-scoped to the write only (CHECK F11) — real group expansion,
 *     the real password prompt answered, exactly the two write outcomes
 *     (Tries per goal saved server-side, Default context window keeps its
 *     draft with the seam's message under it, bar "1 change could not be
 *     saved") and exactly one write per endpoint.
 *     G-07(b): the real server's cli_path_invalid refusal under the Codex
 *     path (no seam). G-07(c): the screen refuses a 0 context length itself
 *     and sends nothing.
 *   - FR-068 / FR-069 / FR-065 / FR-075 / FR-063(new-address legs) / FR-109:
 *     the browser-mapped rows CHECK F11 found missing (skip link, stacked
 *     Discard-key confirm — with the Cancel leg and an exact opener
 *     (R2-05), the loading state in eleven generic sections (R2-05; Programs
 *     keeps S1 Skeleton rows under C-6/FR-065, covered by programs.spec.ts), reduced
 *     motion incl. the list row highlight (R2-05), restarted reconciliation
 *     on BOTH new-address legs (R2-05), and the agent-overlay follow-link
 *     driven on a seeded external worker's Runtime tab (R2-05)). The full
 *     G-10 direct/proxy restart journey stays the hands-on row.
 *   - G-13 (US-5 AS1–AS4): defaults 90/180/off; 30/365 persist after a
 *     reload; 366 blocked with the range text; Keep forever on switches the
 *     day field off.
 *
 * RED today: the gateway serves the CURRENT SPA (13 flat tabs, no save bar,
 * no search, no Limits section, no retention fields) — every assertion
 * fails for the spec's reason, never with a harness error.
 *
 * Paid models: none. These rows only read screens and drive forms; no LLM
 * is invoked.
 */

import { expect, type Page, type Route } from '@playwright/test'
import type { AgentCreateRequestSubagent3p, PendingRestartEntry, SandboxConfig, WorkspaceCreateRequest } from '../../src/lib/api/generated/openapi-types'
import { Agent as AgentSchema, ErrorResponse as ErrorResponseSchema, Provider as ProviderSchema, Workspace as WorkspaceSchema } from '../../src/lib/api/generated/schemas'
import { test } from './fixtures/settings-person-session'
import { openTeamListGroupForAgent, teamListKindOf } from './fixtures/skills-tools-native'
import { E2E_PRIMARY } from './fixtures/e2e-model'

const SETTINGS = '/#/settings'

async function openSettings(page: Page, search = '') {
  await page.goto(`${SETTINGS}${search}`)
  // 30s: a full settings load renders past 15s on a loaded pod (measured
  // locally: the screen was complete in the failure snapshot while the 15s
  // window had already closed). Same convention as the config header comment
  // — bumped visible timeouts for load-sensitive assertions.
  await expect(page.getByRole('heading', { name: 'Settings', level: 2 })).toBeVisible({ timeout: 30_000 })
}

test.describe('G-01 — structure and reload (US-1 AS1, AS2)', () => {
  test('13 sections in three groups, Sign-in after Programs; the open section survives a reload', async ({ page }) => {
    await openSettings(page)
    await expect(page.getByText('AI & agents')).toBeVisible()
    await expect(page.getByText('Security')).toBeVisible()
    await expect(page.getByRole('navigation', { name: 'Settings sections' }).getByText('System', { exact: true })).toBeVisible()
    const sections = [
      'Providers',
      'Memory & recaps',
      'System agents',
      'Third-party agents',
      'Limits',
      'Protection',
      'Sandbox & network',
      'Keys & secrets',
      'Programs',
      'Sign-in',
      'Gateway',
      'Data & retention',
      'About',
    ]
    const nav = page.getByRole('navigation', { name: 'Settings sections' })
    await expect(nav.getByRole('link')).toHaveCount(13)
    await expect(nav.getByRole('link')).toHaveText(sections)
    await expect(nav.getByRole('group', { name: 'Security', exact: true }).getByRole('link'))
      .toHaveText(['Protection', 'Sandbox & network', 'Keys & secrets', 'Programs', 'Sign-in'])
    for (const section of sections) {
      await expect(page.getByRole('link', { name: section }),
        `BLOCKED RED (G-01/FR-001): section ${section} must be in the grouped list`).toBeVisible()
    }
    await expect(page.getByRole('link', { name: 'Sign-in' })).toBeVisible()

    // AS2: open Sandbox & network, reload — it stays open.
    await page.getByRole('link', { name: 'Sandbox & network' }).click()
    await page.reload()
    await expect(page.getByRole('link', { name: 'Sandbox & network' })).toHaveAttribute(
      'aria-current',
      /page|true/,
    )
  })
})

test.describe('G-02 — old links land in the right place (US-1 AS3–AS7)', () => {
  const cases: Array<[string, string]> = [
    ['?tab=performance', 'Limits'],
    ['?tab=models', 'Limits'],
    ['?tab=security', 'Protection'],
    ['?tab=devices', 'Sign-in'], // hidden target opens Sign-in (D-3 row 9 as amended by FR-103)
  ]
  for (const [search, section] of cases) {
    test(`${search} opens ${section}`, async ({ page }) => {
      await openSettings(page, search)
      await expect(
        page.getByRole('heading', { name: section, level: 2 }),
        `BLOCKED RED (G-02/D-3): ${search} must open ${section}`,
      ).toBeVisible()
    })
  }
})

test.describe('G-03 — search (US-1 AS8–AS10)', () => {
  // One fresh full load per query. The loop this replaces navigated back to
  // /#/settings with a same-document hash goto per iteration; on this pod the
  // round-trip kept the mounted screen's state (the box read "Tool permisSkill
  // trustsions"), lost single fill() events mid-swap, and rendered the next
  // screen past the assertion window. Full loads are what CI runs elsewhere.
  // Labels are the exact index rows (settingsSections.ts, FR-007 block).
  for (const { query, label } of [
    { query: 'web search', label: 'Web search' },
    { query: 'tool permissions', label: 'Tool permissions' },
    { query: 'skill trust', label: 'Skill trust' },
  ]) {
    test(`Skills & Tools C-22 row 5 (spec line 538): "${query}" answers "Moved to Skills & Tools." with a working /skills link`, async ({ page }) => {
      // Re-aimed from the Q1 A interim answers (which pinned "still belongs to
      // Providers" and "temporarily unavailable"): the Skills & Tools landing
      // ends that interim state and C-22 row 5 pins the new search answers.
      await openSettings(page, '?tab=gateway')
      await expect(page.getByRole('heading', { name: 'Gateway', level: 2 })).toBeVisible({ timeout: 30_000 })
      const box = page.getByRole('searchbox', { name: /search/i })
      const results = page.getByTestId('settings-search-results')
      await box.fill(query)
      await expect(results.getByText(label, { exact: true })).toBeVisible()
      await expect(results.getByText('Moved to Skills & Tools.', { exact: true }), 'C-22 row 5: the answer names the move').toBeVisible()
      await expect(results.getByRole('link')).toHaveCount(1)
      await expect(results.getByRole('link')).toHaveAttribute('href', /\/skills/)
      await expect(results.getByRole('button')).toHaveCount(0)
      if (query === 'web search') {
        // The link works: it really lands on Skills & Tools.
        await results.getByRole('link', { name: /Web search/i }).click()
        await expect(page).toHaveURL(/\/skills/)
        await expect(page.getByRole('heading', { name: 'Skills & Tools' })).toBeVisible()
      }
    })
  }
  test('Skills & Tools C-22 row 5 (spec line 538): "zzqx" keeps the empty state', async ({ page }) => {
    await openSettings(page, '?tab=gateway')
    const box = page.getByRole('searchbox', { name: /search/i })
    await box.fill('zzqx')
    await expect(page.getByText('No settings match')).toBeVisible()
    await expect(page.getByText(/zzqx/)).toBeVisible()
  })
})

test.describe('G-05 — the save bar on Gateway Port (US-2 AS1–AS5)', () => {
  test('counts follow the values; 80 blocks saving with the range text; a valid port saves', async ({ page }) => {
    await openSettings(page, '?tab=gateway')
    const port = page.getByLabel('Port')
    await port.fill('8081')
    await expect(page.getByText(/1 unsaved change/)).toBeVisible()
    await expect(page.getByText(/1 needs a gateway restart/)).toBeVisible()
    await expect(page.getByRole('button', { name: /save changes/i })).toBeVisible()

    await port.fill('80')
    await expect(page.getByText('Enter a whole number from 1,024 to 65,535.')).toBeVisible()
    await expect(page.getByText(/Fix 1 value before saving/)).toBeVisible()
    await expect(page.getByRole('button', { name: /save changes/i })).toHaveAttribute('aria-disabled', 'true')

    await port.fill('1024')
    await page.getByRole('button', { name: /save changes/i }).click()
    await expect(page.getByText(/Saved at/)).toBeVisible({ timeout: 10_000 })
  })
})

test.describe('G-07 — the split save (US-2 AS7)', () => {
  // C-3/C-7 / part 58 T-B5: real protected reads/writes, not bypass 503s.
  test.use({ settingsPersonSession: true })
  // The onboarding default password (tests/e2e/fixtures/onboard-via-api.ts
  // DEFAULT_PASSWORD; global-setup onboards with it) — the real prompt the
  // save raises must be answered with the admin's real password.
  const ADMIN_PASSWORD = process.env.OMNIPUS_ADMIN_PASSWORD ?? 'admin123'

  test('(a) the declared seam: the refused write keeps its draft and message, the other write saves, one write per endpoint', async ({ page }) => {
    // The DECLARED seam (spec G-07), method-scoped to the WRITE only
    // (CHECK F11): the reads that load the section keep reaching the real
    // gateway, so the intercept must not answer GET as well.
    const SEAM_MESSAGE = 'default_context_window must be ≥ 1 (send null to clear it)'
    const writes = { context: 0, performance: 0 }
    await page.route('**/api/v1/settings/context', async (route) => {
      if (route.request().method() !== 'PUT') return route.continue()
      writes.context += 1
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({ error: SEAM_MESSAGE }),
      })
    })
    await page.route('**/api/v1/performance', async (route) => {
      if (route.request().method() !== 'PUT') return route.continue()
      writes.performance += 1
      await route.continue()
    })

    await openSettings(page, '?tab=limits')
    // Real group expansion: both fields live in collapsed groups (FR-072).
    await page.getByRole('button', { name: /context and tool results/i }).click()
    await page.getByRole('button', { name: /agents and goals/i }).click()
    await page.getByLabel('Default context window').fill('32000')
    await page.getByLabel('Tries per goal').fill('8')
    await page.getByRole('button', { name: /save changes/i }).click()

    // Password steps (the gap CHECK F11 named): the save holds a
    // password-marked value (US-3 flow), so the real prompt must appear and
    // be answered BEFORE any write fires (FR-026: one prompt per Save).
    const prompt = page.getByRole('dialog', { name: /confirm your password/i })
    await expect(prompt, 'BLOCKED RED (G-07a/US-3): saving Limits must raise the password prompt').toBeVisible()
    expect(writes.context, 'no write may fire before the prompt is answered').toBe(0)
    expect(writes.performance, 'no write may fire before the prompt is answered').toBe(0)
    await prompt.getByLabel('Password', { exact: true }).fill(ADMIN_PASSWORD)
    await prompt.getByRole('button', { name: 'Confirm' }).click()

    // Exact outcome 1 — not saved: the refused value keeps its draft with
    // the seam's message under it, and the bar counts exactly one failure
    // (spec G-07(a) expected result).
    await expect(page.getByLabel('Default context window')).toHaveValue('32000')
    // The Save bar also repeats the cause; G-07(a) requires the field error.
    await expect(page.getByTestId('context-section').getByText(SEAM_MESSAGE, { exact: true })).toBeVisible()
    await expect(page.getByText('1 change could not be saved')).toBeVisible()
    // Exact outcome 2 — saved: exactly one PUT reached the real gateway per
    // endpoint (FR-015: each changed value goes to its own endpoint once).
    expect(writes.performance, 'exactly one PUT /performance').toBe(1)
    expect(writes.context, 'exactly one PUT /settings/context (the seam)').toBe(1)
    // The saved value survives a reload from the real gateway; the refused
    // one must not be stored anywhere.
    await page.reload()
    await page.getByRole('button', { name: /context and tool results/i }).click()
    await page.getByRole('button', { name: /agents and goals/i }).click()
    await expect(page.getByLabel('Tries per goal')).toHaveValue('8')
    await expect(page.getByLabel('Default context window')).not.toHaveValue('32000')
  })

  test('(b) a real server refusal is shown under its field: the Codex path', async ({ page, adminApi }) => {
    // No seam: spec G-07(b)/FR-015 requires the code on the wire and the
    // server's MESSAGE under its field, not a machine code in the UI.
    const saved = await adminApi.get('/api/v1/settings/third-party-agents')
    expect(saved.status(), 'G-07b: read the real saved settings before the refused write').toBe(200)
    const original = await saved.json()
    await openSettings(page, '?tab=third-party-agents')
    const codexPath = page.getByLabel('Codex program path')
    await expect(codexPath, 'BLOCKED RED (G-07b): the Third-party agents section must render the Codex row').toBeVisible()
    await codexPath.fill('/opt/omnipus-test/no-such-codex')
    const refusedWrite = page.waitForResponse((response) => response.request().method() === 'PUT'
      && new URL(response.url()).pathname === '/api/v1/settings/third-party-agents')
    await page.getByRole('button', { name: /save changes/i }).click()
    const response = await refusedWrite
    expect(response.status(), 'G-07b: the real path check refuses with 400').toBe(400)
    const refusal = ErrorResponseSchema.parse(await response.json())
    expect(refusal, 'FR-015: exact structured refusal for the spec\'s nonexistent Codex path').toMatchObject({
      code: 'cli_path_invalid', field: 'clis.codex.path', details: { check: 'not_found' },
    })
    // Relational oracle from FR-015: the same server message must be the
    // field's accessible error, not merely appear in an unrelated toast.
    const errorId = await codexPath.getAttribute('aria-describedby')
    expect(errorId, 'G-07b: the Codex field must identify its inline error').not.toBeNull()
    const inlineError = page.locator(`[id="${errorId}"]`)
    await expect(inlineError,
      'RED (G-07b): the real server cli_path_invalid message must appear under the Codex path field').toBeVisible({ timeout: 10_000 })
    await expect(inlineError).toHaveAttribute('role', 'alert')
    await expect(inlineError).toHaveText(refusal.error)
    await expect(page.getByLabel('Codex program path')).toHaveValue('/opt/omnipus-test/no-such-codex')
    const unchanged = await adminApi.get('/api/v1/settings/third-party-agents')
    expect(unchanged.status(), 'G-07b: saved settings still read after the refusal').toBe(200)
    expect(await unchanged.json(), 'FR-015: the refused path must not alter saved settings').toEqual(original)
  })

  test('(c) the screen refuses a 0 Model-override context length itself and sends nothing', async ({ page }) => {
    const writes = { context: 0 }
    await page.route('**/api/v1/settings/context', async (route) => {
      if (route.request().method() !== 'PUT') return route.continue()
      writes.context += 1
      await route.continue()
    })
    await openSettings(page, '?tab=limits')
    await page.getByRole('button', { name: /model overrides/i }).click()
    await page.getByRole('button', { name: /add override/i }).click()
    await page.getByLabel('Override 1 provider').fill('openai')
    await page.getByLabel('Override 1 model').fill('gpt-x')
    await page.getByLabel('Override 1 context length, tokens').fill('0')
    // The screen refuses 0 itself, with the field's own minimum message.
    await expect(page.getByText('Context length must be a whole number of at least 1.'),
      'RED (G-07c/R2-MAJ-005): the screen must refuse a 0 override context length itself').toBeVisible()
    // And sends nothing (spec G-07(c): "the screen refuses 0 itself and
    // sends nothing").
    expect(writes.context, 'a client-refused save must not send the write').toBe(0)
  })
})

test.describe('G-13 — retention values (US-5 AS1–AS4)', () => {
  test.use({ settingsPersonSession: true })
  test('defaults 90/180/off; 30/365 persist; 366 is blocked; Keep forever switches the day field off', async ({ page }) => {
    await openSettings(page, '?tab=data')
    const chat = page.getByLabel('Keep chat history for')
    const memory = page.getByLabel('Keep memory for')
    await expect(chat).toHaveValue('90')
    await expect(memory).toHaveValue('180')

    await chat.fill('30')
    await memory.fill('365')
    await page.getByRole('button', { name: /save changes/i }).click()
    await expect(page.getByText(/Saved at/)).toBeVisible({ timeout: 10_000 })
    await page.reload()
    await expect(page.getByLabel('Keep chat history for')).toHaveValue('30')
    await expect(page.getByLabel('Keep memory for')).toHaveValue('365')

    await page.getByLabel('Keep chat history for').fill('366')
    await expect(page.getByText('Enter a whole number from 1 to 365.')).toBeVisible()
    await expect(page.getByRole('button', { name: /save changes/i })).toHaveAttribute('aria-disabled', 'true')

    await page.getByLabel('Keep chat history for').fill('30')
    await page.getByRole('switch', { name: /keep forever/i }).click()
    await expect(memory).toBeDisabled()
  })
})

test.describe('G-04 — phone layout (US-1 AS9, US-9 AS5; FR-008, FR-070)', () => {
  // Part 59 Option A / D-8: phone touch targets use coarse-pointer CSS,
  // not the fine-pointer desktop sizes at the same narrow viewport.
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })
  // G-04 spot-checks 3 sections (spec's hands-on note); the control-size
  // sweep runs over every visible control of each opened section AND, on the
  // list, over the chrome a person uses to get there — nav, search, global
  // shell controls (R2-05).
  const SPOT_SECTIONS = ['Providers', 'Limits', 'Gateway'] as const

  test('list first; every section is reached from the list and returns to it; no sideways scroll; controls ≥ 44 px', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await openSettings(page)
    expect(await page.evaluate(() => window.matchMedia('(pointer: coarse)').matches),
      'instrument: G-04 must measure real coarse-pointer touch targets').toBe(true)
    // FR-008: the list shows first — no section content beside it.
    await expect(page.getByRole('heading', { name: 'Providers', level: 2 }),
      'BLOCKED RED (G-04/FR-008): at 390 px the list must show first, no section beside it').not.toBeVisible()

    // FR-070 (R2-05): the chrome sweep — nav links/buttons, the search box
    // and the global shell controls are the controls a person touches to
    // reach a section at 390 px; they measure too.
    const chromeTooSmall = await page.evaluate(() => {
      const area = (el: Element) =>
        el.closest('nav') ? 'nav'
        : el.closest('header') ? 'header'
        : el.getAttribute('role') === 'searchbox' || el.matches('input[type="search"]') ? 'search'
        : 'settings'
      return Array.from(document.querySelectorAll<HTMLElement>(
        [
          'nav a', 'nav button',
          '[role="searchbox"]', 'input[type="search"]',
          'header button', 'header a',
        ].join(', '),
      ))
        .filter((el) => {
          const r = el.getBoundingClientRect()
          return r.width > 0 && r.height > 0
        })
        .map((el) => {
          const r = el.getBoundingClientRect()
          // Same active hit-area layer as U1-5 / design-system rule 12.
          const before = window.getComputedStyle(el, '::before')
          const expanded = el.hasAttribute('data-ds-action') && before.content !== 'none'
            && before.content !== 'normal' && before.pointerEvents !== 'none' && before.position === 'absolute'
          return {
            where: area(el),
            name: el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 30) ?? el.tagName,
            w: expanded ? Math.max(r.width, Number.parseFloat(before.width) || 0) : r.width,
            h: expanded ? Math.max(r.height, Number.parseFloat(before.height) || 0) : r.height,
          }
        })
        .filter((m) => m.w < 44 || m.h < 44)
    })

    for (const section of SPOT_SECTIONS) {
      // FR-008: each section opens FROM the list, alone, with the back button.
      await page.getByRole('link', { name: section }).click()
      await expect(page.getByRole('heading', { name: section, level: 2 })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Settings', exact: true }),
        `RED (G-04/FR-008): ${section} must offer the Settings back button at 390 px`).toBeVisible()

      // FR-070: the page must not scroll sideways.
      const scroll = await page.evaluate(() => ({
        sw: document.documentElement.scrollWidth,
        iw: window.innerWidth,
      }))
      expect(scroll.sw, `FR-070: ${section} must not scroll sideways at 390 px`).toBeLessThanOrEqual(scroll.iw + 1)

      // FR-070: every visible section control measures at least 44 × 44 px.
      const tooSmall = await page.evaluate(() => {
        const nodes = Array.from(document.querySelectorAll<HTMLElement>(
          '#settings-content button, #settings-content a, #settings-content input, #settings-content select, #settings-content [role="switch"]',
        ))
        return nodes
          .filter((el) => {
            const r = el.getBoundingClientRect()
            return r.width > 0 && r.height > 0
          })
          .map((el) => {
            const r = el.getBoundingClientRect()
            const before = window.getComputedStyle(el, '::before')
            const expanded = el.hasAttribute('data-ds-action') && before.content !== 'none'
              && before.content !== 'normal' && before.pointerEvents !== 'none' && before.position === 'absolute'
            return {
              name: el.getAttribute('aria-label') ?? el.textContent?.trim().slice(0, 30) ?? el.tagName,
              // No rounding up: a target below 44px must still fail.
              w: expanded ? Math.max(r.width, Number.parseFloat(before.width) || 0) : r.width,
              h: expanded ? Math.max(r.height, Number.parseFloat(before.height) || 0) : r.height,
            }
          })
          .filter((m) => m.w < 44 || m.h < 44)
      })
      expect(tooSmall,
        `RED (G-04/FR-070): controls under 44 px in ${section}`).toEqual([])

      // FR-008 (R2-05): the back button returns to the list BETWEEN sections
      // — the next section is again reached from the list, never by
      // navigating section to section.
      await page.getByRole('button', { name: 'Settings', exact: true }).click()
      await expect(page.getByRole('heading', { name: section, level: 2 })).not.toBeVisible()
      await expect(page.getByRole('link', { name: 'Providers' })).toBeVisible()
    }

    expect(chromeTooSmall,
      'RED (G-04/FR-070): controls under 44 px in the chrome (nav, search, global controls)').toEqual([])
  })

  // The router's committed match, not the address bar. TanStack publishes the
  // latest location before the match commits, so the URL is not this signal.
  // The router is not on window; it is the React context value on the live tree.
  function readCommittedSettings(): { found: boolean; isLoading: boolean; view?: 'list'; tab?: string } | null {
    const root = document.getElementById('root')
    if (!root) return null
    const containerKey = Object.keys(root).find((key) => key.startsWith('__reactContainer$'))
    const start = containerKey ? Reflect.get(root, containerKey) : undefined
    const stack: unknown[] = [start]
    const seen = new Set<unknown>()
    while (stack.length > 0) {
      const fiber = stack.pop()
      if (!fiber || typeof fiber !== 'object' || seen.has(fiber)) continue
      seen.add(fiber)
      const props = Reflect.get(fiber, 'memoizedProps')
      const value = props && typeof props === 'object' ? Reflect.get(props, 'value') : undefined
      const state = value && typeof value === 'object' ? Reflect.get(value, 'state') : undefined
      const navigate = value && typeof value === 'object' ? Reflect.get(value, 'navigate') : undefined
      const matches = state && typeof state === 'object' ? Reflect.get(state, 'matches') : undefined
      const isLoading = state && typeof state === 'object' ? Reflect.get(state, 'isLoading') : undefined
      if (Array.isArray(matches) && typeof isLoading === 'boolean' && typeof navigate === 'function') {
        const match = matches.find((item) => (
          !!item && typeof item === 'object' && Reflect.get(item, 'routeId') === '/_app/settings'
        ))
        const search = match && typeof match === 'object' ? Reflect.get(match, 'search') : undefined
        const view = search && typeof search === 'object' ? Reflect.get(search, 'view') : undefined
        const tab = search && typeof search === 'object' ? Reflect.get(search, 'tab') : undefined
        return {
          found: match !== undefined,
          isLoading,
          view: view === 'list' ? 'list' : undefined,
          tab: typeof tab === 'string' ? tab : undefined,
        }
      }
      const child = Reflect.get(fiber, 'child')
      const sibling = Reflect.get(fiber, 'sibling')
      if (child) stack.push(child)
      if (sibling) stack.push(sibling)
    }
    return null
  }

  test('E2E-2: Settings pressed as soon as it shows stays on the list while app state is slow', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    // The opening address is the plain visit: no section and no view=list.
    // It must commit, with loading finished, before a section is opened.
    await openSettings(page)
    await expect.poll(() => page.evaluate(readCommittedSettings), {
      message: 'the plain Settings visit must commit before a section is opened',
    }).toEqual({ found: true, isLoading: false, view: undefined, tab: undefined })
    await expect(page.getByRole('heading', { name: 'Providers', level: 2 })).not.toBeVisible()
    await expect(page.getByRole('link', { name: 'Providers' })).toBeVisible()

    await page.getByRole('link', { name: 'Providers' }).click()
    await expect.poll(() => page.evaluate(readCommittedSettings), {
      message: 'Providers must commit before Settings is pressed',
    }).toEqual({ found: true, isLoading: false, view: undefined, tab: 'providers' })
    const back = page.getByRole('button', { name: 'Settings', exact: true })
    await expect(back).toBeVisible()

    // Hold only the Back navigation's state read. The list may appear from the
    // address being loaded before that read's body finishes and the route commits.
    let held = false
    let releaseHold = () => {}
    const released = new Promise<void>((resolve) => { releaseHold = resolve })
    await page.route('**/api/v1/state', async (route) => {
      if (route.request().method() !== 'GET') {
        await route.continue()
        return
      }
      held = true
      await released
      await route.continue()
    })
    const stateResponse = page.waitForResponse((response) => (
      response.url().includes('/api/v1/state') && response.request().method() === 'GET' && response.ok()
    ))
    // Expire the 30-second sign-in answer on the page clock without delaying the click.
    await page.clock.setSystemTime(await page.evaluate(() => Date.now() + 31_000))
    await back.click()
    await expect.poll(() => held, { message: 'Back must request app state before the list is checked' }).toBe(true)
    await expect.poll(() => page.evaluate(readCommittedSettings), {
      message: 'while Back is held, the committed visit is still Providers',
    }).toEqual({ found: true, isLoading: true, view: undefined, tab: 'providers' })
    await expect(page.getByRole('heading', { name: 'Providers', level: 2 })).not.toBeVisible()
    await expect(page.getByRole('link', { name: 'Providers' })).toBeVisible()
    await expect(page).toHaveURL(/view=list/)

    releaseHold()
    const response = await stateResponse
    expect(await response.finished(), 'the held app-state body must finish without error').toBeNull()
    await expect.poll(() => page.evaluate(readCommittedSettings), {
      message: 'Back must commit view=list with loading finished',
    }).toEqual({ found: true, isLoading: false, view: 'list', tab: 'providers' })
    await expect(page.getByRole('heading', { name: 'Providers', level: 2 })).not.toBeVisible()
    await expect(page.getByRole('link', { name: 'Providers' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Providers' })).toHaveAttribute('aria-current', 'page')
    await expect(page).toHaveURL(/tab=providers/)
    await expect(page).toHaveURL(/view=list/)
  })
})

// U1-5 proof added on the hands-on cut 5a8c4355c0. DO NOT claim browser
// RED from the DOM-only unit checks: this exact coarse-pointer row must run
// on the rebuilt cut. All earlier G-04 cases and helpers remain unchanged.
test.describe('U1-5 — 390px real touch hit geometry (US-9 AS5, FR-070)', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

  test('switches, Settings back, Limits disclosure, Port and Sandbox remove address have non-overlapping 44x44 hit regions', async ({ page }) => {
    // This E2E stack uses dev_mode_bypass: adminWrap/RequireNotBypass answers
    // 503 for these two reads. This geometry row supplies GET fixtures only;
    // it does not claim the bypass gateway can load or save network policy.
    await page.route('**/api/v1/config/pending-restart', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({ json: [] satisfies PendingRestartEntry[] })
    })
    await page.goto(`${SETTINGS}?tab=gateway`)
    await expect(page.getByRole('heading', { name: 'Gateway', level: 2 })).toBeVisible()
    expect(await page.evaluate(() => window.matchMedia('(pointer: coarse)').matches),
      'instrument: hasTouch must really select coarse-pointer CSS').toBe(true)

    const assertTarget = async (control: ReturnType<Page['getByRole']>, name: string) => {
      await expect(control).toBeVisible()
      await control.scrollIntoViewIfNeeded()
      const hit = await control.evaluate((node) => {
        const rect = node.getBoundingClientRect()
        const before = window.getComputedStyle(node, '::before')
        const expanded = node.hasAttribute('data-ds-action') && before.content !== 'none'
          && before.content !== 'normal' && before.pointerEvents !== 'none' && before.position === 'absolute'
        const width = expanded ? Math.max(rect.width, Number.parseFloat(before.width) || 0) : rect.width
        const height = expanded ? Math.max(rect.height, Number.parseFloat(before.height) || 0) : rect.height
        const x = rect.x + rect.width / 2
        const y = rect.y + rect.height / 2
        // Corners just inside the required 44px square must hit THIS control,
        // not its neighbour or a clipped/covered region. No rounding up.
        const points = [[x, y], ...[-21.5, 21.5].flatMap((dx) => [-21.5, 21.5].map((dy) => [x + dx, y + dy]))]
        const misses = points.filter(([px, py]) => {
          const target = document.elementFromPoint(px, py)
          return target !== node && !node.contains(target)
        })
        return { width, height, misses }
      })
      expect(hit.width, `U1-5: ${name} hit width`).toBeGreaterThanOrEqual(44)
      expect(hit.height, `U1-5: ${name} hit height`).toBeGreaterThanOrEqual(44)
      expect(hit.misses, `U1-5: ${name} expanded target is not clipped or stolen by adjacent controls`).toEqual([])
    }

    await assertTarget(page.getByRole('switch', { name: 'Preview server' }), 'Preview server switch')
    await assertTarget(page.getByRole('button', { name: 'Settings', exact: true }), 'Settings back')
    await assertTarget(page.getByRole('spinbutton', { name: 'Port' }), 'Port input')
    await page.goto(`${SETTINGS}?tab=limits`)
    await assertTarget(page.getByRole('button', { name: 'Context and tool results' }), 'Limits disclosure')

    // Read-only HTTP fixture: make one custom-address remove control
    // reachable without editing the server's actual network policy.
    await page.route('**/api/v1/security/sandbox-config', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({ json: {
        mode: 'enforce', applied_mode: 'enforce', filesystem_model: 'confined',
        auto_approve: false, allowed_paths: [], workspace_path_guard: true,
        ssrf_enabled: true, ssrf_allow_internal: ['10.20.30.40'],
        ssrf: { enabled: true, allow_internal: ['10.20.30.40'] },
      } satisfies SandboxConfig })
    })
    await page.goto(`${SETTINGS}?tab=sandbox`)
    const advanced = page.getByRole('button', { name: 'Advanced (custom list)' })
    await expect(advanced).toBeVisible()
    if (await advanced.getAttribute('aria-expanded') !== 'true') await advanced.click()
    await assertTarget(page.getByRole('button', { name: 'Delete SSRF entry 10.20.30.40' }), 'Sandbox remove address')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      'U1-5/FR-070: no horizontal scroll at 390px').toBe(true)
  })
})

test.describe('US-9 — focus and stacked dialogs (FR-068, FR-069)', () => {
  test('FR-068: the skip link is the first Tab stop and moves focus without changing the address', async ({ page }) => {
    await openSettings(page)
    await page.keyboard.press('Tab')
    await expect(page.getByRole('link', { name: 'Skip to settings content' }),
      'RED (FR-068): the skip link must be the first Tab stop').toBeFocused()
    const addressBefore = page.url()
    await page.keyboard.press('Enter')
    await expect(page.locator('#settings-content'),
      'RED (FR-068): Enter must move focus to the section content').toBeFocused()
    expect(page.url(), 'FR-068: the address must not change').toBe(addressBefore)
  })

  test('FR-069: Escape closes the Discard-key confirm one at a time; Cancel keeps the typed key; focus returns inside the panel', async ({ page, adminApi }) => {
    // Existing global-setup/onboard-via-api seed, not a new provider or key.
    // The CI snapshot has connected rows with Edit, not Configure <provider>.
    // FR-069's oracle is exact opener/focus identity, regardless of that label.
    const response = await adminApi.get('/api/v1/providers')
    expect(response.ok(), `FR-069 provider prerequisite: ${response.status()}`).toBe(true)
    const providers = ProviderSchema.array().parse(await response.json())
    expect(providers.find((provider) => provider.id === E2E_PRIMARY.provider),
      'BLOCKED RED (FR-069): the existing onboarding seed must provide a key-configurable row').toMatchObject({
      id: E2E_PRIMARY.provider, auth_method: 'api_key',
    })
    await openSettings(page, '?tab=providers')
    const providerRow = page.getByTestId(`provider-row-${E2E_PRIMARY.provider}`)
    const configure = providerRow.getByTestId(`configure-btn-${E2E_PRIMARY.provider}`)
    await expect(configure, 'FR-069: the seeded provider must expose its real editor action').toBeVisible()
    const openerName = (await configure.innerText()).trim()
    // Exact accessible name inside the exact seeded row, never first-match.
    const opener = providerRow.getByRole('button', { name: openerName, exact: true })
    await opener.click()
    const sheet = page.getByTestId('provider-config-sheet')
    await expect(sheet, 'BLOCKED RED (FR-069): the Configure provider panel must open').toBeVisible()
    // Dirty the key so a close would discard it (FR-033 asks instead).
    const keyInput = sheet.locator('[data-testid^="api-key-input-"]')
    await keyInput.fill('sk-discard-check')

    // R4-06 premise, witnessed (not assumed): the key input actually holds
    // focus before the Escape that opens the inner confirm — FR-069's
    // "returning focus to the control that opened each" is only meaningful
    // if the opener really was the focused control the gesture came from.
    await expect(keyInput,
      'FR-069 premise: the key input holds focus before the Escape that opens the confirm').toBeFocused()

    await page.keyboard.press('Escape')
    await expect(page.getByTestId('discard-key-keep'),
      'RED (FR-033/FR-069): the Discard-key confirm must open over the panel').toBeVisible()
    await expect(sheet, 'the panel must stay open under the confirm').toBeVisible()

    // R2-05: the stacked confirm's Cancel keeps the typed key — the confirm
    // closes, the panel stays, the input still holds what was typed.
    await page.getByTestId('discard-key-keep').click()
    await expect(page.getByTestId('discard-key-keep'),
      'RED (FR-069): Cancel must close only the confirm').not.toBeVisible()
    await expect(sheet, 'RED (FR-069): Cancel must keep the panel open').toBeVisible()
    await expect(keyInput, 'RED (FR-069): Cancel must keep the typed key').toHaveValue('sk-discard-check')

    // Stacked again: Escape over the kept panel asks once more, and the next
    // Escape closes only the confirm — returning focus to the EXACT opener
    // (R3-06): the key input is the control that was focused when the confirm
    // opened (the close gesture came from it), so FR-069's "returning focus
    // to the control that opened each" names THAT control, not any tabbable
    // element inside the panel (the old oracle accepted any of them).
    // R4-06: that premise is WITNESSED before the gesture — focus is on the
    // key input again after the first Keep, so the next Escape provably
    // comes from the opener.
    await expect(keyInput,
      'FR-069 premise: after the first Keep, focus is back on the key input before the next Escape').toBeFocused()
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('discard-key-keep'),
      'RED (FR-069): Escape over the kept panel must ask again').toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('discard-key-keep'),
      'RED (FR-069): the first Escape must close only the confirm').not.toBeVisible()
    await expect(sheet, 'RED (FR-069): the panel must stay open when only the confirm closes').toBeVisible()
    await expect(keyInput,
      'RED (FR-069/R3-06): focus must return to the exact control that opened the confirm — the key input').toBeFocused()

    // Discard closes SEVERAL stacked dialogs at once (FR-069, clarified:
    // spec :1995, team-lead clarification 2026-11-21 — commit 993eecf061,
    // CHECK R4-06): one action tears the confirm AND its side panel down
    // together, so focus goes to the control that opened the OUTERMOST
    // dialog that closed — this panel's own Configure opener, still in the
    // section's row list. Replaces part 19's heading oracle (5dd3db78b9),
    // which read the first wording's "no dialog is left open" as the
    // heading arm's premise; the clarified rule names the outermost opener,
    // and the section heading applies ONLY when that control no longer
    // exists either. The heading arm is deliberately not exercised here:
    // no gesture in this suite removes the row's Configure button while its
    // sheet is open — FR-069's own one-at-a-time rule closes the sheet
    // before any such gesture — and the picker → connect flow restores
    // focus to the persistent Connect-a-provider control, so the arm has no
    // stable real witness in the UI (reported to team-lead; the build keeps
    // the focusHeading wiring for the arm).
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('discard-key-keep'),
      'the third Escape must ask once more before the Discard leg').toBeVisible()
    await page.getByTestId('discard-key-discard').click()
    // The premise, asserted before the focus oracle: one action closed the
    // confirm AND the panel — the stacked-closing case the clarified rule
    // writes down.
    await expect(page.getByTestId('discard-key-keep'),
      'FR-069 ruling premise: the confirm is closed').not.toBeVisible()
    await expect(sheet, 'FR-069 ruling premise: the panel is closed — both stacked dialogs closed at once').not.toBeVisible()
    await expect(opener,
      'RED (FR-069/R4-06 clarified): after one action closes the confirm and its side panel, focus must go to the control that opened the outermost dialog that closed — the exact seeded provider opener').toBeFocused()
  })

})

test.describe('US-9 — loading and motion (FR-065, FR-075)', () => {
  test('FR-065: eleven generic sections show Loading with a spinner and skeleton cards; Programs keeps S1 Skeleton rows (C-6)', async ({ page }) => {
    // Declared read seam: hold each section's own GETs before a cold SPA
    // entry. Hash-only navigation preserves the shell's fresh agents cache;
    // an already-answered read is not FR-065's pending-read premise.
    const sections: Array<{ section: string; tab: string; reads: string[] }> = [
      { section: 'Providers', tab: 'providers', reads: ['**/api/v1/providers', '**/api/v1/providers/default-model', '**/api/v1/integrations/providers'] },
      { section: 'Memory & recaps', tab: 'memory', reads: ['**/api/v1/settings/memory'] },
      { section: 'System agents', tab: 'system-agents', reads: ['**/api/v1/agents'] },
      { section: 'Third-party agents', tab: 'third-party-agents', reads: ['**/api/v1/settings/third-party-agents'] },
      { section: 'Limits', tab: 'limits', reads: ['**/api/v1/settings/context', '**/api/v1/performance'] },
      { section: 'Protection', tab: 'protection', reads: ['**/api/v1/gateway/god-mode', '**/api/v1/security/sandbox-config', '**/api/v1/security/rate-limits', '**/api/v1/security/prompt-guard'] },
      { section: 'Sandbox & network', tab: 'sandbox', reads: ['**/api/v1/security/sandbox-status', '**/api/v1/security/sandbox-config'] },
      { section: 'Keys & secrets', tab: 'keys', reads: ['**/api/v1/credentials'] },
      { section: 'Gateway', tab: 'gateway', reads: ['**/api/v1/config', '**/api/v1/status'] },
      { section: 'Data & retention', tab: 'data', reads: ['**/api/v1/settings/retention', '**/api/v1/storage/stats'] },
      { section: 'About', tab: 'about', reads: ['**/api/v1/about', '**/api/v1/version'] },
    ]
    for (const { section, tab, reads } of sections) {
      await page.goto('about:blank')
      let release: (() => void) | undefined
      let heldReads = 0
      const held = new Promise<void>((resolve) => { release = resolve })
      const hold = async (route: Route): Promise<void> => {
        if (route.request().method() !== 'GET') return route.continue()
        heldReads += 1
        await held
        await route.continue()
      }
      for (const pattern of reads) await page.route(pattern, hold)
      try {
        await openSettings(page, `?tab=${tab}`)
        await expect.poll(() => heldReads, { message: `FR-065 premise: ${section} has an unanswered read` }).toBeGreaterThan(0)
        await expect(page.getByText(`Loading ${section}…`),
          `RED (FR-065): ${section} must show Loading <section>… while its reads answer`).toBeVisible()
        // FR-065: a spinner AND skeleton cards during the load.
        const spinner = page.locator('#settings-content .animate-spin')
        await expect(spinner.first(), `RED (FR-065): ${section}'s loading state must carry a spinner`).toBeVisible()
        // Catalogued Skeleton appears after motion.loading.delay (400ms).
        // Match skeleton.stories.tsx's 5s browser observation bound; the kit's
        // fake-clock tests own the exact delay, not this held-read journey.
        await expect.poll(
          () => page.locator('#settings-content [data-slot="skeleton"], #settings-content .skeleton-shimmer, #settings-content [class*="skeleton"]').count(),
          { message: `RED (FR-065): ${section}'s loading state must show skeleton cards`, timeout: 5_000 },
        ).toBeGreaterThan(0)

        release?.()
        await expect(page.getByRole('heading', { name: section, level: 2 })).toBeVisible({ timeout: 10_000 })
        await expect(page.getByText(`Loading ${section}…`)).not.toBeVisible()
      } finally {
        release?.()
        for (const pattern of reads) await page.unroute(pattern, hold)
      }
    }
  })

  test('FR-075: under reduced motion the spinner rotation, skeleton pulse and the list row highlight stop', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' })
    let release: (() => void) | undefined
    const held = new Promise<void>((resolve) => { release = resolve })
    await page.route('**/api/v1/settings/retention', async (route) => {
      await held
      await route.continue()
    })
    await openSettings(page, '?tab=data')
    await expect(page.getByText('Loading Data & retention…')).toBeVisible()

    // FR-075: Skeleton pulse, spinner rotation and row highlight MUST stop —
    // computed animation must be off for every animated element in the
    // loading state.
    const animated = await page.evaluate(() => {
      const nodes = Array.from(document.querySelectorAll<HTMLElement>('#settings-content *'))
      return nodes
        .map((el) => ({ el, name: getComputedStyle(el).animationName }))
        .filter((x) => x.name && x.name !== 'none')
        .map((x) => ({ name: x.name, cls: x.el.className?.toString().slice(0, 60) ?? '' }))
    })
    expect(animated,
      'RED (FR-075): no animation may run in the loading state under reduced motion').toEqual([])

    release?.()
    await expect(page.getByRole('heading', { name: 'Data & retention', level: 2 })).toBeVisible({ timeout: 10_000 })

    // FR-075 (R4-05): the row highlight the spec names is the flash on the
    // setting row a person reaches from a Settings SEARCH RESULT or a deep
    // link — driven here through the real search jump onto the Port row.
    // Under reduced motion the row is still scrolled into view and MARKED
    // (the mark reaching assistive tech), and no highlight layer — the row
    // or either pseudo-element — may animate. Replaces the R3-06 locator
    // (`getByLabel('Port')` → ancestor `[data-settings-field]`), which named
    // an attribute the Gateway rows do not carry; the replaced assertions
    // cite FR-075's clarified definition (spec :2001, team-lead
    // clarification 2026-11-21, CHECK R4-05). The `data-settings-row*`
    // names are the build's selectors, not the oracle.
    await page.getByRole('searchbox', { name: 'Search settings', exact: true }).fill('port')
    // A fuzzy search can return other settings first; FR-075 targets Port.
    await page.getByTestId('settings-search-results').getByRole('link')
      .filter({ has: page.getByText('Port', { exact: true }) }).click()
    await expect(page.getByRole('heading', { name: 'Gateway', level: 2 })).toBeVisible({ timeout: 10_000 })
    const row = page.locator('[data-settings-row="port"]')
    await expect(row, 'RED (FR-075/R4-05): the searched row must exist in the opened section').toBeVisible()
    await expect(row,
      'RED (FR-075/R4-05): under reduced motion the reached row must still be MARKED').toHaveAttribute('data-settings-row-target')
    await expect(row,
      'RED (FR-075/R4-05): the mark must reach assistive tech (aria-current)').toHaveAttribute('aria-current', 'true')
    const highlightAnimated = await row.evaluate((el) => [
      getComputedStyle(el).animationName,
      getComputedStyle(el, '::before').animationName,
      getComputedStyle(el, '::after').animationName,
    ].filter((name) => name && name !== 'none'))
    expect(highlightAnimated,
      'RED (FR-075/R4-05): the searched setting row\'s highlight must not animate under reduced motion').toEqual([])
  })

  test('FR-075 (R4-05): the searched setting-row flash runs once under normal motion — the positive witness the reduced-motion check needs', async ({ page }) => {
    // Without this witness a MISSING row highlight would pass the
    // reduced-motion check vacuously (nothing there cannot animate). FR-075
    // names a row highlight, so under normal motion the reached row must
    // actually run one; its absence is a production finding, not a pass.
    // Same real trigger as the reduced-motion leg: the search jump onto the
    // Port row. FR-075 (spec :2001, CHECK R4-05): the flash runs ONCE, so
    // the witness pins a running animation AND its one-iteration count — a
    // persistent or looping glow is not the flash the spec names.
    await openSettings(page)
    await page.getByRole('searchbox', { name: 'Search settings', exact: true }).fill('port')
    // A fuzzy search can return other settings first; FR-075 targets Port.
    await page.getByTestId('settings-search-results').getByRole('link')
      .filter({ has: page.getByText('Port', { exact: true }) }).click()
    await expect(page.getByRole('heading', { name: 'Gateway', level: 2 })).toBeVisible({ timeout: 10_000 })
    const row = page.locator('[data-settings-row="port"]')
    await expect(row, 'RED (FR-075/R4-05): the searched row must exist in the opened section').toBeVisible()
    await expect(row,
      'RED (FR-075/R4-05): the reached row must be MARKED under normal motion').toHaveAttribute('data-settings-row-target')
    const highlight = await row.evaluate((el) => [
      getComputedStyle(el).animationName,
      getComputedStyle(el, '::before').animationName,
      getComputedStyle(el, '::after').animationName,
    ].filter((name) => name && name !== 'none'))
    expect(highlight,
      'RED (FR-075/R4-05): the searched setting row must carry a highlight animation under normal motion — without it the reduced-motion check passes vacuously').not.toEqual([])
    const iterations = await row.evaluate((el) => getComputedStyle(el).animationIterationCount)
    expect(iterations,
      'FR-075: the flash runs once — the highlight must be a one-iteration animation, not a persistent or looping glow').toBe('1')
  })

})

test.describe('US-9 — restart and cross-links (FR-063, FR-109)', () => {
  test('FR-063 (G-10 new-address leg): restarted=1 says the gateway restarted on an empty list, shows the banner when a key is still listed', async ({ page }) => {
    // Declared read seam: this leg is driven on the new address, where the
    // real gateway would answer; the suite intercepts only the
    // pending-restart read. The full G-10 direct/proxy restart journey (a
    // real restart on a production-served build) stays the hands-on row.
    const listed = JSON.stringify([
      { key: 'gateway.port', persisted_value: 8080, applied_value: 8081, reason: 'restart_required' },
    ])
    await page.route('**/api/v1/config/pending-restart', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({ status: 200, contentType: 'application/json', body: '[]' })
    })
    await openSettings(page, '?tab=gateway&restarted=1')
    await expect(page.getByTestId('settings-restarted'),
      'RED (FR-063): at the new address with an empty pending list, Settings must say the gateway restarted').toBeVisible()
    await expect(page.getByTestId('settings-restart-banner')).toHaveCount(0)

    await page.route('**/api/v1/config/pending-restart', async (route) => {
      if (route.request().method() !== 'GET') return route.continue()
      await route.fulfill({ status: 200, contentType: 'application/json', body: listed })
    })
    // R2-05: the non-empty leg is driven on the new address too — arrived
    // with restarted=1, the still-listed key must win: the banner shows and
    // the restarted notice stays away (FR-063's reconciliation is by the
    // pending list, not by the URL alone).
    await openSettings(page, '?tab=gateway&restarted=1')
    await expect(page.getByTestId('settings-restarted')).toHaveCount(0)
    await expect(page.getByTestId('settings-restart-banner'),
      'RED (FR-063): with the key still listed, the banner must show instead — even when the address carries restarted=1').toBeVisible()
  })

  test.describe('FR-109 real person-session setup', () => {
    test.use({ settingsPersonSession: true })

    test('FR-109: an external worker\'s Runtime tab links to program settings; following it leaves no overlay over Settings', async ({ page, adminApi }) => {
      const owned: string[] = []
      const failures: unknown[] = []
      try {
        // The original CI trace confirms both creates succeeded. The failure
        // was a fresh active-workspace query made BEFORE the out-of-band seed.
        // Seed through the existing shared-cookie fixture before SPA startup,
        // never modify React Query or fake the Team/read response.
        const workerResp = await adminApi.post('/api/v1/agents', {
          data: {
            type: 'subagent_3p',
            name: `Settings FR-109 worker ${Date.now()}`,
            description: 'settings-redesign FR-109 fixture worker',
            executor: { cli: 'codex' },
          } satisfies AgentCreateRequestSubagent3p,
        })
        expect(workerResp.ok(), `POST /agents failed: ${workerResp.status()} ${await workerResp.text()}`).toBe(true)
        const worker = AgentSchema.parse(await workerResp.json())
        owned.push(`/api/v1/agents/${worker.id}`)
        const workspaceResp = await adminApi.post('/api/v1/workspaces', {
          data: { name: `Settings FR-109 ${worker.id}`, core_team: [worker.id] } satisfies WorkspaceCreateRequest,
        })
        expect(workspaceResp.ok(), `POST /workspaces failed: ${workspaceResp.status()} ${await workspaceResp.text()}`).toBe(true)
        const workspace = WorkspaceSchema.parse(await workspaceResp.json())
        // Workspace first in cleanup; deleting an agent can change its team's revision.
        owned.unshift(`/api/v1/workspaces/${workspace.id}`)
        expect(workspace.core_team, 'FR-109: the real workspace owns exactly our external worker').toEqual([worker.id])
        const saved = await adminApi.get(`/api/v1/workspaces/${workspace.id}`)
        expect(saved.ok(), 'FR-109: the seeded workspace must read back before opening the SPA').toBe(true)
        expect(WorkspaceSchema.parse(await saved.json())).toMatchObject({ id: workspace.id, core_team: [worker.id] })
        const active = await adminApi.get('/api/v1/workspaces?status=active')
        expect(active.ok(), 'FR-109: the real active-workspace list must load').toBe(true)
        expect(WorkspaceSchema.array().parse(await active.json()).find((item) => item.id === workspace.id),
          'FR-109: the seed must be in the list the workspace shell reads').toMatchObject({ core_team: [worker.id] })

        // First SPA entry is AFTER the seed, so its real list cannot predate it.
        await openSettings(page, '?tab=system-agents')
        // Side-panel-shell spec URL contract: Team is a panel on Chat. Its
        // real card Actions → Edit still drives the one shared agent editor.
        await page.goto(`/#/workspaces/${workspace.id}/chat?panel=team`)
        // #2063 (the one shared R2 step): the external worker is a
        // subagent_3p — open the Workers group; a collapsed group renders no
        // cards.
        await openTeamListGroupForAgent((groupName) => page.getByRole('button', { name: groupName }), teamListKindOf(worker.type))
        const card = page.getByTestId(`team-card-${worker.id}`)
        await expect(card,
          'BLOCKED RED (FR-109): the external worker\'s card must render on the Team tab').toBeVisible()
        await page.getByTestId(`team-card-actions-${worker.id}`).click()
        await page.getByRole('button', { name: `Edit ${worker.name}`, exact: true }).click()
        const runtime = page.getByTestId('tab-runtime')
        await expect(runtime,
          'BLOCKED RED (FR-109): the external worker must expose the Runtime tab').toBeVisible()
        await runtime.click()
        const programLink = page.getByTestId('profile-program-settings-link')
        await expect(programLink,
          'BLOCKED RED (FR-109): the Runtime tab must expose its program-settings link').toBeVisible()
        await programLink.click()
        await expect(page.getByRole('heading', { name: 'Third-party agents', level: 2 })).toBeVisible()
        const overlayOver = await page.evaluate(() => {
          const el = document.elementFromPoint(window.innerWidth / 2, window.innerHeight / 2)
          return !!el && !!el.closest('[role="dialog"], [role="alertdialog"], [data-radix-popper-content-wrapper]')
        })
        expect(overlayOver,
          'RED (FR-109): no overlay may remain over Settings after following the panel link').toBe(false)
      } catch (error) {
        failures.push(error)
      } finally {
        // Attempt EVERY owned deletion even after a product assertion fails.
        // Real writes use fresh revisions; cleanup failure never turns green.
        for (const endpoint of owned) {
          try {
            const current = await adminApi.get(endpoint)
            expect(current.ok(), `FR-109 cleanup read ${endpoint}: ${current.status()}`).toBe(true)
            const record = endpoint.startsWith('/api/v1/workspaces/')
              ? WorkspaceSchema.parse(await current.json())
              : AgentSchema.parse(await current.json())
            const removed = await adminApi.delete(`${endpoint}?${new URLSearchParams({ revision: record.revision })}`)
            expect(removed.ok(), `FR-109 cleanup delete ${endpoint}: ${removed.status()}`).toBe(true)
            expect((await adminApi.get(endpoint)).status(), `FR-109 cleanup must remove ${endpoint}`).toBe(404)
          } catch (error) {
            failures.push(error)
          }
        }
      }
      if (failures.length) throw new AggregateError(failures, 'FR-109 journey or owned-resource cleanup failed')
    })
  })
})
