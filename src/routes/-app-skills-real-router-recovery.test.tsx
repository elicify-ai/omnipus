// The Skills & Tools page, opened through the real router (issue "Small
// faults around Skills & Tools"). Expected values are the issue's sentences,
// not the code:
//
//   - the first request fails, the next one works: the page loads by itself
//     without a click;
//   - a second failure in a row: the page keeps trying in the same rhythm,
//     with a delay of 30 seconds at most, and corrects itself;
//   - the page still never reloads by itself (the existing pin: a failed
//     check starts nothing, an automatic reload loop is forbidden).
//
// The first request is the check of who is signed in, the gate every page
// passes — including /skills. What is real: the whole route tree, the router
// with the app's own error component, the real gate, the real check (its
// cache and verdict classification), the real error page and its recovery
// wiring, and the real Skills & Tools page behind it. Mocked only at process
// edges: the network answers (@/lib/api, @/lib/api/permissions), the
// sign-out side effects, and connectivity (navigator.onLine plus the
// `online` event). The test clock drives every wait; nothing here waits for
// real time. The rhythm bound below comes from the issue's cap: while the
// check keeps failing, the delays grow to at most 30 seconds, so a 120 s
// outage must show bounded attempts (a 1 s loop would be ~120), and at least
// a few (the page kept trying well past the second failure).
//
// Each row is one page, and rows never share a page: the fresh module
// registry per row is the fresh page. One leftover of the previous page is
// not a module, so resetModules does not clear it: createRouter puts the
// router itself on window.__TSR_ROUTER__ (router-core Router constructor:
// `self.__TSR_ROUTER__ = this`). The router plugin's dev-only HMR hook,
// injected into every route module, reads that global at module-evaluation
// time; with the previous row's router still there it mistakes the fresh
// route tree for a hot update and patches it against a stale router — a
// test-process leftover no real page ever has. forgetStaleRouter removes it
// so the next row's page is as empty as a freshly loaded one. The repair
// changes the setup only; both rows' expected values are the issue's
// sentences, unchanged.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'

// --- The network edge: the check's and the page's answers are controllable ---
const mockFetchAppState = vi.fn()
const mockValidateToken = vi.fn()
const mockFetchSkills = vi.fn()
const mockFetchRegistryTools = vi.fn()
const mockFetchMcpServers = vi.fn()
const mockFetchAgents = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: () => mockFetchAppState(),
    validateToken: () => mockValidateToken(),
    fetchSkills: () => mockFetchSkills(),
    fetchRegistryTools: () => mockFetchRegistryTools(),
    fetchMcpServers: () => mockFetchMcpServers(),
    fetchAgents: () => mockFetchAgents(),
  }
})
const mockFetchPermissionSettings = vi.fn()
const mockPatchPermissionSettings = vi.fn()
vi.mock('@/lib/api/permissions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/permissions')>()
  return {
    ...actual,
    fetchPermissionSettings: () => mockFetchPermissionSettings(),
    patchPermissionSettings: (...args: unknown[]) => mockPatchPermissionSettings(...args),
    serverErrorText: actual.serverErrorText,
  }
})

// --- authLogout mock — assert no forced sign-out; the guard reads the ticket ---
const mockForceLogout = vi.fn()
vi.mock('@/lib/authLogout', () => ({
  forceLogout: (...args: unknown[]) => mockForceLogout(...args),
  isForceLoggingOut: vi.fn(() => false),
  manualSignOutTicket: vi.fn(() => 0),
  endManualSignOut: vi.fn(),
}))

// The app shell is chrome, not the behaviour under test; the real route
// tree, gate, error page and Skills & Tools page stay real.
vi.mock('@/components/layout/AppShell', async () => {
  const reactRouter = await vi.importActual<typeof import('@tanstack/react-router')>('@tanstack/react-router')
  return { AppShell: () => <reactRouter.Outlet /> }
})

function setOnline(online: boolean): void {
  Object.defineProperty(window.navigator, 'onLine', { value: online, configurable: true })
}

function forgetStaleRouter(): void {
  // jsdom's self === window, so this clears the same global createRouter
  // sets (`self.__TSR_ROUTER__ = this`). Record<string, unknown> is the
  // shape the delete operator needs on a window-like object.
  delete (window as unknown as Record<string, unknown>).__TSR_ROUTER__
}

function offlineFailure(): void {
  // A network failure, not an API error: no status, like a dropped socket.
  mockValidateToken.mockRejectedValue(new TypeError('Failed to fetch'))
}

// Fresh module registries per test: the gate carries its retry state in
// module variables, and the check carries its cache, so a leftover from one
// row must never answer the next one. The error page must come from the SAME
// fresh registry as the gate, so its instanceof check sees the class the
// gate threw.
async function freshApp() {
  const reactRouter = await import('@tanstack/react-router')
  const reactQuery = await import('@tanstack/react-query')
  const { routeTree } = await import('@/routeTree.gen')
  const { RouteErrorFallback } = await import('@/components/shared/RouteErrorFallback')
  const { IdentityCheckError } = await import('@/lib/accountEpoch')
  return { reactRouter, reactQuery, routeTree, RouteErrorFallback, IdentityCheckError }
}

