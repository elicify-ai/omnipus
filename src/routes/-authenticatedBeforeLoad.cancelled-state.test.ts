// #1604 follow-up (CA ruling 2026-12-18, terminal-outcome.spec.ts:44): a state
// fetch the page itself cancels (unloading/reloading, or the caller's abort)
// must not be logged as "[app] Failed to fetch app state" — that false error
// is a console error the e2e console gate counts. A real network failure is
// still logged, exactly as before.
//
// Oracle (from the ruling, not from the implementation):
//   - cancelled/aborted -> no console.error, guard still continues (redirect)
//   - real network failure -> console.error('[app] Failed to fetch app state:')
// Only fetch is replaced; the guard, the redirect and the auth store are real
// (same network-only seam as -authenticatedBeforeLoad.real.test.ts).
//
// Fix round 1: the cancel label belongs to the request, not to the page, so a
// cancelled request must genuinely be IN FLIGHT when pagehide fires, and the
// restore row's pagehide/pageshow/failure steps must all run in the SAME
// module world as the request it judges.
//
// Deterministic execution (fix round 1, F4): the real route tree is imported
// ONCE per file in beforeAll, not inside a test body. Importing it per row
// cost 25–31s of module-graph evaluation per module world on this pod (five
// pristine-head runs: signin-followup-fix1-logs/f4-pristine-run*.log — rows
// 1–2 hit the 30s testTimeout, and a timed-out row left its beforeLoad
// continuation running into the NEXT row's console spy, so the control row
// saw three "[app] Failed to fetch app state" calls instead of one). Hoisted,
// the import runs once under the 60s hookTimeout (vite.config.ts), rows
// finish in milliseconds, and no pending work survives a row.

import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const STATE_URL = '/api/v1/state'

function fetchRejectingAtState(makeRejection: () => Promise<never>): void {
  vi.stubGlobal('fetch', vi.fn(async (url: string | URL) => {
    if (String(url) === STATE_URL) return makeRejection()
    throw new Error(`Unexpected request: ${String(url)}`)
  }))
}

// A fetch the browser still holds open on the state endpoint: the guard's
// request is genuinely in flight until the test rejects it.
function fetchHoldingState(): { rejectState: (cause: unknown) => void; stateCalls: () => number } {
  let rejectState!: (cause: unknown) => void
  let stateCalls = 0
  vi.stubGlobal('fetch', vi.fn((url: string | URL) => {
    if (String(url) === STATE_URL) {
      stateCalls++
      return new Promise<Response>((_resolve, reject) => {
        rejectState = reject
      })
    }
    return Promise.reject(new Error(`Unexpected request: ${String(url)}`))
  }))
  return {
    rejectState: (cause: unknown) => rejectState(cause),
    stateCalls: () => stateCalls,
  }
}

describe('authenticatedBeforeLoad — a cancelled state fetch is not logged (#1604 follow-up)', () => {
  let consoleError: ReturnType<typeof vi.spyOn>

  // One module world for the whole file, booted like the app does — the
  // request layer (http.ts's pagehide listener) and the real route tree, once,
  // in a hook. See the header note for why this is per-FILE and not per-row.
  let beforeLoad: (context: { location: { href: string } }) => Promise<void>
  beforeAll(async () => {
    await import('@/lib/api')
    const route = await import('./_app')
    const wired = (route.Route as unknown as {
      options: { beforeLoad?: (context: { location: { href: string } }) => Promise<void> }
    }).options.beforeLoad
    if (!wired) throw new Error('Missing real beforeLoad on _app route')
    beforeLoad = wired
  })

  // No vi.resetModules per row (fix round 1, F4): every row here exercises
  // only the fetch-failure path, where no module state can leak a verdict.
  // authenticatedBeforeLoad's identityRecorded flips only after a SUCCESSFUL
  // signed-in check — unreachable when fetchAppState throws, which it does in
  // every row. http.ts's unload state is a per-request generation since the
  // F1 fix (a pagehide dispatched in one row cannot relabel a later row's
  // request). Storage is cleared below and the console spy is fresh per row.
  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
    window.location.hash = '#/'
    consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    consoleError.mockRestore()
    localStorage.clear()
    sessionStorage.clear()
  })

  async function runBeforeLoad(): Promise<unknown> {
    if (!beforeLoad) throw new Error('Route tree not booted by beforeAll')
    return await beforeLoad({ location: { href: '/workspaces/ws-9/chat' } }).then(
      () => undefined,
      (error: unknown) => error,
    )
  }

  it('a pagehide-cancelled state fetch logs no error and the guard still redirects to /login', async () => {
    const state = fetchHoldingState()
    const pending = runBeforeLoad()
    // The state fetch must be genuinely IN FLIGHT before the page starts
    // going away (fix round 1 — the previous setup dispatched pagehide before
    // the request existed, so it never exercised the in-flight case). It
    // normally fires within milliseconds; the budget only matters while the
    // module graph is still evaluating on a cold run.
    await vi.waitFor(() => expect(state.stateCalls()).toBeGreaterThanOrEqual(1), { timeout: 60_000 })
    // The page starts unloading while the state fetch is in flight.
    window.dispatchEvent(new Event('pagehide'))
    state.rejectState(new TypeError('Failed to fetch'))

    const outcome = await pending

    expect(consoleError, 'no false "Failed to fetch app state" error for a cancel').not.toHaveBeenCalled()
    expect(outcome, 'the cancel is not swallowed: the guard continues without state').toMatchObject({
      status: 307,
      options: { to: '/login' },
    })
  })

  it('a caller-aborted state fetch logs no error either', async () => {
    fetchRejectingAtState(async () => {
      throw new DOMException('The operation was aborted.', 'AbortError')
    })

    const outcome = await runBeforeLoad()

    expect(consoleError).not.toHaveBeenCalled()
    expect(outcome).toMatchObject({ status: 307, options: { to: '/login' } })
  })

  it('a real network failure is still logged as "[app] Failed to fetch app state" (control, unchanged behaviour)', async () => {
    fetchRejectingAtState(async () => {
      throw new TypeError('Failed to fetch')
    })

    const outcome = await runBeforeLoad()

    expect(consoleError, 'a real network failure keeps its error log').toHaveBeenCalledTimes(1)
    expect(consoleError.mock.calls[0]?.[0]).toBe('[app] Failed to fetch app state:')
    expect(outcome).toMatchObject({ status: 307, options: { to: '/login' } })
  })

  it('a NEW genuine state-fetch failure after a persisted pagehide + pageshow restore is still logged exactly once (fix round 1)', async () => {
    // One module world for the whole row: the page went into the back/forward
    // cache (persisted pagehide) and was restored (persisted pageshow) BEFORE
    // the guard's own request started — so nothing cancelled THIS request,
    // and its genuine failure must keep the diagnostic exactly as on a fresh
    // page.
    window.dispatchEvent(Object.assign(new Event('pagehide'), { persisted: true }))
    window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true }))
    fetchRejectingAtState(async () => {
      throw new TypeError('Failed to fetch')
    })

    const outcome = await runBeforeLoad()

    expect(consoleError, 'a real post-restore outage keeps its diagnostic').toHaveBeenCalledTimes(1)
    expect(consoleError.mock.calls[0]?.[0]).toBe('[app] Failed to fetch app state:')
    expect(outcome).toMatchObject({ status: 307, options: { to: '/login' } })
  })
})
