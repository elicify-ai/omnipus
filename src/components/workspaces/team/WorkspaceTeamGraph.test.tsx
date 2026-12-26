/**
 * Render + interaction tests for WorkspaceTeamGraph — the Team-tab delegation
 * canvas. React Flow needs a real ResizeObserver + element geometry, which jsdom
 * lacks, so we stub them before mounting (same shim as graph/GraphView.test).
 *
 * Asserts: a node per team agent, a labelled delegation edge per edge, and that
 * clicking an edge opens the inline editor where toggling a mode fires
 * onToggleMode with the right (from, to, mode).
 */

import { describe, it, expect, beforeAll, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { WorkspaceTeamGraph, type WorkspaceTeamGraphProps } from './WorkspaceTeamGraph'
// Namespace import so the CA-answer-A rows below can guard on the optional
// `teamMinimapWidth` export: it ships with the fix branch, not with this
// tree's release head, and its absence must fail loudly, never at import time.
import * as teamGraphModule from './WorkspaceTeamGraph'
import {
  buildTeamGraphModel,
  type TeamEditState,
} from './teamGraphModel'
import type { Agent } from '@/lib/api'
import { makeAgent } from '@/test/factories'

// React Flow only PAINTS edge paths once nodes are measured, which jsdom never
// does (the ResizeObserver stub in beforeAll is a no-op, so nodes stay
// `visibility: hidden` with no handle geometry) — a `.react-flow__edge` path
// element therefore never appears here. The load-bearing assertion is against
// the ACTUAL `edges` prop React Flow receives, captured by wrapping (not
// replacing) ReactFlow — the same technique GraphView.test.tsx uses.
const capturedEdgesCalls = vi.hoisted(
  () => [] as Array<Array<{ source: string; target: string }>>,
)
// Every viewport request the canvas makes (wrapping, not replacing, the real
// React Flow instance — same technique as graph/GraphView.test.tsx). jsdom
// never measures nodes, so a real fitView() silently does nothing here and
// the pill's percentage alone cannot show the opening zoom; the requests can.
const viewportRequests = vi.hoisted(
  () => [] as Array<{ kind: 'fitView'; minZoom?: number } | { kind: 'setViewport'; zoom: number }>,
)
const capturedNodesCalls = vi.hoisted(
  () => [] as Array<Array<{ id: string; position: { x: number; y: number } }>>,
)
vi.mock('@xyflow/react', async () => {
  const actual = await vi.importActual<typeof import('@xyflow/react')>('@xyflow/react')
  return {
    ...actual,
    ReactFlow: (props: React.ComponentProps<typeof actual.ReactFlow>) => {
      capturedEdgesCalls.push((props.edges ?? []) as Array<{ source: string; target: string }>)
      capturedNodesCalls.push((props.nodes ?? []) as Array<{ id: string; position: { x: number; y: number } }>)
      return <actual.ReactFlow {...props} />
    },
    useReactFlow: (...args: Parameters<typeof actual.useReactFlow>) => {
      const real = actual.useReactFlow(...args)
      return {
        ...real,
        fitView: (options?: Parameters<typeof real.fitView>[0]) => {
          viewportRequests.push({ kind: 'fitView', minZoom: options?.minZoom })
          return real.fitView(options)
        },
        setViewport: (...vp: Parameters<typeof real.setViewport>) => {
          viewportRequests.push({ kind: 'setViewport', zoom: vp[0].zoom })
          return real.setViewport(...vp)
        },
      }
    },
  }
})

// AgentDelegatePicker itself is unit-tested (candidate filtering, selection,
// empty state) in AgentDelegatePicker.test.tsx against explicit props. Here
// we only need to prove WORKSPACETEAMGRAPH → AgentNode → AgentDelegatePicker
// wiring: that the canvas-global state (nodes/editState/workerIds/onDelegate)
// reaches the picker via TeamGraphCanvasContext and that invoking `onDelegate`
// runs through the SAME `handleConnect` path a canvas drag uses. A minimal
// stub avoids fighting Radix's portal-based DropdownMenu inside a jsdom
// ReactFlow canvas (which needs its own heavy geometry stubbing already).
vi.mock('./AgentDelegatePicker', () => ({
  AgentDelegatePicker: ({
    source,
    nodes,
    onDelegate,
  }: {
    source: { id: string }
    nodes: { id: string }[]
    onDelegate: (from: string, to: string) => void
  }) => {
    // Mirror the real picker's own exclusion of the source from the target
    // list, so this stub also proves `nodes` (canvas-global) reached the
    // component via context rather than being empty/stale.
    const target = nodes.find((n) => n.id !== source.id)
    return (
      <button
        type="button"
        data-testid={`mock-delegate-${source.id}`}
        disabled={!target}
        onClick={() => target && onDelegate(source.id, target.id)}
      >
        Delegate
      </button>
    )
  },
}))

// ── #2063 RED additions (lane T): capture the OPENING-FIT options ────────────
// US-9 / FR-030: the team graph's opening fit must carry the #2061 legibility
// floor (minZoom 0.8, the task graph's own floor reused) inside its
// fitViewOptions — the hook then applies the caller's options unmodified
// (zoomable-view-canvas.tsx, proven there). R20 (Mac layout, founder Q6 A):
// the Team graph's opening view no longer goes through this hook — the
// component frames the opening itself (the getViewportForBounds capture in
// the @xyflow/react mock above is the jsdom-visible oracle now). The wrap is
// kept: it is inert for the rows below (the pill reads React Flow's own
// store, not this hook), and the rounds up to r19 asserted through it.
const openingFitCalls = vi.hoisted(() => [] as Array<unknown>)
vi.mock('@/lib/zoomable-view-canvas', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/zoomable-view-canvas')>()
  return {
    ...actual,
    useZoomableCanvasOpeningFit: (fitViewOptions?: unknown): void => {
      openingFitCalls.push(fitViewOptions)
    },
  }
})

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
  // The canvas-frame measurement the mini-map visibility check reads (this
  // canvas's own ResizeObserver-on-canvasDomRef effect) uses
  // clientWidth/clientHeight, not offsetWidth/offsetHeight — jsdom defaults
  // both to 0, which would make every test's "frame" 0x0 and the mini-map
  // show unconditionally. Stubbed to a generously large frame so the DEFAULT
  // across this file is "no mini-map"; the dedicated mini-map test below
  // shrinks it back down.
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: 800 })
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, value: 600 })
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0, y: 0, width: 220, height: 92, top: 0, left: 0, right: 220, bottom: 92, toJSON: () => ({}),
  } as DOMRect)
})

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

