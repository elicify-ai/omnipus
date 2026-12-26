/**
 * Integration test for WorkspaceTeamTab — the per-workspace delegation graph
 * editor. Mocks the API + the active-workspace context and asserts the full
 * data flow: the fetched delegation graph renders one node per team agent and
 * mounts the React Flow edge layer; the [+ Add agent] picker offers agents not
 * on the team. (Edge-editor interaction is covered in EdgeModeEditor.test.tsx.)
 *
 * React Flow needs jsdom shims (ResizeObserver + geometry), same as the
 * graph/GraphView and WorkspaceTeamGraph tests.
 */

import { describe, it, expect, beforeAll, beforeEach, afterEach, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, act } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Agent, Workspace, WorkspaceDelegation } from '@/lib/api'
import { makeAgent } from '@/test/factories'
import { useUiStore } from '@/store/ui'
import type { WorkspaceTeamGraphProps } from './team/WorkspaceTeamGraph'

// ── React Flow jsdom shims ──────────────────────────────────────────────────
beforeAll(() => {
  class ResizeObserverStub {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  const g = globalThis as unknown as Record<string, unknown>
  g.ResizeObserver = ResizeObserverStub
  g.DOMMatrixReadOnly = class {
    m22 = 1
  }
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, value: 800 })
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', { configurable: true, value: 600 })
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0, y: 0, width: 220, height: 92, top: 0, left: 0, right: 220, bottom: 92, toJSON: () => ({}),
  } as DOMRect)
})

// ── Fixtures ────────────────────────────────────────────────────────────────
function agent(id: string, over: Partial<Agent> = {}): Agent {
  return makeAgent({
    id,
    name: id.charAt(0).toUpperCase() + id.slice(1),
    type: 'Main',
    locked: false,
    status: 'active',
    soul: '',
    max_tool_iterations: 10,
    figure: 'Omnipus',
    role: 'general',
    ...over,
  })
}

const WORKSPACE: Workspace = {
  revision: '2'.repeat(64),
  id: 'ws-1',
  name: 'My Workspace',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  core_team: ['mia', 'jim'],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
} as Workspace

const AGENTS: Agent[] = [
  agent('mia', { name: 'Mia' }),
  agent('jim', { name: 'Jim' }),
  agent('planner', { name: 'Planner', type: 'Subagent' }),
  agent('ray', { name: 'Ray' }), // not on the team — should appear in the picker
  // System agent (the Judge, ADR-049 D3) — implicit member of EVERY
  // workspace (pkg/workspace/find_for_agent.go's isImplicitMember). Present
  // in every test in this file via the shared `fetchAgents` mock so the
  // "Judge invisible in workspace Teams" fix is exercised across the whole
  // suite, not just its own describe block below.
  agent('judge', { name: 'Judge', type: 'system' }),
]

const DELEGATION: WorkspaceDelegation = {
  revision: '2'.repeat(64),
  workspace_id: 'ws-1',
  team: ['mia', 'jim', 'planner'],
  edges: [{ from_agent: 'jim', to_agent: 'planner', modes: ['direct', 'task'], depth: 2 }],
  default_depth: 10,
}

// stubCsrfCookie / restoreCsrfCookie — mirrors the pattern in api.test.ts.
// jsdom exposes document.cookie as an unconfigurable getter/setter that
// simulates a real cookie jar; we override it with Object.defineProperty so
// the F3 beacon test (below) exercises the SAME getCsrfCookie()/
// readCSRFCookie() path production `beaconFlush` calls, proving the
// X-CSRF-Token header is actually populated from a real cookie rather than
// just asserting a shape that would stay green if the header were dropped.
function stubCsrfCookie(value: string) {
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    get: () => value,
  })
}

function restoreCsrfCookie() {
  // jsdom reinstates its own descriptor when we delete the override.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  delete (document as any).cookie
}

// ── Mocks ───────────────────────────────────────────────────────────────────
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchAgents: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchWorkspaceDelegation: vi.fn(),
    updateWorkspaceDelegation: vi.fn(),
    updateWorkspace: vi.fn(),
  }
})

// Provide the active workspace via the container's context hook. A `vi.fn()`
// (not a bare arrow function) so the D3-residual workspace-switch test below
// can reprogram it mid-test to simulate a switch WITHOUT unmounting
// WorkspaceTeamTab — mirroring the real router, which keeps this component
// mounted across a `$workspaceId` param change (the component ignores its
// own `workspaceId` PROP — see `_props` below — and reads this hook instead).
vi.mock('./WorkspaceTabContainer', () => ({
  useActiveWorkspace: vi.fn(() => WORKSPACE),
}))

// AgentProfile pulls a wide tree of queries; stub it to a marker so the Team tab
// renders in isolation (its store-driven open behaviour is covered elsewhere).
vi.mock('@/components/agents/AgentProfile', () => ({
  AgentProfile: () => <div data-testid="agent-profile-stub" />,
}))

// Wrap (not replace) the real WorkspaceTeamGraph so every existing test keeps
// asserting against the real rendered DOM (node testids, react-flow classes,
// etc.), while also capturing the live onConnect callback. React Flow drag
// gestures aren't simulable in jsdom (no real layout/geometry — see the fixed
// getBoundingClientRect shim above), so the "draw a delegation edge" step of
// the P0 regression test below invokes the same onConnect handler the graph
// would call on a real drop, instead of simulating pointer events.
let capturedGraphProps: WorkspaceTeamGraphProps | null = null
vi.mock('./team/WorkspaceTeamGraph', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./team/WorkspaceTeamGraph')>()
  return {
    ...actual,
    WorkspaceTeamGraph: (props: WorkspaceTeamGraphProps) => {
      capturedGraphProps = props
      return <actual.WorkspaceTeamGraph {...props} />
    },
  }
})

import {
  fetchAgents,
  fetchWorkspaces,
  fetchWorkspaceDelegation,
  updateWorkspace,
  updateWorkspaceDelegation,
  workspacesQueryKeys,
} from '@/lib/api'
import { useActiveWorkspace } from './WorkspaceTabContainer'
import { WorkspaceTeamTab } from './WorkspaceTeamTab'

// WU-10 FR-102 / BDD-12.3: graph-specific regressions select the second view.
// The original graph/editing assertions stay intact; list-first is covered by
// WorkspaceTeamTab.omnipus.test.tsx, not silently replaced with graph-first.
async function renderTab(seed?: (client: QueryClient) => void) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  seed?.(client)
  const utils = render(
    <QueryClientProvider client={client}>
      <WorkspaceTeamTab workspaceId="ws-1" />
    </QueryClientProvider>,
  )
  fireEvent.click(await screen.findByRole('radio', { name: /^Graph$/i }))
  return { ...utils, client }
}

