import React from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api-error'

// RE-AIMED (#1604 S1-R7-2, the founder's simpler sign-in design,
// 2026-12-03/04): a sign-in no longer navigates — it signs out on the server
// first and then the PAGE RELOADS onto the return target the guard captured
// (design points 1 and 3; SP-27 full-screen panel return keeps its oracle).
const { fetchAppState, login, logout, navigate, validateToken } = vi.hoisted(() => ({
  fetchAppState: vi.fn(),
  login: vi.fn(),
  logout: vi.fn(),
  navigate: vi.fn(),
  validateToken: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (options: Record<string, unknown>) => options,
    useNavigate: () => navigate,
  }
})

vi.mock('framer-motion', () => ({
  motion: new Proxy({}, {
    get: (_target: object, element: string) =>
      React.forwardRef(({ children, ...props }: Record<string, unknown>, ref: unknown) =>
        React.createElement(element, { ...props, ref }, children as React.ReactNode),
      ),
  }),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAppState,
  login,
  logout,
  validateToken,
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/test-avatar.svg' }))
vi.mock('./authValidation', () => ({
  // Mirrors the real mapping closely enough for this screen-level pin (the
  // real mapping is pinned in -plantedCookieSessionCheck / -app-auth): the
  // validate callback runs (the guard records who is signed in through it)
  // and its plain-401 rejection maps to 'unauthorized' — the redirect that
  // carries the return capture.
  checkTokenValidity: vi.fn(async (validate: () => Promise<unknown>) => {
    try {
      await validate()
      return 'ok'
    } catch {
      return 'unauthorized'
    }
  }),
  resetTokenValidationCache: vi.fn(),
}))

// The REAL auth store: the design's sign-out-first and the startup identity
// record are store effects the suite must observe, not stub away.

// The reload that ends every sign-in (design point 3): stubbed so the suite
// can assert the reloaded-onto target instead of driving the runner.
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

import { authenticatedBeforeLoad } from './-authenticatedBeforeLoad'
import { Route as FullScreenLayoutRoute } from './_fullscreen'
import { Route as LoginRoute } from './login'

type TestRoute = {
  beforeLoad?: typeof authenticatedBeforeLoad
  component: React.ComponentType
}

describe('SP-27 full-screen panel sign-in return (re-aimed: reload onto the captured panel target)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    window.sessionStorage.clear()
    // A fresh browser page: the guard's /state hint says nobody is signed in,
    // and the validate ask is answered with a plain 401 (unauthorized — the
    // redirect to /login that captures the return target).
    fetchAppState.mockResolvedValue({ onboarding_complete: true, identity: { signed_in: false } })
    validateToken.mockRejectedValue(new ApiError(401))
    logout.mockResolvedValue(undefined)
    login.mockResolvedValue({ token: 'token', role: 'admin', username: 'dana' })
  })

  it('uses the shared guard, signs out first, and RELOADS onto the same full-screen panel', async () => {
    const layout = FullScreenLayoutRoute as unknown as TestRoute
    expect(layout.beforeLoad).toBe(authenticatedBeforeLoad)
    const target = '/panel/library?workspace=workspace-a&path=Notes%2FCurrent.md&popout=popout-a'

    await expect(layout.beforeLoad?.({ location: { href: target } })).rejects.toBeDefined()

    const Login = (LoginRoute as unknown as TestRoute).component
    render(<Login />)
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'dana' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'secret' } })
    // V4-2: the screen blocks submit until the startup identity check answers —
    // the click is only effective once Sign in is enabled again.
    await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => {
      expect(reloadMock, 'BLOCKED: the simpler design not implemented — the sign-in did not end in the reload').toHaveBeenCalled()
    })
    // The state argument production passes is window.history.state — null on
    // a fresh page — so the target is asserted from the captured call, not
    // with expect.anything() (which never matches null).
    const lastReplace = historyReplaceState.mock.calls[historyReplaceState.mock.calls.length - 1]
    expect(lastReplace?.[2], 'SP-27: the reload lands on the captured full-screen panel target').toBe(`#${target}`)
    expect(navigate, 'the sign-in decides nothing — no navigation (V3-1)').not.toHaveBeenCalled()
  })
})
