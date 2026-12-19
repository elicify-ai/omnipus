// Settings #1519 part 51e — Chief Architect Q-FLAG1, coordination commit
// 4eca544, 2026-11-30-ca-1519-sandbox-mode-flag.md, ruling C.
// Real Settings shell, Sandbox section, Save/password flow and restart modal;
// only HTTP and browser-environment edges are supplied by existing fixtures.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PendingRestartEntry, SandboxConfigResponse } from '@/lib/api'
import { SettingsScreen } from '../screens/SettingsScreen'
import { jsonG1, renderG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

const OVERRIDE_TEXT = 'The gateway was started with a mode that outranks the saved one (the --sandbox start option or the OMNIPUS_SANDBOX_MODE variable). The saved mode applies at the next start without them.'
const clients: Array<ReturnType<typeof renderG1>['client']> = []
let originalStorage: string | null
let originalCsrf: string | undefined

beforeEach(() => {
  originalStorage = localStorage.getItem('omnipus_auth_username')
  originalCsrf = document.cookie.split('; ').find(cookie => cookie.startsWith('csrf='))
})
afterEach(() => {
  cleanup()
  clients.splice(0).forEach(client => client.clear())
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  if (originalStorage === null) localStorage.removeItem('omnipus_auth_username')
  else localStorage.setItem('omnipus_auth_username', originalStorage)
  document.cookie = originalCsrf ? `${originalCsrf}; Path=/` : 'csrf=; Max-Age=0; Path=/'
})

function modeNote(): HTMLElement {
  const row = document.querySelector<HTMLElement>('[data-settings-row="sandbox-mode"]')!
  // The positive twin's real restart dialog makes the underlying row inert.
  // Its unchanged note remains testable without dismissing that dialog.
  return within(row).getByRole('status', { hidden: true })
}

function expectModeNote(saved: 'permissive' | 'off', pending: boolean) {
  const note = modeNote()
  expect.soft(note, 'Q-FLAG1: keep both the saved mode and the mode actually running visible')
    .toHaveTextContent(`Saved mode is ${saved} but the gateway is currently running with enforce.`)
  if (pending) {
    // Q-FLAG1 explicitly retains this complete existing note in the nonempty twin.
    expect.soft(note.textContent?.replace(/\s+/g, ' ').trim(), 'Q-FLAG1: nonempty pending list keeps the note unchanged')
      .toBe(`Restart required. Saved mode is ${saved} but the gateway is currently running with enforce. Restart the gateway for the change to take effect.`)
    expect.soft(note, 'Q-FLAG1: a real pending restart must not be described as an override').not.toHaveTextContent(OVERRIDE_TEXT)
  } else {
    expect.soft(note, 'Q-FLAG1: an overriding startup mode must not falsely require a restart').not.toHaveTextContent('Restart required')
    expect.soft(note, 'Q-FLAG1: restarting with the same startup source cannot apply the saved mode').not.toHaveTextContent('Restart the gateway for the change to take effect')
    expect.soft(note, 'Q-FLAG1: explain both supported startup overrides word for word').toHaveTextContent(OVERRIDE_TEXT)
  }
}

async function exerciseModeOverride(pending: boolean) {
  const transport = transportG1()
  const configPath = '/security/sandbox-config'
  const pendingPath = '/config/pending-restart'
  const initial: SandboxConfigResponse = {
    mode: 'permissive', applied_mode: 'enforce', allowed_paths: [],
    ssrf: { allow_internal: [] }, requires_restart: pending,
  }
  const entries = (saved: string): PendingRestartEntry[] => pending
    ? [{ key: 'sandbox.mode', applied_value: 'enforce', persisted_value: saved, reason: 'restart_required' }]
    : []
  transport.defaults[configPath] = initial
  transport.defaults[pendingPath] = entries('permissive')
  transport.on('PUT', configPath, call => {
    expect(call.body, 'Q-FLAG1: only the explicit new mode is written').toEqual({ mode: 'off' })
    const saved: SandboxConfigResponse = { ...initial, mode: 'off', saved: true }
    transport.defaults[configPath] = saved
    transport.defaults[pendingPath] = entries('off')
    return jsonG1(saved)
  })
  // This component contract needs the real Settings screen, not AppShell's
  // unrelated sidebar/chat workers. The real router context is still supplied.
  const view = renderG1(<SettingsScreen section="sandbox" requestedTab="sandbox" />)
  clients.push(view.client)
  const permissive = await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' })
  await waitFor(() => {
    expect(permissive).toBeChecked()
    expect(view.client.getQueryState(['pending-restart'])?.status).toBe('success')
    expect(view.client.getQueryData(['pending-restart'])).toEqual(entries('permissive'))
  })
  for (const name of ['Enforce', 'Permissive', 'Off']) {
    expect(screen.getByRole('radio', { name: `Sandbox mode: ${name}` }), 'Q-FLAG1: no lock; saved mode still matters for a later start').toBeEnabled()
  }
  expectModeNote('permissive', pending)
  const readsBeforeSave = transport.calls.filter(call => call.method === 'GET' && call.path === pendingPath).length
  await userEvent.click(screen.getByRole('radio', { name: 'Sandbox mode: Off' }))
  expect(screen.getByRole('radio', { name: 'Sandbox mode: Off' })).toBeChecked()
  expect(transport.writes(configPath), 'instrument: choosing a mode is only a draft').toEqual([])
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  const prompt = await screen.findByRole('dialog', { name: 'Confirm your password' })
  expect(prompt).toHaveTextContent('Sandbox mode')
  fireEvent.change(within(prompt).getByLabelText('Password'), { target: { value: 'r51e-synthetic-consent-only' } })
  await userEvent.click(within(prompt).getByRole('button', { name: 'Confirm' }))
  await waitFor(() => {
    expect(transport.writes(configPath).map(call => call.body)).toEqual([{ mode: 'off' }])
    expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/)
    expect(view.client.getQueryData(['sandbox-config'])).toMatchObject({ mode: 'off', applied_mode: 'enforce' })
    expect(view.client.getQueryState(['pending-restart'])?.fetchStatus).toBe('idle')
    expect(view.client.getQueryData(['pending-restart'])).toEqual(entries('off'))
    expect(transport.calls.filter(call => call.method === 'GET' && call.path === pendingPath).length).toBeGreaterThan(readsBeforeSave)
  })
  expect(screen.getByTestId('settings-save-bar')).not.toHaveTextContent(/unsaved change/)
  expectModeNote('off', pending)
  if (pending) {
    // Positive instrument: this real host can actually display the offer.
    expect(await screen.findByRole('dialog', { name: 'Restart now?' })).toHaveTextContent('Sandbox mode')
  } else {
    expect(screen.queryByRole('dialog', { name: 'Restart now?' }), 'Q-FLAG1: save under an overriding startup mode must never offer a useless restart').toBeNull()
    expect(screen.queryByTestId('settings-restart-banner')).toBeNull()
    expect(screen.getByRole('radio', { name: 'Sandbox mode: Off' })).toBeEnabled()
  }
  expect(transport.writes('/gateway/restart'), 'neither Save nor showing a restart offer restarts automatically').toEqual([])
}

it('Q-FLAG1: empty pending list explains startup override and saves without a restart offer',
  () => exerciseModeOverride(false))
it('Q-FLAG1: nonempty pending twin keeps the existing restart note and reachable restart offer',
  () => exerciseModeOverride(true))
