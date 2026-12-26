/**
 * signinSection.test.tsx — signed-in-browsers-spec.md.
 *
 * Test Plan order 25 (User Story 8; "UI Screens and States" S1–S6, dataset
 * D-17, FR-074, FR-090, FR-103, FR-106). The section mounts through the real
 * dispatcher (`SettingsSectionBody` case 'signin' — the seam FR-103 names),
 * so at GREEN the tests drive the real `SignInSection` with its real data
 * client; only the transport (global fetch) is stubbed.
 *
 * Oracles (spec, never code):
 *   - S2 anatomy: current browser first with "This browser" and no End
 *     button; every other row carries an End button whose accessible name is
 *     "End <label>" (a11y rule); the limit line is exact (FR-091's sentence,
 *     restart clause included); "Sign out other browsers…" only when at
 *     least one other row exists (S6 shows the Empty state instead).
 *   - FR-074: the dialogs say "browser"/"sign-in" — End confirm title "End
 *     this browser's sign-in?" with button "End sign-in"; bulk confirm
 *     "Sign out other browsers?" with body "Every browser except this one
 *     will be signed out. You stay signed in here." — both ConfirmDialog.
 *   - D-17 outcome rows 1–12 (+5a, 5b): the exact live-region texts, the
 *     list state after each outcome, the 15-second client limit (FR-106)
 *     counting as "no answer", and the 401 outcome going to the sign-in
 *     screen (FR-097).
 *   - Focus after a completed End lands on the End button of the row that
 *     now sits where the removed row was (a11y rules).
 *
 * RED on release: `settingsSections.ts` has no 'signin' section and
 * `SettingsSectionBody` has no case for it, so the dispatcher renders
 * nothing — every test fails at its first lookup, naming the missing
 * section (FR-103). The `as SettingsSectionId` cast below IS that RED
 * state, spelled out; at GREEN the union gains 'signin' and the cast is a
 * no-op.
 *
 * 2026-12-20 reconciliation against the build (epic #1096 lane C): fixtures
 * carry `signed_in_at` (the contract's required field,
 * contracts/components/schemas/BrowserSession.yaml line 10 — the pack's
 * `issued_at` was a defect); the End rows click their ConfirmDialog confirm
 * (FR-074) so the request really starts; the mock server mutates its list on
 * the answers the spec's outcome table pairs with a row result, and network
 * failures leave the rows (the server never processed the request); the
 * shared loader waits the first row's label; a CSRF cookie is set so every
 * state-changing row walks the real http.ts request path; the type errors
 * are fixed. TWO rows are RED BY ORDER (CA rulings 00:33Z/00:34Z) until the
 * frontend build lands their behaviour: R2 (the 401 route) and R4 (the S5a
 * announcements) — every other row must pass on the build.
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { render, screen, fireEvent, within, cleanup, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { SettingsSectionBody } from '@/components/settings/SettingsSectionBody'
import type { SettingsSectionId } from '@/components/settings/settingsSections'
import { ApiError } from '@/lib/api-error'

// FR-097 (code map): a 401 rides queryClient.ts::handleAuthError's fresh
// validity recheck BEFORE any forced sign-out. The recheck's request
// (`validateToken`) is controlled per row, in the authRecheck.test.ts style:
// 'ok' is the default, row 12 answers 'unauthorized', and R2 holds the
// recheck open ('deferred') to prove no forceLogout runs directly.
const recheck = vi.hoisted(() => ({
  kind: 'ok' as 'ok' | 'unauthorized' | 'deferred',
  release: undefined as (() => void) | undefined,
  validateToken: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  recheck.validateToken.mockImplementation(async () => {
    switch (recheck.kind) {
      case 'ok':
        return { username: 'recheck-tester' }
      case 'unauthorized':
        throw new ApiError(401, 'invalid session')
      case 'deferred':
        return new Promise<never>((_resolve, reject) => {
          recheck.release = () => reject(new ApiError(401, 'invalid session'))
        })
    }
  })
  return { ...actual, validateToken: recheck.validateToken }
})

// ── Fixtures (C-1 BrowserSessionList shape; labels from D-16) ────────────────

const iso = (msFromNow: number) => new Date(Date.now() + msFromNow).toISOString()
const HOUR = 3_600_000

interface FakeSession {
  id: string
  label: string
  device_kind: string
  current: boolean
  signed_in_at: string
  expires_at: string
  last_used_at?: string
}

const chrome = (): FakeSession => ({
  id: 'aaaaaaaaaaaaaaaa',
  label: 'Chrome on macOS',
  device_kind: 'desktop',
  current: true,
  signed_in_at: iso(-1 * HOUR),
  expires_at: iso(23 * HOUR),
  last_used_at: iso(-2_000),
})
const safari = (): FakeSession => ({
  id: 'bbbbbbbbbbbbbbbb',
  label: 'Safari on iPadOS',
  device_kind: 'tablet',
  current: false,
  signed_in_at: iso(-2 * HOUR),
  expires_at: iso(22 * HOUR),
  last_used_at: iso(-2 * HOUR),
})
const firefox = (): FakeSession => ({
  id: 'cccccccccccccccc',
  label: 'Firefox on Linux',
  device_kind: 'desktop',
  current: false,
  signed_in_at: iso(-5 * HOUR),
  expires_at: iso(19 * HOUR),
  last_used_at: iso(-5 * HOUR),
})

/** The sessions the mocked list endpoint serves right now. */
let currentList: FakeSession[] = []

