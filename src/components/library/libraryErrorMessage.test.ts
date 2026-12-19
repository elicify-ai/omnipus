// RED pack for epic #2082 — US-8, the ONE Library error rule (BS-31,
// FR-014): getLibraryErrorMessage shows the server's own reason ONLY for a
// 4xx answer that carries one, and the generic text for a 5xx, a network
// error, a body that is not JSON, or an empty server reason. Dataset D-3
// (spec section 10.4) — every expected string below is taken from the spec's
// rule and the app's documented generic texts in src/lib/api-error.ts
// (defaultUserMessage), never from running the code.
//
// FR-014 also forbids a SECOND copy of this rule (the #2085 pack's local
// knowledge-box check); that half is a diff property the checker greps for,
// not a unit test.
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/lib/api'
import { getLibraryErrorMessage } from './libraryErrorMessage'

/** The app's own generic texts (api-error.ts::defaultUserMessage) — the
 *  "generic text" the spec's D-3 rows mean. */
const GENERIC_5XX = 'The server is unavailable. Please try again in a moment.'
const GENERIC_4XX = 'The request was rejected by the server.'
const GENERIC_NETWORK = 'Network unavailable. Check your connection.'

/**
 * Builds an ApiError the way ApiError.fromResponse leaves it for a status:
 * "known" statuses (the 4xx set and every 5xx) carry the generic
 * defaultUserMessage as userMessage and retain the raw body on `.body`;
 * unknown 4xx carry the 4xx-band generic. Mirrors api-error.ts's documented
 * fromResponse contract so the table exercises the real caller shape.
 */
function apiError(status: number, body?: string): ApiError {
  const known = new Set([0, 401, 403, 404, 408, 409, 410, 413, 429]).has(status) || (status >= 500 && status < 600)
  const userMessage =
    status === 0
      ? GENERIC_NETWORK
      : known && status >= 500 && status < 600
        ? GENERIC_5XX
        : status === 404
          ? 'The requested resource was not found.'
          : GENERIC_4XX
  return new ApiError(status, userMessage, body === undefined ? undefined : { body })
}

describe('getLibraryErrorMessage — the one Library error rule (D-3)', () => {
  // D-3 row 1: a 4xx WITH a server reason shows that reason.
  it('shows the server reason for a 400 with a body error (D-3 row 1)', () => {
    const message = getLibraryErrorMessage(apiError(400, JSON.stringify({ error: 'bad path' })), 'fallback')
    expect(message).toBe('bad path')
  })

  // D-3 row 2: a 404 workspace-not-found body is a 4xx — the server reason.
  it('shows the server reason for a 404 workspace-not-found body (D-3 row 2)', () => {
    const message = getLibraryErrorMessage(apiError(404, JSON.stringify({ error: 'workspace not found' })), 'fallback')
    expect(message).toBe('workspace not found')
  })

  // D-3 row 3: the mkdir guidance is reworded into UI terms WITHOUT dropping
  // the directory name (the load-bearing part).
  it('rewords the raw mkdir API path and keeps the directory name (D-3 row 3)', () => {
    const body = JSON.stringify({
      error:
        'destination directory "x" does not exist - create it first with POST /library/{workspace_id}/mkdir',
    })
    const message = getLibraryErrorMessage(apiError(404, body), 'fallback')
    expect(message).toContain('"x"')
    expect(message).not.toContain('POST /library')
    expect(message).not.toContain('{workspace_id}')
    expect(message).toContain('create it first using New Folder')
  })

  // D-3 row 4 — THE RED ROW: a 5xx with a body shows the GENERIC text, never
  // the body (FR-014: "the server reason only for 4xx"). The server's 5xx
  // bodies name internals ("internal path /srv/x") that must not reach a
  // person.
  it('shows the generic text, not the body, for a 500 with a body error (D-3 row 4)', () => {
    const message = getLibraryErrorMessage(apiError(500, JSON.stringify({ error: 'internal path /srv/x' })), 'fallback')
    expect(message).toBe(GENERIC_5XX)
    expect(message).not.toContain('/srv/x')
  })

  // D-3 row 5: a 503 without a body — generic.
  it('shows the generic text for a 503 without a body (D-3 row 5)', () => {
    const message = getLibraryErrorMessage(apiError(503), 'fallback')
    expect(message).toBe(GENERIC_5XX)
  })

  // D-3 row 6: a network error (transport failure, no server answer) — generic.
  it('shows the generic text for a network error (D-3 row 6)', () => {
    const message = getLibraryErrorMessage(apiError(0), 'fallback')
    expect(message).toBe(GENERIC_NETWORK)
  })

  // D-3 row 7: a 400 whose body is not JSON — no recoverable server reason,
  // so the generic text.
  it('shows the generic text when the body is not JSON (D-3 row 7)', () => {
    const message = getLibraryErrorMessage(apiError(400, '<html>gateway exploded</html>'), 'fallback')
    expect(message).toBe(GENERIC_4XX)
  })

  // D-3 row 8: a body whose `error` is the empty string carries no reason —
  // the generic text, not an empty line.
  it('shows the generic text when the server error field is empty (D-3 row 8)', () => {
    const message = getLibraryErrorMessage(apiError(499, JSON.stringify({ error: '' })), 'fallback')
    expect(message).toBe(GENERIC_4XX)
  })

  // Non-ApiError throws (a bug surface, not a server answer) fall through to
  // the caller's fallback — the same "generic" family, never undefined.
  it('falls back to the caller text for a non-ApiError throw', () => {
    const message = getLibraryErrorMessage(new TypeError('fetch failed'), 'fallback')
    expect(message).toBe('fetch failed')
    expect(getLibraryErrorMessage('not an error at all', 'fallback')).toBe('fallback')
  })
})
