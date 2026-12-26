// RouteErrorFallback — shown when a lazily-loaded route chunk fails to load
// (e.g. the user's tab references a chunk hash an old deployment no longer
// serves). Reloading re-fetches the current asset manifest, which resolves
// the stale-chunk case. Mirrors the pre-existing AgentsError pattern
// (src/routes/_app/agents.tsx) so the same recovery affordance is available
// on every route, not just /agents.
import { useCallback, useEffect, useRef } from 'react'
import { useRouter, type ErrorComponentProps } from '@tanstack/react-router'
import { Button } from '@/components/ui/button'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Spinner } from '@/components/ui/spinner'
import { IdentityCheckError } from '@/lib/accountEpoch'
import { isForceLoggingOut } from '@/lib/authLogout'
import { useCheckingSignIn } from '@/lib/signInCheck'

// Both props are optional: RootErrorBoundary (src/main.tsx) renders this
// outside the router with neither; the router passes both for a route error.
export function RouteErrorFallback({ error, reset }: Partial<ErrorComponentProps>) {
  // warn:false — outside RouterProvider there is no router; Try again then
  // only resets (or is hidden when there is no reset to call).
  const router = useRouter({ warn: false })
  const checkingSignIn = useCheckingSignIn()
  const identityError = error instanceof IdentityCheckError ? error : undefined
  const retryingError = useRef<IdentityCheckError | undefined>(undefined)
  const retryTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const retryIdentityCheck = useCallback(() => {
    if (!identityError || (!router && !reset) || isForceLoggingOut() || checkingSignIn) return
    // One retry per failed check: online, the timer and Retry can all fire,
    // but no second check starts until the first has produced a new error.
    if (retryingError.current === identityError) return
    retryingError.current = identityError
    clearTimeout(retryTimer.current)
    // Invalidation re-runs the guard and resets the router's boundary. The
    // reset-only path is for an error boundary outside a router.
    if (router) void router.invalidate()
    else reset?.()
  }, [identityError, router, reset, checkingSignIn])

  useEffect(() => {
    if (!identityError || (!router && !reset) || isForceLoggingOut() || checkingSignIn) return
    const retryOnReconnect = () => {
      if (retryingError.current !== identityError) identityError.restartRetryBackoff?.()
      retryIdentityCheck()
    }
    retryTimer.current = setTimeout(retryIdentityCheck, identityError.retryDelayMs)
    window.addEventListener('online', retryOnReconnect)
    return () => {
      clearTimeout(retryTimer.current)
      window.removeEventListener('online', retryOnReconnect)
    }
  }, [identityError, router, reset, checkingSignIn, retryIdentityCheck])

  // signed-in-browsers-spec.md FR-097: while a forced sign-out is under way,
  // or the validity check after a 401 is still open, an ended browser must
  // reach the sign-in screen with no error page in between; show the
  // loading presentation instead.
  if (isForceLoggingOut() || checkingSignIn) {
    return (
      <div className="flex h-full items-center justify-center" data-testid="route-error-checking">
        <Spinner size="lg" label="Loading" />
      </div>
    )
  }
  const message = error instanceof Error ? error.message : error ? String(error) : ''
  const tryAgain = () => {
    // Re-run the route's loaders, then clear the error boundary in place.
    void router?.invalidate()
    reset?.()
  }
  // Nothing account-specific starts until the guard confirms the identity.
  // Recover on reconnect or the backoff timer; Retry stays available, and
  // neither recovery path reloads the page.
  if (identityError) {
    return <QueryErrorState layout="fill" testId="identity-check-error" message={identityError.message} onRetry={retryIdentityCheck} />
  }
  return (
    <div className="flex flex-col items-center justify-center h-full gap-[var(--space-2-5)] text-center px-[var(--space-3)]">
      <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-error)]">Something went wrong loading this page.</p>
      {message && (
        <p className="max-w-prose break-words text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">{message}</p>
      )}
      {reset && (
        <Button variant="outline" onClick={tryAgain}>
          Try again
        </Button>
      )}
      <Button
        variant="link"
        onClick={() => window.location.reload()}
        className="text-[length:var(--type-utility-xs-size)] underline underline-offset-2"
      >
        Reload page
      </Button>
    </div>
  )
}