type Reply =
  | { status: number; body?: unknown }
  | { fail: 'network' }
  | { hang: true }

interface Route {
  method: string
  /** Matched as a substring of the request path. */
  path: string
  reply: Reply | ((init: RequestInit, path: string) => Reply | Promise<Reply>)
}

let routes: Route[] = []

function jsonResponse(status: number, body: unknown): Response {
  // 204/205/304 are null-body statuses: the Response constructor throws on a
  // body for them, and the client would read that throw as a network failure
  // instead of the scripted answer.
  if (status === 204 || status === 205 || status === 304) return new Response(null, { status })
  return new Response(JSON.stringify(body ?? {}), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

async function mockedFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const url = String(input)
  const method = (init?.method ?? 'GET').toUpperCase()
  for (const r of routes) {
    if (r.method === method && url.includes(r.path)) {
      const reply = typeof r.reply === 'function' ? await r.reply(init ?? {}, url) : r.reply
      if ('fail' in reply) throw new TypeError('Failed to fetch')
      if ('hang' in reply) {
        // FR-106: the request never answers; only an abort ends it.
        const signal = init?.signal
        return new Promise<Response>((_resolve, reject) => {
          if (signal?.aborted) reject(new DOMException('Aborted', 'AbortError'))
          else signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
        })
      }
      return jsonResponse(reply.status, reply.body)
    }
  }
  // Unmatched reads (the CSRF recovery's /state, incidental polls) succeed.
  if (method === 'GET') return jsonResponse(200, {})
  return jsonResponse(404, { error: 'no such route in the test harness' })
}

const listRoute = (): Route => ({
  method: 'GET',
  path: '/api/v1/auth/browser-sessions',
  reply: () => ({ status: 200, body: { sessions: currentList, max_sessions: 10 } }),
})
const endRoute = (id: string, reply: Route['reply']): Route => ({
  method: 'DELETE',
  path: `/api/v1/auth/browser-sessions/${id}`,
  reply,
})
const bulkRoute = (reply: Route['reply']): Route => ({
  method: 'POST',
  path: '/api/v1/auth/browser-sessions/sign-out-others',
  reply,
})

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SettingsSectionBody section={'signin' as SettingsSectionId} />
    </QueryClientProvider>,
  )
}

async function openLoadedSection(rows: FakeSession[] = [chrome(), safari(), firefox()]) {
  currentList = rows
  routes = [listRoute()]
  renderSection()
  // The section body is the RED surface: on release nothing renders, so the
  // first lookup names the missing section (FR-103) instead of an oracle.
  // The wait keys on the FIRST row's label (current first), so lists without
  // Safari load too.
  await screen.findByText(rows[0].label, {}, { timeout: 5000 })
}

/** The fetch stub's handle, for request-count assertions. */
let fetchMock: ReturnType<typeof vi.fn>
let originalCsrf: string | undefined

