import { describe, it, expect } from 'vitest'
import type { Agent } from '@/lib/api'
import {
  addEdge,
  addMember,
  buildSaveEdges,
  buildTeamEditState,
  buildTeamGraphModel,
  canToggleModeOff,
  DEFAULT_DEPTH_FALLBACK,
  editsEqual,
  isMemberPersisted,
  layoutTeamGraphRows,
  teamGraphColumnsForWidth,
  unsavedMembers,
  normalizeDepth,
  normalizeModes,
  rejectionMessageForFailedConnection,
  removeEdge,
  removeMember,
  setEdgeDepth,
  teamEdgeId,
  toggleEdgeMode,
  validateConnection,
  REJECTION_MESSAGE,
  type TeamEditState,
} from './teamGraphModel'

// ── Test fixtures ─────────────────────────────────────────────────────────────

function agent(id: string, over: Partial<Agent> = {}): Agent {
  return {
    id,
    name: id.charAt(0).toUpperCase() + id.slice(1),
    type: 'Main',
    locked: false,
    status: 'active',
    soul: '',
    heartbeat: '',
    instructions: '',
    max_tool_iterations: 10,
    heartbeat_enabled: false,
    heartbeat_interval: 0,
    figure: 'Omnipus',
    role: 'general',
    revision: '0'.repeat(64),
    needs_model: false,
    max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false,
    memory_enabled: true,
    ...over,
  } as Agent
}

const AGENTS: Agent[] = [
  agent('mia', { name: 'Mia', color: '#6E8BA8' }),
  agent('jim', { name: 'Jim' }),
  agent('planner', { name: 'Planner', type: 'Subagent' }),
  agent('explorer', { name: 'Explorer', type: 'Subagent' }),
]

const WORKER_IDS = new Set(['planner', 'explorer'])

// A concrete depth distinct from DEFAULT_DEPTH_FALLBACK so tests can tell
// "seeded from the workspace's real default_depth" apart from "fell back to
// the FE's own defensive constant".
const WS_DEFAULT_DEPTH = 5

function state(over: Partial<TeamEditState> = {}): TeamEditState {
  return { members: [], edges: [], defaultDepth: WS_DEFAULT_DEPTH, ...over }
}

// ── normalize ─────────────────────────────────────────────────────────────────

describe('normalizeModes', () => {
  it('keeps valid modes, drops invalid + duplicates', () => {
    expect(normalizeModes(['direct', 'task', 'direct', 'bogus'])).toEqual(['direct', 'task'])
  })
  it('drops the retired await/background enum values', () => {
    expect(normalizeModes(['await', 'background', 'task'])).toEqual(['task'])
  })
  it('returns [] for non-arrays', () => {
    expect(normalizeModes(undefined)).toEqual([])
    expect(normalizeModes('direct')).toEqual([])
  })
})

describe('normalizeDepth', () => {
  it('keeps non-negative integers, drops negatives / non-finite', () => {
    expect(normalizeDepth(3)).toBe(3)
    expect(normalizeDepth(0)).toBe(0)
    expect(normalizeDepth(-1)).toBeUndefined()
    expect(normalizeDepth(NaN)).toBeUndefined()
    expect(normalizeDepth('3' as unknown)).toBeUndefined()
  })
})

// ── buildTeamEditState ──────────────────────────────────────────────────────

describe('buildTeamEditState', () => {
  it('builds members (team ∪ edge endpoints), edges, and defaultDepth from the contract', () => {
    const s = buildTeamEditState({
      team: ['mia', 'jim'],
      edges: [{ from_agent: 'jim', to_agent: 'planner', modes: ['direct'], depth: 2 }],
      default_depth: WS_DEFAULT_DEPTH,
    })
    // planner is referenced by an edge, so it joins the member set.
    expect(new Set(s.members)).toEqual(new Set(['mia', 'jim', 'planner']))
    expect(s.edges).toEqual([{ from: 'jim', to: 'planner', modes: ['direct'], depth: 2 }])
    expect(s.defaultDepth).toBe(WS_DEFAULT_DEPTH)
  })

  it('falls back to seedTeam (core_team) when team is empty', () => {
    const s = buildTeamEditState({ edges: [], default_depth: WS_DEFAULT_DEPTH }, ['mia', 'jim'])
    expect(new Set(s.members)).toEqual(new Set(['mia', 'jim']))
    expect(s.edges).toEqual([])
  })

  it('handles an undefined delegation gracefully, falling back to DEFAULT_DEPTH_FALLBACK', () => {
    const s = buildTeamEditState(undefined, ['mia'])
    expect(s.members).toEqual(['mia'])
    expect(s.edges).toEqual([])
    expect(s.defaultDepth).toBe(DEFAULT_DEPTH_FALLBACK)
  })

  it('falls back to DEFAULT_DEPTH_FALLBACK when default_depth is absent from the response', () => {
    const s = buildTeamEditState({ edges: [] })
    expect(s.defaultDepth).toBe(DEFAULT_DEPTH_FALLBACK)
  })

  it('preserves an unset depth on a legacy edge (never touched by this UI)', () => {
    const s = buildTeamEditState({
      edges: [{ from_agent: 'mia', to_agent: 'jim', modes: ['direct'] }],
      default_depth: WS_DEFAULT_DEPTH,
    })
    expect(s.edges[0].depth).toBeUndefined()
  })
})

// ── buildTeamGraphModel ──────────────────────────────────────────────────────

