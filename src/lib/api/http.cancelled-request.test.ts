// #1604 follow-up (CA ruling 2026-12-18, terminal-outcome.spec.ts:44): a fetch
// the page itself cancels — the page unloading/reloading, or the caller's
// abort — must be CLASSIFIED as a cancel by the request layer, not reported as
// the plain "network unavailable" transport error, and must still be thrown
// (never swallowed). A real network failure keeps the plain status-0 ApiError.
//
// Oracle (from the ruling, not from the implementation):
//   - cancelled/aborted  -> thrown ApiError carries code 'request_cancelled'
//   - real network error -> thrown ApiError carries NO cancel code
// Every cancel row asserts the FULL cancellation contract (fix round 1, F3):
// the real ApiError class, status 0, the verbatim transport message, the
// code, and the preserved cause — a cancel that kept its code but lost its
// status-0 identity must fail these rows, not just a dropped code.
// Only fetch is doubled; the request layer, classification and error objects
// are the real ones. Page unload is driven by a real `pagehide` event.
//
// The unload state is module state, so every row imports ./http into a fresh
// module world (vi.resetModules in beforeEach). WITHIN a row there is no
// reset: the pagehide/pageshow steps of a row must run against the same
// module instance the request was started in (fix round 1 — the cancel label
// belongs to the request, so the restore row needs pagehide, pageshow and the
// new failure in ONE world; and a cancelled request must genuinely be IN
// FLIGHT when pagehide fires, not merely started afterwards).

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
// Type-only import: ApiError lives in ../api-error (./http imports it, not
// re-exports it). A type import is erased at runtime, so it cannot bind the
// test to a stale module world across vi.resetModules().
import type { ApiError } from '../api-error'

beforeEach(() => {
  vi.resetModules()
  document.cookie = 'csrf=cancelled-request-test; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.cookie = 'csrf=; max-age=0; path=/'
})

async function importHttp() {
  return await import('./http')
}