beforeEach(() => {
  // Rows run on the fake clock (authRecheck.test.ts's pattern) so a row's
  // forceLogout schedules its debounce reset where afterEach can fire it.
  // shouldAdvanceTime keeps the clock ticking with real time, which the
  // waitFor-based rows need (plain fake timers freeze RTL's polling — row 5a
  // already runs this way).
  vi.useFakeTimers({ shouldAdvanceTime: true })
  fetchMock = vi.fn(mockedFetch)
  vi.stubGlobal('fetch', fetchMock)
  // The client refuses a state-changing request without the CSRF cookie
  // (http.ts::gateAndDispatch, csrf_missing). The cookie is set so every
  // row walks the real request path (the r51e test pattern).
  originalCsrf = document.cookie.split('; ').find((cookie) => cookie.startsWith('csrf='))
  document.cookie = 'csrf=laneC-signin-section; Path=/'
  recheck.kind = 'ok'
  recheck.release = undefined
  recheck.validateToken.mockClear()
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  // Row isolation (CA ruling 20 Dec 00:33Z (2)): a row that signed out
  // through forceLogout leaves its 2-second debounce window armed
  // (authLogout.ts:240 — _logoutScheduled/_redirecting reset after 2 s), and
  // with real timers the next row's forceLogout was swallowed by that window
  // (CA R2 failed only in file order). Rows run on the fake clock, so firing
  // it past the window here restores a clean module for the next row. This
  // mirrors authRecheck.test.ts's afterEach. Test-side only: no reset export
  // is added to authLogout.ts (R2 rule — never change product code for this).
  vi.advanceTimersByTime(2_000)
  vi.useRealTimers()
  routes = []
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
})

// ── S2 anatomy ───────────────────────────────────────────────────────────────

