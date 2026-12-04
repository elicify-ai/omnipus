/**
 * GatewaySection — test-author closures for CHECK round S rows RS-O49 and
 * RS-LOW (O68) (Settings #1519 lane B).
 *
 * RS-O49: the Online/Offline pill must keep POLLING /status — a page nobody
 * touches may not show Online again after the gateway goes down. A fake-timer
 * case advances the poll constant and expects one more read.
 * RS-LOW O68: the disabled "Copy gateway token" button keeps
 * aria-describedby="gateway-token-copy-reason", so a screen-reader user
 * hears WHY the button is disabled (no token stored).
 *
 * Gap closures over release code — a red run against the release is NOT the
 * expected result here; each test is reported with the run it got.
 * Oracle: spec FR-063/pill semantics (the pill reflects a read that can
 * fail) and the O68 fix-list row (the reason is announced). Never the
 * implementation.
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchConfig: vi.fn(),
    updateConfig: vi.fn(),
    fetchGatewayStatus: vi.fn(),
    rotateGatewayToken: vi.fn(),
    fetchGodMode: vi.fn(),
  }
})

vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn(() => ({ addToast: vi.fn() })),
}))

import { fetchConfig, fetchGatewayStatus } from '@/lib/api'
import { GatewaySection } from './GatewaySection'

function makeConfig(token?: string) {
  return {
    gateway: {
      bind_address: '127.0.0.1',
      port: 5000,
      token,
      hot_reload: true,
      log_level: 'info',
      dev_mode_bypass: false,
      preview_enabled: undefined,
    },
    agents: { defaults: { default_agent_id: '' } },
    security: {
      daily_cost_cap: 10,
      exec_timeout_seconds: 0,
      max_background_seconds: 0,
      rate_limits: {
        max_agent_llm_calls_per_hour: null,
        max_agent_tool_calls_per_minute: null,
      },
    },
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(fetchConfig).mockResolvedValue(makeConfig('test-token') as never)
  vi.mocked(fetchGatewayStatus).mockResolvedValue({ status: 'running', uptime_seconds: 120 } as never)
})
afterEach(() => { vi.useRealTimers() })

describe('GatewaySection — round S test-author closures', () => {
  it('RS-O49: the status poll keeps reading /status while the page is open', async () => {
    vi.useFakeTimers()
    render(
      <QueryClientProvider client={makeClient()}>
        <GatewaySection />
      </QueryClientProvider>,
    )
    // The first read happens on mount.
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(fetchGatewayStatus).toHaveBeenCalledTimes(1)

    // One poll interval later, exactly one more read: the pill keeps
    // noticing a gateway that went down after mount.
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000) })
    expect(fetchGatewayStatus).toHaveBeenCalledTimes(2)
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000) })
    expect(fetchGatewayStatus).toHaveBeenCalledTimes(3)
  })

  it('RS-LOW O68: the disabled copy-token button names its reason for screen readers', async () => {
    vi.mocked(fetchConfig).mockResolvedValue(makeConfig('') as never)
    render(
      <QueryClientProvider client={makeClient()}>
        <GatewaySection />
      </QueryClientProvider>,
    )
    const button = await screen.findByRole('button', { name: /copy gateway token/i })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute('aria-describedby', 'gateway-token-copy-reason')
    expect(screen.getByText(/Copy is unavailable: no gateway token is saved\. Rotate creates one\./)).toBeInTheDocument()
  })
})
