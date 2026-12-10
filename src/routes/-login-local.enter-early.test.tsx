// -login-local.enter-early.test.tsx — #1604 L1: pressing Enter in the
// password field must never be silently lost, not even while the V4-2
// signed-in check is still unanswered. Mac hands-on bug on e982cf4e5: Enter
// right after typing, on a fresh page load, sent no login; clicking
// "Sign in" worked.
//
// Oracle (team-lead brief — behaviour, not code; expected values below are
// derived from it, not read off the implementation):
//   a person who types username and password and presses Enter is signed in
//   (one login request with what they typed), whether or not the page's
//   signed-in check has finished; an Enter is never silently lost; exactly
//   one login request per submit. If the signed-in check fails, the existing
//   check error is shown, not a silent no-op.
//
// RED note (one test author per feature; CHECK is a separate instance): on
// e982cf4e5 the pending-Enter tests (1 and 3) must FAIL — that is the bug —
// and the controls (2 and 4) must PASS. elicify-test-writing step 4 items
// 2–3 (see it green, mutate and confirm it dies) and the Proof-of-failability
// checklist are deferred to CHECK, as the qa-lead rules require.
//
// Enter fidelity: jsdom implements neither keydown delivery to React nor
// implicit form submission, so pressEnterInPasswordField delivers exactly
// what a browser delivers for the physical Enter: the keydown on the focused
// input, and — only when the form's default submit button is enabled (the
// HTML spec: a disabled default button blocks implicit submission) — the
// form's submit event. A fix may therefore catch the Enter with a keydown
// handler or stop disabling the submit affordance while the check runs;
// either path is exercised, and neither may lose the Enter.

import React from 'react'
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'

// --- Router mock (same proven set as -login-local.test.tsx, whose graph this shares) ---
const mockNavigate = vi.fn()
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    redirect: (opts: unknown) => {
      const err = Object.assign(new Error('redirect'), { isRedirect: true, ...(opts as object) })
      return err
    },
  }
})

// --- Framer Motion mock — strip animations so no async DOM leftovers ---
vi.mock('framer-motion', () => {
  return {
    motion: new Proxy(
      {},
      {
        get: (_target: object, prop: string) => {
          return React.forwardRef(
            ({ children, ...props }: Record<string, unknown>, ref: unknown) =>
              React.createElement(prop as string, { ...props, ref }, children as React.ReactNode)
          )
        },
      }
    ),
    AnimatePresence: ({ children }: { children: React.ReactNode }) => children,
  }
})

// --- Network boundary mock ---
// The component stays real; only the HTTP edge it talks to is mocked:
// `validateToken` is the signed-in check request (V4-2), `login` is the
// login request the oracle counts, `logout` is the sign-out that precedes
// every sign-in. signIn.ts, the auth store and the query cache stay real.
const mockLogin = vi.fn()
const mockLogout = vi.fn()
const mockValidateToken = vi.fn()
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    login: (...args: unknown[]) => mockLogin(...args),
    logout: (...args: unknown[]) => mockLogout(...args),
    validateToken: (...args: unknown[]) => mockValidateToken(...args),
  }
})

const reloadMock = vi.fn()

function stubReload(): void {
  Object.defineProperty(window, 'location', {
    value: { href: 'http://localhost/#/login', origin: 'http://localhost', reload: reloadMock, replaceState: vi.fn() },
    writable: true,
  })
  vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
}
stubReload()

/** A promise the test controls — gates the signed-in check so a test can hold the screen mid-check. No timers. */
function createDeferred<T>(): { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void } {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

// Defaults that survive vi.clearAllMocks: a fresh browser's startup check
// answers "nobody signed in" (a plain 401); the sign-out succeeds; the login
// succeeds. (Seeded per test against the fresh graph's own ApiError class —
// isApiError is instanceof-based; see freshLocal in -login-local.test.tsx.)
mockValidateToken.mockRejectedValue(new ApiError(401))
mockLogout.mockResolvedValue(undefined)
mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })

let LoginComponent: React.ComponentType | null = null
beforeAll(async () => {
  const { LoginLocal } = await import('./-login-local')
  LoginComponent = LoginLocal
})

