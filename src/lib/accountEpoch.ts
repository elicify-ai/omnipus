// accountEpoch.ts — which signed-in user this tab serves (#1604 S1; Chief
// Architect fit, founder Q88 A).
//
// Per-user state in a tab belongs to one signed-in user. The user changes in
// the auth store (src/store/auth.ts): sign-out (`clearAuth`) and a sign-in as
// a different user (`setUsername`) call `accountChanged`. Each sign-out moves
// the epoch on, so work started for the previous user (a list fetch, a save,
// a delete, a target check, a CSRF replay) can tell, when it answers, that
// its user is gone and must not write into the next user's state. State
// owners subscribe with `onAccountChange` to clear themselves.
//
// A sign-in request is the other boundary (#1604 S1-R7-2): its response can
// install the next user's cookies before its body arrives, so the epoch must
// move on before the request is sent, not when it answers (`duringSignIn`).
//
// It is a module of its own, not part of the auth store, so per-user state
// owners can read it without loading the auth store.

let epoch = 0

type AccountListener = (signedIn: boolean) => void

const listeners = new Set<AccountListener>()

/** The account this tab serves now; compare before writing a late answer. */
export function getAccountEpoch(): number {
  return epoch
}

/** `signedIn` false: the previous user is gone (clear their state).
 * `signedIn` true: a user signed in (state may load for them). */
export function onAccountChange(listener: AccountListener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

// Sign-in attempts whose request has been sent and whose end has not been
// settled yet (#1604 S1-R7-2, founder decision 2026-12-03 "fix both now").
// A count, not a flag: sign-ins can overlap (the login screen remounts, and
// an earlier attempt is not cancelled), and any of them can still install
// credentials while it is open.
let signInsInFlight = 0

/** The number of sign-in attempts still open; per-user work resumes at 0. */
export function signInsPending(): number {
  return signInsInFlight
}

/** Called by the auth store when the signed-in user changes, and by
 * `duringSignIn` around a sign-in request. While any sign-in attempt is
 * still open, `signedIn` true is held back: per-user activity resumes only
 * once the last attempt has ended and the server has said who is signed in. */
export function accountChanged(signedIn: boolean): void {
  if (!signedIn) epoch += 1
  else if (signInsInFlight > 0) return
  for (const listener of [...listeners]) listener(signedIn)
}

/**
 * #1604 S1-R7-2: sends a sign-in request behind an account boundary. The
 * browser can store the response's cookies (a new session and CSRF token)
 * before the response body completes, so a replay or late answer of the
 * previous user's work must already be invalid when the request goes out:
 * the epoch moves on and per-user state is dropped, exactly as on sign-out,
 * before `send` runs.
 *
 * When the attempt ends, whatever its outcome (success, refusal or failure),
 * `settle` asks the server who is actually signed in and settles the tab on
 * that answer (founder decision 2026-12-03): a failed answer does not prove
 * the cookies were left alone. This attempt stops counting as open just
 * before `settle` runs, so `settle` of the last attempt sees no attempt open;
 * one that started meanwhile keeps per-user activity held back
 * (`accountChanged`). `settle` must not throw.
 */
export async function duringSignIn<T>(send: () => Promise<T>, settle: () => Promise<void>): Promise<T> {
  signInsInFlight += 1
  accountChanged(false)
  try {
    return await send()
  } finally {
    signInsInFlight -= 1
    await settle()
  }
}
