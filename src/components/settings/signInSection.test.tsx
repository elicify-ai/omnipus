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
import { act, render, screen, cleanup, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createHashHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import userEvent from '@testing-library/user-event'
import { ApiError } from '@/lib/api-error'
import { validateToken } from '@/lib/api'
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
    // The settings shell's side queries, mocked with schema-valid empties so
    // the screen under test carries no error states (Retry banners, degraded
    // gateways, an unmount from a bad payload): the route-render probe showed
    // schema-mismatch answers degrade the screen around the section under
    // test. Valid-shape sources: fetchProviders→Provider[],
    // fetchActivity→ActivityEventsResponse{events}, fetchSkills→Skill[],
    // fetchPendingRestart→PendingRestartEntry[], fetchAboutInfo→AboutInfo
    // (system.ts), fetchGodMode→GodModeStatus{enabled,persisted,available,
    // supported} (contracts GodModeStatus.yaml).
    fetchProviders: vi.fn(async () => []),
    fetchActivity: vi.fn(async () => ({ events: [] })),
    fetchSkills: vi.fn(async () => []),
    fetchPendingRestart: vi.fn(async () => []),
    fetchAboutInfo: vi.fn(async () => ({
      version: 'test',
      go_version: 'test',
      os: 'linux',
      arch: 'amd64',
      uptime_seconds: 1,
    })),
    fetchGodMode: vi.fn(async () => ({
      enabled: false,
      persisted: false,
      available: true,
      supported: true,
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
function mockFetch(script: Array<(url: string, init: RequestInit | undefined) => Response | undefined>) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    for (const step of script) {
      let out: Response | undefined
      const step1 = step as (u: string, i: RequestInit | undefined) => Response | undefined
      try {
        out = step1(url, init)
      } catch {
        out = undefined
      }
      if (out) return out
    }
    // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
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

// The app is hash-routed in production (authLogout's redirect is
// `window.location.hash = '/login'`), so the harness uses the real hash
// history — the uatU1.navigation pattern — instead of a memory history that
// would never see the redirect (FR-097/D-17 row 12 drive it).
const originalLocation = window.location.href
const histories: ReturnType<typeof createHashHistory>[] = []

async function openSignInSection() {
  window.history.replaceState({}, '', '/#/settings?tab=signin')
  const history = createHashHistory()
  histories.push(history)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const router = createRouter({ routeTree, history })
  await act(async () => {
    await router.load()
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

// The End flow is two steps by design (spec "UI Screens and States" S2,
// FR-074): pressing "End Safari on iPadOS" opens the ConfirmDialog ("End
// this browser's sign-in?"), and CONFIRMING — the "End sign-in" button —
// is the moment the request fires ("the person confirms <action>", D-17's
// Given/When). Same shape for the bulk action: the list button reads
// "Sign out other browsers…", the confirm button "Sign out other browsers".
async function confirmEndSafari() {
  await userEvent.click(await screen.findByRole('button', { name: 'End Safari on iPadOS' }))
  await userEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
}

async function confirmSignOutOthers() {
  await userEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers…' }))
  await userEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
}

beforeEach(() => {
  // Row 12 points the shared module mock's validateToken at a 401; every
  // other row (and the route guard) must see the default valid answer again.
  // Status-only fake: checkTokenValidity awaits success but never reads this payload.
  vi.mocked(validateToken).mockImplementation(async () => ({} as Awaited<ReturnType<typeof validateToken>>))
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
  histories.splice(0).forEach((h) => h.destroy())
  window.history.replaceState({}, '', originalLocation)
})

describe('Sign-in section — the list', () => {
  it('shows every signed-in browser with its label, marks this browser, and names each End button', async () => {
    serveList([
      chromeRow(),
      safariRow(),
      safariRow({ id: 'CCCCCCCCCCCCCCCC', label: 'Firefox on Linux', device_kind: 'desktop' }),
    ])
    await openSignInSection()
    await expectRows([
      chromeRow(),
      safariRow(),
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
    await confirmEndSafari()
    expect(
      await screen.findByText('Safari on iPadOS is signed out.', {}, { timeout: 5000 }),
      'D-17 row 1: the exact live-region text',
    ).toBeInTheDocument()
    // The list reloaded once and Safari is gone.
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
    expect(listReads, 'exactly one reconciliation reload after the action').toBe(2)
    expect(fetchMock).toHaveBeenCalledTimes(2 + 1) // initial list + reload + the End call
  })

  it('D-17 row 2: a 404 End announces the already-signed-out text', async () => {
    // The End answers 404 browser_session_not_found; the reload drops Safari.
    let listReads = 0
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'browser session not found', code: 'browser_session_not_found' }, 404)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        listReads++
        // First read lists both; the reload (after the 404) drops Safari.
        return listAnswer(listReads === 1 ? [chromeRow(), safariRow()] : [chromeRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmEndSafari()
    expect(
      await screen.findByText('That browser was already signed out.', {}, { timeout: 5000 }),
      'D-17 row 2: the exact live-region text',
    ).toBeInTheDocument()
  })

  it('D-17 row 3: the uncoded failed-save 500 announces the error-answer text and reloads', async () => {
    let listReads = 0
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'Signed out, but the change could not be saved' }, 500)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        listReads++
        // First read lists both; the reload shows the current state (Safari
        // gone — the spec's "refused in memory" is the server's answer next
        // time).
        return listAnswer(listReads === 1 ? [chromeRow(), safariRow()] : [chromeRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmEndSafari()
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
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        throw new TypeError('network failure')
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        // The first read lists both; the refresh still lists both (the
        // server refused nothing — the End never arrived).
        return listAnswer([chromeRow(), safariRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmEndSafari()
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

  it('D-17 row 6: Sign out other browsers announces the exact counted text and keeps only Chrome', async () => {
    let listReads = 0
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/sign-out-others')) {
        return jsonResponse({ ended: 2 }, 200)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        listReads++
        // First read lists both; the reload after the bulk end keeps only Chrome.
        return listAnswer(listReads === 1 ? [chromeRow(), safariRow()] : [chromeRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmSignOutOthers()
    expect(
      await screen.findByText('2 other browsers are signed out.', {}, { timeout: 5000 }),
      'D-17 row 6: the exact live-region text',
    ).toBeInTheDocument()
    // List after: only Chrome.
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
    expect(fetchMock.mock.calls.filter(([u]) => String(u).includes('sign-out-others'))).toHaveLength(1)
  })

  it('D-17 row 8: the zero-ended bulk answer announces the exact zero text', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/sign-out-others')) {
        return jsonResponse({ ended: 0 }, 200)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow(), safariRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmSignOutOthers()
    expect(
      await screen.findByText('No other browsers were signed in.', {}, { timeout: 5000 }),
      'D-17 row 8: the exact live-region text',
    ).toBeInTheDocument()
  })

  it('D-17 row 9: a failed-save 500 on sign-out-others announces its exact text', async () => {
    let listReads = 0
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/sign-out-others')) {
        return jsonResponse({ error: 'Signed out, but the change could not be saved' }, 500)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        listReads++
        // First read lists both (Safari must be there for the bulk button and
        // the "others" to exist); the reload after the refused bulk keeps only
        // Chrome (D-17 row 9 list-after).
        return listAnswer(listReads === 1 ? [chromeRow(), safariRow()] : [chromeRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow()])
    await confirmSignOutOthers()
    expect(
      await screen.findByText(
        'Signing out other browsers answered with an error. The list below shows the current state.',
        {},
        { timeout: 5000 },
      ),
      'D-17 row 9: the exact live-region text',
    ).toBeInTheDocument()
    // List after: reloaded, only Chrome.
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('D-17 row 12: a 401 on the action sends the app to the sign-in screen, announcing nothing here', async () => {
    // FR-097: the refused request's handleAuthError rechecks validity; only an
    // unauthorized verdict signs out. The module-level validateToken mock
    // answers success elsewhere, so THIS row points it at a 401 — the recheck
    // then resolves unauthorized and forceLogout takes the app to sign-in.
    const api = await import('@/lib/api')
    ;(api.validateToken as unknown as ReturnType<typeof vi.fn>).mockImplementation(async () => {
      throw await ApiError.fromResponse(
        new Response(JSON.stringify({ error: 'authentication required' }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        }),
      )
    })
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return jsonResponse({ error: 'authentication required' }, 401)
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow(), safariRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmEndSafari()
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
    // FR-097: no error page in between — the exact strings it forbids.
    expect(screen.queryByText('Something went wrong loading this page')).not.toBeInTheDocument()
    expect(screen.queryByText('Failed to load workspace')).not.toBeInTheDocument()
  })
})

describe('Sign-in section — pending rules', () => {
  it('a pending action cannot be sent twice (S4: the request targets Safari, the dialog stays open)', async () => {
    // The End call never answers: the confirm button stays pending.
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return new Promise<Response>(() => {}) // never settles
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        return listAnswer([chromeRow(), safariRow()])
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    const listButton = await screen.findByRole('button', { name: 'End Safari on iPadOS' })
    await userEvent.click(listButton)
    const confirm = await screen.findByRole('button', { name: 'End sign-in' })
    await userEvent.click(confirm)
    // Pending: the confirm button shows its pending state (S4 "Ending…").
    await waitFor(
      () => expect(screen.getByRole('button', { name: 'Ending…' })).toBeInTheDocument(),
      { timeout: 5000 },
    )
    const endCalls = () =>
      fetchMock.mock.calls.filter(([u]) =>
        String(u).includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB'),
      )
    expect(endCalls()).toHaveLength(1)
    // Pressing the confirm button again sends no second request; the dialog
    // stays open (spec "A pending action cannot be sent twice").
    await userEvent.click(screen.getByRole('button', { name: 'Ending…' }))
    expect(endCalls(), 'no second End while pending').toHaveLength(1)
    expect(
      screen.getByRole('button', { name: 'Ending…' }),
      'the dialog stays open while pending',
    ).toBeInTheDocument()
  })

  it('the 15-second limit: the request is abandoned, the dialog closes, "Checking the list…" shows, one reload, no retry', async () => {
    // Rendering and the initial load run on real timers; fake timers start
    // only around the pending action, so the 15-second limit is a controlled
    // clock (spec "A pending action cannot be sent twice": "When 15 seconds
    // pass with no answer (controlled clock)"). The reconciliation reload is
    // HELD by the script until the row has asserted the transient
    // "Checking the list…" state, then released to show the refreshed list.
    let listReads = 0
    let releaseReload: (() => void) | null = null
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
        return new Promise<Response>(() => {}) // never answers
      }
      if (url.includes('/api/v1/auth/browser-sessions')) {
        listReads++
        if (listReads === 1) return listAnswer([chromeRow(), safariRow()])
        // The reload after the abandoned action: held while pending.
        return new Promise<Response>((resolve) => {
          releaseReload = () => resolve(listAnswer([chromeRow(), safariRow()]))
        })
      }
      // Anything unexpected falls through here. The shell's known side queries
      // are mocked schema-valid at the @/lib/api boundary above; this fallback
      // answers 200 {} so a surprise URL reads as a schema mismatch, never as
      // a transport failure (status 0 flips the gateway-offline state).
      return jsonResponse({}, 200)
    })
    vi.stubGlobal('fetch', fetchMock)
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      await confirmEndSafari()
      // Advance past the 15-second limit.
      await vi.advanceTimersByTimeAsync(15_500)
      // The dialog closed; the reload announces itself while held.
      await waitFor(
        () =>
          expect(
            screen.queryByRole('button', { name: 'End sign-in' }),
            'the dialog closes at the limit',
          ).not.toBeInTheDocument(),
        { timeout: 5000 },
      )
      expect(
        await screen.findByText('Checking the list…', {}, { timeout: 5000 }),
        'the reconciliation reload announces itself',
      ).toBeInTheDocument()
      ;(releaseReload as (() => void) | null)?.()
      expect(
        await screen.findByText(
          'No answer was received for ending Safari on iPadOS. The list below has been refreshed.',
          {},
          { timeout: 5000 },
        ),
        'the 15-second limit announces the no-answer text (D-17 row 5a text)',
      ).toBeInTheDocument()
      // No retry: the End was called exactly once.
      const endCalls = fetchMock.mock.calls.filter(([u]) =>
        String(u).includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB'),
      )
      expect(endCalls, 'no retry after the 15-second limit').toHaveLength(1)
    } finally {
      ;(releaseReload as (() => void) | null)?.()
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
  it('outcome notices announce in the section\'s polite live region, exactly once', async () => {
    // Spec ("UI Screens and States", S6 / outcome rule): each outcome is
    // announced once through the section's polite live region
    // (`role="status"`); a Callout that needs action uses its own alert
    // semantics; no toast. The screen carries several role="status" regions
    // (other sections' shells), so the row asserts the outcome text appears
    // in EXACTLY ONE status region — the announcement exists and is single.
    let listReads = 0
    mockFetch([
      (url) => {
        if (url.includes('/api/v1/auth/browser-sessions/BBBBBBBBBBBBBBBB')) {
          return jsonResponse('', 204)
        }
        if (url.includes('/api/v1/auth/browser-sessions')) {
          listReads++
          return listAnswer(listReads === 1 ? [chromeRow(), safariRow()] : [chromeRow()])
        }
        return undefined
      },
    ])
    await openSignInSection()
    await expectRows([chromeRow(), safariRow()])
    await confirmEndSafari()
    await screen.findByText('Safari on iPadOS is signed out.', {}, { timeout: 5000 })
    const carriers = screen
      .getAllByRole('status')
      .filter((region) => region.textContent === 'Safari on iPadOS is signed out.')
    expect(
      carriers,
      'FR-094/D-17: the outcome announces once, through a polite live region',
    ).toHaveLength(1)
    expect(
      carriers[0].closest('[aria-live="polite"]'),
      'the region announces politely',
    ).not.toBeNull()
  })
})
