// D2 seam, online-recheck: the startup check of who is signed in fails
// because the connection is gone (issue "Small faults around Skills &
// Tools", point 3). Seen today: "Could not confirm who is signed in, so
// nothing for this account has loaded." with a Retry button, and the page is
// still there long after the connection is back. Expected: the app re-runs
// the check by itself once the connection is back and proceeds with no
// click; Retry stays as the second way; and the page still never reloads by
// itself (the guard's existing pin — a failed check starts nothing, an
// automatic reload loop is forbidden).
//
// Assumed automatic-retry rhythm, and why (the issue forbids endless fast
// retries but sets no numbers):
//   - when the browser reports the connection back (the `online` event), the
//     check re-runs at once: that event is the moment the failure's cause is
//     gone, and waiting longer would leave the error page up well past the
//     25-30 s window the issue observed;
//   - while the check keeps failing, retries back off 1 s, 2 s, 4 s, 8 s,
//     16 s, capped at 30 s: fast enough to ride out a short flap, never
//     faster than about two attempts a minute however long the outage lasts,
//     and unbounded in count so recovery never depends on landing inside a
//     fixed attempt budget.
// The rhythm bounds below are derived from that rhythm, not from observed
// behaviour; a fix that recovers but hammers fails the rhythm row, and a fix
// that is gentle but never recovers fails the recovery row.
//
// What is real: the guard itself (routes/_app beforeLoad), the real
// checkTokenValidity (its 30 s cache and its verdict classification are part
// of the behaviour), and the real error component (RouteErrorFallback, the
// place that shows this error). Mocked only at process edges: the network
// (@/lib/api fetchAppState/validateToken), auth-logout side effects, the
// router's redirect primitive, and connectivity (navigator.onLine plus the
// `online` event). The harness mirrors the router's mechanical contract
// only: when the check throws the identity error the router shows
// RouteErrorFallback, and resetting it re-runs the route loaders. WHO calls
// that reset without a click is exactly what the fix must add.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, cleanup } from '@testing-library/react'

type RouteErrorFallbackComponent = (typeof import('@/components/shared/RouteErrorFallback'))['RouteErrorFallback']

// --- Router mock — mirrors -app-auth.test.ts's redirect-throwing shim ---
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: unknown) => opts,
    redirect: (opts: unknown) => {
      const err = Object.assign(new Error('redirect'), { isRedirect: true, ...(opts as object) })
      return err
    },
  }
})

// --- API mock — the network edge: the check's answers are controllable ---
const mockFetchAppState = vi.fn()
const mockValidateToken = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: () => mockFetchAppState(),
    validateToken: () => mockValidateToken(),
  }
})

// --- authLogout mock — assert the call, don't exercise redirect/storage ---
const mockForceLogout = vi.fn()
vi.mock('@/lib/authLogout', () => ({
  forceLogout: (...args: unknown[]) => mockForceLogout(...args),
  // The error component reads this to decide between the loading and error
  // presentations; no forced sign-out is under way in these tests.
  isForceLoggingOut: vi.fn(() => false),
  manualSignOutTicket: vi.fn(() => 0),
  endManualSignOut: vi.fn(),
}))

// NOTE: ./authValidation is deliberately NOT mocked — the real
// checkTokenValidity runs, with its 30 s cache, so the rhythm assertions
// measure the rhythm a real retry loop would produce.

function setOnline(online: boolean): void {
  Object.defineProperty(window.navigator, 'onLine', { value: online, configurable: true })
}

function offlineFailure(): void {
  // A network failure, not an API error: no status, like a dropped socket.
  mockValidateToken.mockRejectedValue(new TypeError('Failed to fetch'))
}

async function getBeforeLoad(): Promise<() => Promise<void>> {
  const appMod = await import('./_app')
  const routeOptions = (appMod.Route as unknown) as {
    options?: { beforeLoad?: (context: { location: { href: string } }) => Promise<void> }
    beforeLoad?: (context: { location: { href: string } }) => Promise<void>
  }
  const beforeLoad = routeOptions.beforeLoad ?? routeOptions.options?.beforeLoad
  if (typeof beforeLoad !== 'function') {
    throw new Error('[BLOCKED] beforeLoad not found on Route — seam moved, update this test')
  }
  return () => beforeLoad({ location: { href: '/workspaces/ws-9/chat' } })
}

async function freshModules(): Promise<{
  useAuthStore: typeof import('@/store/auth')['useAuthStore']
  IdentityCheckError: typeof import('@/lib/accountEpoch')['IdentityCheckError']
  RouteErrorFallback: RouteErrorFallbackComponent
}> {
  const { useAuthStore } = await import('@/store/auth')
  const { IdentityCheckError } = await import('@/lib/accountEpoch')
  // The error component comes from the SAME post-reset registry as the
  // guard, so its `error instanceof IdentityCheckError` sees the class the
  // guard threw — a statically imported copy would live in a different
  // module registry and silently render the generic branch instead.
  const { RouteErrorFallback } = await import('@/components/shared/RouteErrorFallback')
  return { useAuthStore, IdentityCheckError, RouteErrorFallback }
}