describe('S2 loaded — row anatomy and the limit line', () => {
  it('rows show current browser first with "This browser" and no End button on it', async () => {
    await openLoadedSection()
    const list = screen.getByRole('list')
    const items = within(list).getAllByRole('listitem')
    expect(items[0], 'the current browser is the first row').toHaveTextContent('Chrome on macOS')
    expect(within(items[0]).getByText('This browser')).toBeInTheDocument()
    expect(within(items[0]).queryByRole('button', { name: /^End / })).not.toBeInTheDocument()
    // The other rows carry End buttons with their accessible names (a11y rule).
    expect(within(items[1]).getByRole('button', { name: 'End Safari on iPadOS' })).toBeInTheDocument()
    expect(within(items[2]).getByRole('button', { name: 'End Firefox on Linux' })).toBeInTheDocument()
  })

  it('the limit line is exact (FR-091 sentence, restart clause included)', async () => {
    await openLoadedSection()
    expect(
      screen.getByText(
        'Up to 10 browsers stay signed in at once. Signing in on an 11th ends the one used longest ago. After the server restarts, browsers not used since then are ended first, earliest sign-in first.',
      ),
    ).toBeInTheDocument()
  })

  it('"Sign out other browsers…" shows when another row exists', async () => {
    await openLoadedSection()
    expect(screen.getByRole('button', { name: 'Sign out other browsers…' })).toBeInTheDocument()
  })

  it('S6: one sign-in shows this browser and the Empty state, no bulk button', async () => {
    await openLoadedSection([chrome()])
    expect(screen.getByText('Chrome on macOS')).toBeInTheDocument()
    expect(screen.getByText('No other browsers are signed in')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign out other browsers…' })).not.toBeInTheDocument()
  })

  it('a label containing markup renders as text (D-16 row 13; UI rule)', async () => {
    const markupRow = { ...safari(), label: 'Chrome/120 <script>' }
    await openLoadedSection([chrome(), markupRow])
    expect(screen.getByText('Chrome/120 <script>', { exact: false })).toBeInTheDocument()
    expect(document.querySelectorAll('script').length, 'no markup may execute').toBe(0)
  })

  it('S3: a failed load shows the error callout with Retry, and Retry reloads', async () => {
    let listCalls = 0
    routes = [
      {
        method: 'GET',
        path: '/api/v1/auth/browser-sessions',
        reply: () => {
          listCalls++
          return listCalls === 1 ? { status: 500, body: { error: 'boom' } } : { status: 200, body: { sessions: currentList, max_sessions: 10 } }
        },
      },
    ]
    renderSection()
    expect(await screen.findByText(/Signed-in browsers could not be loaded:/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.getByText('Chrome on macOS')).toBeInTheDocument())
  })

  it('no credential material is rendered anywhere (BrowserSession properties only)', async () => {
    await openLoadedSection()
    // Any bcrypt hash shape or raw id.secret cookie value is banned from the
    // screen (the list response carries none of it; the section must not
    // render the row ids either — they are server identity, not copy).
    expect(document.body.textContent).not.toMatch(/\$2[aby]\$/)
    expect(screen.queryByText('aaaaaaaaaaaaaaaa')).not.toBeInTheDocument()
  })
})

// ── Confirmations (FR-074) ───────────────────────────────────────────────────

describe('FR-074 — the confirmations say browser and sign-in', () => {
  it("End confirm: title \"End this browser's sign-in?\", button \"End sign-in\"; Cancel ends nothing", async () => {
    await openLoadedSection()
    // No endRoute on purpose: any DELETE would hit the harness's unmatched
    // fallback — the count below proves Cancel ends nothing (FR-074).
    const deleteCalls = () =>
      (fetchMock.mock.calls as Array<[RequestInfo | URL, RequestInit | undefined]>).filter(
        ([url, init]) =>
          String(url).includes('/api/v1/auth/browser-sessions/') &&
          (init?.method ?? 'GET').toUpperCase() === 'DELETE',
      ).length
    const opener = screen.getByRole('button', { name: 'End Safari on iPadOS' })
    // jsdom does not move focus on a synthesized click; a real click leaves
    // the opener focused. Focus it first, or the dialog's focus return has
    // nothing to return to (it restores the previously focused element).
    opener.focus()
    fireEvent.click(opener)
    expect(await screen.findByText("End this browser's sign-in?")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'End sign-in' })).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByText("End this browser's sign-in?")).not.toBeInTheDocument())
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
    expect(deleteCalls(), 'FR-074: Cancel sends no DELETE').toBe(0)
    // A closed confirmation returns focus to the button that opened it.
    await waitFor(() => expect(screen.getByRole('button', { name: 'End Safari on iPadOS' })).toHaveFocus())
  })

  it('bulk confirm: "Sign out other browsers?", body names staying signed in, button "Sign out other browsers"', async () => {
    await openLoadedSection()
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    expect(await screen.findByText('Sign out other browsers?')).toBeInTheDocument()
    expect(screen.getByText('Every browser except this one will be signed out. You stay signed in here.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign out other browsers' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
  })

  it('S4: while the End request is pending the other End buttons and the bulk button are disabled', async () => {
    let release: (() => void) | undefined
    currentList = [chrome(), safari(), firefox()]
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => {
        return new Promise<Reply>((resolve) => {
          release = () => resolve({ status: 204 })
        })
      }),
    ]
    renderSection()
    await screen.findByText('Safari on iPadOS')
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    // The request starts only when the confirmation is confirmed (FR-074).
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    // S4: the confirmation's button shows its pending state and the other End
    // and bulk buttons are disabled. The open dialog hides the background
    // buttons from the accessibility tree (aria-hidden), so hidden: true is
    // required to reach them.
    expect(await screen.findByRole('button', { name: 'Ending…' })).toBeDisabled()
    const bulk = screen.getByRole('button', { name: 'Sign out other browsers…', hidden: true })
    const firefoxEnd = screen.getByRole('button', { name: 'End Firefox on Linux', hidden: true })
    expect(bulk).toBeDisabled()
    expect(firefoxEnd).toBeDisabled()
    release?.()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Sign out other browsers…', hidden: true })).not.toBeDisabled(),
    )
  })
})

// ── D-17 outcomes ────────────────────────────────────────────────────────────

/** Asserts the exact text is rendered inside the section's polite live region. */
async function expectLiveRegion(text: string) {
  // The announcement lands one tick after the reload finishes (the section's
  // announce clears and then sets the region's text), so wait for it.
  const node = await screen.findByText(text)
  // The spec names the polite live region role="status" (which implies
  // aria-live="polite"); either spelling is the region it describes.
  expect(
    node.closest('[role="status"], [aria-live="polite"]'),
    `${text} must be announced in the section's polite live region`,
  ).not.toBeNull()
}

