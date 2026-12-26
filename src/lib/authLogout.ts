// ── Shared forced-logout helper ───────────────────────────────────────────────
//
// Single source of truth for the auth teardown sequence. Called by:
//   - queryClient.ts  — when a 401 response is detected on any query/mutation
//   - ws.ts           — when the server closes the WebSocket with code 1008
//                       (policy violation / auth failure)
//   - routes/_app.tsx — when the beforeLoad session-validity guard gets a
//                       confirmed 401 (D2 fix — this path used to redirect
//                       WITHOUT clearing the auth store, leaving a stale
//                       "logged in as X" in the Sidebar after the bounce)
//   - components/agents/ToolApprovalPanel.tsx — when a tool-approval POST
//                       401s (D9 fix — this call bypasses React Query, so the
//                       queryClient.ts subscriber never saw it before)
//
// This is the FORCED path: the server has already decided the session is
// dead (a 401 means the omnipus-session cookie is missing/invalid; a 1008
// WS close means the handshake auth failed). There is no client-visible
// token to revoke — auth is the HttpOnly omnipus-session cookie — and no
// point round-tripping to POST /api/v1/auth/logout when the server already
// rejected the credential. (Contrast with the user-initiated Sidebar "Sign
// out" action, which DOES call POST /api/v1/auth/logout — see
// src/components/layout/Sidebar.tsx — because there the cookie is still
// valid and must be told to invalidate itself server-side. Sidebar's
// handleLogout never calls forceLogout(), so a manual sign-out never stashes
// a LogoutReason; it keeps its own result instead (finishManualSignOut,
// FR-105) — see D2 fix #3.)
//
// D2 fix — "the app just vanishes with no explanation": every forced-logout
// call site above ends the same way (hard redirect, local state gone,
// half-typed composer draft lost) but historically gave the user ZERO
// messaging about why. `reason` is stashed in sessionStorage (survives the
// hash redirect; does NOT leak to a fresh tab, matching a one-shot
// explanation rather than a persistent banner) and read+cleared exactly once
// by the login screen (consumeLogoutReason(), routes/login.tsx).
//
// The two reasons map to the two distinct trigger shapes, not a server-sent
// signal: a query/mutation/WS failure while a screen is in use ('elsewhere',
// the default queryClient.ts and ws.ts ride) vs. the /_app beforeLoad
// validity check finding the sign-in already gone ('expired'). Since #1096 a
// person may be signed in on several browsers and any of them can end
// another, so the notice no longer guesses a cause: both reasons show the
// same neutral text (signed-in-browsers-spec.md FR-097).
import { captureLoginReturn, hasLoginReturn } from '@/routes/-loginReturn'
import { countUnsent, NO_UNSENT, type UnsentCounts } from './signOutCounter'

export type { UnsentCounts }

export type LogoutReason = 'elsewhere' | 'expired'

// sessionStorage key the login screen reads (and clears) exactly once. Only
// ever written by forceLogout() — the user-initiated Sidebar "Sign out" flow
// never touches it, so a manual sign-out never shows this messaging (D2 fix #3).
export const LOGOUT_REASON_KEY = 'omnipus_logout_reason'

// signed-in-browsers-spec.md FR-097: the forced sign-out notice is neutral.
// It never guesses a cause ("signed in elsewhere", "expired") and never says
// "Please"; both reasons read the same. With nothing unsent the notice is
// exactly this text; the counts of FR-097 are inserted before its last
// sentence (forcedSignOutNotice below).
const SIGNED_OUT_BASE = 'You were signed out of this browser.'
const SIGN_IN_TO_CONTINUE = 'Sign in to continue.'
const NEUTRAL_NOTICE = `${SIGNED_OUT_BASE} ${SIGN_IN_TO_CONTINUE}`

// User-facing copy for each LogoutReason, single-sourced here so any future
// caller (toast, banner, login screen) renders identical wording.
export const LOGOUT_REASON_MESSAGE: Record<LogoutReason, string> = {
  elsewhere: NEUTRAL_NOTICE,
  expired: NEUTRAL_NOTICE,
}

/** The forced sign-out notice for these counts (FR-097, #1146 scenario rows). */
export function forcedSignOutNotice(counts: UnsentCounts): string {
  const parts = [SIGNED_OUT_BASE]
  if (counts.notKept === 1) parts.push('1 message you had not sent was not kept.')
  else if (counts.notKept > 1) parts.push(`${counts.notKept} messages you had not sent were not kept.`)
  if (counts.mayNotBeSent === 1) parts.push('1 message may not have been sent; check the chat before sending it again.')
  else if (counts.mayNotBeSent > 1) parts.push(`${counts.mayNotBeSent} messages may not have been sent; check the chat before sending them again.`)
  parts.push(SIGN_IN_TO_CONTINUE)
  return parts.join(' ')
}

/** The manual Sign out's result when it was not a plain success (FR-105). */
export type ManualSignOutResult = 'error' | 'no_answer'

