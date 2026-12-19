// S-09 / FR-069: real app shell, prompts and return-focus handling.
// Cancel/Close/Escape retain the actual opener; deleted opener falls back to H2.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { appG1, jsonG1, transportG1 } from '../../../tests/helpers/settings-gate-g1'
import { browserEdgesU2 } from '../../../tests/helpers/settings-u2-navigation'

const clients: Array<Awaited<ReturnType<typeof appG1>>['client']> = []
beforeEach(browserEdgesU2)
afterEach(() => {
  cleanup(); clients.splice(0).forEach(c => c.clear())
  vi.unstubAllGlobals(); vi.restoreAllMocks()
})
async function open(section: string) {
  const view = await appG1(`/settings?tab=${section}`)
  clients.push(view.client)
  return view
}
async function close(dialog: HTMLElement, how: 'Cancel' | 'Escape' | 'Close') {
  const user = userEvent.setup()
  if (how === 'Escape') await user.keyboard('{Escape}')
  else await user.click(within(dialog).getByRole('button', { name: how }))
  await waitFor(() => expect(dialog).not.toBeInTheDocument())
}

for (const how of ['Cancel', 'Escape', 'Close'] as const) {
  it(`S-09 Save password ${how}: returns to the still-present Save changes opener`, async () => {
    const t = transportG1(); await open('sandbox')
    const input = await screen.findByRole('textbox', { name: 'New allowed path' })
    fireEvent.change(input, { target: { value: '/srv/s-round/draft' } })
    await userEvent.click(screen.getByRole('button', { name: 'Add path' }))
    const opener = screen.getByRole('button', { name: 'Save changes' })
    await userEvent.click(opener)
    const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
    await close(dialog, how)
    await waitFor(() => expect(opener, 'FR-069: a connected opener wins over the section heading').toHaveFocus())
    expect(t.writes()).toEqual([])
    expect(screen.getByRole('button', { name: 'Delete path /srv/s-round/draft' })).toBeVisible()
  })

  it(`S-09 God Mode ${how}: returns to its actual toggle opener`, async () => {
    const t = transportG1(); await open('protection')
    const opener = await screen.findByTestId('god-mode-toggle')
    await waitFor(() => expect(opener).toBeEnabled())
    await userEvent.click(opener)
    // Local identity uses the shared password prompt; the custom God Mode
    // title belongs only to the platform-confirmation branch.
    const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
    await close(dialog, how)
    await waitFor(() => expect(opener, 'FR-069: cancelling God Mode restores its button').toHaveFocus())
    expect(t.writes('/gateway/god-mode')).toEqual([])
  })

  for (const action of [
    { name: 'Rotate master key', title: 'Rotate master key' },
    { name: 'Add key', title: 'Add Credential' },
  ]) {
    it(`S-09 ${action.name} ${how}: returns to the still-present opener`, async () => {
      const t = transportG1(); await open('keys')
      const opener = await screen.findByRole('button', { name: action.name })
      await userEvent.click(opener)
      const dialog = await screen.findByRole('dialog', { name: action.title })
      await close(dialog, how)
      await waitFor(() => expect(opener, 'FR-069: cancelling a key dialog returns to its opening control').toHaveFocus())
      expect(t.writes()).toEqual([])
    })
  }
}

// The destructive confirm has Cancel and Escape, but no separate Close X.
for (const how of ['Cancel', 'Escape'] as const) {
  it(`S-09 Delete key ${how}: returns to the still-present remove-key opener`, async () => {
    const t = transportG1()
    t.defaults['/credentials'] = ['S_ROUND_PLACEHOLDER_KEY']
    await open('keys')
    const opener = await screen.findByRole('button', { name: 'Remove credential S_ROUND_PLACEHOLDER_KEY' })
    await userEvent.click(opener)
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete this key?' })
    await close(dialog, how)
    await waitFor(() => expect(opener, 'FR-069: cancelling Delete returns to its remove-key button').toHaveFocus())
    expect(t.writes()).toEqual([])
  })
}

it('S-09 Delete key confirm: when the opener is removed focus moves to the Keys & secrets heading', async () => {
  const t = transportG1()
  // The wire endpoint returns key names; the real API adapter makes .key.
  t.defaults['/credentials'] = ['S_ROUND_PLACEHOLDER_KEY']
  t.on('DELETE', '/credentials/S_ROUND_PLACEHOLDER_KEY', () => {
    t.defaults['/credentials'] = []
    return new Response(null, { status: 204 })
  })
  await open('keys')
  const opener = await screen.findByRole('button', { name: 'Remove credential S_ROUND_PLACEHOLDER_KEY' })
  await userEvent.click(opener)
  const dialog = await screen.findByRole('alertdialog', { name: 'Delete this key?' })
  await userEvent.click(within(dialog).getByRole('button', { name: 'Delete key' }))
  await waitFor(() => expect(opener).not.toBeInTheDocument())
  const heading = screen.getByRole('heading', { name: 'Keys & secrets', level: 2 })
  await waitFor(() => expect(heading, 'FR-069: removed opener falls back to section H2, never BODY').toHaveFocus())
  expect(t.writes('/credentials/S_ROUND_PLACEHOLDER_KEY').map(c => [c.method, c.path])).toEqual([
    ['DELETE', '/credentials/S_ROUND_PLACEHOLDER_KEY'],
  ])
  expect(t.calls.filter(c => c.path === '/auth/reauth')).toEqual([])
})

it('S-15 F10: re-opening the audit viewer fetches the newly-written row even inside normal cache freshness', async () => {
  const t = transportG1()
  const first = { timestamp: '2026-11-29T12:00:00Z', event: 'tool_call', tool: 's-round-before', decision: 'allow' }
  const second = { timestamp: '2026-11-29T12:01:00Z', event: 'tool_call', tool: 's-round-after', decision: 'allow' }
  t.defaults['/audit-log'] = { entries: [first], chain_status: 'unknown' }
  const view = await open('protection')
  // Match the shipped application cache policy, not G1's intentionally stale
  // default. Learned from queryClient.ts; expected fetch-on-open from US-10 AS4.
  view.client.setQueryDefaults(['audit-log'], { staleTime: 30_000 })
  const opener = await screen.findByRole('button', { name: 'View Log' })
  await userEvent.click(opener)
  const dialog = await screen.findByRole('dialog', { name: /audit log/i })
  await within(dialog).findByText('s-round-before')
  await close(dialog, 'Close')
  // A real setting write between opens; transport models its new audit row.
  t.on('PUT', '/security/prompt-guard', () => {
    t.defaults['/audit-log'] = { entries: [first, second], chain_status: 'unknown' }
    return jsonG1({ saved: true, applied_level: 'high', requires_restart: false })
  })
  const { updatePromptGuardLevel } = await import('@/lib/api')
  await updatePromptGuardLevel('high')
  const readsBefore = t.calls.filter(c => c.method === 'GET' && c.path === '/audit-log').length
  expect(readsBefore, 'instrument: the first open fetched exactly once').toBe(1)
  await userEvent.click(opener)
  const reopened = await screen.findByRole('dialog', { name: /audit log/i })
  expect(reopened).toBeVisible()
  await waitFor(() => expect(t.calls.filter(c => c.method === 'GET' && c.path === '/audit-log')).toHaveLength(readsBefore + 1))
  expect(await within(reopened).findByText('s-round-after')).toBeVisible()
})