describe('D-17 — End outcomes', () => {
  it('row 1: End → 204 announces "Safari on iPadOS is signed out."; the list reloads without Safari', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // The server removed the session: the reload serves the list without it.
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 204 }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
    await expectLiveRegion('Safari on iPadOS is signed out.')
    expect(screen.getByText('Firefox on Linux')).toBeInTheDocument()
    // Focus follows the row that now sits where the removed row was.
    expect(screen.getByRole('button', { name: 'End Firefox on Linux' })).toHaveFocus()
  })

  it('row 2: End → 404 browser_session_not_found announces "That browser was already signed out."', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // Already gone server-side: the reload serves the list without it.
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return {
          status: 404,
          body: { error: 'no signed-in browser with this id', code: 'browser_session_not_found' },
        }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    expect(await screen.findByText('That browser was already signed out.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 3: End → the uncoded save-failed 500 announces the error-answer text and reloads', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // The uncoded save-failed answer means the sign-out happened but the
      // save did not persist it: the session is ended (not listed), the file
      // still holds it (D-7 row 12 in the Go pack).
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    expect(
      await screen.findByText('Ending Safari on iPadOS answered with an error. The list below shows the current state.'),
    ).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 4: End → any other 500 announces the same text as row 3', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 500, body: { error: 'disk on fire' } }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    expect(
      await screen.findByText('Ending Safari on iPadOS answered with an error. The list below shows the current state.'),
    ).toBeInTheDocument()
    // "Whatever the reload shows": the server did not end the session, so the
    // row stays.
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
  })

  it('row 5: End → network failure announces the no-answer text and refreshes the list', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    expect(
      await screen.findByText('No answer was received for ending Safari on iPadOS. The list below has been refreshed.'),
    ).toBeInTheDocument()
    // The request never reached the server, so the refreshed list keeps the
    // rows ("whatever the reload shows" — rows kept).
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
    expect(screen.getByText('Firefox on Linux')).toBeInTheDocument()
  })

  it('row 5a: no answer within 15 s counts as no answer (FR-106), same text as row 5', async () => {
    // FR-106: the 15-second abort timer is armed by the request itself, so
    // the fake timers must run BEFORE the request starts;
    // shouldAdvanceTime keeps the findBy* waits live.
    vi.useFakeTimers({ shouldAdvanceTime: true })
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ hang: true }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    // FR-106: one AbortSignal with a 15-second limit; the pending state ends
    // at the limit and the outcome is "no answer" — never "ended".
    await vi.advanceTimersByTimeAsync(15_000)
    expect(
      await screen.findByText(
        'No answer was received for ending Safari on iPadOS. The list below has been refreshed.',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText('Safari on iPadOS is signed out.')).not.toBeInTheDocument()
    // The request never reached the server: the refreshed list keeps the row.
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
  })

  it('row 5b: End → network failure and the reload fails too keeps the rows and says the list may be out of date', async () => {
    await openLoadedSection()
    // These routes are installed AFTER the initial load succeeded, so the
    // reload is this GET route's FIRST call — it must fail from that call on.
    routes = [
      {
        method: 'GET',
        path: '/api/v1/auth/browser-sessions',
        reply: () => ({ fail: 'network' }),
      },
      endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    expect(
      await screen.findByText(
        'No answer was received for ending Safari on iPadOS, and the list could not be refreshed. It may be out of date.',
      ),
    ).toBeInTheDocument()
    // Rows kept: S5a warns, it does not empty the section.
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
    expect(
      screen.getByText('The list could not be refreshed: no answer was received from the server. It may be out of date.'),
    ).toBeInTheDocument()
  })
})