describe('the Skills & Tools page recovers by itself when the first request fails', () => {
  let reloadSpy: ReturnType<typeof vi.fn>

  beforeEach(() => {
    vi.clearAllMocks()
    vi.resetModules()
    forgetStaleRouter()
    vi.useFakeTimers()
    reloadSpy = vi.fn()
    Object.defineProperty(window, 'location', { value: { reload: reloadSpy }, writable: true })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    mockFetchSkills.mockResolvedValue([])
    mockFetchRegistryTools.mockResolvedValue([])
    mockFetchMcpServers.mockResolvedValue([])
    mockFetchAgents.mockResolvedValue([])
    mockFetchPermissionSettings.mockResolvedValue({})
    localStorage.setItem('omnipus_auth_username', 'dana')
    setOnline(true)
  })
  afterEach(() => {
    cleanup()
    forgetStaleRouter()
    setOnline(true)
    localStorage.clear()
    vi.useRealTimers()
  })

  // Explicit long timeouts: fresh registries re-import the whole route tree
  // on a cold run inside the test body.
  it('first request fails, the next one works: the page loads without a click', async () => {
    setOnline(false)
    offlineFailure()
    const app = await freshApp()

    const router = app.reactRouter.createRouter({
      routeTree: app.routeTree,
      history: app.reactRouter.createMemoryHistory({ initialEntries: ['/skills'] }),
      defaultErrorComponent: app.RouteErrorFallback,
    })
    const QueryClientProvider = app.reactQuery.QueryClientProvider
    render(
      <QueryClientProvider client={new app.reactQuery.QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <app.reactRouter.RouterProvider router={router} />
      </QueryClientProvider>,
    )

    // The first request fails; the error page is up, nothing has loaded.
    await vi.advanceTimersByTimeAsync(50)
    expect(screen.getByTestId('identity-check-error'), 'the failed check shows the error page').toBeTruthy()
    expect(mockValidateToken, 'the first request is the identity check').toHaveBeenCalledTimes(1)
    expect(mockForceLogout, 'a lost connection is not a sign-out').not.toHaveBeenCalled()

    // The connection is back. Nobody clicks anything.
    setOnline(true)
    mockValidateToken.mockResolvedValue({ username: 'dana' })
    window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(2_000)

    // The page loaded by itself: the real Skills & Tools page is up.
    expect(screen.queryByTestId('identity-check-error'), 'the error page is gone without a click').toBeNull()
    expect(screen.getByRole('heading', { name: 'Skills & Tools' }), 'the page loaded by itself').toBeTruthy()
    expect(mockValidateToken, 'the next request is the one that worked').toHaveBeenCalledTimes(2)
    expect(mockForceLogout).not.toHaveBeenCalled()
    expect(reloadSpy, 'recovery is not a page reload (the existing no-reload pin)').not.toHaveBeenCalled()
  }, 120_000)

  it('a second failure in a row: the page keeps trying in the same rhythm, then corrects itself', async () => {
    setOnline(false)
    offlineFailure()
    const app = await freshApp()

    const router = app.reactRouter.createRouter({
      routeTree: app.routeTree,
      history: app.reactRouter.createMemoryHistory({ initialEntries: ['/skills'] }),
      defaultErrorComponent: app.RouteErrorFallback,
    })
    const QueryClientProvider = app.reactQuery.QueryClientProvider
    render(
      <QueryClientProvider client={new app.reactQuery.QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <app.reactRouter.RouterProvider router={router} />
      </QueryClientProvider>,
    )
    await vi.advanceTimersByTimeAsync(50)
    expect(screen.getByTestId('identity-check-error')).toBeTruthy()
    const first = mockValidateToken.mock.calls.length
    expect(first).toBe(1)

    // The outage lasts. Nobody clicks anything for 120 s.
    await vi.advanceTimersByTimeAsync(120_000)
    const attempts = mockValidateToken.mock.calls.length
    expect(attempts, 'no endless fast retries during a 120 s outage (a 1 s loop would be ~120)').toBeLessThanOrEqual(12)
    expect(attempts, 'the page kept trying well past the second failure').toBeGreaterThanOrEqual(5)
    expect(screen.getByTestId('identity-check-error'), 'still failing: the error page stays up without a click').toBeTruthy()
    expect(reloadSpy, 'an outage never reloads the page by itself').not.toHaveBeenCalled()

    // The outage ends; the next automatic try succeeds — the page corrects
    // itself, with no click.
    setOnline(true)
    mockValidateToken.mockResolvedValue({ username: 'dana' })
    window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(2_000)
    expect(screen.queryByTestId('identity-check-error'), 'the error page is gone without a click').toBeNull()
    expect(screen.getByRole('heading', { name: 'Skills & Tools' }), 'the page loaded by itself after the long outage').toBeTruthy()
    expect(mockForceLogout).not.toHaveBeenCalled()
    expect(reloadSpy).not.toHaveBeenCalled()
  }, 120_000)
})
