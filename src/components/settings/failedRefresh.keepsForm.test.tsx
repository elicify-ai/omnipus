// FR-066: when the values were loaded and only a refresh fails, they stay on
// the screen with the typed change. The error with Retry stands above them,
// and Save sends nothing for that part until a read succeeds.
// Real Settings screen and real query refetches; HTTP edge only.
import { expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { contextG1, heldG1, jsonG1, performanceG1, thirdPartyG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const CAUSE = 'the settings file is busy'

const typed = (role: 'textbox' | 'spinbutton' | 'combobox', name: string, value: string) => ({
  find: () => screen.findByRole(role, { name }),
  query: () => screen.queryByRole(role, { name }),
  change: (el: HTMLElement) => { fireEvent.change(el, { target: { value } }) },
  holds: (el: HTMLElement) => expect(el).toHaveDisplayValue(value),
})
const chosen = (name: string) => ({
  find: () => screen.findByRole('radio', { name }),
  query: () => screen.queryByRole('radio', { name }),
  change: (el: HTMLElement) => { fireEvent.click(el) },
  holds: (el: HTMLElement) => expect(el).toBeChecked(),
})

const SCREENS = [
  { name: 'Sandbox', section: 'sandbox', path: '/security/sandbox-config', key: ['sandbox-config'], group: undefined, field: chosen('Sandbox mode: Permissive'), password: true, sent: { mode: 'permissive' }, answer: { mode: 'permissive', applied_mode: 'permissive', auto_approve: false, allowed_paths: [], ssrf: { allow_internal: [] }, requires_restart: false } },
  { name: 'Limits, Context', section: 'limits', path: '/settings/context', key: ['context-settings'], group: 'Context and tool results', field: typed('textbox', 'MCP tool result cap', '22000'), password: false, sent: { mcp_result_cap: 22000 }, answer: { ...contextG1, mcp_result_cap: 22000 } },
  { name: 'Limits, Performance', section: 'limits', path: '/performance', key: ['performance-settings'], group: 'Agents and goals', field: typed('spinbutton', 'Tries per goal', '26'), password: true, sent: { goal_max_rounds: 26 }, answer: { ...performanceG1, goal_max_rounds: 26 } },
  { name: 'Third-party agents', section: 'third-party-agents', path: '/settings/third-party-agents', key: ['settings', 'third-party-agents'], group: undefined, field: typed('textbox', 'Codex parameters', '--profile Home'), password: false, sent: { clis: { 'claude-code': { path: '/opt/bin/claude', preset_args: '' }, codex: { path: '/opt/bin/Codex', preset_args: '--profile Home' }, opencode: { path: '', preset_args: '' } } }, answer: { clis: { ...thirdPartyG1.clis, codex: { ...thirdPartyG1.clis.codex, preset_args: '--profile Home' } } } },
  { name: 'Gateway', section: 'gateway', path: '/config', key: ['config'], group: undefined, field: typed('combobox', 'Log level', 'debug'), password: false, sent: { gateway: { log_level: 'debug' } }, answer: { gateway: { host: '127.0.0.1', port: 5000, hot_reload: true, log_level: 'debug', dev_mode_bypass: false } } },
] as const

it.each(SCREENS)('$name: a failed refresh keeps the form and the typed change, and nothing is sent until Retry succeeds', async ({ section, path, key, group, field, password, sent, answer }) => {
  const t = transportG1()
  const view = open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  field.change(await field.find())
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')

  t.on('GET', path, () => jsonG1({ error: CAUSE }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: key }) })
  await waitFor(() => expect(view.client.getQueryState(key)?.status, 'instrument: the refresh failed').toBe('error'))
  const cause = (await screen.findAllByText(new RegExp(CAUSE)))[0]
  expect(cause).toBeVisible()

  // Whatever the screen offers: Save sends nothing and asks for no password.
  const saveButton = screen.queryByRole('button', { name: 'Save changes' })
  if (saveButton) await userEvent.click(saveButton)
  expect.soft(screen.queryByRole('dialog', { name: 'Confirm your password' })).toBeNull()
  expect.soft(t.writes()).toEqual([])

  const kept = field.query()
  expect(kept, 'the loaded form stays on the screen').not.toBeNull()
  expect(kept).toBeVisible()
  field.holds(kept!)
  expect(cause.compareDocumentPosition(kept!) & Node.DOCUMENT_POSITION_FOLLOWING, 'the error stands above the form').toBeTruthy()
  expect(saveButton, 'the Save bar stays').not.toBeNull()
  // On Limits the error stands in both groups that this read feeds.
  const texts = screen.getAllByText(/Your changes are kept\. Press Retry to load the settings again, then save\./)
  expect(texts).toHaveLength(path === '/settings/context' ? 2 : 1)
  expect(texts[0]).toBeVisible()

  t.on('GET', path, () => jsonG1(t.defaults[path]))
  await userEvent.click(screen.getAllByRole('button', { name: 'Retry' })[0])
  await waitFor(() => expect(screen.queryByText(new RegExp(CAUSE))).toBeNull())
  field.holds(field.query()!)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')

  // Now the kept change really can be saved, once.
  t.on('PUT', path, () => {
    t.defaults[path] = answer
    return jsonG1(answer)
  })
  t.on('GET', path, () => jsonG1(t.defaults[path]))
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  if (password) await passwordR52()
  await waitFor(() => expect(screen.getByTestId('settings-save-bar')).toHaveTextContent(/Saved at \d{2}:\d{2}/))
  expect(t.writes(path).map((call) => call.body)).toEqual([sent])
  field.holds(field.query()!)
})