const AGENTS: Agent[] = [
  agent('mia', { name: 'Mia' }),
  agent('jim', { name: 'Jim' }),
  agent('planner', { name: 'Planner', type: 'Subagent' }),
]
const WORKER_IDS = new Set(['planner'])

const STATE: TeamEditState = {
  members: ['mia', 'jim', 'planner'],
  edges: [
    { from: 'mia', to: 'jim', modes: ['direct'] },
    { from: 'jim', to: 'planner', modes: ['task'], depth: 2 },
  ],
  defaultDepth: 3,
}

function renderGraph(overrides: Partial<Parameters<typeof WorkspaceTeamGraph>[0]> = {}) {
  const model = buildTeamGraphModel(STATE, AGENTS)
  const props = {
    nodes: model.nodes,
    edges: model.edges,
    workerIds: WORKER_IDS,
    editState: STATE,
    defaultDepth: model.defaultDepth,
    onConnect: vi.fn(),
    onToggleMode: vi.fn(),
    onSetDepth: vi.fn(),
    onDeleteEdge: vi.fn(),
    onRemoveMember: vi.fn(),
    onRejectConnection: vi.fn(),
    onOpenAgent: vi.fn(),
    ...overrides,
  }
  const utils = render(<WorkspaceTeamGraph {...props} />)
  return { props, ...utils }
}

describe('WorkspaceTeamGraph — nodes', () => {
  it('renders a node for each team agent with its name', () => {
    renderGraph()
    expect(screen.getByTestId('team-node-mia')).toBeInTheDocument()
    expect(screen.getByTestId('team-node-jim')).toBeInTheDocument()
    expect(screen.getByTestId('team-node-planner')).toBeInTheDocument()
    expect(screen.getByText('Mia')).toBeInTheDocument()
    expect(screen.getByText('Planner')).toBeInTheDocument()
  })

  it('lets a worker node be a delegation source (bounded delegation, not tier-gated)', () => {
    // Workers can now START edges — the backend seeds Planner→Researcher, both
    // workers — so a worker node gets a source handle just like a Main agent.
    renderGraph()
    expect(screen.getByTestId('team-node-mia').getAttribute('data-can-source')).toBe('true')
    expect(screen.getByTestId('team-node-planner').getAttribute('data-can-source')).toBe('true')
  })

  it('renders a source handle on the worker node so it can start a delegation edge', () => {
    const { container } = renderGraph()
    const planner = screen.getByTestId('team-node-planner')
    // React Flow source handles carry the `.react-flow__handle-bottom` class
    // (our source dot sits at Position.Bottom). A worker must have one now.
    expect(planner.querySelector('.source')).not.toBeNull()
    // Sanity: the canvas still mounts.
    expect(container.querySelector('[data-testid="team-graph-canvas"]')).not.toBeNull()
  })

  it('renders the canvas with the shared ZoomPill (not React Flow\'s own <Controls>)', () => {
    const { container } = renderGraph()
    expect(screen.getByTestId('team-graph-canvas')).toBeInTheDocument()
    expect(screen.getByTestId('zoomable-view-zoom-out')).toBeInTheDocument()
    expect(screen.getByTestId('zoomable-view-percent')).toBeInTheDocument()
    expect(screen.getByTestId('zoomable-view-zoom-in')).toBeInTheDocument()
    expect(container.querySelector('.react-flow__controls')).toBeNull()
  })
})

// ── ZoomableView canvas migration (C3 phase 2, D18) ─────────────────────────
describe('WorkspaceTeamGraph — the shared ZoomPill replaces React Flow\'s own <Controls>', () => {
  it('the percent menu offers Fit and 100% (no Zoom-to-selection assumption baked in beyond what the shared hook always returns)', async () => {
    renderGraph()
    const user = userEvent.setup()

    await user.click(screen.getByTestId('zoomable-view-percent'))

    expect(screen.getByTestId('zoomable-view-menu-fit')).toBeInTheDocument()
    expect(screen.getByTestId('zoomable-view-menu-100')).toBeInTheDocument()
  })

  it('clicking zoom-in moves the reported percentage up from its starting value', async () => {
    renderGraph()
    const user = userEvent.setup()
    const readPercent = () =>
      Number(screen.getByTestId('zoomable-view-percent').textContent?.replace('%', ''))
    const before = readPercent()

    await user.click(screen.getByTestId('zoomable-view-zoom-in'))

    expect(readPercent()).toBeGreaterThan(before)
  })
})

// ── Mini-map shows only when content exceeds the frame (D18) ───────────────
// The team graph previously had NO mini-map at all — this is new coverage,
// not a migration of an old assertion.
describe('WorkspaceTeamGraph — mini-map shows only when content exceeds the frame (D18)', () => {
  it('renders no mini-map inside the generously-sized default frame', () => {
    const { container } = renderGraph()
    expect(container.querySelector('.react-flow__minimap')).toBeNull()
  })

  it('renders the mini-map once the frame is smaller than the content', () => {
    const prevWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!
    const prevHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientHeight')!
    // D18 (CA 21:16Z, canvas width only). Round-12 correction (lead 21:53Z,
    // G4): the round-11 comment wrongly assumed a 0×0 pill in jsdom — this
    // file's beforeAll stubs HTMLElement.prototype.offsetWidth = 800, so the
    // pill MEASURES 800 px wide and a 400 px canvas leaves room
    // 400 − 800 − 8 < 0, below the 132 px floor, drawing no mini-map. The
    // faked canvas width is 1000: room = 1000 − 800 − 8 − 0 = 192 ≥ 132
    // (pill right edge 800 at the jsdom origin, inset 0). Height stays 5 so
    // the content still exceeds the frame (contentExceedsFrame is an OR on
    // width/height) and the drawn side of this test is unchanged.
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: 1000 })
    Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, value: 5 })
    try {
      const { container } = renderGraph()
      expect(container.querySelector('.react-flow__minimap')).not.toBeNull()
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', prevWidth)
      Object.defineProperty(HTMLElement.prototype, 'clientHeight', prevHeight)
    }
  })

  it('FR-032a: below the floor (room 131 < 132) no mini-map is drawn even when the content exceeds the frame; at the floor (room 132) it is drawn', () => {
    // FR-032a spec values, oracle-independent: room = canvas − pillRight − 8
    // − inset, and the mini-map is drawn only at room ≥ 132 — the floor is
    // inclusive, below it none is drawn EVEN THOUGH the content exceeds the
    // frame. This file's stubs fix the other two inputs: the zoom panel
    // measures offsetWidth 800 at the jsdom origin (offsetLeft 0), so
    // pillRight = 800 and inset = 0 — a canvas of 939 gives room 131 (one
    // below the floor) and 940 gives room 132 (exactly at it). The height
    // fake keeps the stub-measured content (220 × 516: every element's
    // getBoundingClientRect is stubbed 220 × 92; the mia → jim → planner
    // chain lays out one node per rank, so height = 24 + 92 + 96 + 92 + 96
    // + 92 + 24) bigger than the frame on the height axis, so the content
    // condition alone is satisfied and ONLY the floor can keep the mini-map
    // hidden — a render gate that ignores the room floor (e.g. the R5
    // auditor's surviving mutant M4, `minimapWidth > 0 &&` → `true &&`)
    // draws below the floor and fails the first assertion. The at-floor
    // render is the control: it proves this setup can see the mini-map when
    // the floor allows it.
    const prevWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!
    const prevHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientHeight')!
    try {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: 939 })
      Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, value: 5 })
      const belowFloor = renderGraph()
      expect(belowFloor.container.querySelector('.react-flow__minimap')).toBeNull()
      belowFloor.unmount()
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: 940 })
      const atFloor = renderGraph()
      expect(atFloor.container.querySelector('.react-flow__minimap')).not.toBeNull()
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', prevWidth)
      Object.defineProperty(HTMLElement.prototype, 'clientHeight', prevHeight)
    }
  })
})

