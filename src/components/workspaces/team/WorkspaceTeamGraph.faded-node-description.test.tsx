/**
 * FR-024 / #2063 — the Team graph node's accessible description.
 *
 * A node's description is what assistive technology reads after its name.
 * While a filter fades a node, the description must keep the node usable from
 * its sound alone: it carries the faded notice ("does not match the filters")
 * AND the same click/drag instructions the node's title always carried, with
 * the notice first. A node the filter does not fade carries the instructions
 * only — the faded notice never leaks into it.
 *
 * The description is computed off the real DOM the way a screen reader
 * resolves it: the concatenated text of the elements aria-describedby
 * references, falling back to the title attribute when no aria-describedby is
 * set (the node's aria-label supplies its name, so the title is the
 * description). Direct DOM reads, not an accessible-tree matcher: React
 * Flow's node wrapper stays visibility:hidden in jsdom (nodes are never
 * measured without a real layout engine), which tree-based matchers exclude.
 */

import { describe, it, expect, beforeAll, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { WorkspaceTeamGraph } from './WorkspaceTeamGraph'
import { buildTeamGraphModel, type TeamEditState } from './teamGraphModel'
import type { TeamMemberFilter } from './TeamListView'
import type { Agent } from '@/lib/api'
import { makeAgent } from '@/test/factories'

// React Flow needs a real ResizeObserver + element geometry, which jsdom
// lacks (same shim as the sibling WorkspaceTeamGraph.test.tsx harness).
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
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, value: 800 })
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, value: 600 })
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
    x: 0, y: 0, width: 220, height: 92, top: 0, left: 0, right: 220, bottom: 92, toJSON: () => ({}),
  } as DOMRect)
})

// AgentDelegatePicker is stubbed for the same reason the sibling file stubs
// it: Radix's portal-based DropdownMenu needs geometry jsdom does not have.
// These rows never interact with the picker, and the stub renders no control.
vi.mock('./AgentDelegatePicker', () => ({
  AgentDelegatePicker: ({ source }: { source: { id: string } }) => (
    <span data-testid={`mock-delegate-${source.id}`} />
  ),
}))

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

const AGENTS: Agent[] = [agent('mia', { name: 'Mia' }), agent('jim', { name: 'Jim' })]

const STATE: TeamEditState = {
  members: ['mia', 'jim'],
  edges: [],
  defaultDepth: 3,
}

// The shared member filter, as the List builds it (TeamListView): search
// "mi" matches Mia by name and nothing else in this two-agent team — Jim's
// name ("Jim") and his role label ("General assistant") contain no "mi"
// (FR-005: name and role label are searched, nothing else). The value reaches
// the component through the helper's `filter` JSX attribute, never as a key
// in an object literal — the design-system ts-colors lock reads a `filter`
// key in any object literal as the CSS filter paint property and blocks an
// identifier value there, while a JSX attribute of that name is not a paint
// sink it inspects.
const FILTER_MI: TeamMemberFilter = { search: 'mi', kind: 'all' }

function renderGraphWithFilter(memberFilter: TeamMemberFilter | undefined) {
  const model = buildTeamGraphModel(STATE, AGENTS)
  const props = {
    nodes: model.nodes,
    edges: model.edges,
    workerIds: new Set<string>(),
    editState: STATE,
    defaultDepth: model.defaultDepth,
    onConnect: vi.fn(),
    onToggleMode: vi.fn(),
    onSetDepth: vi.fn(),
    onDeleteEdge: vi.fn(),
    onRemoveMember: vi.fn(),
    onRejectConnection: vi.fn(),
    onOpenAgent: vi.fn(),
  }
  // The filter travels through the JSX attribute, not through a key in the
  // props object: the design-system ts-colors lock reads a `filter` key in
  // any object literal as the CSS filter paint property and blocks an
  // identifier value there, while a JSX attribute of that name is not a
  // paint sink it inspects.
  return render(<WorkspaceTeamGraph {...props} filter={memberFilter} />)
}

// The instructions the node's title carries (AgentNode's title copy in
// WorkspaceTeamGraph.tsx; FR-024 names it as the text the faded description
// must also carry). Transcribed here as the oracle: the expected strings come
// from the requirement and the product copy, never from the fix.
function instructionsFor(name: string): string {
  return `Click to edit ${name} (applies everywhere). Drag the gold dot onto another agent to delegate. Drag the body to reposition.`
}

// The faded notice FR-024 requires after the node's name while it is faded.
const FADED_NOTICE = 'does not match the filters'

/**
 * The node's computed accessible description, read off the real DOM: the
 * concatenated text of the elements its aria-describedby references, or —
 * when no aria-describedby is set — the title attribute, which the
 * accessibility mapping falls back to for the description because the node's
 * aria-label already supplies its name.
 */
function accessibleDescriptionOf(id: string): string {
  const el = screen.getByTestId(`team-node-${id}`)
  const describedBy = el.getAttribute('aria-describedby') ?? ''
  const refs = describedBy.split(/\s+/).filter(Boolean)
  if (refs.length > 0) {
    return refs
      .map((ref) => el.ownerDocument.getElementById(ref)?.textContent ?? '')
      .join(' ')
      .trim()
  }
  return el.getAttribute('title') ?? ''
}

describe('WorkspaceTeamGraph — the faded node keeps its instructions for assistive technology (FR-024, #2063)', () => {
  it('a faded node describes the faded notice and the click/drag instructions, notice first (FR-024)', () => {
    renderGraphWithFilter(FILTER_MI)
    // Setup sanity: the fade machinery actually engaged — Jim does not match
    // "mi" and Mia does, so Jim carries data-faded and Mia does not. Without
    // this, a broken fade could let the row below pass vacuously through the
    // unfaded path.
    expect(
      screen.getByTestId('team-node-jim').getAttribute('data-faded'),
      'Jim does not match the filter, so his node is faded',
    ).toBe('true')
    expect(
      screen.getByTestId('team-node-mia').getAttribute('data-faded'),
      'Mia matches the filter, so her node is not faded and carries no data-faded attribute at all (getAttribute is null when absent)',
    ).toBeNull()

    const fadedDescription = accessibleDescriptionOf('jim')
    expect(fadedDescription, 'the faded node must still say why it is faded (FR-024)').toContain(FADED_NOTICE)
    expect(
      fadedDescription,
      'the faded node must still carry the operating instructions — a faded description that replaces them leaves a screen reader with no way to work the node',
    ).toContain(instructionsFor('Jim'))
    expect(
      fadedDescription.indexOf(FADED_NOTICE),
      'the faded notice comes first, then the same instructions the title carries',
    ).toBeLessThan(fadedDescription.indexOf(instructionsFor('Jim')))
  })

  it('a node the filter does not fade describes the instructions only, never the faded notice (FR-024)', () => {
    renderGraphWithFilter(FILTER_MI)
    const normalDescription = accessibleDescriptionOf('mia')
    expect(normalDescription).toBe(instructionsFor('Mia'))
    expect(normalDescription).not.toContain(FADED_NOTICE)
  })
})
