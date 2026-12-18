// -login.return.test.tsx — side-panel-shell-spec.md §12 #18 (SP-27, SC-004).
//
// RE-AIMED (#1604 S1-R7-2, founder 2026-12-03/04, the simpler sign-in
// design): a sign-in no longer navigates anywhere — it signs out on the
// server first, then the PAGE RELOADS onto the return target (design point
// 3). SP-27's requirement is unchanged: the original hash URL — workspace
// AND panel — must survive the sign-in. A signed-out visit to
// `#/workspaces/ws-9/chat?panel=calendar` must reload back there, never
// onto `/`.
//
// Oracle: §8.2 "Sign-in return (SP-27)", US-7's shared-link scenario, plus
// the simpler-design points 1 (sign-out first) and 3 (reload, no navigate).
//
// F-B2 (CHECK part B, mutation-proved): a mutant removing the '//'
// protocol-relative rejection in the return-target sanitizer
// (src/routes/-loginReturn.ts::safeAppPath) stayed green — the pack had no
// negative case. SP-27 + security: the return target must be a SAME-ORIGIN
// INTERNAL route; a hostile or self target must land on the safe default,
// never off-origin. The negatives below pin the sanitizer at unit level;
// the N1 block pins the FLOW binding through the real form.

import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'

const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType }) => opts,
    useNavigate: () => mockNavigate,
  }
})

vi.mock('framer-motion', () => ({
  motion: new Proxy({}, {
    get: (_target: object, prop: string) =>
      React.forwardRef(({ children, ...props }: Record<string, unknown>, ref: unknown) =>
        React.createElement(prop as string, { ...props, ref }, children as React.ReactNode),
      ),
  }),
  AnimatePresence: ({ children }: { children: React.ReactNode }) => children,
}))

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
vi.mock('./authValidation', () => ({
  resetTokenValidationCache: vi.fn(),
  checkTokenValidity: vi.fn().mockResolvedValue('ok'),
}))

// The REAL auth store: the design's sign-out-first and the startup identity
// record are store effects the suite must observe, not stub away.

// The reload that ends every sign-in (design point 3): stubbed so the suite
// can assert the reloaded-onto target instead of navigating the test runner.
const reloadMock = vi.fn()
let historyReplaceState: ReturnType<typeof vi.spyOn>

function stubReload(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', hash: '', reload: reloadMock, replaceState: vi.fn() },
    writable: true,
  })
  historyReplaceState = vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}
stubReload()

// Defaults that survive vi.clearAllMocks: a fresh signed-out page's startup
// check answers plain 401 (nobody signed in); the sign-out succeeds.
mockValidateToken.mockRejectedValue(new ApiError(401))
mockLogout.mockResolvedValue(undefined)

// Top-level await import (not a beforeAll hook): the route-file import graph
// takes >60 s on a loaded machine — longer than vitest's default hookTimeout,
// which killed the import as a false "Hook timed out". Module import time has
// no such timeout. vi.mock calls are hoisted above this, so mocks still apply.
let LoginComponent: React.ComponentType
{
  const mod = await import('./login')
  LoginComponent = (mod.Route as unknown as { component: React.ComponentType }).component
}

/**
 * Re-materialize the login module graph (vi.resetModules + re-import) — see
 * -login.test.tsx freshLogin. The design replaces the module at the reload
 * (which is what clears the one-sign-in-per-tab guard); every flow test here
 * completes a sign-in, so each starts in a fresh graph, exactly as the
 * reloaded page does.
 */
async function freshLogin(): Promise<void> {
  vi.resetModules()
  const mod = await import('./login')
  LoginComponent = (mod.Route as unknown as { component: React.ComponentType }).component
  // Re-seed the defaults the fresh graph classifies with instanceof (see
  // -login.test.tsx freshLogin).
  const { ApiError } = await import('@/lib/api-error')
  mockValidateToken.mockRejectedValue(new ApiError(401))
  mockLogout.mockResolvedValue(undefined)
}

