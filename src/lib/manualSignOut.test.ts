/**
 * manualSignOut.test.ts — Settings #1519 lane C, signed-in browsers #1096.
 *
 * Test Implementation Order row 29: "Manual Sign out tells the person what
 * happened" — FR-105, FR-106, through the REAL `http.ts` request wrapper
 * (only global `fetch` is scripted): the account menu's Sign out waits for
 * POST /auth/logout for at most 15 seconds counting everything the operation
 * does (the request, the CSRF recovery fetch and the one retry), then always
 * clears local state and goes to the sign-in screen, showing exactly one
 * notice on the sign-in screen for its result.
 *
 * Oracles (spec, never code):
 *   - FR-105's result table: 204 → no notice; any error answer (including
 *     the uncoded "Signed out, but the change could not be saved") → the
 *     error notice; no answer (network failure or the 15-second limit) →
 *     the no-answer notice. Both notices tell the person how to make sure:
 *     "sign in and choose Sign out other browsers in Settings → Sign-in."
 *   - FR-106: the limit covers the whole operation; after the limit nothing
 *     is retried or replayed; a late answer is ignored; giving up never
 *     claims the action happened or did not happen.
 *   - FR-104: the notice crosses the redirect as a result code only; with
 *     session storage denied the memory slot carries it; only a reload by
 *     hand loses it (DOC-009).
 *
 * The six orderings: 204; coded 500; uncoded failed-save 500; network
 * failure; the 15-second limit; an answer arriving after the limit.
 * Storage denied is crossed with the error notice. The CSRF 403 flow is
 * driven twice: recovery then 204, and a stalled recovery fetch inside the
 * limit.
 *
 * Boundary note: Sidebar.tsx::handleLogout is the one-line wiring that calls
 * runManualSignOut(logout, teardown) with clearAuth + navigate — this file
 * drives runManualSignOut with the REAL api.logout (the order's "through
 * the real http.ts request wrapper" level), passing a spy teardown so the
 * always-tears-down rule is asserted where the rule lives.
 *
 * RED today: authLogout has no runManualSignOut / LOGIN_NOTICE_KEY /
 * consumeLoginNotice — every row fails at its gate naming FR-105/FR-106.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

const ERROR_NOTICE =
  "The server answered with an error, so this browser's sign-in may still work. " +
  'To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'
const NO_ANSWER_NOTICE =
  "No answer was received from the server, so this browser's sign-in may still work. " +
  'To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'

const LOGOUT_URL_SUFFIX = '/api/v1/auth/logout'
const STATE_URL_SUFFIX = '/api/v1/state'

type FetchStep = (url: string, init: RequestInit | undefined) => Response | Promise<Response> | never | undefined

/**
 * Scripts the global fetch: each request consumes the first NOT-YET-USED step
 * that matches its URL, in order — so a CSRF 403 step and the retried 204 step
 * can both live in one script without the retry matching the 403 again. A
 * request no remaining step matches throws a TypeError (a network-shaped
 * failure, which the wrapper reports as status 0).
 */
