/**
 * signed-in-browsers.spec.ts — Settings #1519 lane C, signed-in browsers #1096.
 *
 * Test Implementation Order row 28: E2E over the hands-on rows marked
 * "stable", targeted file only. This file drives the model-free halves of
 * those rows; the halves that need a scripted REST login or a real agent
 * turn stay with the hands-on UAT lane (G-19's #1595 REST-driver half and
 * G-20's 11 scripted jars: specs may not POST /api/v1/auth/login —
 * scripts/check-e2e-login-crosstalk.sh; G-22's agent-turn-continues and
 * queued/sent-message variants, G-24 and G-27's mail previews: live model
 * and mail-* preconditions). Second and third browsers sign in through the
 * REAL login form via the shared fixtures/login.ts helper.
 *
 * Rows covered here:
 *   - G-23 (US-8 AS1–AS8, stable): Sign-in reached from a bookmark
 *     (?tab=signin), from the old link (?tab=devices) and from Settings
 *     search ("browsers"); End with its confirmation and the keyboard rules
 *     (Enter opens, Escape cancels, focus returns); Sign out other browsers
 *     with the counted outcome; ending an already-ended row from a stale
 *     tab (404); phone-width reflow.
 *   - G-22 notice core (US-7 AS7, FR-097, FR-104, stable): B on a chat with
 *     a typed draft and its chat socket open; A ends B; B lands on the
 *     sign-in screen with the count notice and no error page; after signing
 *     in again B is back on the same chat.
 *   - G-19 UI half (US-7 AS1–AS2, stable): A and B (separate profiles) both
 *     work; manual Sign out on A ends only A.
 *
 * Labels: contexts B and C carry distinct User-Agents so the section's
 * rows are addressable by name (D-16 derives the label from the UA).
 *
 * RED on the pre-#1096 base: `?tab=signin` opens Providers (the section
 * does not exist), the second login kills the first browser (single-slot),
 * and the sign-in screen has no count notice — every row fails on those
 * missing behaviours, never on harness defects.
 *
 * Shard hygiene: the afterAll re-establishes the shared admin session and
 * rewrites OMNIPUS_AUTH_FILE (the auth.spec.ts pattern) so the base's
 * single-slot login — which B's and C's sign-ins here perform — cannot
 * leave later specs in this shard a dead shared cookie.
 */

import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test'
import { loginAs } from './fixtures/login'

const SETTINGS = '/#/settings'
const BASE = process.env.OMNIPUS_URL || 'http://localhost:6060'

const UA_CHROME_LINUX =
  'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36'
const UA_SAFARI_MAC =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15'

test.setTimeout(120_000)

/** Opens Settings on a tab and waits for the section heading. */
async function openSettings(page: Page, search: string, section: string) {
  await page.goto(`${SETTINGS}${search}`)
  await expect(page.getByRole('heading', { name: section, level: 2 })).toBeVisible({
    timeout: 15_000,
  })
}

/**
 * Signs an ADDITIONAL browser in on a fresh context (its own cookie jar)
 * through the real login form. `userAgent` gives the row a distinct D-16
 * label.
 */
async function secondBrowser(
  browser: Browser,
  userAgent: string,
): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({ baseURL: BASE, userAgent })
  const page = await context.newPage()
  await loginAs(page, 'admin', 'admin123')
  await expect(page.getByRole('banner')).toBeVisible({ timeout: 15_000 })
  return { context, page }
}

/** The End buttons of rows that are not this browser. */
function otherEndButtons(page: Page) {
  return page.getByRole('button', { name: /^End / })
}

async function confirmEnd(page: Page) {
  await expect(page.getByText("End this browser's sign-in?")).toBeVisible()
  await page.getByRole('button', { name: 'End sign-in' }).click()
}

async function confirmBulk(page: Page) {
  await expect(page.getByText('Sign out other browsers?')).toBeVisible()
  await page.getByRole('button', { name: 'Sign out other browsers', exact: true }).click()
}

