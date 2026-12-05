import { afterEach, expect, it, vi } from 'vitest'
import { act, cleanup, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import { getPackageExportPlan } from '@/lib/api/packages'
import { queryClient } from '@/lib/queryClient'
import { ExportDownloadStep } from './ExportDownloadStep'

// #1094 restoration (d), 90774478d: LJ-25/LJ-38 and B7U-09 forbid an
// automatic resend. The lead confirmed this bounded test of the CURRENT
// Download step's arrival GET. It does NOT verify LJ-25's missing fresh-plan
// recalculation, nor prescribe generic-500 Retry/message behaviour.
// Real component, query defaults and HTTP transport; only fetch is replaced.
const PLAN_ID = '0b5f7a3e-2c1d-4e8f-9a6b-7c5d4e3f2a1b'
const CONTROL_ID = 'c0d7e018-1a2b-4c3d-8e9f-102030405060'
const READ_PATH = `/api/v1/packages/export/plan/${PLAN_ID}`
const CONTROL_PATH = `/api/v1/packages/export/plan/${CONTROL_ID}`

// not-wire-format: HTTP-edge observations, not an application request carrier.
type Dispatch = { method: string; path: string; body: BodyInit | null }

const clients: QueryClient[] = []
afterEach(() => {
  // Unmount while the controlled clock is still installed, then release the
  // query caches/timers before Vitest restores the real environment.
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function productionClient() {
  // No test-side retry:false: the component must supply its own no-resend
  // configuration. The control below proves these inherited defaults retry.
  const client = new QueryClient({ defaultOptions: queryClient.getDefaultOptions() })
  clients.push(client)
  return client
}

it('a 503 while checking the download is never automatically resent and sends no export request [LJ-25]', async () => {
  vi.useFakeTimers()
  const dispatches: Dispatch[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const request = input instanceof Request ? input : undefined
    const url = new URL(request?.url ?? String(input), 'http://localhost')
    const method = (init?.method ?? request?.method ?? 'GET').toUpperCase()
    dispatches.push({ method, path: url.pathname, body: init?.body ?? null })
    if (method !== 'GET' || ![READ_PATH, CONTROL_PATH].includes(url.pathname)) {
      throw new Error(`Unexpected HTTP dispatch: ${method} ${url.pathname}`)
    }
    // Deliberately uncoded 503: it is retryable under production defaults,
    // not a special non-retryable package or schema refusal.
    return new Response(JSON.stringify({ error: 'service unavailable' }), {
      status: 503,
      headers: { 'Content-Type': 'application/json' },
    })
  }))

  // Test the instrument without changing the unit under test: a separate
  // real read using production defaults must resend the SAME HTTP 503.
  // B1's replay discussion records three retries; 1s + 2s + 4s is the
  // current production backoff. Advancing 60s also includes its 30s cap.
  const control = productionClient()
  const settled = control.fetchQuery({
    queryKey: ['restore-503-instrument-control', CONTROL_ID],
    queryFn: () => getPackageExportPlan(CONTROL_ID),
  }).then(
    () => { throw new Error('The retry-positive control unexpectedly succeeded on HTTP 503') },
    (error: unknown) => error,
  )
  await vi.advanceTimersByTimeAsync(60_000)
  const error = await settled
  expect(error, 'the control must reach the real HTTP error decoder').toBeInstanceOf(ApiError)
  expect(error, 'the control must remain an uncoded 503, not a harness/import failure').toMatchObject({ status: 503 })
  expect(
    dispatches.filter((request) => request.path === CONTROL_PATH),
    'positive control: initial dispatch plus all three retries proves the fake clock and counter can see resends',
  ).toEqual(Array.from({ length: 4 }, () => ({ method: 'GET', path: CONTROL_PATH, body: null })))

  const client = productionClient()
  // render's own act commits the mount before the retry-observation clock
  // advances; enclosing both in one async act can defer the mount until after it.
  render(
    <QueryClientProvider client={client}>
      <ExportDownloadStep
        planId={PLAN_ID}
        onStale={vi.fn()}
        onExportAnother={vi.fn()}
        onDone={vi.fn()}
      />
    </QueryClientProvider>,
  )
  await act(async () => {
    await vi.advanceTimersByTimeAsync(60_000)
  })

  // No Retry/Check-again click, focus event or remount has occurred: one
  // arrival is the only deliberate action. Do not copy unspecified copy.
  expect(screen.getByRole('alert'), 'the real step must consume the refused arrival read').toBeVisible()
  expect(
    dispatches.filter((request) => request.path !== CONTROL_PATH),
    'one arrival read only: an automatic second read, POST or unexpected endpoint fails the complete dispatch list',
  ).toEqual([{ method: 'GET', path: READ_PATH, body: null }])
  expect(
    dispatches.filter((request) => request.method === 'POST' && request.path === '/api/v1/packages/export'),
    'B7U-09: the page never posts an export, even after a retryable 503',
  ).toEqual([])
  expect(
    dispatches.filter((request) => /^\/api\/v1\/packages\/export\/plan\/[^/]+\/file$/.test(request.path)),
    'LJ-25: no scripted file fetch from the page',
  ).toEqual([])
})
