// S-15 U10-F5/F6: FR-015a server refusal has one owner and expires with its entry.
// Real shell/Save/password/editor path; no error-state or outcome-handler mocks.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'

const SAVED = '/srv/s-round/saved'
const NEW = '/srv/s-round/refused'
const VALID = '/srv/s-round/valid'
const CAUSE = 'The selected folder is reserved for document preview programs.'
const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})
async function add(value: string) {
  const input = screen.getByRole('textbox', { name:'New allowed path' })
  fireEvent.change(input, { target:{ value } })
  await userEvent.click(screen.getByRole('button', { name:'Add path' }))
  expect(screen.getByRole('button', { name:`Delete path ${value}` })).toBeVisible()
}
async function refused(which: 'new' | 'saved') {
  const t = transportG1()
  t.defaults['/security/sandbox-config'] = { ...(t.defaults['/security/sandbox-config'] as object), allowed_paths:[SAVED] }
  t.on('PUT', '/security/sandbox-config', () => jsonG1({ error:`allowed_paths[${which === 'new' ? 1 : 0}]: ${CAUSE}` }, 400))
  const view = await appG1('/settings?tab=sandbox'); clients.push(view.client)
  await screen.findByRole('button', { name:`Delete path ${SAVED}` })
  await add(which === 'new' ? NEW : VALID)
  await userEvent.click(screen.getByRole('button', { name:'Save changes' }))
  const prompt = await screen.findByRole('dialog', { name:'Confirm your password' })
  fireEvent.change(within(prompt).getByLabelText('Password'), { target:{ value:'s-round-synthetic-consent' } })
  await userEvent.click(within(prompt).getByRole('button', { name:'Confirm' }))
  await screen.findAllByText(CAUSE, { exact:false })
  expect(t.writes('/security/sandbox-config').map(call => call.body)).toEqual([
    { allowed_paths:[SAVED, which === 'new' ? NEW : VALID] },
  ])
  return t
}

for (const which of ['new', 'saved'] as const) {
  it(`S-15 U10-F5 ${which}: the refused entry reason is rendered once, not repeated at configuration scope`, async () => {
    await refused(which)
    expect(screen.getAllByText(CAUSE, { exact:false }), 'U10-F5: one inline owner, no duplicate block error announcing the same refusal').toHaveLength(1)
    const announcements = screen.getAllByRole('alert').filter(alert => alert.textContent?.includes(CAUSE))
    expect(announcements, 'U10-F5: at most one live alert owns this server reason').toHaveLength(1)
  })
}

it('S-15 U10-F6 clear: clearing the recovered Add input removes the now-stale refusal everywhere', async () => {
  const t = await refused('new')
  const input = screen.getByRole('textbox', { name:'New allowed path' })
  expect(input, 'instrument: actual refused new draft recovered to its input').toHaveValue(NEW)
  fireEvent.change(input, { target:{ value:'' } })
  await waitFor(() => expect(screen.queryByTestId('settings-save-bar')).toBeNull())
  expect(screen.queryAllByText(CAUSE, { exact:false }), 'U10-F6: no block alert after its recovered draft was cleared').toEqual([])
  expect(t.writes('/security/sandbox-config')).toHaveLength(1)
})

it('S-15 U10-F6 delete: deleting the refused saved row clears its stale refusal without Save or Discard', async () => {
  const t = await refused('saved')
  await userEvent.click(screen.getByRole('button', { name:`Delete path ${SAVED}` }))
  expect(screen.queryByRole('button', { name:`Delete path ${SAVED}` })).toBeNull()
  expect(screen.getByRole('button', { name:`Delete path ${VALID}` })).toBeVisible()
  expect(screen.queryAllByText(CAUSE, { exact:false }), 'U10-F6: deleting the error owner removes every stale copy of its reason').toEqual([])
  expect(t.writes('/security/sandbox-config')).toHaveLength(1)
})
