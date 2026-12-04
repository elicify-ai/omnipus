/**
 * RS-F8-GATE — the F8 save-back decision, second layer and safety clauses
 * (Settings #1519, CHECK round S; lane B test author).
 *
 * The existing F8 case replies with requires_restart: false (the G1 helper
 * default), so the reply layer decides alone and the shell's pending-list
 * decision is never exercised. These cases close that gap:
 *
 *   1. a save-back whose PUT reply carries NO requires_restart flag — the
 *      shell's refreshed pending list alone must suppress the offer:
 *      no "Restart now?" window, no banner, and the announcement must not
 *      say a restart is needed (FR-038, FR-018);
 *   2. a refreshed list that cannot be read must KEEP the offer — a needed
 *      restart is never hidden (restartOfferLabels contract);
 *   3. a mixed save (one value back, one changed) must open the window and
 *      announce "Some need a gateway restart." (FR-018 MUST, spec l.1934);
 *   4. a saved-but-not-applied reply keeps the offer even when the list is
 *      empty (spec l.580: the write's own answer offers at once).
 *
 * Real Settings shell and sections; only the network edge is controlled
 * (settings-gate-g1 transport). Gap closures over release code — a red run
 * against the release is NOT the expected result here.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

async function ticks(n: number) {
  for (let i = 0; i < n; i++) await act(async () => { await new Promise(r => setTimeout(r, 0)) })
}

/** Drives one sandbox Save (the only change staged) through the password prompt. */
async function saveSandbox() {
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  const prompt = await screen.findByRole('dialog', { name: 'Confirm your password' })
  fireEvent.change(within(prompt).getByLabelText('Password'), { target: { value: 'f8-gate-consent' } })
  await userEvent.click(within(prompt).getByRole('button', { name: 'Confirm' }))
}

/** Sandboxes the section with saved mode off under a running enforce. */
async function mountSandboxSavedOff() {
  const t = transportG1()
  t.defaults['/security/sandbox-config'] = { mode: 'off', applied_mode: 'enforce', auto_approve: false, allowed_paths: [], ssrf: { allow_internal: [] } }
  t.defaults['/config/pending-restart'] = [{ key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'off', reason: 'restart_required' }]
  const view = await appG1('/settings?tab=sandbox'); clients.push(view.client)
  const enforce = await screen.findByRole('radio', { name: 'Sandbox mode: Enforce' })
  await userEvent.click(enforce)
  return t
}

