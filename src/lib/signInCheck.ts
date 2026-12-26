// signInCheck.ts — the bounded "checking sign-in" state
// (signed-in-browsers-spec.md FR-097(b)).
//
// While queryClient.ts::handleAuthError waits for its validity recheck after
// a 401 (at most 5 s), it is not yet known whether this browser is still
// signed in. During that wait the error components (RouteErrorFallback,
// WorkspaceTabContainer, AgentProfile, QueryErrorState) show their loading
// presentation instead of an error, so an ended browser goes straight to the
// sign-in screen with no error painted in between. This is the second flag
// beside authLogout.ts::isForceLoggingOut (which covers the moment after
// forceLogout runs); authLogout.ts re-exports isCheckingSignIn beside it.
//
// It lives in its own module with no imports from the app, so components can
// read it reactively without pulling in the forced-logout teardown.

import { useSyncExternalStore } from 'react'

let checkingSignIn = false
const listeners = new Set<() => void>()

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** True while the validity recheck after a 401 runs. Read synchronously. */
export function isCheckingSignIn(): boolean {
  return checkingSignIn
}

/** Set before the recheck starts and cleared when it ends (handleAuthError only). */
export function setCheckingSignIn(checking: boolean): void {
  if (checkingSignIn === checking) return
  checkingSignIn = checking
  for (const listener of listeners) listener()
}

/** React binding of isCheckingSignIn(): re-renders when the state changes. */
export function useCheckingSignIn(): boolean {
  return useSyncExternalStore(subscribe, isCheckingSignIn, isCheckingSignIn)
}