test.describe('G-23 — the Sign-in section (US-8, FR-103)', () => {
  test('reached from a bookmark (?tab=signin) and from the old link (?tab=devices)', async ({
    page,
  }) => {
    await openSettings(page, '?tab=signin', 'Sign-in')
    await expect(page.getByText('This browser')).toBeVisible({ timeout: 15_000 })
    await openSettings(page, '?tab=devices', 'Sign-in')
  })

  test('reached from Settings search ("browsers")', async ({ page }) => {
    await page.goto(SETTINGS)
    await expect(page.getByRole('heading', { name: 'Settings', level: 2 })).toBeVisible()
    await page.getByPlaceholder(/search/i).fill('browsers')
    await page.getByText('Signed-in browsers').first().click()
    await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible({
      timeout: 15_000,
    })
  })

  test('End with its confirmation; keyboard opens it, Escape cancels with focus returned, confirming removes the row', async ({
    page,
    browser,
  }) => {
    const { context, page: b } = await secondBrowser(browser, UA_SAFARI_MAC)
    try {
      await openSettings(page, '?tab=signin', 'Sign-in')
      const endButton = otherEndButtons(page)
      await expect(endButton, 'exactly the other browser has an End button').toHaveCount(1)

      // Keyboard-only: focus the End button, Enter opens the confirmation.
      await endButton.focus()
      await page.keyboard.press('Enter')
      await expect(page.getByText("End this browser's sign-in?")).toBeVisible()
      // Escape cancels and returns focus to the button that opened it.
      await page.keyboard.press('Escape')
      await expect(endButton, 'focus returns to the End button').toBeFocused()

      // Confirming acts at once: the row goes.
      await endButton.focus()
      await page.keyboard.press('Enter')
      await confirmEnd(page)
      await expect(
        page.getByText('Safari on macOS is signed out.'),
        'D-17 row 1: the exact inline outcome',
      ).toBeVisible({ timeout: 15_000 })
      await expect(otherEndButtons(page)).toHaveCount(0, { timeout: 15_000 })

      // The ended browser's next request refuses: it lands on the sign-in screen.
      await b.goto('/#/')
      await expect(b).toHaveURL(/\/#\/login/, { timeout: 20_000 })
    } finally {
      await context.close()
    }
  })

  test('Sign out other browsers announces the counted outcome; a stale tab End answers already-signed-out', async ({
    page,
    browser,
  }) => {
    const b = await secondBrowser(browser, UA_CHROME_LINUX)
    const c = await secondBrowser(browser, UA_SAFARI_MAC)
    try {
      // B's tab witnesses the full list and then goes stale.
      await openSettings(b.page, '?tab=signin', 'Sign-in')
      await expect(b.page.getByRole('button', { name: 'End Safari on macOS' })).toBeVisible({
        timeout: 15_000,
      })

      // A bulk-signs the others out.
      await openSettings(page, '?tab=signin', 'Sign-in')
      await page.getByRole('button', { name: 'Sign out other browsers…' }).click()
      await confirmBulk(page)
      await expect(
        page.getByText('2 other browsers are signed out.'),
        'D-17 row 6: the counted outcome',
      ).toBeVisible({ timeout: 15_000 })

      // B's stale tab still lists C; ending that already-ended row answers
      // 404 → the exact already-signed-out text (D-17 row 2).
      await b.page.getByRole('button', { name: 'End Safari on macOS' }).click()
      await expect(b.page.getByText('That browser was already signed out.')).toBeVisible({
        timeout: 15_000,
      })
    } finally {
      await b.context.close()
      await c.context.close()
    }
  })

  test('phone width: the rows reflow and the actions stay reachable', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await openSettings(page, '?tab=signin', 'Sign-in')
    await expect(page.getByText('This browser')).toBeVisible({ timeout: 15_000 })
    await expect(
      page
        .getByRole('button', { name: 'Sign out other browsers…' })
        .or(otherEndButtons(page).first()),
    ).toBeVisible()
  })
})

