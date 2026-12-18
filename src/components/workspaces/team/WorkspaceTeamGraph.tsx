import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import {
  ReactFlow,
  ReactFlowProvider,
  MiniMap,
  Panel,
  Handle,
  Position,
  MarkerType,
  BaseEdge,
  EdgeLabelRenderer,
  getBezierPath,
  applyNodeChanges,
  useConnection,
  useNodesInitialized,
  useReactFlow,
  useStoreApi,
  type Node,
  type Edge,
  type Connection,
  type NodeProps,
  type NodeChange,
  type EdgeProps,
  type IsValidConnection,
  type OnConnectEnd,
} from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import '../reactflow-theme.css'
import { Lightning, Trash, Warning, PencilSimple, X, Scales } from '@phosphor-icons/react'
import { Badge } from '@/components/ui/badge'
import { IconButton } from '@/components/ui/icon-button'
import { AgentMark } from '@/components/agents/AgentMark'
import { cn } from '@/lib/utils'
import { EdgeModeEditor, EdgeLabelChip } from './EdgeModeEditor'
import { AgentDelegatePicker } from './AgentDelegatePicker'
import { useLibraryTabIndex } from '@/hooks/useLibraryTabIndex'
import { ZoomPill, useZoomableViewKeyboard } from '@/components/ui/zoomable-view'
import {
  contentExceedsFrame,
  useZoomableCanvasOpeningFit,
  useZoomableCanvasPill,
  zoomableCanvasFlowProps,
} from '@/lib/zoomable-view-canvas'
import {
  validateConnection,
  rejectionMessageForFailedConnection,
  REJECTION_MESSAGE,
  type DelegationMode,
  type TeamEdgeModel,
  type TeamNodeModel,
  type TeamEditState,
} from './teamGraphModel'
import { isTeamFilterActive, isTeamListMember, teamMemberMatches, type TeamMemberFilter } from './TeamListView'

// ── Node / edge data carried into React Flow ─────────────────────────────────
interface AgentNodeData extends Record<string, unknown> {
  model: TeamNodeModel
  onOpenAgent?: (agentId: string) => void
  /** Always supplied by `modelNodes` below (WorkspaceTeamGraphProps.onRemoveMember
   *  is required) — not optional. A node with no way to remove a team member
   *  would be a real gap, not a legitimate "sometimes absent" case. */
  onRemoveMember: (agentId: string) => void
}
interface DelegationEdgeData extends Record<string, unknown> {
  model: TeamEdgeModel
  defaultDepth: number
  onToggleMode: (from: string, to: string, mode: DelegationMode) => void
  onSetDepth: (from: string, to: string, depth: number | undefined) => void
  onDelete: (from: string, to: string) => void
  selected: boolean
  onSelect: (edgeId: string | null) => void
}

type AgentFlowNode = Node<AgentNodeData, 'agent'>
type DelegationFlowEdge = Edge<DelegationEdgeData, 'delegation'>

// ── Canvas-global state, threaded via context (NOT per-node data) ────────────
//
// `allNodes` / `editState` / `workerIds` / `onDelegate` used to be copied into
// every node's own `data` object (see git history) so the keyboard "Delegate…"
// picker (WCAG 2.1.1) could list valid targets with the same `validateConnection`
// predicate the drag gesture uses. That made `modelNodes` (below) rebuild on
// EVERY edge edit — editState changes on every mode toggle / depth change / edge
// add-remove — which produced a brand-new `data` object for EVERY node on EVERY
// edit. xyflow's own `NodeWrapper` (the internal element React Flow renders
// each node inside) is memoised and only re-renders a node when that node's
// object — including its `data` — changes identity, so a fresh `data` object
// for every node on every edit defeated that memoisation for the whole canvas
// over a change that only ever concerns the one node whose Delegate menu is
// open.
//
// Custom nodes render inside the `<ReactFlow>` React tree (not a portal to a
// separate root), so an ordinary context works: a provider wraps the canvas
// with the global state, `AgentNode` reads it here and forwards it to
// `AgentDelegatePicker` as props (that component's own prop API is unchanged —
// it stays directly testable with explicit props, no provider required). This
// keeps `modelNodes` depending only on the actual per-node model, so a node's
// `data` object — and therefore its React Flow node object — stays referentially
// stable across an edge edit that doesn't touch that node.
interface TeamGraphCanvasContextValue {
  allNodes: readonly TeamNodeModel[]
  editState: TeamEditState
  workerIds: ReadonlySet<string>
  /** Create a from→to edge — the identical handler wired to the canvas's
   *  `onConnect`, so a keyboard-created edge shares one mutation path. */
  onDelegate: (from: string, to: string) => void
}

const TeamGraphCanvasContext = createContext<TeamGraphCanvasContextValue | null>(null)

function useTeamGraphCanvasContext(): TeamGraphCanvasContextValue {
  const ctx = useContext(TeamGraphCanvasContext)
  if (!ctx) {
    throw new Error('useTeamGraphCanvasContext must be used within WorkspaceTeamGraph')
  }
  return ctx
}

// ── #2063 US-7: search and Kind fade the members that do not match ───────────
// The ids of the faded nodes, threaded via context like the canvas-global
// state above, so a keystroke in the search never rebuilds the React Flow
// node objects (positions, drags and the delegation lines are untouched —
// FR-020: a filter never hides, removes or moves a node).
const TeamGraphFadedContext = createContext<ReadonlySet<string>>(new Set())

