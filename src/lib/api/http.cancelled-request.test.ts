// #1604 follow-up (CA ruling 2026-12-18, terminal-outcome.spec.ts:44): a fetch
// the page itself cancels — the page unloading/reloading, or the caller's
// abort — must be CLASSIFIED as a cancel by the request layer, not reported as
// the plain "network unavailable" transport error, and must still be thrown
// (never swallowed). A real network failure keeps the plain status-0 ApiError.
//
// Oracle (from the ruling, not from the implementation):
//   - cancelled/aborted  -> thrown ApiError carries code 'request_cancelled'
//   - real network error -> thrown ApiError carries NO cancel code
// Only fetch is doubled; the request layer, classification and error objects
// are the real ones. Page unload is driven by a real `pagehide` event.
//
// The pagehide flag is sticky module state, so every test imports ./http into
// a fresh module world (vi.resetModules) and dispatches pagehide only where
// the case needs it.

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
    const cause = new TypeError('Failed to fetch')
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw cause
    }))
    // The page starts unloading while the request is in flight.
    window.dispatchEvent(new Event('pagehide'))

    const error = await request('/state').then(() => undefined, (e: unknown) => e)

    expect(error, 'a cancel is still an exception, never swallowed').toBeInstanceOf(Error)
    const apiError = error as ApiError
    expect(apiError.code, 'classified as a CANCEL, not the plain network error').toBe('request_cancelled')
    expect(apiError.cause, 'the underlying fetch rejection is preserved for callers').toBe(cause)
  })

  it('a caller-aborted fetch (AbortError rejection) is cancel-classified even though no signal reaches the catch', async () => {
    const { request } = await importHttp()
    const controller = new AbortController()
    vi.stubGlobal('fetch', vi.fn(async () => {
      controller.abort()
      throw new DOMException('The operation was aborted.', 'AbortError')
    }))

    const error = await request('/state', { signal: controller.signal }).then(() => undefined, (e: unknown) => e)

    expect(error).toBeInstanceOf(Error)
    expect((error as ApiError).code).toBe('request_cancelled')
  })

  it('a caller-aborted signal with a plain TypeError rejection is cancel-classified too', async () => {
    const { request } = await importHttp()
    const controller = new AbortController()
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }))

    const pending = request('/state', { signal: controller.signal })
    controller.abort()

    const error = await pending.then(() => undefined, (e: unknown) => e)
    expect(error).toBeInstanceOf(Error)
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

  it('requestResponse — the raw-response path — cancel-classifies a pagehide cancellation the same way', async () => {
    const { requestResponse } = await importHttp()
    vi.stubGlobal('fetch', vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }))
    window.dispatchEvent(new Event('pagehide'))

    const error = await requestResponse('/state').then(() => undefined, (e: unknown) => e)

    expect(error).toBeInstanceOf(Error)
    expect((error as ApiError).code).toBe('request_cancelled')
  })
})
