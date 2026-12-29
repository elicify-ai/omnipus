/**
 * manualSignOut.test.tsx — signed-in-browsers-spec.md, RED.
 *
 * Test Plan order 29 (FR-105, FR-104, FR-106; "Manual Sign out" result
 * table). Drives the REAL Sidebar "Sign out" control (`Sidebar.tsx::
 * handleLogout` → `signIn.ts::signOutHere` → the REAL `logout()` through the
 * REAL http.ts wrapper, CSRF retry included); only the transport (global
 * fetch) and the shell's other reads are stubbed. The sign-in screen that
 * renders the notice is the real /login route.
 *
 * #1096 review (three faults fixed here before the red run):
 *   1. The one-shot consumer is not the oracle once the screen painted:
 *      rows that end ON the sign-in screen assert the notice ON THE SCREEN
 *      (the login screen already called consumeSignOutNotice once, so a
 *      second read is null by design on a passing product).
 *   2. No cross-test module-state influence: each test ends by letting
 *      authLogout's `_logoutScheduled` 2-second debounce expire (afterEach
 *      waits it out on real timers; manualSignOutPending settles inside
 *      every row's own flow). The resetModules + fresh-imports variant was
 *      TRIED and is broken here — a full-file run died 12/12 on the
 *      route tree's circular imports (TypeError at __root.tsx:33 via
 *      routeTree.gen.ts:11) — so the teardown alternative is what
 *      this file does.
 *   3. The storage-denied spy sits on Storage.prototype.setItem and
 *      discriminates (it throws only for the sessionStorage
 *      receiver, localStorage stays live) — the test PROVES it intercepts on
 *      both legs: a sessionStorage write throws AND a localStorage write
 *      still lands. An instance spy on window.sessionStorage was
 *      proven to MISS the interception in a full-file run (it hit "expected
 *      [Function] to throw an error" at the proof), so the
 *      prototype form is what this file uses.
 *
 * Oracles (spec, never code) — the result table:
 *   - 204 → no notice (today's behaviour, unchanged).
 *   - 500 (the uncoded "Signed out, but the change could not be saved"
 *     included) or another error answer → "The server answered with an
 *     error, so this browser's sign-in may still work. To end it for sure,
 *     sign in and choose Sign out other browsers in Settings → Sign-in."
 *   - no answer (network failure or the 15-second limit) → "No answer was
 *     received from the server, so this browser's sign-in may still work.
 *     To end it for sure, sign in and choose Sign out other browsers in
 *     Settings → Sign-in."
 *   - While the manual sign-out waits for its answer, a 1008 close or a 401
 *     on this browser does NOT start forceLogout's own notice; the manual
 *     result decides the notice.
 *
 * RED on release: manual sign-out shows no notice at all — every
 * notice-bearing test fails naming FR-105; the 204 row pins the unchanged
 * behaviour. The ordering rows 1-3 are RED for their OWN reason on the
 * unchanged product (finishManualSignOut drops the manual protection the
 * instant the answer arrives, so the later 1008/401 reaches forceLogout and
 * it writes the reason key the empty asserts refuse).
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import type { ReactNode } from 'react'
import { render, screen, fireEvent, cleanup, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRouter, createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useSidebarStore } from '@/store/sidebar'
import { forceLogout, consumeSignOutNotice, LOGOUT_REASON_KEY } from '@/lib/authLogout'
import * as authLogoutModule from '@/lib/authLogout'
import { handleAuthError, queryClient } from '@/lib/queryClient'
import { fetchAppState, validateToken } from '@/lib/api'
import { ApiError } from '@/lib/api-error'

// The shell's reads are stubbed at the API boundary (the settingsMap
// pattern); `logout` is deliberately NOT overridden — it stays the real
// client call through the real http.ts, so the 15-second limit and the CSRF
// recovery the spec pins are the production ones.
//
// The chat runtime provider is NOT this test's unit: it opens the chat
// WebSocket on mount (AppShell hosts it for cross-screen continuity), which
// jsdom cannot do — mocked as a children pass-through, exactly as
// AppShell.test.tsx does. A minimal WebSocket stub is kept as well for any
// other construct-on-mount site.
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: ReactNode }) => children ?? null,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: vi.fn(async () => ({
      onboarding_complete: true,
      identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
    })),
    validateToken: vi.fn(async () => ({ username: 'signout-tester' })),
    fetchNotifications: vi.fn(async () => ({ notifications: [], unread_count: 0 })),
    fetchTasks: vi.fn(async () => []),
    fetchAgents: vi.fn(async () => []),
    fetchVersion: vi.fn(async () => ({ version: 'test', build_sha: 'test' })),
    fetchWorkspaces: vi.fn(async () => [
      { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
    ]),
    fetchSessions: vi.fn(async () => []),
    fetchKnowledgeBaseInfo: vi.fn(async () => ({
      workspace_id: 'ws-1', root_path: '', is_knowledge_base: false, marker: 'none',
    })),
    fetchConfig: vi.fn(async () => ({ gateway: {}, data: { session_retention_days: 90 } })),
    fetchStorageStats: vi.fn(async () => ({
      workspace_size_bytes: 10, session_count: 0, memory_entry_count: 0, warnings: [],
    })),
    fetchRetentionSettings: vi.fn(async () => ({
      session_days: 90, memory_retros_days: 180, memory_retros_forever: false, keep_everything_forever: false,
    })),
    fetchMemorySettings: vi.fn(async () => ({})),
    fetchProviders: vi.fn(async () => []),
    fetchCredentials: vi.fn(async () => []),
  }
})

// ── Transport stub: only the logout call and the CSRF recovery hit fetch ────

type Reply = { status: number; body?: unknown } | { fail: 'network' } | { hang: true }
let logoutReply: Reply = { status: 204 }
/** Releases a hanging logout with the given reply (the row-6 ordering). */
let releaseLogout: ((reply: Exclude<Reply, { hang: true }>) => void) | null = null
/** Set when the hanging logout fetch's promise actually settled — the loud
 * "the answer went through the stub" sign the held-answer rows wait for
 * before they call releaseLogout (no silent ?.). */