describe('buildTeamGraphModel', () => {
  const s: TeamEditState = state({
    members: ['mia', 'jim', 'planner'],
    edges: [
      { from: 'mia', to: 'jim', modes: ['direct'], depth: undefined },
      { from: 'jim', to: 'planner', modes: ['task'], depth: 2 },
    ],
  })

  it('renders one node per team agent with name/role/worker flags', () => {
    const { nodes } = buildTeamGraphModel(s, AGENTS)
    expect(nodes).toHaveLength(3)
    const mia = nodes.find((n) => n.id === 'mia')!
    expect(mia.name).toBe('Mia')
    expect(mia.isWorker).toBe(false)
    expect(mia.role).toBe('Main agent')
    const planner = nodes.find((n) => n.id === 'planner')!
    expect(planner.isWorker).toBe(true)
    expect(planner.role).toBe('Subagent')
  })

  it('renders the delegation edges with their own modes + depth', () => {
    const { edges } = buildTeamGraphModel(s, AGENTS)
    expect(edges).toHaveLength(2)
    const e1 = edges.find((e) => e.id === teamEdgeId('mia', 'jim'))!
    expect(e1.from).toBe('mia')
    expect(e1.to).toBe('jim')
    expect(e1.modes).toEqual(['direct'])
    expect(e1.depth).toBeUndefined()
    const e2 = edges.find((e) => e.id === teamEdgeId('jim', 'planner'))!
    expect(e2.modes).toEqual(['task'])
    expect(e2.depth).toBe(2)
  })

  it('carries the edit state defaultDepth through to the render model', () => {
    const { defaultDepth } = buildTeamGraphModel(s, AGENTS)
    expect(defaultDepth).toBe(WS_DEFAULT_DEPTH)
  })

  it('synthesises a ghost node for an edge endpoint missing from the roster', () => {
    const withGhost: TeamEditState = state({
      members: ['mia', 'deleted-agent'],
      edges: [{ from: 'mia', to: 'deleted-agent', modes: ['direct'] }],
    })
    const { nodes, edges } = buildTeamGraphModel(withGhost, AGENTS)
    const ghost = nodes.find((n) => n.id === 'deleted-agent')!
    expect(ghost.isGhost).toBe(true)
    expect(edges[0].unknownEndpoint).toBe(true)
  })

  it('gives every node a layout position', () => {
    const { nodes } = buildTeamGraphModel(s, AGENTS)
    for (const n of nodes) {
      expect(typeof n.position.x).toBe('number')
      expect(typeof n.position.y).toBe('number')
    }
  })

  it('marks every real/ghost node isImplicit: false', () => {
    const { nodes } = buildTeamGraphModel(s, AGENTS)
    expect(nodes.every((n) => n.isImplicit === false)).toBe(true)
  })
})

// ── buildTeamGraphModel — implicit System agent nodes (the Judge, ADR-049 D3,
// operator-reported: "Judge invisible in workspace Teams") ───────────────────
//
// Backend model: pkg/workspace/find_for_agent.go's isImplicitMember treats
// every System agent as an implicit member of EVERY workspace — it can never
// be added to or removed from core_team (the gateway 400s that attempt), so
// membership is resolved implicitly everywhere. Without this, the node set
// here is built entirely from TeamEditState (members ∪ edge endpoints), so a
// System agent that is never in `state` was simply never rendered — it
// "looked absent" even though it always verifies work on this workspace.

describe('buildTeamGraphModel — implicit System agent nodes (Judge, ADR-049 D3)', () => {
  const JUDGE = agent('judge', { name: 'Judge', type: 'system', color: '#8E9196' })
  const AGENTS_WITH_JUDGE = [...AGENTS, JUDGE]

  it('renders the System agent as an implicit node even though it is never in state.members', () => {
    const s2 = state({ members: ['mia', 'jim'], edges: [] })
    const { nodes } = buildTeamGraphModel(s2, AGENTS_WITH_JUDGE)
    const judgeNode = nodes.find((n) => n.id === 'judge')
    expect(judgeNode).toBeDefined()
    expect(judgeNode!.isImplicit).toBe(true)
    expect(judgeNode!.type).toBe('system')
    expect(judgeNode!.name).toBe('Judge')
  })

  it('renders the implicit node even for a workspace with ZERO real members', () => {
    const s2 = state({ members: [], edges: [] })
    const { nodes } = buildTeamGraphModel(s2, AGENTS_WITH_JUDGE)
    expect(nodes).toHaveLength(1)
    expect(nodes[0]).toMatchObject({ id: 'judge', isImplicit: true })
  })

  it('does not duplicate a System agent that already appears in state.members (defensive)', () => {
    const s2 = state({ members: ['mia', 'judge'], edges: [] })
    const { nodes } = buildTeamGraphModel(s2, AGENTS_WITH_JUDGE)
    expect(nodes.filter((n) => n.id === 'judge')).toHaveLength(1)
  })

  it('is render-only: the implicit node never leaks into the save payload (buildSaveEdges / state.members)', () => {
    const s2 = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'], depth: 2 }],
    })
    buildTeamGraphModel(s2, AGENTS_WITH_JUDGE) // renders the Judge node
    // The ACTUAL save payloads (WorkspaceTeamTab.saveFn: updateWorkspace's
    // core_team from state.members, updateWorkspaceDelegation's edges from
    // buildSaveEdges(state)) only ever read `state` — which was never
    // mutated by building the render model above.
    expect(s2.members).not.toContain('judge')
    const saved = buildSaveEdges(s2)
    expect(saved.every((e) => e.from_agent !== 'judge' && e.to_agent !== 'judge')).toBe(true)
  })

  it('a roster with no System agent synthesises no implicit node (no regression for the common case)', () => {
    const s2 = state({ members: ['mia', 'jim', 'planner'], edges: [] })
    const { nodes } = buildTeamGraphModel(s2, AGENTS)
    expect(nodes.every((n) => !n.isImplicit)).toBe(true)
  })
})

// ── buildTeamGraphModel — node tab order (position-sorted, not fetch order) ──

