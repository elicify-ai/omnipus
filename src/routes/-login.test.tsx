// ADR-031 login cleanup tests — US-11 / FR-017
//
// #25: login screen renders NO "Set up Omnipus for the first time" button and no Rocket icon.
// #26: not-onboarded admin who logs in is still redirected to /onboarding (retained post-login redirect).
// #27: _app.tsx beforeLoad redirects a not-onboarded user to /onboarding before the auth check.

import React from 'react'
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { cleanup, render, screen, fireEvent, waitFor } from '@testing-library/react'
import { queryClient } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'

// --- Router mock ---
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: (path: string) => { void path; return (opts: { component: React.ComponentType }) => opts },
    useNavigate: () => mockNavigate,
    redirect: (opts: unknown) => {
      // Mimic TanStack Router's redirect throwing behaviour so callers can catch it.
      const err = Object.assign(new Error('redirect'), { isRedirect: true, ...(opts as object) })
      return err
    },
  }
})

// --- Framer Motion mock — strip animations so no async DOM leftovers ---
vi.mock('framer-motion', () => {
  return {
    motion: new Proxy(
      {},
      {
        get: (_target: object, prop: string) => {
          return React.forwardRef(
            ({ children, ...props }: Record<string, unknown>, ref: unknown) =>
              React.createElement(prop as string, { ...props, ref }, children as React.ReactNode)
          )
        },
      }
    ),
    AnimatePresence: ({ children }: { children: React.ReactNode }) => children,
  }
})

// --- API mock ---
// #1604 S1-R7-2 re-aim (founder 2026-12-03, simpler sign-in design): the
// login flow now signs out first (logout), asks the server who is signed in
// (validateToken — the contract requires `username` in the reply), and ends
// every attempt in a page reload instead of a navigation.
const mockLogin = vi.fn()
const mockLogout = vi.fn()
const mockFetchAppState = vi.fn()
const mockValidateToken = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    login: (...args: unknown[]) => mockLogin(...args),
    logout: (...args: unknown[]) => mockLogout(...args),
    fetchAppState: () => mockFetchAppState(),
    validateToken: (...args: unknown[]) => mockValidateToken(...args),
    isApiError: actual.isApiError,
  }
})

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/test-avatar.svg' }))

// --- authValidation mock (no-op reset; _app's #27 test imports the module) ---
vi.mock('./authValidation', () => ({
  resetTokenValidationCache: vi.fn(),
  checkTokenValidity: vi.fn().mockResolvedValue('ok'),
}))

// The REAL auth store: the simpler design's sign-out-first and the startup
// identity record are store effects (clearAuth, setUsername) this suite must
// observe, not stub away.

const reloadMock = vi.fn()

function deferredLogout(): { promise: Promise<void>; resolve: () => void; reject: (e: unknown) => void } {
  let resolve!: () => void
  let reject!: (e: unknown) => void
  const promise = new Promise<void>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

let historyReplaceState: ReturnType<typeof vi.spyOn>

function stubReload(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', reload: reloadMock, replaceState: vi.fn() },
    writable: true,
  })
  historyReplaceState = vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}
stubReload()

// Defaults that survive vi.clearAllMocks (calls are cleared, implementations
// kept): a fresh browser's startup check answers "nobody signed in" (a plain
// 401), and the sign-out succeeds — every test overrides what it pins.
mockValidateToken.mockRejectedValue(new ApiError(401))
mockLogout.mockResolvedValue(undefined)

// Load the login component once for all tests (avoids repeated transform cost).
let LoginComponent: React.ComponentType | null = null
beforeAll(async () => {
  const mod = await import('./login')
  LoginComponent = ((mod.Route as unknown) as { component: React.ComponentType }).component
})

function renderLogin() {
  if (!LoginComponent) throw new Error('LoginComponent not loaded')
  return render(<LoginComponent />)
}

/**
 * Fill the credentials and submit — only AFTER the V4-2 startup identity
 * check has answered (the screen keeps Sign in disabled until it does, so a
 * click sent earlier would silently no-op).
 */
async function fillAndSubmit(username = 'admin', password = 'secret'): Promise<void> {
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: username } })
  // Use id-based selector to avoid ambiguity with the "Show password" aria-label.
  fireEvent.change(document.getElementById('login-password')!, { target: { value: password } })
  await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
}