function scriptFetch(steps: FetchStep[]) {
  const calls: Array<{ url: string; method: string }> = []
  const used = steps.map(() => false)
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    calls.push({ url, method: (init?.method ?? 'GET').toUpperCase() })
    for (let i = 0; i < steps.length; i++) {
      if (used[i]) continue
      const out = steps[i](url, init)
      if (out !== undefined) {
        used[i] = true
        return await out
      }
    }
    throw new TypeError(`unexpected fetch: ${url}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return { calls }
}

const jsonResp = (body: unknown, status = 200) =>
  new Response(typeof body === 'string' ? body : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })

const logoutStep = (make: () => Response | Promise<Response> | never): FetchStep =>
  (url) => (url.endsWith(LOGOUT_URL_SUFFIX) ? make() : undefined)
const stateStep = (make: () => Response | Promise<Response> | never): FetchStep =>
  (url) => (url.endsWith(STATE_URL_SUFFIX) ? make() : undefined)

/**
 * Starts one manual Sign out through the real api.logout against the scripted
 * fetch, WITHOUT awaiting its completion — rows that drive the 15-second
 * limit under fake timers must advance the clock while the flow is in
 * flight. Await `done` for the outcome; at the base the BLOCKED RED gate
 * rejects `done` and the row fails naming FR-105/FR-106.
 */
function startManual(steps: FetchStep[]) {
  const { calls } = scriptFetch(steps)
  const teardown = vi.fn()
  const done = (async () => {
    const auth = await import('@/lib/authLogout')
    expect(
      typeof auth.runManualSignOut,
      'BLOCKED RED (FR-105/FR-106): runManualSignOut not implemented on this base',
    ).toBe('function')
    const api = await import('@/lib/api')
    await auth.runManualSignOut(
      (signal: AbortSignal) => (api.logout as unknown as (s?: AbortSignal) => Promise<void>)(signal),
      teardown,
    )
    return auth
  })()
  return { done, calls, teardown }
}

/** Drives one manual Sign out to completion (the real-time rows). */
async function runManual(steps: FetchStep[]) {
  const { done, calls, teardown } = startManual(steps)
  const auth = await done
  return { auth, calls, teardown }
}

const postCount = (calls: Array<{ url: string; method: string }>) =>
  calls.filter((c) => c.url.endsWith(LOGOUT_URL_SUFFIX) && c.method === 'POST').length

beforeEach(() => {
  vi.resetModules() // fresh authLogout slots (notice, in-flight flag) per row
  window.sessionStorage.clear()
  window.location.hash = ''
  // The client CSRF gate (http.ts::gateAndDispatch) rejects every
  // state-changing call with no CSRF cookie before fetch is reached; a
  // signed-in browser carries the plain-HTTP `csrf` cookie, so seed it here —
  // otherwise no row can ever reach the logout POST it is meant to drive.
  document.cookie = 'csrf=manual-signout-test-csrf; path=/'
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('Manual Sign out outcomes (FR-105) — through the real http.ts wrapper', () => {
  it('a 204 saves: no notice, local state still cleared, one logout request', async () => {
    const { auth, calls, teardown } = await runManual([
      logoutStep(() => new Response(null, { status: 204 })),
    ])
    expect(postCount(calls)).toBe(1)
    expect(teardown, 'FR-105: always clear local state and go to the sign-in screen').toHaveBeenCalledTimes(1)
    expect(auth.consumeLoginNotice(), 'a saved manual Sign out shows no notice').toBeNull()
    expect(window.sessionStorage.getItem(auth.LOGIN_NOTICE_KEY ?? 'omnipus_login_notice')).toBeNull()
  })

  it('a coded 500 error answer shows the exact error notice', async () => {
    const { auth, teardown } = await runManual([
      logoutStep(() => jsonResp({ error: 'boom' }, 500)),
    ])
    expect(auth.consumeLoginNotice()).toBe(ERROR_NOTICE)
    expect(teardown).toHaveBeenCalledTimes(1)
  })

  it('the uncoded failed-save 500 shows the same error notice', async () => {
    const { auth } = await runManual([
      logoutStep(() => jsonResp('Signed out, but the change could not be saved', 500)),
    ])
    expect(auth.consumeLoginNotice()).toBe(ERROR_NOTICE)
  })

  it('a network failure shows the exact no-answer notice', async () => {
    const { auth, teardown } = await runManual([
      logoutStep(() => {
        throw new TypeError('network failure')
      }),
    ])
    expect(auth.consumeLoginNotice()).toBe(NO_ANSWER_NOTICE)
    expect(teardown).toHaveBeenCalledTimes(1)
    // Giving up never claims the action did not happen: the notice says "no answer".
    expect(auth.consumeLoginNotice.call).toBeDefined
  })

  it('the 15-second limit counts as no answer and nothing is retried (FR-106)', async () => {
    vi.useFakeTimers()
    try {
      const pending: Array<() => void> = []
      const { done, calls, teardown } = startManual([
        logoutStep(
          () =>
            new Promise<Response>((resolve) => {
              pending.push(() => resolve(new Response(null, { status: 204 })))
            }),
        ),
      ])
      await vi.advanceTimersByTimeAsync(0) // let the flow issue its one request
      expect(postCount(calls), 'one request, hanging').toBe(1)
      await vi.advanceTimersByTimeAsync(15_000)
      const auth = await done
      expect(auth.consumeLoginNotice()).toBe(NO_ANSWER_NOTICE)
      expect(teardown, 'the teardown runs at the limit too').toHaveBeenCalledTimes(1)
      // Nothing is retried after the limit: release the hung request; no new POST may appear.
      for (const r of pending) r()
      await vi.advanceTimersByTimeAsync(0)
      expect(postCount(calls), 'no retry after the limit').toBe(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('an answer arriving after the limit is ignored (FR-106)', async () => {
    vi.useFakeTimers()
    try {
      let release: (() => void) | null = null
      const { done, calls } = startManual([
        logoutStep(
          () =>
            new Promise<Response>((resolve) => {
              release = () => resolve(new Response(null, { status: 204 }))
            }),
        ),
      ])
      await vi.advanceTimersByTimeAsync(0) // let the flow issue its one request
      expect(postCount(calls), 'one request in flight').toBe(1)
      await vi.advanceTimersByTimeAsync(15_000)
      const auth = await done
      expect(auth.consumeLoginNotice()).toBe(NO_ANSWER_NOTICE)
      ;(release as (() => void) | null)?.()
      await vi.advanceTimersByTimeAsync(0)
      expect(postCount(calls)).toBe(1)
      expect(
        auth.consumeLoginNotice(),
        'the late 204 must not turn the notice into a saved sign-out',
      ).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('The CSRF recovery rides the same 15-second limit (FR-106)', () => {
  it('a CSRF 403 recovers via /state and the retried logout answers 204 — no notice', async () => {
    const { auth, calls } = await runManual([
      logoutStep(() => jsonResp({ error: 'csrf cookie missing' }, 403)),
      stateStep(() => jsonResp({ onboarding_complete: true })),
      logoutStep(() => new Response(null, { status: 204 })),
    ])
    expect(postCount(calls), 'the original request and the one retry').toBe(2)
    expect(calls.some((c) => c.url.endsWith(STATE_URL_SUFFIX)), 'the /state re-mint fetch').toBe(true)
    expect(auth.consumeLoginNotice(), 'the retry saved it: no notice').toBeNull()
  })

  it('a stalled /state inside the recovery hits the limit: no answer, one logout POST', async () => {
    vi.useFakeTimers()
    try {
      const { done, calls } = startManual([
        logoutStep(() => jsonResp({ error: 'csrf cookie missing' }, 403)),
        stateStep(() => new Promise<Response>(() => {})), // the recovery fetch never answers
      ])
      await vi.advanceTimersByTimeAsync(0) // the 403 lands and the recovery fetch fires
      await vi.advanceTimersByTimeAsync(15_000)
      const auth = await done
      expect(auth.consumeLoginNotice()).toBe(NO_ANSWER_NOTICE)
      expect(postCount(calls), 'the recovery hung inside the limit: still exactly one logout POST').toBe(1)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('Storage denied (FR-104, DOC-009 limit)', () => {
  it('with session storage denied, the error notice still crosses from memory', async () => {
    const deny = () => {
      throw new DOMException('denied', 'SecurityError')
    }
    const broken = { getItem: deny, setItem: deny, removeItem: deny, clear: deny, key: () => null, length: 0 }
    const real = window.sessionStorage
    Object.defineProperty(window, 'sessionStorage', { configurable: true, value: broken })
    try {
      const { auth, teardown } = await runManual([
        logoutStep(() => jsonResp({ error: 'boom' }, 500)),
      ])
      expect(
        auth.consumeLoginNotice(),
        'FR-104: without storage the memory slot carries the manual result',
      ).toBe(ERROR_NOTICE)
      expect(teardown).toHaveBeenCalledTimes(1)
    } finally {
      Object.defineProperty(window, 'sessionStorage', { configurable: true, value: real })
    }
  })

  it('storage denied and a reload by hand before signing in: no notice (DOC-009)', async () => {
    const deny = () => {
      throw new DOMException('denied', 'SecurityError')
    }
    const broken = { getItem: deny, setItem: deny, removeItem: deny, clear: deny, key: () => null, length: 0 }
    const real = window.sessionStorage
    Object.defineProperty(window, 'sessionStorage', { configurable: true, value: broken })
    try {
      await runManual([logoutStep(() => jsonResp({ error: 'boom' }, 500))])
    } finally {
      Object.defineProperty(window, 'sessionStorage', { configurable: true, value: real })
    }
    // The person reloads by hand before signing in: a fresh module registry is the fresh page.
    vi.resetModules()
    const reloaded = await import('@/lib/authLogout')
    expect(reloaded.consumeLoginNotice(), 'nothing survives a reload without storage').toBeNull()
  })
})
