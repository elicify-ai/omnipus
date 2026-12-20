/**
 * manualSignOut.test.tsx — signed-in-browsers-spec.md, RED.
 *
 * Test Plan order 29 (FR-105, FR-104, FR-106; "Manual Sign out" result
 * table). Drives the REAL Sidebar "Sign out" control (`Sidebar.tsx::
 * handleLogout` → `signIn.ts::signOutHere` → the REAL `logout()` through the
 * REAL http.ts wrapper, CSRF retry included); only the transport (global
 * fetch) and the shell's other reads are stubbed. The sign-in screen that
 * renders the notice is the real /login route.
 *
 * Oracles (spec, never code) — the result table:
 *   - 204 → no notice (today's behaviour, unchanged).
 *   - 500 (the uncoded "Signed out, but the change could not be saved"
 *     included) or another error answer → "The server answered with an
 *     error, so this browser's sign-in may still work. To end it for sure,
 *     sign in and choose Sign out other browsers in Settings → Sign-in."
 *   - no answer (network failure or the 15-second limit) → "No answer was
 *     received from the server, so this browser's sign-in may still work.
 *     To end it for sure, sign in and choose Sign out other browsers in
 *     Settings → Sign-in."
 *   - While the manual sign-out waits for its answer, a 1008 close or a 401
 *     on this browser does NOT start forceLogout's own notice; the manual
 *     result decides the notice.
 *
 * RED on release: manual sign-out shows no notice at all — every
 * notice-bearing test fails naming FR-105; the 204 row pins the unchanged
 * behaviour.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import type { ReactNode } from 'react'
import { render, screen, fireEvent, cleanup, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRouter, createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import { routeTree } from '@/routeTree.gen'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useSidebarStore } from '@/store/sidebar'
import { forceLogout } from '@/lib/authLogout'

// The shell's reads are stubbed at the API boundary (the settingsMap
// pattern); `logout` is deliberately NOT overridden — it stays the real
// client call through the real http.ts, so the 15-second limit and the CSRF
// recovery the spec pins are the production ones.
//
// The chat runtime provider is NOT this test's unit: it opens the chat
// WebSocket on mount (AppShell hosts it for cross-screen continuity), which
// jsdom cannot do — mocked as a children pass-through, exactly as
// AppShell.test.tsx does. A minimal WebSocket stub is kept as well for any
// other construct-on-mount site.
vi.mock('@/components/chat/OmnipusRuntimeProvider', () => ({
  OmnipusRuntimeProvider: ({ children }: { children?: ReactNode }) => children ?? null,
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: vi.fn(async () => ({
      onboarding_complete: true,
      identity: { mode: 'local', edition: 'core', signed_in: true, blocked_reason: 'none' },
    })),
    validateToken: vi.fn(async () => ({ username: 'signout-tester' })),
    fetchNotifications: vi.fn(async () => ({ notifications: [], unread_count: 0 })),
    fetchTasks: vi.fn(async () => []),
    fetchAgents: vi.fn(async () => []),
    fetchVersion: vi.fn(async () => ({ version: 'test', build_sha: 'test' })),
    fetchWorkspaces: vi.fn(async () => [
      { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
    ]),
    fetchSessions: vi.fn(async () => []),
    fetchKnowledgeBaseInfo: vi.fn(async () => ({
      workspace_id: 'ws-1', root_path: '', is_knowledge_base: false, marker: 'none',
    })),
    fetchConfig: vi.fn(async () => ({ gateway: {}, data: { session_retention_days: 90 } })),
    fetchStorageStats: vi.fn(async () => ({
      workspace_size_bytes: 10, session_count: 0, memory_entry_count: 0, warnings: [],
    })),
    fetchRetentionSettings: vi.fn(async () => ({
      session_days: 90, memory_retros_days: 180, memory_retros_forever: false, keep_everything_forever: false,
    })),
    fetchMemorySettings: vi.fn(async () => ({})),
    fetchProviders: vi.fn(async () => []),
    fetchCredentials: vi.fn(async () => []),
  }
})

// ── Transport stub: only the logout call and the CSRF recovery hit fetch ────

type Reply = { status: number; body?: unknown } | { fail: 'network' } | { hang: true }
let logoutReply: Reply = { status: 204 }
/** Releases a hanging logout with the given reply (the row-6 ordering). */
let releaseLogout: ((reply: Exclude<Reply, { hang: true }>) => void) | null = null

