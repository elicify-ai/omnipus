/**
 * chat.agent-created.test.ts — agent-picker freshness fix, WS half
 * (2026-09-28 fix round; GitHub issue #1009).
 *
 * Asserts that handleFrame({ type: 'agent_created', ... }) reads the shared
 * agents and workspaces lists again — the coarse, D-107-style refresh rather than
 * splicing one row into the cache (no full Agent payload is on the wire;
 * see AgentCreatedFrame in src/lib/api/generated/asyncapi-types.ts). Before
 * this case existed a tab that did not itself create the agent (the gateway
 * broadcasts on BOTH the REST create path and the create_agent tool path,
 * from any connected tab) kept serving its stale AgentPicker list until its
 * 30 s default staleTime elapsed (queryClient.ts) or a manual reload.
 *
 * Unlike library_changed (chat.library-changed.test.ts), this is NOT routed
 * through a debounce scheduler: the first report reads the lists at once. An
 * import reports many agents in a row, so whatever is reported while a list is
 * being read shares one more reading after it.
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

import { QueryObserver } from '@tanstack/react-query'

import { useChatStore } from './chat'
import { queryClient } from '@/lib/queryClient'
import { workspacesQueryKeys } from '@/lib/api'
import type { AgentCreatedFrame } from '@/lib/api/generated/asyncapi-types'

const LISTS = {
  agents: ['agents'],
  active: workspacesQueryKeys.list({ status: 'active' }),
  archived: workspacesQueryKeys.list({ status: 'archived' }),
}
type ListName = keyof typeof LISTS
const NAMES = Object.keys(LISTS) as ListName[]

describe('chat handleFrame → agent_created (agent-picker freshness fix)', () => {
  const READ_MS = 100
  /** What the server has now; a read answers with what was there when it started. */
  let onServer: string[]
  let reads: Record<ListName, number>
  let readsFail: boolean
  let closeLists: Array<() => void>

  const wait = (ms: number) => vi.advanceTimersByTimeAsync(ms)
  const shown = () => NAMES.map((name) => queryClient.getQueryData<string[]>(LISTS[name]))
  const everyList = <T>(value: T) => NAMES.map(() => value)
  const report = (agentId: string) => {
    onServer = [...onServer, agentId]
    const frame: AgentCreatedFrame = { type: 'agent_created', agent_id: agentId }
    useChatStore.getState().handleFrame(frame)
  }

  beforeEach(async () => {
    vi.restoreAllMocks()
    vi.useFakeTimers()
    queryClient.clear()
    onServer = ['mia']
    readsFail = false
    reads = { agents: 0, active: 0, archived: 0 }
    closeLists = NAMES.map((name) => new QueryObserver(queryClient, {
      queryKey: LISTS[name],
      retry: false,
      queryFn: async () => {
        reads[name] += 1
        const [answer, fails] = [onServer, readsFail]
        await new Promise((resolve) => setTimeout(resolve, READ_MS))
        if (fails) throw new Error('not available')
        return answer
      },
    }).subscribe(() => {}))
    await wait(READ_MS)
    expect(shown(), 'every list was read once').toEqual(everyList(['mia']))
    reads = { agents: 0, active: 0, archived: 0 }
  })

  afterEach(() => {
    for (const close of closeLists) close()
    queryClient.clear()
    vi.useRealTimers()
  })

  it('reads every list at once and only once for one new agent (no debounce)', async () => {
    report('agent-new-1')
    expect(reads).toEqual({ agents: 1, active: 1, archived: 1 })
    await wait(5 * READ_MS)
    expect(shown()).toEqual(everyList(['mia', 'agent-new-1']))
    expect(reads).toEqual({ agents: 1, active: 1, archived: 1 })
  })

  it('ten agents reported in quick succession cost two readings per list, and the last one is there', async () => {
    const created = Array.from({ length: 10 }, (_, index) => `agent-${index + 1}`)
    for (const agentId of created) {
      report(agentId)
      await wait(5)
    }
    const readsAtLastReport = { ...reads }
    await wait(5 * READ_MS)
    expect(shown(), 'the last agent is in every list').toEqual(everyList(['mia', ...created]))
    expect(readsAtLastReport, 'the last report came while the first reading ran').toEqual({ agents: 1, active: 1, archived: 1 })
    expect(reads, 'one more reading after the last report').toEqual({ agents: 2, active: 2, archived: 2 })
  })

  it('after a reading that failed the next agent starts a new one', async () => {
    readsFail = true
    report('agent-a')
    await wait(2 * READ_MS)
    expect(shown(), 'the last known lists stay').toEqual(everyList(['mia']))
    readsFail = false
    report('agent-b')
    await wait(2 * READ_MS)
    expect(shown()).toEqual(everyList(['mia', 'agent-a', 'agent-b']))
    expect(reads).toEqual({ agents: 2, active: 2, archived: 2 })
  })
})

// Sidebar-roster freshness (founder bug 2026-10-11): the roster is
// membership-driven (workspaceRoster.ts::memberRoster reads the workspace's
// core_team + member_configs), so ['agents'] alone leaves the new agent's
// sidebar row waiting for the 30 s workspaces poll. The frame must invalidate
// the workspaces list queries too. Asserted on the QUERY STATE (isInvalidated)
// rather than a spy: the effect on the exact mounted keys is the contract,
// and a spy could green-light a no-op key (workspacesQueryKeys.list() with no
// params matches ZERO registered queries — see WorkspaceTeamTab.tsx's NOTE).
describe('chat handleFrame → agent_created (sidebar roster freshness)', () => {
  const activeListKey = workspacesQueryKeys.list({ status: 'active' })
  const archivedListKey = workspacesQueryKeys.list({ status: 'archived' })

  beforeEach(() => {
    queryClient.clear()
  })

  afterEach(() => {
    queryClient.clear()
  })

  it('invalidates the agents query AND both mounted workspaces list queries', () => {
    queryClient.setQueryData(['agents'], [])
    queryClient.setQueryData(activeListKey, [])
    queryClient.setQueryData(archivedListKey, [])

    const frame: AgentCreatedFrame = { type: 'agent_created', agent_id: 'agent-new-3' }
    useChatStore.getState().handleFrame(frame)

    expect(queryClient.getQueryState(['agents'])?.isInvalidated).toBe(true)
    expect(queryClient.getQueryState(activeListKey)?.isInvalidated).toBe(true)
    expect(queryClient.getQueryState(archivedListKey)?.isInvalidated).toBe(true)
  })
})