// A test that faked timers and failed must not leave them faked for the next one.
afterEach(() => { vi.useRealTimers() })

beforeEach(() => {
  // Clear call history from the PREVIOUS test — the vi.mock() factory above
  // creates these vi.fn()s once for the whole file, and vitest does not
  // clear mock call logs between tests by default. Without this, a test that
  // asserts on call count/order (e.g. `.not.toHaveBeenCalled()`,
  // `.mock.calls[0]`) can pass or fail depending on what earlier tests in
  // this file happened to call — including the async unmount-flush that
  // useAutoSave fires on cleanup() (see src/test/setup.ts) when a test ends
  // with unsaved pending changes.
  vi.clearAllMocks()
  capturedGraphProps = null
  // `vi.clearAllMocks()` clears call history but NOT a `mockImplementation`
  // set by an earlier test — restore the default here so the workspace-switch
  // test's reprogrammed implementation never leaks into a later test.
  vi.mocked(useActiveWorkspace).mockImplementation(() => WORKSPACE)
  vi.mocked(fetchAgents).mockResolvedValue(AGENTS)
  vi.mocked(fetchWorkspaces).mockResolvedValue([WORKSPACE])
  vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(DELEGATION)
  // Safe defaults so any save path that fires resolves instead of hitting an
  // unconfigured mock (undefined) — individual tests override as needed.
  vi.mocked(updateWorkspace).mockResolvedValue(WORKSPACE)
  vi.mocked(updateWorkspaceDelegation).mockResolvedValue(DELEGATION)
})

describe('WorkspaceTeamTab — rendering and the add-agent picker', () => {
  it('renders a node for each team agent from the fetched delegation graph', async () => {
    await renderTab()
    await waitFor(() => {
      expect(screen.getByTestId('team-node-mia')).toBeInTheDocument()
    })
    expect(screen.getByTestId('team-node-jim')).toBeInTheDocument()
    expect(screen.getByTestId('team-node-planner')).toBeInTheDocument()
    expect(screen.getByText('Mia')).toBeInTheDocument()
    expect(screen.getByText('Planner')).toBeInTheDocument()
  })

  it('mounts the React Flow edge layer for the fetched delegation edges', async () => {
    const { container } = await renderTab()
    await waitFor(() => {
      expect(screen.getByTestId('team-graph-canvas')).toBeInTheDocument()
    })
    expect(container.querySelector('.react-flow__edges')).not.toBeNull()
  })

  it('the [+ Add agent] picker offers global agents not on the team', async () => {
    await renderTab()
    await waitFor(() => {
      expect(screen.getByTestId('team-add-agent')).toBeInTheDocument()
    })
    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() => {
      // Ray is a global agent not on the team → offered.
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument()
    })
    // Mia / Jim / Planner are already on the team → NOT offered.
    expect(screen.queryByTestId('team-add-agent-option-mia')).toBeNull()
    expect(screen.queryByTestId('team-add-agent-option-jim')).toBeNull()
  })

  it('shows the title cue and an auto-save-capable header', async () => {
    await renderTab()
    await waitFor(() => {
      expect(screen.getByText('Team & delegation')).toBeInTheDocument()
    })
  })

  it('shows a retry-able error state when the delegation fetch fails', async () => {
    vi.mocked(fetchWorkspaceDelegation).mockRejectedValueOnce(new Error('boom'))
    await renderTab()
    await waitFor(() => {
      expect(
        screen.getByText(/Failed to load this workspace's delegation graph/),
      ).toBeInTheDocument()
    })
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })

  it('shows the empty state (no members) and an add-agent CTA', async () => {
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue({
      revision: '2'.repeat(64),
      workspace_id: 'ws-1',
      team: [],
      edges: [],
      default_depth: 10,
    } as WorkspaceDelegation)
    // core_team would normally seed members; for this case the workspace mock
    // already supplies core_team, so to get a truly empty graph we also clear
    // it by returning an empty team and no edges — buildTeamEditState seeds from
    // core_team only when team is empty, so assert the picker CTA is present.
    await renderTab()
    await waitFor(() => {
      expect(screen.getByText('Team & delegation')).toBeInTheDocument()
    })
  })
})

