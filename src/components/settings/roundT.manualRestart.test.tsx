// T-03 / S-F03: Accessibility and Keyboard + S-02 completion-heading oracle.
// Real manual Gateway opener and modal (NOT the shell banner opener).
import { expect, it, vi } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { aboutG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, ticksR52, viewportR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()

async function exerciseManualRestart(width: 1280 | 390) {
  const t = transportG1()
  viewportR52(width)
  const config = t.defaults['/config'] as { gateway: Record<string, unknown> }
  const pagePort = Number(window.location.port) || (window.location.protocol === 'https:' ? 443 : 80)
  t.defaults['/config'] = { ...config, gateway: { ...config.gateway, port: pagePort } }
  const view = open('gateway')
  const opener = await screen.findByRole('button', { name: 'Restart gateway…' })
  await waitFor(() => {
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  // A manual same-port restart must be reachable without a pending banner.
  expect(screen.queryByTestId('settings-restart-banner')).toBeNull()
  await userEvent.click(opener)
  const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(screen.queryByRole('link', { name: 'Open the new address' })).toBeNull()
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  vi.setSystemTime(new Date('2026-11-30T12:00:00Z'))
  let restarted = false
  let freshReads = 0
  let completionReads = 0
  t.on('POST', '/gateway/restart', call => {
    expect(call.body, 'T-03: use the real restart API, not a simulated completion callback').toBeUndefined()
    restarted = true
    return jsonG1(t.defaults['/gateway/restart'], 202)
  })
  t.on('GET', '/about', () => {
    if (restarted) freshReads += 1
    return jsonG1({ ...aboutG1, uptime_seconds: restarted ? 0 : aboutG1.uptime_seconds })
  })
  t.on('GET', '/config/pending-restart', () => {
    if (restarted) completionReads += 1
    return jsonG1([])
  })
  await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Restart now' })) })
  await ticksR52(6)
  expect(freshReads, 'instrument: completion used a post-request fresh-process read').toBeGreaterThan(0)
  expect(completionReads, 'instrument: completion also read the pending keys').toBeGreaterThan(0)
  expect(dialog, 'instrument: actual successful restart closed the real dialog').not.toBeInTheDocument()
  expect(t.writes('/gateway/restart').map(call => call.method)).toEqual(['POST'])
  const heading = screen.getByRole('heading', { name: 'Gateway', level: 2 })
  // Retain multiple settled samples: a transient heading stop followed by
  // Radix's opener restoration is not the completed-restart focus contract.
  expect.soft(heading, 'T-03: completed manual restart focuses section heading, not Restart gateway…').toHaveFocus()
  await ticksR52(1)
  expect.soft(heading, 'T-03: heading remains focused after dialog close timers settle').toHaveFocus()
  expect.soft(opener, 'T-03: ordinary dismissal-to-opener does not apply after completion').not.toHaveFocus()
}

it('T-03 desktop 1280: completed manual same-port restart settles focus on Gateway heading',
  () => exerciseManualRestart(1280))
it('T-03 phone 390: completed manual same-port restart settles focus on Gateway heading',
  () => exerciseManualRestart(390))
