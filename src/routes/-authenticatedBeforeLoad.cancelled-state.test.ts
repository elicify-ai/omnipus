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

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const STATE_URL = '/api/v1/state'

function fetchRejectingAtState(makeRejection: () => Promise<never>): void {
  vi.stubGlobal('fetch', vi.fn(async (url: string | URL) => {
    if (String(url) === STATE_URL) return makeRejection()
    throw new Error(`Unexpected request: ${String(url)}`)
  }))
}

describe('authenticatedBeforeLoad — a cancelled state fetch is not logged (#1604 follow-up)', () => {
  let consoleError: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    vi.resetModules()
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

  // Boots the request layer like the app does — at page load, long before any
  // unload — so http.ts's pagehide listener exists before a test dispatches
  // the event. The guard's own import('@/lib/api') resolves to this same
  // module world (resetModules ran in beforeEach).
  async function bootRequestLayer(): Promise<void> {
    await import('@/lib/api')
  }

  async function runBeforeLoad(): Promise<unknown> {
    const route = await import('./_app')
    const beforeLoad = (route.Route as unknown as {
      options: { beforeLoad?: (context: { location: { href: string } }) => Promise<void> }
    }).options.beforeLoad
    if (!beforeLoad) throw new Error('Missing real beforeLoad on _app route')
    return await beforeLoad({ location: { href: '/workspaces/ws-9/chat' } }).then(
      () => undefined,
      (error: unknown) => error,
    )
  }

  it('a pagehide-cancelled state fetch logs no error and the guard still redirects to /login', async () => {
    await bootRequestLayer()
    fetchRejectingAtState(async () => {
      throw new TypeError('Failed to fetch')
    })
    // The page starts unloading while the state fetch is in flight.
    window.dispatchEvent(new Event('pagehide'))

    const outcome = await runBeforeLoad()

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
})
