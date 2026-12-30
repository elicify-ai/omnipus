// Round T T-02 / V-1 / S-F04, FR-033/035/038. Full Save → Later → Save-back.
// Real Settings screen/section/query/Save/password/modal. HTTP edge only.
import { expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import { jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const PENDING = '/config/pending-restart'

async function exerciseSaveBack(applied: false | null) {
  const t = transportG1()
  const key = 'sandbox.workspace_path_guard'
  const label = 'Shell workspace limit'
  const path = '/security/sandbox-config'
  const initial: SandboxConfigResponse = {
    mode: 'enforce', applied_mode: 'enforce', workspace_path_guard: false,
    allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: false,
  }
  t.defaults['/security/sandbox-config'] = initial
  let stored = false
  const entries = (): PendingRestartEntry[] => stored
    ? [{ key, applied_value: applied, persisted_value: true, reason: 'restart_required' }]
    : []
  const body = (value: boolean) => ({ workspace_path_guard: value })
  const pendingAnswers: PendingRestartEntry[][] = []
  t.on('GET', PENDING, () => {
    const reply = entries()
    pendingAnswers.push(reply)
    return jsonG1(reply)
  })
  t.on('PUT', path, call => {
    const next = t.writes(path).length === 1
    expect(call.body, 'T-02: serialize only the toggled field, in true/false order').toEqual(body(next))
    stored = next
    t.defaults[PENDING] = entries()
    const reply: SandboxConfigResponse = { ...initial, workspace_path_guard: next, saved: true, requires_restart: next }
    t.defaults[path] = reply
    return jsonG1(reply)
  })
  const view = open('sandbox')
  const chosen = await screen.findByRole('radio', { name: 'Shell workspace limit: Confined to the working folder' })
  // Keep the real node for final state checks even if a faulty offer makes
  // its background inert; role/name queries there would hide the actual bug.
  const value = () => chosen
  await waitFor(() => {
    expect(value()).not.toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  expect(screen.queryByTestId('settings-restart-banner')).toBeNull()
  await userEvent.click(value())
  expect(value()).toBeChecked()
  expect(t.writes(path), 'T-02: first change is a draft, not autosave').toEqual([])
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  const firstOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(firstOffer).getAllByRole('listitem').map(item => item.textContent),
    'the first restart offer lists only the changed workspace limit').toEqual([label])
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toEqual(entries()))
  expect(entries(), 'instrument: the first successful Save really created the pending key').toEqual([
    { key, applied_value: applied, persisted_value: true, reason: 'restart_required' },
  ])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  await userEvent.click(within(firstOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  await userEvent.click(screen.getByRole('radio', { name: 'Shell workspace limit: Any path on this machine' }))
  expect(value()).not.toBeChecked()
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  const readsBeforeBack = pendingAnswers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await waitFor(() => {
    expect(t.writes(path).map(call => call.body)).toEqual([body(true), body(false)])
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/)
    expect(view.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
    expect(pendingAnswers.length).toBeGreaterThan(readsBeforeBack)
  })
  expect(pendingAnswers.at(-1)).toEqual([])
  expect(value()).not.toBeChecked()
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'T-02: save-back clears the actual banner').toBeNull()
  expect.soft(screen.queryByRole('dialog', { name: 'Restart now?' }), 'T-02: save-back to running false must not offer a useless restart').toBeNull()
  expect(t.writes('/gateway/restart'), 'T-02: neither Save nor Later restarts the gateway').toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(2)
}

it('U-01: an unknown running value does not offer a restart after Shell workspace limit save-back clears pending',
  () => exerciseSaveBack(null))
it('T-02 Shell workspace twin: Save confined, Later, Save back any path clears pending and banner without an offer',
  () => exerciseSaveBack(false))