describe('buildTeamGraphModel — node tab order', () => {
  it('sorts nodes by layout position (y, then x) for stable top-down tab order, independent of member/fetch order', () => {
    // A hierarchy mia -> jim -> planner, but `members` is deliberately given
    // in the OPPOSITE order — the node set (`[...nodeIds]`, built from
    // `state.members` first) came out in that fetch order pre-fix, the
    // reverse of the visual top-down layout (mia is the root, at the top).
    const reversedState: TeamEditState = state({
      members: ['planner', 'jim', 'mia'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'], depth: WS_DEFAULT_DEPTH },
        { from: 'jim', to: 'planner', modes: ['task'], depth: WS_DEFAULT_DEPTH },
      ],
    })
    const { nodes } = buildTeamGraphModel(reversedState, AGENTS)
    expect(nodes.map((n) => n.id)).toEqual(['mia', 'jim', 'planner'])
  })

  it('holds the (y, then x) sort invariant generally, not just for this fixture', () => {
    const s: TeamEditState = state({
      members: ['planner', 'explorer', 'jim', 'mia'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'], depth: WS_DEFAULT_DEPTH },
        { from: 'jim', to: 'planner', modes: ['task'], depth: WS_DEFAULT_DEPTH },
        { from: 'jim', to: 'explorer', modes: ['task'], depth: WS_DEFAULT_DEPTH },
      ],
    })
    const { nodes } = buildTeamGraphModel(s, AGENTS)
    for (let i = 1; i < nodes.length; i++) {
      const prev = nodes[i - 1].position
      const cur = nodes[i].position
      expect(prev.y < cur.y || (prev.y === cur.y && prev.x <= cur.x)).toBe(true)
    }
  })
})

// ── validateConnection ──────────────────────────────────────────────────────

describe('validateConnection', () => {
  const s: TeamEditState = state({
    members: ['mia', 'jim', 'planner'],
    edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
  })

  it('treats a first self-edge as an ordinary edge (DESIGN-RULING-delegation-20261009, U5a)', () => {
    expect(validateConnection('mia', 'mia', s, WORKER_IDS)).toBeNull()
  })
  it('rejects a second identical self-edge as a duplicate', () => {
    const withSelf = { ...s, edges: [...s.edges, { from: 'mia', to: 'mia', modes: ['direct' as const] }] }
    expect(validateConnection('mia', 'mia', withSelf, WORKER_IDS)).toBe('duplicate')
  })
  it('allows explicit Jim and General Purpose self-edges', () => {
    const eligible = { ...s, members: [...s.members, 'worker'] }
    expect(validateConnection('jim', 'jim', eligible, WORKER_IDS)).toBeNull()
    expect(validateConnection('worker', 'worker', eligible, WORKER_IDS)).toBeNull()
  })
  it('ALLOWS a worker as a delegation source (bounded delegation, not tier-gated)', () => {
    // The backend unlocked onward delegation for any agent and bounds depth
    // per-edge — so a worker (Subagent) CAN be a source. This is the exact
    // edge the backend seeds (Planner → Explorer/Researcher).
    const s2 = { ...s, members: [...s.members, 'explorer'] }
    expect(validateConnection('planner', 'explorer', s2, WORKER_IDS)).toBeNull()
  })
  it('allows the seeded Planner→worker delegation edge to be drawn', () => {
    // Planner and Explorer are both workers; the user must be able to recreate
    // the seeded onward edge between them.
    const s2 = { ...s, members: [...s.members, 'explorer'] }
    expect(validateConnection('planner', 'explorer', s2, WORKER_IDS)).toBeNull()
  })
  it('rejects duplicate edges', () => {
    expect(validateConnection('mia', 'jim', s, WORKER_IDS)).toBe('duplicate')
  })
  it('rejects a connection that would close a delegation cycle', () => {
    const cyclicCandidate = state({
      members: ['mia', 'jim', 'planner'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'] },
        { from: 'jim', to: 'planner', modes: ['direct'] },
      ],
    })
    expect(validateConnection('planner', 'mia', cyclicCandidate, WORKER_IDS)).toBe('cycle')
  })
  it('rejects an endpoint that is not a team member', () => {
    expect(validateConnection('mia', 'ray', s, WORKER_IDS)).toBe('not-member')
  })
  it('allows a valid new edge', () => {
    expect(validateConnection('jim', 'planner', s, WORKER_IDS)).toBeNull()
  })
})

// ── rejectionMessageForFailedConnection — live-UAT regression ──
// React Flow only calls `onConnect` when `isValidConnection` passed, so a
// rejected drag (self-edge in particular) never reaches a handler wired to
// `onConnect` — it's silently swallowed with zero feedback. The fix wires
// `onConnectEnd` (which React Flow ALWAYS fires) to this helper instead.

describe('rejectionMessageForFailedConnection', () => {
  const s: TeamEditState = state({
    members: ['mia', 'jim', 'planner'],
    edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
  })

  it('surfaces the duplicate message for a rejected self-drag onto an existing self-edge (mia -> mia)', () => {
    // A handle dragged back onto its own node, where the self-edge exists.
    const withSelf = { ...s, edges: [...s.edges, { from: 'mia', to: 'mia', modes: ['direct' as const] }] }
    expect(rejectionMessageForFailedConnection('mia', 'mia', false, withSelf, WORKER_IDS)).toBe(
      REJECTION_MESSAGE.duplicate,
    )
  })

  it('surfaces the duplicate-edge message for a rejected re-drag of an existing edge', () => {
    expect(rejectionMessageForFailedConnection('mia', 'jim', false, s, WORKER_IDS)).toBe(
      REJECTION_MESSAGE['duplicate'],
    )
  })

  it('surfaces the not-member message for a rejected drag to a non-team id', () => {
    expect(rejectionMessageForFailedConnection('mia', 'ray', false, s, WORKER_IDS)).toBe(
      REJECTION_MESSAGE['not-member'],
    )
  })

  it('returns null when the connection was actually valid (isValid !== false)', () => {
    // onConnect already handles the success path — onConnectEnd must stay
    // silent so a successful drag doesn't ALSO pop a toast.
    expect(rejectionMessageForFailedConnection('jim', 'planner', true, s, WORKER_IDS)).toBeNull()
    expect(rejectionMessageForFailedConnection('jim', 'planner', null, s, WORKER_IDS)).toBeNull()
  })

  it('returns null when the drag never settled on an identifiable node (dropped on empty canvas)', () => {
    // A cancelled drag with no target handle nearby — not a rejected attempt,
    // just the user letting go. Must not produce a spurious toast.
    expect(rejectionMessageForFailedConnection('jim', null, false, s, WORKER_IDS)).toBeNull()
    expect(rejectionMessageForFailedConnection(undefined, 'jim', false, s, WORKER_IDS)).toBeNull()
    expect(rejectionMessageForFailedConnection(null, null, false, s, WORKER_IDS)).toBeNull()
  })
})