let logoutFetchSettled = false

/** Builds the stub's Response; 204/205/304 are null-body statuses — the
 * Response constructor throws on a body for them, which the client would
 * read as a network failure instead of the scripted answer. */
function replyResponse(status: number, body: unknown): Response {
  if (status === 204 || status === 205 || status === 304) return new Response(null, { status })
  return new Response(JSON.stringify(body ?? {}), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

async function stubbedFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = String(input)
  const method = (init?.method ?? 'GET').toUpperCase()
  if (method === 'POST' && url.includes('/api/v1/auth/logout')) {
    if ('fail' in logoutReply) throw new TypeError('Failed to fetch')
    if ('hang' in logoutReply) {
      const signal = init?.signal
      return new Promise<Response>((resolve, reject) => {
        releaseLogout = (reply) => {
          if ('fail' in reply) reject(new TypeError('Failed to fetch'))
          else resolve(replyResponse(reply.status, reply.body))
          logoutFetchSettled = true
        }
        if (signal?.aborted) reject(new DOMException('Aborted', 'AbortError'))
        else signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
      })
    }
    return replyResponse(logoutReply.status, logoutReply.body)
  }
  // Unmatched reads (the CSRF recovery's /state) succeed.
  return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
}

const ERROR_NOTICE =
  'The server answered with an error, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'
const NO_ANSWER_NOTICE =
  'No answer was received from the server, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'
// The forced sign-out notice with nothing unsent (authLogout.ts NEUTRAL_NOTICE
// shape) — what consumeSignOutNotice() hands the login screen when a forced
// logout wrote its reason and no manual result survived.
const FORCED_NOTICE_NO_UNSENT = 'You were signed out of this browser. Sign in to continue.'

let originalCsrf: string | undefined

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(stubbedFetch))
  // The client refuses a state-changing request without the CSRF cookie
  // (http.ts::gateAndDispatch, csrf_missing). Without it every row here dies
  // before fetch — and the no-answer rows would be green for the wrong
  // reason. The cookie is set so the logout walks the real request path (the
  // r51e test pattern).
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
  document.cookie = 'csrf=laneC-manual-signout; Path=/'
  // jsdom does not implement matchMedia; the Sidebar's canPin initialiser
  // (Sidebar.tsx) calls it on mount. The standard shim; matches: false keeps
  // the viewport overlay-shaped (isOpen=true opens it).
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  })
  // jsdom has no WebSocket; nothing in this test's unit may open one.
  class StubWebSocket {
    static OPEN = 1
    static CLOSED = 3
    readyState = 1
    onopen: unknown = null
    onclose: unknown = null
    onerror: unknown = null
    onmessage: unknown = null
    send = vi.fn()
    close = vi.fn()
    addEventListener = vi.fn()
    removeEventListener = vi.fn()
  }
  vi.stubGlobal('WebSocket', StubWebSocket as unknown as typeof WebSocket)
  window.localStorage.setItem('omnipus_auth_username', 'signout-tester')
  rememberIdentityMode('local')
  logoutReply = { status: 204 }
  logoutFetchSettled = false
  gateSettled = false
})