describe('D-17 — Sign out other browsers outcomes', () => {
  it('row 6: {ended: 2} announces "2 other browsers are signed out."; only Chrome remains', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // Both other sessions were ended: the reload serves only the current row.
      bulkRoute(() => {
        currentList = currentList.filter((s) => s.current)
        return { status: 200, body: { ended: 2 } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    expect(await screen.findByText('2 other browsers are signed out.')).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument()
      expect(screen.queryByText('Firefox on Linux')).not.toBeInTheDocument()
    })
    expect(screen.getByText('Chrome on macOS')).toBeInTheDocument()
  })

  it('row 7: {ended: 1} announces "1 other browser is signed out."', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // One session was ended: the reload serves the current row and the survivor.
      bulkRoute(() => {
        currentList = currentList.filter((s) => s.id !== 'cccccccccccccccc')
        return { status: 200, body: { ended: 1 } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    expect(await screen.findByText('1 other browser is signed out.')).toBeInTheDocument()
  })

  it('row 8: {ended: 0} announces "No other browsers were signed in."', async () => {
    await openLoadedSection()
    routes = [listRoute(), bulkRoute(() => ({ status: 200, body: { ended: 0 } }))]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    expect(await screen.findByText('No other browsers were signed in.')).toBeInTheDocument()
  })

  it('row 9: bulk → the uncoded save-failed 500 announces the bulk error text and reloads (only Chrome)', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      // The uncoded save-failed answer: every other session was ended (not
      // listed any more) while the save did not persist it (D-7 row 12 shape).
      bulkRoute(() => {
        currentList = currentList.filter((s) => s.current)
        return { status: 500, body: { error: 'Signed out, but the change could not be saved' } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    expect(
      await screen.findByText('Signing out other browsers answered with an error. The list below shows the current state.'),
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument()
      expect(screen.getByText('Chrome on macOS')).toBeInTheDocument()
    })
  })

  it('row 10: bulk → network failure, reload works: the no-answer text with a refreshed list', async () => {
    await openLoadedSection()
    routes = [listRoute(), bulkRoute(() => ({ fail: 'network' }))]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    expect(
      await screen.findByText('No answer was received for signing out other browsers. The list below has been refreshed.'),
    ).toBeInTheDocument()
    // The request never reached the server: the rows remain.
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
    expect(screen.getByText('Firefox on Linux')).toBeInTheDocument()
  })

  it('row 12: a 401 on any action takes the app to the sign-in screen (FR-097)', async () => {
    await openLoadedSection()
    // The fresh validity recheck confirms the 401 (FR-097; the route through
    // handleAuthError is pinned by the R2 row below).
    recheck.kind = 'unauthorized'
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 401 }))]
    window.location.hash = '#/workspaces/ws-1'
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await waitFor(
      () => expect(window.location.hash).toBe('#/login'),
      { timeout: 5000 },
    )
  })
})

// ── CA additions 00:33Z/00:34Z — RED by order until the build lands them ─────

describe('CA R2 — the 401 route: recheck first, never forceLogout directly (FR-097)', () => {
  it('a 401 on the section\'s own request runs the fresh validity check first; only its verdict signs out', async () => {
    await openLoadedSection()
    recheck.kind = 'deferred' // hold the recheck open
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 401 }))]
    window.location.hash = '#/workspaces/ws-1'
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    // The 401 goes through handleAuthError's fresh validity check (code map,
    // FR-097): the recheck's request must start BEFORE any forced sign-out.
    await waitFor(() => expect(recheck.validateToken).toHaveBeenCalled(), { timeout: 5000 })
    expect(window.location.hash, 'no direct forceLogout while the recheck runs').not.toBe('#/login')
    // Only the 'unauthorized' verdict signs out.
    recheck.release?.()
    await waitFor(() => expect(window.location.hash).toBe('#/login'), { timeout: 5000 })
  })
})

