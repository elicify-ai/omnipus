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

async function exerciseSaveBack(which: 'proxy' | 'workspace') {
  const t = transportG1()
  const proxy = which === 'proxy'
  const key = proxy ? 'tools.exec.enable_proxy' : 'sandbox.workspace_path_guard'
  const label = proxy ? 'Network proxy for shell commands' : 'Shell workspace limit'
  const path = proxy ? '/config' : '/security/sandbox-config'
  const initial: SandboxConfigResponse = {
    mode: 'enforce', applied_mode: 'enforce', workspace_path_guard: false,
    allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: false,
  }
  t.defaults['/security/sandbox-config'] = initial
  let stored = false
  const entries = (): PendingRestartEntry[] => stored
    ? [{ key, applied_value: false, persisted_value: true, reason: 'restart_required' }]
    : []
  const body = (value: boolean) => proxy
    ? { tools: { exec: { enable_proxy: value } } }
    : { workspace_path_guard: value }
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
    if (proxy) {
      // The running status stays false until a restart. Saved /config changes.
      t.defaults['/config'] = { ...(t.defaults['/config'] as object), tools: { exec: { enable_proxy: next } } }
      return jsonG1({ status: 'ok' })
    }
    const reply: SandboxConfigResponse = { ...initial, workspace_path_guard: next, saved: true, requires_restart: next }
    t.defaults[path] = reply
    return jsonG1(reply)
  })
  const view = open('sandbox')
  const chosen = proxy
    ? await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
    : await screen.findByRole('radio', { name: 'Shell workspace limit: Confined to the working folder' })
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
  if (!proxy) await passwordR52()
  const firstOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(firstOffer).getByTestId('restart-labels')).toHaveTextContent(label)
  await waitFor(() => expect(view.client.getQueryData(['pending-restart'])).toEqual(entries()))
  expect(entries(), 'instrument: the first successful Save really created the pending key').toEqual([
    { key, applied_value: false, persisted_value: true, reason: 'restart_required' },
  ])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  await userEvent.click(within(firstOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  if (proxy) await userEvent.click(screen.getByRole('switch', { name: 'Enable SSRF Proxy' }))
  else await userEvent.click(screen.getByRole('radio', { name: 'Shell workspace limit: Any path on this machine' }))
  expect(value()).not.toBeChecked()
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  const readsBeforeBack = pendingAnswers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  if (!proxy) await passwordR52()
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
  expect(t.writes('/auth/reauth')).toHaveLength(proxy ? 0 : 2)
}

it('T-02 proxy: Save on, Later, Save back off clears pending and banner without a restart offer',
  () => exerciseSaveBack('proxy'))
it('T-02 Shell workspace twin: Save confined, Later, Save back any path clears pending and banner without an offer',
  () => exerciseSaveBack('workspace'))