// ── teamMinimapWidth — the FR-032a width decision as a pure function ──────
// CA answer A (#cross-team 1583238058726269132) moves the exact 132 px floor
// to unit level: the fix branch exports
// `teamMinimapWidth(canvasWidth, pillRight, panelInset)` from
// WorkspaceTeamGraph.tsx, and these rows pin the spec's decision values —
// room 131 → none drawn, room 132 → drawn at the room width, room 250 →
// capped at 200. The inputs are computed here from the spec's FR-032a
// formula (room = canvas − pillRight − 8 − inset) with fixed pill/inset
// stand-in numbers, and every expected value comes from the spec, never
// from the component. The export does not exist at the release head this
// tree is on — until it ships, these rows fail loudly (BLOCKED), per the
// missing-implementation rule (never a silent skip).
describe('WorkspaceTeamGraph — teamMinimapWidth decides the FR-032a mini-map width (CA answer A)', () => {
  const PILL_RIGHT = 100 // stand-in for the pill's right edge on the canvas
  const PANEL_INSET = 12 // stand-in for the pill's left inset
  // FR-032a solved for the canvas width: room = canvas − pillRight − 8 − inset
  const canvasForRoom = (room: number) => room + PILL_RIGHT + 8 + PANEL_INSET

  const widthFor = (canvasWidth: number): number => {
    const fn = (teamGraphModule as {
      teamMinimapWidth?: (canvasWidth: number, pillRight: number, panelInset: number) => number
    }).teamMinimapWidth
    expect(
      fn,
      'BLOCKED: WorkspaceTeamGraph does not export teamMinimapWidth(canvasWidth, pillRight, panelInset) — required by CA answer A',
    ).toBeTypeOf('function')
    return fn!(canvasWidth, PILL_RIGHT, PANEL_INSET)
  }

  it('at the 132 px floor: room 131 draws none, room 132 draws at the room width', () => {
    const below = canvasForRoom(131)
    const at = canvasForRoom(132)
    // Pin the formula itself so a mistyped stand-in constant cannot smuggle
    // a wrong canvas width past the expectations below.
    expect(below).toBe(251)
    expect(at).toBe(252)
    expect(widthFor(below), 'spec FR-032a: below the 132 px floor nothing is drawn').toBe(0)
    expect(widthFor(at), 'spec FR-032a: at the floor the drawn width IS the room').toBe(132)
  })

  it('at room 250 the width is capped at 200', () => {
    const canvas = canvasForRoom(250)
    expect(canvas).toBe(370)
    expect(widthFor(canvas), 'spec FR-032a: the mini-map never exceeds 200 px').toBe(200)
  })
})

// ── Zoom keyboard shortcuts do not hijack the depth editor (regression) ────
// EdgeModeEditor.tsx's depth field is a real `<input type="number">` where a
// user legitimately types "0" or "1" — D18's `+ − 0 1` shortcuts must not
// fire while that field is focused. WorkspaceTeamGraph.tsx's
// `handleCanvasKeyDown` guards every canvas keydown with
// `target.closest('input, textarea, select, [contenteditable="true"]')`
// before running the shortcut. The real depth input's own edge-label DOM
// never paints in this jsdom harness (see the "edges" describe block above:
// "React Flow only paints individual edge label DOM after nodes are
// measured, which jsdom does not do" — that interaction is covered instead
// by EdgeModeEditor.test.tsx), so this proves the CANVAS-LEVEL guard itself
// against a real `<input>` placed inside the canvas, rather than depending on
// DOM this harness cannot render.
describe('WorkspaceTeamGraph — zoom keyboard shortcuts do not hijack typing in an editable field', () => {
  it('a digit keydown on a real <input> inside the canvas does not change the reported zoom percent', () => {
    const { container } = renderGraph()
    const readPercent = () =>
      Number(screen.getByTestId('zoomable-view-percent').textContent?.replace('%', ''))
    const before = readPercent()

    const input = document.createElement('input')
    input.setAttribute('type', 'number')
    container.querySelector('[data-testid="team-graph-canvas"]')!.appendChild(input)

    fireEvent.keyDown(input, { key: '1' })

    expect(readPercent()).toBe(before)
    input.remove()
  })
})

describe('WorkspaceTeamGraph — edges', () => {
  // React Flow only paints individual edge label DOM after nodes are measured,
  // which jsdom does not do — so we assert the edges layer was handed the edges
  // (mirrors graph/GraphView.test.tsx). The edge-editor interaction itself is
  // tested deterministically against EdgeModeEditor in EdgeModeEditor.test.tsx,
  // and the edge model in teamGraphModel.test.ts.
  it('mounts the React Flow edge layer for a graph with delegation edges', () => {
    const { container } = renderGraph()
    expect(container.querySelector('.react-flow__edges')).not.toBeNull()
    expect(container.querySelector('.react-flow__viewport')).not.toBeNull()
  })

  it('renders no nodes / no canvas crash for an empty graph', () => {
    renderGraph({ nodes: [], edges: [] })
    expect(screen.getByTestId('team-graph-canvas')).toBeInTheDocument()
    expect(screen.queryByTestId('team-node-mia')).toBeNull()
  })
})

