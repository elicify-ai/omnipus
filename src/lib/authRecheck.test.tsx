/**
 * authRecheck.test.ts — Settings #1519 lane C, signed-in browsers #1096.
 *
 * Test Implementation Order row 30: "A 401 under recheck paints no error
 * before sign-in" — FR-097, through the REAL `queryClient.handleAuthError`
 * and the REAL `QueryErrorState`: the five recheck outcomes (held,
 * unauthorized, valid, transient, the 5-second limit) and the loading
 * presentation the error surfaces show while the recheck runs (window (b)).
 *
 * Oracles (spec, never code):
 *   - While the validity recheck runs, the app is in a bounded "checking
 *     sign-in" state: QueryErrorState shows its loading presentation, not
 *     the error.
 *   - Only an `unauthorized` verdict signs out (forceLogout, once); `ok`
 *     and `transient` leave the query's own error to show, as today.
 *   - The recheck gets a 5-second limit; at the limit it counts as
 *     `transient` (no sign-out, the error shows).
 *   - A forced sign-out paints no error: after an unauthorized verdict the
 *     error message never appears.
 *
 * Mock boundary: `@/routes/authValidation` (the recheck's own seam —
 * checkTokenValidity/resetTokenValidationCache) and the `forceLogout`
 * observability slice of `@/lib/authLogout`. Everything else is real:
 * handleAuthError, the 5-second race, and QueryErrorState's
 * useSignInCheckPending-driven presentation (the real flag passes through
 * the partial mock).
 *
 * RED today: the base authLogout has no setSignInCheckPending /
 * isSignInCheckPending — every row fails at its gate naming FR-097.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'

const mockCheckTokenValidity = vi.fn<() => Promise<'ok' | 'unauthorized' | 'transient'>>()
const mockResetTokenValidationCache = vi.fn()
const mockForceLogout = vi.fn()
// forceLogout's own guard (authLogout.ts) debounces the teardown: repeated
// dispatches land as one sign-out. The double mirrors that documented seam
// contract, so the rows count SIGN-OUTS, not raw dispatches through a
// guard-stripped double (queryClient fires it from the recheck AND from
// handleAuthError's verdict branch; the real guard absorbs the second).
// The guard reads the mock's own call list — mock-prefixed, so vitest hoists
// it with vi.mock; beforeEach's mockReset reopens the guard per row.

vi.mock('@/routes/authValidation', () => ({
  checkTokenValidity: () => mockCheckTokenValidity(),
  resetTokenValidationCache: () => mockResetTokenValidationCache(),
}))

// Partial mock: the real flag machinery (setSignInCheckPending /
// useSignInCheckPending) stays real so QueryErrorState's window-(b)
// presentation is driven through the real subscription path. The forceLogout
// double also reproduces the real function's observable post-condition —
// isForceLoggingOut() on — so QueryErrorState's window-(a) gate sees the
// sign-out and the "no error page in between" assertion tests the SPEC's
// coupling, not the mock's blindness; the real redirect/storage teardown
// stays mocked out.
vi.mock('@/lib/authLogout', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/authLogout')>()
  return {
    ...actual,
    forceLogout: (...args: unknown[]) => {
      if (mockForceLogout.mock.calls.length > 0) return
      mockForceLogout(...args)
    },
    isForceLoggingOut: () => mockForceLogout.mock.calls.length > 0,
  }
})

import { handleAuthError } from '@/lib/queryClient'
import { QueryErrorState } from '@/components/shared/QueryErrorState'
import { ApiError } from '@/lib/api-error'

/**
 * A 401 that carries no planted-cookie marker: a plain resource refusal.
 * A REAL ApiError — handleAuthError rechecks only `err instanceof ApiError`
 * with status 401; any stand-in would be ignored outright.
 */
