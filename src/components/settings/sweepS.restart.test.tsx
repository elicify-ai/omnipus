// S-02 / S-04 / S-13 / S-15 F8. Real Settings shell, restart modal,
// query/outcome logic; only network, viewport and clock edges are controlled.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { aboutG1, appG1, jsonG1, renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { touchContractU2 } from '../../../tests/helpers/settings-u2-css'
import { GatewayRestartModal } from './GatewayRestartModal'

const clients: Array<ReturnType<typeof renderG1>['client']> = []
beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  vi.useRealTimers(); vi.unstubAllGlobals(); vi.restoreAllMocks()
})
function phone(width: number) {
  vi.stubGlobal('innerWidth', width)
  vi.stubGlobal('matchMedia', (media: string) => ({ matches: media === '(pointer: coarse)' && width === 390,
    media, onchange:null, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false }))
}
async function ticks(n: number) {
  for (let i=0; i<n; i++) await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
}

for (const width of [1280, 390]) {
  for (const origin of ['direct', 'proxy'] as const) {
    it(`S-02: completed restart focuses open section H2 for ${origin} at ${width}`, async () => {
      const t = transportG1(); phone(width)
      const base = t.defaults['/config'] as { gateway: Record<string, unknown> }
      const pagePort = Number(window.location.port) || 80
      t.defaults['/config'] = { ...base, gateway:{ ...base.gateway, port:origin === 'direct' ? pagePort : 5000 } }
      const entry = { key:'sandbox.mode', applied_value:'enforce', persisted_value:'off', reason:'restart_required' }
      t.defaults['/config/pending-restart'] = [entry]
      const view = await appG1('/settings?tab=gateway'); clients.push(view.client)
      const opener = await screen.findByRole('button', { name:'Restart now' })
      await userEvent.click(opener)
      const dialog = await screen.findByRole('dialog', { name:'Restart now?' })
      vi.useFakeTimers({ toFake:['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
      vi.setSystemTime(new Date('2026-11-29T12:00:00Z'))
      t.on('POST', '/gateway/restart', () => {
        t.defaults['/config/pending-restart'] = []
        t.defaults['/about'] = { ...aboutG1, uptime_seconds:0 }
        return jsonG1(t.defaults['/gateway/restart'], 202)
      })
      await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name:'Restart now' })) })
      await ticks(6)
      expect(dialog, 'instrument: real fresh-process and cleared-key completion closed the window').not.toBeInTheDocument()
      expect(t.writes('/gateway/restart').map(c => c.method)).toEqual(['POST'])
      expect(screen.getByRole('heading', { name:'Gateway', level:2 }), 'S-02/US-4 AS7: completion focuses H2, never BODY or a removed banner button').toHaveFocus()
    })
  }
}

it('S-13: Open the new address has its own shipped 44x44 phone touch contract', async () => {
  const t = transportG1(); phone(390)
  const pagePort = Number(window.location.port) || 80
  t.defaults['/config/pending-restart'] = [{ key:'gateway.port', applied_value:pagePort, persisted_value:8081, reason:'restart_required' }]
  t.on('GET', '/health', () => { throw new TypeError('old address stopped') })
  const view = renderG1(<GatewayRestartModal open onClose={() => {}} />); clients.push(view.client)
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toEqual(t.defaults['/config/pending-restart']))
  await userEvent.click(screen.getByRole('button', { name:'Restart now' }))
  const link = await screen.findByRole('link', { name:'Open the new address' })
  expect(await touchContractU2(link), 'S-13/FR-070: this recovery control is not exempt as an inline link').toMatchObject({ pass:true })
  expect(t.writes('/gateway/restart')).toHaveLength(1)
})

it('S-04 / S-15 F8: saving back to the running value clears the banner and does not offer Restart now?', async () => {
  const t = transportG1()
  t.defaults['/security/sandbox-config'] = { ...(t.defaults['/security/sandbox-config'] as object), mode:'off', applied_mode:'enforce' }
  t.defaults['/config/pending-restart'] = [{ key:'sandbox.mode', applied_value:'enforce', persisted_value:'off', reason:'restart_required' }]
  t.on('PUT', '/security/sandbox-config', call => {
    expect(call.body).toEqual({ mode:'enforce' })
    t.defaults['/security/sandbox-config'] = { ...(t.defaults['/security/sandbox-config'] as object), mode:'enforce', applied_mode:'enforce' }
    t.defaults['/config/pending-restart'] = []
    return jsonG1(t.defaults['/security/sandbox-config'])
  })
  const view = await appG1('/settings?tab=sandbox'); clients.push(view.client)
  const enforce = await screen.findByRole('radio', { name:'Sandbox mode: Enforce' })
  await userEvent.click(enforce)
  await userEvent.click(screen.getByRole('button', { name:'Save changes' }))
  const prompt = await screen.findByRole('dialog', { name:'Confirm your password' })
  fireEvent.change(within(prompt).getByLabelText('Password'), { target:{ value:'s-round-synthetic-consent' } })
  await userEvent.click(within(prompt).getByRole('button', { name:'Confirm' }))
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toEqual([]))
  // FR-018 keeps the successful Saved at signal for eight seconds; it is
  // the restart banner/offer, not that success signal, which must disappear.
  await waitFor(() => expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/))
  expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
  expect.soft(screen.queryByRole('dialog', { name:'Restart now?' }), 'S-04/F8: sent restart-gated field is not itself proof a restart remains necessary').toBeNull()
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'S-04: cleared pending list leaves no restart banner (separate from modal action)').toBeNull()
  expect.soft(screen.getByTestId('settings-announcer'), 'F8: save-back cannot announce that a restart is needed').not.toHaveTextContent(/Some need a gateway restart/)
  expect(t.writes('/security/sandbox-config').map(c => c.body)).toEqual([{ mode:'enforce' }])
})