// ── Delegate picker wiring (context refactor regression) ────────────────────
//
// TeamGraphCanvasContext now carries `allNodes`/`editState`/`workerIds`/
// `onDelegate` from WorkspaceTeamGraphInner down to AgentNode ->
// AgentDelegatePicker, replacing the old per-node `data` copies. This proves
// the plumbing survived the refactor: the mocked picker only receives
// `nodes`/`onDelegate` via context (see the module mock above), and invoking
// it runs through the exact same `handleConnect` (validateConnection ->
// onConnect / onRejectConnection) a canvas drag uses — no separate mutation
// path for the keyboard route.
// ── AgentNode keyboard guard (bubbling hijack regression) ────────────────────
//
// AgentNode's onClick already skips clicks landing on a Handle or an
// action button (data-node-action="edit"/"remove"/"delegate") — those have
// their own behaviour. onKeyDown lacked the same guard: Enter/Space on a
// focused action button (e.g. Remove) bubbled up to the node's own
// onKeyDown, which preventDefault()'d the event and called onOpenAgent
// instead of running the action the user actually focused — making keyboard
// Remove impossible.
describe('WorkspaceTeamGraph — AgentNode keyboard guard (bubbling hijack regression)', () => {
  it('Enter on the node Remove button removes the member, and does NOT open the agent', async () => {
    const { props } = renderGraph()
    // jim is a regular member, so its Remove button is rendered (members are
    // never shielded from removal — there is no default agent any more).
    // getByLabelText, not getByRole: React Flow's node wrapper renders with
    // `visibility: hidden` in jsdom (nodes are never "measured" without a
    // real layout engine — see the module's own ResizeObserver/geometry
    // stubs above), which getByRole's default accessible-tree filtering
    // excludes; getByLabelText does not filter on visibility.
    //
    // The Remove button is a native <button> with no onKeyDown of its own —
    // it relies on the browser's native Enter-activation (firing a click),
    // which user-event's keyboard() API faithfully simulates (including
    // respecting preventDefault from an ancestor's bubbled handler) —
    // fireEvent.keyDown alone does not.
    const removeButton = screen.getByLabelText('Remove Jim from team')
    const user = userEvent.setup()
    removeButton.focus()
    await user.keyboard('{Enter}')

    expect(props.onRemoveMember).toHaveBeenCalledWith('jim')
    expect(props.onOpenAgent).not.toHaveBeenCalled()
  })

  it('Enter on the node body itself still opens the agent (guard only blocks handle/action-button bubbles)', () => {
    const { props } = renderGraph()
    const node = screen.getByTestId('team-node-jim')
    fireEvent.keyDown(node, { key: 'Enter' })

    expect(props.onOpenAgent).toHaveBeenCalledWith('jim')
    expect(props.onRemoveMember).not.toHaveBeenCalled()
  })
})

// ── Implicit System agent node (the Judge, ADR-049 D3) ──────────────────────
//
// Operator-reported: the Judge "looks absent" from the Team tab because
// pkg/workspace/find_for_agent.go's isImplicitMember resolves System-agent
// membership implicitly for EVERY workspace (never via core_team). Rendered
// as a non-removable, non-editable, non-connectable node with a muted
// "Verifier" badge — see teamGraphModel.test.ts for the render-only /
// never-persisted guarantee at the model layer.
describe('WorkspaceTeamGraph — implicit System agent node (Judge, ADR-049 D3)', () => {
  const JUDGE = agent('judge', { name: 'Judge', type: 'system' })
  const AGENTS_WITH_JUDGE = [...AGENTS, JUDGE]

  function renderGraphWithJudge(overrides: Partial<Parameters<typeof WorkspaceTeamGraph>[0]> = {}) {
    const model = buildTeamGraphModel(STATE, AGENTS_WITH_JUDGE)
    const props = {
      nodes: model.nodes,
      edges: model.edges,
      workerIds: WORKER_IDS,
      editState: STATE,
      defaultDepth: model.defaultDepth,
      onConnect: vi.fn(),
      onToggleMode: vi.fn(),
      onSetDepth: vi.fn(),
      onDeleteEdge: vi.fn(),
      onRemoveMember: vi.fn(),
      onRejectConnection: vi.fn(),
      onOpenAgent: vi.fn(),
      ...overrides,
    }
    const utils = render(<WorkspaceTeamGraph {...props} />)
    return { props, ...utils }
  }

  it('renders a node for the Judge with the muted "Verifier" badge', () => {
    renderGraphWithJudge()
    const judgeNode = screen.getByTestId('team-node-judge')
    expect(judgeNode).toHaveAttribute('data-implicit', 'true')
    expect(screen.getByText('Judge')).toBeInTheDocument()
    expect(screen.getByTestId('team-node-implicit-badge-judge')).toHaveTextContent(
      'Verifier — implicit member of every workspace',
    )
  })

  it('renders no remove or edit affordance on the Judge node (non-removable, non-editable)', () => {
    renderGraphWithJudge()
    const judgeNode = screen.getByTestId('team-node-judge')
    expect(judgeNode.querySelector('[aria-label="Remove Judge from team"]')).toBeNull()
    expect(judgeNode.querySelector('[aria-label="Edit Judge"]')).toBeNull()
    expect(judgeNode.querySelector('[data-testid="mock-delegate-judge"]')).toBeNull()
  })

  it('renders no connection handle on the Judge node — it can never be a delegation source or target', () => {
    renderGraphWithJudge()
    const judgeNode = screen.getByTestId('team-node-judge')
    expect(judgeNode.querySelector('.react-flow__handle')).toBeNull()
  })

  it('the Judge node is not clickable — no role=button, no tabIndex, click is a no-op', () => {
    const { props } = renderGraphWithJudge()
    const judgeNode = screen.getByTestId('team-node-judge')
    expect(judgeNode.getAttribute('role')).toBeNull()
    expect(judgeNode.getAttribute('tabindex')).toBeNull()
    fireEvent.click(judgeNode)
    expect(props.onOpenAgent).not.toHaveBeenCalled()
  })
})

