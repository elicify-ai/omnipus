/**
 * GatewayRestartModal — follow-up 14 / T-O02 (Settings #1519 lane B) and FR-063.
 *
 * Reads that failed while the gateway was down (the Gateway section's
 * Online/Offline pill reads /status and /about) must be requested again once
 * the window has PROVED the restart (fresh /about uptime, pending list
 * clear), so the page cannot say Offline beside "The gateway restarted.".
 *
 * The probes are real useQuery subscribers on the same QueryClient; only the
 * HTTP edge is mocked, exactly like GatewayRestartModal.test.tsx. Oracle:
 * FR-063 (completion proved by the page's own reads; the pill must not stay
 * Offline after a finished restart). Never the implementation.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactElement } from 'react'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    gatewayRestart: vi.fn(),
    fetchAboutInfo: vi.fn(),
    fetchPendingRestart: vi.fn(),
    isApiError: actual.isApiError,
  }
})

const mockRefetchPending = vi.fn().mockResolvedValue(undefined)
vi.mock('@/hooks/restart', () => ({
  usePendingRestart: () => ({ entries: [], refetch: mockRefetchPending }),
}))

const addToast = vi.fn()
vi.mock('@/store/ui', () => ({ useUiStore: () => ({ addToast }) }))

import * as api from '@/lib/api'
import { GatewayRestartModal } from './GatewayRestartModal'
import { useQuery } from '@tanstack/react-query'

// A live reader of one query key, the way the Gateway section reads
// /status(['gateway-status']) and /about(['about']): the first read (while
// the gateway is restarting) fails, later reads answer.
function ReadProbe({ queryKey, queryFn, label }: {
  queryKey: string[]
  queryFn: () => Promise<unknown>
  label: string
}): ReactElement {
  const { isSuccess } = useQuery({ queryKey, queryFn, retry: false })
  return <span>{isSuccess ? `${label}: online` : `${label}: down`}</span>
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.gatewayRestart).mockResolvedValue({
    status: 'restarting',
    restart_id: 'ta-t002',
    drain_seconds: 1,
  })
  // /about during completion proving: the first answer is still the old
  // process (never counts, FR-063), then the fresh process answers.
  vi.mocked(api.fetchAboutInfo)
    .mockResolvedValueOnce({ version: '0.1.1', go_version: 'go1.24', os: 'linux', arch: 'amd64', uptime_seconds: 100_000 })
    .mockResolvedValue({ version: '0.1.1', go_version: 'go1.24', os: 'linux', arch: 'amd64', uptime_seconds: 0 })
  vi.mocked(api.fetchPendingRestart).mockResolvedValue([])
})

describe('GatewayRestartModal — a proved restart re-reads the reads that failed (FU-14 T-O02 / FR-063)', () => {
  it('after the success phase, gateway-status and about are requested again', async () => {
    const gatewayStatusRead = vi.fn()
      .mockRejectedValueOnce(new Error('gateway down during restart'))
      .mockResolvedValue({ ok: true })
    const aboutRead = vi.fn()
      .mockRejectedValueOnce(new Error('about down during restart'))
      .mockResolvedValue({ ok: true })

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const invalidateSpy = vi.spyOn(qc, 'invalidateQueries')

    render(
      <QueryClientProvider client={qc}>
        <GatewayRestartModal open onClose={vi.fn()} />
        <ReadProbe queryKey={['gateway-status']} queryFn={gatewayStatusRead} label="status" />
        <ReadProbe queryKey={['about']} queryFn={aboutRead} label="about" />
      </QueryClientProvider>,
    )

    fireEvent.click(screen.getByRole('button', { name: /restart now/i }))

    // The window proved the restart.
    await waitFor(() => {
      expect(screen.getByText('The gateway restarted.')).toBeInTheDocument()
    }, { timeout: 5000 })

    // The reads that failed while the gateway was down are requested again —
    // that is what flips the pill back to Online.
    await waitFor(() => {
      expect(gatewayStatusRead).toHaveBeenCalledTimes(2)
      expect(aboutRead).toHaveBeenCalledTimes(2)
    }, { timeout: 5000 })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['gateway-status'] })
    expect(invalidateSpy).toHaveBeenCalledWith({ queryKey: ['about'] })
    await waitFor(() => {
      expect(screen.getByText('status: online')).toBeInTheDocument()
      expect(screen.getByText('about: online')).toBeInTheDocument()
    }, { timeout: 5000 })
  })
})