/**
 * Re-materialize the login module graph (vi.resetModules + re-import). The
 * design REPLACES this module after every sign-in — the page reloads, and
 * that reload is what clears the one-sign-in-per-tab guard by design — so a
 * test that completes a sign-in must continue in a fresh graph, exactly as
 * the reloaded page does. Without it, `signInRunning` stays true after the
 * first completed sign-in and every later sign-in in the file is refused.
 * Returns the fresh query client the fresh graph uses, for cache assertions.
 */
async function freshLogin(): Promise<{
  queryClient: typeof import('@/lib/queryClient')['queryClient']
  ApiError: typeof import('@/lib/api-error')['ApiError']
}> {
  vi.resetModules()
  const mod = await import('./login')
  LoginComponent = ((mod.Route as unknown) as { component: React.ComponentType }).component
  const { queryClient } = await import('@/lib/queryClient')
  // Re-seed the defaults the fresh graph classifies with instanceof: after
  // the reset, instances of the OLD ApiError class are no longer "an
  // ApiError" to the fresh graph (isApiError is instanceof-based), so the
  // startup-check default (plain 401 = nobody signed in) must be rebuilt.
  const { ApiError } = await import('@/lib/api-error')
  mockValidateToken.mockRejectedValue(new ApiError(401))
  mockLogout.mockResolvedValue(undefined)
  return { queryClient, ApiError }
}

// ---------------------------------------------------------------------------
// #25 — No re-onboard button or Rocket icon on the login screen
// ---------------------------------------------------------------------------
describe('#25 — login screen has no re-onboard button', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('does not render "Set up Omnipus for the first time" button', () => {
    renderLogin()
    expect(
      screen.queryByText(/set up omnipus for the first time/i)
    ).toBeNull()
  })

  it('does not render any element with role=button containing "set up" text', () => {
    renderLogin()
    const buttons = screen.queryAllByRole('button')
    const reOnboardButton = buttons.find((btn) =>
      /set up/i.test(btn.textContent ?? '')
    )
    expect(reOnboardButton).toBeUndefined()
  })

  it('renders the Sign in submit button', () => {
    renderLogin()
    expect(screen.getByRole('button', { name: /sign in/i })).toBeInTheDocument()
  })
})

// ---------------------------------------------------------------------------
// #26 — RE-AIMED (#1604 S1-R7-2, the founder's simpler sign-in design,
// 2026-12-03): a completed sign-in no longer navigates anywhere — the login
// response decides nothing (verify-3 V3-1) — the page RELOADS, and the
// reloaded page's own guard routes from there (onboarding when the server
// says onboarding is incomplete, the captured return otherwise). Oracle:
// decisions/2026-12-03-founder-1604-S1-R7-2-simpler-signin-design.md
// points 1 and 3.
// ---------------------------------------------------------------------------
describe('#26 re-aimed — a sign-in signs out first, then reloads; the login response decides nothing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: false })
    mockLogout.mockResolvedValue(undefined)
  })

  it('signs out on the server first, then reloads the page — no navigation from the login response', async () => {
    // A fresh browser: the startup check's server answer is a plain 401.
    const { ApiError } = await import('@/lib/api-error')
    mockValidateToken.mockRejectedValue(new ApiError(401))
    await freshLogin()
    const order: string[] = []
    mockLogout.mockImplementation(() => {
      order.push('logout')
      return Promise.resolve()
    })
    mockLogin.mockImplementation(() => {
      order.push('login')
      return Promise.resolve({ token: 'tok-1', role: 'admin', username: 'admin' })
    })
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => {
      expect(reloadMock, 'BLOCKED: the simpler design not implemented — the sign-in did not end in the page reload').toHaveBeenCalled()
    })
    expect(order, 'the sign-out-before-sign-in order (design point 1)').toEqual(['logout', 'login'])
    expect(mockNavigate, 'the login response decides nothing — no navigation (V3-1)').not.toHaveBeenCalled()
    expect(mockFetchAppState, 'the login screen no longer asks /state — the reloaded page\'s guard does').not.toHaveBeenCalled()
  })

  it('reloads onto the captured return target, never a route navigation', async () => {
    const { ApiError } = await import('@/lib/api-error')
    mockValidateToken.mockRejectedValue(new ApiError(401))
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    sessionStorage.setItem('omnipus_login_return', '/workspaces/ws-9/chat?panel=calendar')
    await freshLogin()
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(mockNavigate).not.toHaveBeenCalled()
    expect(
      JSON.stringify(historyReplaceState.mock.calls),
      'BLOCKED: the captured return target did not survive the reload (SP-27)',
    ).toContain('ws-9')
  })
})

