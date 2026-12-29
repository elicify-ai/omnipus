// Deleting an agent changes the agents list and the teams it was on, also when
// only a part of the delete was done. Both lists are read again, once each.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  deleteAgent: vi.fn(),
}))

import { deleteAgent } from '@/lib/api'
import { ConfigurationSaveError } from '@/lib/api/configuration'
import { useUiStore } from '@/store/ui'
import { DeleteAgentControl } from './DeleteAgentControl'

let reads: { agents: number; teams: number }

function OpenLists() {
  useQuery({ queryKey: ['agents'], queryFn: () => { reads.agents += 1; return [] } })
  useQuery({ queryKey: ['workspaces', { status: 'active' }], queryFn: () => { reads.teams += 1; return [] } })
  return null
}

beforeEach(() => {
  reads = { agents: 0, teams: 0 }
  useUiStore.setState({ toasts: [] })
})

afterEach(() => {
  cleanup()
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
})

describe('DeleteAgentControl: lists after a delete', () => {
  it.each([
    ['done', 'Agent deleted', () => Promise.resolve()],
    ['saved but not active', 'Delete incomplete', () => Promise.reject(new ConfigurationSaveError({ persistence_status: 'complete' } as never))],
    ['partly done', 'Partly deleted', () => Promise.reject(new ConfigurationSaveError({ persistence_status: 'partial' } as never))],
  ])('a delete that is %s reads agents and teams once more', async (_name, message, answer) => {
    vi.mocked(deleteAgent).mockImplementation(answer as never)
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { staleTime: 30_000, retry: false } } })}>
        <OpenLists />
        <DeleteAgentControl agentId="a1" agentName="Writer" revision="r1" />
      </QueryClientProvider>,
    )
    await waitFor(() => expect(reads).toEqual({ agents: 1, teams: 1 }))
    await user.click(screen.getByTestId('delete-agent-button'))
    for (let step = 0; step < 2; step++) {
      const dialog = await screen.findByRole('alertdialog')
      const confirm = [...dialog.querySelectorAll('button')].filter((button) => button.textContent !== 'Cancel').at(-1)!
      await user.click(confirm)
    }
    await waitFor(() => expect(useUiStore.getState().toasts.map((toast) => toast.message)).toEqual([expect.stringContaining(message)]))
    await waitFor(() => expect(reads).toEqual({ agents: 2, teams: 2 }))
    // Include work scheduled 100 ms after deletion, not just the first refresh.
    await new Promise((resolve) => setTimeout(resolve, 150))
    expect(reads, 'list reads after the page settles').toEqual({ agents: 2, teams: 2 })
  })
})