describe('WorkspaceTeamGraph — delegate picker wiring', () => {
  it('a keyboard delegation that closes a cycle is rejected before onConnect', () => {
    const { props } = renderGraph()
    // mia -> jim -> planner already exists, so planner -> mia closes a cycle.
    fireEvent.click(screen.getByTestId('mock-delegate-planner'))
    expect(props.onConnect).not.toHaveBeenCalled()
    expect(props.onRejectConnection).toHaveBeenCalledWith('That delegation would create a cycle.')
  })

  it('an invalid keyboard delegation is rejected through the same validateConnection path (no edge added)', () => {
    const { props } = renderGraph()
    // mia -> jim already exists in STATE; the mock picker's first-other-node
    // target for mia is jim, so this exercises the rejection branch of
    // handleConnect instead of a bypassed/duplicated mutation.
    fireEvent.click(screen.getByTestId('mock-delegate-mia'))
    expect(props.onConnect).not.toHaveBeenCalled()
    expect(props.onRejectConnection).toHaveBeenCalledWith('That delegation edge already exists.')
  })
})

// ── Seeded self-edge reaches the canvas edge layer (U5a ruling) ──────────────
//
// The backend now seeds a self-edge for every non-system agent (founder ruling
// DESIGN-RULING-delegation-20261009, U5a), and the operator must be able to SEE
// it on the canvas. validateConnection no longer rejects a self-edge, so it
// flows through the ordinary edge pipeline. jsdom cannot PAINT the path (see
// the captured-edges note at the top of this file), so the load-bearing proof
// is that React Flow RECEIVES the self-edge in its `edges` prop — the layer
// immediately below its viewport. Removal is proven at the model layer
// (teamGraphModel.test.ts, removeEdge) — the editor's delete path is identical
// for a self-edge and any other edge.
describe('WorkspaceTeamGraph — seeded self-edge reaches React Flow', () => {
  const SELF_EDGE_STATE: TeamEditState = {
    members: ['mia', 'jim'],
    edges: [
      { from: 'mia', to: 'mia', modes: ['direct'] },
      { from: 'mia', to: 'jim', modes: ['task'], depth: 2 },
    ],
    defaultDepth: 3,
  }

  it('hands the seeded self-edge (mia -> mia) to React Flow alongside the ordinary edge', () => {
    capturedEdgesCalls.length = 0
    const model = buildTeamGraphModel(SELF_EDGE_STATE, AGENTS)
    render(
      <WorkspaceTeamGraph
        nodes={model.nodes}
        edges={model.edges}
        workerIds={WORKER_IDS}
        editState={SELF_EDGE_STATE}
        defaultDepth={model.defaultDepth}
        onConnect={vi.fn()}
        onToggleMode={vi.fn()}
        onSetDepth={vi.fn()}
        onDeleteEdge={vi.fn()}
        onRemoveMember={vi.fn()}
        onRejectConnection={vi.fn()}
        onOpenAgent={vi.fn()}
      />,
    )
    const renderedEdges = capturedEdgesCalls.at(-1) ?? []
    // The self-edge is NOT filtered out anywhere on the way to React Flow.
    expect(renderedEdges.some((e) => e.source === 'mia' && e.target === 'mia')).toBe(true)
    // And it did not displace the ordinary edge beside it.
    expect(renderedEdges).toHaveLength(2)
  })
})

// ── Opening zoom and panel-width layout (#2061 / F05, wireframe row #104) ──
// The team graph opened at its true fit with no floor: 21-30% in a docked
// panel, unreadable. It now opens at 80% or more, like the task graph, with
// the layout wrapped to the panel width; what does not fit is panned to.
describe('WorkspaceTeamGraph — opens readable in a narrow panel (#2061)', () => {
  const BIG_AGENTS: Agent[] = [
    agent('mia', { name: 'Mia' }),
    agent('jim', { name: 'Jim' }),
    agent('gp', { name: 'General', type: 'core' }),
    agent('ana', { name: 'Ana' }),
    agent('planner', { name: 'Planner', type: 'Subagent' }),
    agent('explorer', { name: 'Explorer', type: 'Subagent' }),
    agent('researcher', { name: 'Researcher', type: 'Subagent' }),
    agent('coder', { name: 'Coder', type: 'subagent_3p' }),
  ]
  const BIG_STATE: TeamEditState = {
    members: BIG_AGENTS.map((a) => a.id),
    edges: [
      { from: 'mia', to: 'planner', modes: ['task'] },
      { from: 'jim', to: 'explorer', modes: ['task'] },
      { from: 'gp', to: 'researcher', modes: ['direct'] },
    ],
    defaultDepth: 3,
  }

  function withFrame(width: number, height: number, run: () => void) {
    const prevWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth')!
    const prevHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientHeight')!
    Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: width })
    Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, value: height })
    try {
      run()
    } finally {
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', prevWidth)
      Object.defineProperty(HTMLElement.prototype, 'clientHeight', prevHeight)
    }
  }

  function renderBig() {
    const model = buildTeamGraphModel(BIG_STATE, BIG_AGENTS)
    return renderGraph({
      nodes: model.nodes,
      edges: model.edges,
      editState: BIG_STATE,
      workerIds: new Set(['planner', 'explorer', 'researcher', 'coder']),
    })
  }

  const readPercent = () =>
    Number(screen.getByTestId('zoomable-view-percent').textContent?.replace('%', ''))

  // The opening frame is the first viewport request after mount. Its zoom
  // floor must be 80%: a setViewport at >= 0.8, or a fitView whose minZoom
  // is >= 0.8. A fitView with no floor is the 21-30% bug.
  function expectOpeningAtLeast80() {
    expect(viewportRequests.length).toBeGreaterThan(0)
    const opening = viewportRequests[0]
    const floor = opening.kind === 'setViewport' ? opening.zoom : (opening.minZoom ?? 0)
    expect(floor).toBeGreaterThanOrEqual(0.8)
  }

  it.each([
    ['a phone-narrow 360px', 360, 640],
    ['a docked 480px', 480, 700],
  ])('opens at 80 percent or more in %s panel, with eight agents', async (_label, width, height) => {
    viewportRequests.length = 0
    withFrame(width, height, () => {
      renderBig()
    })
    await waitFor(() => expectOpeningAtLeast80())
    // And the zoom the user sees agrees with the request.
    await waitFor(() => expect(readPercent()).toBeGreaterThanOrEqual(80))
  })

  it('Fit still reaches the true fit below 80%: the floor bounds only the opening', async () => {
    withFrame(360, 640, () => {
      renderBig()
    })
    viewportRequests.length = 0
    const user = userEvent.setup()
    await user.click(screen.getByTestId('zoomable-view-percent'))
    await user.click(screen.getByTestId('zoomable-view-menu-fit'))
    const fit = viewportRequests.find((r) => r.kind === 'fitView')
    expect(fit).toBeDefined()
    expect((fit as { minZoom?: number }).minZoom ?? 0).toBeLessThan(0.8)
  })

  it('lays the nodes out to the panel width: one column in a 360px panel, chat agents above workers', async () => {
    capturedNodesCalls.length = 0
    withFrame(360, 640, () => {
      renderBig()
    })
    await waitFor(() => {
      const last = capturedNodesCalls[capturedNodesCalls.length - 1]
      expect(new Set(last.map((n) => n.position.x)).size).toBe(1)
    })
    const last = capturedNodesCalls[capturedNodesCalls.length - 1]
    const y = (id: string) => last.find((n) => n.id === id)!.position.y
    const chatYs = ['mia', 'jim', 'gp', 'ana'].map(y)
    const workerYs = ['planner', 'explorer', 'researcher', 'coder'].map(y)
    expect(Math.max(...chatYs)).toBeLessThan(Math.min(...workerYs))
  })

  it('uses more columns when the panel is wider (a 760px panel holds three)', async () => {
    capturedNodesCalls.length = 0
    withFrame(760, 700, () => {
      renderBig()
    })
    await waitFor(() => {
      const last = capturedNodesCalls[capturedNodesCalls.length - 1]
      expect(new Set(last.map((n) => n.position.x)).size).toBe(3)
    })
  })
})