// ---------------------------------------------------------------------------
// Slash-palette silent-empty bugfix — RE-AIMED (#1604 S1-R7-2, the simpler
// sign-in design): the stale-cache problem the invalidation addressed is now
// removed at the root — every sign-in first SIGNS OUT, which clears the whole
// query cache (the previous person's data with it, the founder's accepted
// side effect), and every sign-in ends in a reload, so no cache entry rides
// into the new session at all. Oracle: design points 1 and 3.
// ---------------------------------------------------------------------------
describe('Bugfix re-aimed: a sign-in clears the whole query cache by signing out first (slash-palette recovery)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    mockLogout.mockResolvedValue(undefined)
  })

  it('a successful sign-in clears the query cache (sign-out first) and ends in the reload', async () => {
    const { ApiError } = await import('@/lib/api-error')
    mockValidateToken.mockRejectedValue(new ApiError(401))
    const { queryClient: freshClient } = await freshLogin()
    const clearSpy = vi.spyOn(freshClient, 'clear')
    const order: string[] = []
    mockLogout.mockImplementation(() => {
      order.push('logout')
      return Promise.resolve()
    })
    mockLogin.mockImplementation(() => {
      order.push('login')
      return Promise.resolve({ token: 'tok-1', role: 'admin', username: 'admin' })
    })
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(order, 'BLOCKED: the cache clear must happen in the sign-out BEFORE the login request').toEqual(['logout', 'login'])
    expect(clearSpy).toHaveBeenCalled()
  })

  it('a refused sign-in (401) still cleared the cache (the sign-out happened first) and keeps its reason for the reloaded screen', async () => {
    const { ApiError, queryClient: freshClient } = await freshLogin()
    mockLogin.mockRejectedValue(new ApiError(401))
    const clearSpy = vi.spyOn(freshClient, 'clear')
    renderLogin()

    await fillAndSubmit('admin', 'wrong')

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(clearSpy, 'the sign-out (and its cache clear) happens whatever the login outcome').toHaveBeenCalled()
    expect(sessionStorage.getItem('omnipus_signin_outcome')).toBe('Incorrect username or password.')
  })
})

// ---------------------------------------------------------------------------
// Landing-race bugfix — RE-AIMED (#1604 S1-R7-2, the simpler sign-in design):
// the landing race existed because a stale workspaces cache entry rode
// through a fresh sign-in. The simpler design removes the mechanism: the
// sign-out before every sign-in clears the whole cache, and the post-sign-in
// world is a freshly RELOADED page whose own redirect fetches the CURRENT
// default. See -login-landing.test.tsx for the reloaded-page half.
// ---------------------------------------------------------------------------
describe('Bugfix re-aimed: the landing race is removed — no workspaces cache entry rides through a sign-in', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    mockLogout.mockResolvedValue(undefined)
  })

  it('after the sign-in the cache holds no stale workspaces entry: it was cleared by the sign-out and the page reloads', async () => {
    const { ApiError } = await import('@/lib/api-error')
    mockValidateToken.mockRejectedValue(new ApiError(401))
    const { queryClient: freshClient } = await freshLogin()
    // A stale entry from the previous session, as the race needed one.
    freshClient.setQueryData(['workspaces'], [{ id: 'ws-stale', name: 'Stale' }])
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(
      freshClient.getQueryData(['workspaces']),
      'BLOCKED: the stale workspaces entry survived the sign-in — the sign-out-first cache clear is not in place',
    ).toBeUndefined()
  })

  it('a refused sign-in leaves no reason-less dead end: the refusal reason is kept for the reloaded login screen', async () => {
    const { ApiError } = await freshLogin()
    mockLogin.mockRejectedValue(new ApiError(401))
    renderLogin()

    await fillAndSubmit('admin', 'wrong')

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(sessionStorage.getItem('omnipus_signin_outcome')).toBe('Incorrect username or password.')
  })
})