async function fillAndSubmit(): Promise<void> {
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'dana' } })
  fireEvent.change(document.getElementById('login-password')!, { target: { value: 'secret' } })
  // V4-2: the screen blocks submit until the startup identity check answers —
  // the click is only effective once Sign in is enabled again.
  await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
}

describe('sign-in returns to the opened link (§12 #18, SP-27 — re-aimed: reload, not navigate)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockLogin.mockResolvedValue({ token: 'tok', role: 'admin', username: 'dana' })
    mockFetchAppState.mockResolvedValue({ onboarding_complete: true })
    window.sessionStorage.removeItem('omnipus_login_return')
    // The live hash is the return input (a signed-out visit to the deep
    // link; consumeLoginReturn's validated hash fallback covers it).
    window.location.hash = '#/workspaces/ws-9/chat?panel=calendar'
  })

  it('RE-AIMED — a sign-in signs out first, then reloads onto the linked workspace + panel, never /', async () => {
    if (!LoginComponent) throw new Error('LoginComponent not loaded')
    await freshLogin()
    const order: string[] = []
    mockLogout.mockImplementation(() => {
      order.push('logout')
      return Promise.resolve()
    })
    mockLogin.mockImplementation(() => {
      order.push('login')
      return Promise.resolve({ token: 'tok', role: 'admin', username: 'dana' })
    })
    render(<LoginComponent />)
    await fillAndSubmit()

    await waitFor(() => {
      expect(reloadMock, 'BLOCKED: the simpler design not implemented — the sign-in did not end in the reload').toHaveBeenCalled()
    })
    expect(order, 'design point 1: the sign-out happens BEFORE the login request').toEqual(['logout', 'login'])
    // The state argument production passes is window.history.state — null on
    // a fresh page — so the target is asserted from the captured call, not
    // with expect.anything() (which never matches null).
    const lastReplace = historyReplaceState.mock.calls[historyReplaceState.mock.calls.length - 1]
    expect(lastReplace?.[2], 'SP-27: the reload lands on the ORIGINAL hash URL — workspace AND panel').toBe(
      '#/workspaces/ws-9/chat?panel=calendar',
    )
    expect(mockNavigate, 'the sign-in decides nothing — no navigation (V3-1)').not.toHaveBeenCalled()
    expect(mockFetchAppState, 'the login screen no longer asks /state').not.toHaveBeenCalled()
  })
})

// --- F-B2: hostile return targets (SP-27 + security) ---
// The sanitizer module is GREEN-side; the variable-specifier dynamic import
// keeps this file compiling on both trees (a literal import of a missing
// module is a typecheck error). Absent here → every case fails BLOCKED,
// naming the missing unit — never an unexplained error.

const LOGIN_RETURN_MODULE = './-loginReturn'
let safeAppPathFn: ((raw: string) => string) | null = null
try {
  const mod = (await import(LOGIN_RETURN_MODULE)) as Record<string, unknown>
  if (typeof mod.safeAppPath === 'function') {
    safeAppPathFn = mod.safeAppPath as (raw: string) => string
  }
} catch {
  // absent on the pre-GREEN tree — the gate below states it
}

function requireSafeAppPath(): (raw: string) => string {
  if (!safeAppPathFn) {
    throw new Error(
      'BLOCKED: the SP-27 return-target sanitizer (src/routes/-loginReturn.ts::safeAppPath — the GREEN-side module named by CHECK part B finding F-B2) is not implemented on this tree — ' +
        'required by SP-27 + security: the sign-in return target must be a SAME-ORIGIN INTERNAL route; hostile targets land on the safe default, never off-origin',
    )
  }
  return safeAppPathFn
}

