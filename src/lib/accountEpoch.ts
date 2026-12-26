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
// A sign-in is the other boundary (#1604 S1-R7-2): its response can install
// the next user's cookies before its body arrives. A sign-in while someone is
// signed in therefore signs out first, which moves the epoch before the
// request is sent, and every sign-in ends in a page reload
// (src/lib/signIn.ts).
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

/** Called only by the auth store when the signed-in user changes. */
export function accountChanged(signedIn: boolean): void {
  if (!signedIn) epoch += 1
  for (const listener of [...listeners]) listener(signedIn)
}

/**
 * #1604 S1-R7-2: the startup check of who is signed in
 * (src/routes/-authenticatedBeforeLoad.ts) got no answer (network or server
 * error). Nothing account-specific starts until a retry gets one; the page
 * never reloads by itself. The guard supplies the next retry delay and a way
 * to restart that backoff on reconnect, so remounting the error page does not
 * reset the delay but a new connection does. It lives here,
 * a module with no imports, so the guard and error page can name it without
 * loading the API layer.
 */
export class IdentityCheckError extends Error {
  readonly retryDelayMs: number
  readonly restartRetryBackoff: (() => void) | undefined

  constructor(retryDelayMs = 1_000, restartRetryBackoff?: () => void) {
    super('Could not confirm who is signed in, so nothing for this account has loaded.')
    this.name = 'IdentityCheckError'
    this.retryDelayMs = retryDelayMs
    this.restartRetryBackoff = restartRetryBackoff
  }
}
