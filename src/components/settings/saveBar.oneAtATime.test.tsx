// FR-020: Retry reads what one Save stored, and Save sends the next value.
// They never run at the same time: a late answer about value A must not say
// anything about value B, which was sent or typed after it.
// Real Settings screen; HTTP edge only.
import { expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { contextG1, heldG1, jsonG1, performanceG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const PENDING = '/config/pending-restart'
const noAnswer = () => Promise.reject<Response>(new TypeError('Failed to fetch'))
const bar = () => screen.getByTestId('settings-save-bar')
const save = () => userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
const retry = () => userEvent.click(within(bar()).getByRole('button', { name: 'Retry' }))

const gateway = (level: string) => ({
  gateway: { host: '127.0.0.1', port: 5000, hot_reload: true, log_level: level, dev_mode_bypass: false },
})
const SCREENS = [
  {
    name: 'Limits', section: 'limits', path: '/settings/context', group: 'Context and tool results',
    field: { role: 'textbox', name: 'MCP tool result cap' }, a: '22000', b: '23000',
    stored: { ...contextG1, mcp_result_cap: 22000 }, bodyA: { mcp_result_cap: 22000 }, bodyB: { mcp_result_cap: 23000 },
  },
  {
    name: 'Gateway', section: 'gateway', path: '/config', group: undefined,
    field: { role: 'combobox', name: 'Log level' }, a: 'debug', b: 'warn',
    stored: gateway('debug'), bodyA: { gateway: { log_level: 'debug' } }, bodyB: { gateway: { log_level: 'warn' } },
  },
] as const
type Screen = (typeof SCREENS)[number]

/** Saves A; the answer is lost and the old value is read back, so A may not have been saved. */
async function saveWithoutAnswer({ section, path, group, field, a }: Screen) {
  const t = transportG1()
  t.on('PUT', path, noAnswer)
  open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  const input = await screen.findByRole(field.role, { name: field.name })
  fireEvent.change(input, { target: { value: a } })
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  expect(t.writes(path)).toHaveLength(1)
  return { t, input }
}

it.each(SCREENS)('$name: while Retry reads the first value, Save sends nothing; the late answer never marks the newer value as saved', async (s) => {
  const { t, input } = await saveWithoutAnswer(s)
  // The first write arrives late. The newer value will be refused.
  t.defaults[s.path] = s.stored
  t.on('PUT', s.path, () => jsonG1({ error: 'the newer value was refused' }, 400))
  const held = heldG1()
  t.on('GET', PENDING, async () => { await held.promise; return jsonG1([]) })
  await retry()
  fireEvent.change(input, { target: { value: s.b } })
  await save()
  expect.soft(t.writes(s.path).map((call) => call.body), 'one at a time').toEqual([s.bodyA])

  await act(async () => { held.resolve(jsonG1([])) })
  await waitFor(() => expect(bar()).not.toHaveTextContent('may not have been saved'))
  expect(input).toHaveDisplayValue(s.b)
  expect.soft(bar(), 'the newer value is still a change').toHaveTextContent('1 unsaved change')

  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change could not be saved'))
  expect(screen.getByText('the newer value was refused')).toBeVisible()
  expect(t.writes(s.path).map((call) => call.body)).toEqual([s.bodyA, s.bodyB])
  expect(input).toHaveDisplayValue(s.b)
})

it('Limits: while a Save is on its way, Retry reads nothing', async () => {
  const { t, input } = await saveWithoutAnswer(SCREENS[0])
  const held = heldG1()
  t.on('PUT', '/settings/context', () => held.promise)
  fireEvent.change(input, { target: { value: '23000' } })
  await save()
  await waitFor(() => expect(t.writes('/settings/context')).toHaveLength(2))
  const reads = () => t.calls.filter((call) => call.method === 'GET' && call.path === '/settings/context').length
  const before = reads()
  await retry()
  await act(async () => { await new Promise((done) => setTimeout(done, 50)) })
  expect(reads()).toBe(before)

  t.defaults['/settings/context'] = { ...contextG1, mcp_result_cap: 23000 }
  await act(async () => { held.resolve(jsonG1({ ...contextG1, mcp_result_cap: 23000 })) })
  await waitFor(() => expect(bar()).toHaveTextContent(/Saved at \d{2}:\d{2}/))
  expect(input).toHaveDisplayValue('23000')
})

it.each([
  { name: 'Limits', section: 'limits', path: '/settings/context', group: 'Context and tool results', field: { role: 'textbox', name: 'MCP tool result cap' }, wrong: '0', right: '22000', body: { mcp_result_cap: 22000 } },
  { name: 'Protection', section: 'protection', path: '/security/rate-limits', group: undefined, field: { role: 'spinbutton', name: 'Model calls per hour' }, wrong: '-1', right: '701', body: { max_agent_llm_calls_per_hour: 701 } },
] as const)('$name: a Save that only asks to fix a value does not hold up the next Save', async ({ section, path, group, field, wrong, right, body }) => {
  const t = transportG1()
  t.on('PUT', path, () => jsonG1({ error: 'refused' }, 400))
  open(section)
  if (group) await userEvent.click(await screen.findByRole('button', { name: group }))
  const input = await screen.findByRole(field.role, { name: field.name })
  fireEvent.change(input, { target: { value: wrong } })
  const button = screen.getByRole('button', { name: 'Save changes' })
  // At once, one after the other, with nothing in between.
  fireEvent.click(button)
  fireEvent.change(input, { target: { value: right } })
  fireEvent.click(button)
  await waitFor(() => expect(t.writes(path).map((call) => call.body)).toEqual([body]))
})

const PREVIEW = '/performance/max-tool-iterations/preview'
const LOWERED = () => jsonG1({ value: 30, agents: [{ agent_id: 'agent-one', agent_name: 'Agent One', old_value: 40, new_value: 30 }] })
const question = () => screen.queryByRole('alertdialog') ?? screen.queryByRole('dialog')
/** Lowers the tool-call limit, presses Save and then Discard while Omnipus still looks for the affected agents. */
async function discardDuringPreview() {
  const t = transportG1()
  const held = heldG1()
  t.on('GET', PREVIEW, () => held.promise)
  t.on('PUT', '/performance', () => jsonG1({ ...performanceG1, goal_max_rounds: 26 }))
  open('limits')
  await userEvent.click(await screen.findByRole('button', { name: 'Agents and goals' }))
  const limit = await screen.findByRole('spinbutton', { name: 'Max tool calls per turn' })
  fireEvent.change(limit, { target: { value: '30' } })
  await save()
  await waitFor(() => expect(t.calls.filter((call) => call.path === PREVIEW)).toHaveLength(1))
  await userEvent.click(within(bar()).getByRole('button', { name: 'Discard' }))
  expect(limit).toHaveDisplayValue('40')
  return { t, held, limit }
}

it('Limits: Discard while the affected agents are being looked up ends that Save, and the next Save works at once', async () => {
  const { t, held } = await discardDuringPreview()
  fireEvent.change(screen.getByRole('spinbutton', { name: 'Tries per goal' }), { target: { value: '26' } })
  await save()
  // The first look-up is still on its way.
  await passwordR52()
  await waitFor(() => expect(t.writes('/performance').map((call) => call.body)).toEqual([{ goal_max_rounds: 26 }]))
  await waitFor(() => expect(bar()).toHaveTextContent(/Saved at \d{2}:\d{2}/))
  await act(async () => { held.resolve(LOWERED()) })
  await act(async () => { await new Promise((done) => setTimeout(done, 50)) })
  expect(question()).toBeNull()
  expect(t.writes('/performance')).toHaveLength(1)
})

it.each([
  { name: 'names agents', answer: LOWERED },
  { name: 'fails', answer: () => jsonG1({ error: 'the agents cannot be read' }, 500) },
])('Limits: a look-up that $name after Discard asks nothing, says nothing and sends nothing', async ({ answer }) => {
  const { t, held, limit } = await discardDuringPreview()
  await act(async () => { held.resolve(answer()) })
  await act(async () => { await new Promise((done) => setTimeout(done, 50)) })
  expect.soft(question()).toBeNull()
  expect.soft(screen.queryByText(/Could not check which agents/)).toBeNull()
  expect(limit).toHaveDisplayValue('40')
  expect(t.writes()).toEqual([])
})