afterEach(async () => {
  cleanup()
  releaseLogout = null
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  vi.useRealTimers()
  rememberIdentityMode(undefined)
  window.sessionStorage.clear()
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
  // The teardown alternative — vi.resetModules + fresh imports — breaks the
  // route tree's circular imports (TypeError at __root.tsx:33 via
  // routeTree.gen.ts:11, every row dead), so module state is handled here
  // instead. The only state that leaks between tests is authLogout's
  // _logoutScheduled 2-second debounce (manualSignOutPending settles inside
  // every row's own flow — the manual answer arrives or is cut within the
  // row), so each test ends by letting the window expire before the next one
  // starts. The wait is REAL on purpose: the 2 s timer is scheduled with
  // real timers inside each test, so fake timers activated afterwards cannot
  // advance it — controlling it would need a whole-file fake-timer substrate.
  await new Promise((resolve) => setTimeout(resolve, 2_100))
})

/** Renders the real shell on a route (the person is signed in — the auth
 * username is set in beforeEach). Extracted from openSettingsAndSignOut so
 * the re-entry rows can render a fresh signed-in shell without
 * signing out. Returns the router so a row can drive a page change through
 * the sign-in gate (the held-answer orderings). */
async function renderShellAt(
  route = '/settings',
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  }),
) {
  // The Sidebar's account menu must be open for its Sign out item to exist
  // (Sidebar.test.tsx::openUserMenu is the repo's established way in).
  useSidebarStore.setState({ isOpen: true, isPinned: false })
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [route] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return router
}

/** Opens the Sidebar account menu and returns its Sign out item, WITHOUT
 * clicking — held-answer row 3 starts the gate check between opening the
 * menu and the click. */
async function openAccountMenu(): Promise<HTMLElement> {
  const trigger = await screen.findByTestId('sidebar-profile-trigger', {}, { timeout: 8000 })
  await act(async () => {
    fireEvent.pointerDown(trigger, { button: 0, pointerType: 'mouse' })
    fireEvent.pointerUp(trigger, { button: 0, pointerType: 'mouse' })
  })
  // The Sidebar's Sign out control: a Radix DropdownMenuItem renders with
  // role menuitem (the account menu is open at this point).
  return screen.findByRole('menuitem', { name: 'Sign out' }, { timeout: 8000 })
}

async function openAccountMenuAndClickSignOut(fakeTimersBeforeClick = false) {
  const button = await openAccountMenu()
  if (fakeTimersBeforeClick) {
    // FR-106: the 15-second abort timer is armed by the request itself, so
    // the fake timers must run BEFORE the click that starts it;
    // shouldAdvanceTime keeps the findBy* waits live.
    vi.useFakeTimers({ shouldAdvanceTime: true })
  }
  fireEvent.click(button)
}

async function openSettingsAndSignOut(fakeTimersBeforeClick = false) {
  const router = await renderShellAt()
  await openAccountMenuAndClickSignOut(fakeTimersBeforeClick)
  return router
}

// ── The sign-in gate on a page change ────────────────────────────────────────
//
// The app routes' gate is authenticatedBeforeLoad
// (src/routes/-authenticatedBeforeLoad.ts): its first await is fetchAppState,
// so deferring that mock holds the whole check for any gate run — on this
// product and on the first fix version. "The server still says signed in" is the
// signed-in app state below (the vi.mock of @/lib/api): the gate lets the
// person through. These helpers exist for the held-answer orderings; the
// established rows never touch them.
const APP_STATE_SIGNED_IN = {
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
} as const

let releaseGate: (() => void) | null = null
let gateRuns = 0
/** Set when the held gate's deferred actually resolved — the loud "the held
 * answer went through the stub" sign the held-answer rows wait for before
 * they call releaseGate (no silent ?.). */