// ══ #2063 lane T additions — US-7: search and Kind fade non-matching nodes ══
//
// Founder Q2063-1 B: the shared search and Kind filter sit above BOTH views;
// on the Graph, agents that do not match are shown FADED, never removed or
// moved (the graph is an editor). Oracles, all from the spec:
//   • Machine-Verifiable "Graph fade": a faded node renders with computed
//     opacity between 0.30 and 0.50 (wireframe 0.35); a matching node, any
//     node with no active filter, the Verifier node and Omnipus's node render
//     at opacity 1; a faded node with focus or hover renders at opacity 1.
//   • FR-005/FR-021: matching covers name, role label (ROLE_VOCABULARY) and,
//     for unknown/deleted members, the id — NOT model text and NOT the node's
//     type subtitle (Dataset D rows 7/9).
//   • FR-022: the Verifier (System) node and Omnipus's own node are never
//     faded and never counted (Dataset D rows 5/8, CA-3).
//   • Dataset D over Dataset A (+ the Verifier) drives every row below.
//
// jsdom contract for the fade style: the node element carries the faded
// opacity INLINE (the wireframe's tNode does `opacity:.35` inline), because
// jsdom resolves no stylesheet classes — a class-only fade would be invisible
// to this harness and to every other jsdom consumer. In a browser the computed
// value then equals the inline one, which is what the spec's band bounds.
//
// Prop contract fixed for lane F: WorkspaceTeamGraph gains
//   filter?: { search: string; kind: 'all' | 'conversation' | 'worker' }
// (undefined, or empty search with kind 'all', = no active filter).
interface TeamGraphFilterShape { // not-wire-format: RED-stage prop bag for the shared filter
  search: string
  kind: 'all' | 'conversation' | 'worker'
}

// Named filter values (lead 12:55Z item 7). The design-system lock reads a
// `filter` prop key as the CSS `filter` paint property (ts-colors), so the
// value must reach the component through a helper's parameter forwarding —
// never as a bare `{ search, kind }` literal or a const read directly at the
// key; either resolves to an object literal and fails ts-colors/unsupported.
const FILTER_WORKERS_ONLY: TeamGraphFilterShape = { search: '', kind: 'worker' }
const FILTER_MI: TeamGraphFilterShape = { search: 'mi', kind: 'all' }
const FILTER_SC_WORKERS: TeamGraphFilterShape = { search: 'sc', kind: 'worker' }
const FILTER_ZZZ: TeamGraphFilterShape = { search: 'zzz', kind: 'all' }
const FILTER_MAIN_AGENT: TeamGraphFilterShape = { search: 'Main agent', kind: 'all' }
const FILTER_MODEL: TeamGraphFilterShape = { search: 'graph-model-x', kind: 'all' }
const FILTER_WRITER: TeamGraphFilterShape = { search: 'writer', kind: 'all' }
const FILTER_GHOST: TeamGraphFilterShape = { search: 'ghost', kind: 'all' }

// Dataset D: the 5-agent team of Dataset A (+ the Verifier in the agents
// list), with 3 delegation lines.
// Annotated with the product type (lead 12:55Z item 6: fix the fixture, the
// product type stays) — contextual typing gives `modes` its DelegationMode[]
// without a readonly `as const` tuple.
const D_STATE: TeamEditState = {
  members: ['mia', 'jim', 'ada', 'ops', 'scout'],
  edges: [
    { from: 'mia', to: 'jim', modes: ['direct'] },
    { from: 'jim', to: 'ops', modes: ['task'] },
    { from: 'ada', to: 'scout', modes: ['direct'] },
  ],
  defaultDepth: 3,
}
const D_AGENTS: Agent[] = [
  agent('mia', { name: 'Mia', type: 'core', role: 'general', model: 'graph-model-x' }),
  agent('jim', { name: 'Jim', type: 'core', role: 'writer', model: 'graph-model-x' }),
  agent('ada', { name: 'Ada', type: 'Main', role: 'analyst', model: 'graph-model-x' }),
  agent('ops', { name: 'Ops', type: 'Subagent', role: 'itops', model: 'graph-model-x' }),
  agent('scout', { name: 'Scout', type: 'subagent_3p', role: 'researcher', model: 'graph-model-x' }),
  agent('judge', { name: 'Judge', type: 'system' }),
]

function renderFilteredGraph(filter: TeamGraphFilterShape | undefined) {
  const model = buildTeamGraphModel(D_STATE, D_AGENTS)
  const props = {
    nodes: model.nodes,
    edges: model.edges,
    workerIds: new Set(['ops', 'scout']),
    editState: D_STATE,
    defaultDepth: model.defaultDepth,
    onConnect: vi.fn(),
    onToggleMode: vi.fn(),
    onSetDepth: vi.fn(),
    onDeleteEdge: vi.fn(),
    onRemoveMember: vi.fn(),
    onRejectConnection: vi.fn(),
    onOpenAgent: vi.fn(),
    filter,
  }
  // #2063 RED: `filter` does not exist on WorkspaceTeamGraphProps until lane
  // F lands it — the cast keeps typecheck green while the behaviour is
  // missing and the tests below stay red.
  const utils = render(
    <WorkspaceTeamGraph {...(props as unknown as WorkspaceTeamGraphProps)} />,
  )
  return { props, ...utils }
}

