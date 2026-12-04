// -login-local.test.tsx — upstream's local (core-edition) password login
// screen's own test suite, restored unchanged from the engine merge base
// (engine/PIN ENGINE_COMMIT, commit 184d724773789513a4a7fd404596115ea4ec55cf's
// src/routes/-login.test.tsx) and repointed at -login-local.tsx (ADR-0010 WP6:
// login.tsx is now a mode dispatcher, not this screen).
//
// ADR-031 login cleanup tests — US-11 / FR-017
//
// #25: login screen renders NO "Set up Omnipus for the first time" button and no Rocket icon.
// #26: not-onboarded admin who logs in is still redirected to /onboarding (retained post-login redirect).
// #27: _app.tsx beforeLoad redirects a not-onboarded user to /onboarding before the auth check.

import React from 'react'
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { queryClient } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'

// --- Router mock ---
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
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
// local login screen delegates to the same signIn (sign-out first, one
// sign-in per tab, reload after) and asks the startup identity check like
// the platform screen (V4-2 — both login screens ask).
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

// --- authValidation mock (no-op reset) ---
vi.mock('./authValidation', () => ({
  resetTokenValidationCache: vi.fn(),
  checkTokenValidity: vi.fn().mockResolvedValue('ok'),
}))

// The REAL auth store: the design's sign-out-first and the startup identity
// record are store effects the suite must observe, not stub away.

const reloadMock = vi.fn()

function stubReload(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', reload: reloadMock, replaceState: vi.fn() },
    writable: true,
  })
  vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}
stubReload()

/** A promise the test controls — gates the identity check so a test can hold the screen mid-check. */
function createDeferred<T>(): { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void } {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

// Defaults that survive vi.clearAllMocks: a fresh browser's startup check
// answers "nobody signed in" (a plain 401); the sign-out succeeds.
mockValidateToken.mockRejectedValue(new ApiError(401))
mockLogout.mockResolvedValue(undefined)

// Load the login component once for all tests (avoids repeated transform cost).
let LoginComponent: React.ComponentType | null = null
beforeAll(async () => {
  const { LoginLocal } = await import('./-login-local')
  LoginComponent = LoginLocal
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
async function fillAndSubmit(password = 'secret'): Promise<void> {
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'admin' } })
  // Use id-based selector to avoid ambiguity with the "Show password" aria-label.
  fireEvent.change(document.getElementById('login-password')!, { target: { value: password } })
  await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
}

/**
 * Re-materialize the local-screen module graph per completed sign-in — see
 * -login.test.tsx freshLogin: the design replaces the module at the reload,
 * which is what clears the one-sign-in-per-tab guard; a test that completes
 * a sign-in must continue in a fresh graph. Returns the fresh query client
 * the fresh graph uses, for cache assertions.
 */
async function freshLocal(): Promise<{
  queryClient: typeof import('@/lib/queryClient')['queryClient']
  ApiError: typeof import('@/lib/api-error')['ApiError']
}> {
  vi.resetModules()
  const mod = await import('./-login-local')
  LoginComponent = mod.LoginLocal
  const { queryClient } = await import('@/lib/queryClient')
  // Re-seed the defaults the fresh graph classifies with instanceof (see
  // -login.test.tsx freshLogin).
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
// #26 — RE-AIMED (#1604 S1-R7-2, the founder's simpler sign-in design):
// the local screen delegates to the same signIn — sign-out first, then the
// page reloads; the login response decides nothing and the screen never
// navigates. Oracle: design points 1 and 3 (the onboarding landing is the
// reloaded page's guard's business).
// ---------------------------------------------------------------------------
describe('#26 re-aimed — the local sign-in signs out first, then reloads; no navigation', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: false })
  })

  it('signs out on the server first, then reloads — the login response decides nothing', async () => {
    await freshLocal()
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
      expect(reloadMock, 'BLOCKED: the simpler design not implemented — the local sign-in did not end in the reload').toHaveBeenCalled()
    })
    expect(order, 'the sign-out-before-sign-in order (design point 1)').toEqual(['logout', 'login'])
    expect(mockNavigate, 'the login response decides nothing — no navigation (V3-1)').not.toHaveBeenCalled()
    expect(mockFetchAppState, 'the login screen no longer asks /state').not.toHaveBeenCalled()
  })

  it('reloads (the onboarding-complete detail belongs to the reloaded page, not this screen)', async () => {
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    await freshLocal()
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(mockNavigate).not.toHaveBeenCalled()
  })
})

