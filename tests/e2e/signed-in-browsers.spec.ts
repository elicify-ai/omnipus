/**
 * signed-in-browsers.spec.ts — signed-in-browsers-spec.md, RED (written, not
 * run here: this tree has no product to drive — the brief says write the
 * stable rows and never run them).
 *
 * Test Plan stable rows G-19, G-20, G-22, G-23, G-24, G-27 — the rows this
 * spec converts into automated end-to-end tests (hands-on pipeline: "convert
 * stable rows into automated end-to-end tests over time"). The hands-on
 * campaign itself runs on the cut commit with uat-tester/uat-validator lanes;
 * this file is the automated surface the e2e shards own from the landing
 * onwards.
 *
 * The #598 fixture rule (Chief Architect ruling, 19 Dec): the shared e2e
 * sign-in must survive 10 further sign-ins in the same run, the cap stays 10,
 * and no test raises it. Eviction is by last use (D-5), so the G-20 rows keep
 * the shared sign-in USED between scripted sign-ins — it is never the one
 * used longest ago. No test here raises the cap; the list rows assert
 * max_sessions === 10.
 *
 * Shard note for GREEN reconciliation: the destructive rows (bulk sign-out,
 * password change) act on the whole admin account. The hands-on plan gives
 * each lane its own account; in the e2e shard plan this file needs its own
 * gateway instance (or the solo shard) so it cannot end another shard's
 * session mid-row. Within the file the rows run serially and in order.
 *
 * Oracles (spec, never code): D-5 (eviction), FR-083/FR-087, FR-092 (G-27),
 * FR-097/FR-105 (G-22 notices), FR-103 (G-23 entry points), the 15-second
 * close (FR-084) and the "no error page in between" rule.
 */

import { expect, request as playwrightRequest, type APIRequestContext, type BrowserContext, type Page } from '@playwright/test'
import { test } from './fixtures/console-errors'
import { loginAs } from './fixtures/login'

test.describe.configure({ mode: 'serial' })

const SESSION_COOKIE = 'omnipus-session'
const LIST_PATH = '/api/v1/auth/browser-sessions'
const OTHERS_PATH = '/api/v1/auth/browser-sessions/sign-out-others'

/** One scripted sign-in: its own request context (its own cookie jar). */
async function scriptedSignIn(username: string, password: string) {
  // The module-level request factory mints an isolated APIRequestContext per
  // call (each jar its own cookies); the `request` fixture is one shared jar
  // for the whole test and cannot mint new ones.
  const jar = await playwrightRequest.newContext()
  const res = await jar.post('/api/v1/auth/login', {
    data: { username, password },
  })
  expect(res.status(), 'a scripted sign-in must succeed').toBe(200)
  const cookie = res
    .headersArray()
    .find((h) => h.name.toLowerCase() === 'set-cookie' && h.value.startsWith(`${SESSION_COOKIE}=`))
  expect(cookie, 'the scripted sign-in must set the session cookie').toBeTruthy()
  const value = cookie!.value.split(';')[0].split('=')[1]
  return { jar, cookieValue: value }
}

/** The list through a scripted jar's cookie (the jars' observable). */
async function listVia(jar: APIRequestContext, cookieValue: string) {
  return jar.get(LIST_PATH, {
    headers: { Cookie: `${SESSION_COOKIE}=${cookieValue}` },
  })
}

async function expectSignedIn(jar: APIRequestContext, cookieValue: string, what: string) {
  const res = await listVia(jar, cookieValue)
  expect(res.status(), what).toBe(200)
  await res.dispose()
}

async function expectSignedOut(jar: APIRequestContext, cookieValue: string, what: string) {
  const res = await listVia(jar, cookieValue)
  expect(res.status(), what).toBe(401)
  await res.dispose()
}

async function cookieValueOf(context: BrowserContext): Promise<string> {
  const cookies = await context.cookies()
  const session = cookies.find((c) => c.name === SESSION_COOKIE)
  expect(session, 'the browser context must carry the session cookie').toBeTruthy()
  return session!.value
}

/** The Settings → Sign-in section, reached through the shell. */
async function openSignInSection(page: Page) {
  await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Sign-in' }).click()
  await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible()
}

async function confirmDialog(page: Page, buttonName: string) {
  await page.getByRole('dialog').getByRole('button', { name: buttonName }).click()
}

// ── G-19 ─────────────────────────────────────────────────────────────────────