describe('CA R4 — the S5a stale warning announcements', () => {
  it('announced once through the polite status region when no outcome line precedes it; role="note" after a no-answer outcome; no toast, no alert', async () => {
    // Part 1 — a failed reload on its own (End → 204, refresh fails): the
    // stale situation has no outcome line, so the S5a text is announced once
    // through the section's polite status region (CA ruling 4; spec S5a,
    // outcome-table refresh-failed rows, and the a11y announcement bullet).
    await openLoadedSection()
    // These routes are installed AFTER the initial load succeeded, so the
    // reload is this GET route's FIRST call — it must fail from that call on.
    routes = [
      {
        method: 'GET',
        path: '/api/v1/auth/browser-sessions',
        reply: () => ({ fail: 'network' }),
      },
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 204 }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    const stale1 = await screen.findAllByText(/The list could not be refreshed: .+ It may be out of date\./)
    expect(stale1.length, 'the S5a warning shows').toBeGreaterThanOrEqual(1)
    const announced1 = stale1.filter((node) => node.closest('[role="status"], [aria-live="polite"]'))
    expect(
      announced1,
      'with no outcome line before it, the S5a text is announced once through the polite status region',
    ).toHaveLength(1)
    expect(document.querySelector('[role="alert"]'), 'no toast, no alert for S5a').toBeNull()

    // Part 2 — after a no-answer outcome (End → network failure, refresh
    // fails): the outcome line announces the situation once; the S5a warning
    // is role="note" and is NOT announced a second time.
    cleanup()
    // The initial load succeeds; the reload (this GET route's later calls)
    // fails — the route below fails from its FIRST call because it is
    // installed before the render and the first load must succeed. Use a
    // counted route here: load 1 succeeds, every later call fails.
    let loads = 0
    currentList = [chrome(), safari(), firefox()]
    routes = [
      {
        method: 'GET',
        path: '/api/v1/auth/browser-sessions',
        reply: () => {
          loads++
          return loads === 1 ? { status: 200, body: { sessions: currentList, max_sessions: 10 } } : { fail: 'network' }
        },
      },
      endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' })),
    ]
    renderSection()
    await screen.findByText('Safari on iPadOS', {}, { timeout: 5000 })
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await expectLiveRegion(
      'No answer was received for ending Safari on iPadOS, and the list could not be refreshed. It may be out of date.',
    )
    const stale2 = screen.getAllByText(/The list could not be refreshed: .+ It may be out of date\./)
    expect(stale2, 'exactly one S5a warning').toHaveLength(1)
    expect(
      stale2[0].closest('[role="status"], [aria-live="polite"]'),
      'after a no-answer outcome the S5a warning is not announced a second time',
    ).toBeNull()
    expect(stale2[0].closest('[role="note"]'), 'the S5a warning is role="note"').not.toBeNull()
  })
})

// ── G-23 — the outcome texts are visible, in the ONE status region, above the
// list (spec line 408 "Inline text" + the outcome table 410–418; #1096). The
// existing D-17 rows assert region MEMBERSHIP only — a text inside role="status"
// can still be invisible (sr-only). These rows pin the full target shape: the
// exact spec text inside the role="status" region, sr-only on NEITHER the
// element NOR any ancestor, the region BEFORE the list in document order,
// exactly ONE status region, and for "no answer, refresh failed" the warning
// text visible exactly once (any status copy of it may exist only as sr-only).
// Oracles from the spec lines, never from the code.

/** True when el or any ancestor carries the sr-only class (invisible by CSS). */
function hasSrOnlyAncestor(el: Element): boolean {
  let node: Element | null = el
  while (node) {
    if (node.classList.contains('sr-only')) return true
    node = node.parentElement
  }
  return false
}

/**
 * The G-23 shape for one outcome text: the exact spec text sits inside the
 * role="status" region, visible (no sr-only on it or any ancestor), the
 * section carries exactly ONE status region at the settled moment, and that
 * region precedes the list in document order ("The list below …").
 */
async function expectG23OutcomeShape(text: string) {
  const node = await screen.findByText(text)
  const region = node.closest('[role="status"]')
  expect(region, `${text} must sit inside the role="status" region (spec line 408)`).not.toBeNull()
  expect(
    hasSrOnlyAncestor(node),
    `${text} must not carry sr-only on itself or any ancestor (G-23: the outcome text is visible inline)`,
  ).toBe(false)
  // Scoped to the Sign-in section's row container (data-settings-row, FR-075):
  // other components may render their own status regions elsewhere on the
  // document; the one visible status region is this section's.
  const row = document.querySelector('[data-settings-row="signed-in-browsers"]')
  expect(row, 'the Sign-in section row container must be rendered').not.toBeNull()
  const regions = row!.querySelectorAll('[role="status"]')
  expect(regions.length, `exactly one role="status" region inside the Sign-in section (G-23); found ${regions.length}`).toBe(1)
  const list = screen.getByRole('list', { name: 'Signed-in browsers' })
  expect(
    region!.compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING,
    'the status region must come before the list in document order (G-23: above the list)',
  ).toBeTruthy()
}