it('Limits: after a failed refresh Model overrides keeps its own list, and the context fields are there once', async () => {
  const t = transportG1()
  t.defaults['/settings/context'] = {
    ...(t.defaults['/settings/context'] as object),
    model_overrides: [{ provider: 'openrouter', model: 'g1-model-c', context_window: 64000 }],
  }
  const view = open('limits')
  await userEvent.click(await screen.findByRole('button', { name: /^Model overrides/ }))
  expect(await screen.findByDisplayValue('g1-model-c')).toBeVisible()
  t.on('GET', '/settings/context', () => jsonG1({ error: CAUSE }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['context-settings'] }) })
  await screen.findAllByText(new RegExp(CAUSE))
  // The two groups open by themselves; "MCP tool result cap" belongs to the first only.
  expect(screen.getAllByRole('textbox', { name: 'MCP tool result cap' })).toHaveLength(1)
  expect(screen.getAllByDisplayValue('g1-model-c')).toHaveLength(1)
})

const ANNOUNCED = /^Nothing was saved\. /

it('Gateway: when the refresh fails while the question is open, confirming sends nothing and the change stays', async () => {
  const t = transportG1()
  const view = open('gateway')
  const bind = await screen.findByRole('combobox', { name: 'Bind address' })
  fireEvent.change(bind, { target: { value: '0.0.0.0' } })
  const confirm = async () => {
    await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
    return screen.findByRole('button', { name: 'Listen on all interfaces' })
  }
  const yes = await confirm()
  t.on('GET', '/config', () => jsonG1({ error: CAUSE }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['config'] }) })
  await waitFor(() => expect(view.client.getQueryState(['config'])?.status, 'instrument: the refresh failed').toBe('error'))
  t.on('PUT', '/config', () => jsonG1({ status: 'ok' }))
  await userEvent.click(yes)
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Listen on all interfaces' })).toBeNull())
  await act(async () => { await new Promise((done) => setTimeout(done, 50)) })
  expect(t.writes('/config')).toEqual([])
  expect(screen.getByTestId('settings-announcer')).toHaveTextContent(ANNOUNCED)
  expect(screen.getByRole('combobox', { name: 'Bind address' })).toHaveValue('0.0.0.0')
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')

  t.on('GET', '/config', () => jsonG1(t.defaults['/config']))
  await userEvent.click(within(screen.getByTestId('gateway-error')).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryByTestId('gateway-error')).toBeNull())
  await userEvent.click(await confirm())
  await waitFor(() => expect(t.writes('/config').map((call) => call.body)).toEqual([{ gateway: { host: '0.0.0.0' } }]))
})