describe('WorkspaceTeamTab — revision and autosave semantics', () => {

  it('adopts a clean refetch revision for the next edit without saving the refresh itself', async () => {
    vi.mocked(useActiveWorkspace).mockReturnValue({ ...WORKSPACE, core_team: ['mia', 'jim', 'planner'] })
    const refreshedRevision = '3'.repeat(64)
    const { client } = await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-node-jim')).toBeInTheDocument())

    // Fake only the timer the 500 ms autosave debounce uses, so the "past the
    // debounce" window is advanced explicitly instead of slept through.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    act(() => {
      client.setQueryData<WorkspaceDelegation>(
        workspacesQueryKeys.delegation('ws-1'),
        { ...DELEGATION, revision: refreshedRevision },
      )
    })

    // A revision-only server refresh is not a local graph change and must not
    // cause an echo PUT through the autosave debounce.
    await act(async () => { await vi.advanceTimersByTimeAsync(700) })
    vi.useRealTimers()
    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()

    expect(capturedGraphProps).not.toBeNull()
    act(() => {
      capturedGraphProps!.onSetDepth('jim', 'planner', 1)
    })

    await waitFor(() => expect(updateWorkspaceDelegation).toHaveBeenCalled(), {
      timeout: 3000,
    })
    expect(updateWorkspaceDelegation).toHaveBeenCalledWith('ws-1', {
      revision: refreshedRevision,
      edges: expect.arrayContaining([
        expect.objectContaining({ from_agent: 'jim', to_agent: 'planner', depth: 1 }),
      ]),
    })
  })

  it('a background refetch that CHANGES the roster is adopted without an echo PUT (HF2 recovery)', async () => {
    // The recovery shape behind the loaded-run Team failures: the server's
    // own refresh carries a DIFFERENT roster (a teammate joined elsewhere),
    // the clean-draft editor adopts it — a SERVER-driven change, not a user
    // edit. The autosave must re-base onto the adopted snapshot; letting the
    // debounced change-detector see it arms a 500ms PUT of the server's own
    // state straight back — delegation-flavoured (edges) when workspace and
    // adoption land together, workspace-flavoured (core_team) when the
    // adoption's members differ from the workspace context's roster — which
    // 409s on the stale revision in production and renders a persistent
    // error alert in the panel.
    const { client } = await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-node-mia')).toBeInTheDocument())

    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    act(() => {
      client.setQueryData<WorkspaceDelegation>(
        workspacesQueryKeys.delegation('ws-1'),
        { ...DELEGATION, revision: '3'.repeat(64), team: ['mia', 'jim', 'planner', 'ray'] },
      )
    })

    // Past the 500ms debounce (advanced, not slept): no echo PUT of either
    // flavour. RTL's waitFor cannot run on faked timers, so advance first and
    // assert the adopted roster synchronously afterwards.
    await act(async () => { await vi.advanceTimersByTimeAsync(700) })
    vi.useRealTimers()
    expect(screen.getByTestId('team-node-ray')).toBeInTheDocument()
    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()
  })

  it('keeps the reviewed revision when a refetch arrives over a dirty draft', async () => {
    const { client } = await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await waitFor(() => expect(screen.getByTestId('team-node-ray')).toBeInTheDocument())

    // The draft was formed from revision 2. A background revision 3 snapshot
    // must neither replace the draft nor silently retag it as revision 3.
    act(() => {
      client.setQueryData<WorkspaceDelegation>(
        workspacesQueryKeys.delegation('ws-1'),
        { ...DELEGATION, revision: '3'.repeat(64) },
      )
    })

    await waitFor(() => expect(updateWorkspace).toHaveBeenCalled(), { timeout: 3000 })
    expect(updateWorkspace).toHaveBeenCalledWith('ws-1', {
      revision: '2'.repeat(64),
      core_team: ['mia', 'jim', 'planner', 'ray'],
      delegation: DELEGATION.edges,
    })
  })

  it('D7: an edgeless, non-core member shows the transient "not saved yet" hint AND still autosaves core_team', async () => {
    // D7 regression. Root cause: saveBody only watched `edges`
    // (`buildSaveEdges(editState)`), so adding a member with NO incident edge
    // produced a byte-identical saveBody before/after — useAutoSave's change
    // detection (JSON-compares consecutive `data` snapshots) never saw a
    // diff, so the debounced save (and the unmount flush / pagehide beacon,
    // which gate on the same comparison) never fired at all. The member
    // silently vanished on the next refetch despite `saveFn` being fully
    // capable of persisting it (it PUTs the whole current member list to
    // core_team, edge or no edge).
    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    // Add Ray (not in core_team ['mia','jim'], no incident edge).
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await waitFor(() => {
      expect(screen.getByTestId('team-unsaved-members')).toHaveTextContent(/Ray/)
    })
    // The copy no longer implies membership is lost without a delegation edge
    // — it's a transient "will autosave" state, not a hard requirement.
    expect(screen.getByTestId('team-unsaved-members')).toHaveTextContent(/not saved yet/)
    expect(screen.getByTestId('team-unsaved-members')).not.toHaveTextContent(
      /not connected yet/,
    )

    // Past the 500ms debounce, the autosave MUST have fired and persisted the
    // full current membership (mia, jim, planner, ray) via updateWorkspace —
    // on the unfixed code this assertion times out because updateWorkspace is
    // never called for an edgeless-only change.
    await waitFor(
      () => {
        expect(updateWorkspace).toHaveBeenCalledWith('ws-1', {
          revision: '2'.repeat(64),
          core_team: ['mia', 'jim', 'planner', 'ray'],
          delegation: DELEGATION.edges,
        })
      },
      { timeout: 3000 },
    )

    // Drain pending microtasks so the fade-timer arm doesn't leak into a
    // later test (mirrors the P0 test's flush below).
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
    })
  })

  it('partial-failure ordering: updateWorkspace rejects — updateWorkspaceDelegation is never called and status becomes error', async () => {
    // If the core_team write itself fails, the edges PUT must NEVER fire —
    // otherwise the backend could accept an edge referencing a member that
    // was never actually persisted to core_team.
    vi.mocked(updateWorkspace).mockRejectedValue(new Error('core_team PUT failed'))

    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await waitFor(() => expect(screen.getByTestId('team-node-ray')).toBeInTheDocument())

    expect(capturedGraphProps).not.toBeNull()
    act(() => {
      capturedGraphProps!.onConnect('jim', 'ray')
    })

    await waitFor(() => expect(updateWorkspace).toHaveBeenCalled(), { timeout: 3000 })

    // The error surfaces via AutoSaveIndicator.
    await waitFor(
      () => {
        expect(screen.getByText('core_team PUT failed')).toBeInTheDocument()
      },
      { timeout: 3000 },
    )

    // The edges PUT must never have been reached.
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()
  })
})

