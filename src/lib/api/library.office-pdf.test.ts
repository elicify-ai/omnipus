// library.office-pdf.test.ts — epic #2034 landing 1, spec §10 T-18: the SPA's
// office bytes fetch (`fetchLibraryOfficePdf`, src/lib/api/library.ts, sibling
// of downloadLibraryFileVersioned).
//
// Oracles from office-library-pdf-route-spec.md only (§3.1, §5.3, FR-017,
// FR-019, FR-021, S-10, S-28):
//   - it builds GET /api/v1/library/{workspace_id}/office-pdf?path=<file> and
//     fetches with credentials: 'include' and an abort passthrough;
//   - it returns BYTES ONLY — no version token of any kind (addendum point 6:
//     the office path runs no version/ETag write logic, so `expect_version`
//     can never be produced on this path);
//   - a non-OK envelope becomes an ApiError carrying the server's sentence
//     and the machine code (FR-021's card feeds off it);
//   - the caller's abort rethrows as-is (the load effect tells "we cancelled"
//     apart from "this failed" by name === 'AbortError');
//   - a network failure maps to the same message the sibling fetch uses.
//
// RED reason: the function does not exist yet — the first assertion names it.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from './library'
import { ApiError } from '../api-error'

const SENTENCE = 'Office preview is not set up. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>".'

function okPdfResponse(): Response {
  return new Response(new Uint8Array([1, 2, 3, 4]), {
    status: 200,
    headers: { 'content-type': 'application/pdf' },
  })
}

function envelopeResponse(status: number): Response {
  return new Response(JSON.stringify({ error: SENTENCE, code: 'office_preview_not_set_up' }), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

/** The function under test, resolved defensively: it does not exist yet, and
 *  naming that absence IS the RED (the same convention as the Go pack's
 *  "BLOCKED: <what> not implemented" fatals — never a silent skip). */
function officePdfFetch(): (ws: string, path: string, signal?: AbortSignal) => Promise<ArrayBuffer> {
  const fn = (api as unknown as { fetchLibraryOfficePdf?: unknown }).fetchLibraryOfficePdf
  expect(
    typeof fn,
    'BLOCKED: fetchLibraryOfficePdf is not implemented — required by spec §5.3/§6 row 12 (RED reason: missing symbol)',
  ).toBe('function')
  return fn as (ws: string, path: string, signal?: AbortSignal) => Promise<ArrayBuffer>
}

describe('fetchLibraryOfficePdf (epic #2034, T-18)', () => {
  beforeEach(() => {
    document.cookie = 'csrf=office-pdf-fetch; path=/'
  })

  afterEach(() => {
    vi.restoreAllMocks()
    document.cookie = 'csrf=; max-age=0; path=/'
  })

  it('builds the office route URL, sends credentials, passes the abort signal through, and returns bytes only', async () => {
    const controller = new AbortController()
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(okPdfResponse())

    const result = await officePdfFetch()('ws1', 'reports/report.docx', controller.signal)

    expect(fetchSpy).toHaveBeenCalledTimes(1)
    const [url, init] = fetchSpy.mock.calls[0] as [string, RequestInit]
    expect(url).toBe('/api/v1/library/ws1/office-pdf?path=' + encodeURIComponent('reports/report.docx'))
    expect(init.credentials).toBe('include')
    expect(init.signal).toBe(controller.signal)

    // Bytes only, no version token (FR-019/S-28): the result is the raw
    // bytes and carries no `version` field — contrast downloadLibraryFileVersioned's
    // { data, version } shape, which is exactly what the office path must NOT
    // produce.
    expect(result).toBeInstanceOf(ArrayBuffer)
    expect(Object.keys(result as unknown as object)).toEqual([])
    expect('version' in (result as unknown as object)).toBe(false)

    // The bytes THEMSELVES (test-analysis finding F3, FR-017/FR-021): the
    // function must return exactly the response body — shape assertions
    // alone would accept an unrelated buffer of the right type, and a broken
    // byte handoff would stop every Office file from opening while this
    // suite stayed green. Dies on: any substitution between the response
    // body and the returned ArrayBuffer.
    expect(new Uint8Array(result)).toEqual(new Uint8Array([1, 2, 3, 4]))
  })

  it('a non-OK envelope rejects with the server sentence and the machine code (FR-021)', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(envelopeResponse(503))

    const error = await officePdfFetch()('ws1', 'report.docx').then(
      () => undefined,
      (e: unknown) => e,
    )

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).status).toBe(503)
    expect((error as ApiError).userMessage).toBe(SENTENCE)
    expect((error as ApiError).code).toBe('office_preview_not_set_up')
  })

  it('the caller abort rethrows as-is — never relabelled as a network failure', async () => {
    const controller = new AbortController()
    const cause = new DOMException('The operation was aborted.', 'AbortError')
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(cause)

    await expect(officePdfFetch()('ws1', 'report.docx', controller.signal)).rejects.toBe(cause)
  })

  it('a network error maps to the connection message (the sibling fetch contract)', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('network error'))

    const error = await officePdfFetch()('ws1', 'report.docx').then(
      () => undefined,
      (e: unknown) => e,
    )

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).status).toBe(0)
    expect((error as ApiError).userMessage).toBe('Network unavailable. Check your connection.')
  })
})