// ---------------------------------------------------------------------------
// #27 — _app.tsx beforeLoad redirects not-onboarded user to /onboarding
//
// _app.tsx's beforeLoad is an async function that (a) fetches app state and
// (b) if onboarding is incomplete, throws a redirect object.  We test the
// seam by calling the beforeLoad function directly with fetchAppState mocked.
// ---------------------------------------------------------------------------
describe('#27 — _app beforeLoad redirects to /onboarding before auth check', () => {
  it('throws a redirect to /onboarding when onboarding_complete is false', async () => {
    // Mock fetchAppState at the module level before importing _app.
    mockFetchAppState.mockResolvedValue({ onboarding_complete: false })

    // Dynamically import so the mock is already in place.
    const appMod = await import('./_app')
    const routeOptions = (appMod.Route as unknown) as {
      options?: { beforeLoad?: () => Promise<void> }
      beforeLoad?: () => Promise<void>
    }

    // TanStack Router embeds beforeLoad on the route config object.
    // Depending on the version the property may live at different depths.
    const beforeLoad =
      routeOptions.beforeLoad ??
      routeOptions.options?.beforeLoad

    // [I6] HARDENED: `beforeLoad` MUST be resolvable.  A quiet console.warn +
    // early-return would turn this into a false-green if the seam moves (e.g.
    // TanStack Router changes how beforeLoad is exposed).  The test must fail
    // loudly if we can no longer reach the guard, because the onboarding-before-
    // auth safety property is CRITICAL to the security model.
    //
    // Traces to: connectors-providers-redesign-spec.md §7 I6 gap / MIN-002 / R2-06.
    expect(
      typeof beforeLoad,
      '[BLOCKED] _app.tsx beforeLoad not found on Route — the seam has moved. ' +
        'Find the new location of beforeLoad in _app.tsx and update this test. ' +
        'Do NOT revert to a console.warn escape hatch: the onboarding-before-auth ' +
        'guard (MIN-002) must always be exercised by this test.'
    ).toBe('function')

    // TypeScript non-null assertion: the expect().toBe('function') above ensures
    // beforeLoad is a function at runtime; we reassert here for the type-checker.
    if (typeof beforeLoad !== 'function') {
      throw new Error('[BLOCKED] beforeLoad is not a function — test gate failed above should have caught this')
    }

    // Auth is cookie-based now (no JS-visible token) — checkTokenValidity is
    // mocked to resolve 'ok' unconditionally, so it too would let the call
    // through. The onboarding branch MUST still fire FIRST regardless:
    // because fetchAppState resolves with onboarding_complete:false, the call
    // should throw (or return a redirect) before ever reaching the auth check.
    let thrown: unknown = null
    try {
      await beforeLoad()
    } catch (err) {
      thrown = err
    }

    // The thrown value should be the redirect sentinel produced by TanStack Router.
    expect(thrown).not.toBeNull()
    // Our mock redirect returns an object with `to` set.
    expect((thrown as { to: string }).to).toBe('/onboarding')
  })
})