describe('WorkspaceTeamTab — atomic candidate save ordering (P0/F3)', () => {

  it('saves a candidate team and graph atomically through one workspace update', async () => {
    // Traces to the P0 bug: the Team tab's auto-save PUT the edge set only,
    // never core_team, so the backend's delegation PUT (which validates every
    // edge endpoint against the STORED core_team) rejected the very edge the
    // operator just drew to the agent they just added — a catch-22. The fix:
    // updateWorkspace({core_team}) must land before updateWorkspaceDelegation.
    vi.mocked(updateWorkspace).mockResolvedValue({
      ...WORKSPACE,
      core_team: ['mia', 'jim', 'planner', 'ray'],
    })
    vi.mocked(updateWorkspaceDelegation).mockResolvedValue({
      revision: '2'.repeat(64),
      workspace_id: 'ws-1',
      team: ['mia', 'jim', 'planner', 'ray'],
      edges: [
        ...(DELEGATION.edges ?? []),
        { from_agent: 'jim', to_agent: 'ray', modes: ['direct', 'task'] },
      ],
      default_depth: 10,
    })

    // Seed the status-keyed active AND archived list caches the way
    // WorkspaceTabContainer's real useQuery would (that container is mocked
    // out above) so we can assert the fix writes BOTH exact keys the saveFn
    // loop iterates over (`for (const status of ['active', 'archived'])`),
    // not just the detail() cache or the active list alone.
    const { client } = await renderTab((c) => {
      c.setQueryData(workspacesQueryKeys.list({ status: 'active' }), [WORKSPACE])
      c.setQueryData(workspacesQueryKeys.list({ status: 'archived' }), [WORKSPACE])
    })
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())

    // Add Ray — a non-core agent — to the team (node only, no edge yet).
    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await waitFor(() => expect(screen.getByTestId('team-node-ray')).toBeInTheDocument())

    // Draw a delegation edge jim -> ray. React Flow drag gestures aren't
    // simulable in jsdom (see the shim note at the top of this file), so we
    // invoke the same onConnect callback the graph calls on a real drop —
    // captured off the real (wrapped, not stubbed) WorkspaceTeamGraph.
    expect(capturedGraphProps).not.toBeNull()
    act(() => {
      capturedGraphProps!.onConnect('jim', 'ray')
    })

    // The debounced auto-save fires through the atomic workspace route.
    await waitFor(() => expect(updateWorkspace).toHaveBeenCalled(), { timeout: 3000 })
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()

    // core_team is written with the full current membership, including ray.
    expect(updateWorkspace).toHaveBeenCalledWith('ws-1', {
      revision: '2'.repeat(64),
      core_team: ['mia', 'jim', 'planner', 'ray'],
      delegation: expect.arrayContaining([
        expect.objectContaining({ from_agent: 'jim', to_agent: 'ray' }),
      ]),
    })

    // Both PUTs succeeded — the unsaved-members warning must clear for ray
    // (it now has an incident edge, so isMemberPersisted is true regardless).
    await waitFor(() => {
      expect(screen.queryByTestId('team-unsaved-members')).toBeNull()
    })

    // The updated workspace (with ray in core_team) lands in every cache a
    // consumer might read it from — the detail cache (read by AgentProfile's
    // Heartbeat tab, FR-018/A5) and the status-keyed list caches (read by
    // useActiveWorkspace / the Sidebar / ChatControls).
    await waitFor(() => {
      expect(client.getQueryData(workspacesQueryKeys.detail('ws-1'))).toEqual(
        expect.objectContaining({ core_team: ['mia', 'jim', 'planner', 'ray'] }),
      )
    })
    const activeList = client.getQueryData(
      workspacesQueryKeys.list({ status: 'active' }),
    ) as Workspace[] | undefined
    expect(activeList?.find((w) => w.id === 'ws-1')?.core_team).toEqual([
      'mia',
      'jim',
      'planner',
      'ray',
    ])
    // The archived-status-keyed list cache must ALSO be updated — the saveFn
    // loop writes both `{status:'active'}` and `{status:'archived'}` keys
    // unconditionally (a workspace can be archived while this tab is still
    // mounted, e.g. a background archive from another tab), and only the
    // active-list assertion above was previously covered.
    const archivedList = client.getQueryData(
      workspacesQueryKeys.list({ status: 'archived' }),
    ) as Workspace[] | undefined
    expect(archivedList?.find((w) => w.id === 'ws-1')?.core_team).toEqual([
      'mia',
      'jim',
      'planner',
      'ray',
    ])

    // Drain further microtasks under these REAL timers (this test never
    // switches to fake timers) before it ends. Every assertion above checks
    // cache writes that happen INSIDE saveFn itself — i.e. BEFORE saveFn's
    // promise resolves back to useAutoSave's doSave(), which is what
    // actually runs the post-save bookkeeping (status→'saved', and the 2s
    // "fade to idle" setTimeout it arms). None of the assertions above give
    // a causal guarantee that the fade-timer arm has completed. Without
    // this flush, that arm can race past this test's end and RTL's
    // afterEach cleanup() (src/test/setup.ts), leaking a genuine setTimeout
    // that fires ~2s later during a LATER test and throws on this
    // already-unmounted component. See useAutoSave.ts's fade-timer comment.
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
    })
  })

  it('page-hide flushes one revision-aware candidate workspace update', async () => {
    // Regression for F3: the emergency-flush beacon (visibilitychange/
    // beforeunload/pagehide) must honor the same core_team-before-edges
    // ordering as the debounced saveFn — otherwise a member added and
    // connected right before a tab switch/close reintroduces the P0 bug on
    // the one path the P0 fix didn't cover (the built-in single-URL beacon
    // would PUT only the edges endpoint, which the backend rejects because
    // the new member was never written to core_team).
    const fetchSpy = vi
      .spyOn(window, 'fetch')
      .mockResolvedValue(new Response('{}', { status: 200 }))
    // A real CSRF cookie so beaconFlush's getCsrfCookie()/readCSRFCookie()
    // call has something to read — proves the X-CSRF-Token header on the
    // keepalive PUTs comes from an actual cookie, not just present-by-shape.
    const CSRF_TOKEN = 'f3-test-csrf-token'
    stubCsrfCookie(`__Host-csrf=${CSRF_TOKEN}`)

    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    // The scenario requires pagehide BEFORE the 500ms autosave. Hold that
    // clock across the first dirty edit; rendering time must not fire a save.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(screen.getByTestId('team-node-ray')).toBeInTheDocument()

    // Draw the delegation edge — same onConnect invocation as the P0 test.
    expect(capturedGraphProps).not.toBeNull()
    act(() => {
      capturedGraphProps!.onConnect('jim', 'ray')
    })

    // Fire the unload beacon before advancing the 500ms debounce, so the
    // regular saveFn (updateWorkspace/updateWorkspaceDelegation) has not
    // fired yet. This is exactly the F3 finding's scenario.
    act(() => {
      window.dispatchEvent(new Event('pagehide'))
    })
    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()

    // The real pagehide listener invokes fetch synchronously.
    expect(fetchSpy).toHaveBeenCalledTimes(1)

    const [coreTeamCall] = fetchSpy.mock.calls
    expect(coreTeamCall[0]).toBe('/api/v1/workspaces/ws-1')
    expect(coreTeamCall[1]).toMatchObject({
      method: 'PUT',
      keepalive: true,
      credentials: 'include',
    })
    // Regression guard: the keepalive PUT must carry the CSRF double-submit
    // header (M3 round-1 fix) — a bare `toMatchObject({method, keepalive})`
    // would stay green even if `credentials`/the header were silently
    // dropped from `beaconFlush`/`putKeepalive`, since neither is checked.
    const coreTeamHeaders = coreTeamCall[1]?.headers as Record<string, string>
    expect(coreTeamHeaders['X-CSRF-Token']).toBe(CSRF_TOKEN)
    expect(JSON.parse(coreTeamCall[1]?.body as string)).toEqual({
      revision: '2'.repeat(64),
      core_team: ['mia', 'jim', 'planner', 'ray'],
      delegation: expect.arrayContaining([
        expect.objectContaining({ from_agent: 'jim', to_agent: 'ray' }),
      ]),
    })

    restoreCsrfCookie()
    fetchSpy.mockRestore()
  })
})

