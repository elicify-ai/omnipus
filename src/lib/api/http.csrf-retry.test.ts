// http.csrf-retry.test.ts — #1604 S1-R7-2 (founder: fix now, landing 1;
// decisions/2026-12-03-founder-1604-S1-residuals.md, security report
// landing1-sec-S1-r7-1bdeaf67a.md §2).
//
// ORACLE: the founder decision + the docs line (docs/notifications.md:38,
// "a change or delete that was still on its way is not applied to the next
// person") + §8.4.3's account rules. The failure the security report
// verified: user A's state-changing call (for example Clear all) answers
// 403 CSRF; A signs out and B signs in; withCsrfRetry replays the call with
// the CURRENT cookies, the server authenticates the replay as B, and B's
// notifications are cleared. The fix binds the replay to the account epoch
// the call started under: a user change before the re-mint or before the
// replay drops the replay and returns the ORIGINAL 403 — nothing applied,
// no silent success. Never the production code.
//
// SEAM: the public call path — request() for a state-changing method (the
// path every JSON API caller rides), with only the network boundary
// doubled (global fetch), the same process edge the planted-cookie tests
// use. The account signal is driven through the REAL accountEpoch module
// (the same instance http.ts reads); the auth store drives it in
// production (auth.ts), and the store-level pins live in
// notifications.account-switch.test.tsx.
//
// RED: on the pre-merge head cda5dae33 the replay fires regardless of the
// user change — the failing lines below are recorded in the red12 report.

import { beforeEach, describe, expect, it, vi } from 'vitest'

import { request, CSRF_HEADER_NAME } from './http'
import { accountChanged } from '@/lib/accountEpoch'

const CSRF_403_BODY = JSON.stringify({ error: 'csrf cookie missing' })

function csrfResponse(): Response {
  return new Response(CSRF_403_BODY, { status: 403, headers: { 'Content-Type': 'application/json' } })
}

function okResponse(): Response {
  return new Response(JSON.stringify({}), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

const calls: string[] = []
let resolvers: Array<(res: Response) => void> = []
let hangNext = 0

const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
  const href = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
  calls.push(new URL(href, 'http://localhost').pathname)
  if (hangNext > 0) {
    hangNext -= 1
    return new Promise<Response>((res) => resolvers.push(res))
  }
  return okResponse()
})

/** The next n fetch calls hang until released by index. */
function stage(n: number): void {
  hangNext += n
}

function release(index: number, answer: Response): void {
  resolvers[index](answer)
}

vi.stubGlobal('fetch', fetchMock)

function deleteNotifications(): Promise<unknown> {
  return request('/notifications', {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json', [CSRF_HEADER_NAME]: 'test-csrf' },
  })
}

beforeEach(() => {
  calls.length = 0
  resolvers = []
  hangNext = 0
  fetchMock.mockClear()
  // request()'s client-side CSRF gate needs the cookie PRESENT.
  document.cookie = 'csrf=csrf-retry-test; path=/'
})

describe('S1-R7-2: a CSRF replay is bound to the user it started for', () => {
  it('founder scenario: A’s Clear-all DELETE answers 403 after A signed out — no re-mint, no replay; the original 403 comes back', async () => {
    // The DELETE is in flight when the account changes.
    stage(1)
    const pending = deleteNotifications()
    expect(calls, 'setup: the DELETE went out').toEqual(['/api/v1/notifications'])

    // A signs out (the epoch moves; B may then sign in — for the transport
    // layer any change is the same: the cookies now belong to someone else).
    accountChanged(false)

    // The server’s CSRF 403 arrives for A’s call.
    release(0, csrfResponse())

    await expect(pending, 'the caller gets the original CSRF failure — never a silent success').rejects.toMatchObject({
      status: 403,
    })
    expect(
      calls,
      'BLOCKED: S1-R7-2 not implemented — the CSRF recovery ran for the next user (a /state re-mint and/or a replayed DELETE as B)',
    ).toEqual(['/api/v1/notifications'])
  })

  it('the user changes while the /state re-mint is in flight — the replay is dropped too', async () => {
    // Both the DELETE and the recovery GET hang.
    stage(2)
    const pending = deleteNotifications()
    release(0, csrfResponse())
    await vi.waitFor(() => expect(calls).toEqual(['/api/v1/notifications', '/api/v1/state']))

    // The account changes while the re-mint is still open.
    accountChanged(false)
    release(1, okResponse())

    await expect(pending, 'the original 403 is returned, not a replay result').rejects.toMatchObject({ status: 403 })
    expect(
      calls,
      'BLOCKED: S1-R7-2 second guard not implemented — the replayed DELETE went out under the next user’s session',
    ).toEqual(['/api/v1/notifications', '/api/v1/state'])
  })

  it('CONTROL: the same user, no switch — the recovery re-mints and replays once, and the call succeeds', async () => {
    // The first DELETE answers the CSRF 403; the same user is still signed
    // in, so the recovery runs and the replay succeeds.
    fetchMock.mockImplementationOnce(async (input: RequestInfo | URL) => {
      const href = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      calls.push(new URL(href, 'http://localhost').pathname)
      return csrfResponse()
    })
    const result = await deleteNotifications()
    expect(result).toEqual({})
    expect(
      calls,
      'the same-user recovery path is untouched: DELETE, /state re-mint, DELETE again',
    ).toEqual(['/api/v1/notifications', '/api/v1/state', '/api/v1/notifications'])
  })
})
