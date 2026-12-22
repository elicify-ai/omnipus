// signIn.test.tsx — #1604 S1-R7-2, the SIMPLER sign-in design (founder
// decision 2026-12-03 ~14:40Z, "Simpler design now"; CA confirmed 14:51Z;
// coordination decisions/2026-12-03-founder-1604-S1-R7-2-simpler-signin-design.md).
//
// ORACLE (that record, points 1–3, and the verify-3 report
// reviews-1604/landing1-sec-S1-R7-2-verify3-37962f9ee.md):
//   1. Signing in on a tab where someone is already signed in first signs out
//      fully, through the existing sign-out path: server logout, local state
//      cleared, the account fence moved — before the login request is sent.
//   2. Only one sign-in at a time per tab; a second attempt is refused
//      visibly (module-level guard, so a remounted screen sees it too).
//   3. After a sign-in ends (any outcome) the page reloads; the refusal vs
//      failure reasons are kept for the reloaded login screen.
// Accepted side effect (founder): the previous person's unsent drafts in the
// tab are discarded — the cache clear below is that, pinned as the sign-out
// path's own behaviour, never as a licence to skip the server logout.
//
// Cases covered here (verify-3 §"Requested cases", re-stated on the simpler
// design): c (the fence is already moved when the login request is sent),
// d's one-at-a-time half, e's sign-out-first half, f's refusal/failure
// reasons, g's "cancelled old work never reports success" (the busy refusal),
// V3-1's "the original login response decides nothing" (outcome → reload, at
// screen level in -login.test.tsx), V3-3's transition shortness (a pending
// sign-in cannot be nested; it always ends in the reload).
//
// SEAM: the real auth store, the real query client and the real account
// fence; only the network boundary (@/lib/api login/logout/validateToken)
// and window.location (reload/replaceState) are doubled.
//
// RED: on 72f46fd5b there is no src/lib/signIn.ts — the whole file fails to
// resolve its import (the design is not implemented); recorded in the red12b
// report.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

type ApiErrorCtor = typeof import('@/lib/api-error')['ApiError']

const mocks = vi.hoisted(() => ({
  login: vi.fn(),
  logout: vi.fn(),
  validateToken: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    login: (...args: unknown[]) => mocks.login(...args),
    logout: (...args: unknown[]) => mocks.logout(...args),
    validateToken: (...args: unknown[]) => mocks.validateToken(...args),
  }
})

const reload = vi.fn()
const replaceState = vi.fn()

function stubLocation(): void {
  Object.defineProperty(window, 'location', {
    value: {
      href: 'http://localhost/#/login',
      origin: 'http://localhost',
      reload,
      replaceState,
    },
    writable: true,
  })
  vi.spyOn(window.history, 'replaceState').mockImplementation(replaceState)
}