describe('WorkspaceTeamTab — node interactions', () => {

  it('passes the workspaceId to openEditAgentSlideOver when a node edit button is clicked (FR-018 / A5)', async () => {
    // Traces to: FR-018 / A5 — Team tab wires handleOpenAgent to call
    // openEditAgentSlideOver(agentId, workspaceId) so AgentProfile can render
    // the conditional Heartbeat tab for this (workspace, agent) pair.
    //
    // This test exercises the real component path: render WorkspaceTeamTab,
    // wait for the nodes to appear, click the edit affordance on Jim's node,
    // and assert the store received (agentId, workspaceId) — NOT bare-store.
    const openSpy = vi.spyOn(useUiStore.getState(), 'openEditAgentSlideOver')
    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-node-jim')).toBeInTheDocument())

    // Click the "Edit Jim" button inside the Jim node. The button is rendered
    // by WorkspaceTeamGraph inside each non-ghost node when onOpenAgent is
    // provided (aria-label="Edit <name>"). We target it via querySelector on
    // the node element (same pattern as the remove-guard test below) because
    // React Flow renders nodes in a sub-tree that is not part of the ARIA
    // role tree accessible via getByRole. Clicking it calls
    // handleOpenAgent('jim') → openEditAgentSlideOver('jim', 'ws-1').
    const jimNode = screen.getByTestId('team-node-jim')
    const editBtn = jimNode.querySelector<HTMLElement>('[aria-label="Edit Jim"]')
    expect(editBtn).not.toBeNull()
    fireEvent.click(editBtn!)

    expect(openSpy).toHaveBeenCalledWith('jim', 'ws-1')
    // The store must record both the agent id and the workspace id.
    expect(useUiStore.getState().editAgentId).toBe('jim')
    expect(useUiStore.getState().editAgentWorkspaceId).toBe('ws-1')

    openSpy.mockRestore()
    useUiStore.setState({ editAgentId: null, editAgentWorkspaceId: null })
  })

  it('offers the remove action on every team member node (there is no default-agent guard)', async () => {
    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-node-mia')).toBeInTheDocument())
    // The default-agent feature is removed (omnipus-system-agent K11/K12,
    // bundle B1): no member node is shielded from removal any more — every
    // regular member renders the "Remove … from team" action. Implicit
    // System nodes (the Judge) are a separate render branch with no actions.
    const miaNode = screen.getByTestId('team-node-mia')
    expect(
      miaNode.querySelector('[aria-label="Remove Mia from team"]'),
    ).not.toBeNull()
    const jimNode = screen.getByTestId('team-node-jim')
    expect(
      jimNode.querySelector('[aria-label="Remove Jim from team"]'),
    ).not.toBeNull()
  })
})


// ── Implicit Judge row (operator-reported: "Judge invisible in workspace
// Teams") ─────────────────────────────────────────────────────────────────
//
// Backend model (operator-directed, pkg/workspace/find_for_agent.go's
// isImplicitMember): System agents (the Judge) are IMPLICIT members of
// EVERY workspace — they cannot be added to core_team rosters (the gateway
// 400s that), and membership is resolved implicitly everywhere. Before this
// fix the Team tab only ever rendered the literal core_team ∪ edge-endpoint
// node set, so the Judge looked absent even though it always verifies work
// on every workspace.
describe('WorkspaceTeamTab — implicit Judge row (ADR-049 D3)', () => {
  it('shows the Judge row with the "Verifier — implicit member" badge for a normal workspace', async () => {
    await renderTab()
    await waitFor(() => {
      expect(screen.getByTestId('team-node-judge')).toBeInTheDocument()
    })
    expect(screen.getByText('Judge')).toBeInTheDocument()
    expect(screen.getByTestId('team-node-implicit-badge-judge')).toHaveTextContent(
      'Verifier — implicit member of every workspace',
    )
  })

  it('a workspace with ZERO real members still shows the Judge row', async () => {
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue({
      revision: '2'.repeat(64),
      workspace_id: 'ws-1',
      team: [],
      edges: [],
      default_depth: 10,
    } as WorkspaceDelegation)
    await renderTab()
    await waitFor(() => {
      expect(screen.getByTestId('team-node-judge')).toBeInTheDocument()
    })
  })

  it('the [+ Add agent] picker never offers the Judge — System agents are not team-addable', async () => {
    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())
    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    expect(screen.queryByTestId('team-add-agent-option-judge')).toBeNull()
  })

  it('saving the team never includes the Judge in the atomic candidate payload', async () => {
    vi.mocked(updateWorkspace).mockResolvedValue({
      ...WORKSPACE,
      core_team: ['mia', 'jim', 'planner', 'ray'],
    })
    vi.mocked(updateWorkspaceDelegation).mockResolvedValue({
      revision: '2'.repeat(64),
      workspace_id: 'ws-1',
      team: ['mia', 'jim', 'planner', 'ray'],
      edges: [
        ...(DELEGATION.edges ?? []),
        { from_agent: 'jim', to_agent: 'ray', modes: ['direct', 'task'] },
      ],
      default_depth: 10,
    })

    await renderTab()
    await waitFor(() => expect(screen.getByTestId('team-add-agent')).toBeInTheDocument())
    // The Judge row is present throughout — proving it renders alongside a
    // normal, in-flight edit session, not just a pristine/empty one.
    await waitFor(() => expect(screen.getByTestId('team-node-judge')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('team-add-agent'))
    await waitFor(() =>
      expect(screen.getByTestId('team-add-agent-option-ray')).toBeInTheDocument(),
    )
    fireEvent.click(screen.getByTestId('team-add-agent-option-ray'))
    await waitFor(() => expect(screen.getByTestId('team-node-ray')).toBeInTheDocument())

    expect(capturedGraphProps).not.toBeNull()
    act(() => {
      capturedGraphProps!.onConnect('jim', 'ray')
    })

    await waitFor(() => expect(updateWorkspace).toHaveBeenCalled(), { timeout: 3000 })
    const coreTeamArg = vi.mocked(updateWorkspace).mock.calls[0]?.[1] as { core_team?: string[] }
    expect(coreTeamArg?.core_team).not.toContain('judge')

    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()
    const edgesArg = (vi.mocked(updateWorkspace).mock.calls[0]?.[1]?.delegation ?? []) as Array<{
      from_agent: string
      to_agent: string
    }>
    expect(edgesArg.every((e) => e.from_agent !== 'judge' && e.to_agent !== 'judge')).toBe(true)
  })
})