/** Spoken after the node's name while it is faded (FR-024). */
const FADED_NODE_DESCRIPTION = 'does not match the filters'

/**
 * The fade of one node. A faded node shows at full strength while it holds
 * keyboard focus (on itself or one of its actions) or the pointer is over it,
 * so its text keeps full contrast whenever a person works with it (FR-023,
 * Ambiguity 14). The fade is an inline style — a node style, nothing else
 * changes. The focus/pointer updates are flushed at once (flushSync): the
 * node must be legible the moment focus lands on it, not one frame later.
 */
function useNodeFade(id: string) {
  const faded = useContext(TeamGraphFadedContext).has(id)
  const [focused, setFocused] = useState(false)
  const [pointerOver, setPointerOver] = useState(false)
  const descriptionId = useId()
  const lit = focused || pointerOver
  // #2063 hands-on F-1: native listeners on the node's own element, not React
  // props. React sends enter/leave and focus events along the React tree, and
  // the Delegate… menu is a portal inside that tree, so moving into the menu
  // fired no leave — and once a choice removed the menu under the pointer, no
  // leave ever came and the node stayed at full strength. The browser's own
  // events follow the page, where the menu is outside the node.
  const [element, setElement] = useState<HTMLElement | null>(null)
  useEffect(() => {
    if (!element) return undefined
    // Hover is a mouse state; a touch has no hover to light the node. Built on
    // mouseover/mouseout (what the browser fires on every move between
    // elements): the pointer is over the node until it moves to an element
    // outside the node's own page subtree.
    const onMouseOver = () => flushSync(() => setPointerOver(true))
    const onMouseOut = (event: MouseEvent) => {
      if (element.contains(event.relatedTarget as globalThis.Node | null)) return
      flushSync(() => setPointerOver(false))
    }
    const onFocusIn = () => flushSync(() => setFocused(true))
    const onFocusOut = (event: FocusEvent) => {
      if (element.contains(event.relatedTarget as globalThis.Node | null)) return
      flushSync(() => setFocused(false))
    }
    element.addEventListener('mouseover', onMouseOver)
    element.addEventListener('mouseout', onMouseOut)
    element.addEventListener('focusin', onFocusIn)
    element.addEventListener('focusout', onFocusOut)
    return () => {
      element.removeEventListener('mouseover', onMouseOver)
      element.removeEventListener('mouseout', onMouseOut)
      element.removeEventListener('focusin', onFocusIn)
      element.removeEventListener('focusout', onFocusOut)
    }
  }, [element])
  return {
    faded,
    descriptionId,
    /** True while the node shows faded (not focused, no pointer over it). */
    dimmed: faded && !lit,
    handlers: { ref: setElement },
  }
}

// Fade changes last at most 150 ms and are instant under reduced motion (FR-025).
const NODE_FADE_TRANSITION =
  'transition-[color,background-color,border-color,opacity] duration-150 motion-reduce:transition-none'

// Full-node-sized TARGET handle. Fills the node body so the ENTIRE shape is the
// DROP hit-area for COMPLETING a connection (the React Flow target-only
// easy-connect recipe). Invisible, and pointer-events are gated by the caller on
// an in-progress connection: ON while connecting (captures the drop), `none`
// when idle so a body click/drag passes through and MOVES the node instead.
const FULL_TARGET_HANDLE_CLASS =
  'team-full-target !absolute !inset-0 !left-0 !top-0 !h-full !w-full !min-h-0 !min-w-0 !translate-x-0 !translate-y-0 !transform-none !rounded-none !border-0 !bg-transparent !opacity-0'

