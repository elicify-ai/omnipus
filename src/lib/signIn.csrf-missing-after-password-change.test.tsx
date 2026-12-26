// signIn.csrf-missing-after-password-change.test.tsx — #1096.
//
// Required behaviour: after a password change has ended the sign-ins and
// cleared the auth cookies, a sign-in started afterwards must still be able
// to go through. The password change clears the CSRF cookie, so the sign-in's
// pre-sign-in logout is refused locally before any request: the CSRF gate
// (http.ts gateAndDispatch) returns a local ApiError with code `csrf_missing`
// and nothing is sent. That refusal proves nothing about who is signed in,
// so sign-in must ask the server once (validateToken) and act on that answer
// (the ORACLE below); the missing cookie itself must never be treated as
// "nobody is signed in", and the person must never be left on a screen only
// a reload can escape.
//
// ORACLE (the behaviour required for #1096): when the pre-sign-in logout
// fails with code `csrf_missing`, ask the server once who is signed in
// (validateToken()):
//   1. validate answers 401 -> nobody is signed in -> the sign-in goes ahead
//      (the login request is sent).
//   2. validate answers 200 -> someone is signed in and the validate answer
//      carried a fresh CSRF cookie -> log out once more, then sign in.
//      (In this unit the cookie state lives in the http gate, which is
//      doubled here; a second logout that succeeds models the fresh cookie
//      letting the request through.)
//   3. validate answers anything else (network error, 500) -> the sign-out
//      failure stays, no sign-in request.
//   4. A validate answer of 200 must never count as "nobody is signed in":
//      without a successful second logout the sign-in must not start.
//
// The recovery asks the server ONCE and sends at most one further logout:
// there is no loop. A second logout refused with `csrf_missing` again keeps
// the sign-out failure — no third logout, no second validate (case 7 pins
// this; case 3 counts the logout calls).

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

async function loadModule() {
  vi.resetModules()
  const signInMod = await import('./signIn')
  const { useAuthStore } = await import('@/store/auth')
  const { queryClient } = await import('@/lib/queryClient')
  // The error fixtures MUST come from the same module registry as the signIn
  // under test: isApiError is instanceof-based, so after vi.resetModules() a
  // statically imported ApiError is a different class and the fixtures would
  // not classify.
  const { ApiError } = await import('@/lib/api-error')
  return { ...signInMod, useAuthStore, queryClient, ApiError }
}