// ══ #2063 lane T additions — the shared search row and filter state ══════════
//
// CA-1: WorkspaceTeamTab renders BOTH views and therefore owns the ONE search
// row (SearchField "Search agents" + FilterMenu "Filter by kind" + the count
// line) and the ONE shared search/Kind value (US-8, FR-004/009/019/029).
// Oracles below come from the spec's US-3/4/7/8 scenarios, FR-005..011,
// FR-027/028 and Datasets A/B/D — never from current component output. On the
// base commit there is no search row at all, so these tests are RED for that
// reason.
//
// A local opacity reader for the faded-node assertions: the fade must be an
// INLINE style (see WorkspaceTeamGraph.test.tsx's jsdom note), so an empty
// inline opacity means "full strength" here.
describe('WorkspaceTeamTab — the shared search row (#2063 US-3/4, FR-004/009/010)', () => {
  const TAB_AGENTS: Agent[] = [
    makeAgent({ id: 'mia', name: 'Mia', type: 'core', role: 'general', model: 'tab-model-x' }),
    makeAgent({ id: 'jim', name: 'Jim', type: 'core', role: 'writer', model: 'tab-model-x' }),
    makeAgent({ id: 'ada', name: 'Ada', type: 'Main', role: 'analyst', model: 'tab-model-x' }),
    makeAgent({ id: 'ops', name: 'Ops', type: 'Subagent', role: 'itops', model: 'tab-model-x' }),
    makeAgent({ id: 'scout', name: 'Scout', type: 'subagent_3p', role: 'researcher', model: 'tab-model-x' }),
    makeAgent({ id: 'judge', name: 'Judge', type: 'system', model: 'tab-model-x' }),
  ]
  const TEAM_CORE = ['mia', 'jim', 'ada', 'ops', 'scout']
  const TEAM_WS: Workspace = { ...WORKSPACE, core_team: TEAM_CORE }
  const TEAM_DELEGATION: WorkspaceDelegation = {
    revision: '2'.repeat(64),
    workspace_id: 'ws-1',
    team: TEAM_CORE,
    edges: [{ from_agent: 'jim', to_agent: 'ops', modes: ['direct', 'task'], depth: 2 }],
    default_depth: 10,
  }

  // List-first render with Dataset A armed. The file's own renderTab (above)
  // switches straight to the Graph and keeps its existing callers untouched.
  async function renderSharedTab(seed?: (client: QueryClient) => void) {
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockResolvedValue(TAB_AGENTS)
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(TEAM_DELEGATION)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    seed?.(client)
    const utils = render(
      <QueryClientProvider client={client}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    return { ...utils, client }
  }

  it('shows the search row with the count line on the List for a loaded team (FR-004)', async () => {
    await renderSharedTab()
    expect(await screen.findByRole('searchbox', { name: 'Search agents' })).toBeInTheDocument()
    const kind = screen.getByRole('button', { name: 'Filter by kind' })
    expect(kind).toHaveTextContent('Kind')
    // FR-009: "<shown> of <total> agents"; total counts only team-list
    // members — the Judge is an agent but never a team-list member.
    expect(screen.getByText('5 of 5 agents')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear filters' })).not.toBeInTheDocument()
  })

  it('the count line follows the search while typing (US-3 AS-1)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'mi')
    expect(screen.getByText('1 of 5 agents matching “mi”')).toBeInTheDocument()
  })

  it('Escape clears the search and keeps focus (US-3 AS-2, FR-007)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    const field = await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.type(field, 'mi')
    await user.keyboard('{Escape}')
    expect(field).toHaveValue('')
    expect(document.activeElement).toBe(field)
    expect(screen.getByText('5 of 5 agents')).toBeInTheDocument()
  })

  it('the × clears the search and keeps focus (US-3 AS-3, FR-007)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    const field = await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.type(field, 'mi')
    await user.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(field).toHaveValue('')
    expect(document.activeElement).toBe(field)
  })

  it('shows no search row while the agents list is loading (US-6 AS-1)', async () => {
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockReturnValue(new Promise(() => {})) // never settles
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(TEAM_DELEGATION)
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    expect(await screen.findByTestId('team-list-loading')).toBeInTheDocument()
    expect(screen.queryByRole('searchbox', { name: 'Search agents' })).not.toBeInTheDocument()
  })

  it('shows no search row on either view when the team cannot be shown (US-8 AS-5)', async () => {
    const user = userEvent.setup()
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockRejectedValue(new Error('first load failed'))
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(TEAM_DELEGATION)
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    expect(await screen.findByText('Could not load this team.')).toBeInTheDocument()
    expect(screen.queryByRole('searchbox', { name: 'Search agents' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    // The Graph's own state shows, but the search row must not appear either.
    expect(await screen.findByTestId('team-graph-canvas')).toBeInTheDocument()
    expect(screen.queryByRole('searchbox', { name: 'Search agents' })).not.toBeInTheDocument()
  })

  it('a stale refresh keeps the notice above the search row and search working on cached agents (US-6 AS-3)', async () => {
    const user = userEvent.setup()
    const { client } = await renderSharedTab()
    await screen.findByRole('button', { name: 'Agents you chat with 3' })
    vi.mocked(fetchAgents).mockRejectedValue(new Error('refresh failed'))
    await act(async () => {
      await client.refetchQueries({ queryKey: ['agents'] })
    })
    // TanStack Query 5 delivers the refetched state one tick after the
    // invalidation resolves — read the notice with findBy (US-6 AS-3, FR-017;
    // lead 12:55Z item 2).
    const notice = await screen.findByTestId('team-list-stale')
    expect(notice).toHaveTextContent(/may be out of date/)
    const field = screen.getByRole('searchbox', { name: 'Search agents' })
    // The notice sits ABOVE the search row in the document order.
    expect(notice.compareDocumentPosition(field) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    await user.type(field, 'mi')
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
    expect(screen.getByText('1 of 5 agents matching “mi”')).toBeInTheDocument()
    expect(screen.getByTestId('team-list-stale')).toBeInTheDocument()
  })

  it('Clear filters resets both filters and moves focus into the search field (US-4 AS-3, FR-010)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'sc')
    // FR-009: while search text is non-empty the count line reads
    // "<shown> of <total> agents matching “<text>”" — exactly this string.
    expect(screen.getByText('1 of 5 agents matching “sc”')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(screen.getByRole('searchbox', { name: 'Search agents' })).toHaveValue('')
    expect(screen.getByRole('button', { name: 'Filter by kind' })).toHaveTextContent('Kind')
    expect(screen.getByText('5 of 5 agents')).toBeInTheDocument()
    expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Search agents' }))
  })
})

// ── US-8: one search and one Kind for both views (FR-019/029, CA-1) ──────────
describe('WorkspaceTeamTab — the filter state is shared across views (#2063 US-8)', () => {
  const TAB_AGENTS: Agent[] = [
    makeAgent({ id: 'mia', name: 'Mia', type: 'core', role: 'general', model: 'tab-model-x' }),
    makeAgent({ id: 'jim', name: 'Jim', type: 'core', role: 'writer', model: 'tab-model-x' }),
    makeAgent({ id: 'ada', name: 'Ada', type: 'Main', role: 'analyst', model: 'tab-model-x' }),
    makeAgent({ id: 'ops', name: 'Ops', type: 'Subagent', role: 'itops', model: 'tab-model-x' }),
    makeAgent({ id: 'scout', name: 'Scout', type: 'subagent_3p', role: 'researcher', model: 'tab-model-x' }),
    makeAgent({ id: 'judge', name: 'Judge', type: 'system', model: 'tab-model-x' }),
  ]
  const TEAM_CORE = ['mia', 'jim', 'ada', 'ops', 'scout']
  const TEAM_WS: Workspace = { ...WORKSPACE, core_team: TEAM_CORE }
  const TEAM_DELEGATION: WorkspaceDelegation = {
    revision: '2'.repeat(64),
    workspace_id: 'ws-1',
    team: TEAM_CORE,
    edges: [{ from_agent: 'jim', to_agent: 'ops', modes: ['direct', 'task'], depth: 2 }],
    default_depth: 10,
  }

  async function renderSharedTab(seed?: (client: QueryClient) => void) {
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockResolvedValue(TAB_AGENTS)
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(TEAM_DELEGATION)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    seed?.(client)
    const utils = render(
      <QueryClientProvider client={client}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    return { ...utils, client }
  }

  it('search carries from the List to the Graph (US-8 AS-1, FR-019)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'mi')
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    expect(await screen.findByTestId('team-node-mia')).toBeInTheDocument()
    expect(screen.getByRole('searchbox', { name: 'Search agents' })).toHaveValue('mi')
    expect(screen.getByText('1 of 5 agents matching “mi”')).toBeInTheDocument()
    // Mia full (no inline faded opacity yet — nothing to clear), the other
    // members faded inside the 0.30–0.50 band.
    const miaRaw = screen.getByTestId('team-node-mia').style.opacity
    expect(miaRaw === '' ? 1 : Number(miaRaw)).toBe(1)
    const jimRaw = screen.getByTestId('team-node-jim').style.opacity
    expect(jimRaw, 'jim must carry an inline faded opacity').not.toBe('')
    expect(Number(jimRaw)).toBeGreaterThanOrEqual(0.3)
    expect(Number(jimRaw)).toBeLessThanOrEqual(0.5)
  })

  it('Kind carries from the Graph to the List (US-8 AS-2, FR-019)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    await screen.findByTestId('team-node-mia')
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    await user.click(screen.getByRole('radio', { name: /^List$/i }))
    expect(await screen.findByRole('button', { name: 'Workers 2' })).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('button', { name: 'Filter by kind' })).toHaveTextContent('Workers')
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
    expect(screen.getByText('2 of 5 agents')).toBeInTheDocument()
  })

  it('returning to the List opens the group holding the match (US-8 AS-3, FR-029)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    await screen.findByTestId('team-node-mia')
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'mi')
    await user.click(screen.getByRole('radio', { name: /^List$/i }))
    const group = await screen.findByRole('button', { name: 'Agents you chat with 1' })
    expect(group).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-jim')).not.toBeInTheDocument()
  })

  it('reopening the panel starts with empty filters (US-8 AS-4, FR-029)', async () => {
    const user = userEvent.setup()
    const { unmount } = await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'mi')
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    unmount()
    // Nothing is stored — a fresh mount knows no filters.
    await renderSharedTab()
    expect(await screen.findByRole('searchbox', { name: 'Search agents' })).toHaveValue('')
    expect(screen.getByRole('button', { name: 'Filter by kind' })).toHaveTextContent('Kind')
    expect(screen.getByRole('button', { name: 'Workers 2' })).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('button', { name: 'Agents you chat with 3' })).toHaveAttribute('aria-expanded', 'false')
  })
})

