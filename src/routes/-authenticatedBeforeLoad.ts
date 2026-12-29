import { redirect } from '@tanstack/react-router'
import type { AppState } from '@/lib/api/generated/openapi-types'
import { isRequestCancelledError } from '@/lib/api-error'
import { endManualSignOut, forceLogout, manualSignOutTicket } from '@/lib/authLogout'
import { getAccountEpoch, IdentityCheckError } from '@/lib/accountEpoch'
import { queryClient } from '@/lib/queryClient'
import { hasStoredSession, useAuthStore } from '@/store/auth'
import { checkTokenValidity, resetTokenValidationCache } from './authValidation'
import { captureLoginReturn } from './-loginReturn'

// #1604 S1-R7-2 (founder decision 2026-12-03, simpler sign-in design): once
// per page load, before the app shell starts any account activity (stores,
// websocket, polling), the server says who is signed in and that identity is
// recorded. Every sign-in ends in a reload, so this runs after each one. The
// page never reloads by itself: a failed check throws IdentityCheckError,
// whose error page retries automatically and offers Retry
// (src/components/shared/RouteErrorFallback.tsx).
let identityRecorded = false
let identityCheckRetryDelayMs = 1_000

const APP_STATE_KEY = ['app-state']
const SIGNED_IN_REUSE_MS = 30_000

/**
 * True when the server's last answer still lets the person in without asking
 * again: the first check of this page load is done, the answer is under 30
 * seconds old and not invalidated, onboarding is complete and the person is
 * signed in. Any other answer is asked again on every navigation, because a
 * reused "no" would send the person back and forth between the app and
 * onboarding. Every sign-out clears the cache, and with it this answer.
 */
function signedInAnswerIsRecent(): boolean {
  if (!identityRecorded) return false
  const cached = queryClient.getQueryState<AppState>(APP_STATE_KEY)
  if (!cached?.data || cached.isInvalidated) return false
  const age = Date.now() - cached.dataUpdatedAt
  // A negative age means the computer's clock was set back: age unknown, so ask.
  if (age < 0 || age >= SIGNED_IN_REUSE_MS) return false
  return cached.data.onboarding_complete && cached.data.identity?.signed_in === true
}

type AuthenticatedRouteContext = {
  location?: { href?: string }
}

/** Shared sign-in/onboarding gate for every authenticated chrome layout. */
export async function authenticatedBeforeLoad(routeContext: AuthenticatedRouteContext): Promise<void> {
  // FR-105 (#1096, signed-in-browsers-spec.md): taken before the check starts,
  // so a check that began before a manual Sign out's answer never ends the
  // manual state.
  const ticket = manualSignOutTicket()
  await checkSignedIn(routeContext)
  // The gate let the person in (it throws otherwise): back in the app
  // without reloading, so a later forced sign-out shows its own notice.
  endManualSignOut(ticket)
}

async function checkSignedIn(routeContext: AuthenticatedRouteContext): Promise<void> {
  if (signedInAnswerIsRecent()) return
  // Module-load failures belong to the router error UI, not the state-fetch fallback.
  const { fetchAppState, validateToken } = await import('@/lib/api')
  const rememberCurrentLocation = () => captureLoginReturn(routeContext.location?.href)
  let state: AppState | undefined
  const account = getAccountEpoch()
  try {
    // Asked directly, not through the query client: offline, a query pauses
    // instead of failing, and the navigation would never finish.
    state = await fetchAppState()
  } catch (error) {
    // A fetch the page itself cancelled (unloading/reloading, or the caller's
    // abort) is a cancel, not a network failure (#1604 follow-up): logging it
    // was a false error the e2e console gate counts (a sign-in reload cancels
    // this exact fetch). The cancel is still an exception — the guard simply
    // continues without state, as for any fetch failure.
    if (!isRequestCancelledError(error)) {
      // A browser that reports itself offline makes this failure expected, not
      // an error (CA ruling 2026-12-18 13:20Z, #1604 follow-up): warn, so the
      // diagnostic stays visible. Online, it stays an error.
      const offline = typeof navigator !== 'undefined' && navigator.onLine === false
      if (offline) console.warn('[app] Failed to fetch app state:', error)
      else console.error('[app] Failed to fetch app state:', error)
    }
  }
  // Shared with the app shell, so it does not ask again. Not after a sign-out:
  // the answer then belongs to an account that is gone.
  if (state && getAccountEpoch() === account) queryClient.setQueryData(APP_STATE_KEY, state)

  if (state && !state.onboarding_complete) throw redirect({ to: '/onboarding' })
  if (state?.identity) {
    if (!state.identity.signed_in) {
      rememberCurrentLocation()
      throw redirect({ to: '/login' })
    }
    // Signed in by the server's own word: later navigations need no more.
    if (identityRecorded) return
  } else if (!hasStoredSession()) {
    rememberCurrentLocation()
    throw redirect({ to: '/login' })
  }

  // The first check of a page load must reach the server, never a cached
  // verdict (another caller may have warmed the cache).
  if (!identityRecorded) resetTokenValidationCache()
  let signedInAs: string | undefined
  const askWhoIsSignedIn = async () => {
    signedInAs = (await validateToken()).username
  }
  const verdict = await checkTokenValidity(async () => {
    try {
      await askWhoIsSignedIn()
    } catch (error) {
      // Cut off by the page itself, as in the reload that ends a sign-in: no
      // answer, but no failure either. Ask once more. A page that is going
      // away never hears back; one that stays gets a real answer.
      if (!isRequestCancelledError(error)) throw error
      await askWhoIsSignedIn()
    }
  })
  if (verdict === 'unauthorized') {
    console.warn('[auth] Session validation failed (401) — redirecting to login')
    rememberCurrentLocation()
    forceLogout('expired')
    throw redirect({ to: '/login' })
  }
  if (identityRecorded) return
  // The first check asked the server, so no answer here means it failed
  // (network, server error): start nothing. Keep the retry rhythm here, not
  // in the error component, so remounting that component cannot reset it.
  if (signedInAs === undefined) {
    const retryDelayMs = identityCheckRetryDelayMs
    identityCheckRetryDelayMs = Math.min(identityCheckRetryDelayMs * 2, 30_000)
    throw new IdentityCheckError(retryDelayMs, () => {
      identityCheckRetryDelayMs = 1_000
    })
  }
  identityCheckRetryDelayMs = 1_000
  const auth = useAuthStore.getState()
  if (auth.username !== signedInAs) auth.setUsername(signedInAs)
  identityRecorded = true
}