// FR-105 "Manual Sign out" table: the notice on the sign-in screen for each
// result. A 204 shows none.
export const MANUAL_SIGN_OUT_NOTICE: Record<ManualSignOutResult, string> = {
  error: "The server answered with an error, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.",
  no_answer: "No answer was received from the server, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.",
}

// FR-104: the counts and the manual result cross the hash redirect as numbers
// and a result code only, in a module-level slot (no page load happens, so it
// survives) and, where available, in session storage. A page reloaded by hand
// without storage loses them; the sign-in screen then shows no notice.
const UNSENT_COUNTS_KEY = 'omnipus_signout_unsent'
const MANUAL_RESULT_KEY = 'omnipus_signout_result'
let reasonSlot: LogoutReason | null = null
let countsSlot: UnsentCounts | null = null
let manualResultSlot: ManualSignOutResult | null = null

function storeItem(key: string, value: string): void {
  try {
    window.sessionStorage.setItem(key, value)
  } catch {
    // Storage unavailable (private mode): the module-level slot carries it.
  }
}

function takeItem(key: string): string | null {
  try {
    const raw = window.sessionStorage.getItem(key)
    window.sessionStorage.removeItem(key)
    return raw
  } catch {
    return null
  }
}

function parseCounts(raw: string | null): UnsentCounts | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as { notKept?: unknown; mayNotBeSent?: unknown }
    const count = (v: unknown) => (typeof v === 'number' && Number.isInteger(v) && v >= 0 ? v : 0)
    return { notKept: count(parsed.notKept), mayNotBeSent: count(parsed.mayNotBeSent) }
  } catch {
    return null
  }
}

// FR-105 (#1096, signed-in-browsers-spec.md): from the account menu's
// Sign out until this page reloads (every sign-in reloads it) or the person
// is back in the app, a 1008 close or a 401 on this browser does not start
// forceLogout's own notice or redirect; the manual result decides the notice
// and the manual flow redirects. Error painting is still suppressed
// meanwhile. The logout answer arriving does NOT end it: a 1008 or a late 401
// after the answer belongs to the same voluntary sign-out. No timer ends it.
//
// "Back in the app" is the app routes' sign-in gate letting the person in,
// and only a gate check that started after the sign-out counts. The gate
// takes the sign-out count when its check starts (manualSignOutTicket); every
// manual answer and every forced sign-out's count adds one, so a check that
// started earlier sees a moved count.
//
// FR-097, one count per forced sign-out: the first forced sign-out counts and
// stores the notice and sets forcedNoticeSaved; later calls for the same
// sign-out (a late 1008 or 401, the other socket) store nothing, read or not.
// By then the sign-out listeners have dropped the drafts while the outbound
// queue is still there, so a second count would be wrong, and a notice stored
// after the sign-in screen read the first one would show up later, stale.
// Every sign-in reloads the page, which resets it; the gate letting the
// person in without a reload resets it in endManualSignOut. No timer.
let manualSignOutActive = false
let manualAnswerPending = false
let manualAnswerSeq = 0
let forcedNoticeSaved = false

/** Marks the manual Sign out as started; its answer is outstanding. */
export function beginManualSignOut(): void {
  manualSignOutActive = true
  manualAnswerPending = true
}

/** The sign-out count when the gate's check starts; pass it to endManualSignOut. */
export function manualSignOutTicket(): number {
  return manualAnswerSeq
}

/**
 * The gate let the person in (back in the app without a reload, e.g. after a
 * failed manual Sign out whose session still works): the sign-out, manual or
 * forced, is over, and a later forced sign-out counts and shows its own
 * notice again. Only when no manual answer is outstanding now and no answer
 * or forced count happened since the gate's check started.
 */
export function endManualSignOut(ticket: number): void {
  if (manualAnswerPending || ticket !== manualAnswerSeq) return
  manualSignOutActive = false
  forcedNoticeSaved = false
}

/**
 * Keeps the manual Sign out's result for the sign-in screen: `null` for a
 * plain success (no notice), else the FR-105 result. The manual sign-out
 * stays in charge of the notice afterwards (see manualSignOutActive).
 */
export function finishManualSignOut(result: ManualSignOutResult | null): void {
  manualAnswerPending = false
  manualAnswerSeq += 1
  reasonSlot = null
  countsSlot = null
  takeItem(LOGOUT_REASON_KEY)
  takeItem(UNSENT_COUNTS_KEY)
  manualResultSlot = result
  if (result) storeItem(MANUAL_RESULT_KEY, result)
  else takeItem(MANUAL_RESULT_KEY)
}

let _logoutScheduled = false
// D9 fix — the deterministic-race flag: set synchronously the instant a
// forced logout begins, so any component whose render pass observes an
// error (e.g. the SAME 401 that triggered this) can check isForceLoggingOut()
// and skip painting its own actionable "Retry" UI for the single beat before
// the hash redirect actually swaps the route out. See QueryErrorState.tsx.
let _redirecting = false

/** True while a forced logout is in flight (between forceLogout() firing and
 *  its 2s debounce window closing). Read synchronously — NOT reactive/hooked
 *  — callers should re-check on every render rather than caching the value. */