function renderLogin() {
  if (!LoginComponent) throw new Error('LoginComponent not loaded')
  return render(<LoginComponent />)
}

/** Re-materialize the module graph per completed sign-in — the reload the design ends every sign-in with replaces the module (one-sign-in-per-tab guard); see -login-local.test.tsx freshLocal. */
async function freshLocal(): Promise<{
  ApiError: typeof import('@/lib/api-error')['ApiError']
}> {
  vi.resetModules()
  const mod = await import('./-login-local')
  LoginComponent = mod.LoginLocal
  await import('@/lib/queryClient')
  const { ApiError } = await import('@/lib/api-error')
  mockValidateToken.mockRejectedValue(new ApiError(401))
  mockLogout.mockResolvedValue(undefined)
  mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
  return { ApiError }
}

/**
 * A fresh screen whose signed-in check is held on a deferred promise.
 * 'signed-out': the gate later resolves and the check answers nobody-signed-in
 * (plain 401) → 'done'. 'unreachable': the gate later rejects with a
 * non-signed-out answer → 'failed' (the screen's existing check error).
 */
async function freshScreenWithGatedCheck(answer: 'signed-out' | 'unreachable'): Promise<{
  gate: { resolve: () => void; reject: (e: unknown) => void }
  /** True once the gated validateToken call's promise has settled its signed-out answer — the R2 wait-fix observable (reads no screen state, so it presupposes nothing about whether a kept Enter already fired). Set only on the 'signed-out' path, the one the pending-Enter tests gate. */
  checkAnswered: () => boolean
  ApiError: typeof import('@/lib/api-error')['ApiError']
}> {
  const { ApiError } = await freshLocal()
  const gate = createDeferred<void>()
  let checkAnswered = false
  vi.clearAllMocks()
  mockLogout.mockResolvedValue(undefined)
  mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
  if (answer === 'signed-out') {
    mockValidateToken.mockImplementationOnce(
      () => gate.promise.then(() => { checkAnswered = true; return Promise.reject(new ApiError(401)) }),
    )
  } else {
    mockValidateToken.mockImplementationOnce(() => gate.promise)
  }
  return { gate, checkAnswered: () => checkAnswered, ApiError }
}

/** Type the person's credentials into the two fields. */
function fillCredentials(): void {
  fireEvent.change(screen.getByLabelText(/username/i), { target: { value: 'admin' } })
  fireEvent.change(document.getElementById('login-password')!, { target: { value: 'secret' } })
}

/**
 * The physical Enter on the password field, delivered the way a browser
 * delivers it (see the file header): keydown on the focused input, plus the
 * form's submit event when the form's default submit button is enabled.
 */
function pressEnterInPasswordField(): void {
  const password = document.getElementById('login-password') as HTMLInputElement
  password.focus()
  fireEvent.keyDown(password, { key: 'Enter' })
  const form = password.form
  const defaultButton = form?.querySelector('button:not([type="button"])') as HTMLButtonElement | null
  if (form && defaultButton && !defaultButton.disabled) fireEvent.submit(form)
}

beforeEach(() => {
  vi.clearAllMocks()
  sessionStorage.clear()
})

