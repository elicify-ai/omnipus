import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AppState } from './generated/schemas'

const STATE_URL = '/api/v1/state'
const LIBRARY_URL = '/api/v1/library/ws1/content?path=notes.md'
const BODY_ERROR = 'Response is not valid JSON'

function streamingAnswer() {
  let started!: () => void
  const reading = new Promise<void>(resolve => { started = resolve })
  let fail!: (reason: Error) => void
  let sentPrefix = false
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      fail = reason => controller.error(reason)
    },
    pull(controller) {
      if (sentPrefix) return
      sentPrefix = true
      controller.enqueue(new TextEncoder().encode('{"'))
      started()
    },
  }, { highWaterMark: 0 })
  return {
    reading,
    fail,
    response: new Response(stream, { status: 200, headers: { 'Content-Type': 'application/json' } }),
  }
}

type Call = () => Promise<unknown>

async function startBodyRead(method: string, url: string, run: Call, retryResponse?: () => Response) {
  const body = streamingAnswer()
  const fetchAtNetwork = vi.fn(async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const request = input instanceof Request ? input : undefined
    const address = new URL(request?.url ?? String(input), window.location.origin)
    const actualMethod = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    if (actualMethod !== method || address.pathname + address.search !== url) {
      throw new Error(`Unexpected request: ${actualMethod} ${address.pathname}${address.search}`)
    }
    return fetchAtNetwork.mock.calls.length > 1 && retryResponse ? retryResponse() : body.response
  })
  vi.stubGlobal('fetch', fetchAtNetwork)
  const call = run()
  let state: 'reading' | 'resolved' | 'rejected' = 'reading'
  const outcome = call.then(
    value => { state = 'resolved'; return { kind: 'resolved', value } as const },
    (error: unknown) => { state = 'rejected'; return { kind: 'rejected', error } as const },
  )
  const first = await Promise.race([body.reading.then(() => 'body reader started' as const), outcome])
  expect(first, `${method} ${url} must actually start consuming the 200 body`).toBe('body reader started')
  expect(fetchAtNetwork).toHaveBeenCalledTimes(1)
  return { ...body, outcome, state: () => state, fetchAtNetwork }
}

async function expectPageCancellation(read: Awaited<ReturnType<typeof startBodyRead>>, cause: Error) {
  const { ApiError } = await import('../api-error')
  const { getApiSchemaErrorCount } = await import('./http')
  const outcome = await read.outcome
  expect(outcome, 'an interrupted answer must reject, not return an empty success').toEqual({
    kind: 'rejected', error: expect.any(ApiError),
  })
  if (outcome.kind !== 'rejected' || !(outcome.error instanceof ApiError)) throw new Error('Expected a cancelled ApiError')
  expect(outcome.error).toMatchObject({ status: 0, code: 'request_cancelled' })
  expect(outcome.error.cause, 'the same body-read cause must survive').toBe(cause)
  expect(getApiSchemaErrorCount(), 'a cut-off body is not a schema error').toBe(0)
  expect(outcome.error.answerCutOff, 'a cancelled response body must be marked as a cut-off answer').toBe(true)
}

async function expectOrdinaryFailure(read: Awaited<ReturnType<typeof startBodyRead>>, schemaCount: number, noSchema: boolean) {
  const { ApiSchemaError, getApiSchemaErrorCount } = await import('./http')
  const outcome = await read.outcome
  if (noSchema) {
    expect(outcome, 'an optional body retains its ordinary empty-response handling').toEqual({ kind: 'resolved', value: undefined })
  } else {
    expect(outcome).toEqual({ kind: 'rejected', error: expect.any(ApiSchemaError) })
    expect(outcome).toMatchObject({ error: { zodIssues: [{ path: [], message: BODY_ERROR }] } })
  }
  expect(getApiSchemaErrorCount()).toBe(schemaCount)
}

