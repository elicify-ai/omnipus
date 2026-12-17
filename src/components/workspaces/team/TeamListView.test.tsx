/**
 * TeamListView tests — epic #2063 "Team list screen built to the wireframe"
 * (lane T RED; spec docs/internal/specs/team-list-2063-spec.md, test-plan
 * items 1–6).
 *
 * EVERY expected value here is derived from the spec, its datasets (A and B)
 * and the wireframe notes — never from the current component output. On the
 * base commit the component has neither ListGroups, nor a search/Kind filter,
 * nor a card-body button, so these tests are RED for exactly that reason (the
 * red run is saved under /workspace/logs/2063/ta/runs/).
 *
 * Prop contract fixed by this RED pack for lane F (CA-1: the shared search and
 * Kind state lives in WorkspaceTeamTab, which renders the one search row above
 * both views and passes the values down):
 *   search?: string                        — the shared, untrimmed search text
 *   kind?: 'all' | 'conversation' | 'worker'
 *   onClearFilters?: () => void            — the no-match state's Clear filters
 * The cast in renderList keeps typecheck green until lane F lands the props;
 * the tests themselves stay red because the BEHAVIOUR is missing.
 *
 * The search FIELD (typing, Escape, ×) is the parent's search row — those
 * interaction tests live in WorkspaceTeamTab.test.tsx. Here the List receives
 * the shared values as props and is held to what it shows for them.
 */
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUiStore } from '@/store/ui'
import type { Agent, Workspace } from '@/lib/api'
import { makeAgent } from '@/test/factories'
import { TeamListView } from './TeamListView'

// ── Dataset A (spec "Test Datasets": the 5-agent team + the Verifier) ────────
function agentFixture(over: Partial<Agent> & Pick<Agent, 'id' | 'name' | 'type' | 'role'>): Agent {
  return makeAgent({ model: 'scripted-model', ...over })
}

const MIA = agentFixture({ id: 'mia', name: 'Mia', type: 'core', role: 'general' })
const JIM = agentFixture({ id: 'jim', name: 'Jim', type: 'core', role: 'writer' })
const ADA = agentFixture({ id: 'ada', name: 'Ada', type: 'Main', role: 'analyst' })
const OPS = agentFixture({ id: 'ops', name: 'Ops', type: 'Subagent', role: 'itops' })
const SCOUT = agentFixture({ id: 'scout', name: 'Scout', type: 'subagent_3p', role: 'researcher' })
// Dataset A note: "the agents list also holds one System agent (the
// Verifier/Judge) for the Graph scenarios" — it must never reach the list.
const JUDGE = agentFixture({ id: 'judge', name: 'Judge', type: 'system', role: 'general' })

const DATASET_A_AGENTS: Agent[] = [MIA, JIM, ADA, OPS, SCOUT, JUDGE]

function makeWorkspace(coreTeam: string[]): Workspace {
  return {
    id: 'sales',
    name: 'Sales',
    status: 'active',
    pinned: false,
    pin_order: 0,
    task_count: 0,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    revision: '0'.repeat(64),
    core_team: coreTeam,
  } as Workspace
}

// Dataset A: 3 conversation agents + 2 workers.
const SALES = makeWorkspace(['mia', 'jim', 'ada', 'ops', 'scout'])

// #2063 RED: the filter props (search / kind / onClearFilters) do not exist on
// TeamListView until lane F lands them, so the props object is held untyped
// and cast at the single render site below.
type ListProps = Record<string, unknown> // not-wire-format: RED-stage props bag

function listElement(props: ListProps) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return (
    <QueryClientProvider client={client}>
      <TeamListView {...(props as unknown as ListProps & React.ComponentProps<typeof TeamListView>)} />
    </QueryClientProvider>
  )
}

