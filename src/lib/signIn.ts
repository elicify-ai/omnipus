// signIn.ts — one sign-in per tab, then a fresh page (#1604 S1-R7-2).
//
// Founder decision 2026-12-03 (simpler sign-in design; Chief Architect
// confirmed 14:51Z). A sign-in response can install a new user's cookies
// before its body arrives, so the tab never carries one account's work across
// a sign-in:
//   1. Every sign-in first signs out fully, through the same path as the
//      account menu's Sign out (server logout, local state cleared, the
//      account fence moved). It does so whatever this tab shows: an empty
//      username does not prove the browser holds no session. Unlike the
//      menu's best-effort Sign out, the server logout must succeed (or answer
//      that nobody is signed in); otherwise nothing is cleared, no sign-in
//      request is sent, and the screen shows the failure with Retry
//      (founder 2026-12-04, V4-3).
//   2. One sign-in at a time per tab: `signInRunning` below is the one
//      module-level guard. It lives outside every component, so a remounted
//      login screen sees it too. A second attempt is refused visibly.
//   3. When the sign-in ends, whatever the outcome, the page reloads. The
//      new page asks the server who is signed in before any account activity
//      starts: the app routes' guard (src/routes/-authenticatedBeforeLoad.ts)
//      and the login screen (`useSignedInCheck`, founder 2026-12-04, V4-2),
//      which also shows a refusal reason kept here across the reload.
// The guard is cleared only when the sign-out failed and no sign-in request
// went out; otherwise the reload that ends every attempt replaces this
// module.

import { useCallback, useEffect, useState, type KeyboardEvent } from 'react'
import { login, logout, validateToken } from '@/lib/api'
import { isApiError, isPlantedCookieClearedError } from '@/lib/api-error'
import type { QueryClient } from '@tanstack/react-query'
import { queryClient } from '@/lib/queryClient'
import { logError } from '@/lib/telemetry'
import { beginManualSignOut, finishManualSignOut, type ManualSignOutResult } from '@/lib/authLogout'
import { failureKind, withAnswerLimit } from '@/lib/answerLimit'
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

/** The server logout before a sign-in failed: nothing was cleared or sent. */
export class SignOutFailedError extends Error {
  constructor() {
    super('Could not sign out the account signed in here, so the sign-in did not start. Check your connection and press Retry.')
    this.name = 'SignOutFailedError'
  }
}

/** A 401 that proves nobody is signed in (a planted-cookie 401 proves nothing). */
function isSignedOutAnswer(err: unknown): boolean {
  return isApiError(err) && err.status === 401 && !isPlantedCookieClearedError(err)
}

/**
 * The account menu's Sign out: revoke the session on the server first, then
 * clear this tab's account state and cached data even when the revoke failed
 * (the user is never stuck). A failed revoke is logged, not hidden. `client`
 * is the query cache the caller renders under (the app's one by default).
 *
 * signed-in-browsers-spec.md FR-105/FR-106: the wait for the server's answer
 * ends after at most 15 seconds, and the result decides the notice on the
 * sign-in screen: `null` for a success (no notice), `'error'` for any error
 * answer, `'no_answer'` when no answer came. From the start of the Sign out
 * until the page reloads or the person is back in the app, forceLogout shows
 * no notice of its own (beginManualSignOut, authLogout.ts).
 */
export async function signOutHere(client: QueryClient = queryClient): Promise<ManualSignOutResult | null> {
  beginManualSignOut()
  let result: ManualSignOutResult | null = null
  try {
    await withAnswerLimit((signal) => logout(signal))
  } catch (err) {
    logError({ event: 'logoutRevokeFailed', error: String(err) })
    result = failureKind(err) === 'no_answer' ? 'no_answer' : 'error'
  }
  finishManualSignOut(result)
  clearHere(client)
  return result
}

function clearHere(client: QueryClient): void {
  useAuthStore.getState().clearAuth()
  client.clear()
}

/** The request layer refused the logout itself, with nothing sent: no CSRF cookie. */
function isCsrfMissingRefusal(err: unknown): boolean {
  return isApiError(err) && err.code === 'csrf_missing'
}

/**
 * The sign-out before a sign-in: the server must have ended the session.
 *
 * A password change clears the CSRF cookie, so the logout can be refused here
 * without reaching the server. The missing cookie proves nothing about who is
 * signed in, so the server is asked once (validateToken): a 401 means nobody
 * is signed in; a success means someone is, and that answer set a new CSRF
 * cookie, so the logout is sent once more and must succeed. Any other answer
 * keeps the sign-out failure. There is no further retry.
 */
