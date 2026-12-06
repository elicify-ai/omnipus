// FR-097 / spec line 403 ("the ended browser's next request or live
// connection leads it to the sign-in screen with a neutral notice"), driven
// through the REAL route guard with only fetch replaced — the
// -authenticatedBeforeLoad.real.test.ts network-only seam, in a NEW file so
// the existing rows stand untouched (steer 6/7: new tests in a new file).
//
// The row: this browser WAS signed in (a stored username) and app state then
// answers identity.signed_in=false — the sign-in was ended from outside
// (another browser, or the 24 hours ran out). The next navigation must go to
// the sign-in screen the forced way: forceLogout runs (reason "expired") and
// the neutral notice with no guessed cause is recorded for the sign-in
// screen (FR-097: "You were signed out of this browser. … Sign in to
// continue." — both forced reasons use the same neutral text, and with no
// unsent chat text there are no count sentences).
//
// A browser that never signed in just redirects — covered by the existing
// "redirects identity.signed_in=false to /login without validating or forced
// logout" row in -authenticatedBeforeLoad.real.test.ts; this file does not
// duplicate it (steer 6).
//
// RED today on the commit before deece1526: the guard's ended-sign-in branch
// never calls forceLogout, so the sign-in screen gets no notice at all.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AppState } from '@/lib/api/generated/openapi-types'

const RETURN_TO = '/workspaces/ws-9/chat?panel=calendar'
const STATE_URL = '/api/v1/state'

function replaceNetworkWithSignedOutState() {
  return vi.fn(async (url: string | URL) => {
    if (String(url) === STATE_URL) {
      const state: AppState = {
        onboarding_complete: true,
        identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' },
      }
      return new Response(JSON.stringify(state), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }
    throw new Error(`Unexpected request: ${String(url)}`)
  })
}

async function realAppGuardBeforeLoad() {
  const { Route } = await import('./_app')
  const beforeLoad = (Route as unknown as {
    options: { beforeLoad?: (context: { location: { href: string } }) => Promise<void> }
  }).options.beforeLoad
  if (!beforeLoad) throw new Error('Missing real beforeLoad on the _app route')
  return () => beforeLoad({ location: { href: RETURN_TO } })
}

describe('route guard — an ended sign-in found by app state (FR-097, spec line 403)', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
    sessionStorage.clear()
    window.location.hash = '#/'
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    sessionStorage.clear()
  })

  it('a stored username with identity.signed_in=false goes through forceLogout and leaves the neutral notice', async () => {
    // The browser WAS signed in: the stored username is the hasStoredSession
    // premise. The app state then reports the sign-in has ended.
    localStorage.setItem('omnipus_auth_username', 'admin')
    const fetchAtNetwork = replaceNetworkWithSignedOutState()
    vi.stubGlobal('fetch', fetchAtNetwork)
    const beforeLoad = await realAppGuardBeforeLoad()
    const { isForceLoggingOut, LOGOUT_REASON_KEY, consumeLoginNotice } = await import(
      '@/lib/authLogout'
    )

    await expect(beforeLoad()).rejects.toMatchObject({ status: 307, options: { to: '/login' } })
    // The forced way: the guard ran forceLogout (synchronously, before it
    // throws), with the expired reason — not a bare redirect.
    expect(
      isForceLoggingOut(),
      'FR-097/spec line 403: an ended sign-in found by app state must take the forced-logout path, not a silent redirect',
    ).toBe(true)
    expect(sessionStorage.getItem(LOGOUT_REASON_KEY)).toBe('expired')
    // The identity branch answers from app state alone: no token validation
    // request is made.
    expect(fetchAtNetwork.mock.calls.map(([url]) => String(url))).toEqual([STATE_URL])
    // The sign-in screen shows the neutral notice — no cause guessed, no
    // count sentences (nothing unsent on a fresh chat store).
    expect(
      consumeLoginNotice(),
      'FR-097: the neutral sign-out notice must reach the sign-in screen',
    ).toBe('You were signed out of this browser. Sign in to continue.')
  })
})
