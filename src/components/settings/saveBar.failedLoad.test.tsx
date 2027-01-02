// FR-066: a changed section whose load failed cannot be saved yet. The Save
// bar then says what to do first. It must not say that nothing needs a
// restart, and it keeps the notes of the changes that can be saved.
// Real Settings screen and real query refetches; HTTP edge only.
import { expect, it } from 'vitest'
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { contextG1, heldG1, jsonG1, performanceG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { installR52, passwordR52 } from '../../../tests/helpers/settings-r52'

const open = installR52()
const LOAD_FIRST = 'Press Retry above, then save.'
const bar = () => screen.getByTestId('settings-save-bar')
/** The bar's second line, whole: a leftover sentence next to it would show. */
const detail = () => bar().querySelector('#settings-save-bar-detail')?.textContent

it('says to press Retry first while the only changed section cannot be saved, and shows its notes again after Retry', async () => {
  const t = transportG1()
  const view = open('sandbox')
  fireEvent.click(await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' }))
  expect(detail()).toBe('1 needs a gateway restart · 1 needs your password')

  t.on('GET', '/security/sandbox-config', () => jsonG1({ error: 'the settings file is busy' }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['sandbox-config'] }) })
  const error = await screen.findByTestId('sandbox-config-error')
  expect(bar()).toHaveTextContent('1 unsaved change')
  expect(detail()).toBe(LOAD_FIRST)
  const retry = within(error).getByRole('button', { name: 'Retry' })
  expect(retry.compareDocumentPosition(bar()) & Node.DOCUMENT_POSITION_FOLLOWING, 'Retry stands above the bar').toBeTruthy()

  t.on('GET', '/security/sandbox-config', () => jsonG1(t.defaults['/security/sandbox-config']))
  await userEvent.click(retry)
  await waitFor(() => expect(screen.queryByTestId('sandbox-config-error')).toBeNull())
  expect(detail()).toBe('1 needs a gateway restart · 1 needs your password')
})

it('keeps the restart and password notes of a change that can be saved next to the new sentence', async () => {
  const t = transportG1()
  const view = open('sandbox')
  fireEvent.click(await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' }))
  const proxy = await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
  await waitFor(() => expect(proxy).toBeEnabled())
  await userEvent.click(proxy)
  expect(detail()).toBe('2 need a gateway restart · 1 needs your password')

  t.on('GET', '/security/exec-proxy-status', () => jsonG1({ error: 'the proxy status is busy' }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['exec-proxy-status'] }) })
  const error = await screen.findByTestId('exec-proxy-load-error')
  expect(within(error).getByRole('button', { name: 'Retry' })).toBeVisible()
  expect(bar()).toHaveTextContent('2 unsaved changes')
  expect(detail()).toBe(`1 needs a gateway restart · 1 needs your password · ${LOAD_FIRST}`)
})

type View = ReturnType<typeof open>
const noAnswer = () => Promise.reject<Response>(new TypeError('Failed to fetch'))
const save = () => userEvent.click(screen.getByRole('button', { name: 'Save changes' }))
const retryInBar = () => userEvent.click(within(bar()).getByRole('button', { name: 'Retry' }))
async function failRefresh(t: ReturnType<typeof transportG1>, view: View, path: string, key: readonly string[]) {
  t.on('GET', path, () => jsonG1({ error: 'the settings file is busy' }, 500))
  await act(async () => { await view.client.refetchQueries({ queryKey: key }) })
  await waitFor(() => expect(view.client.getQueryState(key)?.status, 'instrument: the refresh failed').toBe('error'))
}
async function openLimits() {
  const view = open('limits')
  await userEvent.click(await screen.findByRole('button', { name: 'Context and tool results' }))
  await userEvent.click(screen.getByRole('button', { name: 'Agents and goals' }))
  return {
    view,
    cap: await screen.findByRole('textbox', { name: 'MCP tool result cap' }),
    tries: await screen.findByRole('spinbutton', { name: 'Tries per goal' }),
  }
}
const UNCONFIRMED = 'The gateway did not confirm the save.'
// Every line the page speaks, in order. A row that expects silence waits for
// the next line and then checks that nothing was spoken before it.
function spokenLines(): string[] {
  const lines: string[] = []
  let last = ''
  new MutationObserver(() => {
    const now = screen.queryByTestId('settings-announcer')?.textContent ?? ''
    if (now && now !== last) lines.push(now)
    last = now
  }).observe(document.body, { childList: true, characterData: true, subtree: true })
  return lines
}