function inlineOpacity(id: string): string {
  return screen.getByTestId(`team-node-${id}`).style.opacity
}

function expectFaded(id: string): void {
  const raw = inlineOpacity(id)
  expect(raw, `node ${id} must carry an inline faded opacity — saw "${raw}"`).not.toBe('')
  const value = Number(raw)
  expect(value, `node ${id} faded opacity ${value} below the 0.30 band edge`).toBeGreaterThanOrEqual(0.3)
  expect(value, `node ${id} faded opacity ${value} above the 0.50 band edge`).toBeLessThanOrEqual(0.5)
}

function expectFullStrength(id: string): void {
  const raw = inlineOpacity(id)
  if (raw === '') return // no inline opacity: the computed value in a browser is 1
  // The spec's "Graph fade" row requires full strength at opacity 1 — also
  // while a faded node has focus or hover (team-list-2063-spec.md:362) — so
  // an explicit inline value must be exactly 1, not merely close to it.
  expect(
    Number(raw),
    `node ${id} must render at full strength — inline opacity must be exactly 1 (spec "Graph fade", team-list-2063-spec.md:362) — saw "${raw}"`,
  ).toBe(1)
}

function spokenText(id: string): string {
  const el = screen.getByTestId(`team-node-${id}`)
  const describedBy = el.getAttribute('aria-describedby') ?? ''
  const description = describedBy
    .split(/\s+/)
    .filter(Boolean)
    .map((ref) => el.ownerDocument.getElementById(ref)?.textContent ?? '')
    .join(' ')
  return `${el.getAttribute('aria-label') ?? ''} ${description}`.trim()
}

describe('WorkspaceTeamGraph — member filter fades non-matching nodes (#2063 US-7, Dataset D)', () => {
  it('fades nothing when there is no active filter (Dataset D row 1)', () => {
    renderFilteredGraph(undefined)
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout', 'judge']) {
      expectFullStrength(id)
    }
  })

  it('search "mi" fades the four non-matching members and keeps Mia and the Verifier full (US-7 AS-1)', () => {
    renderFilteredGraph(FILTER_MI)
    expectFullStrength('mia')
    expectFaded('jim')
    expectFaded('ada')
    expectFaded('ops')
    expectFaded('scout')
    expectFullStrength('judge') // the Verifier node is never faded (US-7 AS-9)
  })

  it('no node is removed while a filter is active (FR-020)', () => {
    renderFilteredGraph(FILTER_MI)
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout', 'judge']) {
      expect(screen.getByTestId(`team-node-${id}`)).toBeInTheDocument()
    }
  })

  it('no delegation line changes while a filter is active (FR-020)', () => {
    capturedEdgesCalls.length = 0
    const { unmount } = renderFilteredGraph(undefined)
    const unfiltered = [...(capturedEdgesCalls.at(-1) ?? [])]
    unmount()
    cleanup()
    capturedEdgesCalls.length = 0
    renderFilteredGraph(FILTER_MI)
    const filtered = [...(capturedEdgesCalls.at(-1) ?? [])]
    const key = (edges: Array<{ source: string; target: string }>) =>
      edges.map((e) => `${e.source}->${e.target}`).sort().join('|')
    expect(key(filtered)).toBe(key(unfiltered))
    expect(filtered).toHaveLength(3)
  })

  it('Kind "Workers" fades the conversation agents (US-7 AS-2, Dataset D row 3)', () => {
    renderFilteredGraph(FILTER_WORKERS_ONLY)
    expectFullStrength('ops')
    expectFullStrength('scout')
    expectFaded('mia')
    expectFaded('jim')
    expectFaded('ada')
    expectFullStrength('judge')
  })

  it('Kind and search combine — only Scout stays full (US-7 AS-3, Dataset D row 4)', () => {
    renderFilteredGraph(FILTER_SC_WORKERS)
    expectFullStrength('scout')
    expectFaded('mia')
    expectFaded('jim')
    expectFaded('ada')
    expectFaded('ops')
  })

  it('a search with no match fades every member node and keeps the canvas editable on screen (US-7 AS-4, FR-026)', () => {
    renderFilteredGraph(FILTER_ZZZ)
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout']) {
      expectFaded(id)
    }
    expectFullStrength('judge')
    // The graph is NOT replaced by the List's no-match message: the canvas
    // (and its zoom control) stay mounted.
    expect(screen.getByTestId('team-graph-canvas')).toBeInTheDocument()
    expect(screen.queryByText(/^No agents match/)).not.toBeInTheDocument()
  })

  it('the node type subtitle is not searched ("Main agent" finds nothing, Dataset D row 9)', () => {
    renderFilteredGraph(FILTER_MAIN_AGENT)
    // Ada IS a Main agent — her node's "Main agent" subtitle must not make
    // her match (FR-005: name, role label, unknown id — nothing else).
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout']) {
      expectFaded(id)
    }
  })

  it('model text is not searched on the Graph (FR-005, Dataset D note)', () => {
    renderFilteredGraph(FILTER_MODEL)
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout']) {
      expectFaded(id)
    }
  })

  it('the role label is searched ("writer" keeps Jim full, FR-005)', () => {
    renderFilteredGraph(FILTER_WRITER)
    expectFullStrength('jim')
    expectFaded('mia')
    expectFaded('ada')
  })

  it('a deleted-agent node matches by id and fades under Kind Workers (US-7 AS-10, CA-2)', () => {
    const state = { ...D_STATE, members: [...D_STATE.members, 'ghost-1'] }
    const model = buildTeamGraphModel(state, D_AGENTS)
    const props = {
      nodes: model.nodes,
      edges: model.edges,
      workerIds: new Set(['ops', 'scout']),
      editState: state,
      defaultDepth: model.defaultDepth,
      onConnect: vi.fn(),
      onToggleMode: vi.fn(),
      onSetDepth: vi.fn(),
      onDeleteEdge: vi.fn(),
      onRemoveMember: vi.fn(),
      onRejectConnection: vi.fn(),
      onOpenAgent: vi.fn(),
    }
    const renderGhost = (filter: TeamGraphFilterShape) =>
      render(<WorkspaceTeamGraph {...({ ...props, filter } as unknown as WorkspaceTeamGraphProps)} />)

    const first = renderGhost(FILTER_GHOST)
    expectFullStrength('ghost-1')
    for (const id of ['mia', 'jim', 'ada', 'ops', 'scout']) expectFaded(id)
    first.unmount()
    cleanup()

    // CA-2 accepted: the deleted member is filed as an agent you chat with,
    // so Kind "Workers" fades it, exactly as the List hides it there.
    const second = renderGhost(FILTER_WORKERS_ONLY)
    expectFaded('ghost-1')
    second.unmount()
    cleanup()
  })

  it('Omnipus\'s own node is never faded (US-7 AS-11, Dataset D row 8)', () => {
    const state = {
      members: ['mia', 'jim', 'omnipus'],
      edges: [{ from: 'omnipus', to: 'omnipus', modes: ['direct' as const] }],
      defaultDepth: 3,
    }
    const agents: Agent[] = [
      agent('mia', { name: 'Mia', type: 'core' }),
      agent('jim', { name: 'Jim', type: 'core' }),
      agent('omnipus', { name: 'Omnipus', type: 'core' }),
    ]
    const model = buildTeamGraphModel(state, agents)
    // Parameter forwarding — the shape the design-system lock accepts for the
    // `filter` paint-property key (see the consts block above).
    const renderOwnNode = (filter: TeamGraphFilterShape) =>
      render(
        <WorkspaceTeamGraph
          {...(
            {
              nodes: model.nodes,
              edges: model.edges,
              workerIds: new Set<string>(),
              editState: state,
              defaultDepth: model.defaultDepth,
              onConnect: vi.fn(),
              onToggleMode: vi.fn(),
              onSetDepth: vi.fn(),
              onDeleteEdge: vi.fn(),
              onRemoveMember: vi.fn(),
              onRejectConnection: vi.fn(),
              onOpenAgent: vi.fn(),
              filter,
            } as unknown as WorkspaceTeamGraphProps
          )}
        />,
      )
    renderOwnNode(FILTER_WORKERS_ONLY)
    expectFullStrength('omnipus')
    expectFaded('mia')
    expectFaded('jim')
  })
})