it.each([SCREENS[0], SCREENS[2]])('$name: when the refresh fails while the password is asked, nothing is sent and the page says so', async ({ section, path, key, group, field }) => {
  const t = transportG1()
  const view = open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  field.change(await field.find())
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await screen.findByRole('dialog', { name: 'Confirm your password' })
  t.on('GET', path, () => jsonG1({ error: CAUSE }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: key }) })
  await waitFor(() => expect(view.client.getQueryState(key)?.status, 'instrument: the refresh failed').toBe('error'))
  await passwordR52()
  await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Confirm your password' })).toBeNull())
  await waitFor(() => expect(screen.getByTestId('settings-announcer')).toHaveTextContent(ANNOUNCED))
  expect(t.writes(path)).toEqual([])
  field.holds(field.query()!)
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
})

it('Limits: a value another tab changed meanwhile is shown after Retry and is not written back by Save', async () => {
  const t = transportG1()
  const view = open('limits')
  await userEvent.click(await screen.findByRole('button', { name: 'Context and tool results' }))
  const cap = await screen.findByRole('textbox', { name: 'MCP tool result cap' })
  const builtin = screen.getByRole('textbox', { name: 'Built-in tool result cap' })
  expect(builtin).toHaveDisplayValue('8000')
  t.on('GET', '/settings/context', () => jsonG1({ error: CAUSE }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['context-settings'] }) })
  await screen.findAllByTestId('context-load-error')
  fireEvent.change(cap, { target: { value: '22000' } })

  // Another tab stores two values: one this person did not touch, one they did.
  const elsewhere = { ...contextG1, builtin_success_cap: 9000, mcp_result_cap: 21000, model_overrides: [{ provider: 'openrouter', model: 'g1-model-c', context_window: 64000 }] }
  t.on('GET', '/settings/context', () => jsonG1(elsewhere))
  await userEvent.click(within(screen.getAllByTestId('context-load-error')[0]).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryAllByTestId('context-load-error')).toHaveLength(0))
  expect.soft(builtin).toHaveDisplayValue('9000')
  expect.soft(screen.getByDisplayValue('g1-model-c')).toBeInTheDocument()
  expect(cap, 'the typed value stays').toHaveDisplayValue('22000')
  expect.soft(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')

  t.on('PUT', '/settings/context', () => jsonG1({ ...elsewhere, mcp_result_cap: 22000 }))
  await userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(t.writes('/settings/context')).toHaveLength(1))
  expect(t.writes('/settings/context')[0].body).toEqual({ mcp_result_cap: 22000 })
})

it('Limits: typing the old value back while a Save is on its way stays an unsaved change', async () => {
  const t = transportG1()
  open('limits')
  await userEvent.click(await screen.findByRole('button', { name: 'Context and tool results' }))
  const builtin = await screen.findByRole('textbox', { name: 'Built-in tool result cap' })
  const save = () => userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
  const held = heldG1()
  t.on('PUT', '/settings/context', () => held.promise)
  fireEvent.change(builtin, { target: { value: '9000' } })
  await save()
  await waitFor(() => expect(t.writes('/settings/context')).toHaveLength(1))
  fireEvent.change(builtin, { target: { value: '8000' } })
  t.defaults['/settings/context'] = { ...contextG1, builtin_success_cap: 9000 }
  await act(async () => { held.resolve(jsonG1(t.defaults['/settings/context'])) })
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled())
  expect(builtin).toHaveDisplayValue('8000')
  expect(screen.getByTestId('settings-save-bar')).toHaveTextContent('1 unsaved change')
  t.on('PUT', '/settings/context', () => jsonG1(contextG1))
  await save()
  await waitFor(() => expect(t.writes('/settings/context').map((call) => call.body)).toEqual([{ builtin_success_cap: 9000 }, { builtin_success_cap: 8000 }]))
})