it('Limits: a wrong value in the group that could not be loaded does not stop the other group from saving', async () => {
  const t = transportG1()
  const { view, cap, tries } = await openLimits()
  await failRefresh(t, view, '/settings/context', ['context-settings'])
  fireEvent.change(cap, { target: { value: '0' } })
  fireEvent.change(tries, { target: { value: '26' } })
  expect.soft(detail()).toBe(`1 needs your password · ${LOAD_FIRST}`)
  t.on('PUT', '/performance', () => {
    t.defaults['/performance'] = { ...performanceG1, goal_max_rounds: 26 }
    return jsonG1(t.defaults['/performance'])
  })
  await save()
  await passwordR52()
  await waitFor(() => expect(t.writes('/performance').map((call) => call.body)).toEqual([{ goal_max_rounds: 26 }]))
  expect(t.writes('/settings/context')).toEqual([])
  // The wrong value and its own message stay.
  await waitFor(() => expect(bar()).toHaveTextContent('1 unsaved change'))
  expect(cap).toHaveDisplayValue('0')
  expect(screen.getByText('MCP tool result cap must be at least 1.')).toBeVisible()
  expect(detail()).toBe(LOAD_FIRST)

  t.on('GET', '/settings/context', () => jsonG1(contextG1))
  await userEvent.click(within(screen.getAllByTestId('context-load-error')[0]).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(detail()).toBe('Fix 1 value before saving'))
  await save()
  expect(cap).toHaveFocus()
  expect(t.writes('/settings/context')).toEqual([])
})

it('Limits: a wrong value and a group that could not be loaded are both named', async () => {
  const t = transportG1()
  const { view, cap, tries } = await openLimits()
  fireEvent.change(cap, { target: { value: '22000' } })
  await failRefresh(t, view, '/settings/context', ['context-settings'])
  fireEvent.change(tries, { target: { value: '0' } })
  expect(detail()).toBe(`Fix 1 value before saving. ${LOAD_FIRST}`)
})

it('Sandbox: an unconfirmed change that cannot be sent again says to press Retry above, not that Save changes sends it', async () => {
  const t = transportG1()
  const view = open('sandbox')
  t.on('PUT', '/security/sandbox-config', noAnswer)
  fireEvent.click(await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' }))
  await save()
  await passwordR52()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  expect(detail()).toBe(`${UNCONFIRMED} Retry checks again.`)

  await failRefresh(t, view, '/security/sandbox-config', ['sandbox-config'])
  expect(bar()).toHaveTextContent('1 change may not have been saved')
  expect.soft(detail()).toBe(`${UNCONFIRMED} Retry here checks again. ${LOAD_FIRST}`)
  t.on('GET', '/config/pending-restart', noAnswer)
  await retryInBar()
  await waitFor(() => expect(screen.getByTestId('settings-announcer')).toHaveTextContent('Still not confirmed.'))
  expect.soft(screen.getByTestId('settings-announcer')).toHaveTextContent(`Still not confirmed. ${LOAD_FIRST}`)

  t.on('GET', '/security/sandbox-config', () => jsonG1(t.defaults['/security/sandbox-config']))
  await userEvent.click(within(screen.getByTestId('sandbox-config-error')).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryByTestId('sandbox-config-error')).toBeNull())
  expect(detail()).toBe(`${UNCONFIRMED} Retry checks again.`)
})

it('Limits: an unconfirmed change in one group and a group that could not be loaded: each Retry is named', async () => {
  const t = transportG1()
  const { view, cap, tries } = await openLimits()
  fireEvent.change(cap, { target: { value: '22000' } })
  fireEvent.change(tries, { target: { value: '26' } })
  await failRefresh(t, view, '/settings/context', ['context-settings'])
  t.on('PUT', '/performance', noAnswer)
  await save()
  await passwordR52()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  expect(detail()).toBe(`${UNCONFIRMED} Retry here checks again. ${LOAD_FIRST}`)
  expect(t.writes('/settings/context')).toEqual([])
})

