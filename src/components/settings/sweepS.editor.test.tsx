// S-15 F2: opening/closing the real shared Omnipus editor with no edit must
// not invent unsaved data loss. The network is the only substituted boundary.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'
import { OMNIPUS } from '../../../tests/omnipus-l1-ui-red/fixtures'
import { useUiStore } from '@/store/ui'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
beforeEach(() => {
  browserEdgesU2()
  useUiStore.setState({ editAgentId:null, editAgentWorkspaceId:null, toasts:[] })
})
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  useUiStore.setState({ editAgentId:null, editAgentWorkspaceId:null, toasts:[] })
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})

it('S-15 F2: closing pristine Omnipus editor never claims Your last change was not saved', async () => {
  const t = transportG1()
  const agent = { ...OMNIPUS, editable_fields:[{ name:'model', editable:true }, { name:'provider', editable:true }] }
  t.defaults['/agents'] = [agent]
  t.on('GET', '/agents/omnipus', () => jsonG1(agent))
  t.on('GET', '/skills', () => jsonG1([]))
  t.on('GET', '/activity', () => jsonG1({ events:[] }))
  const view = await appG1('/settings?tab=system-agents'); clients.push(view.client)
  const opener = await screen.findByRole('button', { name:'Edit Omnipus' })
  await userEvent.click(opener)
  const editor = await screen.findByRole('dialog', { name:/Omnipus/i })
  await waitFor(() => expect(view.client.getQueryState(['agent', 'omnipus'])?.status).toBe('success'))
  expect(within(editor).getByRole('button', { name:'Close' })).toBeEnabled()
  expect(t.writes('/agents/omnipus'), 'instrument: no edit or automatic write preceded Close').toEqual([])
  await userEvent.click(within(editor).getByRole('button', { name:'Close' }))
  await waitFor(() => expect(editor).not.toBeInTheDocument())
  expect(t.writes('/agents/omnipus'), 'F2: opening and closing a pristine form is not a change').toEqual([])
  expect(useUiStore.getState().toasts.filter(toast => /Your last change was not saved/.test(toast.message)),
    'F2: no false lost-edit warning without an edit').toEqual([])
  expect(screen.queryByText(/Your last change was not saved/)).toBeNull()
})