describe('RS-F8-GATE — the save-back decision without a deciding reply flag', () => {
  it('1. a reply without requires_restart: the refreshed empty pending list alone suppresses the offer', async () => {
    const t = await mountSandboxSavedOff()
    t.on('PUT', '/security/sandbox-config', call => {
      expect(call.body).toEqual({ mode: 'enforce' })
      // The reply decides NOTHING: no requires_restart key at all.
      t.defaults['/security/sandbox-config'] = { mode: 'enforce', applied_mode: 'enforce', auto_approve: false, allowed_paths: [], ssrf: { allow_internal: [] } }
      t.defaults['/config/pending-restart'] = []
      return jsonG1(t.defaults['/security/sandbox-config'])
    })

    await saveSandbox()
    await waitFor(() => expect(viewPending(t)).toEqual([]))
    await ticks(3)
    expect(screen.queryByRole('dialog', { name: 'Restart now?' }),
      'FR-038: a save-back with a cleared pending list opens no restart window, whatever the reply says').toBeNull()
    expect(screen.queryByTestId('settings-restart-banner'), 'FR-035: an empty list leaves no banner').toBeNull()
    expect(screen.getByTestId('settings-announcer'), 'FR-018: the save-back must not announce a needed restart')
      .not.toHaveTextContent('Some need a gateway restart')
  })

  it('2. a refreshed list that cannot be read keeps the offer (a needed restart is never hidden)', async () => {
    const t = await mountSandboxSavedOff()
    t.on('PUT', '/security/sandbox-config', call => {
      expect(call.body).toEqual({ mode: 'enforce' })
      t.defaults['/security/sandbox-config'] = { mode: 'enforce', applied_mode: 'enforce', auto_approve: false, allowed_paths: [], ssrf: { allow_internal: [] } }
      return jsonG1(t.defaults['/security/sandbox-config'])
    })
    t.on('GET', '/config/pending-restart', () => jsonG1({ error: 'pending-restart read unavailable' }, 500))

    await saveSandbox()
    expect(await screen.findByRole('dialog', { name: 'Restart now?' }),
      'an unreadable pending list keeps the restart offer').toBeVisible()
  })

  it('3. a mixed save (one value back, one changed) opens the window and announces the restart sentence', async () => {
    const t = transportG1()
    t.defaults['/security/sandbox-config'] = { mode: 'off', applied_mode: 'enforce', auto_approve: false, allowed_paths: ['/srv/f8-saved'], ssrf: { allow_internal: [] } }
    t.defaults['/config/pending-restart'] = [{ key: 'sandbox.allowed_paths', applied_value: ['/srv/f8-saved'], persisted_value: ['/srv/f8-saved'], reason: 'restart_required' }]
    const view = await appG1('/settings?tab=sandbox'); clients.push(view.client)
    const enforce = await screen.findByRole('radio', { name: 'Sandbox mode: Enforce' })
    await userEvent.click(enforce)
    const input = await screen.findByRole('textbox', { name: 'New allowed path' })
    await userEvent.type(input, '/srv/f8-mixed')
    await userEvent.click(screen.getByRole('button', { name: 'Add path' }))
    expect(screen.getByRole('button', { name: 'Delete path /srv/f8-mixed' })).toBeVisible()

    t.on('PUT', '/security/sandbox-config', call => {
      expect(call.body).toEqual({ mode: 'enforce', allowed_paths: ['/srv/f8-saved', '/srv/f8-mixed'] })
      t.defaults['/security/sandbox-config'] = { mode: 'enforce', applied_mode: 'enforce', auto_approve: false, allowed_paths: ['/srv/f8-saved', '/srv/f8-mixed'], ssrf: { allow_internal: [] } }
      // The path still differs from what runs; the mode went back. One key
      // remains, so one label must remain — and the sentence is announced.
      t.defaults['/config/pending-restart'] = [{ key: 'sandbox.allowed_paths', applied_value: ['/srv/f8-saved'], persisted_value: ['/srv/f8-saved', '/srv/f8-mixed'], reason: 'restart_required' }]
      return jsonG1(t.defaults['/security/sandbox-config'])
    })

    await saveSandbox()
    expect(await screen.findByRole('dialog', { name: 'Restart now?' }),
      'the changed path still needs a restart: the window opens').toBeVisible()
    expect(screen.getByTestId('settings-announcer'), 'FR-018 MUST: the restart sentence is announced')
      .toHaveTextContent('Some need a gateway restart')
  })

  it('4. a saved-but-not-applied reply keeps the offer even when the list is empty', async () => {
    const t = await mountSandboxSavedOff()
    t.on('PUT', '/security/sandbox-config', call => {
      expect(call.body).toEqual({ mode: 'enforce' })
      t.defaults['/security/sandbox-config'] = { mode: 'enforce', applied_mode: 'enforce', auto_approve: false, allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: true }
      t.defaults['/config/pending-restart'] = []
      return jsonG1(t.defaults['/security/sandbox-config'])
    })

    await saveSandbox()
    expect(await screen.findByRole('dialog', { name: 'Restart now?' }),
      'spec l.580: the write\'s own saved-not-in-use answer offers the restart at once').toBeVisible()
  })
})

function viewPending(t: ReturnType<typeof transportG1>): unknown {
  return clients[0]?.getQueryData(['pending-restart']) ?? t.defaults['/config/pending-restart']
}
