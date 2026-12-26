// Settings #1519 round U: U-01/02/03/05/06; fix-round-u.md, T-02,
// Settings spec US-4/C-6, and the CA 2026-11-30 per-key mode-override addendum.
// Real screen/sections/Save hooks/password/modal/banner. HTTP edges only.
import { expect, it } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import { jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const PENDING = '/config/pending-restart'
const SANDBOX = '/security/sandbox-config'
const PROXY_LABEL = 'Network proxy for shell commands'
// Validator round T V-1's actual response. Null is intentional, not false.
const PROXY_PENDING: PendingRestartEntry = {
  key: 'tools.exec.enable_proxy', applied_value: null,
  persisted_value: true, reason: 'restart_required',
}
const OVERRIDE_TEXT = 'The gateway was started with a mode that outranks the saved one (the --sandbox start option or the OMNIPUS_SANDBOX_MODE variable). The saved mode applies at the next start without them.'

function overrideFixture(mode: 'enforce' | 'permissive' = 'enforce', proxyOn = false) {
  const t = transportG1()
  let savedMode = mode
  let savedProxy = proxyOn
  const pending = (): PendingRestartEntry[] => savedProxy ? [PROXY_PENDING] : []
  const sandbox = (): SandboxConfigResponse => ({
    mode: savedMode, applied_mode: 'enforce', allowed_paths: [],
    ssrf: { allow_internal: [] }, requires_restart: false,
  })
  const rawConfig = t.defaults['/config'] as object
  t.defaults['/config'] = { ...rawConfig, tools: { exec: { enable_proxy: savedProxy } } }
  t.defaults[SANDBOX] = sandbox()
  const answers: PendingRestartEntry[][] = []
  t.on('GET', PENDING, () => {
    const reply = pending()
    answers.push(reply)
    return jsonG1(reply)
  })
  t.on('PUT', '/config', call => {
    // The two saves explicitly go On then Off, as in tester/validator T.
    const next = t.writes('/config').length === 1
    expect(call.body, 'fixture: proxy writes contain only the changed proxy value')
      .toEqual({ tools: { exec: { enable_proxy: next } } })
    savedProxy = next
    t.defaults['/config'] = { ...rawConfig, tools: { exec: { enable_proxy: next } } }
    return jsonG1({ status: 'ok' })
  })
  t.on('PUT', SANDBOX, call => {
    const next = t.writes(SANDBOX).length === 1 ? 'permissive' : 'enforce'
    expect(call.body, 'fixture: mode writes contain only the explicitly chosen mode').toEqual({ mode: next })
    savedMode = next
    // Round T: a startup --sandbox override never makes mode restart-pending.
    const reply: SandboxConfigResponse = { ...sandbox(), saved: true }
    t.defaults[SANDBOX] = reply
    return jsonG1(reply)
  })
  return { t, answers }
}

async function settledSave(
  view: ReturnType<typeof open>,
  answers: PendingRestartEntry[][],
  expected: PendingRestartEntry[],
  readsBeforeSave: number,
) {
  await waitFor(() => {
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/)
    expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
    expect(answers.length, 'instrument: wait for a fresh post-save server pending response').toBeGreaterThan(readsBeforeSave)
    expect(view.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle')
    expect(view.client.getQueryData(['pending-restart'])).toEqual(expected)
    expect(answers.at(-1)).toEqual(expected)
  })
}

function expectOverrideNote() {
  const row = document.querySelector<HTMLElement>('[data-settings-row="sandbox-mode"]')
  expect(row, 'instrument: the real Sandbox mode row is mounted').toBeInTheDocument()
  // A restart dialog makes its background inert, not absent. Inspect the
  // real row there rather than dismissing the dialog or hiding the note.
  const note = within(row!).getByRole('status', { hidden: true })
  expect.soft(note.textContent?.replace(/\s+/g, ' ').trim(), 'U-05 / CA addendum: another pending key must not change the override explanation')
    .toBe(`Saved mode is permissive but the gateway is currently running with enforce. ${OVERRIDE_TEXT}`)
  expect.soft(note).not.toHaveTextContent('Restart required')
  expect.soft(note).not.toHaveTextContent('Restart the gateway for the change to take effect')
}

async function saveMixed() {
  const fixture = overrideFixture()
  const view = open('sandbox')
  const enforce = await screen.findByRole('radio', { name: 'Sandbox mode: Enforce' })
  const proxy = await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
  await waitFor(() => {
    expect(enforce).toBeChecked()
    expect(proxy).not.toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  await userEvent.click(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' }))
  await userEvent.click(proxy)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('2 unsaved changes')
  expect(fixture.t.writes('/config')).toEqual([])
  expect(fixture.t.writes(SANDBOX)).toEqual([])
  const readsBeforeSave = fixture.answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(view, fixture.answers, [PROXY_PENDING], readsBeforeSave)
  expect(fixture.t.writes(SANDBOX).map(call => call.body)).toEqual([{ mode: 'permissive' }])
  expect(fixture.t.writes('/config').map(call => call.body)).toEqual([{ tools: { exec: { enable_proxy: true } } }])
  const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  expect(fixture.t.writes('/gateway/restart')).toEqual([])
  return { ...fixture, view, dialog, proxy, enforce }
}

it('U-01: null-running proxy Save on, Later, Save back off clears pending and banner without another restart offer', async () => {
  const { t, answers } = overrideFixture()
  const view = open('sandbox')
  const proxy = await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
  await waitFor(() => {
    expect(proxy).not.toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  await userEvent.click(proxy)
  expect(t.writes('/config'), 'U-01: toggling is a draft, not autosave').toEqual([])
  const firstReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(view, answers, [PROXY_PENDING], firstReads)
  const firstOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(firstOffer).getAllByRole('listitem').map(item => item.textContent)).toEqual([PROXY_LABEL])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  await userEvent.click(within(firstOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  await userEvent.click(proxy)
  expect(proxy).not.toBeChecked()
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  const backReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(view, answers, [], backReads)
  expect(t.writes('/config').map(call => call.body)).toEqual([
    { tools: { exec: { enable_proxy: true } } },
    { tools: { exec: { enable_proxy: false } } },
  ])
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'U-01: empty server pending clears the banner').toBeNull()
  expect.soft(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-01: post-save pending is empty; null running value must not create a useless restart offer').toBeNull()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes(SANDBOX)).toEqual([])
  expect(t.writes('/auth/reauth')).toEqual([])
})

it('U-02: mixed Enforce plus proxy Off save-back opens no restart offer when the server pending list is empty', async () => {
  const { t, answers, view, dialog, proxy, enforce } = await saveMixed()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  await userEvent.click(enforce)
  await userEvent.click(proxy)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('2 unsaved changes')
  const readsBeforeSave = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(view, answers, [], readsBeforeSave)
  expect(t.writes(SANDBOX).map(call => call.body)).toEqual([{ mode: 'permissive' }, { mode: 'enforce' }])
  expect(t.writes('/config').map(call => call.body)).toEqual([
    { tools: { exec: { enable_proxy: true } } },
    { tools: { exec: { enable_proxy: false } } },
  ])
  expect(enforce).toBeChecked()
  expect(proxy).not.toBeChecked()
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'U-02: both save-back writes cleared the actual pending banner').toBeNull()
  expect.soft(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-02: no changed key remains pending, so the mixed Save must not offer a restart').toBeNull()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(2)
})

it('U-03: a mixed Save under the startup mode override lists only the genuinely pending proxy in the restart window', async () => {
  const { t, dialog } = await saveMixed()
  expect.soft(within(dialog).getAllByRole('listitem').map(item => item.textContent), 'U-03: restarting cannot apply the overridden mode; offer only the server-listed proxy')
    .toEqual([PROXY_LABEL])
  expectOverrideNote()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(1)
})

it('U-05: another key pending plus an overridden mode keeps the exact CA override note and editable saved-mode control', async () => {
  const { t, answers } = overrideFixture('permissive', true)
  const view = open('sandbox')
  const permissive = await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' })
  await waitFor(() => {
    expect(permissive).toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([PROXY_PENDING])
    expect(answers.at(-1)).toEqual([PROXY_PENDING])
  })
  expect(screen.getByTestId('settings-restart-banner'), 'instrument: an unrelated key really is pending').toHaveTextContent('1 saved change waits for a gateway restart')
  expectOverrideNote()
  for (const mode of ['Enforce', 'Permissive', 'Off']) {
    expect(screen.getByRole('radio', { name: `Sandbox mode: ${mode}` }), 'CA: the saved mode remains editable').toBeEnabled()
  }
  expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull()
  expect(t.writes(), 'U-05: merely reading the page neither saves nor restarts').toEqual([])
})

it('U-06: Port save-back leaves no automatic offer with empty pending or only the separately saved proxy pending', async () => {
  const t = transportG1()
  const rawConfig = t.defaults['/config'] as { gateway: Record<string, unknown> }
  // US-4's independent Port example: running 8080, saved 8081, then back.
  t.defaults['/config'] = { ...rawConfig, gateway: { ...rawConfig.gateway, port: 8080 } }
  let savedPort = 8080
  let savedProxy = false
  const portPending: PendingRestartEntry = {
    key: 'gateway.port', applied_value: 8080, persisted_value: 8081, reason: 'restart_required',
  }
  // Preserve the empty-pending journey, then use two real section Saves
  // for Q1 A's partial save-back. FR-015: never combine their writers.
  const expectedWrites = [
    { gateway: { port: 8081 } },
    { gateway: { port: 8080 } },
    { gateway: { port: 8081 } },
    { tools: { exec: { enable_proxy: true } } },
    { gateway: { port: 8080 } },
  ]
  const pending = (): PendingRestartEntry[] => [
    ...(savedPort === 8080 ? [] : [portPending]),
    ...(savedProxy ? [PROXY_PENDING] : []),
  ]
  const answers: PendingRestartEntry[][] = []
  t.on('GET', PENDING, () => {
    const reply = pending()
    answers.push(reply)
    return jsonG1(reply)
  })
  t.on('PUT', '/config', call => {
    const expected = expectedWrites[t.writes('/config').length - 1]
    expect(call.body, 'U-06: only the real section writer sends its explicitly changed field').toEqual(expected)
    if (expected.gateway) savedPort = expected.gateway.port
    if (expected.tools) savedProxy = expected.tools.exec.enable_proxy
    t.defaults['/config'] = {
      ...rawConfig, gateway: { ...rawConfig.gateway, port: savedPort },
      tools: { exec: { enable_proxy: savedProxy } },
    }
    return jsonG1({ status: 'ok' })
  })
  const view = open('gateway')
  const port = await screen.findByRole('spinbutton', { name: 'Port' })
  await waitFor(() => {
    expect(port).toHaveValue(8080)
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  fireEvent.change(port, { target: { value: '8081' } })
  expect(t.writes('/config'), 'U-06: the real flat-field path does not autosave').toEqual([])
  const firstReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(view, answers, [portPending], firstReads)
  const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(dialog).getAllByRole('listitem').map(item => item.textContent), 'instrument: the field path can offer a genuinely needed restart').toEqual(['Port'])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  await userEvent.click(within(dialog).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  fireEvent.change(port, { target: { value: '8080' } })
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  const backReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(view, answers, [], backReads)
  expect(port).toHaveValue(8080)
  expect(t.writes('/config').map(call => call.body)).toEqual([{ gateway: { port: 8081 } }, { gateway: { port: 8080 } }])
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'U-06: fallback-key save-back clears pending and the banner').toBeNull()
  expect.soft(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-06: a field without configKey still identifies its save-back by field.key').toBeNull()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toEqual([])

  // Q1 A / U-01..U-02: the same field-key rule must hold when another
  // saved key remains pending, not just when the server list becomes empty.
  fireEvent.change(port, { target: { value: '8081' } })
  expect(t.writes('/config')).toHaveLength(2)
  const portReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(view, answers, [portPending], portReads)
  const portOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(portOffer).getAllByRole('listitem').map(item => item.textContent)).toEqual(['Port'])
  await userEvent.click(within(portOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  view.unmount()

  // Reopen the real other section against the same HTTP state. installR52
  // owns all mounted views' query/history/global cleanup.
  const proxyView = open('sandbox')
  const proxy = await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
  await waitFor(() => {
    expect(proxy).not.toBeChecked()
    expect(proxy).toBeEnabled()
    expect(proxyView.client.getQueryData(['pending-restart'])).toEqual([portPending])
  })
  await userEvent.click(proxy)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  expect(t.writes('/config')).toHaveLength(3)
  const proxyReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await settledSave(proxyView, answers, [portPending, PROXY_PENDING], proxyReads)
  const proxyOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(proxyOffer).getAllByRole('listitem').map(item => item.textContent), 'U-06: the automatic offer names only this Save, not the earlier Port Save').toEqual([PROXY_LABEL])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('2 saved changes wait for a gateway restart')
  await userEvent.click(within(proxyOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  const bothBanner = screen.getByTestId('settings-restart-banner')
  await userEvent.click(within(bothBanner).getByRole('button', { name: 'Show changes' }))
  // F55 wording (4th pin, re-aimed): the shipped banner rows state values in
  // words — "{label} — Now: {X}. After the restart: {Y}. ({reason})" — never
  // the old "running/after the restart ·" compact format.
  expect(within(bothBanner).getAllByRole('listitem').map(item => item.textContent), 'US-4 AS3 / FR-035: Show changes lists both pending settings with Now and After-the-restart values').toEqual([
    'Port — Now: 8080. After the restart: 8081. (needs a restart)',
    `${PROXY_LABEL} — Now: unknown. After the restart: On. (needs a restart)`,
  ])
  await userEvent.click(within(screen.getByTestId('settings-restart-banner')).getByRole('button', { name: 'Restart now' }))
  const bothWindow = await screen.findByRole('dialog', { name: 'Restart now?' })
  await userEvent.click(within(bothWindow).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  proxyView.unmount()

  const partialView = open('gateway')
  const savedPortField = await screen.findByRole('spinbutton', { name: 'Port' })
  await waitFor(() => {
    expect(savedPortField).toHaveValue(8081)
    expect(partialView.client.getQueryData(['pending-restart'])).toEqual([portPending, PROXY_PENDING])
  })
  fireEvent.change(savedPortField, { target: { value: '8080' } })
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  expect(t.writes('/config')).toHaveLength(4)
  const partialReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  // Use the same fresh-post-Save completion instrument as settledSave;
  // include the negative check here, never before the response settles.
  await waitFor(() => {
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/)
    expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
    expect(answers.length, 'instrument: partial save-back received a fresh pending response').toBeGreaterThan(partialReads)
    expect(partialView.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle')
    expect(partialView.client.getQueryData(['pending-restart'])).toEqual([PROXY_PENDING])
    expect(answers.at(-1)).toEqual([PROXY_PENDING])
    expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
    expect(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-06: Port saved back is not pending; the unchanged proxy cannot cause an automatic offer for this Save').toBeNull()
  })
  expect(savedPortField).toHaveValue(8080)
  expect(t.writes('/config').map(call => call.body)).toEqual(expectedWrites)
  const remainingBanner = screen.getByTestId('settings-restart-banner')
  await userEvent.click(within(remainingBanner).getByRole('button', { name: 'Show changes' }))
  expect(within(remainingBanner).getAllByRole('listitem').map(item => item.textContent), 'US-4 AS3 / FR-035: Show changes lists only the proxy left after Port save-back').toEqual([
    `${PROXY_LABEL} — Now: unknown. After the restart: On. (needs a restart)`,
  ])
  await userEvent.click(within(screen.getByTestId('settings-restart-banner')).getByRole('button', { name: 'Restart now' }))
  const remainingWindow = await screen.findByRole('dialog', { name: 'Restart now?' })
  await userEvent.click(within(remainingWindow).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toEqual([])
  expect(t.writes(SANDBOX)).toEqual([])
})
