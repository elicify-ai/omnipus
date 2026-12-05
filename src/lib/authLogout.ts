import { useSyncExternalStore } from 'react'
import { captureLoginReturn } from '@/routes/-loginReturn'
import { runWithClientLimit } from '@/lib/api/clientLimit'
import { logError } from '@/lib/telemetry'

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
// handleLogout calls clearAuth()/navigate() directly, NEVER forceLogout(),
// so a manual sign-out never stashes a LogoutReason and never shows the
// involuntary-logout banner below — see D2 fix #3.)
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
// signal (the server gives no machine-readable distinction — see the
// UAT defect write-up): a query/mutation/WS failure that happens WHILE the
// user is actively using an already-loaded screen ('elsewhere' — the DEFAULT,
// and the most likely cause, since bearer tokens are multi-device but the
// session cookie is single-slot: `pkg/gateway/rest_auth.go` overwrites it on
// every login, so the most common way an in-use session goes bad mid-turn is
// a fresh login elsewhere) vs. the proactive /_app beforeLoad validity check
// finding the session already gone BEFORE a screen ever mounted ('expired' —
// a stale credential discovered on arrival reads more naturally as "this had
// already timed out"; routes/_app.tsx passes this explicitly). queryClient.ts
// and ws.ts call forceLogout() with no argument and ride the 'elsewhere'
// default — both are mid-session failures of an already-mounted screen, the
// same shape the default is tuned for.
export type LogoutReason = 'elsewhere' | 'expired'

// sessionStorage key the login screen reads (and clears) exactly once. Only
// ever written by forceLogout() — the user-initiated Sidebar "Sign out" flow
// never touches it, so a manual sign-out never shows this messaging (D2 fix #3).
export const LOGOUT_REASON_KEY = 'omnipus_logout_reason'

// #1096 FR-097: the forced sign-out notice never guesses a cause, so both
// reasons share the neutral text; forcedSignOutNotice adds the counts.
const SIGNED_OUT = 'You were signed out of this browser.'
const SIGN_IN_TO_CONTINUE = 'Sign in to continue.'

export const LOGOUT_REASON_MESSAGE: Record<LogoutReason, string> = {
  elsewhere: `${SIGNED_OUT} ${SIGN_IN_TO_CONTINUE}`,
  expired: `${SIGNED_OUT} ${SIGN_IN_TO_CONTINUE}`,
}

// ── What an ended browser had not sent (#1146, FR-097) ──────────────────────
//
// Unsent text, queued and failed messages are not kept across a forced
// sign-out (the ended browser may be the lost one); the notice counts them.
// A message handed to the server but not yet confirmed "may not have been
// sent", never "not sent". The chat side (bound-send.ts) registers the
// counter, so this module imports nothing from the chat store.

export interface UnsentCounts { // not-wire-format: client-side counts for the sign-in notice
  /** Typed text, queued and failed messages: not kept. */
  notKept: number
  /** Messages sent but not yet confirmed by the server. */
  mayNotSent: number
}

let unsentCounter: (() => UnsentCounts) | null = null

export function registerUnsentCounter(counter: (() => UnsentCounts) | null): void {
  unsentCounter = counter
}

function countUnsent(): UnsentCounts {
  if (!unsentCounter) return { notKept: 0, mayNotSent: 0 }
  try {
    return unsentCounter()
  } catch (err) {
    // The sign-out must still happen; the notice then counts nothing.
    console.error('[auth] counting unsent messages failed', err)
    return { notKept: 0, mayNotSent: 0 }
  }
}

/** The forced sign-out notice with its count sentences (FR-097, #1146 scenario). */
export function forcedSignOutNotice(counts: UnsentCounts): string {
  const parts = [SIGNED_OUT]
  if (counts.notKept === 1) parts.push('1 message you had not sent was not kept.')
  else if (counts.notKept > 1) parts.push(`${counts.notKept} messages you had not sent were not kept.`)
  if (counts.mayNotSent === 1) parts.push('1 message may not have been sent; check the chat before sending it again.')
  else if (counts.mayNotSent > 1) {
    parts.push(`${counts.mayNotSent} messages may not have been sent; check the chat before sending them again.`)
  }
  parts.push(SIGN_IN_TO_CONTINUE)
  return parts.join(' ')
}