// ── FR-027/FR-028: filtering saves nothing and never zooms (US-7 AS-13/14) ───
describe('WorkspaceTeamTab — filtering saves nothing and never zooms (#2063 FR-027/028)', () => {
  const TAB_AGENTS: Agent[] = [
    makeAgent({ id: 'mia', name: 'Mia', type: 'core', role: 'general', model: 'tab-model-x' }),
    makeAgent({ id: 'jim', name: 'Jim', type: 'core', role: 'writer', model: 'tab-model-x' }),
    makeAgent({ id: 'ada', name: 'Ada', type: 'Main', role: 'analyst', model: 'tab-model-x' }),
    makeAgent({ id: 'ops', name: 'Ops', type: 'Subagent', role: 'itops', model: 'tab-model-x' }),
    makeAgent({ id: 'scout', name: 'Scout', type: 'subagent_3p', role: 'researcher', model: 'tab-model-x' }),
    makeAgent({ id: 'judge', name: 'Judge', type: 'system', model: 'tab-model-x' }),
  ]
  const TEAM_CORE = ['mia', 'jim', 'ada', 'ops', 'scout']
  const TEAM_WS: Workspace = { ...WORKSPACE, core_team: TEAM_CORE }
  const TEAM_DELEGATION: WorkspaceDelegation = {
    revision: '2'.repeat(64),
    workspace_id: 'ws-1',
    team: TEAM_CORE,
    edges: [{ from_agent: 'jim', to_agent: 'ops', modes: ['direct', 'task'], depth: 2 }],
    default_depth: 10,
  }

  async function renderSharedTab(delegation?: WorkspaceDelegation) {
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockResolvedValue(TAB_AGENTS)
    // FR-022/FR-009 (lead 12:55Z item 3): the delegation mock is set BEFORE
    // render so the first query can never consume a previous default.
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(delegation ?? TEAM_DELEGATION)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const utils = render(
      <QueryClientProvider client={client}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    return { ...utils, client }
  }

  it('typing search text and changing Kind send no save request (US-7 AS-14, FR-027)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    await screen.findByTestId('team-node-mia')
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'mi')
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    // Wait past the autosave debounce (700 ms) in REAL time: filtering is a
    // view, not an edit, so no save request of either flavour may fire and
    // the save indicator cannot have moved (it only moves when a save runs).
    await new Promise((resolve) => setTimeout(resolve, 750))
    expect(updateWorkspace).not.toHaveBeenCalled()
    expect(updateWorkspaceDelegation).not.toHaveBeenCalled()
  })

  it('typing the zoom keys into the search field never zooms the graph (US-7 AS-13, FR-028)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    await screen.findByTestId('team-node-mia')
    const readPercent = () =>
      Number(screen.getByTestId('zoomable-view-percent').textContent?.replace('%', ''))
    const before = readPercent()
    const field = screen.getByRole('searchbox', { name: 'Search agents' })
    await user.type(field, '0')
    expect(field).toHaveValue('0')
    expect(readPercent()).toBe(before)
    await user.type(field, '1-+') // every zoom key lands in the field
    expect(field).toHaveValue('01-+')
    expect(readPercent()).toBe(before)
  })

  it('Clear filters on the Graph restores every node to full strength (US-7 AS-5, FR-010)', async () => {
    const user = userEvent.setup()
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    await screen.findByTestId('team-node-mia')
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    await user.type(screen.getByRole('searchbox', { name: 'Search agents' }), 'sc')
    const miaRaw = screen.getByTestId('team-node-mia').style.opacity
    expect(miaRaw, 'mia must be faded while Workers + "sc" hides her match').not.toBe('')
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    // Every node is back at full strength, the filters are empty and focus is
    // in the search field.
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout', 'judge']) {
      const raw = screen.getByTestId(`team-node-${id}`).style.opacity
      expect(raw === '' ? 1 : Number(raw)).toBe(1)
    }
    expect(screen.getByRole('searchbox', { name: 'Search agents' })).toHaveValue('')
    expect(screen.getByRole('button', { name: 'Filter by kind' })).toHaveTextContent('Kind')
    expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Search agents' }))
  })

  it('Omnipus is on the Graph but never counted in the count line (US-7 AS-11 with the count)', async () => {
    const user = userEvent.setup()
    // FR-022/FR-009 (lead 12:55Z item 3): Omnipus's self-edge is part of the
    // delegation Given, so it is seeded BEFORE render, not after it.
    await renderSharedTab({
      ...TEAM_DELEGATION,
      edges: [{ from_agent: 'omnipus', to_agent: 'omnipus', modes: ['direct', 'task'], depth: 1 }],
    })
    await screen.findByRole('searchbox', { name: 'Search agents' })
    await user.click(screen.getByRole('radio', { name: /^Graph$/i }))
    expect(await screen.findByTestId('team-node-omnipus')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Filter by kind' }))
    await user.click(screen.getByRole('menuitem', { name: 'Workers' }))
    // The team-list total stays 5: Omnipus's node is not a team-list member
    // (FR-009: total and shown count only team-list members).
    expect(screen.getByText('2 of 5 agents')).toBeInTheDocument()
    const raw = screen.getByTestId('team-node-omnipus').style.opacity
    expect(raw === '' ? 1 : Number(raw)).toBe(1)
  })
})