it('Sandbox: a refused change next to one that could not be loaded keeps the new sentence', async () => {
  const t = transportG1()
  const view = open('sandbox')
  fireEvent.click(await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' }))
  const proxy = await screen.findByRole('switch', { name: 'Enable SSRF Proxy' })
  await waitFor(() => expect(proxy).toBeEnabled())
  await userEvent.click(proxy)
  await failRefresh(t, view, '/security/sandbox-config', ['sandbox-config'])
  t.on('PUT', '/config', () => jsonG1({ error: 'the proxy cannot be used here' }, 400))
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change could not be saved'))
  expect(detail()).toBe(`The reason is shown under each setting. ${LOAD_FIRST}`)
  expect(t.writes('/security/sandbox-config')).toEqual([])
})

it('Gateway: an unconfirmed change does not promise to be sent again while the settings could not be loaded', async () => {
  const t = transportG1()
  const view = open('gateway')
  t.on('PUT', '/config', noAnswer)
  fireEvent.change(await screen.findByRole('combobox', { name: 'Log level' }), { target: { value: 'debug' } })
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  await failRefresh(t, view, '/config', ['config'])
  expect.soft(detail()).toBe(`${UNCONFIRMED} Retry checks again.`)
  t.on('GET', '/config/pending-restart', noAnswer)
  await retryInBar()
  await waitFor(() => expect(screen.getByTestId('settings-announcer')).toHaveTextContent('Still not confirmed.'))
  expect(screen.getByTestId('settings-announcer')).not.toHaveTextContent('Save changes sends it again')
})

// Protection has three reads on one bar: each part is blocked by its own.
const SANDBOX = { path: '/security/sandbox-config', key: ['sandbox-config'], error: 'auto-approve-load-error' }
const GUARD = { path: '/security/prompt-guard', key: ['prompt-guard-k'], error: 'prompt-guard-load-error' }
const RATES = { path: '/security/rate-limits', key: ['security', 'rate-limits'], error: 'rate-limits-load-error' }
const autoApprove = () => screen.findByRole('switch', { name: 'Auto-approve' })
const highLevel = () => screen.findByRole('radio', { name: /^High/ })
const modelCalls = () => screen.findByRole('spinbutton', { name: 'Model calls per hour' })
const announcer = () => screen.getByTestId('settings-announcer')
const passwordPrompt = () => screen.queryByRole('dialog', { name: 'Confirm your password' })
const KEPT = /Your changes are kept\. Press Retry to load the settings again, then save\./
async function loadAgain(t: ReturnType<typeof transportG1>, part: typeof SANDBOX) {
  t.on('GET', part.path, () => jsonG1(t.defaults[part.path]))
  await userEvent.click(within(screen.getByTestId(part.error)).getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(screen.queryByTestId(part.error)).toBeNull())
}

it.each([
  { name: 'Auto-approve', part: SANDBOX, password: true, change: async () => userEvent.click(await autoApprove()), holds: async () => expect(await autoApprove()).toBeChecked(), body: { auto_approve: true } },
  { name: 'Defense level', part: GUARD, password: false, change: async () => userEvent.click(await highLevel()), holds: async () => expect(await highLevel()).toBeChecked(), body: { level: 'high' } },
  { name: 'Model calls per hour', part: RATES, password: false, change: async () => { fireEvent.change(await modelCalls(), { target: { value: '701' } }) }, holds: async () => expect(await modelCalls()).toHaveValue(701), body: { max_agent_llm_calls_per_hour: 701 } },
])('Protection, $name: a change whose settings could not be loaded is kept and not sent, and the page says why', async ({ part, password, change, holds, body }) => {
  const t = transportG1()
  const view = open('protection')
  await change()
  await failRefresh(t, view, part.path, part.key)
  expect.soft(await screen.findByTestId(part.error)).toHaveTextContent(KEPT)
  expect.soft(bar()).toHaveTextContent('1 unsaved change')
  expect.soft(detail()).toBe(LOAD_FIRST)
  await save()
  expect.soft(passwordPrompt()).toBeNull()
  expect.soft(t.writes()).toEqual([])
  await waitFor(() => expect(announcer()).toHaveTextContent(/^Nothing was saved\. /))

  await loadAgain(t, part)
  await holds()
  t.on('PUT', part.path, () => jsonG1({ error: 'refused' }, 400))
  await save()
  if (password) await passwordR52()
  await waitFor(() => expect(t.writes().map((call) => ({ path: call.path, body: call.body })).filter((call) => call.path !== '/auth/reauth')).toEqual([{ path: part.path, body }]))
})

it('Protection: a change in a part that did load still saves, without asking for the password of the one that did not', async () => {
  const t = transportG1()
  const view = open('protection')
  await userEvent.click(await autoApprove())
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  await failRefresh(t, view, SANDBOX.path, SANDBOX.key)
  expect(detail()).toBe(LOAD_FIRST)
  t.on('PUT', RATES.path, () => {
    t.defaults[RATES.path] = { enabled: true, max_agent_llm_calls_per_hour: 701, max_agent_tool_calls_per_minute: 9 }
    return jsonG1({ saved: true, ...(t.defaults[RATES.path] as object) })
  })
  await save()
  await waitFor(() => expect(t.writes().map((call) => call.path)).toEqual([RATES.path]))
  expect(passwordPrompt()).toBeNull()
  await waitFor(() => expect(bar()).toHaveTextContent('1 unsaved change'))
  expect(detail()).toBe(LOAD_FIRST)
  await loadAgain(t, SANDBOX)
  expect(await autoApprove()).toBeChecked()
})

it('Protection: when the refresh fails while the password is asked, only the change that did load is sent', async () => {
  const t = transportG1()
  const view = open('protection')
  await userEvent.click(await autoApprove())
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  await save()
  await screen.findByRole('dialog', { name: 'Confirm your password' })
  await failRefresh(t, view, SANDBOX.path, SANDBOX.key)
  t.on('PUT', RATES.path, () => jsonG1({ error: 'refused' }, 400))
  await passwordR52()
  await waitFor(() => expect(t.writes(RATES.path)).toHaveLength(1))
  await waitFor(() => expect(bar()).toHaveTextContent('1 change could not be saved'))
  expect(t.writes(SANDBOX.path)).toEqual([])
  expect(detail()).toBe(`The reason is shown under each setting. ${LOAD_FIRST}`)
  await loadAgain(t, SANDBOX)
  expect(await autoApprove()).toBeChecked()
})

it('Protection: a wrong limit that could not be loaded does not stop the Defense level from saving', async () => {
  const t = transportG1()
  const view = open('protection')
  fireEvent.change(await modelCalls(), { target: { value: '-1' } })
  await userEvent.click(await highLevel())
  expect(detail()).toBe('Fix 1 value before saving')
  await failRefresh(t, view, RATES.path, RATES.key)
  t.on('PUT', GUARD.path, () => {
    t.defaults[GUARD.path] = { level: 'high', requires_restart: false }
    return jsonG1({ saved: true, level: 'high', requires_restart: false })
  })
  await save()
  await waitFor(() => expect(t.writes().map((call) => call.path)).toEqual([GUARD.path]))
  await waitFor(() => expect(bar()).toHaveTextContent('1 unsaved change'))
  expect(await modelCalls()).toHaveValue(-1)
})

it('Protection: an unconfirmed change that could not be loaded stays unconfirmed while another one is saved', async () => {
  const t = transportG1()
  const view = open('protection')
  await userEvent.click(await highLevel())
  t.on('PUT', GUARD.path, noAnswer)
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  await failRefresh(t, view, GUARD.path, GUARD.key)
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  t.on('PUT', RATES.path, () => {
    t.defaults[RATES.path] = { enabled: true, max_agent_llm_calls_per_hour: 701, max_agent_tool_calls_per_minute: 9 }
    return jsonG1({ saved: true, ...(t.defaults[RATES.path] as object) })
  })
  await save()
  await waitFor(() => expect(t.writes(RATES.path)).toHaveLength(1))
  await waitFor(() => expect(view.client.isFetching()).toBe(0))
  expect(t.writes(GUARD.path), 'not sent a second time').toHaveLength(1)
  expect(bar()).toHaveTextContent('1 change may not have been saved')
  expect(detail()).toBe(`${UNCONFIRMED} Retry here checks again. ${LOAD_FIRST}`)

  // The bar's own Retry still finds out what was stored.
  t.on('GET', GUARD.path, () => jsonG1({ level: 'high', requires_restart: false }))
  await retryInBar()
  await waitFor(() => expect(bar()).not.toHaveTextContent('may not have been saved'))
  expect(t.writes(GUARD.path)).toHaveLength(1)
})

it.each(['Retry', 'Discard'])('Protection: when a part cannot be loaded any more while an earlier write is on its way, its change is not sent; then %s', async (then) => {
  const t = transportG1()
  const view = open('protection')
  const lines = spokenLines()
  await userEvent.click(await highLevel())
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  const held = heldG1()
  t.on('PUT', GUARD.path, () => held.promise)
  t.on('PUT', RATES.path, () => jsonG1({ error: 'refused' }, 400))
  await save()
  await waitFor(() => expect(t.writes().map((call) => call.path)).toEqual([GUARD.path]))
  await failRefresh(t, view, RATES.path, RATES.key)
  t.defaults[GUARD.path] = { level: 'high', requires_restart: false }
  await act(async () => { held.resolve(jsonG1({ saved: true, level: 'high', requires_restart: false })) })
  await waitFor(() => expect(bar()).not.toHaveTextContent('2 unsaved changes'))
  await waitFor(() => expect(view.client.isFetching()).toBe(0))
  expect.soft(t.writes(RATES.path)).toEqual([])
  expect.soft(bar(), 'not refused, not unconfirmed: just not sent').toHaveTextContent('1 unsaved change')
  expect(detail()).toBe(LOAD_FIRST)
  expect(await modelCalls()).toHaveValue(701)

  if (then === 'Discard') {
    await userEvent.click(within(bar()).getByRole('button', { name: 'Discard' }))
    await waitFor(() => expect(screen.queryByTestId('settings-save-bar'), 'closed, without a time').toBeNull())
    expect(t.writes(RATES.path)).toEqual([])
    return
  }
  await loadAgain(t, RATES)
  t.on('PUT', RATES.path, () => {
    t.defaults[RATES.path] = { ...(t.defaults[RATES.path] as object), max_agent_llm_calls_per_hour: 701 }
    return jsonG1({ saved: true, ...(t.defaults[RATES.path] as object) })
  })
  await save()
  await waitFor(() => expect(t.writes(RATES.path).map((call) => call.body)).toEqual([{ max_agent_llm_calls_per_hour: 701 }]))
  await waitFor(() => expect(announcer()).toHaveTextContent('Changes saved.'))
  expect(lines, 'not spoken after the first Save: one change was not sent').toEqual(['Changes saved.'])
})

it('Protection: an earlier unconfirmed change stays, with its Retry, when its settings load again while another change is being saved', async () => {
  const t = transportG1()
  const view = open('protection')
  const lines = spokenLines()
  await userEvent.click(await highLevel())
  t.on('PUT', GUARD.path, noAnswer)
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  await failRefresh(t, view, GUARD.path, GUARD.key)
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  const held = heldG1()
  t.on('PUT', RATES.path, () => held.promise)
  await save()
  await waitFor(() => expect(t.writes(RATES.path)).toHaveLength(1))
  // The old level is read again: the first write may still be running.
  await loadAgain(t, GUARD)
  t.defaults[RATES.path] = { enabled: true, max_agent_llm_calls_per_hour: 701, max_agent_tool_calls_per_minute: 9 }
  await act(async () => { held.resolve(jsonG1({ saved: true, ...(t.defaults[RATES.path] as object) })) })
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled())
  await waitFor(() => expect(view.client.isFetching()).toBe(0))
  expect.soft(bar()).toHaveTextContent('1 change may not have been saved')
  expect.soft(detail()).toBe(`${UNCONFIRMED} Retry checks again.`)
  expect(await highLevel()).toBeChecked()

  t.on('GET', GUARD.path, () => jsonG1({ level: 'high', requires_restart: false }))
  await retryInBar()
  await waitFor(() => expect(bar()).not.toHaveTextContent('may not have been saved'))
  await waitFor(() => expect(announcer()).toHaveTextContent('Changes saved.'))
  expect(lines, 'not spoken while one change was unconfirmed').toEqual(['Changes saved.'])
  expect(t.writes(GUARD.path), 'never sent a second time').toHaveLength(1)
})