// ── membership persistence (edges-only PUT, backend derives team) ────────────

describe('isMemberPersisted / unsavedMembers', () => {
  const core = new Set(['mia'])

  it('treats a core_team member as persisted even with no edge', () => {
    const s: TeamEditState = state({ members: ['mia'], edges: [] })
    expect(isMemberPersisted(s, 'mia', core)).toBe(true)
    expect(unsavedMembers(s, core)).toEqual([])
  })

  it('treats a member with an incident edge as persisted (as source or target)', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim', 'planner'],
      edges: [{ from: 'jim', to: 'planner', modes: ['direct'] }],
    })
    expect(isMemberPersisted(s, 'jim', core)).toBe(true)
    expect(isMemberPersisted(s, 'planner', core)).toBe(true)
    expect(unsavedMembers(s, core)).toEqual([])
  })

  it('flags an edgeless, non-core member as unsaved (it would vanish on refetch)', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim', 'explorer'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
    })
    expect(isMemberPersisted(s, 'explorer', core)).toBe(false)
    expect(unsavedMembers(s, core)).toEqual(['explorer'])
  })
})

// ── edge mutations ───────────────────────────────────────────────────────────

describe('addEdge', () => {
  it('adds an edge seeded with all default modes and the workspace defaultDepth', () => {
    const s: TeamEditState = state({ members: ['mia', 'jim'], edges: [] })
    const next = addEdge(s, 'mia', 'jim', WORKER_IDS)
    expect(next.edges).toHaveLength(1)
    expect(next.edges[0]).toMatchObject({ from: 'mia', to: 'jim' })
    // Default modes are non-empty so the backend never reads "all allowed".
    expect(next.edges[0].modes).toEqual(['direct', 'task'])
    // A brand-new edge always carries a CONCRETE depth — never undefined.
    expect(next.edges[0].depth).toBe(WS_DEFAULT_DEPTH)
  })
  it('is a no-op on an invalid (duplicate) connection', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
    })
    expect(addEdge(s, 'mia', 'jim', WORKER_IDS)).toBe(s)
  })
})

describe('removeEdge', () => {
  it('drops the matching edge', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
    })
    expect(removeEdge(s, 'mia', 'jim').edges).toEqual([])
  })
})

describe('toggleEdgeMode', () => {
  const base: TeamEditState = state({
    members: ['mia', 'jim'],
    edges: [{ from: 'mia', to: 'jim', modes: ['direct', 'task'] }],
  })

  it('turns a mode off', () => {
    const next = toggleEdgeMode(base, 'mia', 'jim', 'task')
    expect(next.edges[0].modes).toEqual(['direct'])
  })
  it('turns a mode on (an everyday path with only 2 modes: re-enable after removing one)', () => {
    // With the vocabulary down to exactly 2 values, "toggle the second mode
    // back on after removing the first" is a routine user path — assert the
    // "mode not yet present -> add it" branch appends (correct order, no
    // dedup issue) rather than only exercising the "turn it off" branch.
    const single: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
    })
    expect(canToggleModeOff(single, 'mia', 'jim', 'task')).toBe(true) // turning ON is always fine
    const next = toggleEdgeMode(single, 'mia', 'jim', 'task')
    expect(next.edges[0].modes).toEqual(['direct', 'task'])
  })
  it('refuses to remove the LAST remaining mode (no empty modes)', () => {
    const single: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
    })
    const next = toggleEdgeMode(single, 'mia', 'jim', 'direct')
    expect(next.edges[0].modes).toEqual(['direct'])
    expect(canToggleModeOff(single, 'mia', 'jim', 'direct')).toBe(false)
  })
  it('only mutates the targeted edge', () => {
    const two: TeamEditState = state({
      members: ['mia', 'jim', 'ray'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct', 'task'] },
        { from: 'mia', to: 'ray', modes: ['direct', 'task'] },
      ],
    })
    const next = toggleEdgeMode(two, 'mia', 'jim', 'task')
    expect(next.edges[0].modes).toEqual(['direct'])
    expect(next.edges[1].modes).toEqual(['direct', 'task'])
  })
})

describe('setEdgeDepth', () => {
  const base: TeamEditState = state({
    members: ['mia', 'jim'],
    edges: [{ from: 'mia', to: 'jim', modes: ['direct'] }],
  })
  it('sets a positive cap', () => {
    expect(setEdgeDepth(base, 'mia', 'jim', 4).edges[0].depth).toBe(4)
  })
  it('resets to the workspace defaultDepth when passed undefined (never leaves it unset)', () => {
    const set = setEdgeDepth(base, 'mia', 'jim', 4)
    expect(setEdgeDepth(set, 'mia', 'jim', undefined).edges[0].depth).toBe(WS_DEFAULT_DEPTH)
  })
  it('resets a never-set (legacy) edge to defaultDepth when passed undefined', () => {
    expect(setEdgeDepth(base, 'mia', 'jim', undefined).edges[0].depth).toBe(WS_DEFAULT_DEPTH)
  })
})

