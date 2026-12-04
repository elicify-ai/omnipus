/**
 * RS-S13-LINK — the "Open the new address" link carries a non-inline display
 * class (Settings #1519 lane B test author; closes CHECK round S row
 * RS-S13-LINK; S-13 / FR-070: at 390 px every control measures at least
 * 44 × 44 px). The existing touch contract reads the class list only, so an
 * <a> that LOST its display class still passes: CSS min-height and min-width
 * do not apply to a non-replaced INLINE element, and a bare <a> is inline —
 * the link would stay about 15 px tall with both size classes present. The
 * class list must therefore also name a non-inline display utility.
 *
 * Real modal over the G1 transport in the moved-address state (old address
 * stopped answering); gap closure over release code — a red run against the
 * release is NOT the expected result here.
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor } from '@testing-library/react'
import { aboutG1, jsonG1, renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { useUiStore } from '@/store/ui'
import { GatewayRestartModal } from './GatewayRestartModal'

const originalLocation = window.location.href
afterEach(() => {
  cleanup()
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  vi.unstubAllGlobals(); vi.restoreAllMocks()
  window.history.replaceState({}, '', originalLocation)
})

describe('RS-S13-LINK — the moved-address link is not inline', () => {
  it('the Open the new address link names a non-inline display class beside its size classes', async () => {
    const t = transportG1()
    const runningPort = Number(window.location.port) || (window.location.protocol === 'https:' ? 443 : 80)
    const entry = { key: 'gateway.port', applied_value: runningPort, persisted_value: 8081, reason: 'restart_required' }
    t.on('GET', '/config/pending-restart', () => jsonG1([entry]))
    t.on('GET', '/about', () => jsonG1(aboutG1))
    t.on('GET', '/health', () => { throw new TypeError('G1 old address stopped') })
    const view = renderG1(<GatewayRestartModal open onClose={() => {}} />)
    await waitFor(() => expect(view.client.getQueryData(['pending-restart']),
      'instrument: the pending list the restart decision reads is loaded').toEqual([entry]))
    fireEvent.click(screen.getByRole('button', { name: 'Restart now' }))
    const link = await screen.findByRole('link', { name: 'Open the new address' })
    // A non-replaced inline element ignores min-height/min-width; the link
    // needs an explicit non-inline display utility for FR-070's 44 px target.
    expect(link.className, 'S-13: the moved-address link must carry a non-inline display class, or its 44 px size classes do not apply')
      .toMatch(/(?:^|\s)(?:inline-flex|inline-block|flex|grid|block|table)(?:\s|$)/)
    expect(link.getAttribute('href'), 'instrument: the link still targets the new address').toContain('8081')
  })
})