test.describe('G-22 notice core — ended browser lands on sign-in with the counts (FR-097, FR-104)', () => {
  test('a typed draft is counted; the ended browser returns to the same chat after signing in', async ({
    page,
    browser,
  }) => {
    // The default workspace roots B's chat.
    const wsResp = await page.request.get('/api/v1/workspaces')
    expect(wsResp.status()).toBe(200)
    const wsList = (await wsResp.json()) as
      | Array<{ id: string }>
      | { workspaces?: Array<{ id: string }> }
    const first = Array.isArray(wsList) ? wsList[0] : wsList.workspaces?.[0]
    const wsId: string | undefined = first?.id
    expect(wsId, 'a workspace exists to root the chat').toBeTruthy()

    const { context, page: b } = await secondBrowser(browser, UA_SAFARI_MAC)
    try {
      // B on chat X with a typed draft (nothing sent): notKept = 1. The chat
      // page holds B's chat socket open.
      await b.goto(`/#/workspaces/${wsId}/chat`)
      const chatInput = b.getByTestId('chat-input')
      await expect(chatInput).toBeVisible({ timeout: 20_000 })
      await chatInput.pressSequentially('draft that must be counted')

      // A ends B through the section.
      await openSettings(page, '?tab=signin', 'Sign-in')
      await otherEndButtons(page).click()
      await confirmEnd(page)

      // B's socket closes and B lands on the sign-in screen within 15 s,
      // with the notice and no error page in between.
      await expect(b).toHaveURL(/\/#\/login/, { timeout: 20_000 })
      await expect(
        b.getByText('1 message you had not sent was not kept.'),
        'FR-097: the notice counts the typed draft',
      ).toBeVisible({ timeout: 15_000 })
      await expect(b.getByText('Sign in to continue.')).toBeVisible()
      await expect(b.getByText(/Something went wrong/)).toHaveCount(0)

      // Signing in again returns B to chat X (FR-104 consumeLoginReturn).
      await loginAs(b, 'admin', 'admin123')
      await expect(b).toHaveURL(new RegExp(wsId!), { timeout: 20_000 })
    } finally {
      await context.close()
    }
  })
})

test.describe('G-19 UI half — two browsers stay signed in; Sign out ends only this one', () => {
  test('A and B both work; Sign out on A leaves B signed in', async ({ page, browser }) => {
    const { context, page: b } = await secondBrowser(browser, UA_CHROME_LINUX)
    try {
      // Both browsers are live at once (the set, not a single slot).
      await openSettings(page, '?tab=signin', 'Sign-in')
      await expect(page.getByText('This browser')).toBeVisible({ timeout: 15_000 })
      await b.goto('/#/')
      await expect(b.getByRole('banner')).toBeVisible({ timeout: 15_000 })

      // Manual Sign out on A: only A goes to the sign-in screen.
      await page.getByRole('button', { name: 'Show sidebar' }).click()
      await page.locator('[data-testid="sidebar-profile-trigger"]').click()
      await page.getByRole('menuitem', { name: 'Sign out' }).click()
      await expect(page).toHaveURL(/\/#\/login/, { timeout: 20_000 })

      // B still works (Sign out ends this browser only).
      await b.goto('/#/')
      await expect(b.getByRole('banner')).toBeVisible({ timeout: 15_000 })
      await expect(b).not.toHaveURL(/\/#\/login/)
    } finally {
      await context.close()
    }
  })
})

test.afterAll(async ({ browser }) => {
  // Re-establish the shared admin session: the second and third sign-ins in
  // these rows replaced the single-slot hash on the pre-#1096 base, which
  // would leave later specs in this shard a dead shared cookie (the
  // login-crosstalk incident).
  const context = await browser.newContext({ baseURL: BASE })
  const page = await context.newPage()
  await page.goto('/')
  await loginAs(page, 'admin', 'admin123')
  const authFile = process.env.OMNIPUS_AUTH_FILE
  if (authFile) {
    await context.storageState({ path: authFile })
  }
  await context.close()
})