const sites: Array<{ name: string; method: string; url: string; run: Call; noSchema?: true }> = [
  { name: 'JSON request', method: 'GET', url: STATE_URL, run: async () => (await import('./auth')).fetchAppState() },
  { name: 'write without a schema', method: 'DELETE', url: '/api/v1/tasks/task1', run: async () => (await import('./tasks')).deleteTask('task1'), noSchema: true },
  { name: 'provider catalog', method: 'GET', url: '/api/v1/providers/catalog', run: async () => (await import('./providers')).fetchProvidersCatalog() },
  { name: 'versioned Library read', method: 'GET', url: LIBRARY_URL, run: async () => (await import('./library')).fetchLibraryContentVersioned('ws1', 'notes.md') },
  {
    name: 'versioned Library write', method: 'PUT', url: '/api/v1/library/ws1/content',
    run: async () => (await import('./library')).putLibraryContent('ws1', { path: 'notes.md', content: 'x', expect_version: 'v1' }),
  },
]

const fire = (event: 'beforeunload' | 'pagehide') => { window.dispatchEvent(new Event(event)) }
const interrupted = () => new TypeError('Response body stream disconnected')

beforeEach(() => {
  vi.resetModules()
  document.cookie = 'csrf=body-read-test; path=/'
  localStorage.clear()
  sessionStorage.clear()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
})

describe.each(sites)('$name — body read while leaving a page', ({ method, url, run, noSchema }) => {
  const begin = () => startBodyRead(method, url, run)

  it('rejects with a cancel and the original cause when pagehide comes first', async () => {
    const read = await begin()
    const cause = interrupted()
    fire('pagehide')
    read.fail(cause)
    await expectPageCancellation(read, cause)
  })

  it('reports the ordinary outcome immediately after beforeunload, even if pagehide follows', async () => {
    const read = await begin()
    vi.useFakeTimers()
    fire('beforeunload')
    read.fail(interrupted())

    await vi.advanceTimersByTimeAsync(0)
    expect(read.state(), 'the ordinary outcome must settle without waiting for pagehide').toBe(noSchema ? 'resolved' : 'rejected')
    const schemaCount = noSchema ? 0 : 1
    await expectOrdinaryFailure(read, schemaCount, noSchema === true)

    fire('pagehide')
    await vi.advanceTimersByTimeAsync(0)
    await expectOrdinaryFailure(read, schemaCount, noSchema === true)
  })

  it('keeps the ordinary handling when the page never announced a leave', async () => {
    const read = await begin()
    vi.useFakeTimers()
    read.fail(interrupted())
    await vi.advanceTimersByTimeAsync(0)
    expect(read.state()).toBe(noSchema ? 'resolved' : 'rejected')
    await expectOrdinaryFailure(read, noSchema ? 0 : 1, noSchema === true)
  })

  it('rethrows an AbortError from the body by identity without counting it', async () => {
    const read = await begin()
    const cause = new DOMException('The caller stopped reading.', 'AbortError')
    read.fail(cause)
    const outcome = await read.outcome
    expect(outcome.kind).toBe('rejected')
    if (outcome.kind !== 'rejected') throw new Error('Expected the aborted read to reject')
    expect(outcome.error).toBe(cause)
    const { getApiSchemaErrorCount } = await import('./http')
    expect(getApiSchemaErrorCount()).toBe(0)
  })
})

async function restorePage() {
  // The page must already be listening when it enters the back/forward cache.
  await import('./http')
  window.dispatchEvent(Object.assign(new Event('pagehide'), { persisted: true }))
  window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true }))
}

describe.each(sites)('$name — body read after a page restore', ({ method, url, run, noSchema }) => {
  it('keeps the ordinary outcome when the restored page has not left again', async () => {
    await restorePage()
    const read = await startBodyRead(method, url, run)
    vi.useFakeTimers()
    read.fail(interrupted())

    await vi.advanceTimersByTimeAsync(0)
    expect(read.state()).toBe(noSchema ? 'resolved' : 'rejected')
    await expectOrdinaryFailure(read, noSchema ? 0 : 1, noSchema === true)
    expect(read.fetchAtNetwork).toHaveBeenCalledTimes(1)

    if (method === 'PUT') {
      const { shouldRetryMutation } = await import('../queryClient')
      const outcome = await read.outcome
      if (outcome.kind !== 'rejected') throw new Error('Expected the Library write to reject')
      expect(shouldRetryMutation(0, outcome.error), 'an ordinary schema error is not retried').toBe(false)
    }
  })
})