// ApiError.fromResponse is async (api-error.ts): await it, or handleAuthError
// receives a Promise, fails its `instanceof ApiError` check and never rechecks.
async function plain401(): Promise<ApiError> {
  return await ApiError.fromResponse(
    new Response(JSON.stringify({ error: 'authentication required' }), {
      status: 401,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
}

/**
 * Deferred lets a row hold the recheck at a known point and release it with
 * a verdict; a row that never releases drives the 5-second limit.
 */
function deferred() {
  let resolve!: (v: 'ok' | 'unauthorized' | 'transient') => void
  const promise = new Promise<'ok' | 'unauthorized' | 'transient'>((r) => {
    resolve = r
  })
  mockCheckTokenValidity.mockReturnValue(promise)
  return { resolve }
}

async function authReady() {
  const auth = await import('@/lib/authLogout')
  expect(
    typeof auth.setSignInCheckPending,
    'BLOCKED RED (FR-097 window b): setSignInCheckPending not implemented on this base',
  ).toBe('function')
  expect(
    typeof auth.isSignInCheckPending,
    'BLOCKED RED (FR-097 window b): isSignInCheckPending not implemented on this base',
  ).toBe('function')
  return auth
}

const MESSAGE = 'The workspace list could not be loaded.'

beforeEach(() => {
  // No vi.resetModules here: the static imports of queryClient and
  // QueryErrorState must share one module registry with the dynamic
  // authLogout handle below, or the pending flag would live in two places.
  mockCheckTokenValidity.mockReset()
  mockResetTokenValidationCache.mockReset()
  mockForceLogout.mockReset()
  mockCheckTokenValidity.mockResolvedValue('ok')
  // The planted-cookie recheck dedup key must not leak between rows.
  window.sessionStorage.clear()
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('A 401 under recheck paints no error before sign-in (FR-097 window b)', () => {
  it('held: while the recheck runs, the surface shows its loading presentation and signs nobody out', async () => {
    const auth = await authReady()
    const d = deferred()
    const pending = handleAuthError(await plain401())
    expect(auth.isSignInCheckPending(), 'the bounded checking-sign-in state is on').toBe(true)
    render(<QueryErrorState message={MESSAGE} testId="ws" />)
    expect(
      screen.queryByTestId('ws-checking'),
      'the loading presentation replaces the error while the recheck runs',
    ).not.toBeNull()
    expect(screen.queryByText(MESSAGE), 'no error text paints during the window').toBeNull()
    expect(mockForceLogout, 'holding signs nobody out').not.toHaveBeenCalled()

    d.resolve('ok')
    await pending
    expect(auth.isSignInCheckPending(), 'the state clears when the recheck ends').toBe(false)
  })

  it('unauthorized: forceLogout fires once and the error message never paints', async () => {
    const auth = await authReady()
    const d = deferred()
    const pending = handleAuthError(await plain401())
    expect(auth.isSignInCheckPending()).toBe(true)
    render(<QueryErrorState message={MESSAGE} testId="ws" />)
    expect(screen.queryByTestId('ws-checking')).not.toBeNull()

    d.resolve('unauthorized')
    await pending
    expect(mockForceLogout, 'only an unauthorized verdict signs out').toHaveBeenCalledTimes(1)
    expect(auth.isSignInCheckPending(), 'the flag cleared after the recheck ended').toBe(false)
    expect(screen.queryByTestId('ws-checking')).toBeNull()
    expect(
      screen.queryByText(MESSAGE),
      'FR-097: straight to the sign-in screen — no error page rendered in between',
    ).toBeNull()
  })

  it("valid (ok): nobody signs out and the query's own error shows", async () => {
    const auth = await authReady()
    const d = deferred()
    const pending = handleAuthError(await plain401())
    d.resolve('ok')
    await pending
    expect(mockForceLogout).not.toHaveBeenCalled()
    render(<QueryErrorState message={MESSAGE} testId="ws" />)
    expect(screen.queryByText(MESSAGE), 'as today: the resource error is left to show').not.toBeNull()
  })

  it('transient: nobody signs out and the error shows', async () => {
    const auth = await authReady()
    const d = deferred()
    const pending = handleAuthError(await plain401())
    d.resolve('transient')
    await pending
    expect(mockForceLogout).not.toHaveBeenCalled()
    render(<QueryErrorState message={MESSAGE} testId="ws" />)
    expect(screen.queryByText(MESSAGE)).not.toBeNull()
  })

  it('the 5-second limit counts as transient: no sign-out, the error shows', async () => {
    vi.useFakeTimers()
    const auth = await authReady()
    mockCheckTokenValidity.mockReturnValue(new Promise(() => {})) // never answers
    const pending = handleAuthError(await plain401())
    expect(auth.isSignInCheckPending(), 'pending while the recheck waits').toBe(true)
    await vi.advanceTimersByTimeAsync(5_000) // the FR-097 recheck limit
    await pending
    expect(mockForceLogout, 'the limit counts as transient, not unauthorized').not.toHaveBeenCalled()
    expect(auth.isSignInCheckPending(), 'the state cleared at the limit').toBe(false)
    render(<QueryErrorState message={MESSAGE} testId="ws" />)
    expect(screen.queryByText(MESSAGE)).not.toBeNull()
  })

  it('a second 401 during the recheck coalesces into the one recheck and one verdict', async () => {
    const auth = await authReady()
    const d = deferred()
    const first = handleAuthError(await plain401())
    const second = handleAuthError(await plain401())
    expect(mockCheckTokenValidity, 'no stampede of validity checks').toHaveBeenCalledTimes(1)
    d.resolve('unauthorized')
    await Promise.all([first, second])
    expect(mockForceLogout, 'one sign-out for the coalesced recheck').toHaveBeenCalledTimes(1)
  })
})
