/**
 * ExecProxyStatusCard — follow-up 14 / T-O01 (Settings #1519 lane B).
 *
 * A proxy switched on and saved waits for the gateway restart; it has not
 * failed. While GET /config/pending-restart (read without error) names
 * tools.exec.enable_proxy with reason restart_required, the status row says
 * "Starts after a gateway restart" and the "Gateway restart required" chip
 * shows — spec UI-states table line 492 keeps "Proxy failed to start" for a
 * proxy that should run and does not (enabled, not running, nothing waits).
 * A list that cannot be read keeps the old behaviour (nothing is assumed).
 *
 * Oracle: settings-redesign-spec.md line 492 (warning Callouts: proxy failed
 * to start = a real failure), FR-035/FR-036 (the pending list names the
 * saved keys that wait for a restart). Never the implementation.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, fetchExecProxyStatus: vi.fn(), updateConfig: vi.fn() }
})
vi.mock('@/store/ui', () => ({ useUiStore: vi.fn(() => ({ addToast: vi.fn() })) }))

import { fetchExecProxyStatus } from '@/lib/api'
import type { ExecProxyStatus } from '@/lib/api'
import { ExecProxyStatusCard } from './ExecProxyStatusCard'

const PROXY_WAITING = [{
  key: 'tools.exec.enable_proxy',
  applied_value: false,
  persisted_value: true,
  reason: 'restart_required',
}]

function renderCard() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(<QueryClientProvider client={client}><ExecProxyStatusCard /></QueryClientProvider>)
}

function runningButNotStarted(): ExecProxyStatus {
  // The gateway answer right after the switch was saved: the setting is on,
  // the proxy process has not started because the gateway has not restarted.
  return { enabled: true, running: false }
}

function stubPendingRestart(respond: () => Response | Promise<Response>) {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), window.location.origin).pathname
    if (path !== '/api/v1/config/pending-restart') throw new Error(`Unexpected read: ${path}`)
    return respond()
  }))
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(fetchExecProxyStatus).mockResolvedValue(runningButNotStarted())
})
afterEach(() => { vi.unstubAllGlobals() })

describe('ExecProxyStatusCard — a saved-on proxy waits for the restart (FU-14 T-O01)', () => {
  it('the pending list naming the proxy shows waiting, not the failure callout', async () => {
    stubPendingRestart(() => new Response(JSON.stringify(PROXY_WAITING), { headers: { 'Content-Type': 'application/json' } }))
    renderCard()

    // FR-035/FR-036: the saved switch is waiting for its restart.
    expect(await screen.findByText('Starts after a gateway restart')).toBeInTheDocument()
    expect(screen.getByText('Gateway restart required')).toBeInTheDocument()
    // Line 492: "Proxy failed to start" is for a proxy that should run and
    // does not — not for one that has not been started yet.
    expect(screen.queryByText('Stopped')).not.toBeInTheDocument()
    expect(screen.queryByText(/Proxy failed to start/)).not.toBeInTheDocument()
  })

  it('an unreadable pending list keeps the old behaviour: Stopped plus the failure callout', async () => {
    stubPendingRestart(() => { throw new Error('pending-restart read unavailable') })
    renderCard()

    expect(await screen.findByText('Stopped')).toBeInTheDocument()
    expect(screen.getByText(/Proxy failed to start/)).toBeInTheDocument()
    expect(screen.queryByText('Starts after a gateway restart')).not.toBeInTheDocument()
  })

  it('a pending list that does not name the proxy keeps Stopped plus the failure callout', async () => {
    // The proxy runs and failed for real (nothing else waits): line 492's
    // warning callout is the correct answer and must stay reachable.
    stubPendingRestart(() => new Response('[]', { headers: { 'Content-Type': 'application/json' } }))
    renderCard()

    expect(await screen.findByText('Stopped')).toBeInTheDocument()
    expect(screen.getByText(/Proxy failed to start/)).toBeInTheDocument()
    expect(screen.queryByText('Starts after a gateway restart')).not.toBeInTheDocument()
  })
})
