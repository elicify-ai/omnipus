// Settings #1519 round U: U-02/03/05/06; fix-round-u.md, T-02,
// Settings spec US-4/C-6, and the CA 2026-11-30 per-key mode-override addendum.
// Real screen/sections/Save hooks/password/modal/banner. HTTP edges only.
import { expect, it, vi } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient } from '@tanstack/react-query'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import { queryClient as appQueryClient } from '@/lib/queryClient'
import { aboutG1, appG1, heldG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52, ticksR52 } from '../../../tests/helpers/settings-r52'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { restartOfferLabels } from './restartOffer'

const open = installR52()
const PENDING = '/config/pending-restart'
const SANDBOX = '/security/sandbox-config'
const LIMIT_LABEL = 'Shell workspace limit'
const LIMIT_ON = 'Shell workspace limit: Confined to the working folder'
const LIMIT_OFF = 'Shell workspace limit: Any path on this machine'
// Keep the unknown running value distinct from Off in the restart response.
const LIMIT_PENDING: PendingRestartEntry = {
  key: 'sandbox.workspace_path_guard', applied_value: null,
  persisted_value: true, reason: 'restart_required',
}
const OVERRIDE_TEXT = 'The gateway was started with a mode that outranks the saved one (the --sandbox start option or the OMNIPUS_SANDBOX_MODE variable). The saved mode applies at the next start without them.'

function overrideFixture(mode: 'enforce' | 'permissive' = 'enforce', limitOn = false) {
  const t = transportG1()
  let savedMode = mode
  let savedLimit = limitOn
  const pending = (): PendingRestartEntry[] => savedLimit ? [LIMIT_PENDING] : []
  const sandbox = (): SandboxConfigResponse => ({
    mode: savedMode, applied_mode: 'enforce', allowed_paths: [],
    ssrf: { allow_internal: [] }, workspace_path_guard: savedLimit, requires_restart: savedLimit,
  })
  t.defaults[SANDBOX] = sandbox()
  const answers: PendingRestartEntry[][] = []
  t.on('GET', PENDING, () => {
    const reply = pending()
    answers.push(reply)
    return jsonG1(reply)
  })
  t.on('PUT', SANDBOX, call => {
    const first = t.writes(SANDBOX).length === 1
    const next = first ? 'permissive' : 'enforce'
    expect(call.body, 'fixture: the mixed write contains only the two explicitly changed settings')
      .toEqual({ mode: next, workspace_path_guard: first })
    savedMode = next
    savedLimit = first
    // Round T: a startup --sandbox override never makes mode restart-pending.
    const reply: SandboxConfigResponse = { ...sandbox(), saved: true }
    t.defaults[SANDBOX] = reply
    return jsonG1(reply)
  })
  return { t, answers }
}

