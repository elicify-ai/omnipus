// FR-104 / FR-097's return rule through the REAL route guard, network-only
// seam, in a NEW file (steer 7: new tests in a new file — the existing
// -authenticatedBeforeLoad.real.test.ts rows stand untouched).
//
// Oracle (the spec, never the code): after the forced sign-out the person
// returns to the page they were GOING TO — "after signing in again it
// returns to the place it was on" (spec line 403; FR-104's captureLoginReturn
// path). On the confirmed-401 path the guard remembers the navigation's
// target; forceLogout — which remembers the CURRENT hash as the return place
// (FR-104) — must not overwrite it.
//
// The row drives the two paths apart: the browser sits on a DIFFERENT hash
// than the navigation target. The target must win.
//
// RED on the parent of e3129f399 (deece1526): the guard remembered the target
// first, then forceLogout's own hash capture replaced it — the person would
// land on the stale hash instead of the page they asked for.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const NAVIGATION_TARGET = '/workspaces/ws-9/chat?panel=calendar'
const STALE_HASH_PATH = '/settings?tab=about'
const STATE_URL = '/api/v1/state'
const VALIDATE_URL = '/api/v1/auth/validate'

function replaceNetworkWithConfirmed401() {
  return vi.fn(async (url: string | URL) => {
    if (String(url) === STATE_URL) return new Response(null, { status: 503 })
    if (String(url) === VALIDATE_URL) return new Response(null, { status: 401 })
    throw new Error(`Unexpected request: ${String(url)}`)
  })
}

async function realAppGuardBeforeLoad() {
  const { Route } = await import('./_app')
  const beforeLoad = (Route as unknown as {
    options: { beforeLoad?: (context: { location: { href: string } }) => Promise<void> }
  }).options.beforeLoad
  if (!beforeLoad) throw new Error('Missing real beforeLoad on the _app route')
  return () => beforeLoad({ location: { href: NAVIGATION_TARGET } })
}

describe('route guard — the navigation target wins the return place on the confirmed-401 path', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
    sessionStorage.clear()
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
    sessionStorage.clear()
  })

  it('a confirmed 401 keeps the navigation target as the return place, not the old hash', async () => {
    // A returning browser with a stored session, sitting on a different page
    // than the one this navigation is going to.
    localStorage.setItem('omnipus_auth_username', 'admin')
    window.location.hash = `#${STALE_HASH_PATH}`
    const fetchAtNetwork = replaceNetworkWithConfirmed401()
    vi.stubGlobal('fetch', fetchAtNetwork)
    const beforeLoad = await realAppGuardBeforeLoad()
    const { consumeLoginReturn } = await import('./-loginReturn')

    await expect(beforeLoad()).rejects.toMatchObject({ status: 307, options: { to: '/login' } })
    // The confirmed-401 path ran: app state was unreachable, then the token
    // check refused.
    expect(fetchAtNetwork.mock.calls.map(([url]) => String(url))).toEqual([STATE_URL, VALIDATE_URL])
    expect(
      consumeLoginReturn(),
      'FR-104: the return place is the page the navigation was going to — forceLogout must not overwrite it with the old hash',
    ).toBe(NAVIGATION_TARGET)
  })
})
