/**
 * signed-in-browsers.spec.ts — signed-in-browsers-spec.md stable rows G-19,
 * G-20, G-22, G-23, G-24, G-27 as automated end-to-end tests (hands-on
 * pipeline: "convert stable rows into automated end-to-end tests over time").
 * The hands-on campaign itself runs on the cut commit with uat-tester/
 * uat-validator lanes; this file is the automated surface the e2e shards own
 * from the landing onwards.
 *
 * #1096, re-oracle of G-27 under ADR-067: the preview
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
 * The #598 fixture rule: the cap stays 10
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
import { postReloadWithBearer } from './fixtures/reload-bearer'
import { E2E_MODEL } from './fixtures/e2e-model'
import { startTerminalOutcomeProvider, TERMINAL_NARRATION } from './fixtures/terminal-outcome-provider'
import { BrowserSessionList } from '../../src/lib/api/generated/schemas'

// retries: 0 lives in the SPEC FILE so every consumer of it — CI shards
// included, which never load a test-local config — gets it; a
// flake-classified re-run must never turn a real red into a green.
// #1096: serial mode dropped — a red in one row must not skip the rest
// (the rows are independent: each builds its own gateway, provider, users,
// teardown). Rows still run one at a time in declaration order (config:
// workers:1, fullyParallel:false). retries stays 0 here AND in the
// test config — the CI default is 3, and a flake-classified re-run must never
// turn a real red into a green.
test.describe.configure({ retries: 0 })

// Every row drives its own gateway, so no context may inherit a shared
// storageState (the config's default storageState names the shared session
// file). Blank here, and every context below is created explicitly with
// baseURL pointed at its row's own gateway.
test.use({ storageState: { cookies: [], origins: [] } })
// A row boots a real gateway, drives several browser contexts through the SPA
// and holds 15-second windows open. 180 s: measured from an earlier
// the slowest of the seven tests is 23.8 s (G-22) — under the 90 s
// threshold; the file-level timeout here wins over any run config.
test.setTimeout(180_000)

const SESSION_COOKIE = 'omnipus-session'
const LIST_PATH = '/api/v1/auth/browser-sessions'
const OTHERS_PATH = '/api/v1/auth/browser-sessions/sign-out-others'

/** One row's own isolated gateway: a local mock provider answers the model
 * calls (the fixture onboards with a fixed placeholder key — never a real
 * secret), and the admin credentials match the rows' own literals below.
 * seedUsers (G-24 only, #1096) pre-seeds gateway.users[] rows into
 * config.json BEFORE the gateway starts; with an admin row present the
 * fixture's onboarding POST is refused with 409 and tolerated by the fixture
 * (gateway-process.ts onboardAndLogin), and login works against the seeded
 * password_hash. finalAnswer (G-22 only, #1096) lets the stand-in answer
 * its SECOND model call — the one after the released tool round — with a
 * plain final text; the default still refuses that call, unchanged for every
 * other row. */
async function startRowGateway(opts: { seedUsers?: GatewaySeedUser[]; finalAnswer?: string } = {}) {
  const mock = await startTerminalOutcomeProvider(opts.finalAnswer ? { finalAnswer: opts.finalAnswer } : undefined)
  const gw = await GatewayProcess.start({
    apiBase: mock.url,
    model: E2E_MODEL,
    adminUsername: 'admin',
    adminPassword: 'admin123',
    ...(opts.seedUsers ? { seedUsers: opts.seedUsers } : {}),
  })
  return { mock, gw }
}

/** The gateway.users[] row wire shape this spec seeds (#1096): the keys
 * of UserConfig / TokenEntry (pkg/config/config.go:1515-1547) — username,
 * password_hash (bcrypt), tokens[] with a legacy whole-token bcrypt row
 * (id "" — no embedded id, the #2229 guard's appendLegacyRow2229 shape). */
interface GatewaySeedUser {
  username: string
  password_hash: string
  tokens: Array<{ id: string; hash: string; created_at: string }>
}

// G-24 (#1096): the app-token leg's credentials, generated ONCE (Go
// golang.org/x/crypto/bcrypt, cost 4 = bcrypt.MinCost, zz-tokgen one-off,
// 2026-12-22) and embedded — the fixture has no bcrypt dependency, and these
// are hermetic test-gateway credentials, not secrets (the plaintext password
// is already this file's literal). Both constants were VERIFIED to round-trip
// (bcrypt.CompareHashAndPassword) before embedding. #2229 removes the token
// from sign-in answers two days after lane C lands, so the bearer leg uses
// this seeded OLD-style row instead of anything read from a login answer.
// TokenSecret (pkg/config/config_gateway.go:40) returns a no-embedded-id
// token whole, so the hash covers the full 72-byte raw string.
const G24_LEGACY_APP_TOKEN = 'omnipus_2375a6d196c23df90a0d6d485ec38a4d0921ca77e8e22acb0572044f75b2ed0b'
const G24_LEGACY_TOKEN_HASH = '$2a$04$wd0eXsx7Y2r2gKpUX5Vyeerj9wVY9Kh3klR7mp4iY..y8ngDq2VKq'
const G24_SEED_PW_HASH = '$2a$04$Q/55BUj2ASbczbaePuGqzep8qGoCOOlETfsNAHUGuvYCmTs8wIYju'

/** The G-24 gateway's pre-seeded admin user row (#1096): the admin this
 * file signs in everywhere (password admin123, hash above). It carries no app
 * token: the fixture signs this account in while it starts, and a sign-in
 * removes the account's older app tokens (#2229). */
function g24SeedUsers(): GatewaySeedUser[] {
  return [
    {
      username: 'admin',
      password_hash: G24_SEED_PW_HASH,
      tokens: [],
    },
  ]
}

/** Adds the legacy app-token row to the running G-24 gateway's admin account:
 * written to its config.json, then loaded through POST /reload. */
