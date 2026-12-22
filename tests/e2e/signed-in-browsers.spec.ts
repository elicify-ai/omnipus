/**
 * signed-in-browsers.spec.ts — signed-in-browsers-spec.md stable rows G-19,
 * G-20, G-22, G-23, G-24, G-27 as automated end-to-end tests (hands-on
 * pipeline: "convert stable rows into automated end-to-end tests over time").
 * The hands-on campaign itself runs on the cut commit with uat-tester/
 * uat-validator lanes; this file is the automated surface the e2e shards own
 * from the landing onwards.
 *
 * CA ruling 22 Dec 2026 06:01Z, re-oracle of G-27 under ADR-067: the preview
 * URL lives only in the sandboxed iframe. G-27 therefore reads the preview
 * URL from the Library preview iframe's src, asserts the /library-preview/
 * prefix BEFORE using it, and drives the FR-092 revocation leg through
 * context fetches (B's fetch 404 after its sign-in is ended; A's own freshly
 * minted preview still serves 200). This replaces the earlier "written, not
 * run" note: the row now runs.
 *
 * Gateway lifecycle: EVERY row starts its OWN isolated gateway through
 * tests/e2e/fixtures/gateway-process.ts (own ephemeral port, own throwaway
 * OMNIPUS_HOME, its own onboarded admin) pointed at a local mock provider —
 * no real model key anywhere. The rows sign out and change the admin's
 * password, so the file cannot share a gateway with anything else; per-row
 * gateways also keep the rows independent in any order.
 *
 * No request in this file reaches the shared base URL: each browser context
 * is created with baseURL set to its row's gateway, every scripted jar gets
 * the same explicit baseURL, and the module-level storageState is blank. The
 * login-crosstalk guard sanctions this file under class (b) for exactly that
 * reason.
 *
 * The #598 fixture rule (Chief Architect ruling, 19 Dec): the cap stays 10
 * and no test raises it. Eviction is by last use (D-5), so the G-20 rows keep
 * their own row's sign-in USED between scripted sign-ins — it is never the
 * one used longest ago. The list rows assert max_sessions === 10.
 *
 * Oracles (spec, never code): D-5 (eviction), FR-083/FR-087, FR-092 (G-27),
 * FR-097/FR-105 (G-22 notices), FR-103 (G-23 entry points), the 15-second
 * close (FR-084) and the "no error page in between" rule.
 */

import { expect, request as playwrightRequest, type APIRequestContext, type BrowserContext, type Page } from '@playwright/test'
import fs from 'node:fs'
import path from 'node:path'
import { test } from './fixtures/console-errors'
import { completeLoginForm, loginAs } from './fixtures/login'
import { freshChat } from './fixtures/session-setup'
import { GatewayProcess } from './fixtures/gateway-process'
import { E2E_MODEL } from './fixtures/e2e-model'
import { startTerminalOutcomeProvider } from './fixtures/terminal-outcome-provider'

test.describe.configure({ mode: 'serial' })

// Every row drives its own gateway, so no context may inherit a shared
// storageState (the config's default storageState names the shared session
// file). Blank here, and every context below is created explicitly with
// baseURL pointed at its row's own gateway.
test.use({ storageState: { cookies: [], origins: [] } })
// A row boots a real gateway, drives several browser contexts through the SPA
// and holds 15-second windows open; the default is not enough.
test.setTimeout(360_000)

const SESSION_COOKIE = 'omnipus-session'
const LIST_PATH = '/api/v1/auth/browser-sessions'
const OTHERS_PATH = '/api/v1/auth/browser-sessions/sign-out-others'

/** One row's own isolated gateway: a local mock provider answers the model
 * calls (the fixture onboards with a fixed placeholder key — never a real
 * secret), and the admin credentials match the rows' own literals below. */
async function startRowGateway() {
  const mock = await startTerminalOutcomeProvider()
  const gw = await GatewayProcess.start({
    apiBase: mock.url,
    model: E2E_MODEL,
    adminUsername: 'admin',
    adminPassword: 'admin123',
  })
  return { mock, gw }
}

/** The default workspace's MINTED id, read at runtime from this row's own
 * gateway (the gateway mints a ULID at boot — no literal workspace id exists),
 * plus a document seeded into that workspace's work tree for the Library. */
