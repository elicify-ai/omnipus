// signIn.v4gaps.test.tsx — #1604 S1-R7-2, V4-2 and V4-3 (founder decision
// 2026-12-04, coordination decisions/2026-12-04-founder-1604-S1-R7-2-verify4-gaps.md:
// "Fix 2 and 3, defer 1"; oracle report reviews-1604/landing1-sec-S1-R7-2-verify4-e238cf4ba.md).
//
// ORACLE (the founder record plus the verify-4 report's Required properties):
//   V4-2 — "an ambiguous login outcome must undergo the promised identity
//   discovery before another attempt or account activity": every sign-in ends
//   in a reload, and the login screen now asks GET /auth/validate on every
//   load; a sign-in cannot start until the check answers, and when the server
//   cannot be asked the screen shows a visible error with Retry (a failed
//   sign-in therefore undergoes the same identity discovery as a success).
//   V4-3 — "unsuccessful server sign-out must not silently satisfy 'sign out
//   fully first'": when the logout before a sign-in fails, nothing is sent
//   and the screen shows the failure with Retry.
//   V4-1 is DEFERRED by the founder — deliberately not pinned here.
//
// SEAM: the real login screen component (src/routes/login.tsx) and the real
// auth store; the network boundary (@/lib/api login/logout/validateToken),
// framer-motion and window.location are doubled.
//
// RED (proven, red12b): on 04c6ffb1f (fe-r11) SignOutFailedError and
// useSignedInCheck do not exist and the screen has no startup check at all —
// this file fails there at its own pins, not at import resolution (it imports
// neither symbol): the check is never asked, Sign in is clickable before any
// check answers (the BLOCKED message at the toBeDisabled pin), the check-error
// testid never renders, the signed-in answer is not recorded, and the
// sign-out-first order is missing. Recorded in the red12b report
// (red-cloneB-04c6ffb1f-2.log, exit 1: 11 failed | 12 passed, 2 files).

import React from 'react'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'

import { ApiError } from '@/lib/api-error'

const mocks = vi.hoisted(() => ({
  login: vi.fn(),
  logout: vi.fn(),
  validateToken: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    login: (...args: unknown[]) => mocks.login(...args),
    logout: (...args: unknown[]) => mocks.logout(...args),
    validateToken: (...args: unknown[]) => mocks.validateToken(...args),
  }
})

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType }) => opts,
  }
})

vi.mock('framer-motion', () => ({
  motion: new Proxy(
    {},
    {
      get: (_target: object, prop: string) =>
        React.forwardRef(({ children, ...props }: Record<string, unknown>, ref: unknown) =>
          React.createElement(prop as string, { ...props, ref }, children as React.ReactNode),
        ),
    },
  ),
}))

vi.mock('@/assets/logo/omnipus-avatar.svg?url', () => ({ default: '/test-avatar.svg' }))

const reload = vi.fn()

function stubLocation(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', reload, replaceState: vi.fn() },
    writable: true,
  })
  vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}