describe('WorkspaceTeamGraph — a faded node stays operable and legible (#2063 US-7 AS-6/7/8, FR-023/024)', () => {
  it('a faded node still opens the editor by keyboard (US-7 AS-6)', () => {
    const { props } = renderFilteredGraph(FILTER_MI)
    expectFaded('jim')
    fireEvent.keyDown(screen.getByTestId('team-node-jim'), { key: 'Enter' })
    expect(props.onOpenAgent).toHaveBeenCalledWith('jim')
  })

  it('a faded node is at full strength while focused and faded again after blur (US-7 AS-7)', () => {
    renderFilteredGraph(FILTER_MI)
    const jim = screen.getByTestId('team-node-jim')
    expectFaded('jim')
    jim.focus()
    expectFullStrength('jim')
    jim.blur()
    expectFaded('jim')
  })

  it('a faded node is at full strength while the pointer is over it and faded again after it leaves (FR-023)', () => {
    // FR-023: "MUST show at full strength while it has keyboard focus OR THE
    // POINTER IS OVER IT" — the hover half (CHECK round 2; the sibling test
    // above covers focus/blur only).
    renderFilteredGraph(FILTER_MI)
    const jim = screen.getByTestId('team-node-jim')
    expectFaded('jim')
    fireEvent.mouseOver(jim)
    expectFullStrength('jim')
    fireEvent.mouseOut(jim)
    expectFaded('jim')
  })

  it('a faded node exposes "does not match the filters" after its name; an unfaded node does not (US-7 AS-8, FR-024)', () => {
    renderFilteredGraph(FILTER_MI)
    expect(spokenText('jim')).toMatch(/Jim.*does not match the filters/s)
    expect(spokenText('mia')).not.toMatch(/does not match the filters/)
    expect(spokenText('judge')).not.toMatch(/does not match the filters/)
  })
})

// ── US-9 / FR-030: the #2061 opening-zoom floor (unit half; the real fitted
// zoom values need the browser and live in tests/e2e/team-list-2063.spec.ts,
// Dataset E). R20 re-aim to the Mac layout (founder Q6 A, 21 Dec 2026, 13:56Z;
// CA 14:21Z): the Mac opening view does not call the shared opening-fit hook
// — the component frames the opening itself, asking getViewportForBounds for
// the viewport with the spec's band and writing it once when the panel and
// React Flow's frame are both measured. Spec oracles: contract line 304 ("at
// a zoom of at least 80 % and at most 110 %, starting at the top-left when
// the graph is larger than the panel"), Machine-Verifiable "Opening zoom"
// (line 365: after the opening fit, 0.8 ≤ z ≤ 1.1), FR-030 (line 961). The
// floor/ceiling below are the spec's numbers, not product constants.
describe('WorkspaceTeamGraph — the opening frame carries the #2061 legibility floor (US-9, FR-030; Mac layout)', () => {
  it('writes an opening viewport inside the legibility band, at least 80 percent and at most 110 percent (US-9, FR-030)', async () => {
    // Re-aimed to the Mac layout (founder Q6 A, 21 Dec 2026, 13:56Z; CA
    // 14:21Z): the Mac component frames the opening itself — it computes the
    // viewport and WRITES it (setViewport) once the panel and React Flow's
    // own frame are both measured, instead of handing options to the shared
    // opening-fit hook like the replaced tree-era component did. The jsdom
    // oracle is that write: Machine-Verifiable "Opening zoom" (spec line
    // 365) — after the Graph's opening fit the zoom z satisfies
    // 0.8 <= z <= 1.1 — and the contract line 304 band. The floor alone is
    // release's own narrow-panel rows above; this row adds the ceiling.
    viewportRequests.length = 0
    renderFilteredGraph(undefined)
    await waitFor(() => expect(viewportRequests.length).toBeGreaterThan(0))
    const opening = viewportRequests[0] as { kind: string; zoom?: number }
    expect(
      opening.kind,
      'the Mac layout frames the opening itself: the first viewport request is a setViewport write, not a hook-side fitView',
    ).toBe('setViewport')
    expect(opening.zoom, 'the opening viewport write sits below the 80 percent floor').toBeGreaterThanOrEqual(0.8)
    expect(opening.zoom, 'the opening viewport write sits above the 110 percent ceiling').toBeLessThanOrEqual(1.1)
  })
})