test.describe('G-19 — two browsers, Sign out, and the #1595 cookie jars', () => {
  test('A signs out; B stays; a REST driver and a browser keep each other signed in', async ({ browser }) => {
    // Two separate browser profiles (contexts), one shared account.
    const ctxA = await browser.newContext()
    const ctxB = await browser.newContext()
    const pageA = await ctxA.newPage()
    const pageB = await ctxB.newPage()
    await loginAs(pageA, 'admin', 'admin123')
    await loginAs(pageB, 'admin', 'admin123')
    const aCookie = await cookieValueOf(ctxA)
    const bCookie = await cookieValueOf(ctxB)

    // US-7 AS1: both browsers are signed in at once (the list holds both,
    // exactly one current).
    const listA = await pageA.request.get(LIST_PATH)
    expect(listA.status()).toBe(200)
    const listBody = (await listA.json()) as { sessions: Array<{ id: string; current: boolean }>; max_sessions: number }
    expect(listBody.max_sessions).toBe(10)
    expect(listBody.sessions.filter((s) => s.current)).toHaveLength(1)

    // Sign out on A through the account menu (US-7 AS3 path).
    await pageA.getByRole('button', { name: 'Sign out' }).click()
    await expect(pageA).toHaveURL(/#\/login/)
    await expectSignedOut(pageA.request, aCookie, 'A must be signed out after its Sign out')
    await expectSignedIn(pageB.request, bCookie, 'B must stay signed in (Q2 A: Sign out ends this browser only)')

    // The #1595 setup: a REST driver signs in and keeps its cookie jar…
    const driver = await scriptedSignIn('admin', 'admin123')
    await expectSignedIn(driver.jar, driver.cookieValue, '#1595: the driver is signed in')
    // …a browser signs in…
    const ctxC = await browser.newContext()
    const pageC = await ctxC.newPage()
    await loginAs(pageC, 'admin', 'admin123')
    // …and the driver signs in again: after each step both answer 200.
    const driver2 = await scriptedSignIn('admin', 'admin123')
    await expectSignedIn(driver2.jar, driver2.cookieValue, '#1595: the re-signed-in driver works')
    await expectSignedIn(pageC.request, await cookieValueOf(ctxC), '#1595: the browser still works')

    await ctxA.close()
    await ctxB.close()
    await ctxC.close()
  })
})

// ── G-20 ─────────────────────────────────────────────────────────────────────

test.describe('G-20 — the cap and eviction (scripted jars)', () => {
  test('11 jars: the one used longest ago is signed out, the other 10 remain', async ({ browser }) => {
    // Setup: end every other session so this row's board is exact. (This is
    // the bulk sign-out the row needs; the shard note at the top covers why
    // the file must run on its own gateway instance.)
    const ctx = await browser.newContext()
    const page = await ctx.newPage()
    await loginAs(page, 'admin', 'admin123')
    const clear = await page.request.post(OTHERS_PATH)
    expect(clear.status(), 'the setup bulk sign-out must succeed').toBe(200)
    await clear.dispose()

    // J1..J9 take the board to exactly 10 sessions (base browser + 9 jars).
    const jars: Array<{ jar: APIRequestContext; cookieValue: string }> = []
    for (let i = 0; i < 9; i++) {
      jars.push(await scriptedSignIn('admin', 'admin123'))
    }
    // Use J1, J2, J4..J9 once each in that order — J3 is never used — and
    // then use the base browser once more (it stays the most recently used,
    // the #598 rule's own protection).
    for (const [i, j] of jars.entries()) {
      if (i === 2) continue
      await expectSignedIn(j.jar, j.cookieValue, `J${i + 1} used once`)
    }
    const baseList = await page.request.get(LIST_PATH)
    expect(baseList.status(), 'the base browser is used last before the 11th sign-in').toBe(200)
    const baseBody = (await baseList.json()) as { max_sessions: number }
    expect(baseBody.max_sessions).toBe(10)

    // The 11th sign-in ends the one used longest ago: J3.
    const j10 = await scriptedSignIn('admin', 'admin123')
    await expectSignedOut(jars[2].jar, jars[2].cookieValue, 'D-5: J3 (used longest ago) is signed out')
    for (const [i, j] of jars.entries()) {
      if (i === 2) continue
      await expectSignedIn(j.jar, j.cookieValue, `J${i + 1} remains after the eviction`)
    }
    await expectSignedIn(j10.jar, j10.cookieValue, 'the 11th sign-in works')
    await expectSignedIn(page.request, await cookieValueOf(ctx), 'the base browser survives (rider #598)')

    await ctx.close()
  })

  test('#598 fixture rule: the shared sign-in survives 10 further sign-ins, the cap stays 10', async ({ browser }) => {
    const ctx = await browser.newContext()
    const page = await ctx.newPage()
    await loginAs(page, 'admin', 'admin123')

    // Ten further scripted sign-ins in the same run, each followed by a use
    // of the shared sign-in — it is never the one used longest ago.
    for (let i = 0; i < 10; i++) {
      await scriptedSignIn('admin', 'admin123')
      const use = await page.request.get(LIST_PATH)
      expect(use.status(), `the shared sign-in still works after ${i + 1} further sign-ins`).toBe(200)
      await use.dispose()
    }
    // The cap stayed 10; no test raised it.
    const list = await page.request.get(LIST_PATH)
    expect(list.status()).toBe(200)
    const body = (await list.json()) as { max_sessions: number }
    expect(body.max_sessions).toBe(10)
    await ctx.close()
  })
})

// ── G-22 ─────────────────────────────────────────────────────────────────────

test.describe('G-22 — ending a live browser: sockets, notice, return place', () => {
  test('ending B from A closes its socket ≤15 s, lands it on sign-in with the notice, and keeps the chat', async ({ browser }) => {
    const ctxA = await browser.newContext()
    const ctxB = await browser.newContext()
    const pageA = await ctxA.newPage()
    const pageB = await ctxB.newPage()
    await loginAs(pageA, 'admin', 'admin123')
    await loginAs(pageB, 'admin', 'admin123')

    // B: a chat with one sent message, one typed-but-unsent message, and the
    // live-browser panel open.
    await pageB.getByRole('button', { name: /new chat/i }).first().click()
    await pageB.getByRole('textbox').last().fill('G-22 sent message')
    await pageB.keyboard.press('Enter')
    await expect(pageB.getByText('G-22 sent message')).toBeVisible()
    await pageB.getByRole('button', { name: /live browser/i }).click()
    await pageB.getByRole('textbox').last().fill('G-22 unsent message')

    // A ends B from the Sign-in section (B's row).
    await openSignInSection(pageA)
    await pageA.getByRole('button', { name: /^End / }).first().click()
    await confirmDialog(pageA, 'End sign-in')

    // Within 15 s: no error page in between — B is on the sign-in screen
    // with the forced sign-out notice counting the unsent message.
    await expect(pageB.getByText('Something went wrong loading this page')).not.toBeVisible({ timeout: 15_000 })
    await expect(pageB).toHaveURL(/#\/login/, { timeout: 15_000 })
    await expect(pageB.getByText('You were signed out of this browser. Sign in to continue.')).toBeVisible()
    await expect(pageB.getByText(/1 message you had not sent was not kept/)).toBeVisible()

    // After signing in again, B is back on the same chat (FR-097 return).
    await loginAs(pageB, 'admin', 'admin123')
    await expect(pageB.getByText('G-22 sent message')).toBeVisible()

    // No "Authentication failed for the live browser view" paints (R2-MAJ-002);
    // the agent's turn in that chat finishes (ADR-082 — only an explicit Stop
    // ends a turn; covered server-side by the socket RED tests too).
    await expect(pageB.getByText('Authentication failed for the live browser view')).not.toBeVisible()

    // A's manual Sign out shows no notice (its removal saved).
    await pageA.getByRole('button', { name: 'Sign out' }).click()
    await expect(pageA).toHaveURL(/#\/login/)
    await expect(
      pageA.getByText(
        'The server answered with an error, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.',
      ),
    ).not.toBeVisible()

    await ctxA.close()
    await ctxB.close()
  })
})

// ── G-23 ─────────────────────────────────────────────────────────────────────

test.describe('G-23 — the Sign-in section: three entry points, End, bulk, stale row', () => {
  test('reached from the account menu, from search ("browsers") and from ?tab=devices; End and bulk act', async ({ browser }) => {
    const ctx = await browser.newContext()
    const page = await ctx.newPage()
    await loginAs(page, 'admin', 'admin123')
    // Two extra browsers so the section has rows to act on.
    const ctx2 = await browser.newContext()
    const page2 = await ctx2.newPage()
    await loginAs(page2, 'admin', 'admin123')
    const ctx3 = await browser.newContext()
    const page3 = await ctx3.newPage()
    await loginAs(page3, 'admin', 'admin123')

    // 1. From the account menu: Settings opens; the Sign-in link is there.
    await openSignInSection(page)
    // 2. From search ("browsers"): the two entries open Sign-in.
    await page.getByRole('searchbox', { name: /search/i }).fill('browsers')
    await page.getByTestId('settings-search-results').getByText('Signed-in browsers').click()
    await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible()
    // 3. From the old ?tab=devices link.
    await page.goto('#/settings?tab=devices')
    await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible()

    // The stale-tab race is CONSTRUCTED, never optional (checker F10): a
    // fourth browser loads its Sign-in section NOW — while every row is live —
    // and keeps that view while the first browser ends one of its rows behind
    // the stale tab. The target row is required to exist (the old row sat
    // behind `if (await staleEnd.count())`, so a missing button skipped the
    // whole 404 verification). The target is a row that carries an End button
    // in BOTH the stale list and the first browser's list, so it is neither
    // viewer's own row (a viewer's own row has no End button — the spec's
    // "use sign out instead").
    const ctx4 = await browser.newContext()
    const page4 = await ctx4.newPage()
    await loginAs(page4, 'admin', 'admin123')
    await page4.goto('#/settings')
    await openSignInSection(page4)
    const staleHeading = page4.getByRole('heading', { name: 'Sign-in', level: 2 })
    // Each End button carries the accessible name "End <label>" AND the row's
    // unique data-end-id. Labels may repeat across rows (the same browser can
    // be signed in twice), so the identified row is pinned by its data-end-id
    // and every click below targets THAT row — a page-wide name match alone
    // can hit several End buttons and Playwright's strict mode would refuse
    // it (checker N6).
    const endButtonsOf = (scope: Page) =>
      scope
        .getByRole('button', { name: /^End / })
        .evaluateAll((buttons) =>
          buttons.map((b) => ({
            name: b.getAttribute('aria-label') ?? b.textContent ?? '',
            endId: b.getAttribute('data-end-id') ?? '',
          })),
        )
    const staleButtons = await endButtonsOf(page4)
    const liveButtons = await endButtonsOf(page)
    const sharedNames = [
      ...new Set(
        staleButtons
          .filter((b) => b.name !== '' && liveButtons.some((l) => l.name === b.name))
          .map((b) => b.name),
      ),
    ]
    expect(
      sharedNames.length,
      'the stale tab and the first browser must share a row both may end (the 404 race is constructed here)',
    ).toBeGreaterThan(0)
    const staleName = sharedNames[0]!
    // The same account's sign-ins are listed by both browsers, so the shared
    // row's id is the same on both pages.
    const staleEndId = staleButtons.find((b) => b.name === staleName)!.endId
    expect(staleEndId, 'the identified row pins its unique data-end-id').not.toBe('')

    // End one (the identified row's End button): the SAME row the stale tab is
    // about to click, so the stale-tab race below is real — the row is already
    // ended when the stale tab reaches it.
    const endButton = page.locator(`[data-end-id="${staleEndId}"]`)
    await endButton.click()
    await confirmDialog(page, 'End sign-in')
    await expect(endButton).not.toBeVisible({ timeout: 15_000 })

    // A stale tab ends an already-ended row: the 404 outcome (spec line 789:
    // the server answered 404 browser_session_not_found, the section says
    // "That browser was already signed out.", focus is on the section heading,
    // and the row is gone after the reload — outcome table line 413). This
    // runs BEFORE the bulk: the stale tab's own sign-in must still be live —
    // only the TARGET row was ended elsewhere (spec line 369).
    const staleEnd = page4.locator(`[data-end-id="${staleEndId}"]`)
    await staleEnd.click()
    await confirmDialog(page4, 'End sign-in')
    await expect(page4.getByText('That browser was already signed out.')).toBeVisible({ timeout: 15_000 })
    await expect(staleHeading).toBeFocused()
    await expect(staleEnd).not.toBeVisible({ timeout: 15_000 })

    // Sign out others (the bulk button only shows when other rows exist).
    await page.getByRole('button', { name: 'Sign out other browsers…' }).click()
    await confirmDialog(page, 'Sign out other browsers')
    await expect(page.getByText(/other browsers (are|is|were) signed out/)).toBeVisible()
    await expectSignedOut(page2.request, await cookieValueOf(ctx2), 'the bulk sign-out ends browser 2')
    await expectSignedOut(page3.request, await cookieValueOf(ctx3), 'the bulk sign-out ends browser 3')
    await expectSignedOut(page4.request, await cookieValueOf(ctx4), 'the bulk sign-out ends the stale-tab browser too')

    await ctx.close()
    await ctx2.close()
    await ctx3.close()
    await ctx4.close()
  })
})

// ── G-24 ─────────────────────────────────────────────────────────────────────

test.describe('G-24 — a password change ends every browser and every app token', () => {
  test('local mode: two browsers and a script are all signed out after A changes the password', async ({ browser }) => {
    const ctxA = await browser.newContext()
    const ctxB = await browser.newContext()
    const pageA = await ctxA.newPage()
    await loginAs(pageA, 'admin', 'admin123')
    const pageB = await ctxB.newPage()
    await loginAs(pageB, 'admin', 'admin123')
    const script = await scriptedSignIn('admin', 'admin123')

    // Change the password on A (Settings → Gateway, local mode's change
    // password control).
    await pageA.goto('#/settings?tab=gateway')
    await pageA.getByRole('button', { name: /change password/i }).click()
    await pageA.getByLabel(/current password/i).fill('admin123')
    await pageA.getByLabel(/^new password/i).fill('admin123-new')
    await pageA.getByRole('button', { name: /save|change/i }).click()

    await expectSignedOut(pageA.request, await cookieValueOf(ctxA), 'A is signed out')
    await expectSignedOut(pageB.request, await cookieValueOf(ctxB), 'B is signed out')
    await expectSignedOut(script.jar, script.cookieValue, 'the script\'s app token is signed out')

    // Restore the password at once so the rest of the run keeps its account.
    await loginAs(pageA, 'admin', 'admin123-new')
    await pageA.goto('#/settings?tab=gateway')
    await pageA.getByRole('button', { name: /change password/i }).click()
    await pageA.getByLabel(/current password/i).fill('admin123-new')
    await pageA.getByLabel(/^new password/i).fill('admin123')
    await pageA.getByRole('button', { name: /save|change/i }).click()

    await ctxA.close()
    await ctxB.close()
  })
})

// ── G-27 ─────────────────────────────────────────────────────────────────────
// The e2e row drives the Library document leg end to end. The mail-preview
// and attachment-preview legs need a seeded mailbox on the e2e account; they
// are covered by the Go integration RED tests (browser_sessions_preview_
// test.go) and the hands-on G-27 lane, and are deliberately not driven here.

test.describe('G-27 — ending a browser revokes its preview links', () => {
  test('B\'s document preview link dies with its sign-in; A\'s own preview still opens', async ({ browser }) => {
    const ctxA = await browser.newContext()
    const ctxB = await browser.newContext()
    const pageA = await ctxA.newPage()
    const pageB = await ctxB.newPage()
    await loginAs(pageA, 'admin', 'admin123')
    await loginAs(pageB, 'admin', 'admin123')

    // B mints a document preview through the Library screen.
    await pageB.goto('#/workspaces/ws-1/library')
    const doc = pageB.getByRole('link', { name: /preview|document/i }).first()
    await doc.click()
    const bLibraryUrl = pageB.url()
    expect(bLibraryUrl, 'the preview opened on its /library-preview/ link').toContain('/library-preview/')

    // A ends B.
    await openSignInSection(pageA)
    await pageA.getByRole('button', { name: /^End / }).first().click()
    await confirmDialog(pageA, 'End sign-in')
    await expect(pageA.getByText(/is signed out\./)).toBeVisible({ timeout: 15_000 })

    // B's link is refused now (the granted bytes are gone), and in a private
    // window too; A mints her own preview and it still serves.
    const refusedB = await pageB.goto(bLibraryUrl)
    expect(refusedB?.status(), 'B\'s revoked link answers 404').toBe(404)
    const private1 = await browser.newContext()
    const privatePage = await private1.newPage()
    const refusedPrivate = await privatePage.goto(bLibraryUrl)
    expect(refusedPrivate?.status(), 'the revoked link is refused in a private window too').toBe(404)
    await private1.close()

    await pageA.goto('#/workspaces/ws-1/library')
    const docA = pageA.getByRole('link', { name: /preview|document/i }).first()
    await docA.click()
    const aLibraryUrl = pageA.url()
    expect(aLibraryUrl).toContain('/library-preview/')
    const servedA = await pageA.goto(aLibraryUrl)
    expect(servedA?.status(), 'A\'s own freshly minted preview still serves').toBe(200)

    await ctxA.close()
    await ctxB.close()
  })
})
