// @vitest-environment node
// Unit rows for the #1604 follow-up console-gate allowance (CA ruling
// 2026-12-18, terminal-outcome.spec.ts:44): the consoleErrors fixture may
// allow a 401 console error ONLY when the message's own location URL path is
// exactly /api/v1/auth/validate or /api/v1/auth/logout, and ONLY during the
// UI sign-in step. Keyed on the URL, never on the message text. A message
// with no location URL is always counted. Runs without a browser: the
// decision logic is pure, the Playwright shapes below are the documented
// Chromium console-message strings Playwright delivers to the fixture.
//
// Every row names its expected outcome; the mutation proof for the rows the
// CA named (no-location-URL, other-URL) is recorded in the lane report.

import { describe, expect, it } from 'vitest'
import {
  isAllowedSignInAuth401Error,
  isLoginRouteUrl,
  SIGN_IN_AUTH_401_ALLOWED_PATHS,
} from './sign-in-auth-401'

const CHROMIUM_401 = 'Failed to load resource: the server responded with a status of 401 (Unauthorized)'
const CHROMIUM_403 = 'Failed to load resource: the server responded with a status of 403 (Forbidden)'
const CHROMIUM_500 = 'Failed to load resource: the server responded with a status of 500 (Internal Server Error)'

const VALIDATE = 'http://127.0.0.1:8080/api/v1/auth/validate'
const LOGOUT = 'http://127.0.0.1:8080/api/v1/auth/logout'

describe('isAllowedSignInAuth401Error — the two by-design sign-in 401s inside the window are allowed', () => {
  it('a 401 whose location URL is /api/v1/auth/validate during the sign-in step is allowed', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, VALIDATE, true)).toBe(true)
  })

  it('a 401 whose location URL is /api/v1/auth/logout during the sign-in step is allowed', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, LOGOUT, true)).toBe(true)
  })
})

describe('isAllowedSignInAuth401Error — everything else is counted', () => {
  it('the same validate 401 OUTSIDE the window is counted', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, VALIDATE, false)).toBe(false)
  })

  it('the same logout 401 OUTSIDE the window is counted', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, LOGOUT, false)).toBe(false)
  })

  it('a 401 on any other URL inside the window is counted (/api/v1/state)', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, 'http://127.0.0.1:8080/api/v1/state', true)).toBe(false)
  })

  it('a 401 on the login endpoint inside the window is counted (login 200s by design)', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, 'http://127.0.0.1:8080/api/v1/auth/login', true)).toBe(false)
  })

  it('a 403 on the validate URL inside the window is counted (only 401 is allowed)', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_403, VALIDATE, true)).toBe(false)
  })

  it('a 500 on the logout URL inside the window is counted (only 401 is allowed)', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_500, LOGOUT, true)).toBe(false)
  })

  it('a message with NO location URL (undefined) is counted, even inside the window', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, undefined, true)).toBe(false)
  })

  it('a message with an EMPTY location URL is counted, even inside the window', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, '', true)).toBe(false)
  })

  it('message text identical to the allowed 401 but a different URL is counted', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, 'http://127.0.0.1:8080/api/v1/auth/whoami', true)).toBe(false)
  })

  it('a trailing-slash path is not the exact path and is counted', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, 'http://127.0.0.1:8080/api/v1/auth/validate/', true)).toBe(false)
  })

  it('an unparseable location URL is counted', () => {
    expect(isAllowedSignInAuth401Error(CHROMIUM_401, ':://not-a-url', true)).toBe(false)
  })

  it('a message on an allowed path with no status number in the text is counted (fail closed)', () => {
    expect(isAllowedSignInAuth401Error('Uncaught TypeError: cannot read properties of undefined', VALIDATE, true)).toBe(false)
  })
})

describe('isAllowedSignInAuth401Error — the endpoint is keyed on the URL, never on the text', () => {
  it('text that merely names the endpoints without their URL is counted', () => {
    expect(
      isAllowedSignInAuth401Error(
        'Request to /api/v1/auth/validate and /api/v1/auth/logout failed with 401',
        'http://127.0.0.1:8080/assets/index-abc123.js',
        true,
      ),
    ).toBe(false)
  })

  it('the allowed set is exactly the two by-design paths', () => {
    expect([...SIGN_IN_AUTH_401_ALLOWED_PATHS]).toEqual(['/api/v1/auth/validate', '/api/v1/auth/logout'])
  })
})

describe('isLoginRouteUrl — the UI sign-in step window', () => {
  it('the hash-routed login URL is inside the window', () => {
    expect(isLoginRouteUrl('http://127.0.0.1:8080/#/login')).toBe(true)
  })

  it('the hash-routed login URL with search params is inside the window', () => {
    expect(isLoginRouteUrl('http://127.0.0.1:8080/#/login?returned=1')).toBe(true)
  })

  it('a hash-routed app URL is outside the window', () => {
    expect(isLoginRouteUrl('http://127.0.0.1:8080/#/terminal')).toBe(false)
  })

  it('a plain app path is outside the window', () => {
    expect(isLoginRouteUrl('http://127.0.0.1:8080/settings')).toBe(false)
  })

  it('a path-form login URL is inside the window', () => {
    expect(isLoginRouteUrl('http://127.0.0.1:8080/login')).toBe(true)
  })

  it('an empty page URL is outside the window', () => {
    expect(isLoginRouteUrl('')).toBe(false)
  })

  it('about:blank is outside the window', () => {
    expect(isLoginRouteUrl('about:blank')).toBe(false)
  })
})
