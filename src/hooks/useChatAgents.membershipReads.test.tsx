// The team list is read together with the agents when the app opens. Rule: it
// is read again when the workspace CHANGES, never because an agents answer
// arrived. Only fetch is replaced.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { makeAgent } from '@/test/factories'
import { useChatAgents } from './useChatAgents'

const TEAM_LIST = '/api/v1/workspaces?status=active'
const AGENTS = '/api/v1/agents'
const initialWorkspaceId = useWorkspacesStore.getState().activeWorkspaceId

let requests: string[]
let releaseAgents: () => void

const teamReads = () => requests.filter((url) => url === TEAM_LIST).length

function workspace(id: string): Workspace {
  return {
    id, name: id, revision: '0'.repeat(64), status: 'active', pinned: false, pin_order: 0,
    core_team: ['mia'], task_count: 0,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function Wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

const settled = () => waitFor(() => expect(queryClient.isFetching()).toBe(0))

/** Opens the hook; the agents answer arrives after the team list. */
async function open() {
  const view = renderHook(() => useChatAgents(), { wrapper: Wrapper })
  await waitFor(() => expect(queryClient.getQueryData(['workspaces', { status: 'active' }])).toHaveLength(2))
  await act(async () => { releaseAgents() })
  await waitFor(() => expect(view.result.current.chatAgents.map((agent) => agent.id)).toEqual(['mia']))
  await settled()
}

beforeEach(() => {
  queryClient.clear()
  requests = []
  const firstAgentsAnswer = new Promise<void>((resolve) => { releaseAgents = resolve })
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    const url = String(input)
    requests.push(url)
    if (url === TEAM_LIST) return json([workspace('ws-1'), workspace('ws-2')])
    if (url === AGENTS) {
      await firstAgentsAnswer
      return json([makeAgent({ id: 'mia', type: 'Main', status: 'idle' })])
    }
    throw new Error(`Unexpected request: ${url}`)
  }))
  useWorkspacesStore.getState().setActiveWorkspaceId('ws-1')
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useWorkspacesStore.getState().setActiveWorkspaceId(initialWorkspaceId)
  vi.unstubAllGlobals()
})

describe('useChatAgents: how often the team list is read', () => {
  it('opening reads agents and team list once each', async () => {
    await open()
    expect(requests.sort()).toEqual([AGENTS, TEAM_LIST])
  })

  it('a later agents answer does not read the team list again', async () => {
    await open()
    await act(async () => { await queryClient.invalidateQueries({ queryKey: ['agents'] }) })
    await settled()
    expect(requests.filter((url) => url === AGENTS), 'the later answer did arrive').toHaveLength(2)
    expect(teamReads()).toBe(1)
  })

  it('changing the workspace reads the team list again', async () => {
    await open()
    act(() => { useWorkspacesStore.getState().setActiveWorkspaceId('ws-2') })
    await settled()
    expect(teamReads()).toBe(2)
  })
})