/** The local CSRF-gate refusal: no request was sent, code csrf_missing. */
function csrfMissing(ApiError: ApiErrorCtor): InstanceType<ApiErrorCtor> {
  return new ApiError(
    403,
    'CSRF cookie missing — cannot POST /api/v1/auth/logout. ' +
      'Log in or complete onboarding first so the server can issue the CSRF cookie.',
    { code: 'csrf_missing' },
  )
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

describe('signIn — the pre-sign-in logout refused locally with csrf_missing (#1096)', () => {
  it('case 1: validate answers 401 (nobody signed in) — the sign-in goes ahead, login request sent', async () => {
    const { signIn, ApiError } = await loadModule()
    const seen: string[] = []
    mocks.logout.mockImplementation(() => {
      seen.push('logout')
      return Promise.reject(csrfMissing(ApiError))
    })
    mocks.validateToken.mockImplementation(() => {
      seen.push('validate')
      return Promise.reject(new ApiError(401))
    })
    mocks.login.mockImplementation(() => {
      seen.push('login')
      return Promise.resolve({ username: 'bob' })
    })

    await expect(
      signIn('bob', 'pw', () => '/'),
      'after the local logout refusal the server must be asked once who is signed in, and a 401 answer (nobody signed in) must let the sign-in go ahead (#1096)',
    ).resolves.toBeUndefined()

    expect(mocks.validateToken, 'the server is asked exactly once').toHaveBeenCalledTimes(1)
    expect(
      seen,
      'the sequence is logout, validate (401), then the login request',
    ).toEqual(['logout', 'validate', 'login'])
    expect(mocks.login).toHaveBeenCalledTimes(1)
    expect(reload, 'the sign-in ended in the reload').toHaveBeenCalledTimes(1)
  })

  it('case 2: validate answers 200 (someone signed in) — log out once more, then sign in', async () => {
    const { signIn, ApiError } = await loadModule()
    const seen: string[] = []
    mocks.logout.mockImplementation(() => {
      seen.push('logout')
      if (mocks.logout.mock.calls.length === 1) return Promise.reject(csrfMissing(ApiError))
      // The second logout succeeds: the validate answer carried the fresh
      // CSRF cookie, so the gate lets the server logout through.
      return Promise.resolve()
    })
    mocks.validateToken.mockImplementation(() => {
      seen.push('validate')
      return Promise.resolve({ username: 'alice' })
    })
    mocks.login.mockImplementation(() => {
      seen.push('login')
      return Promise.resolve({ username: 'bob' })
    })

    await expect(
      signIn('bob', 'pw', () => '/'),
      'a validate answer of 200 means someone is signed in, so the logout must be retried once and only then the sign-in sent (#1096)',
    ).resolves.toBeUndefined()

    expect(mocks.validateToken, 'the server is asked exactly once').toHaveBeenCalledTimes(1)
    expect(
      seen,
      'the sequence is logout, validate (200), a second logout, then the login request',
    ).toEqual(['logout', 'validate', 'logout', 'login'])
    expect(mocks.login).toHaveBeenCalledTimes(1)
    expect(reload, 'the sign-in ended in the reload').toHaveBeenCalledTimes(1)
  })

  it('case 3: validate answers 500 — the sign-out failure stays, no sign-in request', async () => {
    const { signIn, SignOutFailedError, ApiError } = await loadModule()
    mocks.logout.mockRejectedValue(csrfMissing(ApiError))
    mocks.validateToken.mockRejectedValue(new ApiError(500))
    mocks.login.mockResolvedValue({ username: 'bob' })

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(
      mocks.logout,
      'a validate failure must not produce another logout: the refused logout is not retried',
    ).toHaveBeenCalledTimes(1)
    expect(
      mocks.login,
      'a validate answer that is neither 401 nor 200 keeps the sign-out failure: nothing is sent',
    ).not.toHaveBeenCalled()
    expect(reload, 'a refused sign-in does not reload onto the app').not.toHaveBeenCalled()
  })

  it('case 4: validate answers 200 but the second logout fails — no sign-in starts', async () => {
    const { signIn, SignOutFailedError, ApiError } = await loadModule()
    mocks.logout.mockImplementation(() => {
      if (mocks.logout.mock.calls.length === 1) return Promise.reject(csrfMissing(ApiError))
      return Promise.reject(new ApiError(500))
    })
    mocks.validateToken.mockResolvedValue({ username: 'alice' })
    mocks.login.mockResolvedValue({ username: 'bob' })

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(
      mocks.login,
      'a validate answer of 200 never counts as nobody-is-signed-in — the sign-in starts only after a successful second logout (#1096)',
    ).not.toHaveBeenCalled()
    expect(reload, 'a refused sign-in does not reload onto the app').not.toHaveBeenCalled()
  })

  it('case 5: validate answers 200 and the second logout answers 401 (nobody signed in) — the sign-in goes ahead', async () => {
    const { signIn, ApiError } = await loadModule()
    const seen: string[] = []
    mocks.logout.mockImplementation(() => {
      seen.push('logout')
      if (mocks.logout.mock.calls.length === 1) return Promise.reject(csrfMissing(ApiError))
      return Promise.reject(new ApiError(401))
    })
    mocks.validateToken.mockImplementation(() => {
      seen.push('validate')
      return Promise.resolve({ username: 'alice' })
    })
    mocks.login.mockImplementation(() => {
      seen.push('login')
      return Promise.resolve({ username: 'bob' })
    })

    await expect(
      signIn('bob', 'pw', () => '/'),
      'a second logout answered 401 (a plain signed-out answer): nobody is signed in, so the sign-in goes ahead (#1096)',
    ).resolves.toBeUndefined()

    expect(mocks.validateToken, 'the server is asked exactly once').toHaveBeenCalledTimes(1)
    expect(
      seen,
      'the sequence is logout, validate (200), the second logout answered 401, then the login request',
    ).toEqual(['logout', 'validate', 'logout', 'login'])
    expect(mocks.login).toHaveBeenCalledTimes(1)
    expect(reload, 'the sign-in ended in the reload').toHaveBeenCalledTimes(1)
  })

  it('case 6: validate answers 200 but the second logout answers a planted-cookie 401 — it proves nothing, the sign-out failure stays', async () => {
    const { signIn, SignOutFailedError, ApiError } = await loadModule()
    mocks.logout.mockImplementation(() => {
      if (mocks.logout.mock.calls.length === 1) return Promise.reject(csrfMissing(ApiError))
      // The planted-cookie 401 proves nothing about who is signed in (the
      // planted answer's own rule): it is not a signed-out answer.
      return Promise.reject(new ApiError(401, 'planted', { code: 'planted_cookie_cleared' }))
    })
    mocks.validateToken.mockResolvedValue({ username: 'alice' })
    mocks.login.mockResolvedValue({ username: 'bob' })

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(
      mocks.login,
      'a planted-cookie 401 from the second logout counts as failure: nothing is sent (#1096)',
    ).not.toHaveBeenCalled()
    expect(reload, 'a refused sign-in does not reload onto the app').not.toHaveBeenCalled()
  })

  it('case 7: the second logout refused with csrf_missing again — the sign-out failure stays, no loop', async () => {
    const { signIn, SignOutFailedError, ApiError } = await loadModule()
    const seen: string[] = []
    mocks.logout.mockImplementation(() => {
      seen.push('logout')
      // Every logout attempt is refused locally with csrf_missing: nothing
      // re-issued a cookie that lets this POST through.
      return Promise.reject(csrfMissing(ApiError))
    })
    mocks.validateToken.mockImplementation(() => {
      seen.push('validate')
      return Promise.resolve({ username: 'alice' })
    })
    mocks.login.mockImplementation(() => {
      seen.push('login')
      return Promise.resolve({ username: 'bob' })
    })

    await expect(signIn('bob', 'pw', () => '/')).rejects.toBeInstanceOf(SignOutFailedError)
    expect(
      mocks.validateToken,
      'the server is asked exactly once, even though the second logout was refused the same way',
    ).toHaveBeenCalledTimes(1)
    expect(
      mocks.logout,
      'there is no loop: the first logout plus one further logout, then the sign-out failure',
    ).toHaveBeenCalledTimes(2)
    expect(
      mocks.login,
      'a second logout refused with csrf_missing proves nothing about who is signed in: nothing is sent',
    ).not.toHaveBeenCalled()
    expect(seen, 'the sequence is logout, validate, the second logout, then the failure').toEqual([
      'logout',
      'validate',
      'logout',
    ])
    expect(reload, 'a refused sign-in does not reload onto the app').not.toHaveBeenCalled()
  })
})