/** Builds the stub's Response; 204/205/304 are null-body statuses — the
 * Response constructor throws on a body for them, which the client would
 * read as a network failure instead of the scripted answer. */
function replyResponse(status: number, body: unknown): Response {
  if (status === 204 || status === 205 || status === 304) return new Response(null, { status })
  return new Response(JSON.stringify(body ?? {}), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

async function stubbedFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = String(input)
  const method = (init?.method ?? 'GET').toUpperCase()
  if (method === 'POST' && url.includes('/api/v1/auth/logout')) {
    if ('fail' in logoutReply) throw new TypeError('Failed to fetch')
    if ('hang' in logoutReply) {
      const signal = init?.signal
      return new Promise<Response>((resolve, reject) => {
        releaseLogout = (reply) => {
          if ('fail' in reply) reject(new TypeError('Failed to fetch'))
          else resolve(replyResponse(reply.status, reply.body))
        }
        if (signal?.aborted) reject(new DOMException('Aborted', 'AbortError'))
        else signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
      })
    }
    return replyResponse(logoutReply.status, logoutReply.body)
  }
  // Unmatched reads (the CSRF recovery's /state) succeed.
  return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
}

const ERROR_NOTICE =
  'The server answered with an error, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'
const NO_ANSWER_NOTICE =
  'No answer was received from the server, so this browser\'s sign-in may still work. To end it for sure, sign in and choose Sign out other browsers in Settings → Sign-in.'

let originalCsrf: string | undefined

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(stubbedFetch))
  // The client refuses a state-changing request without the CSRF cookie
  // (http.ts::gateAndDispatch, csrf_missing). Without it every row here dies
  // before fetch — and the no-answer rows would be green for the wrong
  // reason. The cookie is set so the logout walks the real request path (the
  // r51e test pattern).
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
  document.cookie = 'csrf=laneC-manual-signout; Path=/'
  // jsdom does not implement matchMedia; the Sidebar's canPin initialiser
  // (Sidebar.tsx) calls it on mount. The standard shim; matches: false keeps
  // the viewport overlay-shaped (isOpen=true opens it).
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  })
  // jsdom has no WebSocket; nothing in this test's unit may open one.
  class StubWebSocket {
    static OPEN = 1
    static CLOSED = 3
    readyState = 1
    onopen: unknown = null
    onclose: unknown = null
    onerror: unknown = null
    onmessage: unknown = null
    send = vi.fn()
    close = vi.fn()
    addEventListener = vi.fn()
    removeEventListener = vi.fn()
  }
  vi.stubGlobal('WebSocket', StubWebSocket as unknown as typeof WebSocket)
  window.localStorage.setItem('omnipus_auth_username', 'signout-tester')
  rememberIdentityMode('local')
  logoutReply = { status: 204 }
})

afterEach(() => {
  cleanup()
  releaseLogout = null
  vi.unstubAllGlobals()
  vi.useRealTimers()
  rememberIdentityMode(undefined)
  window.sessionStorage.clear()
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
})

