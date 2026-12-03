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

/** Called by the auth store when the signed-in user changes, and by
 * `duringSignIn` around a sign-in request. */
export function accountChanged(signedIn: boolean): void {
  if (!signedIn) epoch += 1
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
 * When the request ends, whatever the outcome, `signedIn` true lets state
 * load again for whoever is signed in now: the new user after a success (the
 * auth store then records them), or the same user after a refused or failed
 * sign-in, whose cookies did not change. The tab is never left half-switched:
 * the previous user's in-flight work stays dropped (it never replays and
 * never reports success), and their lists load fresh from the server.
 */
export async function duringSignIn<T>(send: () => Promise<T>): Promise<T> {
  accountChanged(false)
  try {
    return await send()
  } finally {
    accountChanged(true)
  }
}