async function addLegacyAppToken(gw: GatewayProcess) {
  const file = path.join(gw.homeDir, 'config.json')
  const cfg = JSON.parse(fs.readFileSync(file, 'utf8')) as { gateway: { users: GatewaySeedUser[] } }
  const admin = cfg.gateway.users.find((u) => u.username === 'admin')
  if (!admin) throw new Error('G-24 setup: config.json has no admin user row')
  admin.tokens = [{ id: '', hash: G24_LEGACY_TOKEN_HASH, created_at: '2020-01-01T00:00:00Z' }]
  fs.writeFileSync(file, JSON.stringify(cfg, null, 2))
  const reload = await postReloadWithBearer(gw.baseURL, gw.reloadBearer())
  expect(reload.status, 'G-24 setup: the gateway must reload the added app token').toBe(200)
  // POST /reload answers 200 once the reload is queued, not yet applied.
  // GET /api/v1/config serves the loaded config (token rows survive, hashes
  // are stripped), so wait for the admin row to carry the added token; the
  // Bearer check that follows then runs once, as strictly as before.
  let lastTokens = -1
  let lastConfigStatus = 0
  try {
    await expect.poll(async () => {
      const cfg = await gw.apiFetch<{ gateway?: { users?: Array<{ username?: string; tokens?: unknown[] }> } }>('GET', '/api/v1/config')
      lastConfigStatus = cfg.status
      const tokens = cfg.body?.gateway?.users?.find((u) => u.username === 'admin')?.tokens ?? []
      lastTokens = tokens.length
      return tokens.length
    }).toBe(1)
  } catch (error) {
    throw new Error(`the reloaded gateway config never showed the added app token on the admin row (last token count seen: ${lastTokens}, last GET /api/v1/config status: ${lastConfigStatus})`, { cause: error })
  }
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
 * first: on a loaded machine a fresh context's first bundle parse can outlast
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
    // whole test budget (#1096).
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

/** The app-token observable (G-24's bearer leg): an authenticated API address
 * that accepts account bearer tokens via Authorization: Bearer. The token is
 * NOT the login answer's — #2229 removes that field two days after lane C
 * lands (#1096). It is a legacy row: an "omnipus_" + 64-hex
 * token (no embedded id) whose WHOLE raw string is bcrypt-hashed in
 * gateway.users[admin].tokens[], added to the running test gateway by
 * addLegacyAppToken — the exact shape of the #2229 guard "old token row still
 * works" (pkg/gateway/rest_login_token_2229_test.go appendLegacyRow2229 /
 * legacyRawToken2229; UserConfig/TokenEntry wire keys pkg/config/config.go
 * :1515-1547). checkBearerAuth (pkg/gateway/rest.go:604 withAuth)
 * authenticates via UserConfig.VerifyToken → VerifyTokenAgainst, whose
 * no-embedded-id path scans every tokens[] entry. GET /api/v1/workspaces is a plain
 * authenticated read behind withAuth; the signed-in-browsers LIST is
 * deliberately NOT used: a scripted bearer is refused there by design
 * (US-7 AS7 — only a signed-in person may see or end sign-ins). FR-083's
 * password change clears um["tokens"] (rest_auth.go:1207-1208), so the row
 * 401s after the change. */
async function bearerVia(jar: APIRequestContext, appToken: string) {
  return jar.get('/api/v1/workspaces', {
    headers: { Authorization: `Bearer ${appToken}` },
    timeout: 30_000,
  })
}

async function expectBearerIn(jar: APIRequestContext, appToken: string, what: string) {
  const res = await bearerVia(jar, appToken)
  expect(res.status(), what).toBe(200)
  await res.dispose()
}

async function expectBearerOut(jar: APIRequestContext, appToken: string, what: string) {
  const res = await bearerVia(jar, appToken)
  expect(res.status(), what).toBe(401)
  await res.dispose()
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

/** The socket observable (G-22): wraps window.WebSocket in
 * every page of this context so each socket the app opens is recorded into
 * window.__wsEvents (id, url, openedAt, closedAt, code, errorAt) — page-side,
 * so the measurement sees what the app really opened. Must be installed BEFORE
 * the context's first page is created. Used to MEASURE that the chat WebSocket
 * closes within the spec's 15-second window after the End click — a fact no
 * screen assertion can see (the earlier red runs already proved this wrapper sees
 * the app's /api/v1/chat/ws handshakes).
 *
 * CORRECTION (an early M-G22 mutant trace): an earlier version of this
 * comment said the close code is "recorded but NOT asserted". That left a
 * mutation hole: B's client discovers an ended sign-in itself (the live-browser
 * panel's REST poll hits 401 → forceLogout → navigation closes the sockets
 * client-side, close code 1006) within the 15 s window, so a bare close-event
 * poll passes even when the server NEVER sends its terminal request — the
 * an M-G22 mutant (closeSockets returns early) survived to a later
 * assert exactly this way. contracts/asyncapi.yaml pins the server side for a
 * connection that still carries data: "the server closes the socket within
 * 15 s, sending the error frame and 1008" (info.description; the browser
 * channel description repeats it) — so the row now asserts the error frame
 * AND close code 1008 on both families, which only the server's terminal
 * request produces. The 1006 carve-out in the contract ("a broken connection
 * may only drop") does not apply: the preconditions assert both sockets were
 * OPEN at the dialog. */
interface WsEvent {
  id: number
  url: string
  openedAt: number | null
  closedAt: number | null
  code: number | null
  errorAt: number | null
  errorText: string | null
  /** When the page itself called socket.close() — null if it never did. */
  closeCalledAt: number | null
  /** The code argument the page passed to close(); null when none was passed. */
  closeCalledCode: number | null
}

async function recordWebSockets(context: BrowserContext): Promise<void> {
  await context.addInitScript(() => {
    const w = window as unknown as {
      __wsEvents?: WsEvent[]
      WebSocket: typeof WebSocket
    }
    w.__wsEvents = []
    const Real = w.WebSocket
    let nextId = 1
    class Wrapped extends Real {
      constructor(url: string | URL, protocols?: string | string[]) {
        const rec: WsEvent = {
          id: nextId++,
          url: String(url),
          openedAt: null,
          closedAt: null,
          code: null,
          errorAt: null,
          errorText: null,
          closeCalledAt: null,
          closeCalledCode: null,
        }
        w.__wsEvents!.push(rec)
        if (protocols === undefined) super(url)
        else super(url, protocols)
        this.addEventListener('open', () => {
          rec.openedAt = Date.now()
        })
        this.addEventListener('message', (ev) => {
          if (rec.errorAt !== null) return
          // The contract's frames are JSON with a "type" discriminator
          // (asyncapi info.description); the sign-in-ended teardown sends
          // the ErrorFrame before the 1008 close (writeSignInEnded's wire
          // shape, pinned by asyncapi). Record the FIRST error frame's
          // arrival time per socket. #1096: the TEXT is recorded too —
          // a reconnect of the ended sign-in is also refused with an error
          // frame + 1008, so the held-socket assert checks the text, not
          // just the arrival of an error frame.
          const frame = JSON.parse(String((ev as MessageEvent).data)) as { type?: string; message?: string }
          if (frame.type === 'error') {
            rec.errorAt = Date.now()
            rec.errorText = typeof frame.message === 'string' ? frame.message : null
          }
        })
        this.addEventListener('close', (ev) => {
          rec.closedAt = Date.now()
          rec.code = (ev as CloseEvent).code
        })
        // #1096: wrap the instance close() — a close event with NO
        // close() call on the page is the SERVER's terminal request (or a
        // dropped connection); a close() call recorded just before the close
        // event is the page closing its own socket. On a red this separates
        // page-first from server-first.
        const realClose = this.close.bind(this)
        ;(this as unknown as { close: (code?: number, reason?: string) => void }).close = (
          code?: number,
          reason?: string,
        ) => {
          if (rec.closeCalledAt === null) {
            rec.closeCalledAt = Date.now()
            rec.closeCalledCode = typeof code === 'number' ? code : null
          }
          realClose(code, reason)
        }
      }
    }
    w.WebSocket = Wrapped as unknown as typeof WebSocket
  })
}

/** The chat-socket records of a page (url-filtered snapshots of __wsEvents). */
function chatWsEvents(page: Page, urlPart: string) {
  return page.evaluate(
    (
      u,
    ): Array<{
      id: number
      openedAt: number | null
      closedAt: number | null
      code: number | null
      errorAt: number | null
      errorText: string | null
      closeCalledAt: number | null
      closeCalledCode: number | null
    }> => {
      const evts = (window as unknown as { __wsEvents?: WsEvent[] }).__wsEvents ?? []
      return evts
        .filter((e) => e.url.includes(u))
        .map((e) => ({
          id: e.id,
          openedAt: e.openedAt,
          closedAt: e.closedAt,
          code: e.code,
          errorAt: e.errorAt,
          errorText: e.errorText,
          closeCalledAt: e.closeCalledAt,
          closeCalledCode: e.closeCalledCode,
        }))
    },
    urlPart,
  )
}

/** #1096: for each URL part, WAIT until one of the page's sockets on it
 * is open (the is-open control precedes the snapshot — a measurement of a
 * socket that was never open proves nothing), then return that part's
 * currently-open socket records. */
async function socketsOpenIn(page: Page, parts: string[]): Promise<Record<string, Array<{ id: number }>>> {
  const out: Record<string, Array<{ id: number }>> = {}
  for (const part of parts) {
    await page.waitForFunction(
      (u) =>
        ((window as unknown as { __wsEvents?: WsEvent[] }).__wsEvents ?? []).some(
          (e) => e.url.includes(u) && e.openedAt !== null && e.closedAt === null,
        ),
      part,
      { timeout: 30_000 },
    )
    out[part] = (await chatWsEvents(page, part)).filter((e) => e.openedAt !== null && e.closedAt === null)
  }
  return out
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
      expect(listA.status(), 'the list read answers 200 for the still-signed-in first browser (a new sign-in must not end it)').toBe(200)
      const listBody = (await listA.json()) as { sessions: Array<{ id: string; current: boolean; device_kind: string }>; max_sessions: number }
      expect(listBody.max_sessions).toBe(10)
      expect(listBody.sessions.filter((s) => s.current)).toHaveLength(1)
      // #1096: exactly two sign-ins in the list — the whole set of
      // BROWSER sign-ins is pinned, not just the current marker (a leaked
      // third browser session would pass both asserts above). The gateway's
      // own setup authenticates twice over the API before this row signs in
      // (the onboarding completion issues FR-011's session cookie —
      // rest_onboarding.go issueSessionCookieFn — and the fixture's
      // onboardAndLogin posts /api/v1/auth/login once), and those two rows
      // appear as device_kind 'unknown' / label 'Unknown browser': this
      // environment's setup, not the row's browsers. The pin therefore
      // counts the rows that are actual browser sign-ins — device_kind
      // 'unknown' is the API-login shape; both browsers here are 'desktop'.
      const browserRows = listBody.sessions.filter((s) => s.device_kind !== 'unknown')
      expect(browserRows, 'US-7 AS1: exactly the two browser sign-ins are listed').toHaveLength(2)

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
      // The #1595 case's other half (the gap the first #1595 fix left): the driver's OLD
      // cookie, checked RIGHT AFTER the browser signs in — a browser sign-in
      // must end no other sign-in (Q2 A: Sign out ends this browser only, and
      // a fresh sign-in ends no one until the cap evicts).
      await expectSignedIn(
        driver.jar,
        driver.cookieValue,
        '#1595: the driver\'s FIRST sign-in survives the browser sign-in',
      )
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

// #1096 running-turn requirement: the stand-in's final answer, streamed on its
// SECOND model call — the one the gateway makes after the held tool round is
// released. Plain prose, no tool calls: the turn must FINISH, and this text
// in the same chat after B returns is the proof it finished (ADR-082 — only
// an explicit Stop ends a turn).
const G22_FINAL_ANSWER = 'The acceptance probe finished after the forced sign-out.'

test.describe('G-22 — ending a live browser: sockets, notice, return place', () => {
  test('ending B from A closes its socket ≤15 s, lands it on sign-in with the notice, and keeps the chat', async ({ browser }) => {
    const { mock, gw } = await startRowGateway({ finalAnswer: G22_FINAL_ANSWER })
    try {
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      // #1096 — MEASURE in B that the WebSocket closes within 15 s
      // after End (spec's 15-second window): instrument B's sockets BEFORE any
      // page exists, so every WebSocket the app opens is recorded.
      await recordWebSockets(ctxB)
      const pageA = await ctxA.newPage()
      const pageB = await ctxB.newPage()
      // #1096: the removed test-side console forwarder is OUT — it
      // waited for a line the finished product never writes (dead code), and
      // fault 2 is closed (#1096: an earlier e2e trace shows A's stray
      // notice was the plain forced text — A's stray notice is fault 1, and
      // the '1 message' in that run was B's own expected notice).
      await signInViaForm(pageA, gw)
      await signInViaForm(pageB, gw)

      // B: a chat with one sent message, one typed-but-unsent message, and the
      // live-browser panel open — in a SECOND chat, opened through the app's
      // own public surfaces (#1096: the existing freshChat helper —
      // POST /api/v1/sessions + the /sessions/<id> deep-link route; no
      // test-only hook). The default place after sign-in is the first agent's
      // main chat (workspaceEntryFlow.ts), so this chat differs from it — that
      // difference is what lets the return-place checks below fail.
      const fc = await freshChat(pageB)
      await pageB.getByRole('combobox', { name: 'Message input' }).fill('G-22 sent message')
      await pageB.keyboard.press('Enter')
      // Strict mode: the product auto-titles the chat from its first message
      // ("Extra chat — G-22 sent message"), and that sidebar span also
      // contains this text — a bare getByText resolves to 2 elements (the
      // strict-mode violation an earlier run failed on). Assert B's own
      // message bubble, not any text carrying the phrase.
      await expect(
        pageB.getByTestId('user-message').filter({ hasText: 'G-22 sent message' }),
      ).toBeVisible()
      // #1096 running-turn requirement: the stand-in answers call 1 with its
      // narration and then HOLDS the tool round — the turn is left RUNNING
      // while B is ended. The narration painting proves call 1 was answered.
      await expect(pageB.getByText(TERMINAL_NARRATION, { exact: true })).toBeVisible({ timeout: 30_000 })
      await pageB.getByRole('button', { name: 'Open browser' }).click()
      // #1096 (review finding 6): the live-browser panel must be VISIBLY
      // open — its absence would make the /api/v1/browser/ws precondition
      // below vacuous.
      await expect(pageB.locator('[aria-label="Live browser panel"]')).toBeVisible({ timeout: 30_000 })
      await pageB.getByRole('combobox', { name: 'Message input' }).fill('G-22 unsent message')

      // The return place, read BEFORE A ends B (the return-place requirement): the second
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
        'the second chat is open=<session id> in the address (#1096)',
      ).toContain(`open=${fc.sessionId}`)

      // #1096 rework (review findings 1+6): the close window starts at the
      // CONFIRMING click, with the sockets open at that moment — not at the
      // dialog preparation. BOTH socket families are measured: the chat
      // socket (/api/v1/chat/ws) AND the live-browser socket
      // (/api/v1/browser/ws, src/lib/browserLiveWs.ts:352 — a plain
      // new WebSocket, so the same recorder wraps it). Each family gets its
      // is-open control at the dialog, before the click.
      const chatUrlPart = '/api/v1/chat/ws'
      const browserUrlPart = '/api/v1/browser/ws'
      // A ends B from the Sign-in section (B's row): the dialog is prepared
      // FIRST; the clock starts right before the confirming click.
      await openSignInSection(pageA)
      await pageA.getByRole('button', { name: /^End / }).first().click({ timeout: 30_000 })
      const socketsAtEnd = await socketsOpenIn(pageB, [chatUrlPart, browserUrlPart])
      expect(
        socketsAtEnd[chatUrlPart]!.length,
        'B holds an OPEN chat socket at the End dialog (close-measurement precondition)',
      ).toBeGreaterThan(0)
      expect(
        socketsAtEnd[browserUrlPart]!.length,
        'B holds an OPEN live-browser socket at the End dialog (close-measurement precondition)',
      ).toBeGreaterThan(0)
      expect(
        mock.calls(),
        'the stand-in still holds the tool round at the End dialog (the turn is running while B is ended)',
      ).toBe(1)
      // #1096 addition 1 (red evidence): record the first 401 B's page
      // receives from here on — B's own discovery path (the live-browser
      // panel's REST poll → forceLogout → client-side closes) against the
      // server's terminal request. Printed with the socket times below.
      let first401OnB: { t: number; u: string } | null = null
      pageB.on('response', (res) => {
        if (first401OnB === null && res.status() === 401) first401OnB = { t: Date.now(), u: res.url() }
      })
      const endClickedAt = Date.now()
      await confirmDialog(pageA, 'End sign-in')

      // Every socket B held OPEN at the dialog — chat AND live-browser — must
      // FIRE its close event: wait for the events (30 s so the wait itself
      // never eats the assertion), then assert the WINDOW against the
      // confirming-click time: closedAt − endClickedAt ≤ 15 s (the spec's
      // 15-second close window, measured in B, both families). No close-code
      // assertion (FR-097 is about the timely close; a forced close may
      // arrive as 1006).
      const heldIds = [...socketsAtEnd[chatUrlPart]!, ...socketsAtEnd[browserUrlPart]!].map((e) => e.id)
      // #1096 addition 1: the recorder's times live only in
      // window.__wsEvents — PRINT them into the log at both failure points
      // below. This pre-poll print covers a red at the close-event poll
      // itself (a socket that never closes): openedAt per held socket and the
      // first 401 B received (B's page-first discovery vs the server's
      // teardown). No assert here.
      const sockDiagPre = await pageB.evaluate(
        (ids: number[]) =>
          (((window as unknown as { __wsEvents?: WsEvent[] }).__wsEvents) ?? [])
            .filter((e) => ids.includes(e.id))
            .map((e) => ({
              id: e.id, url: e.url, openedAt: e.openedAt, errorAt: e.errorAt,
              closeCalledAt: e.closeCalledAt, closeCalledCode: e.closeCalledCode,
              closedAt: e.closedAt, code: e.code,
            })),
        heldIds,
      )
      console.log(
        'G22-SOCKET-TIMES-pre endClickedAt=', endClickedAt,
        'first401OnB=', JSON.stringify(first401OnB),
        'sockets=', JSON.stringify(sockDiagPre),
      )
      // expect.poll (not a bare waitForFunction) so a socket that never closes
      // fails HERE with the named message — the planted-break rule wants the
      // red at its own check, as the #1096 planted-break rule requires.
      await expect
        .poll(
          async () => {
            const evts = await pageB.evaluate(
              (): WsEvent[] => (window as unknown as { __wsEvents?: WsEvent[] }).__wsEvents ?? [],
            )
            return heldIds.every((id) => evts.some((e) => e.id === id && e.closedAt !== null))
          },
          {
            timeout: 30_000,
            message:
              'every socket B held open at the dialog (chat AND live-browser) must fire its close event after the confirming click',
          },
        )
        .toBe(true)
      // #1096 addition 1, second print (a red INSIDE the family loop
      // below — the ≤15 s window, the error frame's arrival, its text or the
      // 1008 code): every held socket's recorded times, including
      // closeCalledAt/closeCalledCode (what the PAGE itself passed to
      // close() — page-first vs server-first) and closedAt/code (the close
      // event), plus the first 401. No assert here.
      const sockDiag = await pageB.evaluate(
        (ids: number[]) =>
          (((window as unknown as { __wsEvents?: WsEvent[] }).__wsEvents) ?? [])
            .filter((e) => ids.includes(e.id))
            .map((e) => ({
              id: e.id, url: e.url, openedAt: e.openedAt, errorAt: e.errorAt,
              errorText: e.errorText, closeCalledAt: e.closeCalledAt,
              closeCalledCode: e.closeCalledCode, closedAt: e.closedAt, code: e.code,
            })),
        heldIds,
      )
      console.log(
        'G22-SOCKET-TIMES endClickedAt=', endClickedAt,
        'first401OnB=', JSON.stringify(first401OnB),
        'sockets=', JSON.stringify(sockDiag),
      )
      for (const [family, urlPart, socks] of [
        ['chat', chatUrlPart, socketsAtEnd[chatUrlPart]!],
        ['live-browser', browserUrlPart, socketsAtEnd[browserUrlPart]!],
      ] as const) {
        const after = await chatWsEvents(pageB, urlPart)
        for (const sock of socks) {
          const closed = after.find((e) => e.id === sock.id)
          // NaN (no close) fails here; a close before the click fails here too.
          expect(
            closed?.closedAt ?? Number.NaN,
            `${family} socket #${sock.id} fired its close event after the confirming click`,
          ).toBeGreaterThan(endClickedAt)
          expect(
            closed!.closedAt! - endClickedAt,
            `#1096: ${family} socket #${sock.id} closed within 15 s of the confirming click (spec window)`,
          ).toBeLessThanOrEqual(15_000)
          // contracts/asyncapi.yaml (info.description + browser channel): the
          // server closes an ended sign-in's open socket "sending the error
          // frame and 1008 when the connection still carries data" — both
          // families. These two asserts are what distinguish the server's
          // terminal request from B's own client-side discovery (the
          // live-browser panel's REST poll hits 401 → forceLogout →
          // navigation closes the sockets with code 1006 and NO error frame —
          // the early M-G22 mutant survived the bare close-event poll this
          // way, so a mutant that skips the server teardown dies HERE).
          // NaN (no error frame) fails the first assert; a frame that arrived
          // before the click fails it too.
          expect(
            closed?.errorAt ?? Number.NaN,
            `${family} socket #${sock.id} received the contract's error frame before its close (asyncapi: the server closes an ended sign-in's open socket with the error frame)`,
          ).toBeGreaterThan(endClickedAt)
          // #1096: the frame TEXT identifies WHICH error frame —
          // "This browser's sign-in has ended.", the sign-in-ended ErrorFrame
          // (pkg/gateway/browser_signin_sockets.go signInEndedMessage; the
          // #1096 pins the text as the held-socket check). A reconnect
          // of the ended sign-in is also refused with an error frame + 1008,
          // so text + held-id matching together prove it was THIS socket's
          // terminal request.
          expect(
            closed?.errorText,
            `${family} socket #${sock.id} received the sign-in-ended error frame text (#1096: the frame TEXT identifies the contract's error frame)`,
          ).toBe("This browser's sign-in has ended.")
          expect(
            closed?.code,
            `${family} socket #${sock.id} closed with 1008 (asyncapi: the server closes an ended sign-in's open socket with close 1008; the SPA goes to the sign-in screen on 1008)`,
          ).toBe(1008)
        }
      }

      // End state (#1096): within 15 s B is on the sign-in screen, no
      // error page. The e2e oracle is the END STATE — the error-page FLASH in
      // between is covered by the unit suite (authRecheck.test), not
      // re-observed here.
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

      // #1096: 'Authentication failed' must not paint BEFORE B signs in
      // again either (checked after the re-sign-in below as well).
      await expect(pageB.getByText('Authentication failed for the live browser view')).not.toBeVisible()

      // #1096 running-turn requirement: B is ended — release the stand-in's
      // held tool round NOW. The turn keeps running on the gateway (ADR-082:
      // only an explicit Stop ends a turn), completes after the release, and
      // its final answer must be in the same chat when B returns (asserted
      // below, after the re-sign-in).
      mock.finishToolRound()

      // After signing in again, B is back on the chat it was on (FR-097
      // return). #1096 correction: NOT loginAs — its opening page.goto('/')
      // re-enters the app and the route guard then saves "/" as the return
      // place over the saved chat (src/routes/-authenticatedBeforeLoad.ts:26
      // and :51-54). B is ALREADY on the sign-in screen, so the row signs in
      // on it with the shared helper's form function directly; the helper's
      // return still does not prove the reload finished (src/lib/signIn.ts
      // reloadAt re-addresses then reloads), so the same banner wait as
      // signInViaForm applies before the row drives the app.
      await completeLoginForm(pageB, { username: 'admin', password: 'admin123' })
      await expect(pageB.getByRole('banner')).toBeVisible({ timeout: 30_000 })
      // #1096: two checks. Either one alone can be satisfied by the
      // last-chat-per-workspace localStorage (src/store/session.ts:79) without
      // the return place surviving, so BOTH must hold.
      await expect(
        pageB.locator(`[data-active-session-id="${fc.sessionId}"]`),
        'FR-097: the re-opened surface is bound to the session B was on',
      ).toBeVisible({ timeout: 30_000 })
      // #1096: the address check WAITS (30 s) instead of one read — the
      // reload after sign-in takes a moment. Strictness unchanged: toHaveURL
      // with a string is exact full-URL equality, so open=<session id> must
      // match (FR-097: B returns to the address B was on, not the default
      // main chat).
      await expect(pageB).toHaveURL(addrBefore, { timeout: 30_000 })
      // Same strict-mode hazard as the send-site assert above: the auto-titled
      // chat in the sidebar contains the message text. Assert the message
      // bubble — B's chat history survived the forced sign-out.
      await expect(
        pageB.getByTestId('user-message').filter({ hasText: 'G-22 sent message' }),
      ).toBeVisible()
      // #1096 running-turn assertion (review finding 4): the turn B left
      // RUNNING when it was ended must have FINISHED — its final answer is in
      // the SAME chat after B returns. If the product aborted the turn on the
      // forced sign-out, this stays empty and the row is red.
      await expect(pageB.getByText(G22_FINAL_ANSWER, { exact: true })).toBeVisible({ timeout: 30_000 })

      // No "Authentication failed for the live browser view" paints after the
      // re-sign-in either (R2-MAJ-002). The running turn's finish is no longer
      // claimed in a comment — it is ASSERTED above (G22_FINAL_ANSWER in the
      // same chat; ADR-082 — only an explicit Stop ends a turn).
      await expect(pageB.getByText('Authentication failed for the live browser view')).not.toBeVisible()

      // A's manual Sign out shows no notice of any kind (its removal saved):
      // #1096 — WAIT for the sign-in page first, then check the ONE
      // notice element the login screen renders (src/routes/login.tsx:130,
      // Callout data-testid="logout-notice", conditional on a notice being
      // present) is absent. Any text it could carry — forced sign-out or
      // server error — renders through that single element.
      await openAccountMenu(pageA)
      await pageA.getByRole('menuitem', { name: 'Sign out' }).click()
      await expect(pageA).toHaveURL(/#\/login/)
      // #1096: the notice element mounts in an effect AFTER the sign-in
      // page's first draw (src/routes/login.tsx), so a no-notice read
      // taken at once can pass on an undrawn page. The page must be
      // drawn and its effects run first: the Username field visible and
      // holding a typed value — then the no-notice check below means
      // something.
      await expect(pageA.locator('#login-username')).toBeVisible({ timeout: 30_000 })
      await pageA.locator('#login-username').fill('g22')
      await expect(pageA.locator('#login-username')).toHaveValue('g22')
      await expect(pageA.getByTestId('logout-notice')).not.toBeVisible()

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
      // state (#1096). The shared-row assert stays as is.
      await expect(page.getByRole('button', { name: /^End / }).first()).toBeVisible({ timeout: 30_000 })
      // #1096: each entry must prove it LANDS on Sign-in — heading AND
      // address. Entry 1 rides the account menu from the workspace, so its
      // premise needs no other section first.
      await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible({ timeout: 30_000 })
      await expect(page).toHaveURL(/tab=signin/, { timeout: 30_000 })
      // 2. From search ("browsers"): the entry opens Sign-in. Premise first
      // (review finding 3): move to ANOTHER section, so the click below must
      // really NAVIGATE — from Sign-in itself a dead entry could not be
      // told apart from the page already being there.
      await page.goto('#/settings?tab=providers')
      await expect(page.getByRole('heading', { name: 'Providers', level: 2 })).toBeVisible({ timeout: 30_000 })
      await page.getByRole('searchbox', { name: /search/i }).fill('browsers')
      await page.getByTestId('settings-search-results').getByText('Signed-in browsers').click()
      await expect(page).toHaveURL(/tab=signin/, { timeout: 30_000 })
      await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible({ timeout: 30_000 })
      // 3. From the old ?tab=devices link — same other-section premise, and
      // the address must STAY tab=devices (FR-103: the alias opens Sign-in at
      // the old address).
      await page.goto('#/settings?tab=providers')
      await expect(page.getByRole('heading', { name: 'Providers', level: 2 })).toBeVisible({ timeout: 30_000 })
      await page.goto('#/settings?tab=devices')
      await expect(page).toHaveURL(/tab=devices/, { timeout: 30_000 })
      await expect(page.getByRole('heading', { name: 'Sign-in', level: 2 })).toBeVisible({ timeout: 30_000 })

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
      // Browser labels can repeat. Use the exact ID of a row with an End button on both pages.
      const endIdsOf = (scope: Page) => scope.getByRole('button', { name: /^End / })
        .evaluateAll(buttons => buttons.map(button => button.getAttribute('data-end-id') ?? ''))
      const staleIds = await endIdsOf(page4)
      const liveIds = await endIdsOf(page)
      const sharedIds = staleIds.filter(id => id !== '' && liveIds.includes(id))
      expect(
        sharedIds.length,
        'the stale tab and the first browser must share a row both may end (the 404 race is constructed here)',
      ).toBeGreaterThan(0)
      const staleEndId = sharedIds[0]!
      expect(staleEndId, 'the identified row pins its unique data-end-id').not.toBe('')

      // Do not infer that the row is non-current just because the UI gave it an End button.
      for (const viewer of [page, page4]) {
        const response = await viewer.request.get(LIST_PATH, { timeout: 30_000 })
        expect(response.status(), 'the viewer is still signed in before the End action').toBe(200)
        const { sessions } = BrowserSessionList.parse(await response.json())
        const current = sessions.filter(session => session.current)
        expect(current, 'the server identifies exactly one current sign-in for this viewer').toHaveLength(1)
        expect(staleEndId, 'the selected ID is not the viewer’s own sign-in').not.toBe(current[0]!.id)
        expect(sessions.find(session => session.id === staleEndId), 'the identified sign-in is still live in both browsers').toMatchObject({ current: false })
      }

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

test.describe('G-24 — a password change ends every browser; sign-in already ended the old app key', () => {
  test('a password change ends every browser; sign-in already ended the old app key', async ({ browser }) => {
    // This row's gateway carries the SEEDED admin (#1096 — see g24SeedUsers
    // above). The bearer leg's legacy token is added after the start, so no
    // sign-in answer is ever read for it.
    const { mock, gw } = await startRowGateway({ seedUsers: g24SeedUsers() })
    try {
      // With a user already in config.json, onboarding answers 409 and nothing
      // marks setup done — the flag lives in onboarding state
      // (pkg/onboarding/onboarding.go, Manager.state.OnboardingComplete), and a
      // signed-in browser is otherwise sent to /onboarding
      // (src/routes/-authenticatedBeforeLoad.ts). Mark it done on the wire:
      // PATCH /api/v1/state (rest_status.go — AppStatePatchRequest requires
      // onboarding_complete true) and require 200 before any row step. Inside
      // the try: a failed setup must still reach the finally's mock/gw cleanup.
      const stateRes = await gw.apiFetch('PATCH', '/api/v1/state', { onboarding_complete: true })
      expect(
        stateRes.status,
        'G-24 setup: the seeded gateway must accept marking onboarding complete',
      ).toBe(200)
      await addLegacyAppToken(gw)
      // Four requirements for this row, each with its own check (#1096):
      // 1. the cookie VALUES of A and B are read BEFORE the change and the
      //    SAVED values are used afterwards (the server clears A's cookie
      //    with its answer; reading after would find none or send an empty
      //    one — a false green);
      // 2. before the change, both browsers and the script's cookie answer 200
      //    on the SAME address the after-checks use — only then does a later
      //    401 prove the sign-out (an address that never worked would pass
      //    vacuously);
      // 3. the script's app token gets its own Bearer leg (spec
      //    signed-in-browsers-spec.md row G-24) on an address that accepts app
      //    tokens (GET /api/v1/workspaces): 200 before the first sign-in, 401
      //    right after it, and still 401 after the change. A sign-in removes
      //    the account's older app tokens (#2229), so the row cannot show the
      //    change ending a live one; the Go test
      //    TestChangePassword_EndsAllBrowsersAndTokens
      //    (pkg/gateway/browser_sessions_lifecycle_test.go) proves that.
      // 4. BOTH changes WAIT FOR the finished answer — waitForResponse on
      //    POST /api/v1/auth/change-password, ARMED BEFORE the Save click
      //    (30 s named limit), status 200 asserted — and the old password
      //    works again after the password is changed back.
      const ctxA = await browser.newContext({ baseURL: gw.baseURL })
      const ctxB = await browser.newContext({ baseURL: gw.baseURL })
      const pageA = await ctxA.newPage()
      // A request context with no cookies: only the Bearer header can answer.
      const appClient = await playwrightRequest.newContext({ baseURL: gw.baseURL })
      await expectBearerIn(appClient, G24_LEGACY_APP_TOKEN, 'the app token works before the first sign-in (Bearer 200)')
      await signInViaForm(pageA, gw)
      await expectBearerOut(appClient, G24_LEGACY_APP_TOKEN, 'the first sign-in removed the older app token (Bearer 401)')
      const pageB = await ctxB.newPage()
      await signInViaForm(pageB, gw)
      const script = await scriptedSignIn('admin', 'admin123', gw.baseURL)

      const changePasswordOn = async (page: Page, current: string, next: string, what: string) => {
        // The local-mode change-password form renders on the profile screen
        // (src/routes/_app/profile.tsx → ProfileSection).
        await page.goto('#/profile')
        await page.getByRole('button', { name: /change password/i }).click()
        await page.getByLabel(/current password/i).fill(current)
        await page.getByLabel(/^new password/i).fill(next)
        await page.getByLabel(/confirm new password/i).fill(next)
        // Requirement 4 (#1096; an earlier red run raced a change that
        // had not finished): the POST response is armed BEFORE the click and
        // its status is asserted — the server hashes, ends sign-ins, reloads
        // the config store and only then answers (#1096), so until the
        // 200 the sign-out checks below would race a half-applied change.
        const respPromise = page.waitForResponse(
          (r) => r.url().includes('/api/v1/auth/change-password') && r.request().method() === 'POST',
          { timeout: 30_000 },
        )
        await page.getByRole('button', { name: /save|change/i }).click()
        const resp = await respPromise
        expect(
          resp.status(),
          `${what}: the change-password POST answers 200 (waitForResponse armed before the click, 30 s)`,
        ).toBe(200)
      }

      // Requirement 1: the values are saved BEFORE the change and reused after.
      const aCookie = await cookieValueOf(ctxA)
      const bCookie = await cookieValueOf(ctxB)

      // Requirement 2: every sign-in works BEFORE the change — 200 on the same
      // address the after-checks use.
      await expectSignedIn(pageA.request, aCookie, 'A is signed in before the change')
      await expectSignedIn(pageB.request, bCookie, 'B is signed in before the change')
      await expectSignedIn(script.jar, script.cookieValue, 'the script is signed in before the change (cookie)')

      await changePasswordOn(pageA, 'admin123', 'admin123-new', 'change to admin123-new')

      await expectSignedOut(pageA.request, aCookie, 'A is signed out')
      await expectSignedOut(pageB.request, bCookie, 'B is signed out')
      await expectSignedOut(script.jar, script.cookieValue, 'the script\'s session cookie is signed out')
      await expectBearerOut(script.jar, G24_LEGACY_APP_TOKEN, 'the script\'s APP TOKEN is still refused after the change (Bearer 401)')

      // Restore the password at once so the rest of the run keeps its account.
      // Requirement 4 applies to this change too: same armed wait, same 200.
      await signInViaForm(pageA, gw, 'admin123-new')
      await changePasswordOn(pageA, 'admin123-new', 'admin123', 'change back to admin123')

      // Requirement 4's last leg: the OLD password works again.
      const again = await scriptedSignIn('admin', 'admin123', gw.baseURL)
      await expectSignedIn(again.jar, again.cookieValue, 'the old password signs in again after the change back')

      await appClient.dispose()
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
// #1096, re-oracle of G-27 under ADR-067: the preview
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

      // #1096 addition: a live link also serves from a PRIVATE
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

      // #1096: A mints her OWN preview link BEFORE the End — a post-End
      // mint could not tell "A's grant survived" from "A's grant was minted
      // fresh afterwards". A's link is minted while both sessions are alive,
      // serves here, and must still serve after B is ended (asserted below).
      await pageA.goto(`${gw.baseURL}/#/library?workspace=${workspaceId}`)
      await pageA.getByTestId('library-row-page.html').click({ timeout: 30_000 })
      const frameA = pageA.getByTestId('library-html-preview-frame')
      await expect(frameA).toBeVisible({ timeout: 20_000 })
      const aPreviewUrl = await frameA.getAttribute('src')
      expect(aPreviewUrl, 'A\'s own freshly minted preview names the /library-preview/ prefix').toContain('/library-preview/')
      const servedA = await pageA.request.get(aPreviewUrl!, { timeout: 30_000 })
      expect(servedA.status(), 'A\'s own freshly minted preview serves before the revocation').toBe(200)

      // A ends B from a SECOND tab in the SAME browser context (same A
      // session), leaving tab 1's Library and its preview pane OPEN —
      // #1096: LibraryPreviewPane.tsx revokes the preview link on
      // unmount (DELETE /library/preview-token/...) BY DESIGN, so the
      // earlier mechanism (navigating pageA itself to the Sign-in section)
      // unmounted A's own preview and killed A's link — the 404 the row
      // then saw at the A-still-serves check was the TEST's doing, not the
      // product's. (Correction to an earlier red run: that run never
      // reached that check at all — its G-27 stopped at the old flow
      // defect, spec.ts:1287.) The direct-address entry stays (#1096's
      // shell-less-Library analysis and the earlier goBack disproof are
      // the record; G-23 entry 3 proves the app honors ?tab=devices and
      // entry 1 the canonical tab=signin address).
      const pageA2 = await ctxA.newPage()
      await pageA2.goto(`${gw.baseURL}/#/settings?tab=signin`)
      await expect(
        pageA2.getByRole('heading', { name: 'Sign-in', level: 2 }),
        'A reaches the Sign-in section by its address in the second tab',
      ).toBeVisible({ timeout: 30_000 })
      await pageA2.getByRole('button', { name: /^End / }).first().click({ timeout: 30_000 })
      await confirmDialog(pageA2, 'End sign-in')
      await expect(pageA2.getByText(/is signed out\./)).toBeVisible({ timeout: 15_000 })

      // B's link is refused now (the granted bytes are gone), and from the
      // same private window too; A's PRE-MINTED link still serves.
      const refusedB = await pageB.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(refusedB.status(), 'B\'s revoked link answers 404').toBe(404)
      const refusedPrivate = await privatePage.request.get(bPreviewUrl!, { timeout: 30_000 })
      expect(refusedPrivate.status(), 'the revoked link is refused in a private window too').toBe(404)
      await privateCtx.close()

      const servedAAfter = await pageA.request.get(aPreviewUrl!, { timeout: 30_000 })
      expect(servedAAfter.status(), 'A\'s own preview link (minted BEFORE the End) still serves').toBe(200)

      await ctxA.close()
      await ctxB.close()
    } finally {
      await mock.close()
      await gw.stop()
    }
  })
})
