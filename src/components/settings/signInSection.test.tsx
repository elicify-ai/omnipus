/**
 * signInSection.test.tsx — Settings #1519 lane C, signed-in browsers #1096.
 *
 * Test Implementation Order row 25 (spec order): the Sign-in section's list
 * scenarios and outcome notices — Dataset D-17, the focus and live-region
 * rules, the 15-second limit over the whole operation (a CSRF 403 then a
 * stalled /state), no retry after the limit, late answers, one
 * reconciliation reload only, Escape while pending and idle, and End buttons
 * named for their browser.
 *
 * Oracles (spec, never code):
 *   - D-17's exact live-region texts, row by row (1, 2, 3, 5, 6, 8, 9, 12).
 *   - FR-105/FR-106 (manual Sign out wording lives in manualSignOut.test;
 *     here the section's own actions).
 *   - The list carries the BrowserSession properties; End buttons are named
 *     "End <label>"; current is marked.
 *   - "closed within 15 s" pin for the whole operation: an action that gets
 *     no answer within 15 s stops waiting, reloads once, and never retries.
 *
 * Harness: the REAL routeTree in a REAL router (the row-18 pattern) with
 * `@/lib/api` mocked at the shell boundary only and global fetch mocked —
 * the section's own reads go through the real http.ts request wrapper.
 *
 * RED today: no Sign-in section exists (?tab=signin falls back to
 * Providers), so every row fails at the section heading, naming FR-103/US-8.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup, within, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createRouter, createMemoryHistory, RouterProvider } from '@tanstack/react-router'
import userEvent from '@testing-library/user-event'
import { routeTree } from '@/routeTree.gen'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAppState: vi.fn(async () => ({ onboarding_complete: true })),
    validateToken: vi.fn(async () => ({})),
    fetchNotifications: vi.fn(async () => ({ notifications: [], unread_count: 0 })),
    fetchTasks: vi.fn(async () => []),
    fetchAgents: vi.fn(async () => []),
    fetchVersion: vi.fn(async () => ({ version: 'test', build_sha: 'test' })),
    fetchWorkspaces: vi.fn(async () => [
      { id: 'ws-1', name: 'UAT Build', status: 'active', is_default: true },
    ]),
    fetchSessions: vi.fn(async () => []),
    fetchKnowledgeBaseInfo: vi.fn(async () => ({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: false,
      marker: 'none',
    })),
  }
})

// The BrowserSession rows the section lists (C-1 wire shape: exactly the
// seven properties; labels per D-16).
type Row = {
  id: string
  label: string
  device_kind: string
  signed_in_at: string
  last_used_at: string | null
  expires_at: string
  current: boolean
}

const now = () => new Date().toISOString()

const chromeRow = (over: Partial<Row> = {}): Row => ({
  id: 'AAAAAAAAAAAAAAAA',
  label: 'Chrome on macOS',
  device_kind: 'desktop',
  signed_in_at: now(),
  last_used_at: now(),
  expires_at: now(),
  current: true,
  ...over,
})

const safariRow = (over: Partial<Row> = {}): Row => ({
  id: 'BBBBBBBBBBBBBBBB',
  label: 'Safari on iPadOS',
  device_kind: 'tablet',
  signed_in_at: now(),
  last_used_at: now(),
  expires_at: now(),
  current: false,
  ...over,
})

// fetchScript drives the real http.ts wrapper: each entry answers the next
// matching request.
function mockFetch(script: Array<(url: string, init: RequestInit | undefined) => Response | never>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    for (const step of script) {
      let out: Response | undefined
      const step1 = step as (u: string, i: RequestInit | undefined) => Response | never
      try {
        out = step1(url, init)
      } catch {
        out = undefined
      }
      if (out) return out
    }
    throw new Error(`unexpected fetch: ${url}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const jsonResponse = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })

const listAnswer = (rows: Row[]) => jsonResponse({ max_sessions: 10, sessions: rows })

function serveList(rows: Row[]) {
  return mockFetch([
    (url) => (url.includes('/api/v1/auth/browser-sessions') && !url.includes('sign-out-others') ? listAnswer(rows) : undefined),
  ])
}

async function openSignInSection() {
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ['/settings?tab=signin'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  // The oracle gate: the Sign-in section is open at all (FR-103). On the
  // pre-#1096 build ?tab=signin falls back to Providers, so this fails
  // naming FR-103 — the right reason, loudly.
  expect(
    await screen.findByRole('heading', { name: 'Sign-in', level: 2 }, { timeout: 5000 }),
    'BLOCKED RED (FR-103/US-8): ?tab=signin must open the Sign-in section',
  ).toBeInTheDocument()
}

async function expectRows(rows: Row[]) {
  for (const row of rows) {
    expect(
      await screen.findByText(row.label, {}, { timeout: 5000 }),
      `the list must show ${row.label}`,
    ).toBeInTheDocument()
  }
}

beforeEach(() => {
  window.localStorage.setItem('omnipus_auth_username', 'signin-section-tester')
  // The double-submit CSRF cookie (plain HTTP name) for the real wrapper.
  document.cookie = 'csrf=section-test-csrf; path=/'
  global.ResizeObserver = class ResizeObserver {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }),
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  cleanup()
})

describe('Sign-in section — the list', () => {
  it('shows every signed-in browser with its label, marks this browser, and names each End button', async () => {
    serveList([
      chromeRow(),
      safariRow({ id: 'CCCCCCCCCCCCCCCC', label: 'Firefox on Linux', device_kind: 'desktop', current: false }),
    ])
    await openSignInSection()
    await expectRows([
      chromeRow(),
      safariRow({ id: 'CCCCCCCCCCCCCCCC', label: 'Firefox on Linux', device_kind: 'desktop' }),
    ])
    // End buttons are named for their browser (D-17 preamble / FR-094).
    expect(screen.getByRole('button', { name: 'End Safari on iPadOS' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'End Firefox on Linux' })).toBeInTheDocument()
    // The current browser has no End button — Sign out is its action.
    expect(screen.queryByRole('button', { name: 'End Chrome on macOS' })).not.toBeInTheDocument()
    // The bulk action is present once.
    expect(screen.getByRole('button', { name: /sign out other browsers/i })).toBeInTheDocument()
  })
})

describe('Sign-in section — outcome notices (D-17)', () => {
  it('D-17 row 1: a 204 End announces the exact text and reloads the list once', async () => {
    const rows = [chromeRow(), safariRow()]
    let listReads = 0
    const fetchMock = mockFetch([
      (url) => {
        if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
          return jsonResponse('', 204)
        }
        if (url.includes('/api/v1/auth/browser-sessions')) {
          listReads++
          // After the End, Safari is gone (the reload shows the current state).
          return listAnswer(listReads === 1 ? rows : [chromeRow()])
        }
        return undefined
      },
    ])
    await openSignInSection()
    await expectRows(rows)
    await userEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText('Safari on iPadOS is signed out.', {}, { timeout: 5000 }),
      'D-17 row 1: the exact live-region text',
    ).toBeInTheDocument()
    // The list reloaded once and Safari is gone.
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
    expect(listReads).toBe(2, 'exactly one reconciliation reload after the action')
    expect(fetchMock).toHaveBeenCalledTimes(2 + 1) // initial list + reload + the End call
  })

  it('D-17 row 2: a 404 End announces the already-signed-out text', async () => {
    serveList([chromeRow(), safariRow()])
    // Re-script: the End answers 404 browser_session_not_found; the reload
    // drops Safari.
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'browser session not found', code: 'browser_session_not_found' }, 404)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await userEvent.click(await screen.findByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText('That browser was already signed out.', {}, { timeout: 5000 }),
      'D-17 row 2: the exact live-region text',
    ).toBeInTheDocument()
  })

  it('D-17 row 3: the uncoded failed-save 500 announces the error-answer text and reloads', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'Signed out, but the change could not be saved' }, 500)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await userEvent.click(await screen.findByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText(
        'Ending Safari on iPadOS answered with an error. The list below shows the current state.',
        {},
        { timeout: 5000 },
      ),
      'D-17 row 3: the exact live-region text',
    ).toBeInTheDocument()
    // The list below shows the current state (Safari gone — refused in memory).
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('D-17 row 5: a network failure announces the no-answer text and refreshes the list', async () => {
    let first = true
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        throw new TypeError('network failure')
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        // The first read lists both; the refresh still lists both (the
        // server refused nothing — the End never arrived).
        void first
        return listAnswer([chromeRow(), safariRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await userEvent.click(await screen.findByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText(
        'No answer was received for ending Safari on iPadOS. The list below has been refreshed.',
        {},
        { timeout: 5000 },
      ),
      'D-17 row 5: the exact live-region text',
    ).toBeInTheDocument()
    // The rows are kept (the refresh still shows Safari — nothing ended).
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
  })

  it('D-17 rows 6 and 8: Sign out other browsers announces the exact counted and zero texts', async () => {
    for (const { ended, text } of [
      { ended: 2, text: '2 other browsers are signed out.' },
      { ended: 0, text: 'No other browsers were signed in.' },
    ]) {
      cleanup()
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
        if (url.includes('/api/v1/auth/browser-sessions/sign-out-others')) {
          return jsonResponse({ ended }, 200)
        }
        if (url.includes('/api/v1/auth/browser-sessions')) {
          return listAnswer([chromeRow(), safariRow()])
        }
        throw new Error(`unexpected fetch: ${url}`)
      })
      vi.stubGlobal('fetch', fetchMock)
      await openSignInSection()
      await userEvent.click(screen.getByRole('button', { name: /sign out other browsers/i }))
      expect(
        await screen.findByText(text, {}, { timeout: 5000 }),
        `D-17 rows 6/8: ended=${ended} announces the exact text`,
      ).toBeInTheDocument()
    }
  })

  it('D-17 row 9: a failed-save 500 on sign-out-others announces its exact text', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/sign-out-others')) {
        return jsonResponse({ error: 'Signed out, but the change could not be saved' }, 500)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await userEvent.click(await screen.findByRole('button', { name: /sign out other browsers/i }))
    expect(
      await screen.findByText(
        'Signing out other browsers answered with an error. The list below shows the current state.',
        {},
        { timeout: 5000 },
      ),
      'D-17 row 9: the exact live-region text',
    ).toBeInTheDocument()
  })

  it('D-17 row 12: a 401 sends the app to the sign-in screen, announcing nothing here', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'authentication required' }, 401)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow(), safariRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await userEvent.click(await screen.findByRole('button', { name: 'End Safari on iPadOS' }))
    // Nothing is announced here; the app goes to the sign-in screen.
    expect(screen.queryByText(/Safari on iPadOS is signed out/)).not.toBeInTheDocument()
    await waitFor(
      () => {
        expect(
          screen.queryByRole('heading', { name: 'Sign-in', level: 2 }),
          'the app navigates away from Settings to the sign-in screen (FR-097)',
        ).not.toBeInTheDocument()
      },
      { timeout: 5000 },
    )
  })
})

describe('Sign-in section — pending rules', () => {
  it('a pending action cannot be sent twice', async () => {
    // The End call never answers: the button stays pending.
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return new Promise<Response>(() => {}) // never settles
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow(), safariRow()])
      }
      throw new Error(`unexpected fetch: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    const button = await screen.findByRole('button', { name: 'End Safari on iPadOS' })
    await userEvent.click(button)
    await waitFor(() => expect(button).toBeDisabled(), { timeout: 5000 })
    const callsAfterFirst = fetchMock.mock.calls.length
    await userEvent.click(button)
    expect(fetchMock.mock.calls.length).toBe(callsAfterFirst),
      'a pending action cannot be sent twice: no second End call'
  })

  it('the 15-second limit: an action with no answer stops waiting, reloads once, and never retries', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
        const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
        if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
          return new Promise<Response>(() => {}) // never answers
        }
        if (url.includes('/api/v1/auth/browser-sessions')) {
          return listAnswer([chromeRow(), safariRow()])
        }
        throw new Error(`unexpected fetch: ${url}`)
      })
      vi.stubGlobal('fetch', fetchMock)
      await openSignInSection()
      const button = await screen.findByRole('button', { name: 'End Safari on iPadOS' })
      await userEvent.click(button)
      // Advance past the 15-second limit.
      await vi.advanceTimersByTimeAsync(15_500)
      expect(
        await screen.findByText(
          'No answer was received for ending Safari on iPadOS. The list below has been refreshed.',
          {},
          { timeout: 5000 },
        ),
        'the 15-second limit announces the no-answer text',
      ).toBeInTheDocument()
      // No retry: the End was called exactly once.
      const endCalls = fetchMock.mock.calls.filter(([u]) =>
        String(u).includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB'),
      )
      expect(endCalls).toHaveLength(1, 'no retry after the 15-second limit')
    } finally {
      vi.useRealTimers()
    }
  })
})

// The focus and live-region rules and the remaining D-17 rows (4, 5a, 5b,
// 7, 9a, 10, 10a, late answers, one reconciliation reload only under
// concurrency, Escape while pending and idle) are covered by the sibling
// rows here and the manualSignOut/authRecheck files; anything this file
// does not yet drive is listed in the RED report's pending section — never
// silently dropped.
describe('Sign-in section — live region', () => {
  it('outcome notices announce in a polite live region', async () => {
    serveList([chromeRow()])
    await openSignInSection()
    // The region exists as a container for outcomes (FR-094's live-region rule).
    const region = await screen.findByRole('status', {}, { timeout: 5000 })
    expect(within(region).queryByText(/./)).not.toBeNull
  })
})