async function seedLibraryDocument(gw: GatewayProcess): Promise<string> {
  const res = await gw.apiFetch<unknown>('GET', '/api/v1/workspaces')
  const body = res.body as { workspaces?: Array<{ id?: string; is_default?: boolean }> } | Array<{ id?: string; is_default?: boolean }>
  const list = Array.isArray(body) ? body : (body.workspaces ?? [])
  const ws = list.find((w) => w.is_default) ?? list[0]
  if (!ws?.id) {
    throw new Error(`G-27 setup: this gateway exposes no workspace to open the Library for (status ${res.status}, body ${res.raw.slice(0, 200)})`)
  }
  const docPath = path.join(gw.homeDir, 'workspaces', ws.id, 'work', 'page.html')
  fs.mkdirSync(path.dirname(docPath), { recursive: true })
  fs.writeFileSync(docPath, '<!doctype html><html><body><h1>G-27 preview document</h1></body></html>\n')
  return ws.id
}

/** Sign in through the real form on this row's own gateway. The primer load
 * first: on a loaded runner a fresh context's first bundle parse can outlast
 * the shared login helper's own budgets, so the sign-in must measure the
 * sign-in, not a cold start. The premise (the form renders) is setup, not a
 * row oracle. */
async function signInViaForm(page: Page, gw: GatewayProcess, password = 'admin123') {
  await page.goto(`${gw.baseURL}/#/login`)
  await expect(page.locator('#login-username')).toBeVisible({ timeout: 30_000 })
  await loginAs(page, 'admin', password)
  // The shared helper returns as soon as the URL is not /#/login
  // (tests/e2e/fixtures/login.ts completeLoginForm, its final expect), but
  // src/lib/signIn.ts reloadAt changes the address to /#/ and THEN reloads —
  // so the helper can hand back a page whose reload is still in flight. This
  // spec's rows wait until the app shell is really mounted before driving
  // it. In this spec only; the shared helper stays untouched.
  await expect(page.getByRole('banner')).toBeVisible({ timeout: 30_000 })
}

/** The CSRF double-submit header for a raw page.request write. The SPA sends
 * X-Csrf-Token on every state-changing call; the cookie is named csrf on
 * plain HTTP and __Host-csrf over TLS (pkg/gateway/middleware/csrf.go), and
 * this row's own gateway runs plain HTTP on a loopback port. */
async function csrfHeaderOf(context: BrowserContext): Promise<Record<string, string>> {
  const cookies = await context.cookies()
  const csrf = cookies.find((c) => c.name === 'csrf' || c.name === '__Host-csrf')
  if (!csrf) {
    throw new Error('G-20 setup: the sign-in context carries no CSRF cookie to double-submit')
  }
  return { 'X-Csrf-Token': csrf.value }
}

/** One scripted sign-in: its own request context (its own cookie jar) against
 * the baseURL its caller names — this file's rows always pass their own
 * gateway's base, never a shared one. */
