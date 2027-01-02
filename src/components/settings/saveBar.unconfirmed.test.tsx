// FR-020: "not saved" needs the gateway's own answer. A status 500 is that
// answer, with or without a body. A 502, 503 or 504, or no answer at all, is
// not: the write may still be running, so reading the old value back proves
// nothing. Then the bar says "may not have been saved" and offers Retry, and
// Retry keeps to what the Save itself was answered.
// Real Settings screen; HTTP edge only.
import { expect, it } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
type Transport = ReturnType<typeof transportG1>
const PENDING = '/config/pending-restart'
const NOT_SAVED = /(This change was|These changes were) not saved/
const noAnswer = () => Promise.reject<Response>(new TypeError('Failed to fetch'))
const bar = () => screen.getByTestId('settings-save-bar')
const save = () => userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
// The restart notice above the section has a Retry of its own.
const retryButton = () => within(bar()).queryByRole('button', { name: 'Retry' })
const retry = () => userEvent.click(retryButton()!)
const readsOf = (t: Transport, path: string) => t.calls.filter((call) => call.method === 'GET' && call.path === path).length

async function expectUnconfirmed() {
  await waitFor(() => expect(bar()).toHaveTextContent(/may not have been saved|could not be saved/))
  expect(bar()).toHaveTextContent('1 change may not have been saved')
  expect(retryButton()).toBeEnabled()
}

const chooseOpen = async () => userEvent.click(await screen.findByRole('radio', { name: 'Filesystem model: Open' }))
const openModelChosen = () => expect(screen.getByRole('radio', { name: 'Filesystem model: Open' })).toBeChecked()
const withSandboxModel = (t: Transport) => {
  t.defaults['/security/sandbox-config'] = { ...(t.defaults['/security/sandbox-config'] as object), filesystem_model: 'confined' }
}

it.each([
  {
    name: 'Limits, MCP tool result cap', section: 'limits', path: '/settings/context', group: 'Context and tool results',
    field: { role: 'textbox', name: 'MCP tool result cap' }, value: '22000',
  },
  { name: 'Gateway, Log level', section: 'gateway', path: '/config', group: undefined, field: { role: 'combobox', name: 'Log level' }, value: 'debug' },
  {
    name: 'Data & retention, chat history', section: 'data', path: '/settings/retention', group: undefined,
    field: { role: 'spinbutton', name: 'Keep chat history for' }, value: '30',
  },
] as const)('$name: no answer and the old value read back is "may not have been saved"', async ({ section, path, group, field, value }) => {
  const t = transportG1()
  t.on('PUT', path, noAnswer)
  open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  fireEvent.change(await screen.findByRole(field.role, { name: field.name }), { target: { value } })
  const reads = readsOf(t, path)
  await save()
  await expectUnconfirmed()
  expect(readsOf(t, path), 'instrument: the stored value was read back').toBeGreaterThan(reads)
  expect(screen.queryByText(NOT_SAVED)).toBeNull()
  expect(screen.getByRole(field.role, { name: field.name })).toHaveDisplayValue(value)
  expect(bar()).not.toHaveTextContent('Saved at')
})

it('Protection, two writes in one Save: the one the gateway answered is not saved, the lost one may not have been saved', async () => {
  const t = transportG1()
  t.on('PUT', '/security/rate-limits', () => jsonG1({ error: 'could not save config' }, 500))
  t.on('PUT', '/security/prompt-guard', noAnswer)
  open('protection')
  fireEvent.change(await screen.findByRole('spinbutton', { name: 'Model calls per hour' }), { target: { value: '701' } })
  await userEvent.click(await screen.findByRole('radio', { name: /^High/ }))
  expect(bar()).toHaveTextContent('2 unsaved changes')
  await save()
  await expectUnconfirmed()
  expect(t.writes('/security/rate-limits')).toHaveLength(1)
  expect(t.writes('/security/prompt-guard')).toHaveLength(1)
  // One line only: the rate limit's own.
  expect(screen.getAllByText('This change was not saved. Save it again.')).toHaveLength(1)
  const limit = screen.getByRole('spinbutton', { name: 'Model calls per hour' })
  expect(limit).toHaveAccessibleDescription(expect.stringContaining('This change was not saved. Save it again.'))
})