async function settledSave(
  view: Pick<ReturnType<typeof open>, 'client'>,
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
  const limit = await screen.findByRole('radio', { name: LIMIT_ON })
  await waitFor(() => {
    expect(enforce).toBeChecked()
    expect(limit).not.toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  })
  await userEvent.click(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' }))
  await userEvent.click(limit)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('2 unsaved changes')
  expect(fixture.t.writes('/config')).toEqual([])
  expect(fixture.t.writes(SANDBOX)).toEqual([])
  const readsBeforeSave = fixture.answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(view, fixture.answers, [LIMIT_PENDING], readsBeforeSave)
  expect(fixture.t.writes(SANDBOX).map(call => call.body)).toEqual([{ mode: 'permissive', workspace_path_guard: true }])
  expect(fixture.t.writes('/config')).toEqual([])
  const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
  expect(fixture.t.writes('/gateway/restart')).toEqual([])
  return { ...fixture, view, dialog, limit, enforce }
}

it('U-02: mixed Enforce plus workspace limit Off save-back opens no restart offer when the server pending list is empty', async () => {
  const { t, answers, view, dialog, limit, enforce } = await saveMixed()
  await userEvent.click(within(dialog).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  await userEvent.click(enforce)
  await userEvent.click(screen.getByRole('radio', { name: LIMIT_OFF }))
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('2 unsaved changes')
  const readsBeforeSave = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(view, answers, [], readsBeforeSave)
  expect(t.writes(SANDBOX).map(call => call.body)).toEqual([
    { mode: 'permissive', workspace_path_guard: true },
    { mode: 'enforce', workspace_path_guard: false },
  ])
  expect(t.writes('/config')).toEqual([])
  expect(enforce).toBeChecked()
  expect(limit).not.toBeChecked()
  expect.soft(screen.queryByTestId('settings-restart-banner'), 'U-02: both save-back writes cleared the actual pending banner').toBeNull()
  expect.soft(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-02: no changed key remains pending, so the mixed Save must not offer a restart').toBeNull()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(2)
})

it('U-03: a mixed Save under the startup mode override lists only the genuinely pending workspace limit in the restart window', async () => {
  const { t, dialog } = await saveMixed()
  expect.soft(within(dialog).getAllByRole('listitem').map(item => item.textContent), 'U-03: restarting cannot apply the overridden mode; offer only the server-listed workspace limit')
    .toEqual([LIMIT_LABEL])
  expectOverrideNote()
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(1)
  expect(screen.queryByRole('dialog', { name: 'Confirm your password', hidden: true })).toBeNull()
})

it('the restart offer filter selects the pending workspace limit but not the startup-overridden mode', () => {
  const changed = [{ key: 'sandbox.mode', label: 'Sandbox mode' }, { key: LIMIT_PENDING.key, label: LIMIT_LABEL }]
  expect(restartOfferLabels(changed, [LIMIT_PENDING]), 'only a server-listed changed setting can appear').toEqual([LIMIT_LABEL])
})

async function exerciseSandboxRestart(useStartOption: boolean) {
  browserEdgesU2()
  const t = transportG1()
  let saved = false
  let restarted = false
  let freshAboutReads = 0
  let freshPendingReads = 0
  // An overridden mode is never pending; change the workspace limit too so
  // there is a real reason to restart even when the start option wins.
  const pending: PendingRestartEntry[] = useStartOption
    ? [{ ...LIMIT_PENDING, applied_value: false }]
    : [{ key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'permissive', reason: 'restart_required' }]
  const sandbox = (): SandboxConfigResponse => ({
    mode: saved ? 'permissive' : 'enforce',
    applied_mode: restarted && !useStartOption ? 'permissive' : 'enforce',
    workspace_path_guard: saved && useStartOption,
    allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: saved && !restarted,
  })
  const answers: PendingRestartEntry[][] = []
  const freshConfig = heldG1()
  let freshConfigReads = 0
  t.on('GET', SANDBOX, () => {
    if (!restarted) return jsonG1(sandbox())
    freshConfigReads += 1
    return freshConfig.promise
  })
  t.on('GET', PENDING, () => {
    if (restarted) freshPendingReads += 1
    const reply = saved && !restarted ? pending : []
    answers.push(reply)
    return jsonG1(reply)
  })
  t.on('PUT', SANDBOX, () => {
    saved = true
    return jsonG1({ ...sandbox(), saved: true })
  })
  t.on('POST', '/gateway/restart', () => {
    restarted = true
    return jsonG1(t.defaults['/gateway/restart'], 202)
  })
  t.on('GET', '/about', () => {
    if (restarted) freshAboutReads += 1
    return jsonG1({ ...aboutG1, uptime_seconds: restarted ? 0 : aboutG1.uptime_seconds })
  })

  // Keep the real app's cache lifetime across section navigation; a
  // zero-staleness test cache reads on every return and hides the bug.
  const client = new QueryClient({ defaultOptions: appQueryClient.getDefaultOptions() })
  const view = await appG1('/settings?tab=sandbox', client)
  try {
    const enforce = await screen.findByRole('radio', { name: 'Sandbox mode: Enforce' })
    await waitFor(() => {
      expect(enforce).toBeChecked()
      expect(client.getQueryData(['pending-restart'])).toEqual([])
    })
    const search = screen.getByRole('searchbox', { name: 'Search settings' })
    await userEvent.click(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' }))
    if (useStartOption) await userEvent.click(screen.getByRole('radio', { name: LIMIT_ON }))
    const readsBeforeSave = answers.length
    await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
    await passwordR52()
    await settledSave(view, answers, pending, readsBeforeSave)
    expect(t.writes(SANDBOX).map(call => call.body)).toEqual([
      useStartOption ? { mode: 'permissive', workspace_path_guard: true } : { mode: 'permissive' },
    ])
    const offer = await screen.findByRole('dialog', { name: 'Restart now?' })
    if (useStartOption) expectOverrideNote()
    await userEvent.click(within(offer).getByRole('button', { name: 'Later' }))
    await waitFor(() => expect(offer).not.toBeInTheDocument())
    await userEvent.click(screen.getByTestId('settings-nav-gateway'))
    await screen.findByRole('heading', { name: 'Gateway', level: 2 })
    expect(screen.queryByRole('radio', { name: 'Sandbox mode: Permissive' })).toBeNull()
    expect(t.writes('/gateway/restart')).toEqual([])
    await userEvent.click(within(screen.getByTestId('settings-restart-banner')).getByRole('button', { name: 'Restart now' }))
    const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })

    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Restart now' })) })
    await ticksR52(4)
    expect(t.writes('/gateway/restart').map(({ method, body }) => ({ method, body }))).toEqual([{ method: 'POST', body: undefined }])
    expect(freshAboutReads, 'instrument: the new gateway answered /about').toBeGreaterThan(0)
    expect(freshPendingReads, 'instrument: the new gateway answered the pending read').toBeGreaterThan(0)
    expect(dialog, 'instrument: the real restart window closed after confirmation').not.toBeInTheDocument()
    expect(client.getQueryData(['pending-restart'])).toEqual([])
    expect(screen.queryByTestId('settings-restart-banner')).toBeNull()
    await act(async () => { fireEvent.click(screen.getByTestId('settings-nav-sandbox')) })
    await ticksR52(1)
    expect(screen.getByRole('searchbox', { name: 'Search settings' }), 'same Settings page, no reload').toBe(search)
    const modeRow = screen.getByRole('radio', { name: 'Sandbox mode: Permissive' })
      .closest<HTMLElement>('[data-settings-row="sandbox-mode"]')!
    if (!useStartOption) {
      expect.soft(modeRow, 'after restart, the old Sandbox answer cannot establish a startup override while the new answer is in flight')
        .not.toHaveTextContent(OVERRIDE_TEXT)
    }

    await act(async () => { freshConfig.resolve(jsonG1(sandbox())) })
    await ticksR52(1)
    expect(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' })).toBeChecked()
    if (useStartOption) {
      expectOverrideNote()
    } else {
      expect.soft(within(modeRow).queryByRole('status'), 'the restarted gateway runs the saved mode; no mode mismatch remains').toBeNull()
      expect.soft(freshConfigReads, 'the same page requested the new gateway’s Sandbox configuration').toBeGreaterThan(0)
    }
  } finally {
    freshConfig.resolve(jsonG1(sandbox()))
    view.unmount()
    client.clear()
    view.router.history.destroy()
  }
}

it('after Restart now applies the saved sandbox mode, the same page shows no startup override note', () => exerciseSandboxRestart(false))

it('after Restart now with a real sandbox start option, the same page still shows the override note', () => exerciseSandboxRestart(true))

it('re-reads and shows Sandbox status from the restarted gateway while Sandbox stays open', async () => {
  const t = transportG1()
  const statusPath = '/security/sandbox-status'
  const beforeStatus = /The kernel sandbox is on\./
  const afterStatus = /The sandbox is in permissive mode:/
  const modePending: PendingRestartEntry = {
    key: 'sandbox.mode', applied_value: 'enforce', persisted_value: 'permissive', reason: 'restart_required',
  }
  let saved = false
  let restartRequested = false
  let ready = false
  let oldAboutReads = 0
  let freshAboutReads = 0
  const statusReads: Array<'before-fresh-uptime' | 'after-fresh-uptime'> = []
  const answers: PendingRestartEntry[][] = []
  const config = (): SandboxConfigResponse => ({
    mode: saved ? 'permissive' : 'enforce', applied_mode: ready ? 'permissive' : 'enforce',
    allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: saved && !ready,
  })
  t.on('GET', SANDBOX, () => jsonG1(config()))
  t.on('PUT', SANDBOX, () => {
    saved = true
    return jsonG1({ ...config(), saved: true })
  })
  t.on('GET', PENDING, () => {
    const reply = saved && !ready ? [modePending] : []
    answers.push(reply)
    return jsonG1(reply)
  })
  t.on('POST', '/gateway/restart', () => {
    restartRequested = true
    return jsonG1(t.defaults['/gateway/restart'], 202)
  })
  t.on('GET', '/about', () => {
    if (ready) freshAboutReads += 1
    else if (restartRequested) oldAboutReads += 1
    return jsonG1({ ...aboutG1, uptime_seconds: ready ? 0 : aboutG1.uptime_seconds })
  })
  t.on('GET', statusPath, () => {
    statusReads.push(freshAboutReads ? 'after-fresh-uptime' : 'before-fresh-uptime')
    return jsonG1({
      ...t.defaults[statusPath] as object,
      mode: ready ? 'permissive' : 'enforce', kernel_sandbox_active: !ready,
    })
  })

  const view = open('sandbox')
  expect(await screen.findByText(beforeStatus)).toBeVisible()
  expect(statusReads).toContain('before-fresh-uptime')
  const permissive = screen.getByRole('radio', { name: 'Sandbox mode: Permissive' })
  expect(permissive).not.toBeChecked()
  await userEvent.click(permissive)
  const readsBeforeSave = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(view, answers, [modePending], readsBeforeSave)
  expect(t.writes(SANDBOX).map(call => call.body)).toEqual([{ mode: 'permissive' }])
  const dialog = await screen.findByRole('dialog', { name: 'Restart now?' })
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Restart now' })) })
  await ticksR52(1)
  expect(oldAboutReads, 'instrument: the old process still answered after the restart request').toBeGreaterThan(0)
  expect(dialog).toBeInTheDocument()
  ready = true
  await ticksR52(4)
  expect(t.writes('/gateway/restart').map(call => call.method)).toEqual(['POST'])
  expect(freshAboutReads, 'instrument: the restarted gateway answered with fresh uptime').toBeGreaterThan(0)
  expect(dialog, 'instrument: the page confirmed the same-address restart').not.toBeInTheDocument()
  expect(view.client.getQueryData(['pending-restart'])).toEqual([])
  expect(screen.getByRole('radio', { name: 'Sandbox mode: Permissive' }), 'same Sandbox section, no reload').toBe(permissive)
  expect(permissive).toBeChecked()
  const modeRow = permissive.closest<HTMLElement>('[data-settings-row="sandbox-mode"]')!
  expect.soft(within(modeRow).queryByRole('status'), 'the saved mode is in use, with no startup override').toBeNull()
  expect.soft(statusReads, 'a mount-time status read cannot stand in for the restarted gateway’s status').toContain('after-fresh-uptime')
  expect.soft(screen.queryByText(afterStatus), 'the visible status must reflect the running permissive mode').toBeVisible()
  expect.soft(screen.queryByText(beforeStatus), 'the old enforced status must not remain on screen').toBeNull()
})

it('U-05: another key pending plus an overridden mode keeps the exact CA override note and editable saved-mode control', async () => {
  const { t, answers } = overrideFixture('permissive', true)
  const view = open('sandbox')
  const permissive = await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' })
  await waitFor(() => {
    expect(permissive).toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual([LIMIT_PENDING])
    expect(answers.at(-1)).toEqual([LIMIT_PENDING])
  })
  expect(screen.getByTestId('settings-restart-banner'), 'instrument: an unrelated key really is pending').toHaveTextContent('1 saved change waits for a gateway restart')
  expectOverrideNote()
  for (const mode of ['Enforce', 'Permissive', 'Off']) {
    expect(screen.getByRole('radio', { name: `Sandbox mode: ${mode}` }), 'CA: the saved mode remains editable').toBeEnabled()
  }
  expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull()
  expect(t.writes(), 'U-05: merely reading the page neither saves nor restarts').toEqual([])
})

it('U-06: Port save-back leaves no automatic offer with empty pending or only the separately saved workspace limit pending', async () => {
  const t = transportG1()
  const rawConfig = t.defaults['/config'] as { gateway: Record<string, unknown> }
  // US-4's independent Port example: running 8080, saved 8081, then back.
  t.defaults['/config'] = { ...rawConfig, gateway: { ...rawConfig.gateway, port: 8080 } }
  let savedPort = 8080
  let savedLimit = false
  const portPending: PendingRestartEntry = {
    key: 'gateway.port', applied_value: 8080, persisted_value: 8081, reason: 'restart_required',
  }
  // Preserve the empty-pending journey, then use two real section Saves
  // for Q1 A's partial save-back. FR-015: never combine their writers.
  const expectedWrites = [
    { gateway: { port: 8081 } },
    { gateway: { port: 8080 } },
    { gateway: { port: 8081 } },
    { gateway: { port: 8080 } },
  ]
  const pending = (): PendingRestartEntry[] => [
    ...(savedPort === 8080 ? [] : [portPending]),
    ...(savedLimit ? [LIMIT_PENDING] : []),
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
    savedPort = expected.gateway.port
    t.defaults['/config'] = { ...rawConfig, gateway: { ...rawConfig.gateway, port: savedPort } }
    return jsonG1({ status: 'ok' })
  })
  const sandbox: SandboxConfigResponse = {
    mode: 'enforce', applied_mode: 'enforce', workspace_path_guard: false,
    allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: false,
  }
  t.defaults[SANDBOX] = sandbox
  t.on('PUT', SANDBOX, call => {
    expect(call.body, 'U-06: the Sandbox writer sends only its explicitly changed field')
      .toEqual({ workspace_path_guard: true })
    savedLimit = true
    const reply = { ...sandbox, workspace_path_guard: true, saved: true, requires_restart: true }
    t.defaults[SANDBOX] = reply
    return jsonG1(reply)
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
  const limitView = open('sandbox')
  const limit = await screen.findByRole('radio', { name: LIMIT_ON })
  await waitFor(() => {
    expect(limit).not.toBeChecked()
    expect(limit).toBeEnabled()
    expect(limitView.client.getQueryData(['pending-restart'])).toEqual([portPending])
  })
  await userEvent.click(limit)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  expect(t.writes('/config')).toHaveLength(3)
  const limitReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await passwordR52()
  await settledSave(limitView, answers, [portPending, LIMIT_PENDING], limitReads)
  const limitOffer = await screen.findByRole('dialog', { name: 'Restart now?' })
  expect(within(limitOffer).getAllByRole('listitem').map(item => item.textContent), 'U-06: the automatic offer names only this Save, not the earlier Port Save').toEqual([LIMIT_LABEL])
  expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('2 saved changes wait for a gateway restart')
  await userEvent.click(within(limitOffer).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  const bothBanner = screen.getByTestId('settings-restart-banner')
  await userEvent.click(within(bothBanner).getByRole('button', { name: 'Show changes' }))
  // F55 wording (4th pin, re-aimed): the shipped banner rows state values in
  // words — "{label} — Now: {X}. After the restart: {Y}. ({reason})" — never
  // the old "running/after the restart ·" compact format.
  expect(within(bothBanner).getAllByRole('listitem').map(item => item.textContent), 'US-4 AS3 / FR-035: Show changes lists both pending settings with Now and After-the-restart values').toEqual([
    'Port — Now: 8080. After the restart: 8081. (needs a restart)',
    `${LIMIT_LABEL} — Now: unknown. After the restart: On. (needs a restart)`,
  ])
  await userEvent.click(within(screen.getByTestId('settings-restart-banner')).getByRole('button', { name: 'Restart now' }))
  const bothWindow = await screen.findByRole('dialog', { name: 'Restart now?' })
  await userEvent.click(within(bothWindow).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  limitView.unmount()

  const partialView = open('gateway')
  const savedPortField = await screen.findByRole('spinbutton', { name: 'Port' })
  await waitFor(() => {
    expect(savedPortField).toHaveValue(8081)
    expect(partialView.client.getQueryData(['pending-restart'])).toEqual([portPending, LIMIT_PENDING])
  })
  fireEvent.change(savedPortField, { target: { value: '8080' } })
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  expect(t.writes('/config')).toHaveLength(3)
  const partialReads = answers.length
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  // Use the same fresh-post-Save completion instrument as settledSave;
  // include the negative check here, never before the response settles.
  await waitFor(() => {
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/)
    expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
    expect(answers.length, 'instrument: partial save-back received a fresh pending response').toBeGreaterThan(partialReads)
    expect(partialView.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle')
    expect(partialView.client.getQueryData(['pending-restart'])).toEqual([LIMIT_PENDING])
    expect(answers.at(-1)).toEqual([LIMIT_PENDING])
    expect(screen.getByTestId('settings-restart-banner')).toHaveTextContent('1 saved change waits for a gateway restart')
    expect(screen.queryByRole('dialog', { name: 'Restart now?' }), 'U-06: Port saved back is not pending; the unchanged workspace limit cannot cause an automatic offer for this Save').toBeNull()
  })
  expect(savedPortField).toHaveValue(8080)
  expect(t.writes('/config').map(call => call.body)).toEqual(expectedWrites)
  const remainingBanner = screen.getByTestId('settings-restart-banner')
  await userEvent.click(within(remainingBanner).getByRole('button', { name: 'Show changes' }))
  expect(within(remainingBanner).getAllByRole('listitem').map(item => item.textContent), 'US-4 AS3 / FR-035: Show changes lists only the workspace limit left after Port save-back').toEqual([
    `${LIMIT_LABEL} — Now: unknown. After the restart: On. (needs a restart)`,
  ])
  await userEvent.click(within(screen.getByTestId('settings-restart-banner')).getByRole('button', { name: 'Restart now' }))
  const remainingWindow = await screen.findByRole('dialog', { name: 'Restart now?' })
  await userEvent.click(within(remainingWindow).getByRole('button', { name: 'Later' }))
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Restart now?' })).toBeNull())
  expect(t.writes('/gateway/restart')).toEqual([])
  expect(t.writes('/auth/reauth')).toHaveLength(1)
  expect(t.writes(SANDBOX).map(call => call.body)).toEqual([{ workspace_path_guard: true }])
})
