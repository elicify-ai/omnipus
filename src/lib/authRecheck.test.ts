/**
 * authRecheck.test.ts — signed-in-browsers-spec.md, RED.
 *
 * Test Plan order 30 (FR-097(b): the bounded validity recheck behind
 * queryClient.ts::handleAuthError). The recheck itself and its verdicts exist
 * (routes/authValidation.ts); what this package adds is the BOUND: the
 * recheck gets a 5-second limit, at the limit it counts as 'transient', only
 * 'unauthorized' signs out, and 'ok'/'transient' leave the query's own error.
 *
 * The bounded "checking sign-in" state flag (the second flag beside
 * isForceLoggingOut) is a separate file — authRecheckFlag.test.ts — because
 * the flag does not exist on release and its import is the compile-level RED.
 *
 * RED on release: the recheck has no 5-second limit, so the limit row's
 * promise is still pending at the limit — the failure names FR-097(b). The
 * verdict rows pin behaviour that must stay.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { ApiError } from '@/lib/api-error'
import { handleAuthError } from '@/lib/queryClient'
import { isForceLoggingOut } from '@/lib/authLogout'

type Behavior = 'ok' | 'unauthorized' | 'transient' | 'planted' | 'hang'
const behavior: { kind: Behavior } = { kind: 'ok' }

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    validateToken: vi.fn(async () => {
      switch (behavior.kind) {
        case 'ok':
          return { username: 'recheck-tester' }
        case 'unauthorized':
          throw new ApiError(401, 'invalid session')
        case 'transient':
          throw new ApiError(500, 'validate endpoint down')
        case 'planted':
          throw new ApiError(401, 'planted cookie cleared', { code: 'planted_cookie_cleared' })
        case 'hang':
          return new Promise<unknown>(() => {}) // never answers
      }
    }),
  }
})

beforeEach(() => {
  vi.useFakeTimers()
  window.location.hash = ''
  behavior.kind = 'ok'
})

afterEach(() => {
  // forceLogout's 2-second debounce flag reset (authLogout.ts).
  vi.advanceTimersByTime(2_000)
  vi.useRealTimers()
})

const authError = () => new ApiError(401, 'session rejected')

describe('FR-097(b) — the bounded validity recheck', () => {
  it('unauthorized: a confirmed 401 verdict signs out (existing behaviour, unchanged)', async () => {
    behavior.kind = 'unauthorized'
    await handleAuthError(authError())
    expect(window.location.hash).toBe('#/login')
  })

  it('ok: a valid verdict leaves the query error alone (no sign-out)', async () => {
    behavior.kind = 'ok'
    await handleAuthError(authError())
    expect(window.location.hash).not.toBe('#/login')
    expect(isForceLoggingOut()).toBe(false)
  })

  it('transient: a 5xx verdict keeps the session', async () => {
    behavior.kind = 'transient'
    await handleAuthError(authError())
    expect(window.location.hash).not.toBe('#/login')
  })

  it('a planted-cookie 401 stays inconclusive (no sign-out, ADR-094 FR-015 unchanged)', async () => {
    behavior.kind = 'planted'
    await handleAuthError(authError())
    expect(window.location.hash).not.toBe('#/login')
  })

  it('the recheck gives up after 5 seconds and counts as transient (FR-097(b) bound)', async () => {
    behavior.kind = 'hang'
    let settled = false
    const done = handleAuthError(authError()).finally(() => {
      settled = true
    })
    await vi.advanceTimersByTimeAsync(5_000)
    expect(settled, 'FR-097(b): the recheck must end at its 5-second limit').toBe(true)
    await done
    expect(window.location.hash).not.toBe('#/login')
    expect(isForceLoggingOut()).toBe(false)
  })

  it('non-401 errors never reach the recheck at all', async () => {
    behavior.kind = 'unauthorized' // would sign out if consulted
    await handleAuthError(new ApiError(500, 'not an auth error'))
    expect(window.location.hash).not.toBe('#/login')
    await handleAuthError(new Error('plain error'))
    expect(window.location.hash).not.toBe('#/login')
  })
})