it('Performance: no answer and nothing readable, then Retry reads the old value: still "may not have been saved"', async () => {
  const t = transportG1()
  t.on('PUT', '/performance', noAnswer)
  open('limits')
  await userEvent.click(await screen.findByRole('button', { name: 'Agents and goals' }))
  fireEvent.change(await screen.findByRole('spinbutton', { name: 'Tries per goal' }), { target: { value: '26' } })
  t.on('GET', PENDING, noAnswer)
  await save()
  await passwordR52()
  await expectUnconfirmed()
  t.on('GET', PENDING, () => jsonG1([]))
  const reads = readsOf(t, '/performance')
  await retry()
  await waitFor(() => expect(readsOf(t, '/performance'), 'instrument: Retry read the stored value').toBeGreaterThan(reads))
  // Retry has ended: it either says "not saved" or announces that nothing is known.
  await waitFor(() => expect(screen.queryByText(NOT_SAVED) ?? screen.getByTestId('settings-announcer').textContent).toBeTruthy())
  await expectUnconfirmed()
  expect(screen.queryByText(NOT_SAVED)).toBeNull()
  expect(screen.getByRole('spinbutton', { name: 'Tries per goal' })).toHaveValue(26)
  expect(t.writes('/performance'), 'Retry only reads').toHaveLength(1)
})

it.each([
  ['an HTML page', '<html>Internal Server Error</html>'],
  ['an empty body', ''],
])('Sandbox: a status 500 with %s is the gateway\'s answer, so the change was not saved', async (_what, body) => {
  const t = transportG1()
  withSandboxModel(t)
  t.on('PUT', '/security/sandbox-config', () => new Response(body, { status: 500 }))
  open('sandbox')
  await chooseOpen()
  await save()
  await passwordR52()
  expect(await screen.findByText('These changes were not saved. Save them again.')).toBeVisible()
  expect(bar()).toHaveTextContent('1 change could not be saved')
  expect(retryButton()).toBeNull()
  openModelChosen()
})

it('Sandbox: the gateway answered 500 but nothing was readable; Retry then reads the old value: not saved', async () => {
  const t = transportG1()
  withSandboxModel(t)
  t.on('PUT', '/security/sandbox-config', () => jsonG1({ error: 'could not save config' }, 500))
  open('sandbox')
  await chooseOpen()
  t.on('GET', PENDING, noAnswer)
  await save()
  await passwordR52()
  await expectUnconfirmed()
  t.on('GET', PENDING, () => jsonG1([]))
  await retry()
  expect(await screen.findByText('These changes were not saved. Save them again.')).toBeVisible()
  expect(bar()).toHaveTextContent('1 change could not be saved')
  openModelChosen()
})

it.each([
  { name: 'Limits', section: 'limits', path: '/settings/context', group: 'Context and tool results', field: { role: 'textbox', name: 'MCP tool result cap' }, value: '22000' },
  { name: 'Gateway', section: 'gateway', path: '/config', group: undefined, field: { role: 'combobox', name: 'Log level' }, value: 'debug' },
] as const)('$name: the bar says what Retry does, and an unsuccessful Retry is announced', async ({ section, path, group, field, value }) => {
  const t = transportG1()
  t.on('PUT', path, noAnswer)
  open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  fireEvent.change(await screen.findByRole(field.role, { name: field.name }), { target: { value } })
  t.on('GET', PENDING, noAnswer)
  await save()
  await expectUnconfirmed()
  expect.soft(screen.getByText('The gateway did not confirm the save. Retry checks again.')).toBeVisible()
  await retry()
  await waitFor(() => expect(screen.getByTestId('settings-announcer')).toHaveTextContent(/^Still not confirmed\.$/))
  await expectUnconfirmed()
  expect(screen.getByRole(field.role, { name: field.name }), 'the change stays on the page').toHaveDisplayValue(value)
})

it.each([
  { what: 'the gateway answered 500', reply: () => jsonG1({ error: 'could not save config' }, 500), notSaved: true },
  { what: 'no answer came', reply: noAnswer, notSaved: false },
])('Protection: $what and the first read-back fails; Retry then reads the old value and keeps to that', async ({ reply, notSaved }) => {
  const t = transportG1()
  t.on('PUT', '/security/rate-limits', reply)
  open('protection')
  const limit = await screen.findByRole('spinbutton', { name: 'Model calls per hour' })
  fireEvent.change(limit, { target: { value: '701' } })
  t.on('GET', PENDING, noAnswer)
  await save()
  await expectUnconfirmed()
  t.on('GET', PENDING, () => jsonG1([]))
  const reads = readsOf(t, '/security/rate-limits')
  await retry()
  await waitFor(() => expect(readsOf(t, '/security/rate-limits'), 'instrument: Retry read the stored value').toBeGreaterThan(reads))
  if (notSaved) {
    await waitFor(() => expect(bar()).toHaveTextContent('1 change could not be saved'))
    expect(limit).toHaveAccessibleDescription(expect.stringContaining('This change was not saved. Save it again.'))
    expect(retryButton()).toBeNull()
  } else {
    await waitFor(() => expect(screen.getByTestId('settings-announcer')).toHaveTextContent('Still not confirmed.'))
    await expectUnconfirmed()
    expect(screen.queryByText(NOT_SAVED)).toBeNull()
  }
  expect(limit).toHaveValue(701)
  expect(t.writes('/security/rate-limits'), 'Retry only reads').toHaveLength(1)
})