function renderList(overrides: ListProps = {}) {
  // The real store, with ONE action replaced by a spy — the same shape
  // -wu11-agent-profile-reachable.test.tsx uses (spec, Integration Boundaries:
  // "real store in unit tests (spy on the action)").
  const openEditAgentSlideOver = vi.fn()
  useUiStore.setState({ openEditAgentSlideOver, toasts: [] })
  const props: ListProps = {
    workspace: SALES,
    agents: DATASET_A_AGENTS,
    load: 'ready',
    onRetry: vi.fn(),
    workspaces: [SALES],
    busy: false,
    onRemove: vi.fn(),
    onSetUpTeam: vi.fn(),
    addAgent: <span data-testid="list-add-agent-slot" />,
    search: '',
    kind: 'all',
    onClearFilters: vi.fn(),
    ...overrides,
  }
  const utils = render(listElement(props))
  return { ...utils, props, openEditAgentSlideOver }
}

beforeEach(() => {
  useUiStore.setState({ toasts: [] })
})

afterEach(() => {
  cleanup()
})

// ── US-2: two collapsible groups with counts (FR-001..003, S-Q12 A) ──────────
describe('TeamListView — two collapsible groups with counts (#2063 US-2)', () => {
  it('opens with both groups collapsed, showing their counts and no cards', () => {
    renderList()
    const conversation = screen.getByRole('button', { name: 'Agents you chat with 3' })
    const workers = screen.getByRole('button', { name: 'Workers 2' })
    expect(conversation).toHaveAttribute('aria-expanded', 'false')
    expect(workers).toHaveAttribute('aria-expanded', 'false')
    // Collapsed bodies mount no cards.
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-card-ops')).not.toBeInTheDocument()
  })

  it('opens a group on its header and shows exactly that group\'s cards', async () => {
    const user = userEvent.setup()
    renderList()
    await user.click(screen.getByRole('button', { name: 'Workers 2' }))
    expect(screen.getByRole('button', { name: 'Workers 2' })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByTestId('team-card-ops')).toBeInTheDocument()
    expect(screen.getByTestId('team-card-scout')).toBeInTheDocument()
    // Exactly the workers — no conversation card leaked in.
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
  })

  it('shows no group for a kind with no members (FR-002)', () => {
    renderList({ workspace: makeWorkspace(['mia', 'ada']) })
    expect(screen.getByRole('button', { name: 'Agents you chat with 2' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
  })

  it('counts an unknown member under Agents you chat with (FR-003, US-2 AS-4)', () => {
    renderList({ workspace: makeWorkspace(['mia', 'jim', 'ghost-1']) })
    // ghost-1 has no loaded agent: it is filed as an agent you chat with, so
    // it stays visible and removable (today's unknown-id rule, kept).
    expect(screen.getByRole('button', { name: 'Agents you chat with 3' })).toBeInTheDocument()
  })
})

// ── US-3: search (FR-005/006/011, Dataset B). The search VALUE arrives as a
// prop from the parent's shared search row; typing/Escape/× are the parent's
// field and are tested in WorkspaceTeamTab.test.tsx. ──────────────────────────
describe('TeamListView — search filters the members (#2063 US-3, Dataset B)', () => {
  it('shows only the matching card and opens its group while hiding empty groups ("mi")', () => {
    renderList({ search: 'mi' })
    // Dataset B row 1: Mia only; the group with a match opens (FR-006); the
    // group with none is not rendered (FR-002).
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-jim')).not.toBeInTheDocument()
    const group = screen.getByRole('button', { name: 'Agents you chat with 1' })
    expect(group).toHaveAttribute('aria-expanded', 'true')
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
  })

  it('matches a name case-insensitively ("MIA", Dataset B row 2)', () => {
    renderList({ search: 'MIA' })
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-jim')).not.toBeInTheDocument()
  })

  it('trims the search text before matching ("  mia ", Dataset B row 3)', () => {
    renderList({ search: '  mia ' })
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-jim')).not.toBeInTheDocument()
  })

  it('treats search text of only spaces as empty (Dataset B row 4)', () => {
    renderList({ search: '   ' })
    // No filtering: both groups are shown, still collapsed; no no-match text.
    expect(screen.getByRole('button', { name: 'Agents you chat with 3' })).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('button', { name: 'Workers 2' })).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText(/^No agents match/)).not.toBeInTheDocument()
  })

  it('matches an agent by its role label ("writer" → Jim, Dataset B row 5)', () => {
    renderList({ search: 'writer' })
    expect(screen.getByTestId('team-card-jim')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-card-ada')).not.toBeInTheDocument()
  })

  it('matches a two-word role label ("data analyst" → Ada, Dataset B row 6)', () => {
    renderList({ search: 'data analyst' })
    expect(screen.getByTestId('team-card-ada')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-card-jim')).not.toBeInTheDocument()
  })

  it('does not match model text ("sonnet" finds nothing, Dataset B row 7)', () => {
    renderList({ search: 'sonnet' })
    // Every agent carries model "scripted-model"; searching it must find
    // nothing (FR-005: matching covers name, role label, unknown id — nothing
    // else). The no-match state shows instead of any card.
    expect(screen.getByText('No agents match “sonnet”')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
  })

  it('shows the no-match state with no group headers for a search with no match ("zzz", FR-011)', () => {
    renderList({ search: 'zzz' })
    expect(screen.getByText('No agents match “zzz”')).toBeInTheDocument()
    expect(screen.getByText('Try a shorter word, or another kind.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument()
    // The CA trap: never two empty closed groups for a search with no match.
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
  })

  it('finds an unknown member by its id ("ghost", US-3 AS-5, Dataset B row 9)', () => {
    renderList({ workspace: makeWorkspace(['mia', 'ghost-1']), search: 'ghost' })
    expect(screen.getByTestId('team-card-ghost-1')).toBeInTheDocument()
    // The search must also HIDE the non-matching member — a card for mia
    // here would mean nothing is filtered at all.
    expect(screen.queryByTestId('team-card-mia')).not.toBeInTheDocument()
  })

  it('keeps the groups\' open/closed state when the search is cleared (FR-006, Dataset B row 10)', async () => {
    const user = userEvent.setup()
    const { props, rerender } = renderList()
    // The person opens Workers, then searches: the Workers group hides (no
    // match), the conversation group auto-opens.
    await user.click(screen.getByRole('button', { name: 'Workers 2' }))
    rerender(listElement({ ...props, search: 'mi' }))
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
    // Clearing the search does not snap groups shut under the person's eyes.
    rerender(listElement({ ...props, search: '' }))
    expect(screen.getByRole('button', { name: 'Workers 2' })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: 'Agents you chat with 3' })).toHaveAttribute('aria-expanded', 'true')
  })

  it('keeps a group the person collapsed collapsed while the search text is unchanged (Edge Cases)', async () => {
    const user = userEvent.setup()
    const { props, rerender } = renderList()
    rerender(listElement({ ...props, search: 'mi' }))
    const group = () => screen.getByRole('button', { name: 'Agents you chat with 1' })
    expect(group()).toHaveAttribute('aria-expanded', 'true')
    // The person collapses the auto-opened group...
    await user.click(group())
    expect(group()).toHaveAttribute('aria-expanded', 'false')
    // ...it stays collapsed while the text is unchanged (a rerender with the
    // same value is not a change)...
    rerender(listElement({ ...props, search: 'mi' }))
    expect(screen.getByRole('button', { name: 'Agents you chat with 1' })).toHaveAttribute('aria-expanded', 'false')
    // ...and opens again when the search text changes to a value that matches.
    rerender(listElement({ ...props, search: 'jim' }))
    expect(screen.getByRole('button', { name: 'Agents you chat with 1' })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByTestId('team-card-jim')).toBeInTheDocument()
  })
})

// ── US-4: filter by kind (FR-008/011, wireframe row 96) ──────────────────────
describe('TeamListView — the Kind filter (#2063 US-4)', () => {
  it('shows only the Workers group, collapsed, when Kind is Workers (US-4 AS-1, Ambiguity 8)', () => {
    // Wireframe default (Ambiguity 8): a Kind pick alone does NOT open the
    // remaining group — US-8 AS-2 pins it collapsed too.
    renderList({ kind: 'worker' })
    const workers = screen.getByRole('button', { name: 'Workers 2' })
    expect(workers).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
    expect(screen.queryByTestId('team-card-ops')).not.toBeInTheDocument()
  })

  it('combines Kind and search (Workers + "sc" → Scout only, US-4 AS-2)', () => {
    renderList({ kind: 'worker', search: 'sc' })
    expect(screen.getByTestId('team-card-scout')).toBeInTheDocument()
    expect(screen.queryByTestId('team-card-ops')).not.toBeInTheDocument()
    // Ops's model ("scripted-model") also contains "sc" — model text must not
    // match (FR-005), so exactly one worker card shows.
  })

  it('shows "No workers on this team" with Clear filters for a kind with nothing of that kind (US-4 AS-4)', () => {
    renderList({ workspace: makeWorkspace(['mia', 'jim']), kind: 'worker' })
    expect(screen.getByText('No workers on this team')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
  })

  it('shows "No conversation agents on this team" when only workers exist and Kind is conversation', () => {
    renderList({ workspace: makeWorkspace(['ops', 'scout']), kind: 'conversation' })
    expect(screen.getByText('No conversation agents on this team')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument()
  })
})

// ── US-1: a card click opens the editor (FR-012, founder Q149/F37) ───────────
describe('TeamListView — a card click opens the agent editor (#2063 US-1)', () => {
  it('opens the editor once with (agent id, workspace id) when the card body is clicked', async () => {
    const user = userEvent.setup()
    const { openEditAgentSlideOver } = renderList({ workspace: makeWorkspace(['mia']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    await user.click(screen.getByRole('button', { name: 'Open Mia in the agent editor' }))
    expect(openEditAgentSlideOver).toHaveBeenCalledTimes(1)
    expect(openEditAgentSlideOver).toHaveBeenCalledWith('mia', 'sales')
  })

  it('opens the editor on Enter from a focused card body (US-1 AS-2)', async () => {
    const user = userEvent.setup()
    const { openEditAgentSlideOver } = renderList({ workspace: makeWorkspace(['mia']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    screen.getByRole('button', { name: 'Open Mia in the agent editor' }).focus()
    await user.keyboard('{Enter}')
    expect(openEditAgentSlideOver).toHaveBeenCalledTimes(1)
    expect(openEditAgentSlideOver).toHaveBeenCalledWith('mia', 'sales')
  })

  it('opens the editor on Space from a focused card body (FR-012)', async () => {
    const user = userEvent.setup()
    const { openEditAgentSlideOver } = renderList({ workspace: makeWorkspace(['mia']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    screen.getByRole('button', { name: 'Open Mia in the agent editor' }).focus()
    await user.keyboard('{Space}')
    expect(openEditAgentSlideOver).toHaveBeenCalledWith('mia', 'sales')
  })

  it('the ⋯ button opens only the actions menu, never the editor (US-1 AS-3)', async () => {
    const user = userEvent.setup()
    const { openEditAgentSlideOver } = renderList({ workspace: makeWorkspace(['mia']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    await user.click(screen.getByTestId('team-card-actions-mia'))
    // The menu is open (its Edit item is visible)...
    expect(screen.getByRole('button', { name: 'Edit Mia' })).toBeInTheDocument()
    // ...and the editor was not asked to open.
    expect(openEditAgentSlideOver).not.toHaveBeenCalled()
  })

  it('an unknown member\'s card does not open the editor and its menu still offers Remove (US-1 AS-4)', async () => {
    const user = userEvent.setup()
    const { openEditAgentSlideOver } = renderList({ workspace: makeWorkspace(['mia', 'ghost-1']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 2' }))
    // Not clickable: no card-body button exists for an unknown member.
    expect(screen.queryByRole('button', { name: 'Open ghost-1 in the agent editor' })).not.toBeInTheDocument()
    await user.click(screen.getByTestId('team-card-ghost-1'))
    expect(openEditAgentSlideOver).not.toHaveBeenCalled()
    await user.click(screen.getByTestId('team-card-actions-ghost-1'))
    expect(screen.getByRole('button', { name: 'Remove from this workspace' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Edit ghost-1' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Delete everywhere/ })).not.toBeInTheDocument()
  })
})

// ── FR-016: role and model on the card (wireframe agentRow) ──────────────────
describe('TeamListView — the card\'s role and model line (#2063 FR-016)', () => {
  it('shows the role label joined to the model line as "<role> · Model <model>"', async () => {
    const user = userEvent.setup()
    renderList({ workspace: makeWorkspace(['jim']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    // ROLE_VOCABULARY: writer → "Writer" (spec, Existing Codebase Context).
    expect(screen.getByTestId('team-card-model-jim')).toHaveTextContent('Writer · Model scripted-model')
  })

  it('keeps the "needs a model" note on the model line', async () => {
    const user = userEvent.setup()
    const needy = agentFixture({ id: 'jim', name: 'Jim', type: 'core', role: 'writer', needs_model: true, model: '' })
    renderList({ workspace: makeWorkspace(['jim']), agents: [needy] })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    expect(screen.getByTestId('team-card-model-jim')).toHaveTextContent(/needs a model/)
  })
})

// ── US-6: today's states keep working (FR-017, wireframe row 95 "Same") ──────
describe('TeamListView — today\'s states inside the new groups (#2063 US-6)', () => {
  it('loading shows placeholder cards and no groups (US-6 AS-1)', () => {
    renderList({ load: 'loading' })
    expect(screen.getByTestId('team-list-loading')).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
  })

  it('a first-load failure shows the error with Retry, never the empty offer (US-6 AS-2)', async () => {
    const user = userEvent.setup()
    const { props } = renderList({ load: 'error' })
    expect(screen.getByText('Could not load this team.')).toBeInTheDocument()
    expect(screen.queryByTestId('team-empty')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(props.onRetry).toHaveBeenCalledTimes(1)
  })

  it('a failed refresh shows the stale notice with the cached cards (US-6 AS-3)', async () => {
    const user = userEvent.setup()
    renderList({ load: 'stale' })
    expect(screen.getByTestId('team-list-stale')).toHaveTextContent(/may be out of date/)
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    // The cached agents are listed: open the group and find Mia.
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 3' }))
    expect(screen.getByTestId('team-card-mia')).toBeInTheDocument()
  })

  it('an empty team shows today\'s empty state and no groups (US-6 AS-4)', () => {
    renderList({ workspace: makeWorkspace([]) })
    expect(screen.getByText('No agents yet')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Set up a team' })).toBeInTheDocument()
    expect(screen.getByTestId('list-add-agent-slot')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Agents you chat with/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Workers/ })).not.toBeInTheDocument()
  })

  it('removing a member from an open group still works (US-6 AS-5)', async () => {
    const user = userEvent.setup()
    const { props } = renderList({ workspace: makeWorkspace(['jim']) })
    await user.click(screen.getByRole('button', { name: 'Agents you chat with 1' }))
    await user.click(screen.getByTestId('team-card-actions-jim'))
    await user.click(screen.getByRole('button', { name: 'Remove from this workspace' }))
    // ConfirmDialog: the destructive confirm carries the label "Remove".
    await user.click(screen.getByRole('button', { name: 'Remove', exact: true }))
    expect(props.onRemove).toHaveBeenCalledTimes(1)
    expect(props.onRemove).toHaveBeenCalledWith('jim', 'Jim')
  })
})