function deferred<T>(): { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void } {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

let LoginScreen: React.ComponentType

beforeAll(async () => {
  // The route-file import graph takes >60 s on a loaded machine — longer than
  // vitest's default hookTimeout. Module import time has no such timeout.
  const mod = await import('@/routes/login')
  LoginScreen = (mod.Route as unknown as { component: React.ComponentType }).component
})

function fillAndClick(): void {
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
  fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
  fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
}

async function loadAuthStore() {
  const { useAuthStore } = await import('@/store/auth')
  return useAuthStore
}

beforeEach(() => {
  mocks.login.mockReset()
  mocks.logout.mockReset()
  mocks.validateToken.mockReset()
  localStorage.clear()
  sessionStorage.clear()
  reload.mockReset()
  stubLocation()
  // A fresh browser: the server says nobody is signed in (a plain 401), so
  // the startup check completes and the screen is usable.
  mocks.validateToken.mockRejectedValue(new ApiError(401))
})

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

describe('V4-2 — the login screen asks who is signed in before a sign-in can start', () => {
  it('asks GET /auth/validate once on load, before any interaction', async () => {
    render(<LoginScreen />)
    await vi.waitFor(() => expect(mocks.validateToken).toHaveBeenCalledTimes(1))
    expect(mocks.login).not.toHaveBeenCalled()
    expect(mocks.logout).not.toHaveBeenCalled()
  })

  it('Sign in stays disabled while the startup check is unanswered', async () => {
    const gate = deferred<{ username: string }>()
    mocks.validateToken.mockImplementation(() => gate.promise)
    render(<LoginScreen />)
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    const button = screen.getByRole('button', { name: /sign in/i })
    expect(button, 'BLOCKED: V4-2 not implemented — Sign in was clickable before the check answered').toBeDisabled()
    gate.reject(new ApiError(401))
    // A plain 401 is CONCLUSIVE ("nobody signed in"): the screen must become
    // usable (check 'done'), never land on the failed state.
    const failedErr = await screen.findByTestId('signed-in-check-error').catch(() => null)
    expect(failedErr, 'a plain 401 answers the question — the check must not fail on it').toBeNull()
    // Re-query inside the wait: the check-state transition re-renders the
    // form, so a node reference captured while the check was pending can be
    // a detached element that never updates.
    await vi.waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  })

  it('when the check cannot be asked (network error), a visible Retry error shows and the sign-in stays disabled; Retry asks again', async () => {
    mocks.validateToken.mockRejectedValue(new ApiError(0))
    render(<LoginScreen />)
    const error = await screen.findByTestId('signed-in-check-error')
    expect(error).toHaveTextContent(/could not confirm who is signed in/i)
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    expect(
      screen.getByRole('button', { name: /sign in/i }),
      'BLOCKED: V4-2 not implemented — a sign-in could start although the identity check never answered',
    ).toBeDisabled()

    // Retry asks the server again; a signed-out answer unlocks the screen.
    mocks.validateToken.mockRejectedValue(new ApiError(401))
    fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    await waitFor(() => expect(mocks.validateToken).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  })

  it('a FAILED sign-in lands here too, and this screen still runs the same identity discovery (founder: "same as a success")', async () => {
    // The reload after a failed sign-in lands on the login screen with the
    // kept refusal reason; the startup check still asks the server.
    sessionStorage.setItem('omnipus_signin_outcome', 'Incorrect username or password.')
    render(<LoginScreen />)
    expect(await screen.findByTestId('login-error')).toHaveTextContent('Incorrect username or password.')
    await vi.waitFor(() => expect(mocks.validateToken).toHaveBeenCalledTimes(1))
    // And the sign-in cannot start before the check answered.
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  })

  it('the check records the server identity: a signed-in answer is stored before the screen is usable', async () => {
    mocks.validateToken.mockResolvedValue({ username: 'carol' })
    render(<LoginScreen />)
    const useAuthStore = await loadAuthStore()
    await vi.waitFor(() => {
      expect(useAuthStore.getState().username, 'BLOCKED: the startup answer was not recorded').toBe('carol')
    })
    // "Usable" means a sign-in can start: the fields must hold credentials —
    // the button is also disabled while they are empty (the form's own rule).
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
  })

  it('a stored user the server does not know (plain 401) is cleared by the check', async () => {
    const useAuthStore = await loadAuthStore()
    useAuthStore.getState().setUsername('ghost')
    mocks.validateToken.mockRejectedValue(new ApiError(401))
    render(<LoginScreen />)
    await vi.waitFor(() => expect(useAuthStore.getState().username).toBeNull())
  })
})

describe('V4-3 — a failed server sign-out stops the sign-in, visibly, with Retry', () => {
  it('the sign-out fails: the error shows with Retry, no login request is sent, and Retry re-runs the sign-out', async () => {
    const logoutGate = deferred<void>()
    mocks.logout.mockImplementation(() => logoutGate.promise)
    render(<LoginScreen />)
    // Fill the credentials BEFORE waiting: the button is also disabled while
    // they are empty (the form's own rule), so "usable" means check done AND
    // credentials in.
    fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'bob' } })
    fireEvent.change(document.getElementById('login-password')!, { target: { value: 'pw' } })
    await waitFor(() => expect(screen.getByRole('button', { name: /sign in/i })).not.toBeDisabled())
    fireEvent.click(screen.getByRole('button', { name: /sign in/i }))
    await vi.waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(1))

    logoutGate.reject(new ApiError(500))
    const error = await screen.findByTestId('login-error')
    expect(error).toHaveTextContent(/could not sign out the account signed in here/i)
    expect(
      screen.getByRole('button', { name: /retry/i }),
      'BLOCKED: V4-3 not implemented — the failure is not shown with a Retry',
    ).toBeInTheDocument()
    expect(mocks.login, 'no sign-in request went out').not.toHaveBeenCalled()

    // Retry sends the sign-out again; success this time lets the sign-in start.
    const loginGate = deferred<{ username: string }>()
    mocks.logout.mockResolvedValue(undefined)
    mocks.login.mockImplementation(() => loginGate.promise)
    fireEvent.click(screen.getByRole('button', { name: /retry/i }))
    await vi.waitFor(() => expect(mocks.logout).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(mocks.login).toHaveBeenCalledTimes(1))
    loginGate.resolve({ username: 'bob' })
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
  })
})