it('marks a restored page’s answer as cut off when the page leaves again during the body read', async () => {
  await restorePage()
  const { fetchAppState } = await import('./auth')
  const read = await startBodyRead('GET', STATE_URL, fetchAppState)
  const cause = interrupted()
  fire('pagehide')
  read.fail(cause)
  await expectPageCancellation(read, cause)
})

it('preserves a caller signal’s abort cause while the JSON body is being read', async () => {
  const { getApiSchemaErrorCount, request } = await import('./http')
  const controller = new AbortController()
  const read = await startBodyRead('GET', STATE_URL, () => request('/state', { signal: controller.signal }, AppState))
  expect(read.fetchAtNetwork.mock.calls[0]?.[1]?.signal).toBe(controller.signal)
  const cause = interrupted()
  controller.signal.addEventListener('abort', () => read.fail(cause), { once: true })
  controller.abort(cause)
  const outcome = await read.outcome
  expect(outcome.kind).toBe('rejected')
  if (outcome.kind !== 'rejected') throw new Error('Expected the caller-aborted read to reject')
  expect(outcome.error).toBe(cause)
  expect(getApiSchemaErrorCount()).toBe(0)
})

describe('mutation retries for cancelled requests', () => {
  it('does not retry a cancellation marked as a cut-off answer', async () => {
    const { ApiError } = await import('../api-error')
    const { shouldRetryMutation } = await import('../queryClient')
    // Give the policy the same marked error even on versions whose constructor lacks the option.
    const error = Object.assign(new ApiError(0, undefined, { code: 'request_cancelled' }), { answerCutOff: true })
    expect(shouldRetryMutation(0, error), 'a write may have succeeded before its answer was cut off').toBe(false)
  })

  it('still retries a cancellation without a cut-off answer marker', async () => {
    const { ApiError } = await import('../api-error')
    const { shouldRetryMutation } = await import('../queryClient')
    const error = new ApiError(0, undefined, { code: 'request_cancelled' })
    expect(error.answerCutOff).toBeUndefined()
    expect(shouldRetryMutation(0, error), 'an unmarked cancellation remains eligible for the first retry').toBe(true)
  })

  it('sends a write only once when pagehide cuts off its answer under the app retry settings', async () => {
    const { queryClient } = await import('../queryClient')
    const { deleteTask } = await import('./tasks')
    const cache = queryClient.getMutationCache()
    const mutation = cache.build(queryClient, { mutationFn: () => deleteTask('task1') })
    vi.useFakeTimers()
    try {
      const read = await startBodyRead('DELETE', '/api/v1/tasks/task1', () => mutation.execute(undefined),
        () => new Response(null, { status: 204 }))
      const cause = interrupted()
      fire('pagehide')
      read.fail(cause)

      await vi.runAllTimersAsync()
      expect(read.fetchAtNetwork, 'a successful server response must not be followed by a duplicate write').toHaveBeenCalledTimes(1)
      await expectPageCancellation(read, cause)
    } finally {
      cache.remove(mutation)
    }
  })
})

describe('sign-in guard reading the app state body', () => {
  it.each(['page leaves', 'page stays'] as const)('keeps the correct log when the %s', async (page) => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    const consoleWarn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { authenticatedBeforeLoad } = await import('@/routes/-authenticatedBeforeLoad')
    const { ApiSchemaError, getApiSchemaErrorCount } = await import('./http')
    const read = await startBodyRead('GET', STATE_URL, () => authenticatedBeforeLoad({ location: { href: '/workspaces/ws1/chat' } }))
    if (page === 'page leaves') fire('pagehide')
    read.fail(interrupted())

    expect(await read.outcome).toMatchObject({ kind: 'rejected', error: { status: 307, options: { to: '/login' } } })
    if (page === 'page leaves') {
      expect(consoleError, 'a sign-in reload does not log a broken state answer').not.toHaveBeenCalled()
      expect(consoleWarn).not.toHaveBeenCalled()
      expect(getApiSchemaErrorCount()).toBe(0)
    } else {
      expect(consoleError.mock.calls).toEqual([['[app] Failed to fetch app state:', expect.any(ApiSchemaError)]])
      expect(getApiSchemaErrorCount()).toBe(1)
    }
  })
})
