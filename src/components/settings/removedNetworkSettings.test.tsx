import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useUiStore } from '@/store/ui'
import { appG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'

const removedLabel = 'Network proxy for shell commands'
const views: Array<Awaited<ReturnType<typeof appG1>>> = []

beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup()
  views.splice(0).forEach(({ client, router }) => { client.clear(); router.history.destroy() })
  const ui = useUiStore.getState()
  ui.toasts.forEach(toast => ui.removeToast(toast.id))
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

async function openSandboxSettings() {
  const transport = transportG1()
  // Answer the old request on the baseline, so a rendered old card is not
  // hidden by a missing fixture response. The updated screen must not read it.
  transport.defaults['/security/exec-proxy-status'] = { enabled: false, running: false }
  transport.defaults['/security/sandbox-config'] = {
    ...(transport.defaults['/security/sandbox-config'] as object), workspace_path_guard: false,
  }
  views.push(await appG1('/settings?tab=sandbox'))
  await screen.findByRole('heading', { name: 'Sandbox & network', level: 2 })
  return transport
}

it('Settings omits the shell network proxy row and card but keeps neighboring Sandbox controls', async () => {
  const transport = await openSandboxSettings()
  expect(await screen.findByRole('radiogroup', { name: 'Sandbox mode' })).toBeVisible()
  expect(await screen.findByRole('radiogroup', { name: 'Filesystem model' })).toBeVisible()
  expect(await screen.findByRole('radiogroup', { name: 'Shell workspace limit' })).toBeVisible()

  expect.soft(screen.queryAllByText(removedLabel, { exact: true }), 'removed settings row').toHaveLength(0)
  expect.soft(screen.queryAllByText('Bash HTTP Proxy', { exact: true }), 'removed proxy card').toHaveLength(0)
  expect.soft(screen.queryAllByRole('switch', { name: 'Enable SSRF Proxy', hidden: true }), 'removed proxy switch').toHaveLength(0)
  expect(transport.calls.filter(call => call.path === '/security/exec-proxy-status'), 'removed card must not read proxy status').toEqual([])
})

it('Settings search does not find the shell network proxy but still finds Shell workspace limit', async () => {
  await openSandboxSettings()
  const search = await screen.findByRole('searchbox', { name: 'Search settings' })
  await userEvent.type(search, 'Shell workspace limit')
  const results = await screen.findByTestId('settings-search-results')
  const link = within(results).getByRole('link', { name: /^Shell workspace limit\s*Sandbox & network$/ })
  expect(link).toBeVisible()

  await userEvent.clear(search)
  await userEvent.type(search, removedLabel)
  expect(screen.getByTestId('settings-search-count')).toHaveTextContent(/^0 results$/)
  expect(screen.queryByTestId('settings-search-results')).not.toBeInTheDocument()
})
