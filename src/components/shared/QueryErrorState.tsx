// QueryErrorState — the ONE shared blocking error state for a failed query
// with no usable cached data (D9).
//
// Before this component existed, every screen hand-rolled its own "isError"
// branch — some had a Retry action (Graph, Team), some didn't (Board/List,
// Media), and Calendar had no blocking UI at all (a non-blocking toast, with
// the grid quietly rendering as if empty). This centralizes the
// Graph/Team visual pattern so a failed query renders IDENTICALLY everywhere
// it appears: same icon, same copy style, same optional Retry affordance.
//
// Once forceLogout() begins, its synchronous flag suppresses actionable
// error UI during the redirect. While the global 401 handler awaits its
// fresh session-validity check (#1096 FR-097), the state shows a loading
// spinner instead; the error paints only if the check finds the sign-in valid
// or cannot tell.
import { isForceLoggingOut, useSignInCheckPending } from '@/lib/authLogout'
import { Spinner } from '@/components/ui/spinner'
import {
  QueryErrorState as QueryErrorStatePresentation,
  type QueryErrorStateProps,
} from '@/components/ui/query-error-state'

export type { QueryErrorStateProps }

export function QueryErrorState({
  message,
  onRetry,
  layout = 'absolute',
  testId,
  className,
}: QueryErrorStateProps) {
  const checkingSignIn = useSignInCheckPending()
  // Skip painting while a confirmed forced logout is in flight.
  if (isForceLoggingOut()) return null
  if (checkingSignIn) {
    return (
      <div className="flex h-full w-full items-center justify-center p-[var(--space-4)]" data-testid={testId ? `${testId}-checking` : undefined}>
        <Spinner label="Loading" />
      </div>
    )
  }

  return <QueryErrorStatePresentation message={message} onRetry={onRetry} layout={layout} testId={testId} className={className} />
}