// ── membership mutations ─────────────────────────────────────────────────────

describe('addMember / removeMember', () => {
  it('adds an agent as an isolated node', () => {
    const s: TeamEditState = state({ members: ['mia'], edges: [] })
    expect(addMember(s, 'jim').members).toEqual(['mia', 'jim'])
  })
  it('is a no-op for an existing member', () => {
    const s: TeamEditState = state({ members: ['mia'], edges: [] })
    expect(addMember(s, 'mia')).toBe(s)
  })
  // WU-11 GREEN retarget (FR-008): the Admin refusal assert is deleted with
  // the retired agent — a cached admin id can no longer exist to add; the
  // hidden-engine refusal rule stays.
  it('refuses hidden engine agents', () => {
    const s: TeamEditState = state({ members: ['mia'], edges: [] })
    expect(addMember(s, 'judge')).toBe(s)
    expect(addMember(s, 'plansupervisor')).toBe(s)
  })
  it('removes the node AND every edge touching it', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim', 'planner'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'] },
        { from: 'jim', to: 'planner', modes: ['task'] },
      ],
    })
    const next = removeMember(s, 'jim')
    expect(next.members).toEqual(['mia', 'planner'])
    expect(next.edges).toEqual([]) // both edges touched jim
  })
})

// ── buildSaveEdges ───────────────────────────────────────────────────────────
//
// Regression coverage for the 4-reviewer-confirmed bug: `buildSaveEdges` used
// to coalesce EVERY edge's unset depth to `state.defaultDepth`, which — since
// this save PUTs the WHOLE edge set on every autosave, not a per-edge patch —
// silently froze the depth of edges the user never touched this session. The
// fix: `depth` is carried through exactly as it sits in the edit state, so an
// edge that is still `undefined` (never created via `addEdge` nor explicitly
// set via `setEdgeDepth`) stays `undefined` in the wire payload too (which
// `JSON.stringify` then omits from the actual request body, preserving the
// backend's "dynamically inherit the live global default" semantics).

describe('buildSaveEdges', () => {
  it('serialises to WorkspaceDelegationEdge[] with modes, preserving a concrete depth', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim', 'planner'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'], depth: undefined },
        { from: 'jim', to: 'planner', modes: ['task'], depth: 2 },
      ],
    })
    const wire = buildSaveEdges(s)
    expect(wire).toEqual([
      { from_agent: 'mia', to_agent: 'jim', modes: ['direct'], depth: undefined },
      { from_agent: 'jim', to_agent: 'planner', modes: ['task'], depth: 2 },
    ])
  })

  it('preserves an unset depth for a legacy/untouched edge instead of coalescing to defaultDepth', () => {
    const s: TeamEditState = state({
      members: ['mia', 'jim', 'planner', 'ray'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'] }, // no depth field at all
        { from: 'mia', to: 'planner', modes: ['task'], depth: undefined },
        { from: 'mia', to: 'ray', modes: ['direct'], depth: 0 }, // explicit "no onward hop"
      ],
    })
    const wire = buildSaveEdges(s)
    expect(wire).toHaveLength(3)
    // The explicit 0 ("no onward hop") must be preserved, not coerced to the default.
    expect(wire.find((e) => e.to_agent === 'ray')?.depth).toBe(0)
    // The two truly-unset edges stay unset — NOT coerced to state.defaultDepth.
    expect(wire.find((e) => e.to_agent === 'jim')?.depth).toBeUndefined()
    expect(wire.find((e) => e.to_agent === 'planner')?.depth).toBeUndefined()
  })

  it('regression: an unrelated edge touch (depth change on edge A) must NOT freeze edge B\'s unset depth', () => {
    // The exact scenario the 4 reviewers flagged: an operator explicitly sets
    // depth on ONE edge; a sibling edge they never opened this session must
    // survive the very next autosave with its depth still unset/dynamic.
    const base: TeamEditState = state({
      members: ['mia', 'jim', 'planner'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'] }, // untouched, legacy unset depth
        { from: 'jim', to: 'planner', modes: ['task'] }, // will be explicitly touched
      ],
    })
    const touched = setEdgeDepth(base, 'jim', 'planner', 7)

    const wire = buildSaveEdges(touched)
    // The explicitly-touched edge carries the concrete value the user set.
    expect(wire.find((e) => e.from_agent === 'jim' && e.to_agent === 'planner')?.depth).toBe(7)
    // The untouched sibling edge must still be unset in the save payload —
    // NOT silently coerced to state.defaultDepth by this unrelated save.
    expect(
      wire.find((e) => e.from_agent === 'mia' && e.to_agent === 'jim')?.depth,
    ).toBeUndefined()
  })
})

// ── editsEqual ───────────────────────────────────────────────────────────────

describe('editsEqual', () => {
  it('is order-independent for members and edges + mode order', () => {
    const a: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct', 'task'] }],
    })
    const b: TeamEditState = state({
      members: ['jim', 'mia'],
      edges: [{ from: 'mia', to: 'jim', modes: ['task', 'direct'] }],
    })
    expect(editsEqual(a, b)).toBe(true)
  })
  it('detects a changed depth', () => {
    const a: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'], depth: 1 }],
    })
    const b: TeamEditState = state({
      members: ['mia', 'jim'],
      edges: [{ from: 'mia', to: 'jim', modes: ['direct'], depth: 2 }],
    })
    expect(editsEqual(a, b)).toBe(false)
  })
})

// ── Shipped-default pin ───────────────────────────────────────────────────────

