// The agents list and the team list belong together: a new agent shows in the
// @ list only when both name it. Rule: whatever changes them refreshes both,
// each with one request; the hook that shows them never repeats one because the
// other arrived. The hooks, the query client, the chat frame handler and the
// connection store are real. Only fetch is replaced.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, renderHook, waitFor } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { Agent, Workspace } from '@/lib/api'
import type { ServerFrame } from '@/lib/ws'
import { queryClient } from '@/lib/queryClient'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { makeAgent } from '@/test/factories'
import { useAgentsCrossTabRefresh } from './useAgentsCrossTabRefresh'
import { useChatAgents } from './useChatAgents'

const TEAM_LIST = '/api/v1/workspaces?status=active'
const AGENTS = '/api/v1/agents'
const initialWorkspaceId = useWorkspacesStore.getState().activeWorkspaceId
const initialConnection = useConnectionStore.getState()

let serverAgents: Agent[]
let serverTeam: string[]
let requests: string[]
let holdAgents: Promise<void> | null

const reads = (url: string) => requests.filter((request) => request === url).length
const main = (id: string) => makeAgent({ id, type: 'Main', status: 'idle' })

function team(): Workspace {
  return {
    id: 'ws-1', name: 'ws-1', revision: '0'.repeat(64), status: 'active', pinned: false, pin_order: 0,
    core_team: [...serverTeam], task_count: 0,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

function json(body: unknown): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
}

function Wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

/** Both hooks as the app mounts them, with both lists loaded; counting starts after that. */
async function openWithLoadedLists() {
  const { result } = renderHook(() => {
    useAgentsCrossTabRefresh()
    return useChatAgents()
  }, { wrapper: Wrapper })
  const shown = () => result.current.chatAgents.map((agent) => agent.id)
  await waitFor(() => expect(shown()).toEqual(['mia']))
  await settled()
  requests = []
  return shown
}

/** Everything that was going to be requested has been, and is answered. */
async function settled() {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)) })
  await waitFor(() => expect(queryClient.isFetching()).toBe(0))
}

function addAgent(id: string, { toTeam }: { toTeam: boolean }) {
  serverAgents = [...serverAgents, main(id)]
  if (toTeam) serverTeam = [...serverTeam, id]
}

beforeEach(() => {
  queryClient.clear()
  serverAgents = [main('mia')]
  serverTeam = ['mia']
  requests = []
  holdAgents = null
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL) => {
    const url = String(input)
    requests.push(url)
    if (url === TEAM_LIST) return json([team()])
    if (url === AGENTS) {
      const answer = json(serverAgents)
      if (holdAgents) await holdAgents
      return answer
    }
    throw new Error(`Unexpected request: ${url}`)
  }))
  useWorkspacesStore.getState().setActiveWorkspaceId('ws-1')
  useConnectionStore.setState({ isConnected: true, disconnectedAt: null, reconnectedAt: null })
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useUiStore.getState().setAgentSelectorOpen(false)
  useWorkspacesStore.getState().setActiveWorkspaceId(initialWorkspaceId)
  useConnectionStore.setState(initialConnection, true)
  vi.unstubAllGlobals()
})

describe('who refreshes the agents list and the team list', () => {
  it.each(['the team list answers first', 'the agents answer first'])(
    'returning to the tab reads each list once and shows the new member (%s)',
    async (order) => {
      const shown = await openWithLoadedLists()
      addAgent('new-member', { toTeam: true })
      let release = () => {}
      if (order === 'the team list answers first') holdAgents = new Promise((resolve) => { release = resolve })

      act(() => {
        fireEvent(document, new Event('visibilitychange'))
        fireEvent(window, new Event('focus'))
      })
      await waitFor(() => expect(queryClient.getQueryData<Workspace[]>(['workspaces', { status: 'active' }])?.[0].core_team).toEqual(['mia', 'new-member']))
      release()

      await waitFor(() => expect(shown()).toEqual(['mia', 'new-member']))
      await settled()
      expect({ agents: reads(AGENTS), teams: reads(TEAM_LIST) }).toEqual({ agents: 1, teams: 1 })
    },
  )

  it('a created agent whose membership follows later shows when the list of agents is opened, one request each time', async () => {
    const shown = await openWithLoadedLists()
    addAgent('new-member', { toTeam: false })
    act(() => { useChatStore.getState().handleFrame({ type: 'agent_created', agent_id: 'new-member' } as ServerFrame) })
    await settled()
    expect(shown(), 'not on the team yet').toEqual(['mia'])
    expect({ agents: reads(AGENTS), teams: reads(TEAM_LIST) }).toEqual({ agents: 1, teams: 1 })

    serverTeam = [...serverTeam, 'new-member']
    act(() => { useUiStore.getState().setAgentSelectorOpen(true) })
    await waitFor(() => expect(shown()).toEqual(['mia', 'new-member']))
    await settled()
    expect({ agents: reads(AGENTS), teams: reads(TEAM_LIST) }).toEqual({ agents: 2, teams: 2 })
  })

  it('a reconnect reads each list once: the agent created meanwhile was never announced to this tab', async () => {
    const shown = await openWithLoadedLists()
    act(() => { useConnectionStore.getState().setConnected(false) })
    addAgent('new-member', { toTeam: true })
    act(() => { useConnectionStore.getState().setConnected(true) })
    await waitFor(() => expect(shown()).toEqual(['mia', 'new-member']))
    await settled()
    expect({ agents: reads(AGENTS), teams: reads(TEAM_LIST) }).toEqual({ agents: 1, teams: 1 })
  })

  it('the first connection of a page load does not repeat the team list', async () => {
    useConnectionStore.setState({ isConnected: false, disconnectedAt: null })
    await openWithLoadedLists()
    act(() => { useConnectionStore.getState().setConnected(true) })
    await settled()
    expect({ agents: reads(AGENTS), teams: reads(TEAM_LIST) }).toEqual({ agents: 1, teams: 0 })
  })
})
