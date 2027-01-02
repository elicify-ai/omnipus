import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AppState, ValidateTokenResponse } from '@/lib/api/generated/openapi-types'

const STATE_URL = '/api/v1/state'
const VALIDATE_URL = '/api/v1/auth/validate'
const RETURN_TO = '/workspaces/ws-9/chat'
const USERNAME = 'signed-in-person'
const IDENTITY_ERROR = 'Could not confirm who is signed in, so nothing for this account has loaded.'
const SIGNED_IN = {
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
} satisfies AppState
const CONFIRMED_USER = { username: USERNAME } satisfies ValidateTokenResponse

function json(body: AppState | ValidateTokenResponse) {
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } })
}

function holdValidation() {
  let markStarted!: () => void
  const started = new Promise<void>(resolve => { markStarted = resolve })
  let respond!: (response: Response) => void
  let reject!: (error: Error) => void
  const pending = new Promise<Response>((resolve, fail) => { respond = resolve; reject = fail })
  return { started, markStarted, pending, respond, reject }
}

function validationNetwork() {
  const first = holdValidation()
  const second = holdValidation()
  const attempts = [first, second]
  const requests: string[] = []
  let validationReads = 0
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : undefined
    const path = new URL(request?.url ?? String(input), window.location.origin).pathname
    const method = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    requests.push(`${method} ${path}`)
    if (method === 'GET' && path === STATE_URL) return Promise.resolve(json(SIGNED_IN))
    if (method === 'GET' && path === VALIDATE_URL) {
      const attempt = attempts[validationReads++]
      if (attempt) {
        attempt.markStarted()
        return attempt.pending
      }
    }
    return Promise.reject(new Error(`Unexpected request: ${method} ${path}`))
  })
  return { first, second, requests }
}

async function startIdentityCheck() {
  // Each row starts on a fresh page, with no earlier identity verdict to reuse.
  const { authenticatedBeforeLoad } = await import('./-authenticatedBeforeLoad')
  const { IdentityCheckError } = await import('@/lib/accountEpoch')
  const { useAuthStore } = await import('@/store/auth')
  await import('@/lib/api')
  const network = validationNetwork()
  const guard = authenticatedBeforeLoad({ location: { href: RETURN_TO } })
  const outcome = guard.then(
    () => ({ kind: 'allowed' } as const),
    (error: unknown) => ({ kind: 'rejected', error } as const),
  )
  const waitForRequest = (attempt: typeof network.first, reason: string) =>
    expect(Promise.race([attempt.started.then(() => ({ kind: 'requested' })), outcome]), reason)
      .resolves.toEqual({ kind: 'requested' })
  await waitForRequest(network.first, 'signed-in state must start the first identity request')
  expect(network.requests).toEqual([`GET ${STATE_URL}`, `GET ${VALIDATE_URL}`])
  return { ...network, guard, outcome, waitForRequest, IdentityCheckError, useAuthStore }
}

function cancelInFlight(attempt: ReturnType<typeof holdValidation>) {
  window.dispatchEvent(new Event('pagehide'))
  // A browser may reject an in-flight fetch with TypeError as the page goes away.
  attempt.reject(new TypeError('Failed to fetch'))
}

function expectOneRetry(requests: string[]) {
  expect(requests, 'the cancelled identity check gets exactly one more validation request').toEqual([
    `GET ${STATE_URL}`, `GET ${VALIDATE_URL}`, `GET ${VALIDATE_URL}`,
  ])
}

const nextTask = () => new Promise<'still pending'>(resolve => setTimeout(() => resolve('still pending'), 0))

describe('first identity check when sign-in reloads the page (#2315)', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
    sessionStorage.clear()
    window.location.hash = '#/'
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    localStorage.clear()
    sessionStorage.clear()
  })

  it('keeps the guard pending without an error while the single retry is unanswered', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    const page = await startIdentityCheck()
    cancelInFlight(page.first)

    await page.waitForRequest(page.second, 'an in-flight page cancellation must retry instead of rejecting the guard')
    await expect(Promise.race([page.outcome, nextTask()]), 'the guard must neither resolve nor throw while the retry is held')
      .resolves.toBe('still pending')
    expect(consoleError).not.toHaveBeenCalled()
    expectOneRetry(page.requests)
  })

  it('signs in under the name returned by the retry without logging an error', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    const page = await startIdentityCheck()
    cancelInFlight(page.first)
    page.second.respond(json(CONFIRMED_USER))

    await expect(page.guard, 'the valid retry must let the person in').resolves.toBeUndefined()
    expect(page.useAuthStore.getState().username).toBe(USERNAME)
    expect(consoleError).not.toHaveBeenCalled()
    expectOneRetry(page.requests)
  })

  it('throws IdentityCheckError after the second cancellation and does not ask again', async () => {
    const page = await startIdentityCheck()
    cancelInFlight(page.first)
    await page.waitForRequest(page.second, 'the guard must not fail before the second request can also be cancelled')
    cancelInFlight(page.second)

    await expect(page.guard).rejects.toBeInstanceOf(page.IdentityCheckError)
    await expect(page.guard).rejects.toThrow(IDENTITY_ERROR)
    expectOneRetry(page.requests)
  })

  it('redirects to sign-in when the retry answers 401', async () => {
    const page = await startIdentityCheck()
    cancelInFlight(page.first)
    page.second.respond(new Response(null, { status: 401 }))

    await expect(page.guard, 'an explicit 401 on the retry must redirect to sign-in').rejects.toMatchObject({
      status: 307,
      options: { to: '/login' },
    })
    expect(window.location.hash).toBe('#/login')
    expectOneRetry(page.requests)
  })

  it('throws IdentityCheckError without retrying a genuine network failure', async () => {
    const page = await startIdentityCheck()
    page.first.reject(new TypeError('Failed to fetch'))
    const result = await Promise.race([
      page.outcome,
      page.second.started.then(() => ({ kind: 'unexpected retry' })),
    ])

    expect(result, 'a genuine network failure must reject rather than start a second validation')
      .toEqual({ kind: 'rejected', error: expect.any(page.IdentityCheckError) })
    await expect(page.guard).rejects.toThrow(IDENTITY_ERROR)
    expect(page.requests).toEqual([`GET ${STATE_URL}`, `GET ${VALIDATE_URL}`])
  })
})
