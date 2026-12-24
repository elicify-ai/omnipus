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
// error UI during the redirect. Before that, while the global 401 handler
// awaits its fresh session-validity check (at most 5 s), the error shows the
// loading presentation instead (signed-in-browsers-spec.md FR-097(b)): an
// ended browser then goes straight to the sign-in screen with no error
// painted in between, and a still-valid session shows the error afterwards.
import { isForceLoggingOut } from '@/lib/authLogout'
import { useCheckingSignIn } from '@/lib/signInCheck'
import { cn } from '@/lib/utils'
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
  const checkingSignIn = useCheckingSignIn()
  // Skip painting while a confirmed forced logout is in flight.
  if (isForceLoggingOut()) return null

  if (checkingSignIn) {
    return (
      <div
        className={cn(
          layout === 'absolute'
            ? 'absolute inset-0 flex items-center justify-center'
            : 'flex flex-1 h-full items-center justify-center',
          className,
        )}
        data-testid="query-error-state-checking"
      >
        <Spinner size="lg" label="Loading" />
      </div>
    )
  }

  return <QueryErrorStatePresentation message={message} onRetry={onRetry} layout={layout} testId={testId} className={className} />
}