describe('G-23 — outcome texts are visible, in the one status region, above the list', () => {
  it('the status region is permanently mounted and empty before any action, above the list', async () => {
    await openLoadedSection()
    // Scoped to the Sign-in section's row container (data-settings-row, FR-075):
    // other components may render their own status regions elsewhere.
    const row = document.querySelector('[data-settings-row="signed-in-browsers"]')
    expect(row, 'the Sign-in section row container must be rendered').not.toBeNull()
    const regions = row!.querySelectorAll('[role="status"]')
    expect(
      regions.length,
      `exactly one role="status" region inside the Sign-in section before any action (G-23); found ${regions.length}`,
    ).toBe(1)
    const list = screen.getByRole('list', { name: 'Signed-in browsers' })
    expect(
      regions[0].compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the status region must come before the list in document order (G-23: above the list)',
    ).toBeTruthy()
  })

  it('End 204: "Safari on iPadOS is signed out." is a visible line in the one status region, above the list', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 204 }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await expectG23OutcomeShape('Safari on iPadOS is signed out.')
  })

  it('End 404: "That browser was already signed out." is a visible line in the one status region, above the list', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 404, body: { error: 'no signed-in browser with this id', code: 'browser_session_not_found' } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await expectG23OutcomeShape('That browser was already signed out.')
  })

  it('End 500: "Ending Safari on iPadOS answered with an error. The list below shows the current state." is a visible line in the one status region', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 500, body: { error: 'boom' } })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await expectG23OutcomeShape('Ending Safari on iPadOS answered with an error. The list below shows the current state.')
  })

  it('bulk n>1: "2 other browsers are signed out." is a visible line in the one status region, above the list', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      bulkRoute(() => {
        currentList = currentList.filter((s) => s.current)
        return { status: 200, body: { ended: 2 } }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'Sign out other browsers…' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out other browsers' }))
    await expectG23OutcomeShape('2 other browsers are signed out.')
  })

  it('End: no answer, refresh failed — the warning text is visible exactly once; any status copy is sr-only only', async () => {
    await openLoadedSection()
    // The End and the reload both fail (row 5b scenario): network failure
    // counts as "no answer" (FR-106), the refresh failure keeps the rows and
    // shows the S5a warning.
    routes = [
      { method: 'GET', path: '/api/v1/auth/browser-sessions', reply: () => ({ fail: 'network' }) },
      endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await screen.findByText(
      'No answer was received for ending Safari on iPadOS, and the list could not be refreshed. It may be out of date.',
    )
    const warning = 'The list could not be refreshed: no answer was received from the server. It may be out of date.'
    const matches = screen.getAllByText(warning)
    const visible = matches.filter((el) => !hasSrOnlyAncestor(el))
    expect(
      visible.length,
      `the warning text must be visible exactly once (G-23); found ${visible.length} visible of ${matches.length} in the DOM`,
    ).toBe(1)
    for (const hidden of matches.filter((el) => hasSrOnlyAncestor(el))) {
      expect(
        hidden.closest('[role="status"]'),
        'a non-visible copy of the warning text may exist only as the status region sr-only copy (G-23)',
      ).not.toBeNull()
    }
  })
})

describe('S6 — the outcome line stays until the next action', () => {
  it('while a second action is pending, the first action\'s outcome text is already gone', async () => {
    await openLoadedSection()
    // First action completes: End Safari on iPadOS, its outcome line is drawn
    // in the one status region (the G-23 shape rows pin that region).
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => {
        currentList = currentList.filter((s) => s.id !== 'bbbbbbbbbbbbbbbb')
        return { status: 204 }
      }),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await screen.findByText('Safari on iPadOS is signed out.')
    // The second action STARTS and stays pending (its End request hangs — the
    // FR-106 no-answer shape): the confirm button shows its pending state
    // ("Ending…", spec S4), and the first action's outcome line must already
    // be gone. The outcome line stays only until the next action starts
    // (spec :408, S6 Outcome; docs/settings.md:520: "it stays until your
    // next action").
    routes = [
      listRoute(),
      endRoute('cccccccccccccccc', () => ({ hang: true })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Firefox on Linux' }))
    fireEvent.click(await screen.findByRole('button', { name: 'End sign-in' }))
    await screen.findByRole('button', { name: 'Ending…' })
    await waitFor(() =>
      expect(screen.queryByText('Safari on iPadOS is signed out.')).not.toBeInTheDocument(),
    )
  })
})