export function isForceLoggingOut(): boolean {
  return _redirecting
}

// FR-097(b): the second flag beside isForceLoggingOut — the bounded
// "checking sign-in" state while handleAuthError's validity recheck runs.
// It lives in signInCheck.ts (reactive, import-free) and is re-exported here.
export { isCheckingSignIn } from './signInCheck'

function currentAppPath(): string | null {
  if (typeof window === 'undefined' || !window.location.hash.startsWith('#/')) return null
  return window.location.hash.slice(1)
}

export function forceLogout(reason: LogoutReason = 'elsewhere'): void {
  // FR-105: the manual Sign out decides the notice and redirects on its own;
  // only the error-paint suppression applies meanwhile.
  if (manualSignOutActive) {
    _redirecting = true
    setTimeout(() => {
      _redirecting = false
    }, 2_000)
    return
  }
  if (_logoutScheduled) return
  _logoutScheduled = true
  _redirecting = true

  if (typeof window !== 'undefined') {
    // FR-104: remember where the person was, through the existing return
    // helpers (same-origin app paths only); the sign-in screen returns there.
    // A place the route guard already saved wins: during a navigation the
    // address bar may still show the previous page.
    if (!hasLoginReturn()) captureLoginReturn(currentAppPath())
    // FR-097: count what this browser could not keep before the sign-out
    // listeners drop it. Counts and reason are kept in memory and, where
    // available, in session storage.
    // One count per sign-out (forcedNoticeSaved above): later calls store
    // nothing, read or not.
    if (!forcedNoticeSaved) {
      forcedNoticeSaved = true
      // A gate check that started before this sign-out must not end it.
      manualAnswerSeq += 1
      const counts = countUnsent()
      reasonSlot = reason
      countsSlot = counts
      manualResultSlot = null
      takeItem(MANUAL_RESULT_KEY)
      storeItem(LOGOUT_REASON_KEY, reason)
      storeItem(UNSENT_COUNTS_KEY, JSON.stringify(counts))
    }
  }

  // Sync the Zustand auth store if it is already loaded (avoids a circular
  // import by using a dynamic import on the hot path).
  void import('@/store/auth')
    .then(({ useAuthStore }) => {
      useAuthStore.getState().clearAuth()
    })
    .catch(() => {
      // Store not yet loaded — the redirect below still runs regardless.
    })

  // Drop every cached query/mutation along with the session. This session's
  // data (workspaces, sessions, agents, ...) belongs to a specific user;
  // leaving it cached risks a subsequent login (same tab, a different user,
  // or the same user with a changed workspace list) silently reusing STALE
  // cross-session data for as long as its staleTime window allows — see
  // DefaultWorkspaceRedirect.tsx / Sidebar.tsx's shared workspacesQueryKeys
  // entry. Dynamic import avoids a circular import: queryClient.ts imports
  // forceLogout from THIS module for its own 401 handler, so a static import
  // here would cycle back.
  void import('@/lib/queryClient')
    .then(({ queryClient }) => {
      queryClient.clear()
    })
    .catch(() => {
      // queryClient not yet loaded — nothing cached yet to worry about.
    })

  // Reset the flags after 2 seconds so a fresh login can trigger a new logout cycle.
  setTimeout(() => {
    _logoutScheduled = false
    _redirecting = false
  }, 2_000)

  // Redirect to login. TanStack Router uses hash-based navigation here.
  // The redirect fires synchronously (first call within the window); only the
  // debounce-flag reset above uses setTimeout.
  if (typeof window !== 'undefined') {
    window.location.hash = '/login'
  }
}

/**
 * Reads the stashed LogoutReason (if any) and clears it — a true one-shot
 * read. Returns null when no forced logout produced this page load (normal
 * visit, or a manual Sidebar "Sign out"). Safe to call more than once (e.g.
 * React StrictMode's double-invoked effects): the second call always sees
 * the already-cleared key and returns null without side effects. Without
 * session storage the module-level slot answers (FR-104).
 */
export function consumeLogoutReason(): LogoutReason | null {
  if (typeof window === 'undefined') return null
  const raw = takeItem(LOGOUT_REASON_KEY) ?? reasonSlot
  reasonSlot = null
  return raw === 'elsewhere' || raw === 'expired' ? raw : null
}

/**
 * The one notice the sign-in screen shows after a sign-out, read once: the
 * manual Sign out's result (FR-105) when there is one, else the forced
 * sign-out notice with its counts (FR-097), else null.
 */
export function consumeSignOutNotice(): string | null {
  if (typeof window === 'undefined') return null
  const manualRaw = takeItem(MANUAL_RESULT_KEY) ?? manualResultSlot
  manualResultSlot = null
  const counts = parseCounts(takeItem(UNSENT_COUNTS_KEY)) ?? countsSlot ?? NO_UNSENT
  countsSlot = null
  const reason = consumeLogoutReason()
  if (manualRaw === 'error' || manualRaw === 'no_answer') return MANUAL_SIGN_OUT_NOTICE[manualRaw]
  return reason ? forcedSignOutNotice(counts) : null
}
