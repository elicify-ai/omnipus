// Settings #1519 S-round. Oracles frozen in /workspace/logs/settings-1519/ta/r51/plan.md.
// Real sections/client validation; only HTTP transport is supplied. CSS checks
// below are styling contracts, never claimed as jsdom pixel measurements.
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { jsonG1, sectionG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'

const clients: Array<ReturnType<typeof sectionG1>['client']> = []
function mount(section: Parameters<typeof sectionG1>[0]) {
  const view = sectionG1(section)
  clients.push(view.client)
  return view
}
afterEach(() => {
  cleanup(); clients.splice(0).forEach(client => client.clear())
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

it('S-01: environment-controlled Log level is locked and names OMNIPUS_LOG_LEVEL', async () => {
  const t = transportG1()
  const base = t.defaults['/config'] as { gateway: Record<string, unknown> }
  t.defaults['/config'] = { ...base, gateway: { ...base.gateway, log_level_env_override: true } }
  mount('gateway')
  const select = await screen.findByRole('combobox', { name: 'Log level' })
  expect.soft(select, 'CA option A: env-controlled values cannot be edited').toBeDisabled()
  expect.soft(screen.queryByText(/OMNIPUS_LOG_LEVEL/), 'CA option A: disclose which variable controls the value').toBeVisible()
  expect(t.writes()).toEqual([])
})

it('S-01 control: Log level remains editable without the environment override', async () => {
  const t = transportG1()
  const base = t.defaults['/config'] as { gateway: Record<string, unknown> }
  t.defaults['/config'] = { ...base, gateway: { ...base.gateway, log_level_env_override: false } }
  mount('gateway')
  expect(await screen.findByRole('combobox', { name: 'Log level' })).toBeEnabled()
  expect(t.writes()).toEqual([])
})

it('S-03: all failed Limits groups quote their own HTTP 500 cause and offer Retry without Save', async () => {
  const t = transportG1()
  t.on('GET', '/settings/context', () => jsonG1({ error: 'context settings unreadable' }, 500))
  t.on('GET', '/performance', () => jsonG1({ error: 'performance settings unreadable' }, 500))
  mount('limits')
  await screen.findAllByRole('button', { name: 'Retry' })
  const rows = [
    ['Context and tool results', 'context settings unreadable'],
    ['Model overrides', 'context settings unreadable'],
    ['Agents and goals', 'performance settings unreadable'],
  ] as const
  for (const [name, cause] of rows) {
    const trigger = screen.getByRole('button', { name })
    const content = document.getElementById(trigger.getAttribute('aria-controls')!)!
    expect(content, `S-03: ${name} opens its failed read`).toBeVisible()
    expect.soft(content, `S-03: ${name} quotes server cause rather than a generic 500`).toHaveTextContent(cause)
    expect(content).toHaveTextContent(/could not be loaded/i)
    expect(content).toHaveTextContent(/Retry.*Nothing here can be saved|Nothing here can be saved.*Retry/i)
    expect(within(content).getByRole('button', { name: 'Retry' })).toBeEnabled()
  }
  expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull()
  expect(t.writes()).toEqual([])
})

it('S-06: available Landlock is not active protection when the kernel sandbox is off', async () => {
  const t = transportG1()
  const config = t.defaults['/security/sandbox-config'] as object
  t.defaults['/security/sandbox-config'] = { ...config, mode: 'off', applied_mode: 'off' }
  t.defaults['/security/sandbox-status'] = {
    backend: 'landlock-v6', available: true, kernel_level: true,
    kernel_sandbox_active: false, mode: 'off', disabled_by: 'cli_flag',
    policy_applied: false, seccomp_enabled: false, bind_ports_count: 0,
    notes: ['The kernel sandbox is off because of the --sandbox=off command-line flag.'],
  }
  mount('sandbox')
  await screen.findByRole('radio', { name: 'Sandbox mode: Off' })
  // The check names the current sentence, so that it can still fail.
  expect.soft(screen.queryByText(/kernel sandbox is on\. It limits which files agents/), 'S-06: capability is not enforcement').toBeNull()
  const label = screen.getByText('landlock-v6')
  const statusCard = label.parentElement!.parentElement!
  const green = [...statusCard.querySelectorAll<HTMLElement>('[style]')]
    .filter(node => node.style.backgroundColor === 'var(--color-success)')
  expect.soft(green, 'S-06: no active-green state while kernel_sandbox_active=false').toEqual([])
  expect(statusCard).toHaveTextContent(/off.*--sandbox=off/i)
})

it('S-08: an unstored mode shows the actual enforcing runtime without a false restart note', async () => {
  const t = transportG1()
  const config = t.defaults['/security/sandbox-config'] as object
  t.defaults['/security/sandbox-config'] = { ...config, mode: undefined, applied_mode: 'enforce' }
  t.defaults['/security/sandbox-status'] = { ...(t.defaults['/security/sandbox-status'] as object), mode: 'enforce' }
  mount('sandbox')
  const enforce = await screen.findByRole('radio', { name: 'Sandbox mode: Enforce' })
  expect.soft(enforce, 'S-08: empty saved key must not become a false Off choice').toBeChecked()
  expect.soft(screen.queryByText(/Saved mode is/), 'S-08: a fresh install has no pending change to restart').toBeNull()
  expect(screen.queryByTestId('settings-save-bar')).toBeNull()
  expect(t.writes()).toEqual([])
})

it('S-11 name: Enable SSRF Proxy supplies the switch accessible name', async () => {
  transportG1(); mount('sandbox')
  await screen.findByText('Enable SSRF Proxy')
  expect(screen.queryByRole('switch', { name: 'Enable SSRF Proxy' }), 'S-11: every control is named by its visible label').toBeVisible()
})

it('S-11 badge: the shell network proxy row carries Needs restart', async () => {
  transportG1(); mount('sandbox')
  const label = await screen.findByText('Enable SSRF Proxy')
  const row = label.parentElement!.parentElement!
  expect(within(row).queryByText('Needs restart'), 'FR-036/037: tools.exec.enable_proxy needs the standing badge').toBeVisible()
})

it('S-11 copy: the rendered proxy card contains no SEC-28 requirement tag', async () => {
  transportG1(); mount('sandbox')
  await screen.findByText('Enable SSRF Proxy')
  expect(screen.queryByText(/SEC-28/), 'FR-073: implementation requirement tags are not user-facing copy').toBeNull()
})

it('S-12: empty chat retention says This cannot be empty before its range and disables Save', async () => {
  const t = transportG1(); mount('data')
  const input = await screen.findByLabelText('Keep chat history for')
  fireEvent.change(input, { target: { value: '' } })
  const ids = input.getAttribute('aria-describedby')?.split(/\s+/) ?? []
  const description = ids.map(id => document.getElementById(id)?.textContent ?? '').join(' ')
  expect.soft(description, 'D-1 row1: distinguish empty from out-of-range, retaining the range').toMatch(/This cannot be empty\.[\s\S]*1[\s\S]*365/)
  expect(screen.getByRole('button', { name: 'Save changes' })).toHaveAttribute('aria-disabled', 'true')
  expect(t.writes()).toEqual([])
})

it('S-15 O66: Clear all chat history keeps a nonshrinking trash icon', async () => {
  transportG1(); mount('data')
  const action = await screen.findByRole('button', { name: 'Clear all chat history' })
  const icon = action.querySelector('svg')!
  expect(icon, 'instrument: real rendered trash icon').not.toBeNull()
  // A flex child that may shrink to zero cannot promise a visible icon at390.
  // This checks the DOM CSS contract, not actual width in jsdom.
  expect(icon.classList.contains('shrink-0') || icon.classList.contains('flex-shrink-0') || icon.style.flexShrink === '0',
    'O66: the trash icon must retain its width under the narrow row').toBe(true)
})

it('S-15 O68: disabled Copy gateway token explains why copying is unavailable', async () => {
  const t = transportG1(); mount('gateway')
  const copy = await screen.findByRole('button', { name: 'Copy gateway token' })
  expect(copy, 'instrument: the server does not disclose a copyable token').toBeDisabled()
  const row = copy.closest('[data-settings-row]')!
  expect(row, 'O68: tell the person why Copy is disabled, not only what a token does').toHaveTextContent(/not available|not returned|not provided|not shown|cannot be copied|unavailable|no token/i)
  expect(t.writes()).toEqual([])
})

it('S-15 O44: network read failure has one full stop after Check your connection', async () => {
  const t = transportG1()
  t.on('GET', '/config', () => { throw new TypeError('connection refused') })
  mount('gateway')
  const error = await screen.findByTestId('gateway-error')
  expect(error).toHaveTextContent('Check your connection.')
  expect(error.textContent, 'O44: no appended second period after the already-punctuated server/network cause').not.toContain('Check your connection..')
})

it('S-15 O49: Gateway status does not stay Online after a failed status refresh', async () => {
  const t = transportG1()
  // GatewayStatus requires all four fields; G1's old minimal fixture lacks
  // online/counts and is rejected before this case can establish Online.
  t.defaults['/status'] = { online: true, agent_count: 1, channel_count: 1, daily_cost: 0 }
  const view = mount('gateway')
  await screen.findByText('Online', { exact: true })
  t.on('GET', '/status', () => { throw new TypeError('connection refused') })
  await view.client.refetchQueries({ queryKey: ['gateway-status'] })
  await waitFor(() => expect(view.client.getQueryState(['gateway-status'])?.status).toBe('error'))
  expect(screen.queryByText('Online', { exact: true }), 'O49: failed reachability invalidates the positive pill').toBeNull()
  expect(screen.getByText('Offline', { exact: true })).toBeVisible()
})