// ── The one notice the sign-in screen shows (FR-104, FR-105) ────────────────
//
// Kept as numbers and a result code only, never message text, in a
// module-level slot that survives the hash redirect (no page load happens)
// and, where available, in session storage. Without storage only a reload by
// hand before signing in loses it (DOC-009).

/** The manual Sign out result that needs a notice (a 204 needs none). */
export type ManualSignOutResult = 'error' | 'no_answer'

type LoginNotice = // not-wire-format: client-side notice kept across the redirect
  | { kind: 'forced'; notKept: number; mayNotSent: number }
  | { kind: 'manual'; result: ManualSignOutResult }

export const LOGIN_NOTICE_KEY = 'omnipus_login_notice'

let noticeSlot: LoginNotice | null = null

function rememberNotice(notice: LoginNotice): void {
  noticeSlot = notice
  if (typeof window === 'undefined') return
  try {
    window.sessionStorage.setItem(LOGIN_NOTICE_KEY, JSON.stringify(notice))
  } catch {
    // Storage unavailable (private mode): the memory slot carries it.
  }
}

function forgetNotice(): void {
  noticeSlot = null
  if (typeof window === 'undefined') return
  try {
    window.sessionStorage.removeItem(LOGIN_NOTICE_KEY)
  } catch {
    // Storage unavailable: nothing was stored.
  }
}

function wholeCount(value: unknown): number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : 0
}

function parseNotice(raw: string | null): LoginNotice | null {
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as { kind?: unknown; notKept?: unknown; mayNotSent?: unknown; result?: unknown }
    if (parsed.kind === 'forced') {
      return { kind: 'forced', notKept: wholeCount(parsed.notKept), mayNotSent: wholeCount(parsed.mayNotSent) }
    }
    if (parsed.kind === 'manual' && (parsed.result === 'error' || parsed.result === 'no_answer')) {
      return { kind: 'manual', result: parsed.result }
    }
  } catch {
    // Not ours or damaged: no notice.
  }
  return null
}

const MANUAL_SIGN_OUT_NOTICE: Record<ManualSignOutResult, string> = {
  error:
    "The server answered with an error, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.",
  no_answer:
    "No answer was received from the server, so this browser's sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.",
}

/**
 * Reads the sign-in screen's one notice and clears it: one-shot, like
 * consumeLogoutReason. Null on a normal visit and after a saved manual Sign
 * out.
 */
export function consumeLoginNotice(): string | null {
  let notice = noticeSlot
  noticeSlot = null
  if (typeof window !== 'undefined') {
    try {
      const stored = parseNotice(window.sessionStorage.getItem(LOGIN_NOTICE_KEY))
      const reason = window.sessionStorage.getItem(LOGOUT_REASON_KEY)
      window.sessionStorage.removeItem(LOGIN_NOTICE_KEY)
      window.sessionStorage.removeItem(LOGOUT_REASON_KEY)
      // A forced sign-out whose counts were not stored still gets its notice.
      const reasonOnly: LoginNotice | null =
        reason === 'elsewhere' || reason === 'expired' ? { kind: 'forced', notKept: 0, mayNotSent: 0 } : null
      notice = notice ?? stored ?? reasonOnly
    } catch {
      // Storage unavailable: the memory slot decides.
    }
  }
  if (!notice) return null
  return notice.kind === 'forced' ? forcedSignOutNotice(notice) : MANUAL_SIGN_OUT_NOTICE[notice.result]
}

// ── Manual Sign out in progress (FR-105) ────────────────────────────────────
//
// While the account menu's Sign out waits for its answer, a 1008 close or a
// 401 on this browser does not start forceLogout: the manual result decides
// the notice, and the manual flow clears local state and redirects itself.
let manualSignOutInFlight = false

export function setManualSignOutInFlight(value: boolean): void {
  manualSignOutInFlight = value
}

/** Records the manual Sign out result for the sign-in screen (null: saved, no notice). */
export function rememberManualSignOutResult(result: ManualSignOutResult | null): void {
  if (result === null) forgetNotice()
  else rememberNotice({ kind: 'manual', result })
}