it('Limits: saving one group does not say that the changes are saved while the other one is unconfirmed', async () => {
  const t = transportG1()
  const { view, cap, tries } = await openLimits()
  const lines = spokenLines()
  t.on('PUT', '/settings/context', noAnswer)
  fireEvent.change(cap, { target: { value: '22000' } })
  await save()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  await failRefresh(t, view, '/settings/context', ['context-settings'])
  fireEvent.change(tries, { target: { value: '26' } })
  t.on('PUT', '/performance', () => {
    t.defaults['/performance'] = { ...performanceG1, goal_max_rounds: 26 }
    return jsonG1(t.defaults['/performance'])
  })
  await save()
  await passwordR52()
  await waitFor(() => expect(t.writes('/performance')).toHaveLength(1))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled())
  await waitFor(() => expect(view.client.isFetching()).toBe(0))
  expect(bar()).toHaveTextContent('1 change may not have been saved')
  expect(t.writes('/settings/context')).toHaveLength(1)
  await retryInBar()
  await waitFor(() => expect(announcer()).toHaveTextContent('Still not confirmed.'))
  expect(lines, 'not spoken while the other group is unconfirmed').toEqual([`Still not confirmed. ${LOAD_FIRST}`])
})

it.each([
  { name: 'Sandbox', section: 'sandbox', part: { ...SANDBOX, error: 'sandbox-config-error' }, change: async () => { fireEvent.click(await screen.findByRole('radio', { name: 'Sandbox mode: Permissive' })) }, password: true },
  { name: 'Protection', section: 'protection', part: GUARD, change: async () => userEvent.click(await highLevel()), password: false },
] as const)('$name: when the settings load again while the bar checks, the spoken line no longer says to press Retry above', async ({ section, part, change, password }) => {
  const t = transportG1()
  const view = open(section)
  t.on('PUT', part.path, noAnswer)
  await change()
  await save()
  if (password) await passwordR52()
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))
  await failRefresh(t, view, part.path, part.key)
  const held = heldG1()
  t.on('GET', '/config/pending-restart', () => held.promise)
  await retryInBar()
  await loadAgain(t, part)
  await act(async () => { held.resolve(jsonG1({ error: 'the list cannot be read' }, 500)) })
  await waitFor(() => expect(announcer()).toHaveTextContent('Still not confirmed.'))
  expect.soft(announcer()).toHaveTextContent(/^Still not confirmed\.$/)
  expect(announcer()).not.toHaveTextContent(LOAD_FIRST)
})