/** Deferred promise helper: the login/logout answers stay pending until released. */
function deferred<T>(): { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void } {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

async function loadModule() {
  vi.resetModules()
  const signInMod = await import('./signIn')
  const { useAuthStore } = await import('@/store/auth')
  const { queryClient } = await import('@/lib/queryClient')
  const { getAccountEpoch } = await import('@/lib/accountEpoch')
  // The error fixtures MUST be built from the SAME module registry as the
  // signIn under test: isApiError is instanceof-based, and after
  // vi.resetModules() a statically imported ApiError is a DIFFERENT class —
  // production would classify every fixture as "not an ApiError" and the
  // boundaries (plain vs planted 401, network, 429) would not discriminate.
  const { ApiError } = await import('@/lib/api-error')
  return { ...signInMod, useAuthStore, queryClient, getAccountEpoch, ApiError }
}

function plain401(ApiError: ApiErrorCtor): InstanceType<ApiErrorCtor> {
  return new ApiError(401)
}

function planted401(ApiError: ApiErrorCtor): InstanceType<ApiErrorCtor> {
  return new ApiError(401, 'planted', { code: 'planted_cookie_cleared' })
}

beforeEach(() => {
  mocks.login.mockReset()
  mocks.logout.mockReset()
  mocks.validateToken.mockReset()
  localStorage.clear()
  sessionStorage.clear()
  reload.mockReset()
  replaceState.mockReset()
  stubLocation()
})

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

describe('simpler sign-in design — point 1: a sign-in signs out fully first', () => {
  it('sign-out (server logout, local state, cache, fence) completes before the login request is sent', async () => {
    const { signIn, useAuthStore, queryClient, getAccountEpoch } = await loadModule()
    // Someone is signed in on this tab.
    useAuthStore.getState().setUsername('alice')
    const epochBefore = getAccountEpoch()
    const clearSpy = vi.spyOn(queryClient, 'clear')

    const logoutGate = deferred<void>()
    const loginGate = deferred<{ username: string }>()
    const seen: string[] = []
    const epochAtLogin: number[] = []
    const usernameAtLogin: (string | null)[] = []
    mocks.logout.mockImplementation(() => {
      seen.push('logout')
      return logoutGate.promise
    })
    mocks.login.mockImplementation(() => {
      seen.push('login')
      epochAtLogin.push(getAccountEpoch())
      // Captured INSIDE the login request: by the time signIn resolves, the
      // login response has already re-recorded the username, so only this
      // capture can prove the store was cleared BEFORE the request went out.
      usernameAtLogin.push(useAuthStore.getState().username)
      return loginGate.promise
    })

    const pending = signIn('bob', 'pw', () => '/')
    // The logout goes out first and alone: no login request while the
    // server sign-out is still in flight.
    await vi.waitFor(() => expect(seen).toEqual(['logout']))
    logoutGate.resolve()
    await vi.waitFor(() => expect(seen).toContain('login'))
    loginGate.resolve({ username: 'bob' })
    await pending

    // Order and completeness of the sign-out (oracle point 1).
    expect(seen[0], 'the server logout goes out before anything else').toBe('logout')
    expect(usernameAtLogin[0], 'local state cleared before the login request').toBeNull()
    expect(clearSpy, 'the query cache (the previous person’s data) is cleared').toHaveBeenCalled()
    expect(
      epochAtLogin[0],
      'BLOCKED: the simpler design not implemented — the account fence must already have moved when the login request is sent (case c)',
    ).toBeGreaterThan(epochBefore)
    // The sign-in then reloads (oracle point 3); the login response decides
    // nothing else (V3-1) — no navigation, no activity in this page.
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('V4-3: a server logout that fails (500) stops the sign-in — no login request, nothing cleared', async () => {
    const { signIn, SignOutFailedError, useAuthStore, queryClient, ApiError } = await loadModule()
    useAuthStore.getState().setUsername('alice')
    const clearSpy = vi.spyOn(queryClient, 'clear')
    mocks.logout.mockRejectedValue(new ApiError(500))

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(mocks.login, 'BLOCKED: V4-3 not implemented — the sign-in was sent although the sign-out failed').not.toHaveBeenCalled()
    expect(useAuthStore.getState().username, 'nothing was cleared').toBe('alice')
    expect(clearSpy, 'nothing was cleared').not.toHaveBeenCalled()
  })

  it('V4-3 boundary: a plain 401 from logout proves nobody is signed in — the sign-in proceeds', async () => {
    const { signIn, useAuthStore, ApiError } = await loadModule()
    mocks.logout.mockRejectedValue(plain401(ApiError))
    mocks.login.mockResolvedValue({ username: 'bob' })

    await signIn('bob', 'pw', () => '/')
    expect(mocks.login).toHaveBeenCalledTimes(1)
    expect(useAuthStore.getState().username).toBe('bob')
  })

  it('V4-3 boundary: a planted-cookie 401 proves nothing — the sign-in stops like any other failure', async () => {
    const { signIn, SignOutFailedError, ApiError } = await loadModule()
    mocks.logout.mockRejectedValue(planted401(ApiError))

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(mocks.login, 'a planted-cookie 401 counts as failure (founder 2026-12-04)').not.toHaveBeenCalled()
  })
})

describe('simpler sign-in design — point 2: one sign-in at a time per tab', () => {
  it('a second sign-in while one is still running is refused (SignInBusyError); no second logout or login goes out', async () => {
    const { signIn, SignInBusyError } = await loadModule()
    const logoutGate = deferred<void>()
    const loginGate = deferred<{ username: string }>()
    mocks.logout.mockImplementation(() => logoutGate.promise)
    mocks.login.mockImplementation(() => loginGate.promise)

    const first = signIn('bob', 'pw', () => '/')
    // The sign-in starts with the sign-out: while the logout is still in
    // flight (gated below), the login request must NOT have gone out — that
    // ordering IS design point 1, so the wait here is on the logout.
    await vi.waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(1))

    await expect(signIn('carol', 'pw', () => '/'), 'BLOCKED: one-sign-in-per-tab not implemented — the second attempt was not refused').rejects.toBeInstanceOf(
      SignInBusyError,
    )
    expect(mocks.logout).toHaveBeenCalledTimes(1)
    expect(mocks.login, 'no login request while the first sign-out is still in flight').not.toHaveBeenCalled()

    logoutGate.resolve()
    await vi.waitFor(() => expect(mocks.login).toHaveBeenCalledTimes(1))
    loginGate.resolve({ username: 'bob' })
    await first
    expect(reload).toHaveBeenCalledTimes(1)
  })
})

describe('simpler sign-in design — point 3: every outcome ends in the reload, with the reason kept', () => {
  it('a refusal (401) reloads onto the login screen and keeps its reason there', async () => {
    const { signIn, consumeSignInOutcome, ApiError } = await loadModule()
    mocks.logout.mockResolvedValue(undefined)
    mocks.login.mockRejectedValue(plain401(ApiError))

    await signIn('bob', 'wrong', () => '/')
    expect(reload, 'BLOCKED: reload-after-any-outcome not implemented').toHaveBeenCalledTimes(1)
    // The state argument production passes is window.history.state — null on
    // a fresh page — so the target is asserted from the captured call.
    const lastReplace = replaceState.mock.calls[replaceState.mock.calls.length - 1]
    expect(lastReplace?.[2], 'a refusal lands back on the login screen').toBe('#/login')
    expect(consumeSignInOutcome()).toBe('Incorrect username or password.')
    expect(consumeSignInOutcome(), 'the reason is consumed once').toBeNull()
  })

  it('a failure (network down) keeps ITS reason, distinct from a refusal', async () => {
    const { signIn, consumeSignInOutcome, ApiError } = await loadModule()
    mocks.logout.mockResolvedValue(undefined)
    mocks.login.mockRejectedValue(new ApiError(0, 'Could not reach the server.'))

    await signIn('bob', 'pw', () => '/')
    expect(reload).toHaveBeenCalledTimes(1)
    expect(consumeSignInOutcome()).toBe('Could not reach the server. Check your connection.')
  })

  it('a 429 keeps its own reason too', async () => {
    const { signIn, consumeSignInOutcome, ApiError } = await loadModule()
    mocks.logout.mockResolvedValue(undefined)
    mocks.login.mockRejectedValue(new ApiError(429))

    await signIn('bob', 'pw', () => '/')
    expect(consumeSignInOutcome()).toBe('Too many attempts. Please wait a moment and try again.')
  })
})