async function openSettingsAndSignOut(fakeTimersBeforeClick = false) {
  // The Sidebar's account menu must be open for its Sign out item to exist
  // (Sidebar.test.tsx::openUserMenu is the repo's established way in).
  useSidebarStore.setState({ isOpen: true, isPinned: false })
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ['/settings'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  let trigger: HTMLElement
  try {
    trigger = await screen.findByTestId('sidebar-profile-trigger', {}, { timeout: 8000 })
  } catch (err) {
    // RED diagnostic (temporary, removed at GREEN): show what actually
    // rendered so a harness miss is visible in the raw log.
    // eslint-disable-next-line no-console
    console.log('MANUAL-SIGNOUT DEBUG body head:\n', document.body.innerHTML.slice(0, 3000))
    throw err
  }
  await act(async () => {
    fireEvent.pointerDown(trigger, { button: 0, pointerType: 'mouse' })
    fireEvent.pointerUp(trigger, { button: 0, pointerType: 'mouse' })
  })
  // The Sidebar's Sign out control: a Radix DropdownMenuItem renders with
  // role menuitem (the account menu is open at this point).
  const button = await screen.findByRole('menuitem', { name: 'Sign out' }, { timeout: 8000 })
  if (fakeTimersBeforeClick) {
    // FR-106: the 15-second abort timer is armed by the request itself, so
    // the fake timers must run BEFORE the click that starts it;
    // shouldAdvanceTime keeps the findBy* waits live.
    vi.useFakeTimers({ shouldAdvanceTime: true })
  }
  fireEvent.click(button)
}

describe('FR-105 — the manual Sign out result decides the notice on the sign-in screen', () => {
  it('204: no notice (today\'s behaviour, unchanged)', async () => {
    logoutReply = { status: 204 }
    await openSettingsAndSignOut()
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    expect(screen.queryByText(ERROR_NOTICE)).not.toBeInTheDocument()
    expect(screen.queryByText(NO_ANSWER_NOTICE)).not.toBeInTheDocument()
  })

  it('500 with the uncoded save-failed body: the error notice', async () => {
    logoutReply = { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('500 with any other error body: the same error notice', async () => {
    logoutReply = { status: 500, body: { error: 'something else broke' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('network failure: the no-answer notice', async () => {
    logoutReply = { fail: 'network' }
    await openSettingsAndSignOut()
    expect(await screen.findByText(NO_ANSWER_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
  })

  it('no answer within 15 seconds (FR-106): the no-answer notice, never a claim either way', async () => {
    logoutReply = { hang: true }
    // FR-106: the fake timers must run before the request starts (the
    // fakeTimersBeforeClick flag above), so the 15-second abort actually
    // fires on the advance below.
    await openSettingsAndSignOut(true)
    // FR-106: the manual logout ends on the client within 15 s — the pending
    // wait is cut, the outcome is "no answer" and the sign-in screen says so.
    await vi.advanceTimersByTimeAsync(15_000)
    await waitFor(() => expect(screen.getByText(NO_ANSWER_NOTICE)).toBeInTheDocument())
  })

  it('a 401 answer to the manual logout: the error notice, never forceLogout\'s notice (FR-105 "another error answer"; the manual result decides)', async () => {
    logoutReply = { status: 401, body: { error: 'session expired' } }
    await openSettingsAndSignOut()
    expect(await screen.findByText(ERROR_NOTICE, {}, { timeout: 8000 })).toBeInTheDocument()
    expect(screen.queryByText('You were signed out of this browser. Sign in to continue.')).not.toBeInTheDocument()
  })

  it('a 1008 close while the manual sign-out waits does not start forceLogout\'s notice — the manual result decides', async () => {
    logoutReply = { hang: true }
    await openSettingsAndSignOut()
    // What the chat/live-browser socket client does on a 1008 close while
    // the manual logout is in flight:
    forceLogout('elsewhere')
    // The manual answer arrives (still pending at the 1008 moment — no abort
    // of the manual request happened).
    releaseLogout?.({ status: 500, body: { error: 'Signed out, but the change could not be saved' } })
    await waitFor(() => expect(screen.getByRole('heading', { name: /sign in/i })).toBeInTheDocument(), { timeout: 8000 })
    expect(screen.getByText(ERROR_NOTICE)).toBeInTheDocument()
    expect(screen.queryByText('You were signed out of this browser. Sign in to continue.')).not.toBeInTheDocument()
  })
})