let gateSettled = false

/** The gate reuses a "signed in" answer for up to 30 seconds. These rows are
 * about a page change that really asks the server, so its last answer goes. */
function forgetSignedInAnswer(): void {
  queryClient.removeQueries({ queryKey: ['app-state'] })
}

/** The gate's next check runs and answers signed in at once (counted). */
function passGateOnce(): void {
  forgetSignedInAnswer()
  gateRuns = 0
  gateSettled = false
  releaseGate = null
  vi.mocked(fetchAppState).mockImplementationOnce(() => {
    gateRuns += 1
    return Promise.resolve({ ...APP_STATE_SIGNED_IN })
  })
}

/** The gate's next check is HELD: fetchAppState pends until releaseGate().
 * The person is mid-page-change for as long as the test wants. */
function holdNextGateCheck(): void {
  forgetSignedInAnswer()
  gateRuns = 0
  gateSettled = false
  releaseGate = null
  vi.mocked(fetchAppState).mockImplementationOnce(() => {
    gateRuns += 1
    return new Promise((resolve) => {
      releaseGate = () => {
        resolve({ ...APP_STATE_SIGNED_IN })
        gateSettled = true
      }
    })
  })
}

/** Proves the held check was really the gate's, not a silent skip — a page
 * change that never reached the gate must fail loudly here, never pass the
 * no-notice oracle without having exercised the path the oracle names. */
function expectGateRan(): void {
  expect(gateRuns, 'the page change must have run the sign-in gate exactly once').toBe(1)
}