// ── Custom node: one agent ───────────────────────────────────────────────────
function AgentNode({ id, data }: NodeProps<AgentFlowNode>) {
  const { model } = data
  const { allNodes, editState, workerIds, onDelegate } = useTeamGraphCanvasContext()
  const fade = useNodeFade(model.id)
  const fadedDescription = fade.faded ? (
    <span id={fade.descriptionId} className="sr-only">{FADED_NODE_DESCRIPTION}</span>
  ) : null

  const connection = useConnection()
  const isTarget = !!connection.inProgress && connection.fromNode?.id !== id
  const targetHandleStyle = {
    pointerEvents: connection.inProgress ? ('all' as const) : ('none' as const),
  }

  // Delegation is BOUNDED, not tier-gated (Sprint-3 backend): ANY real team
  // member may be a delegation SOURCE — including a worker (the backend seeds
  // Planner→Researcher, both workers). A GHOST (deleted, no backing agent) or
  // an IMPLICIT System agent (never a real team member — see the isImplicit
  // branch below) can't start a connection. Depth is bounded per-edge in the
  // edge editor.
  const canBeSource = !model.isGhost && !model.isImplicit

  if (model.isGhost) {
    return (
      <div
        data-testid={`team-node-${model.id}`}
        data-ghost="true"
        data-faded={fade.faded ? 'true' : undefined}
        // The wireframe's faded-node opacity (tNode `opacity:.35`; spec band 0.30–0.50).
        style={fade.dimmed ? { opacity: 0.35 } : undefined}
        {...fade.handlers}
        className={cn(
          'group relative w-[220px] rounded-xl border border-dashed border-[var(--color-warning)]/60 bg-[var(--color-warning)]/5 px-[var(--space-2-5)] py-[var(--space-2)] shadow-sm',
          NODE_FADE_TRANSITION,
          isTarget && 'border-solid ring-2 ring-[var(--color-warning)]/70',
        )}
        title={`${model.id} no longer exists — its delegation edge is dangling. Click the edge to delete it, or remove this node.`}
      >
        <Handle
          type="target"
          position={Position.Top}
          isConnectableStart={false}
          style={targetHandleStyle}
          className={cn(
            FULL_TARGET_HANDLE_CLASS,
            '!border-[var(--color-warning)] !bg-[var(--color-warning)]',
          )}
        />
        <div className="flex items-center gap-[var(--space-2)]">
          <div
            className="flex h-9 w-9 shrink-0 items-center justify-center rounded-full bg-[var(--color-warning)]/15 text-[var(--color-warning)]"
            aria-hidden="true"
          >
            <Warning size={16} weight="fill" />
          </div>
          <div className="min-w-0 flex-1">
            <span className="block truncate font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-warning)]">
              {model.id}
            </span>
            <span className="mt-[var(--space-0-5)] block text-[length:var(--type-caption-size)] font-medium uppercase tracking-wide text-[var(--color-warning)]/80">
              deleted — dangling edge
            </span>
            {fadedDescription}
          </div>
          <IconButton
            aria-label={`Remove ${model.id} from team`}
            title="Remove from team"
            className="nodrag h-auto w-auto shrink-0 rounded p-[var(--space-1)] text-[var(--color-warning)]/70 hover:bg-[var(--color-warning)]/15 hover:text-[var(--color-warning)]"
            onClick={(e) => {
              e.stopPropagation()
              data.onRemoveMember(model.id)
            }}
          >
            <X size={13} weight="bold" />
          </IconButton>
        </div>
      </div>
    )
  }

  // Implicit System agent (the Judge, ADR-049 D3) — pkg/workspace/
  // find_for_agent.go's isImplicitMember treats every System agent as an
  // implicit member of EVERY workspace; it can never be added to or removed
  // from core_team (the gateway 400s that). Rendered as a non-interactive,
  // non-removable, non-editable node: no connection handles (it is never a
  // valid delegation source or target — see validateConnection's `not-member`
  // check, which this node can never satisfy since it is never in
  // TeamEditState.members), no click-to-edit, no remove/edit affordances.
  if (model.isImplicit) {
    return (
      <div
        data-testid={`team-node-${model.id}`}
        data-implicit="true"
        className="group relative w-[220px] rounded-xl border border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-2-5)] py-[var(--space-2)] shadow-sm"
        title={`${model.name} — Verifier, implicit member of every workspace. System agents cannot be added to or removed from the team roster.`}
      >
        <div className="flex items-center gap-[var(--space-2)]">
          <AgentMark agent={model.agent} name={model.name} size={40} />
          <div className="min-w-0 flex-1">
            <span className="block truncate font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">
              {model.name}
            </span>
            <span className="mt-[var(--space-0-5)] block text-[length:var(--type-caption-size)] font-medium text-[var(--color-muted)]">
              {model.role}
            </span>
          </div>
        </div>
        <Badge
          variant="muted"
          data-testid={`team-node-implicit-badge-${model.id}`}
          className="mt-[var(--space-2)] inline-flex w-fit items-center gap-[var(--space-1)] whitespace-normal rounded px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-medium uppercase leading-tight tracking-wide"
        >
          <Scales size={9} weight="bold" aria-hidden="true" />
          Verifier — implicit member of every workspace
        </Badge>
      </div>
    )
  }

  return (
    <div
      data-testid={`team-node-${model.id}`}
      data-can-source={canBeSource ? 'true' : 'false'}
      data-faded={fade.faded ? 'true' : undefined}
      role={data.onOpenAgent ? 'button' : undefined}
      tabIndex={data.onOpenAgent ? 0 : undefined}
      // FR-024: the node's name, then — only while faded — "does not match
      // the filters".
      aria-label={data.onOpenAgent ? model.name : undefined}
      aria-describedby={fade.faded ? fade.descriptionId : undefined}
      // The wireframe's faded-node opacity (tNode `opacity:.35`; spec band 0.30–0.50).
      style={fade.dimmed ? { opacity: 0.35 } : undefined}
      {...fade.handlers}
      onClick={
        data.onOpenAgent
          ? (e) => {
              // Skip clicks that landed on a connection Handle or an action
              // button — those have their own behaviour.
              const t = e.target as HTMLElement
              // #2063 hands-on O-4: the Delegate… menu is a portal; its clicks
              // reach this node through the React tree but are not the node's.
              if (!e.currentTarget.contains(t)) return
              if (t.closest('[data-handleid]') || t.closest('[data-node-action]')) return
              data.onOpenAgent?.(id)
            }
          : undefined
      }
      onKeyDown={
        data.onOpenAgent
          ? (e) => {
              // Mirror the onClick guard above: Enter/Space on a nested
              // Handle or action button (Delegate…/Edit/Remove) bubbles up
              // to this node's own onKeyDown — without this guard,
              // preventDefault() below cancels the nested control's native
              // activation and opens the agent's edit panel instead of
              // running the action the user actually focused (e.g. Remove).
              const t = e.target as HTMLElement
              if (!e.currentTarget.contains(t)) return
              if (t.closest('[data-handleid]') || t.closest('[data-node-action]')) return
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault()
                data.onOpenAgent?.(id)
              }
            }
          : undefined
      }
      className={cn(
        'group relative w-[220px] cursor-grab rounded-xl border bg-[var(--color-surface-1)] px-[var(--space-2-5)] py-[var(--space-2)] shadow-sm active:cursor-grabbing',
        NODE_FADE_TRANSITION,
        'border-[var(--color-border)] hover:border-[var(--color-accent)]/50',
        isTarget && 'border-[var(--color-accent)] ring-2 ring-[var(--color-accent)]/70',
      )}
      title={`Click to edit ${model.name} (applies everywhere). Drag the gold dot onto another agent to delegate. Drag the body to reposition.`}
    >
      {/* Full-node TARGET handle: drop ANYWHERE on this shape to connect TO it. */}
      <Handle
        type="target"
        position={Position.Top}
        isConnectableStart={false}
        style={targetHandleStyle}
        className={cn(
          FULL_TARGET_HANDLE_CLASS,
          '!border-[var(--color-border)] !bg-[var(--color-surface-3)]',
        )}
      />

      {/* SOURCE dot: the ONLY place a connection may START. Non-worker only. */}
      {canBeSource && (
        <Handle
          type="source"
          position={Position.Bottom}
          className="!h-2.5 !w-2.5 !border-[var(--color-accent)] !bg-[var(--color-accent)]"
        />
      )}

      {/* Hover actions (delegate / edit / remove). pointer-events isolated via data-node-action. */}
      <div className="absolute right-1.5 top-1.5 z-10 flex items-center gap-[var(--space-0-5)] opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 [@media(hover:none)]:opacity-100">
        {/* Keyboard equivalent of the drag-to-delegate gesture (WCAG 2.1.1 /
            2.5.7 — creating an edge is otherwise drag-only). */}
        {canBeSource && (
          <AgentDelegatePicker
            source={model}
            nodes={allNodes}
            editState={editState}
            workerIds={workerIds}
            onDelegate={onDelegate}
          />
        )}
        {data.onOpenAgent && (
          <IconButton
            data-node-action="edit"
            aria-label={`Edit ${model.name}`}
            title="Edit the global agent"
            className="nodrag h-auto w-auto rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)]"
            onClick={(e) => {
              e.stopPropagation()
              data.onOpenAgent?.(id)
            }}
          >
            <PencilSimple size={12} weight="bold" />
          </IconButton>
        )}
        <IconButton
          data-node-action="remove"
          aria-label={`Remove ${model.name} from team`}
          title="Remove from this workspace's team"
          className="nodrag h-auto w-auto rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-error)]/15 hover:text-[var(--color-error)]"
          onClick={(e) => {
            e.stopPropagation()
            data.onRemoveMember(id)
          }}
        >
          <Trash size={12} weight="bold" />
        </IconButton>
      </div>

      <div className="pointer-events-none flex items-center gap-[var(--space-2)]">
        <AgentMark agent={model.agent} name={model.name} size={40} />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-[var(--space-1)]">
            <span className="truncate font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">
              {model.name}
            </span>
          </div>
          <div className="mt-[var(--space-0-5)] flex items-center gap-[var(--space-1)]">
            <span className="truncate text-[length:var(--type-caption-size)] font-medium text-[var(--color-muted)]">
              {model.role}
            </span>
            {fadedDescription}
            {model.isWorker && (
              <span
                className="inline-flex items-center gap-[var(--space-0-5)] rounded border border-[var(--color-info)]/40 bg-[var(--color-info)]/10 px-[var(--space-1)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] font-medium uppercase tracking-wide text-[var(--color-info)]"
                title="Worker — a delegation-only agent. It may both receive work and delegate onward (depth is bounded per edge)."
              >
                <Lightning size={9} weight="fill" /> worker
              </span>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}

// ── Custom edge: directed delegation, click → inline modes/depth editor ───────
function DelegationEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  markerEnd,
  data,
}: EdgeProps<DelegationFlowEdge>) {
  const [edgePath, labelX, labelY] = getBezierPath({
    sourceX,
    sourceY,
    targetX,
    targetY,
    sourcePosition,
    targetPosition,
  })
  const model = data?.model
  const selected = data?.selected ?? false

  // Focus management for the chip <-> inline editor swap. Opening the editor
  // moves focus INTO it (EdgeModeEditor's own autofocus on its first mode
  // chip, see EdgeModeEditor.tsx). When it CLOSES, React Flow unmounts the
  // editor and mounts the chip in its place — the editor's focused DOM node
  // is simply gone, so without this the browser silently drops focus to
  // <body>. Restore it to the chip that (re)opens the editor, mirroring the
  // AgentDelegatePicker onCloseAutoFocus pattern used elsewhere in this file
  // (its dropdown's default focus-restore is suppressed in favour of
  // explicitly refocusing the trigger).
  const chipRef = useRef<HTMLButtonElement>(null)
  const wasSelectedRef = useRef(selected)
  useEffect(() => {
    if (wasSelectedRef.current && !selected) {
      chipRef.current?.focus()
    }
    wasSelectedRef.current = selected
  }, [selected])

  if (!model || !data) {
    return <BaseEdge id={id} path={edgePath} markerEnd={markerEnd} />
  }

  return (
    <>
      <BaseEdge
        id={id}
        path={edgePath}
        markerEnd={markerEnd}
        style={{
          stroke: selected
            ? 'var(--color-accent)'
            : model.unknownEndpoint
              ? 'var(--color-warning)'
              : 'var(--color-border)',
          strokeWidth: selected ? 2 : 1.5,
        }}
      />
      <EdgeLabelRenderer>
        <div
          data-testid={`team-edge-${model.from}-${model.to}`}
          style={{
            position: 'absolute',
            transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY}px)`,
            pointerEvents: 'all',
          }}
          className="nodrag nopan"
        >
          {selected ? (
            <EdgeModeEditor
              model={model}
              defaultDepth={data.defaultDepth}
              onToggleMode={data.onToggleMode}
              onSetDepth={data.onSetDepth}
              onDelete={data.onDelete}
              onClose={() => data.onSelect(null)}
            />
          ) : (
            <EdgeLabelChip
              ref={chipRef}
              model={model}
              defaultDepth={data.defaultDepth}
              onClick={() => data.onSelect(id)}
            />
          )}
        </div>
      </EdgeLabelRenderer>
    </>
  )
}

const nodeTypes = { agent: AgentNode }
const edgeTypes = { delegation: DelegationEdge }

export interface WorkspaceTeamGraphProps {
  nodes: TeamNodeModel[]
  edges: TeamEdgeModel[]
  workerIds: ReadonlySet<string>
  /** The current edit state — needed for live connection validation. */
  editState: TeamEditState
  /** The workspace's currently-resolved depth ceiling — threaded down to
   *  every edge's inline editor/label so depth always shows a concrete number. */
  defaultDepth: number
  onConnect: (from: string, to: string) => void
  onToggleMode: (from: string, to: string, mode: DelegationMode) => void
  onSetDepth: (from: string, to: string, depth: number | undefined) => void
  onDeleteEdge: (from: string, to: string) => void
  onRemoveMember: (agentId: string) => void
  onRejectConnection: (reason: string) => void
  /** Click a non-ghost node → open the global agent's edit slide-over. */
  onOpenAgent?: (agentId: string) => void
  /**
   * #2063 US-7: the Team panel's shared search and Kind. While either is
   * active, every team-list member node that does not match is faded; the
   * Verifier and Omnipus's own node never are. Undefined = no filter.
   */
  filter?: TeamMemberFilter
}

// #2061 (spec team-list-2063 US-9, FR-030): the Team graph opens at a
// readable zoom — the task graph's own legibility floor (GraphView's
// GRAPH_FIT_VIEW_OPTIONS minZoom 0.8) — and at most 110 %. Fit (pill, key 0)
// still reaches the whole graph below the floor: useZoomableCanvasPill's Fit
// overrides minZoom with the true fit.
export const TEAM_GRAPH_FIT_VIEW_OPTIONS = { padding: 0.25, maxZoom: 1.1, minZoom: 0.8 } as const

/**
 * The #2061 layout wrap's width budget for a canvas `canvasWidth` px wide: the
 * widest picture that still fits the canvas at the opening floor, padding
 * included (React Flow's fit leaves canvasWidth / (1 + padding) for content).
 * Undefined while the width is unknown — then no wrap.
 */
export function teamGraphLayoutWidth(canvasWidth: number): number | undefined {
  if (!(canvasWidth > 0)) return undefined
  const { padding, minZoom } = TEAM_GRAPH_FIT_VIEW_OPTIONS
  return Math.floor(canvasWidth / ((1 + padding) * minZoom))
}

/** --space-3 = 16 px: the opening view's inset from the canvas's top-left (as GraphView). */
const OPENING_TOP_LEFT_INSET = 16

// The mini-map at the canvas's bottom-right (#2063 hands-on H10). It shares
// the bottom edge with the zoom pill, so it takes all the room the pill
// leaves: canvas width − the pill's measured right edge − an 8 px gap − the
// mini-map's own right inset, at most React Flow's default 200 × 150 (wide
// canvases keep today's mini-map), always in that 4 : 3 shape. Both panels
// sit at React Flow's same panel margin, so the right inset is the pill's
// measured left inset — measured, never assumed (a rem-based class would
// change with the root font size).
const MINIMAP_DEFAULT_WIDTH = 200
const MINIMAP_ASPECT = 150 / 200
/** The fixed gap between the zoom pill's right edge and the mini-map, in px. */
const MINIMAP_PILL_GAP = 8
/**
 * The narrowest mini-map that stays usable: three touch targets
 * (--target-touch-minimum, 44 px) across, so the viewport frame inside it is
 * still big enough to see and to drag with a finger at the opening zoom. Less
 * room than this and no mini-map is drawn (drag the canvas or use Fit).
 */
const TOUCH_TARGET_MINIMUM = 44
const MINIMAP_MIN_WIDTH = 3 * TOUCH_TARGET_MINIMUM

/** The mini-map width that fits beside the pill, or 0 when it would be below the minimum. */
export function teamMinimapWidth(canvasWidth: number, pillRight: number, panelInset: number): number {
  const room = Math.floor(canvasWidth - pillRight - MINIMAP_PILL_GAP - panelInset)
  const width = Math.min(MINIMAP_DEFAULT_WIDTH, room)
  return width >= MINIMAP_MIN_WIDTH ? width : 0
}

function WorkspaceTeamGraphInner({
  nodes,
  edges,
  workerIds,
  editState,
  defaultDepth,
  onConnect,
  onToggleMode,
  onSetDepth,
  onDeleteEdge,
  onRemoveMember,
  onRejectConnection,
  onOpenAgent,
  filter,
}: WorkspaceTeamGraphProps) {
  const [selectedEdgeId, setSelectedEdgeId] = useState<string | null>(null)

  // US-7 / FR-020–FR-022: the same matching rule as the List (a deleted
  // member matches by id and is filed as an agent you chat with); nodes that
  // are not team-list members — the Verifier, Omnipus — are never faded.
  const fadedIds = useMemo<ReadonlySet<string>>(() => {
    if (!filter || !isTeamFilterActive(filter)) return new Set()
    const faded = new Set<string>()
    for (const node of nodes) {
      if (node.isImplicit || !isTeamListMember(node.id, node.agent)) continue
      if (!teamMemberMatches(node.id, node.agent, filter)) faded.add(node.id)
    }
    return faded
  }, [nodes, filter])

  useEffect(() => {
    if (selectedEdgeId && !edges.some((e) => e.id === selectedEdgeId)) {
      setSelectedEdgeId(null)
    }
  }, [edges, selectedEdgeId])

  // SD-C17 defense-in-depth: resolve a candidate target's Agent `type`
  // straight off the rendered node set so `validateConnection` can reject a
  // System-agent target even though a System agent cannot become a team
  // member through the supported flow (AddAgentPicker already excludes it).
  const isSystemNodeId = useCallback(
    (id: string | null | undefined) => nodes.some((n) => n.id === id && n.type === 'system'),
    [nodes],
  )

  const isValidConnection: IsValidConnection<DelegationFlowEdge> = useCallback(
    (conn) => {
      if (!conn.source || !conn.target) return false
      return validateConnection(conn.source, conn.target, editState, workerIds, isSystemNodeId(conn.target)) === null
    },
    [editState, workerIds, isSystemNodeId],
  )

  const handleConnect = useCallback(
    (conn: Connection) => {
      // `conn.source` is the node the drag STARTED on (the delegator),
      // `conn.target` is where it was DROPPED (the delegate). source → target.
      if (!conn.source || !conn.target) return
      const reason = validateConnection(conn.source, conn.target, editState, workerIds, isSystemNodeId(conn.target))
      if (reason !== null) {
        onRejectConnection(REJECTION_MESSAGE[reason] ?? 'Connection not allowed.')
        return
      }
      onConnect(conn.source, conn.target)
    },
    [editState, workerIds, isSystemNodeId, onConnect, onRejectConnection],
  )

  // Bug fix (live-UAT): React Flow only calls `onConnect` when
  // `isValidConnection` passed — a REJECTED drag (duplicate, non-member,
  // cycle, system-target) never reaches `handleConnect` above at all, so a
  // rejected drop produced no edge and zero feedback, and the drop
  // fell through to the node's own click handler (opening its profile panel)
  // with no explanation. `onConnectEnd` is the one connect-lifecycle event
  // React Flow fires unconditionally, valid or not, so it's the only place a
  // rejected attempt can be observed and surfaced. (A self-edge is no longer
  // among these — it is a valid ordinary edge, so it reaches `handleConnect`.)
  const handleConnectEnd = useCallback<OnConnectEnd>(
    (_event, connectionState) => {
      const message = rejectionMessageForFailedConnection(
        connectionState.fromNode?.id,
        connectionState.toNode?.id,
        connectionState.isValid,
        editState,
        workerIds,
        isSystemNodeId(connectionState.toNode?.id),
      )
      if (message) onRejectConnection(message)
    },
    [editState, workerIds, isSystemNodeId, onRejectConnection],
  )

  // Keyboard "Delegate…" picker (WCAG 2.1.1) → the SAME validated mutation
  // path as a canvas drag: adapts (from, to) into the `Connection` shape
  // `handleConnect` expects (handle ids are irrelevant here — this node has
  // exactly one source Handle and the target Handle fills the whole node).
  const handleDelegate = useCallback(
    (from: string, to: string) =>
      handleConnect({ source: from, target: to, sourceHandle: null, targetHandle: null }),
    [handleConnect],
  )

  // Depends ONLY on the actual per-node model (+ the two stable node-level
  // callbacks) — NOT on editState/workerIds/handleDelegate, which are
  // canvas-global and now flow through TeamGraphCanvasContext instead. This is
  // what keeps a node's `data` object (and therefore its React Flow node
  // object) referentially stable across an edge edit that doesn't touch that
  // node, so xyflow's memo'd NodeWrapper re-renders a node only when the node
  // object — including data — changes identity, instead of on every edit.
  const modelNodes = useMemo<AgentFlowNode[]>(
    () =>
      nodes.map((model) => ({
        id: model.id,
        type: 'agent' as const,
        position: model.position,
        data: { model, onOpenAgent, onRemoveMember },
        connectable: true,
      })),
    [nodes, onOpenAgent, onRemoveMember],
  )

  // Canvas-global state for AgentNode/AgentDelegatePicker — see
  // TeamGraphCanvasContext above. Memoized so the provider's own value
  // identity only changes when one of these four actually changes (it still
  // changes on every edge edit, by design — editState IS the thing that
  // edits — but that no longer cascades into `modelNodes` above).
  const canvasContextValue = useMemo<TeamGraphCanvasContextValue>(
    () => ({ allNodes: nodes, editState, workerIds, onDelegate: handleDelegate }),
    [nodes, editState, workerIds, handleDelegate],
  )

  // Controlled node state so positions can be DRAGGED while dagre still provides
  // the initial layout. Dragged positions survive a background refetch.
  const [flowNodes, setFlowNodes] = useState<AgentFlowNode[]>(modelNodes)
  const draggedPositions = useRef<Record<string, { x: number; y: number }>>({})

  // The zoom pill's own buttons (ZoomPill, catalogued Button/IconButton) stamp
  // an explicit tabIndex in their own JSX — useLibraryTabIndex is no longer
  // needed for them. It stays wired for React Flow's own attribution
  // `<a href>` link, the one remaining library-rendered interactive element
  // (WebKit Tab reachability; see useLibraryTabIndex).
  const canvasDomRef = useRef<HTMLDivElement>(null)
  useLibraryTabIndex(canvasDomRef)

  // ZoomableView canvas preset (D18, docs/internal/design/components/zoomable-view.md)
  // — same wiring as GraphView (graph/GraphView.tsx): the shared ZoomPill
  // driven by this live React Flow instance, `+ − 0 1` keyboard shortcuts
  // guarded against the delegation-depth number input (EdgeModeEditor.tsx)
  // so typing "0"/"1" there never gets hijacked into a zoom action, and the
  // mini-map shown only when content exceeds the frame. `pill.min` is the
  // DYNAMIC interactive floor (2026-09-21 fix): `min(25%, the true fit)`,
  // recomputed for the current node set and frame — passed straight to
  // `<ReactFlow minZoom>` below so manual zoom-out/wheel/pinch can always
  // reach Fit on an oversized team, not just the pill's own "Fit" action.
  const { getNodesBounds, getNodes, getViewport, setViewport, fitView } = useReactFlow<AgentFlowNode>()
  const pill = useZoomableCanvasPill({ fitViewOptions: TEAM_GRAPH_FIT_VIEW_OPTIONS })

  // Drives the OPENING fit imperatively instead of the declarative `fitView`
  // boolean prop (removed below), which read React Flow's STATIC minZoom
  // before any per-graph measurement was possible. Since #2061 the team graph
  // carries the task graph's legibility floor, so an oversized team opens at
  // 80 % (and is laid out to the canvas width by TeamGraphView) instead of at
  // its unreadable true fit.
  useZoomableCanvasOpeningFit(TEAM_GRAPH_FIT_VIEW_OPTIONS)
  // FR-031 (CA-5): when the floor leaves the picture larger than the canvas,
  // the opening view starts at its top-left so the first node is whole — the
  // task graph's frameAtTop rule. Once, after React Flow has measured the
  // nodes; a picture that fits keeps the centred fit.
  //
  // The alignment must come AFTER every opening fit, or a later fit centres
  // the view again (hands-on #2063 H10: the floored view opened centred with
  // the first node above the canvas). React Flow queues a fit until the nodes
  // are measured and runs it later, so this waits until its store has no fit
  // queued or running, and once more one frame later (the opening-fit hook
  // may queue its fit in the same commit), before aligning.
  const flowStore = useStoreApi<AgentFlowNode>()
  const nodesInitialized = useNodesInitialized()
  const openingAligned = useRef(false)
  useEffect(() => {
    if (!nodesInitialized || openingAligned.current) return
    let cancelled = false
    let frameRequest = 0
    let unsubscribe = () => {}
    const fitSettled = () => {
      const state = flowStore.getState()
      return !state.fitViewQueued && state.fitViewResolver === null && state.width > 0 && state.height > 0
    }
    const alignAtTopLeft = () => {
      openingAligned.current = true
      const { width, height } = flowStore.getState()
      const bounds = getNodesBounds(getNodes())
      const { zoom } = getViewport()
      if (!contentExceedsFrame({ width: bounds.width * zoom, height: bounds.height * zoom }, { width, height })) return
      void setViewport({
        zoom,
        x: OPENING_TOP_LEFT_INSET - bounds.x * zoom,
        y: OPENING_TOP_LEFT_INSET - bounds.y * zoom,
      })
    }
    const alignWhenSettled = () => {
      if (cancelled) return
      if (!fitSettled()) {
        unsubscribe = flowStore.subscribe(() => {
          if (!fitSettled()) return
          unsubscribe()
          alignWhenSettled()
        })
        return
      }
      frameRequest = window.requestAnimationFrame(() => {
        if (cancelled) return
        if (fitSettled()) alignAtTopLeft()
        else alignWhenSettled()
      })
    }
    // Fit first so the alignment reads the floored opening zoom; a failed fit
    // still aligns at the zoom the view has.
    fitView(TEAM_GRAPH_FIT_VIEW_OPTIONS).then(alignWhenSettled, alignWhenSettled)
    return () => {
      cancelled = true
      unsubscribe()
      window.cancelAnimationFrame(frameRequest)
    }
  }, [nodesInitialized, flowStore, getNodesBounds, getNodes, getViewport, setViewport, fitView])
  const zoomKeyboard = useZoomableViewKeyboard({
    onZoomIn: pill.onZoomIn,
    onZoomOut: pill.onZoomOut,
    onFit: pill.onFit,
    onZoomTo100: pill.onZoomTo100,
  })
  const handleCanvasKeyDown = useCallback(
    (event: React.KeyboardEvent) => {
      const target = event.target as HTMLElement
      if (target.closest('input, textarea, select, [contenteditable="true"]')) return
      zoomKeyboard(event)
    },
    [zoomKeyboard],
  )
  const [frameSize, setFrameSize] = useState<{ width: number; height: number } | null>(null)
  // The zoom pill's right edge inside the canvas (its bottom-left panel).
  const zoomPanelRef = useRef<HTMLDivElement>(null)
  const [pillEdges, setPillEdges] = useState({ left: 0, right: 0 })
  useEffect(() => {
    const el = canvasDomRef.current
    if (!el) return undefined
    const measure = () => {
      setFrameSize({ width: el.clientWidth, height: el.clientHeight })
      const panel = zoomPanelRef.current
      if (panel) setPillEdges({ left: panel.offsetLeft, right: panel.offsetLeft + panel.offsetWidth })
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return undefined
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    if (zoomPanelRef.current) observer.observe(zoomPanelRef.current)
    return () => observer.disconnect()
  }, [])
  const contentBounds = getNodesBounds(flowNodes)
  // #2063 hands-on H10: the mini-map never covers the zoom pill — it is sized
  // to the room beside it, and left out below its usable minimum.
  const minimapWidth = frameSize != null ? teamMinimapWidth(frameSize.width, pillEdges.right, pillEdges.left) : 0
  const showMinimap =
    minimapWidth > 0 &&
    frameSize != null &&
    contentExceedsFrame(
      { width: contentBounds.width * pill.zoom, height: contentBounds.height * pill.zoom },
      frameSize,
    )

  useEffect(() => {
    setFlowNodes(
      modelNodes.map((n) => {
        const dragged = draggedPositions.current[n.id]
        return dragged ? { ...n, position: dragged } : n
      }),
    )
  }, [modelNodes])

  const onNodesChange = useCallback((changes: NodeChange<AgentFlowNode>[]) => {
    setFlowNodes((prev) => {
      const next = applyNodeChanges(changes, prev)
      for (const change of changes) {
        if (change.type === 'position' && change.position) {
          draggedPositions.current[change.id] = change.position
        }
      }
      return next
    })
  }, [])

  const handleSelectEdge = useCallback((edgeId: string | null) => {
    setSelectedEdgeId(edgeId)
  }, [])

  const flowEdges = useMemo<DelegationFlowEdge[]>(
    () =>
      edges.map((model) => ({
        id: model.id,
        source: model.from,
        target: model.to,
        type: 'delegation' as const,
        markerEnd: { type: MarkerType.ArrowClosed, color: 'var(--color-border)' },
        data: {
          model,
          defaultDepth,
          onToggleMode,
          onSetDepth,
          onDelete: onDeleteEdge,
          selected: model.id === selectedEdgeId,
          onSelect: handleSelectEdge,
        },
      })),
    [edges, selectedEdgeId, defaultDepth, onToggleMode, onSetDepth, onDeleteEdge, handleSelectEdge],
  )

  return (
    <div
      ref={canvasDomRef}
      data-testid="team-graph-canvas"
      className="h-full w-full bg-[var(--color-surface-0)]"
      onKeyDown={handleCanvasKeyDown}
    >
      <TeamGraphCanvasContext.Provider value={canvasContextValue}>
        <TeamGraphFadedContext.Provider value={fadedIds}>
          <ReactFlow
            className="sovereign-flow"
            nodes={flowNodes}
            edges={flowEdges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            onNodesChange={onNodesChange}
            onConnect={handleConnect}
            onConnectEnd={handleConnectEnd}
            isValidConnection={isValidConnection}
            onPaneClick={() => setSelectedEdgeId(null)}
            nodesDraggable
            nodesConnectable
            // Audit fix 5c: React Flow's own `.react-flow__node` wrapper gets a
            // SECOND tabIndex=0 (redundant tab stop) whenever `nodesFocusable` is
            // true (the default). AgentNode already sets its own tabIndex/role on
            // the inner content div when it's clickable (`data.onOpenAgent`), so
            // that inner element stays reachable with this off — this just removes
            // the duplicate outer stop, without touching drag/connect/select.
            nodesFocusable={false}
            elementsSelectable
            {...zoomableCanvasFlowProps}
            minZoom={pill.min}
            proOptions={{ hideAttribution: true }}
            defaultEdgeOptions={{ type: 'delegation' }}
            colorMode="dark"
          >
            <Panel ref={zoomPanelRef} position="bottom-left">
              <ZoomPill {...pill} aria-label="Zoom team graph" />
            </Panel>
            {showMinimap && (
              <MiniMap
                pannable
                zoomable
                // React Flow sizes and scales the mini-map from these two numbers.
                style={{ width: minimapWidth, height: Math.round(minimapWidth * MINIMAP_ASPECT) }}
              />
            )}
          </ReactFlow>
        </TeamGraphFadedContext.Provider>
      </TeamGraphCanvasContext.Provider>
    </div>
  )
}

export function WorkspaceTeamGraph(props: WorkspaceTeamGraphProps) {
  return (
    <ReactFlowProvider>
      <WorkspaceTeamGraphInner {...props} />
    </ReactFlowProvider>
  )
}
