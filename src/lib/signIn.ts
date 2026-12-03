// signIn.ts — one sign-in per tab, then a fresh page (#1604 S1-R7-2).
//
// Founder decision 2026-12-03 (simpler sign-in design; Chief Architect
// confirmed 14:51Z). A sign-in response can install a new user's cookies
// before its body arrives, so the tab never carries one account's work across
// a sign-in:
//   1. Signing in while someone is signed in here first signs out fully,
//      through the same path as the account menu's Sign out (server logout,
//      local state cleared, the account fence moved).
//   2. One sign-in at a time per tab: `signInRunning` below is the one
//      module-level guard. It lives outside every component, so a remounted
//      login screen sees it too. A second attempt is refused visibly.
//   3. When the sign-in ends, whatever the outcome, the page reloads. The
//      new page asks the server who is signed in before any account activity
//      starts (src/routes/-authenticatedBeforeLoad.ts), and shows a refusal
//      reason kept here across the reload.
// The guard is never cleared: the reload that ends every attempt replaces
// this module.

import { login, logout } from '@/lib/api'
import { isApiError } from '@/lib/api-error'
import { queryClient } from '@/lib/queryClient'
import { logError } from '@/lib/telemetry'
import { useAuthStore } from '@/store/auth'

let signInRunning = false

const OUTCOME_KEY = 'omnipus_signin_outcome'

/** A second sign-in started in this tab while one is still running. */
export class SignInBusyError extends Error {
  constructor() {
    super('A sign-in is already running in this tab. Wait for it to finish.')
    this.name = 'SignInBusyError'
  }
}

/**
 * The startup identity check could not get an answer (network or server
 * error). Nothing account-specific starts until Retry gets one; the page
 * never reloads by itself (Chief Architect condition 1, 2026-12-03).
 */
export class IdentityCheckError extends Error {
  constructor() {
    super('Could not confirm who is signed in, so nothing for this account has loaded.')
    this.name = 'IdentityCheckError'
  }
}

/**
 * The account menu's Sign out: revoke the session on the server first, then
 * clear this tab's account state and cached data even when the revoke failed
 * (the user is never stuck). A failed revoke is logged, not hidden.
 */
export async function signOutHere(): Promise<void> {
  try {
    await logout()
  } catch (err) {
    logError({ event: 'logoutRevokeFailed', error: String(err) })
  }
  useAuthStore.getState().clearAuth()
  queryClient.clear()
}

/**
 * Signs in, then reloads the page: at `landAt()` after a success, on the
 * login screen otherwise, where the refusal reason shows again
 * (`consumeSignInOutcome`). Throws only `SignInBusyError`.
 */
export async function signIn(username: string, password: string, landAt: () => string): Promise<void> {
  if (signInRunning) throw new SignInBusyError()
  signInRunning = true
  if (useAuthStore.getState().username !== null) await signOutHere()
  let target = '/login'
  try {
    const resp = await login(username, password)
    // Lets the new page's guard check this session; the server's answer at
    // startup is what is finally recorded.
    useAuthStore.getState().setUsername(resp.username)
    target = landAt()
  } catch (err) {
    keepOutcome(signInFailureText(err))
  }
  reloadAt(target)
}

/** The refusal reason kept across the reload, read once by the login screen. */
export function consumeSignInOutcome(): string | null {
  try {
    const text = window.sessionStorage.getItem(OUTCOME_KEY)
    window.sessionStorage.removeItem(OUTCOME_KEY)
    return text
  } catch {
    return null
  }
}

function keepOutcome(text: string): void {
  try {
    window.sessionStorage.setItem(OUTCOME_KEY, text)
  } catch {
    // Storage unavailable: the reloaded login screen shows no reason, but
    // the user is still on it and not signed in.
    logError({ event: 'signInOutcomeNotKept', error: text })
  }
}

function signInFailureText(err: unknown): string {
  if (!isApiError(err)) return 'Login failed'
  if (err.isNetworkError()) return 'Could not reach the server. Check your connection.'
  // A 401 from the login endpoint means the username and password did not
  // match; it is not an expired session (api-error.ts maps every 401 to the
  // session copy, which is wrong on the sign-in form).
  if (err.status === 401) return 'Incorrect username or password.'
  if (err.status === 429) return 'Too many attempts. Please wait a moment and try again.'
  return err.userMessage || 'Login failed'
}

function reloadAt(path: string): void {
  // replaceState fires no hashchange, so the router does not start the next
  // route on this page; the reload starts it on a fresh one.
  window.history.replaceState(window.history.state, '', `#${path}`)
  window.location.reload()
}