it('Protection: when Retry confirms one change and another was left out, the page does not say that the changes are saved', async () => {
  const t = transportG1()
  const view = open('protection')
  const lines = spokenLines()
  await userEvent.click(await highLevel())
  fireEvent.change(await modelCalls(), { target: { value: '701' } })
  const held = heldG1()
  t.on('PUT', GUARD.path, async () => { await held.promise; throw new TypeError('Failed to fetch') })
  await save()
  await waitFor(() => expect(t.writes().map((call) => call.path)).toEqual([GUARD.path]))
  await failRefresh(t, view, RATES.path, RATES.key)
  await act(async () => { held.resolve(jsonG1({})) })
  await waitFor(() => expect(bar()).toHaveTextContent('1 change may not have been saved'))

  t.on('GET', GUARD.path, () => jsonG1({ level: 'high', requires_restart: false }))
  await retryInBar()
  await waitFor(() => expect(bar()).toHaveTextContent('1 unsaved change'))
  expect(await modelCalls()).toHaveValue(701)
  expect(t.writes(RATES.path)).toEqual([])

  await loadAgain(t, RATES)
  t.on('PUT', RATES.path, () => {
    t.defaults[RATES.path] = { ...(t.defaults[RATES.path] as object), max_agent_llm_calls_per_hour: 701 }
    return jsonG1({ saved: true, ...(t.defaults[RATES.path] as object) })
  })
  await save()
  await waitFor(() => expect(announcer()).toHaveTextContent('Changes saved.'))
  expect(lines, 'not spoken when Retry confirmed only one of the two').toEqual(['Changes saved.'])
})