// The router's mechanical contract, mirrored: run the guard; if it throws
// the identity error, show the real error component whose reset re-runs the
// route loaders (as router.invalidate + reset do). `state` records what the
// latest run reached; `runs` counts guard runs, `attempts` the network calls.
function mirrorRouter(
  runOnce: () => Promise<void>,
  IdentityCheckErrorCtor: new () => Error,
  Fallback: RouteErrorFallbackComponent,
): { run: () => Promise<void>; state: () => 'loaded' | 'errored' | 'running'; runs: () => number } {
  let latest: 'loaded' | 'errored' | 'running' = 'running'
  let runCount = 0
  const run = async (): Promise<void> => {
    runCount += 1
    latest = 'running'
    try {
      await runOnce()
      latest = 'loaded'
    } catch (err) {
      latest = 'errored'
      if (err instanceof IdentityCheckErrorCtor) {
        render(
          <Fallback
            error={err}
            reset={() => {
              void run()
            }}
          />,
        )
      }
    }
  }
  return { run, state: () => latest, runs: () => runCount }
}

describe('the identity check recovers by itself when the connection is back', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.resetModules()
    vi.useFakeTimers()
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    localStorage.setItem('omnipus_auth_username', 'dana')
    setOnline(true)
  })
  afterEach(() => {
    cleanup()
    setOnline(true)
    localStorage.clear()
    vi.useRealTimers()
  })

  // Explicit long timeout: this file imports the route module fresh (the
  // router plugin transform is paid inside the test body on a cold run).
  it('loads with no click once the connection is back, and never reloads', async () => {
    const reloadSpy = vi.fn()
    Object.defineProperty(window, 'location', { value: { reload: reloadSpy }, writable: true })
    setOnline(false)
    offlineFailure()
    const { useAuthStore, IdentityCheckError, RouteErrorFallback } = await freshModules()

    const router = mirrorRouter(await getBeforeLoad(), IdentityCheckError, RouteErrorFallback)
    const firstRun = router.run()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(router.state(), 'an outage loads nothing: the check has not succeeded').not.toBe('loaded')
    expect(mockForceLogout, 'a lost connection is not a sign-out').not.toHaveBeenCalled()

    // The connection is back. Nobody clicks anything.
    setOnline(true)
    mockValidateToken.mockResolvedValue({ username: 'dana' })
    window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(60_000)
    await firstRun
    expect(router.state(), 'waiting is enough: the check re-ran and succeeded by itself').toBe('loaded')
    expect(useAuthStore.getState().username, 'the app proceeded past the gate').toBe('dana')
    expect(reloadSpy, 'recovery is not a page reload (the existing no-reload pin)').not.toHaveBeenCalled()
  }, 120_000)

  it('keeps automatic retries bounded while the outage lasts', async () => {
    setOnline(false)
    offlineFailure()
    const { IdentityCheckError, RouteErrorFallback } = await freshModules()

    const router = mirrorRouter(await getBeforeLoad(), IdentityCheckError, RouteErrorFallback)
    await router.run()
    await vi.advanceTimersByTimeAsync(120_000)

    const attempts = mockValidateToken.mock.calls.length
    // The stated rhythm (1 s, 2 s, 4 s, 8 s, 16 s, then every 30 s) makes 9
    // attempts in 120 s; the bound leaves margin without admitting a fast
    // loop (a 250 ms retry loop would be ~480).
    expect(attempts, 'no endless fast retries during a 120 s outage').toBeLessThanOrEqual(12)
    expect(attempts, 'the outage window did see attempts').toBeGreaterThan(0)
    expect(mockForceLogout).not.toHaveBeenCalled()
  }, 120_000)

  it('Retry stays as the second way: clicking it re-runs the check', async () => {
    setOnline(false)
    offlineFailure()
    const { IdentityCheckError, RouteErrorFallback } = await freshModules()

    const router = mirrorRouter(await getBeforeLoad(), IdentityCheckError, RouteErrorFallback)
    await router.run()
    expect(router.state()).toBe('errored')
    expect(screen.getByRole('button', { name: 'Retry' })).toBeTruthy()

    // The person clicks Retry (the second way), the connection is back.
    setOnline(true)
    mockValidateToken.mockResolvedValue({ username: 'dana' })
    const before = mockValidateToken.mock.calls.length
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await vi.advanceTimersByTimeAsync(5_000)
    expect(mockValidateToken.mock.calls.length, 'Retry asked the server again').toBeGreaterThan(before)
    expect(router.state(), 'the app loaded after the click').toBe('loaded')
  }, 120_000)
})
