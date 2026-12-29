// The sign-in guard runs on every navigation and on link hover. Rule: within
// one page load, a "signed in" answer under 30 seconds old is reused; every
// other answer is asked again. Only fetch and the clock are replaced: the
// guard, the request layer, the auth store and the query cache are real.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AppState } from '@/lib/api/generated/openapi-types'

const STATE_URL = '/api/v1/state'
const VALIDATE_URL = '/api/v1/auth/validate'
const START = new Date('2026-12-27T08:00:00Z').getTime()

const SIGNED_IN: AppState = {
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
}
const SIGNED_OUT: AppState = {
  onboarding_complete: true,
  identity: { mode: 'local', edition: 'core', signed_in: false, blocked_reason: 'signed_out' },
}
const NOT_ONBOARDED: AppState = { ...SIGNED_IN, onboarding_complete: false }
/** Against the contract, which requires `identity`: the guard must not trust it. */
const NO_IDENTITY = { onboarding_complete: true } as AppState

let requests: string[]
let answerState: () => Promise<Response>
let signInEnded: boolean

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function serverSays(state: AppState): void {
  answerState = async () => json(state)
}

const stateRequests = () => requests.filter((url) => url === STATE_URL).length

/** A fresh page load: new module instances, so no check has run yet. */
async function loadPage() {
  const { authenticatedBeforeLoad } = await import('./-authenticatedBeforeLoad')
  const { queryClient } = await import('@/lib/queryClient')
  const { useAuthStore } = await import('@/store/auth')
  return {
    navigate: () => authenticatedBeforeLoad({ location: { href: '/workspaces/ws-1/chat' } }),
    queryClient,
    useAuthStore,
  }
}

beforeEach(() => {
  vi.resetModules()
  vi.useFakeTimers({ toFake: ['Date'], now: START })
  localStorage.clear()
  sessionStorage.clear()
  localStorage.setItem('omnipus_auth_username', 'admin')
  requests = []
  signInEnded = false
  window.location.hash = ''
  serverSays(SIGNED_IN)
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    const url = String(input)
    requests.push(url)
    if (url === STATE_URL) return answerState()
    if (signInEnded) {
      return new Response(JSON.stringify({ error: 'unauthorized' }), { status: 401, headers: { 'Content-Type': 'application/json' } })
    }
    if (url === VALIDATE_URL) return json({ valid: true, username: 'admin', role: 'admin' })
    throw new Error(`Unexpected request: ${url}`)
  }))
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
})

describe('sign-in guard: a recent "signed in" answer is reused', () => {
  it('the second navigation makes no request', async () => {
    const page = await loadPage()
    await page.navigate()
    expect(requests).toEqual([STATE_URL, VALIDATE_URL])

    await expect(page.navigate()).resolves.toBeUndefined()
    expect(requests).toEqual([STATE_URL, VALIDATE_URL])
  }, 60_000)

  it('is reused just before 30 seconds and asked again at 30 seconds', async () => {
    const page = await loadPage()
    await page.navigate()

    vi.setSystemTime(START + 29_999)
    await page.navigate()
    expect(stateRequests()).toBe(1)

    vi.setSystemTime(START + 30_000)
    await page.navigate()
    expect(stateRequests()).toBe(2)
  })

  it('reusing the answer does not make it last longer', async () => {
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START + 20_000)
    await page.navigate()
    vi.setSystemTime(START + 40_000)
    await page.navigate()
    expect(stateRequests()).toBe(2)
  })

  it('is asked again when the clock was set back, so its age is unknown', async () => {
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START - 3_600_000)
    await page.navigate()
    expect(stateRequests()).toBe(2)
  })

  it('the app shell finds the answer in the shared cache', async () => {
    const page = await loadPage()
    await page.navigate()
    expect(page.queryClient.getQueryData(['app-state'])).toEqual(SIGNED_IN)
  })

  it('an invalidated answer is asked again', async () => {
    const page = await loadPage()
    await page.navigate()
    await page.queryClient.invalidateQueries({ queryKey: ['app-state'] })
    await page.navigate()
    expect(stateRequests()).toBe(2)
  })

  it('the first check of a page load asks the server even when the cache already says signed in', async () => {
    const page = await loadPage()
    page.queryClient.setQueryData(['app-state'], SIGNED_IN)
    await page.navigate()
    expect(requests).toEqual([STATE_URL, VALIDATE_URL])
  })
})

describe('sign-in guard: any other answer is never reused', () => {
  it.each([
    ['signed out', SIGNED_OUT, '/login'],
    ['onboarding not complete', NOT_ONBOARDED, '/onboarding'],
  ])('%s: asked on every navigation, and a later yes lets the person in at once', async (_name, no, target) => {
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START + 30_000)
    serverSays(no)

    await expect(page.navigate()).rejects.toMatchObject({ options: { to: target } })
    await expect(page.navigate()).rejects.toMatchObject({ options: { to: target } })
    expect(stateRequests()).toBe(3)

    serverSays(SIGNED_IN)
    await expect(page.navigate()).resolves.toBeUndefined()
    expect(stateRequests()).toBe(4)
  })

  it('an answer that does not say who is signed in is asked again', async () => {
    serverSays(NO_IDENTITY)
    const page = await loadPage()
    await page.navigate()
    await page.navigate()
    expect(stateRequests()).toBe(2)
  })
})

describe('sign-in guard: sign-out and offline', () => {
  it('an answer that arrives after a sign-out is not stored', async () => {
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START + 30_000)
    let answer!: (response: Response) => void
    answerState = () => new Promise((resolve) => { answer = resolve })
    const navigation = page.navigate()
    await vi.waitFor(() => expect(stateRequests()).toBe(2))

    // What every sign-out does: the account ends, then the cache is cleared.
    page.useAuthStore.getState().clearAuth()
    page.queryClient.clear()
    answer(json(SIGNED_IN))
    await navigation

    expect(page.queryClient.getQueryData(['app-state'])).toBeUndefined()
    serverSays(SIGNED_IN)
    await page.navigate()
    expect(stateRequests(), 'the next navigation asks the server').toBe(3)
  })

  it('ended on the server without a word to the browser: the first request of the opened page ends the reuse', async () => {
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START + 5_000)
    signInEnded = true
    serverSays(SIGNED_OUT)

    // The page's frame opens on the 5-second-old answer; its data does not.
    await page.navigate()
    expect(stateRequests()).toBe(1)
    const { fetchAgents } = await import('@/lib/api')
    await expect(page.queryClient.fetchQuery({ queryKey: ['agents'], queryFn: fetchAgents })).rejects.toMatchObject({ status: 401 })

    await vi.waitFor(() => expect(window.location.hash).toBe('#/login'))
    await vi.waitFor(() => expect(page.queryClient.getQueryData(['app-state'])).toBeUndefined())
    await expect(page.navigate()).rejects.toMatchObject({ options: { to: '/login' } })
  })

  it('offline, an old answer ends in a failed request, never in a navigation that hangs', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const page = await loadPage()
    await page.navigate()
    vi.setSystemTime(START + 30_000)
    const { onlineManager } = await import('@tanstack/react-query')
    onlineManager.setOnline(false)
    answerState = async () => { throw new TypeError('Failed to fetch') }
    try {
      const outcome = await Promise.race([
        page.navigate().then(() => 'finished', () => 'finished'),
        new Promise((resolve) => setTimeout(() => resolve('hung'), 1_000)),
      ])
      expect(outcome).toBe('finished')
      expect(stateRequests()).toBe(2)
    } finally {
      onlineManager.setOnline(true)
    }
  })
})