describe('request — a fetch cancelled by the page itself (#1604 follow-up)', () => {
  it('a pagehide-cancelled fetch (TypeError, as a reload produces) rejects with a cancel-classified ApiError that still carries the cause', async () => {
    const { request } = await importHttp()
    const { ApiError } = await import('../api-error')
    // A fetch the browser still holds open: the request must be genuinely IN
    // FLIGHT when pagehide fires (fix round 1 — the previous setup dispatched
    // pagehide before the request existed, so it never exercised the
    // in-flight case it claimed).
    let rejectFetch!: (cause: unknown) => void
    const fetchMock = vi.fn(
      () =>
        new Promise<Response>((_resolve, reject) => {
          rejectFetch = reject
        }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const cause = new TypeError('Failed to fetch')

    const pending = request('/state')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    // The page starts unloading while the request is in flight.
    window.dispatchEvent(new Event('pagehide'))
    rejectFetch(cause)

    const error = await pending.then(() => undefined, (e: unknown) => e)

    expect(error, 'a cancel is still an exception, never swallowed').toBeInstanceOf(Error)
    // Exact cancellation contract: the real ApiError class, the UNCHANGED
    // status-0 transport identity and message, the cancel code on top, and
    // the original cause (fix round 1, F3).
    expect(error, 'the thrown object is the real ApiError class').toBeInstanceOf(ApiError)
    const apiError = error as ApiError
    expect(apiError.status, 'a cancel keeps the status-0 transport identity').toBe(0)
    expect(apiError.message, 'a cancel keeps the transport message verbatim').toBe('Network unavailable. Check your connection.')
    expect(apiError.code, 'classified as a CANCEL, not the plain network error').toBe('request_cancelled')
    expect(apiError.cause, 'the underlying fetch rejection is preserved for callers').toBe(cause)
  })

  it('a caller-aborted fetch (AbortError rejection) is cancel-classified even though no signal reaches the catch', async () => {
    const { request } = await importHttp()
    const { ApiError } = await import('../api-error')
    const controller = new AbortController()
    vi.stubGlobal('fetch', vi.fn(async () => {
      controller.abort()
      throw new DOMException('The operation was aborted.', 'AbortError')
    }))

    const error = await request('/state', { signal: controller.signal }).then(() => undefined, (e: unknown) => e)

    expect(error).toBeInstanceOf(Error)
    expect(error, 'the thrown object is the real ApiError class').toBeInstanceOf(ApiError)
    expect((error as ApiError).status, 'a cancel keeps the status-0 transport identity').toBe(0)
    expect((error as ApiError).message, 'a cancel keeps the transport message verbatim').toBe('Network unavailable. Check your connection.')
    expect((error as ApiError).code).toBe('request_cancelled')
  })

  it('a caller-aborted signal with a plain TypeError rejection is cancel-classified too', async () => {
    const { request } = await importHttp()
    const { ApiError } = await import('../api-error')
    const controller = new AbortController()
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }))

    const pending = request('/state', { signal: controller.signal })
    controller.abort()

    const error = await pending.then(() => undefined, (e: unknown) => e)
    expect(error).toBeInstanceOf(Error)
    expect(error, 'the thrown object is the real ApiError class').toBeInstanceOf(ApiError)
    expect((error as ApiError).status, 'a cancel keeps the status-0 transport identity').toBe(0)
    expect((error as ApiError).message, 'a cancel keeps the transport message verbatim').toBe('Network unavailable. Check your connection.')
    expect((error as ApiError).code).toBe('request_cancelled')
  })

  it('a real network failure with no pagehide and no abort keeps the plain network error (control, unchanged behaviour)', async () => {
    const { request } = await importHttp()
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }))

    const error = await request('/state').then(() => undefined, (e: unknown) => e)

    expect(error, 'a real network failure is still a thrown ApiError').toMatchObject({ name: 'ApiError', status: 0 })
    const apiError = error as ApiError
    expect(apiError.status).toBe(0)
    expect(apiError.code, 'and it is NOT classified as a cancel').toBeUndefined()
    expect(apiError.isNetworkError()).toBe(true)
    expect(apiError.userMessage).toBe('Network unavailable. Check your connection.')
  })

  it('a NEW failing request after a persisted pagehide + pageshow restore is NOT a cancel (bfcache restore, fix round 1)', async () => {
    const { request } = await importHttp()
    const { ApiError, isRequestCancelledError } = await import('../api-error')
    // One module world for the whole row: the page went into the back/forward
    // cache (persisted pagehide) and was restored (persisted pageshow) BEFORE
    // this request started — so nothing cancelled THIS request, and a genuine
    // failure of it must keep the plain transport error.
    const restore = (type: 'pagehide' | 'pageshow'): Event =>
      Object.assign(new Event(type), { persisted: true })
    window.dispatchEvent(restore('pagehide'))
    window.dispatchEvent(restore('pageshow'))

    const cause = new TypeError('Failed to fetch')
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw cause
    }))

    const error = await request('/state').then(() => undefined, (e: unknown) => e)

    expect(error).toBeInstanceOf(ApiError)
    const apiError = error as InstanceType<typeof ApiError>
    expect(isRequestCancelledError(error), 'a restore is not a cancellation of this NEW request').toBe(false)
    expect(apiError.code).toBeUndefined()
    expect(apiError.status, 'the status-0 transport classification is unchanged').toBe(0)
    expect(apiError.cause).toBe(cause)
  })

  it('requestResponse — the raw-response path — cancel-classifies a pagehide cancellation the same way', async () => {
    const { requestResponse } = await importHttp()
    const { ApiError } = await import('../api-error')
    // In flight first, then pagehide (same temporal shape as the JSON row).
    let rejectFetch!: (cause: unknown) => void
    const fetchMock = vi.fn(
      () =>
        new Promise<Response>((_resolve, reject) => {
          rejectFetch = reject
        }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const cause = new TypeError('Failed to fetch')

    const pending = requestResponse('/state')
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    window.dispatchEvent(new Event('pagehide'))
    rejectFetch(cause)

    const error = await pending.then(() => undefined, (e: unknown) => e)

    expect(error).toBeInstanceOf(Error)
    expect(error, 'the thrown object is the real ApiError class').toBeInstanceOf(ApiError)
    expect((error as ApiError).status, 'a cancel keeps the status-0 transport identity').toBe(0)
    expect((error as ApiError).message, 'a cancel keeps the transport message verbatim').toBe('Network unavailable. Check your connection.')
    expect((error as ApiError).code).toBe('request_cancelled')
    expect((error as ApiError).cause, 'the underlying fetch rejection is preserved for callers').toBe(cause)
  })
})
