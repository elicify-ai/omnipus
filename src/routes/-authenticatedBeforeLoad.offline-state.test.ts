// #1604 follow-up (CA ruling 2026-12-18 13:20Z, terminal-outcome.spec.ts:44,
// hosted run: "[app] Failed to fetch app state: ApiError: Network unavailable"):
// when the browser itself reports it is offline, a failed app-state fetch is
// EXPECTED, so the guard logs it as a warning, not as an error. With the
// browser online the same failure stays a console.error, exactly as before.
//
// Oracle (from the ruling, not from the implementation):
//   - navigator.onLine === false -> console.warn('[app] Failed to fetch app state:', …),
//     console.error NOT called with that text
//   - navigator.onLine === true  -> console.error('[app] Failed to fetch app state:', …),
//     console.warn NOT called with that text
// In both cases the guard still continues without state (redirect to /login).
// Only fetch and the navigator.onLine reading are replaced; the guard, the
// request layer and the auth store are real.

import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

const STATE_URL = '/api/v1/state'
const LOG_PREFIX = '[app] Failed to fetch app state:'

function stateFetchFailsWithNetworkError(): void {
  vi.stubGlobal('fetch', vi.fn(async (url: string | URL) => {
    if (String(url) === STATE_URL) throw new TypeError('Failed to fetch')
    throw new Error(`Unexpected request: ${String(url)}`)
  }))
}

function loggedWithPrefix(spy: ReturnType<typeof vi.spyOn>): number {
  return spy.mock.calls.filter((call: unknown[]) => call[0] === LOG_PREFIX).length
}

describe('authenticatedBeforeLoad — offline state-fetch failure is a warning (#1604 follow-up)', () => {
  let consoleError: ReturnType<typeof vi.spyOn>
  let consoleWarn: ReturnType<typeof vi.spyOn>
  let onLine: ReturnType<typeof vi.spyOn>
  let guard: (context: { location: { href: string } }) => Promise<void>

  beforeAll(async () => {
    await import('@/lib/api')
    guard = (await import('./-authenticatedBeforeLoad')).authenticatedBeforeLoad
  })

  beforeEach(() => {
    localStorage.clear()
    sessionStorage.clear()
    window.location.hash = '#/'
    consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    consoleWarn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    onLine = vi.spyOn(window.navigator, 'onLine', 'get')
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    onLine.mockRestore()
    consoleError.mockRestore()
    consoleWarn.mockRestore()
    localStorage.clear()
    sessionStorage.clear()
  })

  async function run(): Promise<unknown> {
    return await guard({ location: { href: '/workspaces/ws-9/chat' } }).then(
      () => undefined,
      (error: unknown) => error,
    )
  }

  it('browser offline: the failed state fetch is a warning and logs no error', async () => {
    onLine.mockReturnValue(false)
    stateFetchFailsWithNetworkError()

    const outcome = await run()

    expect(loggedWithPrefix(consoleWarn), 'offline failure is warned about once').toBe(1)
    expect(loggedWithPrefix(consoleError), 'offline failure is not an error').toBe(0)
    expect(outcome, 'the guard still continues without state').toMatchObject({ status: 307, options: { to: '/login' } })
  })

  it('browser online: the same failure is still an error and not a warning (control)', async () => {
    onLine.mockReturnValue(true)
    stateFetchFailsWithNetworkError()

    const outcome = await run()

    expect(loggedWithPrefix(consoleError), 'online failure is an error once').toBe(1)
    expect(loggedWithPrefix(consoleWarn), 'online failure is not downgraded to a warning').toBe(0)
    expect(outcome).toMatchObject({ status: 307, options: { to: '/login' } })
  })

  it('online, after an earlier page hide: a genuine later failure is still an error (the per-request counter, CA 13:23Z)', async () => {
    // The page was hidden and restored earlier; no request was in flight at
    // that time. A state fetch that STARTS afterwards and fails for a real
    // network reason is not a cancel and must stay a console.error.
    window.dispatchEvent(new Event('pagehide'))
    window.dispatchEvent(new Event('pageshow'))
    onLine.mockReturnValue(true)
    stateFetchFailsWithNetworkError()

    const outcome = await run()

    expect(loggedWithPrefix(consoleError), 'a request started after the page hide is judged on its own').toBe(1)
    expect(loggedWithPrefix(consoleWarn)).toBe(0)
    expect(outcome).toMatchObject({ status: 307, options: { to: '/login' } })
  })
})