// ---------------------------------------------------------------------------
// Slash-palette silent-empty bugfix: a successful login must invalidate the
// ['commands'] query cache. GET /api/v1/commands is behind withAuth
// (pkg/gateway/gateway.go) and may have 401'd — going permanently errored,
// per useSlashMenu.ts's `commandsError` — before this session's cookie
// existed (e.g. a composer mounted mid-race on a fresh install). Nothing
// else ever refetches that query, so a successful login is the one point we
// KNOW the session just became valid.
// ---------------------------------------------------------------------------
describe('Bugfix: successful login invalidates the commands cache (slash palette recovery)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
  })

  it('RE-AIMED (simpler design): a successful sign-in clears the whole query cache (sign-out first) and ends in the reload', async () => {
    const { queryClient: freshClient } = await freshLocal()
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

  it('RE-AIMED (simpler design): a refused sign-in (401) still cleared the cache and keeps its reason for the reloaded screen', async () => {
    const { ApiError, queryClient: freshClient } = await freshLocal()
    mockLogin.mockRejectedValue(new ApiError(401))
    const clearSpy = vi.spyOn(freshClient, 'clear')
    renderLogin()

    await fillAndSubmit('wrong')

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(clearSpy, 'the sign-out (and its cache clear) happens whatever the login outcome').toHaveBeenCalled()
    expect(sessionStorage.getItem('omnipus_signin_outcome')).toBe('Incorrect username or password.')
  })
})

// ---------------------------------------------------------------------------
// Landing-race bugfix: the SAME failure class that hit ['commands'] above
// also hits ['workspaces'] (workspacesQueryKeys.list, src/lib/api.ts) — it's
// shared between Sidebar.tsx's 30s poll and DefaultWorkspaceRedirect (the "/"
// front door login navigates into). Before this fix, only ['commands'] was
// invalidated on login; a stale or errored workspaces cache entry rode
// straight through a fresh sign-in. See -login-landing.test.tsx for the
// end-to-end proof (ten consecutive sign-ins reusing one QueryClient).
// ---------------------------------------------------------------------------
describe('Bugfix: successful login invalidates the workspaces cache (landing-race recovery)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
  })

  it('RE-AIMED (simpler design): no stale workspaces entry rides through a sign-in — the sign-out clears the cache and the page reloads', async () => {
    const { queryClient: freshClient } = await freshLocal()
    // A stale entry from the previous session, as the landing race needed one.
    freshClient.setQueryData(['workspaces'], [{ id: 'ws-stale', name: 'Stale' }])
    renderLogin()

    await fillAndSubmit()

    await waitFor(() => expect(reloadMock).toHaveBeenCalled())
    expect(
      freshClient.getQueryData(['workspaces']),
      'BLOCKED: the stale workspaces entry survived the sign-in',
    ).toBeUndefined()
  })

  it('RE-AIMED (simpler design): a refused sign-in keeps its reason for the reloaded login screen', async () => {
    const { ApiError } = await freshLocal()
    mockLogin.mockRejectedValue(new ApiError(401))
    renderLogin()

    await fillAndSubmit('wrong')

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
// ---------------------------------------------------------------------------
// #1604 S1-R7-2, V4-2 (founder 2026-12-04): BOTH login screens ask
// GET /auth/validate on every load; a sign-in cannot start before the check
// answers. This pins the local (core-edition) screen; the platform screen's
// pins live in src/lib/signIn.v4gaps.test.tsx.
// ---------------------------------------------------------------------------
describe('V4-2 — the local login screen asks who is signed in before a sign-in can start', () => {
  it('asks on load, Sign in is disabled while the check is unanswered, and enables once it answers', async () => {
    // freshLocal FIRST: the hold-then-reject fixture must be built from the
    // fresh graph's own ApiError class (isApiError is instanceof-based), or
    // the check lands on 'failed' instead of 'done'.
    const { ApiError: FreshApiError } = await freshLocal()
    const gate = createDeferred<void>()
    vi.clearAllMocks()
    mockValidateToken.mockImplementationOnce(() => gate.promise.then(() => Promise.reject(new FreshApiError(401))))
    mockLogout.mockResolvedValue(undefined)

    renderLogin()
    expect(mockValidateToken, 'V4-2: the check is asked on load, before any interaction').toHaveBeenCalledTimes(1)

    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'admin' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'secret' } })
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => {
      expect(mockLogout, 'BLOCKED: V4-2 not implemented — the sign-out started while the identity check was still unanswered').not.toHaveBeenCalled()
    })
    expect(mockLogin, 'no login while the check is pending').not.toHaveBeenCalled()

    gate.resolve()
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /sign in/i }), 'the check answered (nobody signed in, plain 401) — sign-in is possible again').not.toBeDisabled()
    })
  })
})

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