/** How long after the manual teardown a late 1008 or 401 still leaves the notice alone. */
const MANUAL_SIGN_OUT_SETTLE_MS = 2_000

/**
 * The account menu's Sign out (FR-105): waits for POST /auth/logout for at
 * most 15 seconds (FR-106), records the result for the sign-in screen, then
 * runs `teardown` (clear local state and go to the sign-in screen, as
 * before). Meanwhile a 1008 close or a 401 does not start forceLogout's own
 * notice. A failed or unanswered logout is also logged, since the browser's
 * sign-in may still work server-side.
 */
export async function runManualSignOut(
  logout: (signal: AbortSignal) => Promise<void>,
  teardown: () => void,
): Promise<void> {
  manualSignOutInFlight = true
  try {
    const outcome = await runWithClientLimit(logout)
    let result: ManualSignOutResult | null = null
    if (outcome.kind === 'no-answer') result = 'no_answer'
    else if (outcome.kind === 'error') result = 'error'
    if (result !== null) {
      logError({
        event: 'logoutRevokeFailed',
        error: outcome.kind === 'error' ? String(outcome.error) : 'no answer within the client limit',
      })
    }
    rememberManualSignOutResult(result)
  } finally {
    try {
      teardown()
    } finally {
      setTimeout(() => {
        manualSignOutInFlight = false
      }, MANUAL_SIGN_OUT_SETTLE_MS)
    }
  }
}

// ── Checking the sign-in after a 401 (FR-097 window b) ──────────────────────
//
// While queryClient.ts::handleAuthError waits for its validity recheck, the
// error surfaces show their loading presentation instead of an error. The
// flag is reactive (useSignInCheckPending) so they repaint when it ends.
let signInCheckPending = false
const checkListeners = new Set<() => void>()

function notifyCheckListeners(): void {
  for (const listener of checkListeners) listener()
}

export function setSignInCheckPending(value: boolean): void {
  if (signInCheckPending === value) return
  signInCheckPending = value
  notifyCheckListeners()
}

export function isSignInCheckPending(): boolean {
  return signInCheckPending
}

function subscribeSignInCheck(listener: () => void): () => void {
  checkListeners.add(listener)
  return () => {
    checkListeners.delete(listener)
  }
}

/**
 * React: true while the sign-in recheck runs or a forced sign-out is in
 * flight. Error surfaces show their loading presentation meanwhile (FR-097).
 */
export function useSignInCheckPending(): boolean {
  return useSyncExternalStore(subscribeSignInCheck, () => signInCheckPending || _redirecting, () => false)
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

export function forceLogout(reason: LogoutReason = 'elsewhere'): void {
  if (_logoutScheduled) return
  // FR-105: a manual Sign out in flight decides the notice and redirects itself.
  if (manualSignOutInFlight) return
  _logoutScheduled = true
  _redirecting = true
  notifyCheckListeners()

  // #1146 / FR-097: count what was not sent before the sign-out drops it
  // (clearAuth below runs the chat side's reset); FR-104: remember the place
  // to return to after signing in again.
  const counts = countUnsent()
  rememberNotice({ kind: 'forced', notKept: counts.notKept, mayNotSent: counts.mayNotSent })
  if (typeof window !== 'undefined') {
    if (window.location.hash.startsWith('#/')) captureLoginReturn(window.location.hash.slice(1))
    try {
      window.sessionStorage.setItem(LOGOUT_REASON_KEY, reason)
    } catch {
      // sessionStorage unavailable (private mode / storage disabled): the
      // memory slot above still carries the notice across the redirect.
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
    notifyCheckListeners()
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
 * the already-cleared key and returns null without side effects.
 */
export function consumeLogoutReason(): LogoutReason | null {
  if (typeof window === 'undefined') return null
  try {
    const raw = window.sessionStorage.getItem(LOGOUT_REASON_KEY)
    window.sessionStorage.removeItem(LOGOUT_REASON_KEY)
    return raw === 'elsewhere' || raw === 'expired' ? raw : null
  } catch {
    return null
  }
}