// ---------------------------------------------------------------------------
// D2 — login screen displays (and clears) a stashed LogoutReason.
//
// Coverage gap closed: before this fix, nothing asserted the login page
// communicates WHY the user landed there after an involuntary logout — that
// silence is exactly what let D2 ship. Uses the REAL authLogout module (not
// mocked in this file) so the sessionStorage read/clear round-trip is
// exercised for real, not just asserted against a mock.
// ---------------------------------------------------------------------------
describe('D2 — login screen shows the involuntary-logout reason', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    sessionStorage.clear()
  })

  it('renders no banner on a normal load — no LogoutReason was stashed', async () => {
    const { LOGOUT_REASON_KEY } = await import('@/lib/authLogout')
    expect(sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()

    renderLogin()
    expect(screen.queryByTestId('logout-notice')).toBeNull()
  })

  it('displays the "elsewhere" message and clears the key when forceLogout() stashed it with no argument', async () => {
    const { LOGOUT_REASON_KEY, LOGOUT_REASON_MESSAGE } = await import('@/lib/authLogout')
    sessionStorage.setItem(LOGOUT_REASON_KEY, 'elsewhere')

    renderLogin()

    await waitFor(() => {
      expect(screen.getByTestId('logout-notice')).toHaveTextContent(LOGOUT_REASON_MESSAGE.elsewhere)
    })
    // One-shot: the key must be cleared so a later manual sign-out (or a
    // reload of the login tab) never re-shows this banner.
    expect(sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()
  })

  it('displays the "expired" message when _app.tsx\'s beforeLoad stashed it', async () => {
    const { LOGOUT_REASON_KEY, LOGOUT_REASON_MESSAGE } = await import('@/lib/authLogout')
    sessionStorage.setItem(LOGOUT_REASON_KEY, 'expired')

    renderLogin()

    await waitFor(() => {
      expect(screen.getByTestId('logout-notice')).toHaveTextContent(LOGOUT_REASON_MESSAGE.expired)
    })
  })

  it('a manual sign-out never shows the banner — no reason key is ever stashed for it (D2 fix #3)', async () => {
    // Sidebar.tsx's handleLogout calls clearAuth()/navigate() directly, never
    // forceLogout() — so simulating "arriving at /login after a deliberate
    // sign-out" is simply: sessionStorage has no reason key at all.
    const { LOGOUT_REASON_KEY } = await import('@/lib/authLogout')
    expect(sessionStorage.getItem(LOGOUT_REASON_KEY)).toBeNull()

    renderLogin()
    expect(screen.queryByTestId('logout-notice')).toBeNull()
  })
})

// ---------------------------------------------------------------------------
// #1604 S1-R7-2 — the simpler design's screen-level pins.
// Oracle: decisions/2026-12-03-founder-1604-S1-R7-2-simpler-signin-design.md
// point 2 (one sign-in at a time per tab, the guard survives route remounts,
// a second attempt is refused VISIBLY) and point 3 (fail closed) plus the
// security-lead ruling on a username-less validate reply (Mac 03:37Z).
// ---------------------------------------------------------------------------
describe('simpler design — one sign-in per tab survives a remount; the refusal is visible', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    sessionStorage.clear()
    mockLogout.mockResolvedValue(undefined)
  })

  it('case d: a second attempt from a REMOUNTED login screen is refused visibly while the first is still running', async () => {
    // ONE fresh graph for BOTH renders: the remount must see the SAME module
    // (that is the pin — the guard survives the remount because it lives in
    // the module, which the reloaded page replaces).
    await freshLogin()
    const logoutGate = deferredLogout()
    // The FIRST sign-in must stay mid-sign-out for the whole pin: the gate
    // holds the logout request open, so the guard stays set and no login can
    // go out until the gate is released.
    mockLogout.mockImplementation(() => logoutGate.promise)
    renderLogin()
    await fillAndSubmit('bob', 'pw')
    await waitFor(() => expect(mockLogout).toHaveBeenCalledTimes(1))

    // The route remounts (the old screen unmounts, a fresh one mounts) —
    // the guard is module-level and must survive it.
    cleanup()
    renderLogin()
    await fillAndSubmit('carol', 'pw')

    const error = await screen.findByTestId('login-error')
    expect(error).toHaveTextContent(/already running in this tab/i)
    expect(mockLogout, 'BLOCKED: the remount defeated the one-sign-in guard').toHaveBeenCalledTimes(1)
    expect(mockLogin).not.toHaveBeenCalled()

    logoutGate.resolve()
    await waitFor(() => expect(reloadMock).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(mockLogin).toHaveBeenCalledTimes(1))
  })

  it('a validate reply WITHOUT a username fails closed on the screen too: the Retry error shows and no sign-in can start', async () => {
    // Through the real api layer a contract-violating reply (the contract
    // ValidateTokenResponse requires `username`) REJECTS — this mock mirrors
    // that; the guard-level pin for the raw shape lives in -app-auth.test.ts.
    // Set AFTER freshLogin: the re-materialized graph resets the mock
    // defaults, and this pin's rejection must survive into the fresh graph.
    await freshLogin()
    mockValidateToken.mockRejectedValue(
      new (class extends Error {
        code = 'schema_validation_failed'
      })('username missing'),
    )
    renderLogin()
    const error = await screen.findByTestId('signed-in-check-error')
    expect(error).toHaveTextContent(/could not confirm who is signed in/i)
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    expect(screen.getByRole('button', { name: /sign in/i })).toBeDisabled()
    expect(mockLogin).not.toHaveBeenCalled()
  })
})
