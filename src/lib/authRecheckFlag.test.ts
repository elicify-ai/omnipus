/**
 * authRecheckFlag.test.ts — signed-in-browsers-spec.md, RED (compile-level).
 *
 * Test Plan order 30, FR-097(b): while handleAuthError waits for its validity
 * recheck the app is in a bounded "checking sign-in" state — "a second flag
 * beside isForceLoggingOut, set before the recheck starts and cleared when it
 * ends", which the same error components (RouteErrorFallback,
 * WorkspaceTabContainer, AgentProfile, QueryErrorState) show as their loading
 * presentation instead of an error.
 *
 * RED on release: authLogout.ts has no such flag beside isForceLoggingOut —
 * this file fails to compile, and that failure IS the missing behaviour,
 * named by the import below. At GREEN the flag exists and these tests pin
 * its lifecycle: true while the recheck is in flight, false before and
 * after, cleared even when the recheck ends at its 5-second limit.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { ApiError } from '@/lib/api-error'
import { handleAuthError } from '@/lib/queryClient'
// FR-097(b): the second flag beside isForceLoggingOut. The named export is
// the contract; on release this line is the compile failure.
import { isCheckingSignIn } from '@/lib/authLogout'

const behavior: { kind: 'ok' | 'hang' } = { kind: 'ok' }

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    validateToken: vi.fn(async () => {
      if (behavior.kind === 'hang') return new Promise<unknown>(() => {})
      return { username: 'recheck-flag-tester' }
    }),
  }
})

beforeEach(() => {
  vi.useFakeTimers()
  window.location.hash = ''
  behavior.kind = 'ok'
})

afterEach(() => {
  vi.advanceTimersByTime(2_000)
  vi.useRealTimers()
})

describe('FR-097(b) — the bounded "checking sign-in" state', () => {
  it('before any recheck the flag is false', () => {
    expect(isCheckingSignIn()).toBe(false)
  })

  it('true while the recheck is in flight, false once it ends', async () => {
    behavior.kind = 'hang'
    const pending = handleAuthError(new ApiError(401, 'session rejected'))
    await vi.advanceTimersByTimeAsync(0)
    expect(isCheckingSignIn(), 'the flag is set before the recheck starts').toBe(true)
    await vi.advanceTimersByTimeAsync(5_000) // the 5-second limit ends the recheck
    await pending
    expect(isCheckingSignIn(), 'the flag clears when the recheck ends (limit included)').toBe(false)
    expect(window.location.hash).not.toBe('#/login')
  })

  it('cleared after an ok verdict too', async () => {
    const pending = handleAuthError(new ApiError(401, 'session rejected'))
    await pending
    expect(isCheckingSignIn()).toBe(false)
    expect(window.location.hash).not.toBe('#/login')
  })
})