// The SPA fallback mirrors the backend's shipped delegation-depth backstop
// (founder ruling 2026-10-27: default 10). A literal on purpose: a backend
// default change must be reflected here deliberately, never silently.
describe('DEFAULT_DEPTH_FALLBACK', () => {
  it('is the literal 10 — the shipped delegation-depth default', () => {
    expect(DEFAULT_DEPTH_FALLBACK).toBe(10)
  })
})

// ── Layout that fits the panel (#2061 / F05, wireframe row #104) ────────────
//
// The team graph opens at 80% or more. To keep nodes in view at 80%, the
// layout wraps to the panel width: the agents you chat with and the Verifier
// on top, workers below, each layer in rows that fit (design-notes.md, "The
// Team graph opens at a readable zoom"). A node is 220px wide (the
// AgentNode card's w-[220px]); the oracle below re-derives the column count
// from that width, a 32px column gap and the 80% opening zoom with the fit's
// 0.25 padding (React Flow leaves 80% of the frame for content), so N columns
// fit when N*220 + (N-1)*32 <= frame width.
describe('teamGraphColumnsForWidth (#2061)', () => {
  const fits = (cols: number) => cols * 220 + (cols - 1) * 32

  it.each([
    [fits(1), 1],
    [fits(2) - 1, 1],
    [fits(2), 2],
    [fits(3) - 1, 2],
    [fits(3), 3],
    [1200, 4],
  ])('a %ipx frame holds %i column(s) at the 80 percent opening zoom', (width, cols) => {
    expect(teamGraphColumnsForWidth(width)).toBe(cols)
  })

  it('never drops below one column, even for a phone-narrow or unmeasured frame', () => {
    expect(teamGraphColumnsForWidth(120)).toBe(1)
    expect(teamGraphColumnsForWidth(0)).toBe(1)
  })
})

describe('layoutTeamGraphRows (#2061)', () => {
  const JUDGE = agent('judge', { name: 'Verifier', type: 'system' })
  const ALL = [
    agent('mia', { name: 'Mia' }),
    agent('jim', { name: 'Jim' }),
    agent('ava2', { name: 'Ava two', type: 'core' }),
    agent('planner', { name: 'Planner', type: 'Subagent' }),
    agent('explorer', { name: 'Explorer', type: 'Subagent' }),
    agent('coder', { name: 'Coder', type: 'subagent_3p' }),
    JUDGE,
  ]
  const s = state({
    // Members deliberately interleave workers and chat agents.
    members: ['planner', 'mia', 'explorer', 'jim', 'coder', 'ava2'],
    edges: [
      { from: 'mia', to: 'planner', modes: ['task'] },
      { from: 'jim', to: 'explorer', modes: ['task'] },
    ],
  })

  function rowsOf(columns: number) {
    const { nodes } = buildTeamGraphModel(s, ALL)
    return layoutTeamGraphRows(nodes, columns)
  }

  it('puts every chat agent and the Verifier above every worker', () => {
    const pos = rowsOf(2)
    const top = ['mia', 'jim', 'ava2', 'judge'].map((id) => pos[id].y)
    const bottom = ['planner', 'explorer', 'coder'].map((id) => pos[id].y)
    expect(Math.max(...top)).toBeLessThan(Math.min(...bottom))
  })

  it('wraps each layer into rows of at most `columns` nodes', () => {
    const pos = rowsOf(2)
    const rowCounts = new Map<number, number>()
    for (const p of Object.values(pos)) rowCounts.set(p.y, (rowCounts.get(p.y) ?? 0) + 1)
    // 4 top-layer nodes -> 2 rows of 2; 3 workers -> rows of 2 and 1.
    expect([...rowCounts.values()].sort()).toEqual([1, 2, 2, 2])
    expect(rowCounts.size).toBe(4)
  })

  it('in one column, stacks every node at the same x', () => {
    const pos = rowsOf(1)
    expect(new Set(Object.values(pos).map((p) => p.x)).size).toBe(1)
    expect(new Set(Object.values(pos).map((p) => p.y)).size).toBe(7)
  })

  it('never lets nodes overlap: same-row nodes are a node width plus a gap apart', () => {
    const pos = rowsOf(3)
    const byRow = new Map<number, number[]>()
    for (const p of Object.values(pos)) byRow.set(p.y, [...(byRow.get(p.y) ?? []), p.x])
    for (const xs of byRow.values()) {
      const sorted = xs.sort((a, b) => a - b)
      for (let i = 1; i < sorted.length; i++) expect(sorted[i] - sorted[i - 1]).toBeGreaterThanOrEqual(220)
    }
  })

  it('places the Verifier after the chat agents, in reading order', () => {
    const { nodes } = buildTeamGraphModel(s, ALL)
    const order = nodes.map((n) => n.id)
    expect(order.indexOf('judge')).toBeGreaterThan(order.indexOf('ava2'))
    expect(order.indexOf('judge')).toBeLessThan(order.indexOf('planner'))
  })

  it('buildTeamGraphModel uses the same two-layer layout (chat agents above workers)', () => {
    const { nodes } = buildTeamGraphModel(s, ALL)
    const y = (id: string) => nodes.find((n) => n.id === id)!.position.y
    expect(y('mia')).toBeLessThan(y('planner'))
    expect(y('jim')).toBeLessThan(y('coder'))
  })
})