async function signOutBeforeSignIn(): Promise<void> {
  try {
    await logout()
  } catch (err) {
    const failure = isCsrfMissingRefusal(err) ? await signOutWithoutCsrfCookie() : err
    if (failure !== null && !isSignedOutAnswer(failure)) {
      logError({ event: 'logoutBeforeSignInFailed', error: String(failure) })
      throw new SignOutFailedError()
    }
  }
  clearHere(queryClient)
}

/**
 * Asks the server once who is signed in, then logs out once more if someone
 * is. Returns null when the session is ended, otherwise the error that
 * decides: the validate error, or the second logout's error.
 */
async function signOutWithoutCsrfCookie(): Promise<unknown> {
  try {
    await validateToken()
  } catch (err) {
    return isSignedOutAnswer(err) ? null : err
  }
  try {
    await logout()
    return null
  } catch (err) {
    return err
  }
}

/**
 * Signs out, signs in, then reloads the page: at `landAt()` after a success,
 * on the login screen otherwise, where the refusal reason shows again
 * (`consumeSignInOutcome`). Throws `SignInBusyError`, or `SignOutFailedError`
 * when the sign-out failed and nothing was sent (the caller offers Retry).
 */
export async function signIn(username: string, password: string, landAt: () => string): Promise<void> {
  if (signInRunning) throw new SignInBusyError()
  signInRunning = true
  try {
    await signOutBeforeSignIn()
  } catch (err) {
    // No sign-in request went out, so this tab may try again.
    signInRunning = false
    throw err
  }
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

export type SignedInCheck = 'checking' | 'done' | 'failed'

/**
 * The login screen's startup check (founder 2026-12-04, V4-2): every sign-in
 * ends in a reload, and a failed one lands here, so this screen asks the
 * server who is signed in before a new sign-in can start, exactly as the app
 * routes do. The answer is recorded: a signed-in user is stored, and a
 * stored user the server does not know is cleared. When the server cannot be
 * asked, the check reports 'failed' and the screen offers Retry; until it is
 * 'done', the screen does not let a sign-in start.
 */
export function useSignedInCheck(): { check: SignedInCheck; retry: () => void } {
  const [check, setCheck] = useState<SignedInCheck>('checking')
  const run = useCallback(() => {
    setCheck('checking')
    validateToken().then(
      ({ username }) => {
        const auth = useAuthStore.getState()
        if (auth.username !== username) auth.setUsername(username)
        setCheck('done')
      },
      (err: unknown) => {
        if (!isSignedOutAnswer(err)) {
          setCheck('failed')
          return
        }
        if (useAuthStore.getState().username !== null) clearHere(queryClient)
        setCheck('done')
      },
    )
  }, [])
  useEffect(run, [run])
  return { check, retry: run }
}

/**
 * Enter pressed before the startup check answered (#1604 L1, Mac hands-on
 * 2026-12-05): Sign in stays disabled until the check is 'done', and a
 * browser sends no submit for Enter while a form's submit button is
 * disabled, so that Enter was lost. The login form passes this hook's
 * onKeyDown: Enter in a field while the check runs, with both fields
 * filled, is kept, and the sign-in starts as soon as the check is 'done'.
 * If the check fails instead, the kept Enter is dropped and the screen's
 * check error (with Retry) is what the person sees. `waiting` is true while
 * an Enter is kept, so the screen can show that the sign-in is on its way.
 * A second Enter while one is kept changes nothing (one sign-in only).
 */
export function useSubmitAfterCheck(
  check: SignedInCheck,
  canSubmit: boolean,
  submit: () => void,
): { waiting: boolean; onKeyDown: (e: KeyboardEvent<HTMLFormElement>) => void } {
  const [waiting, setWaiting] = useState(false)
  useEffect(() => {
    if (!waiting || check === 'checking') return
    setWaiting(false)
    if (check === 'done') submit()
  }, [waiting, check, submit])
  const onKeyDown = (e: KeyboardEvent<HTMLFormElement>) => {
    if (e.key !== 'Enter' || e.nativeEvent.isComposing || check !== 'checking') return
    if (!(e.target instanceof HTMLInputElement)) return
    e.preventDefault()
    if (canSubmit) setWaiting(true)
  }
  return { waiting, onKeyDown }
}