async function scriptedSignIn(username: string, password: string, baseURL: string) {
  const jar = await playwrightRequest.newContext({ baseURL })
  const res = await jar.post('/api/v1/auth/login', {
    data: { username, password },
    // A wedged server must fail loudly with a named error, not hang the
    // whole test budget (CA ruling 22 Dec 09:22Z).
    timeout: 30_000,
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
    timeout: 30_000,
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

/** The sidebar is an overlay that starts closed; the account menu (Sign out,
 * Settings) sits at its bottom behind the user-menu trigger. Open the sidebar
 * if it is not on screen, then open the user menu. */
async function openAccountMenu(page: Page) {
  const profileTrigger = page.getByTestId('sidebar-profile-trigger')
  if (!(await profileTrigger.isVisible())) {
    await page.getByRole('button', { name: 'Show sidebar' }).click()
  }
  await profileTrigger.click()
}

/** The Settings → Sign-in section, reached from the account menu (the shell's
 * path to Settings), then through the sections navigation. */
async function openSignInSection(page: Page) {
  await openAccountMenu(page)
  await page.getByRole('menuitem', { name: 'Settings' }).click()
  await page.getByRole('navigation', { name: 'Settings sections' }).getByRole('link', { name: 'Sign-in' }).click()
  await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible()
}

async function confirmDialog(page: Page, buttonName: string) {
  // The product's confirm dialogs are AlertDialogs — role `alertdialog`
  // (g22ca1 evidence: the dialog was OPEN with the "End sign-in" button while
  // getByRole('dialog') matched nothing). Either role matches: the scoped
  // button name stays the oracle. A named 30 s limit (lead 12:57Z, G-22
  // context): a hang here must end in a named 30 s error, never by running
  // out the row's 6-minute budget.
  await page
    .getByRole('dialog')
    .or(page.getByRole('alertdialog'))
    .getByRole('button', { name: buttonName })
    .click({ timeout: 30_000 })
}

// ── G-19 ─────────────────────────────────────────────────────────────────────

test.describe('G-19 — two browsers, Sign out, and the #1595 cookie jars', () => {
  test('A signs out; B stays; a REST driver and a browser keep each other signed in', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      // Two separate browser profiles (contexts), one shared account.
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      const pageA = await ctxA.newPage()
      const pageB = await ctxB.newPage()
      await signInViaForm(pageA, gw)
      await signInViaForm(pageB, gw)
      const aCookie = await cookieValueOf(ctxA)
      const bCookie = await cookieValueOf(ctxB)

      // US-7 AS1: both browsers are signed in at once (the list holds both,
      // exactly one current).
      const listA = await pageA.request.get(LIST_PATH, { timeout: 30_000 })
      expect(listA.status()).toBe(200)
      const listBody = (await listA.json()) as { sessions: Array<{ id: string; current: boolean }>; max_sessions: number }
      expect(listBody.max_sessions).toBe(10)
      expect(listBody.sessions.filter((s) => s.current)).toHaveLength(1)

      // Sign out on A through the account menu (US-7 AS3 path).
      await openAccountMenu(pageA)
      await pageA.getByRole('menuitem', { name: 'Sign out' }).click()
      await expect(pageA).toHaveURL(/#\/login/)
      await expectSignedOut(pageA.request, aCookie, 'A must be signed out after its Sign out')
      await expectSignedIn(pageB.request, bCookie, 'B must stay signed in (Q2 A: Sign out ends this browser only)')

      // The #1595 setup: a REST driver signs in and keeps its cookie jar…
      const driver = await scriptedSignIn('admin', 'admin123', gw.baseURL)
      await expectSignedIn(driver.jar, driver.cookieValue, '#1595: the driver is signed in')
      // …a browser signs in…
      const ctxC = await browser.newContext({ baseURL: gw.baseURL })
      const pageC = await ctxC.newPage()
      await signInViaForm(pageC, gw)
      // …and the driver signs in again: after each step both answer 200.
      const driver2 = await scriptedSignIn('admin', 'admin123', gw.baseURL)
      await expectSignedIn(driver2.jar, driver2.cookieValue, '#1595: the re-signed-in driver works')
      await expectSignedIn(pageC.request, await cookieValueOf(ctxC), '#1595: the browser still works')

      await ctxA.close()
      await ctxB.close()
      await ctxC.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})

// ── G-20 ─────────────────────────────────────────────────────────────────────

test.describe('G-20 — the cap and eviction (scripted jars)', () => {
  test('11 jars: the one used longest ago is signed out, the other 10 remain', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      // Setup: end every other session so this row's board is exact. On this
      // row's own fresh gateway the board starts with this browser alone; the
      // bulk sign-out still runs, so the row's premise is the same one the
      // hands-on row states. The raw write double-submits the CSRF header the
      // SPA always sends (the assertion below is unchanged).
      const ctx = await browser.newContext({ baseURL: gw.baseURL })
      const page = await ctx.newPage()
      await signInViaForm(page, gw)
      const clear = await page.request.post(OTHERS_PATH, { headers: await csrfHeaderOf(page.context()), timeout: 30_000 })
      expect(clear.status(), 'the setup bulk sign-out must succeed').toBe(200)
      await clear.dispose()

      // J1..J9 take the board to exactly 10 sessions (base browser + 9 jars).
      const jars: Array<{ jar: APIRequestContext; cookieValue: string }> = []
      for (let i = 0; i < 9; i++) {
        jars.push(await scriptedSignIn('admin', 'admin123', gw.baseURL))
      }
      // Use J1, J2, J4..J9 once each in that order — J3 is never used — and
      // then use the base browser once more (it stays the most recently used,
      // the #598 rule's own protection).
      for (const [i, j] of jars.entries()) {
        if (i === 2) continue
        await expectSignedIn(j.jar, j.cookieValue, `J${i + 1} used once`)
      }
      const baseList = await page.request.get(LIST_PATH, { timeout: 30_000 })
      expect(baseList.status(), 'the base browser is used last before the 11th sign-in').toBe(200)
      const baseBody = (await baseList.json()) as { max_sessions: number }
      expect(baseBody.max_sessions).toBe(10)

      // The 11th sign-in ends the one used longest ago: J3.
      const j10 = await scriptedSignIn('admin', 'admin123', gw.baseURL)
      await expectSignedOut(jars[2].jar, jars[2].cookieValue, 'D-5: J3 (used longest ago) is signed out')
      for (const [i, j] of jars.entries()) {
        if (i === 2) continue
        await expectSignedIn(j.jar, j.cookieValue, `J${i + 1} remains after the eviction`)
      }
      await expectSignedIn(j10.jar, j10.cookieValue, 'the 11th sign-in works')
      await expectSignedIn(page.request, await cookieValueOf(ctx), 'the base browser survives (rider #598)')

      await ctx.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })

  test('#598 fixture rule: the shared sign-in survives 10 further sign-ins, the cap stays 10', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      const ctx = await browser.newContext({ baseURL: gw.baseURL })
      const page = await ctx.newPage()
      await signInViaForm(page, gw)

      // Ten further scripted sign-ins in the same run, each followed by a use
      // of this row's own sign-in — it is never the one used longest ago.
      for (let i = 0; i < 10; i++) {
        await scriptedSignIn('admin', 'admin123', gw.baseURL)
        const use = await page.request.get(LIST_PATH, { timeout: 30_000 })
        expect(use.status(), `the shared sign-in still works after ${i + 1} further sign-ins`).toBe(200)
        await use.dispose()
      }
      // The cap stayed 10; no test raised it.
      const list = await page.request.get(LIST_PATH, { timeout: 30_000 })
      expect(list.status()).toBe(200)
      const body = (await list.json()) as { max_sessions: number }
      expect(body.max_sessions).toBe(10)
      await ctx.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})

// ── G-22 ─────────────────────────────────────────────────────────────────────

test.describe('G-22 — ending a live browser: sockets, notice, return place', () => {
  test('ending B from A closes its socket ≤15 s, lands it on sign-in with the notice, and keeps the chat', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      const pageA = await ctxA.newPage()
      const pageB = await ctxB.newPage()
      await signInViaForm(pageA, gw)
      await signInViaForm(pageB, gw)

      // B: a chat with one sent message, one typed-but-unsent message, and the
      // live-browser panel open — in a SECOND chat, opened through the app's
      // own public surfaces (CA ruling 13:30Z: the existing freshChat helper —
      // POST /api/v1/sessions + the /sessions/<id> deep-link route; no
      // test-only hook). The default place after sign-in is the first agent's
      // main chat (workspaceEntryFlow.ts), so this chat differs from it — that
      // difference is what lets the return-place checks below fail.
      const fc = await freshChat(pageB)
      await pageB.getByRole('combobox', { name: 'Message input' }).fill('G-22 sent message')
      await pageB.keyboard.press('Enter')
      await expect(pageB.getByText('G-22 sent message')).toBeVisible()
      await pageB.getByRole('button', { name: 'Open browser' }).click()
      await pageB.getByRole('combobox', { name: 'Message input' }).fill('G-22 unsent message')

      // The return place, read BEFORE A ends B (CA 13:30Z item 3): the second
      // chat's session id (freshChat's own binding guard proved
      // data-active-session-id on it) and its full address. The address must
      // carry that chat's open=<session id> — if the app never puts it there,
      // this precondition fails loudly instead of letting the post-return
      // address check pass vacuously, because the last chat per workspace is
      // ALSO remembered in localStorage (src/store/session.ts:79), which alone
      // could hide a lost return place.
      const addrBefore = pageB.url()
      expect(
        addrBefore,
        'the second chat is open=<session id> in the address (CA 13:30Z item 3)',
      ).toContain(`open=${fc.sessionId}`)

      // A ends B from the Sign-in section (B's row).
      await openSignInSection(pageA)
      await pageA.getByRole('button', { name: /^End / }).first().click({ timeout: 30_000 })
      await confirmDialog(pageA, 'End sign-in')

      // Within 15 s: no error page in between — B is on the sign-in screen
      // with the forced sign-out notice counting the unsent message.
      await expect(pageB.getByText('Something went wrong loading this page')).not.toBeVisible({ timeout: 15_000 })
      await expect(pageB).toHaveURL(/#\/login/, { timeout: 15_000 })
      // Oracle: the #1096 spec gives the notice's EXACT text — FR-097
      // (docs/internal/specs/signed-in-browsers-spec.md): 'Notice text: "You
      // were signed out of this browser." followed by the count sentences of
      // the #1146 scenario and "Sign in to continue."', and the #1146
      // scenario table names the exact line for one typed-but-unsent message:
      // "You were signed out of this browser. 1 message you had not sent was
      // not kept. Sign in to continue." This row's unsent state is exactly
      // that (one filled composer, nothing queued, nothing unconfirmed), so
      // the check anchors to the spec's exact line as ONE whole-string match
      // (g22ca2 showed the product renders it as one status line, so the
      // locator has an element to match). Named limit; no default waits.
      await expect(
        pageB.getByText('You were signed out of this browser. 1 message you had not sent was not kept. Sign in to continue.', {
          exact: true,
        }),
      ).toBeVisible({ timeout: 15_000 })

      // After signing in again, B is back on the chat it was on (FR-097
      // return). CA 13:30Z correction: NOT loginAs — its opening page.goto('/')
      // re-enters the app and the route guard then saves "/" as the return
      // place over the saved chat (src/routes/-authenticatedBeforeLoad.ts:26
      // and :51-54). B is ALREADY on the sign-in screen, so the row signs in
      // on it with the shared helper's form function directly; the helper's
      // return still does not prove the reload finished (src/lib/signIn.ts
      // reloadAt re-addresses then reloads), so the same banner wait as
      // signInViaForm applies before the row drives the app.
      await completeLoginForm(pageB, { username: 'admin', password: 'admin123' })
      await expect(pageB.getByRole('banner')).toBeVisible({ timeout: 30_000 })
      // CA 13:30Z item 3, two checks. Either one alone can be satisfied by the
      // last-chat-per-workspace localStorage (src/store/session.ts:79) without
      // the return place surviving, so BOTH must hold.
      await expect(
        pageB.locator(`[data-active-session-id="${fc.sessionId}"]`),
        'FR-097: the re-opened surface is bound to the session B was on',
      ).toBeVisible({ timeout: 30_000 })
      // CA 13:48Z: the address check WAITS (30 s) instead of one read — the
      // reload after sign-in takes a moment. Strictness unchanged: toHaveURL
      // with a string is exact full-URL equality, so open=<session id> must
      // match (FR-097: B returns to the address B was on, not the default
      // main chat).
      await expect(pageB).toHaveURL(addrBefore, { timeout: 30_000 })
      await expect(pageB.getByText('G-22 sent message')).toBeVisible()

      // No "Authentication failed for the live browser view" paints (R2-MAJ-002);
      // the agent's turn in that chat finishes (ADR-082 — only an explicit Stop
      // ends a turn; covered server-side by the socket RED tests too).
      await expect(pageB.getByText('Authentication failed for the live browser view')).not.toBeVisible()

      // A's manual Sign out shows no notice (its removal saved).
      await openAccountMenu(pageA)
      await pageA.getByRole('menuitem', { name: 'Sign out' }).click()
      await expect(pageA).toHaveURL(/#\/login/)
      await expect(
        pageA.getByText(
          'The server answered with an error, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.',
        ),
      ).not.toBeVisible()

      await ctxA.close()
      await ctxB.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})

// ── G-23 ─────────────────────────────────────────────────────────────────────

test.describe('G-23 — the Sign-in section: three entry points, End, bulk, stale row', () => {
  test('reached from the account menu, from search ("browsers") and from ?tab=devices; End and bulk act', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      const ctx = await browser.newContext({ baseURL: gw.baseURL })
      const page = await ctx.newPage()
      await signInViaForm(page, gw)
      // Two extra browsers so the section has rows to act on.
      const ctx2 = await browser.newContext({ baseURL: gw.baseURL })
      const page2 = await ctx2.newPage()
      await signInViaForm(page2, gw)
      const ctx3 = await browser.newContext({ baseURL: gw.baseURL })
      const page3 = await ctx3.newPage()
      await signInViaForm(page3, gw)

      // 1. From the account menu: Settings opens; the Sign-in link is there.
      await openSignInSection(page)
      // Setup premise: the session list is fetched after the section mounts;
      // the End-button reads below must see rendered rows, not the loading
      // state (CA ruling 22 Dec 09:22Z). The shared-row assert stays as is.
      await expect(page.getByRole('button', { name: /^End / }).first()).toBeVisible({ timeout: 30_000 })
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
      const ctx4 = await browser.newContext({ baseURL: gw.baseURL })
      const page4 = await ctx4.newPage()
      await signInViaForm(page4, gw)
      await page4.goto('#/settings')
      await openSignInSection(page4)
      // Same premise for the stale list: rows fetched after the mount.
      await expect(page4.getByRole('button', { name: /^End / }).first()).toBeVisible({ timeout: 30_000 })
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
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})

// ── G-24 ─────────────────────────────────────────────────────────────────────

test.describe('G-24 — a password change ends every browser and every app token', () => {
  test('local mode: two browsers and a script are all signed out after A changes the password', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      const pageA = await ctxA.newPage()
      await signInViaForm(pageA, gw)
      const pageB = await ctxB.newPage()
      await signInViaForm(pageB, gw)
      const script = await scriptedSignIn('admin', 'admin123', gw.baseURL)

      // Change the password on A. The local-mode change-password form renders
      // on the profile screen (src/routes/_app/profile.tsx → ProfileSection).
      await pageA.goto('#/profile')
      await pageA.getByRole('button', { name: /change password/i }).click()
      await pageA.getByLabel(/current password/i).fill('admin123')
      await pageA.getByLabel(/^new password/i).fill('admin123-new')
      await pageA.getByLabel(/confirm new password/i).fill('admin123-new')
      await pageA.getByRole('button', { name: /save|change/i }).click()

      await expectSignedOut(pageA.request, await cookieValueOf(ctxA), 'A is signed out')
      await expectSignedOut(pageB.request, await cookieValueOf(ctxB), 'B is signed out')
      await expectSignedOut(script.jar, script.cookieValue, 'the script\'s app token is signed out')

      // Restore the password at once so the rest of the run keeps its account.
      await signInViaForm(pageA, gw, 'admin123-new')
      await pageA.goto('#/profile')
      await pageA.getByRole('button', { name: /change password/i }).click()
      await pageA.getByLabel(/current password/i).fill('admin123-new')
      await pageA.getByLabel(/^new password/i).fill('admin123')
      await pageA.getByLabel(/confirm new password/i).fill('admin123')
      await pageA.getByRole('button', { name: /save|change/i }).click()

      await ctxA.close()
      await ctxB.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})

// ── G-27 ─────────────────────────────────────────────────────────────────────
// The e2e row drives the Library document leg end to end. The mail-preview
// and attachment-preview legs need a seeded mailbox on the e2e account; they
// are covered by the Go integration RED tests (browser_sessions_preview_
// test.go) and the hands-on G-27 lane, and are deliberately not driven here.
//
// CA ruling 22 Dec 2026 06:01Z, re-oracle of G-27 under ADR-067: the preview
// URL lives only in the sandboxed iframe — the row reads it from the iframe's
// src attribute and asserts the /library-preview/ prefix BEFORE using it; the
// revocation leg runs through context fetches in this same row.

test.describe('G-27 — ending a browser revokes its preview links', () => {
  test('B\'s document preview link dies with its sign-in; A\'s own preview still opens', async ({ browser }) => {
    const { mock, gw } = await startRowGateway()
    try {
      const workspaceId = await seedLibraryDocument(gw)
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      const pageA = await ctxA.newPage()
      const pageB = await ctxB.newPage()
      await signInViaForm(pageA, gw)
      await signInViaForm(pageB, gw)

      // B opens the Library of the workspace the gateway minted (its id is
      // read at runtime — no literal workspace id) and opens the document's
      // preview. The minted preview URL lives ONLY in the sandboxed iframe's
      // src (ADR-067: the frame is cross-origin, opaque and sandboxed, so no
      // address-bar navigation ever names it) — read it from there and assert
      // the prefix BEFORE using it.
      // The Library's route is /#/library (src/routes/_app/library.tsx) —
      // /#/workspaces/<id>/library does not exist in the route tree
      // (src/routes/_app/-library.deep-link.test.tsx:17) — and the workspace
      // rides as the ?workspace= deep-link parameter (the same form
      // side-panel-expand-multitab.spec.ts:80 uses). g27ca2 evidence: the
      // wrong URL left B on the default chat, so the row never rendered.
      await pageB.goto(`${gw.baseURL}/#/library?workspace=${workspaceId}`)
      // The row click carries its own limit (lead 13:15Z): a hang here must
      // end in a named 30 s error, never by running out the row's 6-minute
      // budget, which is never raised.
      await pageB.getByTestId('library-row-page.html').click({ timeout: 30_000 })
      const frameB = pageB.getByTestId('library-html-preview-frame')
      await expect(frameB).toBeVisible({ timeout: 20_000 })
      const bPreviewUrl = await frameB.getAttribute('src')
      expect(bPreviewUrl, 'the minted preview URL must be in the sandboxed iframe src').toBeTruthy()
      expect(bPreviewUrl!, 'the preview URL names the /library-preview/ prefix').toContain('/library-preview/')

      // The link serves while B's sign-in is alive.
      const servedB = await pageB.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(servedB.status(), 'B\'s freshly minted preview serves before the revocation').toBe(200)

      // CA addition (lead 13:15Z): a live link also serves from a PRIVATE
      // window before the sign-out — the grant rides the minted URL, not a
      // session. Proof rule: if this fetch were ever refused while B is
      // signed in, the private-window channel would not carry live grants
      // and the post-revoke private 404 below would prove nothing (the link
      // could be dead for the private window for an unrelated reason) — in
      // that case only B's own 404 counts as proof. The assertion stays:
      // the spec says a live link serves.
      const privateCtx = await browser.newContext({ baseURL: gw.baseURL })
      const privatePage = await privateCtx.newPage()
      const livePrivate = await privatePage.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(livePrivate.status(), 'a live link serves from a private window while B is signed in').toBe(200)

      // A ends B.
      await openSignInSection(pageA)
      await pageA.getByRole('button', { name: /^End / }).first().click({ timeout: 30_000 })
      await confirmDialog(pageA, 'End sign-in')
      await expect(pageA.getByText(/is signed out\./)).toBeVisible({ timeout: 15_000 })

      // B's link is refused now (the granted bytes are gone), and from the
      // same private window too; A mints her own preview and it still serves.
      const refusedB = await pageB.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(refusedB.status(), 'B\'s revoked link answers 404').toBe(404)
      const refusedPrivate = await privatePage.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(refusedPrivate.status(), 'the revoked link is refused in a private window too').toBe(404)
      await privateCtx.close()

      await pageA.goto(`${gw.baseURL}/#/library?workspace=${workspaceId}`)
      await pageA.getByTestId('library-row-page.html').click({ timeout: 30_000 })
      const frameA = pageA.getByTestId('library-html-preview-frame')
      await expect(frameA).toBeVisible({ timeout: 20_000 })
      const aPreviewUrl = await frameA.getAttribute('src')
      expect(aPreviewUrl, 'A\'s own freshly minted preview names the /library-preview/ prefix').toContain('/library-preview/')
      const servedA = await pageA.request.get(aPreviewUrl!, { timeout: 30_000 })
      expect(servedA.status(), 'A\'s own freshly minted preview still serves').toBe(200)

      await ctxA.close()
      await ctxB.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})