describe('FR-105 — the manual Sign out result decides the notice on the sign-in screen', () => {
  it('204: no notice (today\'s behaviour, unchanged)', async () => {
    logoutReply = { status: 204 }
    await openSettingsAndSignOut()
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    expect(screen.queryByText(ERROR_NOTICE)).not.toBeInTheDocument()
    expect(screen.queryByText(NO_ANSWER_NOTICE)).not.toBeInTheDocument()
  })

  it('500 with the uncoded save-failed body: the error notice', async () => {
    logoutReply = { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('500 with any other error body: the same error notice', async () => {
    logoutReply = { status: 500, body: { error: 'something else broke' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('network failure: the no-answer notice', async () => {
    logoutReply = { fail: 'network' }
    await openSettingsAndSignOut()
    expect(await screen.findByText(NO_ANSWER_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('no answer within 15 seconds (FR-106): the no-answer notice, never a claim either way', async () => {
    logoutReply = { hang: true }
    // FR-106: the fake timers must run before the request starts (the
    // fakeTimersBeforeClick flag above), so the 15-second abort actually
    // fires on the advance below.
    await openSettingsAndSignOut(true)
    // FR-106: the manual logout ends on the client within 15 s — the pending
    // wait is cut, the outcome is "no answer" and the sign-in screen says so.
    await vi.advanceTimersByTimeAsync(15_000)
    await waitFor(() => expect(screen.getByText(NO_ANSWER_NOTICE)).toBeInTheDocument())
  })

  it('a 401 answer to the manual logout: the error notice, never forceLogout\'s notice (FR-105 "another error answer"; the manual result decides)', async () => {
    logoutReply = { status: 401, body: { error: 'session expired' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
    expect(screen.queryByText('You were signed out of this browser. Sign in to continue.')).not.toBeInTheDocument()
  })

  it('a 1008 close while the manual sign-out waits does not start forceLogout\'s notice — the manual result decides', async () => {
    logoutReply = { hang: true }
    await openSettingsAndSignOut()
    // What the chat/live-browser socket client does on a 1008 close while
    // the manual logout is in flight:
    forceLogout('elsewhere')
    // The manual answer arrives (still pending at the 1008 moment — no abort
    // of the manual request happened).
    releaseLogout?.({ status: 500, body: { error: 'Signed out, but the change could not be saved' } })
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    expect(screen.getByText(ERROR_NOTICE)).toBeInTheDocument()
    expect(screen.queryByText('You were signed out of this browser. Sign in to continue.')).not.toBeInTheDocument()
  })
})

// ── The core ordering (#1096): the manual protection must outlive
// the ANSWER. finishManualSignOut resets manualSignOutPending the instant the
// logout answer arrives, so a LATER 1008 close or a late 401 (the
// post-sign-out refetch storm — observed end to end, where A's
// own voluntary Sign out painted the FORCED notice) reaches forceLogout
// unguarded. The fix shape: manual stays manual until
// page reload or the person gets back into the app; no timer. These rows run
// RED on the unchanged product for 1-3; row 4 is the boundary control (it
// must keep passing — the protection must never suppress a REAL 1008 after
// re-entry). #1096 shapes the oracle where the sign-in screen is
// already up: the screen itself is the oracle (the one-shot
// consumeSignOutNotice was already called by the mounted login screen, so a
// second read is null BY DESIGN on a passing product); rows 1 and 3 end
// BEFORE any notice existed, so the one-shot reader plus the reason key are
// their oracles. The render-level asserts stay on the manual notices as in
// the describe above (a memory router does not follow forceLogout's hash
// change).
describe('after the manual answer, the manual result owns the notice until reload or re-entry', () => {
  it('1 — 204 then a later 1008: no notice', async () => {
    logoutReply = { status: 204 }
    await openSettingsAndSignOut()
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    // The 1008 close AFTER the answer arrived — what the chat/live-browser
    // socket client does when the ended sign-in's terminal request lands
    // late (or a reconnect refusal closes a stale socket):
    act(() => {
      forceLogout('elsewhere')
    })
    expect(window.sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
    expect(consumeSignOutNotice()).toBeNull()
  })

  it('2 — 500 then a later 1008: only the error notice', async () => {
    logoutReply = { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
    act(() => {
      forceLogout('elsewhere')
    })
    // #1096: the sign-in screen already painted AND CONSUMED the
    // manual notice, so the oracle is the SCREEN plus the keys. On the
    // FAULTY product the later 1008 reaches forceLogout (the protection was
    // dropped at the answer) and it writes the reason key + clears the
    // manual result — the empty key and the null one-shot read are exactly
    // what fails there, while the error notice itself stays on the screen.
    expect(screen.getByText(ERROR_NOTICE)).toBeInTheDocument()
    expect(screen.queryByText(FORCED_NOTICE_NO_UNSENT)).not.toBeInTheDocument()
    expect(window.sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
    expect(consumeSignOutNotice()).toBeNull()
  })

  it('3 — 204 then a late 401 via handleAuthError: no notice', async () => {
    logoutReply = { status: 204 }
    await openSettingsAndSignOut()
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    // The post-sign-out refetch storm: a query answers
    // 401, the bounded recheck confirms unauthorized, handleAuthError runs
    // forceLogout (authRecheck.test.ts's invocation shape). ApiError and
    // handleAuthError come from the SAME fresh registry (#1096),
    // so handleAuthError's instanceof sees the thrown class.
    vi.mocked(validateToken).mockRejectedValueOnce(new ApiError(401, 'invalid session'))
    await act(async () => {
      await handleAuthError(new ApiError(401, 'session rejected'))
    })
    expect(window.sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
    expect(consumeSignOutNotice()).toBeNull()
  })

  it('4 — after a 500, back in the app, then a real 1008: the forced notice appears (boundary control)', async () => {
    logoutReply = { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
    // The person gets back into the app — a fresh signed-in shell renders:
    cleanup()
    await renderShellAt()
    await screen.findByTestId('sidebar-profile-trigger', {}, { timeout: 8000 })
    // A REAL 1008 now (their sign-in actually ended elsewhere): the manual
    // protection must be gone after re-entry — the forced notice is what the
    // sign-in screen shows:
    act(() => {
      forceLogout('elsewhere')
    })
    expect(consumeSignOutNotice()).toBe(FORCED_NOTICE_NO_UNSENT)
  })
})

// ── The spec's six orderings (signed-in-browsers-spec.md, Scenario Outline
// "Manual Sign out tells the person what happened") vs what this file
// covered before the ordering work: ordering 1 = the 204 row above; 3 (500 then
// 1008) = the '500 then a later 1008' row above; 4 (1008 first, then 500) = the 1008-while-waiting row
// above; 5 (no answer in 15 s) = the FR-106 row above. Missing were
// ordering 2 (1008 first, then 204) and ordering 6 (500 with storage
// unavailable). Both added here as pins.
describe('the spec ordering table — the two rows the file did not cover', () => {
  it('ordering 2 — 1008 first, then 204: no notice (pin)', async () => {
    logoutReply = { hang: true }
    await openSettingsAndSignOut()
    // The 1008 arrives while the manual sign-out still waits:
    act(() => {
      forceLogout('elsewhere')
    })
    // Then the logout answers 204:
    releaseLogout?.({ status: 204 })
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    expect(window.sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
    expect(consumeSignOutNotice()).toBeNull()
  })

  it('ordering 6 — 500 with browser storage unavailable: the error notice kept in memory (pin)', async () => {
    // Setup: an instance spy on window.sessionStorage misses a direct
    // sessionStorage.setItem (a full-file run hit "expected [Function] to
    // throw an error" at the proof), so spy on Storage.prototype.setItem,
    // throw only when the receiver
    // IS the sessionStorage object (the notice's home — authLogout.ts
    // storeItem), and hand every other receiver to the original so
    // localStorage stays live (blocking ALL storage makes setUsername at
    // src/store/auth.ts:58, called from signIn.ts, throw an UNHANDLED
    // SecurityError that ends vitest red even after the fix). The proof is
    // doubled: a sessionStorage write must throw AND a
    // localStorage write must still land. No global ignoring of errors.
    // authLogout.ts storeItem catches; the module slot carries the result
    // (FR-104).
    const originalSetItem = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key: string, value: string) {
      if (this === window.sessionStorage) {
        throw new DOMException('denied', 'SecurityError')
      }
      return originalSetItem.call(this, key, value)
    })
    expect(() => window.sessionStorage.setItem('ordering-6-proof', 'v')).toThrow('denied')
    window.localStorage.setItem('ordering-6-proof', 'kept')
    expect(window.localStorage.getItem('ordering-6-proof')).toBe('kept')
    logoutReply = { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
    await openSettingsAndSignOut()
    // #1096: the sign-in screen painted and consumed the notice
    // once — the notice ON THE SCREEN is the oracle here (the memory-only
    // manual result reached it through the slot).
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })
})

// ── The held-answer orderings ────────────────────────────────────────────────
//
// Spec-ordering rows, NOT from the code: the manual
// Sign out's answer is HELD, the person moves (the app routes' sign-in gate
// runs and the server still says signed in), the 204 lands, and only then a
// 1008 arrives. The manual state stays in charge through all of it — the
// sign-in screen shows NO notice: no manual-result notice, and the late
// 1008 is absorbed by the still-open manual sign-out, so no forced notice
// either (the same oracle shape ordering 2 pins). The gate's counter rule is
// what keeps the state through a check that started before the answer
// (authLogout.ts endManualSignOut refuses a moved count; the gate takes its
// ticket before the check starts).
//
// RED on the first fix version (the protection there does not survive the
// gate's page change — the red proof for the counter design); green on it. Row 4
// above stays the boundary control: when the person is REALLY back (a gate
// check that starts and finishes with no answer outstanding), the manual
// state does end and a real 1008 shows the forced notice.

function expectNoNoticeOnSignIn(): void {
  expect(window.sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
  expect(consumeSignOutNotice()).toBeNull()
  expect(screen.queryByText(ERROR_NOTICE)).not.toBeInTheDocument()
  expect(screen.queryByText(NO_ANSWER_NOTICE)).not.toBeInTheDocument()
  expect(screen.queryByText(FORCED_NOTICE_NO_UNSENT)).not.toBeInTheDocument()
}

describe('the held-answer orderings (the gate and the manual state)', () => {
  it('held answer 1 — page change through the gate, then the 204, then a 1008: no notice', async () => {
    logoutReply = { hang: true }
    const router = await openSettingsAndSignOut()
    // The page change: the gate runs and the server still says signed in —
    // the person moves to the app's home while the logout answer is pending.
    passGateOnce()
    await act(async () => {
      await router.navigate({ to: '/' })
    })
    expectGateRan()
    // Then the held logout answers 204 — armed LOUDLY (no silent ?.),
    // released and processed inside act (the act drains the
    // pure-microtask chain through finishManualSignOut), with the stub's
    // settled flag as the proof the answer really went through:
    await waitFor(() => expect(releaseLogout).not.toBeNull(), { timeout: 8000 })
    await act(async () => {
      releaseLogout!({ status: 204 })
      expect(logoutFetchSettled, 'the hanging logout fetch went through the stub').toBe(true)
    })
    // The manual flow's own redirect to the sign-in screen is the on-screen
    // sign that the 204 is processed — and only then a 1008 arrives:
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    act(() => {
      forceLogout('elsewhere')
    })
    expectNoNoticeOnSignIn()
  })

  it('held answer 2 — the gate check starts before the answer and finishes after it: no notice', async () => {
    logoutReply = { hang: true }
    const router = await openSettingsAndSignOut()
    // The gate check starts (held) BEFORE the answer:
    holdNextGateCheck()
    // The gate's completion guard: a call-through spy on the gate's LAST
    // statement (endManualSignOut, src/routes/-authenticatedBeforeLoad.ts) —
    // it fires only when the held gate reached its end after the check
    // resolved. It only observes; the row's last check stays the no-notice
    // oracle below.
    const gateEndSpy = vi.spyOn(authLogoutModule, 'endManualSignOut')
    // The page change is started and its promise is KEPT — no .catch: the
    // row awaits it plainly at the end and accepts NO rejection; any
    // rejection surfaces there and fails the row.
    let navPromise: Promise<unknown> | null = null
    await act(async () => {
      navPromise = router.navigate({ to: '/' })
    })
    await waitFor(() => expect(gateRuns).toBe(1), { timeout: 8000 })
    // The answer arrives while the check still runs — armed LOUDLY (no
    // silent ?.) and PROCESSED before the gate is allowed to finish: release
    // inside act (the act drains the pure-microtask chain through
    // finishManualSignOut), the stub's settled flag proves the answer went
    // through, and the manual flow's own redirect to the sign-in screen is
    // the on-screen sign it was processed:
    await waitFor(() => expect(releaseLogout).not.toBeNull(), { timeout: 8000 })
    await act(async () => {
      releaseLogout!({ status: 204 })
      expect(logoutFetchSettled, 'the hanging logout fetch went through the stub').toBe(true)
    })
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    // The gate is then allowed to finish — armed LOUDLY like the logout
    // answer (no silent ?.), with the held stub's settled flag as the proof:
    await waitFor(() => expect(releaseGate).not.toBeNull(), { timeout: 8000 })
    await act(async () => {
      releaseGate!()
      expect(gateSettled, 'the held gate check went through the stub').toBe(true)
    })
    expectGateRan()
    // The held gate must actually COMPLETE (reach its end — its last
    // statement, endManualSignOut) before the late 1008 is injected;
    // expectGateRan proves entry into the mocked fetch, not the gate's end:
    await waitFor(
      () =>
        expect(
          gateEndSpy,
          'the held gate must reach its end (endManualSignOut) before the late 1008 is injected',
        ).toHaveBeenCalled(),
      { timeout: 8000 },
    )
    // Later a 1008 arrives:
    act(() => {
      forceLogout('elsewhere')
    })
    expectNoNoticeOnSignIn()
    // The held navigation's outcome, accounted for at the end (no .catch at
    // the start): the promise RESOLVES on the green side (observed — the
    // 204's own redirect to /login supersedes it without a rejection), so a
    // plain await is the honest accounting. If it ever rejects instead, the
    // rejection surfaces here and fails the row — nothing is swallowed.
    expect(navPromise, 'the held navigation must have started').not.toBeNull()
    await navPromise
  })

  it('held answer 3 — the gate check starts before the Sign out click and the 204 lands while it runs: no notice', async () => {
    logoutReply = { hang: true }
    const router = await renderShellAt()
    const signOutItem = await openAccountMenu()
    // The gate check starts BEFORE the Sign out click (held):
    holdNextGateCheck()
    // The gate's completion guard (same as held answer 2): a call-through
    // spy on the gate's LAST statement (endManualSignOut) — it only
    // observes; the row's last check stays the no-notice oracle below.
    const gateEndSpy = vi.spyOn(authLogoutModule, 'endManualSignOut')
    // The page change is started and its promise is KEPT — no .catch: the
    // row awaits it plainly at the end and accepts NO rejection; any
    // rejection surfaces there and fails the row.
    let navPromise: Promise<unknown> | null = null
    await act(async () => {
      navPromise = router.navigate({ to: '/' })
    })
    await waitFor(() => expect(gateRuns).toBe(1), { timeout: 8000 })
    // The Sign out happens while the check still runs (the Sidebar lives in
    // the layout chrome, so the open menu survives the pending navigation):
    fireEvent.click(signOutItem)
    // Its 204 arrives while the check is still running — armed LOUDLY (the
    // click must have reached the real fetch stub; no silent ?.), released
    // and PROCESSED inside act BEFORE the gate is allowed to finish (the
    // act drains the pure-microtask chain through finishManualSignOut; the
    // stub's settled flag proves the answer went through; the manual flow's
    // own redirect to the sign-in screen is the on-screen sign). This
    // sequencing is what makes the row drive its case: a broken
    // endManualSignOut (the counter comparison removed) ends the state here
    // and the late 1008 writes the forced state — the row goes red. On the
    // real product the moved count keeps the state.
    await waitFor(() => expect(releaseLogout).not.toBeNull(), { timeout: 8000 })
    await act(async () => {
      releaseLogout!({ status: 204 })
      expect(logoutFetchSettled, 'the hanging logout fetch went through the stub').toBe(true)
    })
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    // The gate is then allowed to finish — armed LOUDLY like the logout
    // answer (no silent ?.), with the held stub's settled flag as the proof:
    await waitFor(() => expect(releaseGate).not.toBeNull(), { timeout: 8000 })
    await act(async () => {
      releaseGate!()
      expect(gateSettled, 'the held gate check went through the stub').toBe(true)
    })
    expectGateRan()
    // The held gate must actually COMPLETE (reach its end — its last
    // statement, endManualSignOut) before the late 1008 is injected;
    // expectGateRan proves entry into the mocked fetch, not the gate's end:
    await waitFor(
      () =>
        expect(
          gateEndSpy,
          'the held gate must reach its end (endManualSignOut) before the late 1008 is injected',
        ).toHaveBeenCalled(),
      { timeout: 8000 },
    )
    // Later a 1008 arrives:
    act(() => {
      forceLogout('elsewhere')
    })
    expectNoNoticeOnSignIn()
    // The held navigation's outcome, accounted for at the end (no .catch at
    // the start): the promise RESOLVES on the green side (observed — the
    // 204's own redirect to /login supersedes it without a rejection), so a
    // plain await is the honest accounting. If it ever rejects instead, the
    // rejection surfaces here and fails the row — nothing is swallowed.
    expect(navPromise, 'the held navigation must have started').not.toBeNull()
    await navPromise
  })
})

// The gate reuses a "signed in" answer for up to 30 seconds, without asking.
// No answer is removed by hand here: the sign-out itself has to end the reuse.
// As in the running app, the shell uses the app's one query cache.
describe('a sign-out ends the reuse of a recent "signed in" answer', () => {
  const storedAnswer = () => queryClient.getQueryData<{ identity: { signed_in: boolean } }>(['app-state'])

  it.each<[string, () => Promise<void>]>([
    ['Sign out in the account menu', async () => {
      await openAccountMenuAndClickSignOut()
      await screen.findByRole('heading', { name: /sign in/i }, { timeout: 8000 })
    }],
    ['a sign-in the server ended', async () => {
      act(() => { forceLogout('elsewhere') })
      await waitFor(() => expect(storedAnswer()?.identity.signed_in).not.toBe(true))
    }],
  ])('%s: a page opened seconds later is the sign-in screen, not the app', async (_name, signOut) => {
    const serverSaysSignedIn = vi.mocked(fetchAppState).getMockImplementation()!
    queryClient.clear()
    try {
      const router = await renderShellAt('/settings', queryClient)
      await screen.findByTestId('sidebar-profile-trigger', {}, { timeout: 8000 })
      expect(storedAnswer()?.identity.signed_in, 'an answer is there to be reused').toBe(true)
      expect(Date.now() - queryClient.getQueryState(['app-state'])!.dataUpdatedAt).toBeLessThan(30_000)

      vi.mocked(fetchAppState).mockImplementation(async () => ({
        onboarding_complete: true,
        identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' },
      }))
      await signOut()
      await act(async () => { await router.navigate({ to: '/usage' }) })

      expect(await screen.findByRole('heading', { name: /sign in/i }, { timeout: 8000 })).toBeInTheDocument()
      expect(router.state.location.pathname).toBe('/login')
      expect(screen.queryByTestId('sidebar-profile-trigger')).toBeNull()
    } finally {
      vi.mocked(fetchAppState).mockImplementation(serverSaysSignedIn)
      cleanup()
      queryClient.clear()
    }
  }, 30_000)
})
