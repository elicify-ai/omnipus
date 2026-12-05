import { redirect } from '@tanstack/react-router'
import type { AppState } from '@/lib/api/generated/openapi-types'
import { forceLogout } from '@/lib/authLogout'
import { hasStoredSession } from '@/store/auth'
import { checkTokenValidity } from './authValidation'
import { captureLoginReturn } from './-loginReturn'

type AuthenticatedRouteContext = {
  location?: { href?: string }
}

/** Shared sign-in/onboarding gate for every authenticated chrome layout. */
export async function authenticatedBeforeLoad(routeContext: AuthenticatedRouteContext): Promise<void> {
  // Module-load failures belong to the router error UI, not the state-fetch fallback.
  const { fetchAppState, validateToken } = await import('@/lib/api')
  const rememberCurrentLocation = () => captureLoginReturn(routeContext.location?.href)
  let state: AppState | undefined
  try {
    state = await fetchAppState()
  } catch (error) {
    console.error('[app] Failed to fetch app state:', error)
  }

  if (state && !state.onboarding_complete) throw redirect({ to: '/onboarding' })
  if (state?.identity) {
    if (!state.identity.signed_in) {
      // FR-097: this browser was signed in and its sign-in has ended (ended
      // from another browser, or its 24 hours ran out). The sign-in screen
      // gets the forced notice with the unsent counts, as for a refused
      // request. A browser that never signed in just goes to the screen.
      if (hasStoredSession()) forceLogout('expired')
      // After forceLogout, so the place this navigation was going to wins.
      rememberCurrentLocation()
      throw redirect({ to: '/login' })
    }
    return
  }

  if (!hasStoredSession()) {
    rememberCurrentLocation()
    throw redirect({ to: '/login' })
  }

  const verdict = await checkTokenValidity(validateToken)
  if (verdict === 'unauthorized') {
    console.warn('[auth] Session validation failed (401) — redirecting to login')
    forceLogout('expired')
    // After forceLogout (FR-104 makes it remember the current hash), so the
    // place this navigation was going to wins.
    rememberCurrentLocation()
    throw redirect({ to: '/login' })
  }
}