it('Limits: saving one group does not say that the changes are saved while a change in the other one could not be loaded', async () => {
  const t = transportG1()
  const { view, cap, tries } = await openLimits()
  const lines = spokenLines()
  fireEvent.change(cap, { target: { value: '22000' } })
  await failRefresh(t, view, '/settings/context', ['context-settings'])
  fireEvent.change(tries, { target: { value: '26' } })
  t.on('PUT', '/performance', () => {
    t.defaults['/performance'] = { ...performanceG1, goal_max_rounds: 26 }
    return jsonG1(t.defaults['/performance'])
  })
  await save()
  await passwordR52()
  await waitFor(() => expect(bar()).toHaveTextContent('1 unsaved change'))
  expect(cap).toHaveDisplayValue('22000')

  t.on('GET', '/settings/context', () => jsonG1(t.defaults['/settings/context']))
  await act(async () => { await view.client.refetchQueries({ queryKey: ['context-settings'] }) })
  t.on('PUT', '/settings/context', () => {
    t.defaults['/settings/context'] = { ...contextG1, mcp_result_cap: 22000 }
    return jsonG1(t.defaults['/settings/context'])
  })
  await save()
  await waitFor(() => expect(announcer()).toHaveTextContent('Changes saved.'))
  expect(lines, 'not spoken after the first Save: a change was left').toEqual(['Changes saved.'])
})