describe('F-B2 — return-target sanitizer rejects hostile and self targets (SP-27 + security)', () => {
  // The safe default is the app root. Property guard alongside the exact
  // value: the result must carry NONE of the hostile markers, whichever
  // form the rejection takes.
  const HOSTILE_MARKERS = [/evil\.example/, /javascript:/, /%2F%2F/i, /^\/\//, /^\\/]

  function assertInternalDefault(safe: string) {
    expect(safe).toBe('/')
    for (const marker of HOSTILE_MARKERS) expect(marker.test(safe)).toBe(false)
  }

  it('RED/BLOCKED — a protocol-relative "//evil.example" never leaves the origin (F-B2 mutant case)', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('//evil.example'))
  })

  it('RED/BLOCKED — a backslash variant "/\\evil.example" never leaves the origin', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('/\\evil.example'))
  })

  it('RED/BLOCKED — an absolute external "https://evil.example" never leaves the origin', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('https://evil.example'))
  })

  it('RED/BLOCKED — a script scheme "javascript:alert(1)" never reaches the router', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('javascript:alert(1)'))
  })

  it('RED/BLOCKED — an encoded protocol-relative "%2F%2Fevil.example" never leaves the origin', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('%2F%2Fevil.example'))
  })

  it('RED/BLOCKED — the login page itself as target cannot self-loop ("/login")', () => {
    const safe = requireSafeAppPath()
    assertInternalDefault(safe('/login'))
  })
})

// --- N1 (gate round 2): the FLOW must use the sanitizer ---
// The F-B2 block pins the sanitizer UNIT; pr-test-analyzer's N1 asks for the
// FLOW binding: sign-in from a hostile hash through the real login form.
// The hostile hash is the live input (sessionStorage is empty — cleared in
// the block's beforeEach), so GREEN's consumeLoginReturn() falls through to
// the validated hash fallback and a mutant bypassing the validation in the
// fallback navigates to the hostile target directly.
//
// STATUS: on this pre-GREEN tree sign-in lands on '/' unconditionally, so
// these cases pass here for the WRONG reason (vacuous green — documented);
// failability is proven at the GREEN head by one production mutation
// (currentHashPath returning the raw hash), reverted. At GREEN they hold
// for the right reason: the sanitizer rejected the hash.
describe('N1 — sign-in from a hostile hash reloads onto / through the real flow (SP-27 + security, re-aimed)', () => {
  beforeEach(() => {
    window.sessionStorage.removeItem('omnipus_login_return')
  })

  async function signInFromHash(hash: string): Promise<void> {
    await freshLogin()
    window.location.hash = hash
    if (!LoginComponent) throw new Error('LoginComponent not loaded')
    render(<LoginComponent />)
    await fillAndSubmit()
    await waitFor(() => {
      expect(reloadMock, 'BLOCKED: the simpler design not implemented — no reload ended the sign-in').toHaveBeenCalled()
    })
  }

  it('a protocol-relative hostile hash ("#//evil.example") reloads onto /, never off-origin', async () => {
    await signInFromHash('#//evil.example')
    const lastReplace = historyReplaceState.mock.calls[historyReplaceState.mock.calls.length - 1]
    expect(lastReplace?.[2], 'the sanitizer rejected the hash — the reload lands on the safe default').toBe('#/')
    expect(JSON.stringify(historyReplaceState.mock.calls)).not.toContain('evil.example')
    expect(mockNavigate).not.toHaveBeenCalled()
  })

  it('a backslash hostile hash ("#/\\evil.example") reloads onto /, never off-origin', async () => {
    await signInFromHash('#/\\evil.example')
    const lastReplace = historyReplaceState.mock.calls[historyReplaceState.mock.calls.length - 1]
    expect(lastReplace?.[2], 'the sanitizer rejected the hash — the reload lands on the safe default').toBe('#/')
    expect(JSON.stringify(historyReplaceState.mock.calls)).not.toContain('evil.example')
    expect(mockNavigate).not.toHaveBeenCalled()
  })
})
