// The "@" list comes from the last team that could be read. When returning to
// the tab cannot read the team again, the list stays usable but says that it
// may be out of date, and Retry reads it again without closing the list.
// Only the requests are replaced: the hooks, the queries and the menu are real.
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import type { ComposerRuntime } from '@assistant-ui/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

const { readAgents, readTeams } = vi.hoisted(() => ({ readAgents: vi.fn(), readTeams: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: readAgents,
  fetchWorkspaces: readTeams,
  fetchCommands: vi.fn(async () => []),
  fetchSkills: vi.fn(async () => []),
}))

import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useAgentsCrossTabRefresh } from '@/hooks/useAgentsCrossTabRefresh'
import { useSlashMenu } from '@/hooks/useSlashMenu'
import { queryClient } from '@/lib/queryClient'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { makeAgent } from '@/test/factories'
import { ComposerMenu } from './ComposerMenu'

const WARNING = 'Could not refresh the team. This list may be out of date.'
const team = (...members: string[]) => [{ id: 'ws-1', name: 'Test Workspace', core_team: members }]
const runtime = {
  getState: () => ({ text: '@' }), setText: vi.fn(), subscribe: () => () => {},
} as unknown as ComposerRuntime

function Composer() {
  useAgentsCrossTabRefresh()
  const menu = useSlashMenu({
    isStreaming: false, isReplaying: false, inputEnabled: true, composerRuntime: runtime,
    appendMessage: vi.fn(), cancelIfStreaming: vi.fn(), sendRedirectFrame: vi.fn(), activateStop: vi.fn(),
  })
  const open = menu.shouldShowSlash && menu.slashOpen
  return (
    <>
      <ComposerMenu slashMenu={menu} menuIsRendered={open} clampedSlashHighlight={0} footerCopy={null}
        focusChatInput={() => screen.getByLabelText('Message').focus()} />
      {/* The message field's place in the page's tab order, with another control after it. */}
      <Textarea aria-label="Message" tabIndex={2} onChange={(event) => menu.onInputChange(event.target.value)} onBlur={menu.onInputBlur} />
      <Button>Another control</Button>
    </>
  )
}

const offered = () => screen.queryAllByTestId('agent-mention-item').map((row) => row.textContent)
const returnToTab = () => act(() => { window.dispatchEvent(new Event('focus')) })

async function openMentionList(text = '@') {
  render(<QueryClientProvider client={queryClient}><Composer /></QueryClientProvider>)
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
  const input = screen.getByLabelText('Message')
  act(() => input.focus())
  fireEvent.change(input, { target: { value: text } })
  return input
}

const defaults = queryClient.getDefaultOptions()
beforeEach(() => {
  queryClient.clear()
  queryClient.setDefaultOptions({ ...defaults, queries: { ...defaults.queries, retry: false } })
  readAgents.mockReset().mockResolvedValue([
    makeAgent({ id: 'mia', name: 'Mia', description: '' }), makeAgent({ id: 'jim', name: 'Jim', description: '' }),
  ])
  readTeams.mockReset().mockResolvedValue(team('mia'))
  act(() => {
    useSessionStore.setState({ activeAgentId: null, activeSessionId: null })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
  })
})
afterEach(() => {
  cleanup()
  queryClient.clear()
  queryClient.setDefaultOptions(defaults)
})

it('says that the "@" list may be out of date when the team could not be read again, and Retry replaces it', async () => {
  const input = await openMentionList()
  expect(offered()).toEqual(['@Mia'])
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()

  readTeams.mockRejectedValue(new TypeError('Failed to fetch'))
  returnToTab()
  expect(await screen.findByRole('alert'), 'a screen reader announces it at once').toHaveTextContent(WARNING)
  expect(input, 'it appears without taking the focus').toHaveFocus()
  expect(offered(), 'the last known members stay available').toEqual(['@Mia'])
  expect(screen.getByRole('listbox')).not.toContainElement(screen.getByRole('alert'))

  readTeams.mockResolvedValue(team('mia', 'jim'))
  const retry = screen.getByRole('button', { name: 'Retry' })
  expect(fireEvent.mouseDown(retry), 'pressing Retry leaves the text field focused').toBe(false)
  fireEvent.click(retry)
  await waitFor(() => expect(offered()).toEqual(['@Jim', '@Mia']))
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(input).toHaveFocus()
})

it('keeps the list open while Retry has the keyboard focus, and closes it once the focus leaves', async () => {
  const input = await openMentionList()
  readTeams.mockRejectedValue(new TypeError('Failed to fetch'))
  returnToTab()
  const retry = await screen.findByRole('button', { name: 'Retry' })
  act(() => retry.focus())
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 250)) })
  expect(offered()).toEqual(['@Mia'])
  act(() => retry.blur())
  await waitFor(() => expect(offered()).toEqual([]))
  expect(input).not.toHaveFocus()
})

it('reaches Retry with one Shift+Tab from the message field and reads the team again', async () => {
  const input = await openMentionList()
  readTeams.mockRejectedValue(new TypeError('Failed to fetch'))
  returnToTab()
  const retry = await screen.findByRole('button', { name: 'Retry' })
  const user = userEvent.setup()
  await user.tab({ shift: true })
  expect(retry).toHaveFocus()

  readTeams.mockResolvedValue(team('mia', 'jim'))
  await user.keyboard('{Enter}')
  await waitFor(() => expect(offered()).toEqual(['@Jim', '@Mia']))
  expect(input).toHaveFocus()
})

it('does not mention the team in the "/" list', async () => {
  await openMentionList('/')
  readTeams.mockRejectedValue(new TypeError('Failed to fetch'))
  returnToTab()
  await waitFor(() => expect(queryClient.getQueryState(['workspaces', { status: 'active' }])?.status).toBe('error'))
  expect(screen.getByRole('listbox')).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})
