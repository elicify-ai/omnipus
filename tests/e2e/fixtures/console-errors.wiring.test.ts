// #1604 follow-up (CHECK round 1, F2): the 23 rows in sign-in-auth-401.test.ts
// exercise the DECISION helper only — they cannot see the fixture CALLER. If
// console-errors.ts ever passed a constant `true` as the sign-in window, every
// helper row would still pass while the gate silently allowed a later
// validate/logout 401 on ANY route (the checker's surviving mutant M7).
//
// This file drives the REAL consoleErrors fixture wiring: the real listener
// attachment, the real per-event call
// `isAllowedSignInAuth401Error(text, msg.location().url, isLoginRouteUrl(page.url()))`,
// and the real teardown `expect(errors, "unexpected console errors")
// .toEqual([])` gate. Only @playwright/test's `test.extend`/`expect` are
// doubled (no browser): `extend` hands the fixtures object back unchanged, and
// vitest's expect stands in for Playwright's so the teardown assertion REALLY
// throws here. Oracle: CA ruling 2026-12-18 — a 401 on the two auth endpoints
// is allowed ONLY while the page is on the login route, judged per event from
// the page URL at the moment the message arrives.

import { afterEach, describe, expect, it, vi } from 'vitest'

vi.mock('@playwright/test', async () => {
  const { expect: vitestExpect } = await import('vitest')
  return {
    // The fixture file only calls base.extend(fixtures); handing the object
    // straight back exposes its fixture functions for direct driving.
    test: { extend: (fixtures: unknown) => fixtures },
    // The fixture's teardown gate runs THIS expect — vitest's, so a counted
    // error genuinely rejects with an AssertionError in this unit run.
    expect: vitestExpect,
  }
})

import { test as fixtureDefinitions } from './console-errors'

type Message = {
  type: () => string
  text: () => string
  location: () => { url?: string }
}
type FakePage = {
  url: () => string
  on: (event: string, callback: (msg: Message) => void) => void
}
type Fixture = (
  dependencies: { page: FakePage },
  use: (errors: string[]) => Promise<void>,
  info: { annotations: Array<{ type: string }> },
) => Promise<void>

const consoleErrorsFixture = (fixtureDefinitions as unknown as { consoleErrors: Fixture })
  .consoleErrors

const resource401 =
  'Failed to load resource: the server responded with a status of 401 (Unauthorized)'

function messageAt(url: string | undefined): Message {
  return { type: () => 'error', text: () => resource401, location: () => ({ url }) }
}

/** Drives the real fixture and returns the errors array the body observed. */
async function runRealFixture(
  page: FakePage,
  drive: (emit: (msg: Message) => void, errors: string[]) => void,
): Promise<{ countedDuringUse: string[]; teardown: unknown }> {
  let listener!: (msg: Message) => void
  const pageWithListener: FakePage = {
    url: page.url,
    on: (event, callback) => {
      expect(event, 'the fixture listens on the page console event').toBe('console')
      listener = callback
    },
  }
  let countedDuringUse: string[] = []
  const fixtureRun = consoleErrorsFixture(
    { page: pageWithListener },
    async (errors) => {
      drive((msg) => listener(msg), errors)
      countedDuringUse = [...errors]
    },
    { annotations: [] },
  )
  // The fixture's own teardown gate: rejects when any error was counted.
  const teardown = await fixtureRun.then(
    () => undefined,
    (error: unknown) => error,
  )
  return { countedDuringUse, teardown }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('consoleErrors — the real fixture wiring (#1604 follow-up, F2)', () => {
  it('allows the validate 401 while the page is on login and counts the SAME 401 once the page URL leaves login', async () => {
    let pageUrl = 'http://127.0.0.1:8080/#/login'
    const { countedDuringUse, teardown } = await runRealFixture(
      { url: () => pageUrl, on: () => undefined },
      (emit, errors) => {
        // During the UI sign-in step: the designed allowance.
        emit(messageAt('http://127.0.0.1:8080/api/v1/auth/validate'))
        expect(errors, 'on login the validate 401 is the designed allowance').toEqual([])
        // The page navigates into the app; the identical message must now be
        // counted — this is the wiring the 23 helper rows cannot see.
        pageUrl = 'http://127.0.0.1:8080/#/terminal'
        emit(messageAt('http://127.0.0.1:8080/api/v1/auth/validate'))
      },
    )

    expect(countedDuringUse, 'a validate 401 OFF login must be counted by the real wiring').toEqual([resource401])
    expect(teardown, 'the real teardown gate rejects a counted off-login 401').toMatchObject({
      name: 'AssertionError',
    })
  })

  it('counts a logout 401 off login, and a 401 with no location URL even on login (fail closed)', async () => {
    let pageUrl = 'http://127.0.0.1:8080/#/workspaces/ws-1/chat'
    const { countedDuringUse, teardown } = await runRealFixture(
      { url: () => pageUrl, on: () => undefined },
      (emit) => {
        // The second allowed endpoint, judged OUTSIDE the login route.
        emit(messageAt('http://127.0.0.1:8080/api/v1/auth/logout'))
        // Back on login, but a message with NO location URL is never allowed.
        pageUrl = 'http://127.0.0.1:8080/#/login'
        emit(messageAt(undefined))
      },
    )

    expect(
      countedDuringUse,
      'the logout 401 off login and the no-location 401 on login are both counted',
    ).toEqual([resource401, resource401])
    expect(teardown, 'the real teardown gate rejects both counted errors').toMatchObject({
      name: 'AssertionError',
    })
  })

  it('the real teardown gate resolves when only in-window auth 401s arrived', async () => {
    const pageUrl = 'http://127.0.0.1:8080/#/login'
    const { countedDuringUse, teardown } = await runRealFixture(
      { url: () => pageUrl, on: () => undefined },
      (emit) => {
        emit(messageAt('http://127.0.0.1:8080/api/v1/auth/validate'))
        emit(messageAt('http://127.0.0.1:8080/api/v1/auth/logout'))
      },
    )

    expect(countedDuringUse, 'both designed sign-in 401s on login are allowed').toEqual([])
    expect(teardown, 'the real teardown gate passes a clean window').toBeUndefined()
  })
})