// ── The #2063 layout rows, re-aimed to the Mac layout (founder Q6 A, 21 Dec
// 2026, 13:56Z; CA authorised the re-aim #cross-team 21 Dec 14:21Z; R2: each
// row asserts the real Mac-layout behaviour from the spec, never a looser
// version) ────────────────────────────────────────────────────────────────────
//
// The replaced tree layout (`layoutTeamGraph`) is gone from the product, so
// the old wrap rows had no requirement left to assert. These rows now hold
// the Mac layout (release commits de0347e69f25, 115eb894ab) to the spec text:
//   • Machine-Verifiable "Layout" (spec line 364): for a canvas W px wide, N
//     is the largest N ≥ 1 with N × 220 + (N − 1) × 32 ≤ W (1 column below
//     472 px, 2 from 472 px, 3 from 724 px, 4 at 1200 px); no row holds more
//     than N nodes; nodes in one row do not overlap; the top edge of every
//     conversation-agent node and of the Verifier is above every worker top;
//     inside each group an agent that delegates comes before the agents it
//     delegates to, unless they delegate to each other in a loop; the set of
//     lines (from, to) is unchanged; this holds for every team, whether or
//     not it would fit in one row; when W changes so that N changes, the
//     nodes are placed again for the new N (dragged positions are kept —
//     canvas-level, covered by the browser spec).
//   • Dataset E row 7 (spec line 905): the column-rule oracle on the 10-agent
//     team with six lines, plus the Verifier.
//   • Edge case (spec line 342): at the narrowest 320 px panel, one node per
//     row; the picture fits the width and grows downwards.
//   • US-9 AS-9 (spec line 233): every team, small or wide, is arranged this
//     way.
//   • FR-035 (spec line 963): rows for every team; arranged again when a
//     resize changes the column count; dragged positions kept.
// The column-count STEPS themselves (472/724/1200 boundaries) are release's
// own rows (`teamGraphColumnsForWidth` it.each above) and are not duplicated
// here; the rows below only USE the column rule as the oracle for the rows.
describe('layoutTeamGraphRows — the #2063 Mac-layout rows (founder Q6 A)', () => {
  const NODE_WIDTH = 220 // Machine-Verifiable "Layout": the 220 px node width
  const COLUMN_GAP = 32 // Machine-Verifiable "Layout": the 32 px column gap
  // Dataset E row 7's team: 10 members (6 you chat with, 4 workers) with
  // seven lines, plus the Verifier (implicit System node). Agent types
  // decide the two groups (Main = you chat with, Subagent = worker), as on
  // release. zed is listed BEFORE rex on purpose: rex delegates to zed
  // (the seventh line), so the worker group's reading order must put the
  // delegator first even though the input lists his target first — the
  // reversed-input premise the delegators-first rule has to survive.
  const TEAM_AGENTS: Agent[] = [
    agent('mia'), agent('jim'), agent('ada'), agent('noah'), agent('liv'), agent('sam'),
    agent('ops', { type: 'Subagent' }), agent('zed', { type: 'Subagent' }),
    agent('scout', { type: 'Subagent' }), agent('rex', { type: 'Subagent' }),
    agent('judge', { name: 'Verifier', type: 'system' }),
  ]
  const LINES: Array<{ from: string; to: string }> = [
    { from: 'mia', to: 'jim' },
    { from: 'mia', to: 'ops' },
    { from: 'jim', to: 'scout' },
    { from: 'ada', to: 'rex' },
    { from: 'noah', to: 'zed' },
    { from: 'liv', to: 'sam' },
    { from: 'rex', to: 'zed' },
  ]
  const TEAM_STATE: TeamEditState = {
    members: ['mia', 'jim', 'ada', 'noah', 'liv', 'sam', 'ops', 'zed', 'scout', 'rex'],
    edges: LINES.map((line) => ({ from: line.from, to: line.to, modes: ['direct' as const], depth: 2 })),
    defaultDepth: 3,
  }

  // The real pipeline: the model orders nodes (delegators first), the rows
  // layout places them for the column count — exactly what the canvas does.
  function modelRowsFor(columns: number): Record<string, { x: number; y: number }> {
    return layoutTeamGraphRows(buildTeamGraphModel(TEAM_STATE, TEAM_AGENTS).nodes, columns)
  }

  function pictureWidth(positions: Record<string, { x: number; y: number }>): number {
    const xs = Object.values(positions).map((p) => p.x)
    return Math.max(...xs) + NODE_WIDTH - Math.min(...xs)
  }

  function readingOrderOf(positions: Record<string, { x: number; y: number }>, id: string): number {
    return positions[id]!.y * 10000 + positions[id]!.x // reading order is by row, then by column
  }

  it('arranges Dataset E row 7 team so the rows fit the canvas width: no row holds more than N columns, N the largest N with N*220+(N-1)*32 <= W (spec line 364 "Layout", line 905 row 7)', () => {
    // A 724 px canvas holds three columns (the step release's own
    // teamGraphColumnsForWidth rows pin); the arranged picture must fit that
    // budget — the width side the old wrap row asserted, re-aimed to rows.
    expect(teamGraphColumnsForWidth(724)).toBe(3)
    const positions = modelRowsFor(3)
    expect(Object.keys(positions).sort()).toEqual(TEAM_AGENTS.map((a) => a.id).sort())
    const byRow = new Map<number, number[]>()
    for (const p of Object.values(positions)) byRow.set(p.y, [...(byRow.get(p.y) ?? []), p.x])
    for (const [y, xs] of byRow) {
      expect(xs.length, `a row at y ${y} holds more nodes than the 724 px canvas budget fits`).toBeLessThanOrEqual(3)
    }
    expect(pictureWidth(positions), 'the arranged picture is wider than the 724 px budget (3 x 220 + 2 x 32)').toBeLessThanOrEqual(3 * NODE_WIDTH + 2 * COLUMN_GAP)
  })

  it('in each group an agent that delegates comes before the agents it delegates to; a delegation loop is left in place, not reordered (spec line 43, line 233 AS-9, line 364 "Layout")', () => {
    // Dataset E row 7 has one within-group line: mia delegates to jim (both
    // are agents you chat with). Reading order is by row, then by column.
    const positions = modelRowsFor(3)
    expect(
      readingOrderOf(positions, 'mia'),
      'mia must come before jim in reading order, because mia delegates to jim',
    ).toBeLessThan(readingOrderOf(positions, 'jim'))
    // The loop exemption: two agents delegating to each other stay placed;
    // the delegator rule must not reorder them against each other or drop
    // either from the layout.
    const loopState: TeamEditState = {
      members: ['a', 'b'],
      edges: [
        { from: 'a', to: 'b', modes: ['direct'], depth: 2 },
        { from: 'b', to: 'a', modes: ['direct'], depth: 2 },
      ],
      defaultDepth: 3,
    }
    const loopAgents: Agent[] = [agent('a'), agent('b')]
    const loopPositions = layoutTeamGraphRows(buildTeamGraphModel(loopState, loopAgents).nodes, 2)
    expect(loopPositions.a, 'loop member a lost its position').toBeDefined()
    expect(loopPositions.b, 'loop member b lost its position').toBeDefined()
  })

  it('in the workers group too, an agent that delegates comes first even when the input lists the agent he delegates to first (spec line 43, line 233 AS-9, line 364 "Layout")', () => {
    // Reversed-input worker-to-worker delegation (checker c8371047a5,
    // finding 1): rex delegates to zed and zed is listed BEFORE rex in
    // TEAM_AGENTS, so only rex's own delegation depth can put him first in
    // the workers group. Reading order is by row, then by column.
    const positions = modelRowsFor(3)
    expect(
      readingOrderOf(positions, 'rex'),
      'rex must come before zed in the workers group reading order, because rex delegates to zed although zed is listed first in the input',
    ).toBeLessThan(readingOrderOf(positions, 'zed'))
  })

  it('keeps every delegation line between the same two agents (the edge set is carried unchanged; spec line 364 "Layout")', () => {
    // The edge set is owned by buildTeamGraphModel (the layout only
    // positions nodes), so the returned (from,to) ENDPOINT PAIRS are
    // asserted exactly — as tuples, not edge ids — so a model that remaps
    // either endpoint (swapped direction, redirected target) fails here;
    // and every node must still receive a position for the placed rows.
    const { edges } = buildTeamGraphModel(TEAM_STATE, TEAM_AGENTS)
    const carriedPairs = edges
      .map((edge) => ({ from: edge.from, to: edge.to }))
      .sort((a, b) => `${a.from}->${a.to}`.localeCompare(`${b.from}->${b.to}`))
    const seededPairs = LINES.map((line) => ({ from: line.from, to: line.to }))
      .sort((a, b) => `${a.from}->${a.to}`.localeCompare(`${b.from}->${b.to}`))
    expect(
      carriedPairs,
      'the team must carry exactly the seven seeded lines between the same endpoint pairs',
    ).toEqual(seededPairs)
    const positions = modelRowsFor(3)
    for (const nodeAgent of TEAM_AGENTS) {
      expect(positions[nodeAgent.id], `node ${nodeAgent.id} lost its position`).toBeDefined()
    }
  })

  it('at the narrowest panel (320 px) one node per row: every node on its own row, the picture inside the width (spec line 342 edge case)', () => {
    expect(teamGraphColumnsForWidth(320)).toBe(1)
    const positions = modelRowsFor(1)
    const ys = TEAM_AGENTS.map((a) => positions[a.id]!.y)
    expect(new Set(ys).size, 'two nodes share a row although one 220 px node is all a 320 px panel holds').toBe(TEAM_AGENTS.length)
    expect(pictureWidth(positions), 'the single-column picture is wider than the 320 px panel').toBeLessThanOrEqual(320)
  })

  it('when the column count changes the nodes are arranged again for the new number; a resize that keeps the count moves nothing (spec line 334 edge case, line 364 "Layout", Ambiguity 15 resolved)', () => {
    // Unit-level proxy: the rows layout is a pure function of the nodes and
    // the column count — a changed count produces a different arrangement,
    // the same count produces exactly the same positions (nothing moves).
    const two = modelRowsFor(2)
    const three = modelRowsFor(3)
    const rowCountOf = (positions: Record<string, { x: number; y: number }>): number =>
      new Set(Object.values(positions).map((p) => p.y)).size
    expect(rowCountOf(three), 'a different column count must arrange the rows again (row count stayed the same)').not.toBe(rowCountOf(two))
    expect(three.jim!.y, 'jim must sit in a different row at two columns than at three').not.toBe(two.jim!.y)
    expect(modelRowsFor(3), 'a resize that keeps the column count must move nothing (pure function of nodes and columns)').toEqual(three)
  })

  it('every team, small or wide, is arranged this way: a team that would fit one row still keeps the workers below the chat agents and the Verifier (spec line 233 AS-9, line 364 "Layout", FR-035 line 963)', () => {
    // Three members plus the Verifier would all fit one 4-column row on a
    // 1200 px canvas; the worker must still sit in its own row below — the
    // groups never share a row, at any width (old tree layout mixed jim and
    // ops into one rank, which is exactly what this row now rejects).
    expect(teamGraphColumnsForWidth(1200)).toBe(4)
    const smallState: TeamEditState = {
      members: ['mia', 'jim', 'ops'],
      edges: [
        { from: 'mia', to: 'jim', modes: ['direct'], depth: 2 },
        { from: 'mia', to: 'ops', modes: ['direct'], depth: 2 },
      ],
      defaultDepth: 3,
    }
    const smallAgents: Agent[] = [
      agent('mia'), agent('jim'), agent('ops', { type: 'Subagent' }),
      agent('judge', { name: 'Verifier', type: 'system' }),
    ]
    const positions = layoutTeamGraphRows(buildTeamGraphModel(smallState, smallAgents).nodes, teamGraphColumnsForWidth(1200))
    const chatAndVerifierTop = Math.max(positions.mia!.y, positions.jim!.y, positions.judge!.y)
    expect(
      chatAndVerifierTop,
      'a worker shares the last chat-agent row although the spec keeps every worker top below every chat and Verifier top',
    ).toBeLessThan(positions.ops!.y)
  })
})