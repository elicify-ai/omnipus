// #1604 follow-up (CA ruling 2026-12-18, terminal-outcome.spec.ts:44): the
// e2e console gate may allow a 401 console error ONLY when the message's own
// location URL path is exactly /api/v1/auth/validate or /api/v1/auth/logout,
// and ONLY during the UI sign-in step. The sign-out-first design (S1-R7-2,
// founder decision 2026-12-03) makes those two 401s CORRECT while the browser
// sits on the login screen: the login screen's startup check dials GET
// /auth/validate, and signIn() signs out first, so POST /auth/logout answers
// 401 for a signed-out browser.
//
// The allowance is keyed on the message's own location URL, never on text
// patterns — a text regex here would blind the gate to real errors that
// merely share the wording (the same reason CONSOLE_ERROR_ALLOWLIST in
// console-errors.ts is a last resort). A message with NO location URL is
// never allowed.
//
// This module is deliberately free of any @playwright/test import so a unit
// test can exercise the decision without a browser
// (sign-in-auth-401.test.ts, @vitest-environment node — same pattern as
// ask-user-cleanup.test.ts).

/** The only console-error location-URL paths whose 401 the gate may allow. */
export const SIGN_IN_AUTH_401_ALLOWED_PATHS: readonly string[] = [
  '/api/v1/auth/validate',
  '/api/v1/auth/logout',
]

/**
 * True while the browser is on the login route — the UI sign-in step. The SPA
 * is hash-routed (`#/login`); the plain-path form is accepted too so the check
 * does not silently break if routing mode ever changes. Search params on the
 * login route do not leave the step; any other route does.
 */
export function isLoginRouteUrl(rawUrl: string): boolean {
  if (typeof rawUrl !== 'string' || rawUrl === '') return false
  try {
    const url = new URL(rawUrl)
    if (url.pathname === '/login') return true
    return url.hash === '#/login' || url.hash.startsWith('#/login?')
  } catch {
    return false
  }
}

/**
 * The single decision the consoleErrors fixture asks per error message:
 * may THIS error be allowed?
 *
 * `text` is `ConsoleMessage.text()`, `locationUrl` is
 * `ConsoleMessage.location().url` (undefined/'' when the message has no
 * location — never allowed), and `signInWindowOpen` is the caller's window
 * verdict (`isLoginRouteUrl(page.url())` in the fixture).
 *
 * The status code exists only in the message text ("Failed to load resource:
 * the server responded with a status of 401 (Unauthorized)") — Playwright's
 * ConsoleMessage carries no status field. The ENDPOINT is keyed on the URL;
 * the status is read as the first standalone 3-digit number in the text and
 * must be exactly 401. A message with no number is not positively identified
 * and is counted (fail closed).
 */
export function isAllowedSignInAuth401Error(
  text: string,
  locationUrl: string | undefined | null,
  signInWindowOpen: boolean,
): boolean {
  if (!signInWindowOpen) return false
  if (typeof locationUrl !== 'string' || locationUrl === '') return false
  let pathname: string
  try {
    pathname = new URL(locationUrl).pathname
  } catch {
    return false
  }
  if (!SIGN_IN_AUTH_401_ALLOWED_PATHS.includes(pathname)) return false
  const status = text.match(/\b(\d{3})\b/)?.[1]
  return status === '401'
}