describe('#1604 L1 — Enter in the password field is never silently lost (submit vs the V4-2 signed-in check)', () => {
  it('Enter while the signed-in check is still pending is not lost: once the check answers, exactly one login request carries the typed credentials', async () => {
    const { gate, checkAnswered } = await freshScreenWithGatedCheck('signed-out')
    renderLogin()
    expect(mockValidateToken, 'the check is asked on load, so the pending state below is real (V4-2)').toHaveBeenCalledTimes(1)

    fillCredentials()
    pressEnterInPasswordField() // the check is still pending — this Enter must survive it

    gate.resolve()
    // CA 10 Dec 22:12Z, R2 wait fix: wait for the deferred validateToken promise to settle, not for the Sign in button's enabled state — with the kept-Enter fix the button may already read "Signing in...", so the old wait contradicted the requirement.
    await waitFor(() =>
      expect(checkAnswered(), 'the check answered nobody-signed-in (plain 401) — the deferred validateToken promise settled').toBe(true),
    )
    await waitFor(() =>
      expect(
        mockLogin,
        'the Enter pressed while the check was pending was silently lost — exactly one login request must follow the check with the typed credentials',
      ).toHaveBeenCalledTimes(1),
    )
    await waitFor(() => expect(reloadMock, 'quiescence: the sign-in ended in the reload (design point 3)').toHaveBeenCalled())
    expect(mockLogin, 'exactly one login request per submit — no duplicate after the check raced the Enter').toHaveBeenCalledTimes(1)
    expect(mockLogin, 'the login request must carry exactly what the person typed').toHaveBeenCalledWith('admin', 'secret')
  })

  it('control: Enter after the signed-in check has answered sends exactly one login request with the typed credentials', async () => {
    const { ApiError } = await freshLocal()
    vi.clearAllMocks()
    mockValidateToken.mockRejectedValue(new ApiError(401))
    mockLogout.mockResolvedValue(undefined)
    mockLogin.mockResolvedValue({ token: 'tok-1', role: 'admin', username: 'admin' })
    renderLogin()

    // Fill first, then wait for the check: the button is disabled on empty
    // fields too, so only after filling does its state isolate the check.
    fillCredentials()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /sign in/i }), 'the check answered before the person submits').not.toBeDisabled(),
    )
    pressEnterInPasswordField()

    await waitFor(() => expect(mockLogin, 'the Enter submitted the sign-in').toHaveBeenCalledTimes(1))
    await waitFor(() => expect(reloadMock, 'quiescence: the sign-in ended in the reload').toHaveBeenCalled())
    expect(mockLogin).toHaveBeenCalledTimes(1)
    expect(mockLogin, 'the login request must carry exactly what the person typed').toHaveBeenCalledWith('admin', 'secret')
  })

  it('two Enters pressed quickly while the check is still pending still produce exactly one login request', async () => {
    const { gate, checkAnswered } = await freshScreenWithGatedCheck('signed-out')
    renderLogin()

    fillCredentials()
    pressEnterInPasswordField()
    pressEnterInPasswordField() // twice quickly, both while the check is pending

    gate.resolve()
    // CA 10 Dec 22:12Z, R2 wait fix: wait for the deferred validateToken promise to settle, not for the Sign in button's enabled state — with the kept-Enter fix the button may already read "Signing in...", so the old wait contradicted the requirement.
    await waitFor(() =>
      expect(checkAnswered(), 'the check answered nobody-signed-in (plain 401) — the deferred validateToken promise settled').toBe(true),
    )
    await waitFor(() =>
      expect(
        mockLogin,
        'neither Enter may be silently lost, and the two together may not double-submit — exactly one login request must follow the check',
      ).toHaveBeenCalledTimes(1),
    )
    await waitFor(() => expect(reloadMock, 'quiescence: the sign-in ended in the reload (design point 3)').toHaveBeenCalled())
    expect(mockLogin, 'exactly one login request despite the double Enter').toHaveBeenCalledTimes(1)
    expect(mockLogin, 'the login request must carry exactly what the person typed').toHaveBeenCalledWith('admin', 'secret')
  })

  it('when the signed-in check fails, the existing check error is shown and pressing Enter sends no request', async () => {
    const { gate, ApiError } = await freshScreenWithGatedCheck('unreachable')
    renderLogin()
    fillCredentials()
    gate.reject(new ApiError(503)) // the server cannot be asked — not a signed-out answer

    await waitFor(() =>
      expect(
        screen.getByTestId('signed-in-check-error'),
        'the existing check error is shown, not a silent no-op',
      ).toHaveTextContent(/could not confirm who is signed in/i),
    )

    pressEnterInPasswordField()
    expect(mockLogin, 'no login request when the check has failed').not.toHaveBeenCalled()
    expect(mockLogout, 'no sign-in attempt started at all — its first request would be the sign-out').not.toHaveBeenCalled()
    expect(screen.getByTestId('signed-in-check-error'), 'the check error stays shown after the refused Enter').toBeInTheDocument()
  })
})
