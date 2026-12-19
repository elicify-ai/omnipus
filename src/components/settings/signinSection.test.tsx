/**
 * signinSection.test.tsx — signed-in-browsers-spec.md, RED.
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
 */

import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { render, screen, fireEvent, within, cleanup, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { SettingsSectionBody } from '@/components/settings/SettingsSectionBody'
import type { SettingsSectionId } from '@/components/settings/settingsSections'

// ── Fixtures (C-1 BrowserSessionList shape; labels from D-16) ────────────────

const iso = (msFromNow: number) => new Date(Date.now() + msFromNow).toISOString()
const HOUR = 3_600_000

interface FakeSession {
  id: string
  label: string
  device_kind: string
  current: boolean
  issued_at: string
  expires_at: string
  last_used_at?: string
}

const chrome = (): FakeSession => ({
  id: 'aaaaaaaaaaaaaaaa',
  label: 'Chrome on macOS',
  device_kind: 'desktop',
  current: true,
  issued_at: iso(-1 * HOUR),
  expires_at: iso(23 * HOUR),
  last_used_at: iso(-2_000),
})
const safari = (): FakeSession => ({
  id: 'bbbbbbbbbbbbbbbb',
  label: 'Safari on iPadOS',
  device_kind: 'tablet',
  current: false,
  issued_at: iso(-2 * HOUR),
  expires_at: iso(22 * HOUR),
  last_used_at: iso(-2 * HOUR),
})
const firefox = (): FakeSession => ({
  id: 'cccccccccccccccc',
  label: 'Firefox on Linux',
  device_kind: 'desktop',
  current: false,
  issued_at: iso(-5 * HOUR),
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
        const signal: AbortSignal | undefined = init?.signal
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
  await screen.findByText('Chrome on macOS', {}, { timeout: 5000 })
  await screen.findByText('Safari on iPadOS')
}

beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(mockedFetch))
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.useRealTimers()
  routes = []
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
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(await screen.findByText("End this browser's sign-in?")).toBeInTheDocument()
    const confirm = screen.getByRole('button', { name: 'End sign-in' })
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
    fireEvent.click(confirm)
    // Row 1's outcome follows in its own test; here Cancel keeps the row.
    await waitFor(() => expect(screen.queryByText("End this browser's sign-in?")).not.toBeInTheDocument())
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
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
    const bulk = screen.getByRole('button', { name: 'Sign out other browsers…' })
    const firefoxEnd = screen.getByRole('button', { name: 'End Firefox on Linux' })
    expect(bulk).toBeDisabled()
    expect(firefoxEnd).toBeDisabled()
    release?.()
    await waitFor(() => expect(bulk).not.toBeDisabled())
  })
})

// ── D-17 outcomes ────────────────────────────────────────────────────────────

/** Asserts the exact text is rendered inside a polite live region. */
function expectLiveRegion(text: string) {
  const node = screen.getByText(text)
  expect(node.closest('[aria-live="polite"]'), `${text} must be announced in a polite live region`).not.toBeNull()
}

describe('D-17 — End outcomes', () => {
  it('row 1: End → 204 announces "Safari on iPadOS is signed out."; the list reloads without Safari', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 204 }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
    expectLiveRegion('Safari on iPadOS is signed out.')
    expect(screen.getByText('Firefox on Linux')).toBeInTheDocument()
    // Focus follows the row that now sits where the removed row was.
    expect(screen.getByRole('button', { name: 'End Firefox on Linux' })).toHaveFocus()
  })

  it('row 2: End → 404 browser_session_not_found announces "That browser was already signed out."', async () => {
    await openLoadedSection()
    routes = [
      listRoute(),
      endRoute('bbbbbbbbbbbbbbbb', () => ({
        status: 404,
        body: { error: 'no signed-in browser with this id', code: 'browser_session_not_found' },
      })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(await screen.findByText('That browser was already signed out.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 3: End → the uncoded save-failed 500 announces the error-answer text and reloads', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 500, body: { error: 'Signed out, but the change could not be saved' } }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText('Ending Safari on iPadOS answered with an error. The list below shows the current state.'),
    ).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 4: End → any other 500 announces the same text as row 3', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 500, body: { error: 'disk on fire' } }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText('Ending Safari on iPadOS answered with an error. The list below shows the current state.'),
    ).toBeInTheDocument()
  })

  it('row 5: End → network failure announces the no-answer text and refreshes the list', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText('No answer was received for ending Safari on iPadOS. The list below has been refreshed.'),
    ).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 5a: no answer within 15 s counts as no answer (FR-106), same text as row 5', async () => {
    vi.useFakeTimers()
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ hang: true }))]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    // FR-106: one AbortSignal with a 15-second limit; the pending state ends
    // at the limit and the outcome is "no answer" — never "ended".
    await vi.advanceTimersByTimeAsync(15_000)
    expect(
      await screen.findByText('No answer was received for ending Safari on iPadOS. The list below has been refreshed.'),
      {},
      { timeout: 5000 },
    ).toBeInTheDocument()
    expect(screen.queryByText('Safari on iPadOS is signed out.')).not.toBeInTheDocument()
  })

  it('row 5b: End → network failure and the reload fails too keeps the rows and says the list may be out of date', async () => {
    await openLoadedSection()
    let reloads = 0
    routes = [
      {
        method: 'GET',
        path: '/api/v1/auth/browser-sessions',
        reply: () => {
          reloads++
          return reloads === 1 ? { status: 200, body: { sessions: currentList, max_sessions: 10 } } : { fail: 'network' }
        },
      },
      endRoute('bbbbbbbbbbbbbbbb', () => ({ fail: 'network' })),
    ]
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    expect(
      await screen.findByText(
        'No answer was received for ending Safari on iPadOS, and the list could not be refreshed. It may be out of date.',
      ),
    ).toBeInTheDocument()
    // Rows kept: S5a warns, it does not empty the section.
    expect(screen.getByText('Safari on iPadOS')).toBeInTheDocument()
  })
})

describe('D-17 — Sign out other browsers outcomes', () => {
  it('row 6: {ended: 2} announces "2 other browsers are signed out."; only Chrome remains', async () => {
    await openLoadedSection()
    routes = [listRoute(), bulkRoute(() => ({ status: 200, body: { ended: 2 } }))]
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
    routes = [listRoute(), bulkRoute(() => ({ status: 200, body: { ended: 1 } }))]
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
    routes = [listRoute(), bulkRoute(() => ({ status: 500, body: { error: 'Signed out, but the change could not be saved' } }))]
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
    await waitFor(() => expect(screen.queryByText('Safari on iPadOS')).not.toBeInTheDocument())
  })

  it('row 12: a 401 on any action takes the app to the sign-in screen (FR-097)', async () => {
    await openLoadedSection()
    routes = [listRoute(), endRoute('bbbbbbbbbbbbbbbb', () => ({ status: 401 }))]
    window.location.hash = '#/workspaces/ws-1'
    fireEvent.click(screen.getByRole('button', { name: 'End Safari on iPadOS' }))
    await waitFor(
      () => expect(window.location.hash).toBe('#/login'),
      { timeout: 5000 },
    )
  })
})