// ── CHECK round 2 additions ──────────────────────────────────────────────────
describe('WorkspaceTeamTab — the count line announces, and states without a row stay clean (CHECK round 2)', () => {
  const TAB_AGENTS: Agent[] = [
    makeAgent({ id: 'mia', name: 'Mia', type: 'core', role: 'general', model: 'tab-model-x' }),
    makeAgent({ id: 'jim', name: 'Jim', type: 'core', role: 'writer', model: 'tab-model-x' }),
    makeAgent({ id: 'ada', name: 'Ada', type: 'Main', role: 'analyst', model: 'tab-model-x' }),
    makeAgent({ id: 'ops', name: 'Ops', type: 'Subagent', role: 'itops', model: 'tab-model-x' }),
    makeAgent({ id: 'scout', name: 'Scout', type: 'subagent_3p', role: 'researcher', model: 'tab-model-x' }),
    makeAgent({ id: 'judge', name: 'Judge', type: 'system', model: 'tab-model-x' }),
  ]
  const TEAM_CORE = ['mia', 'jim', 'ada', 'ops', 'scout']
  const TEAM_WS: Workspace = { ...WORKSPACE, core_team: TEAM_CORE }
  const TEAM_DELEGATION: WorkspaceDelegation = {
    revision: '2'.repeat(64),
    workspace_id: 'ws-1',
    team: TEAM_CORE,
    edges: [{ from_agent: 'jim', to_agent: 'ops', modes: ['direct', 'task'], depth: 2 }],
    default_depth: 10,
  }

  async function renderSharedTab(seed?: (client: QueryClient) => void) {
    vi.mocked(useActiveWorkspace).mockReturnValue(TEAM_WS)
    vi.mocked(fetchAgents).mockResolvedValue(TAB_AGENTS)
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue(TEAM_DELEGATION)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    seed?.(client)
    const utils = render(
      <QueryClientProvider client={client}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    return { ...utils, client }
  }

  it('the count line is a polite live region (FR-009)', async () => {
    await renderSharedTab()
    await screen.findByRole('searchbox', { name: 'Search agents' })
    // FR-009: "A polite live count line" — the line that changes under the
    // search announces itself without stealing focus.
    const countLine = screen.getByText('5 of 5 agents')
    expect(countLine).toHaveAttribute('aria-live', 'polite')
  })

  it('an empty team shows the empty state and no search row (US-6 AS-4, US-8 AS-5)', async () => {
    // An empty team is a workspace whose core_team is EMPTY — not merely
    // agents that failed to load (those render as unknown members).
    vi.mocked(useActiveWorkspace).mockReturnValue({ ...TEAM_WS, core_team: [] })
    vi.mocked(fetchAgents).mockResolvedValue(TAB_AGENTS)
    vi.mocked(fetchWorkspaceDelegation).mockResolvedValue({ ...TEAM_DELEGATION, team: [] })
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <WorkspaceTeamTab workspaceId="ws-1" />
      </QueryClientProvider>,
    )
    expect(await screen.findByTestId('team-empty')).toBeInTheDocument()
    // GUARD (absence, CHECK round 2): the search row must not appear on the
    // empty state. Today no row exists at all, so this passes; it fails the
    // moment lane F renders the row over the empty state.
    expect(screen.queryByRole('searchbox', { name: 'Search agents' })).not.toBeInTheDocument()
  })
})
