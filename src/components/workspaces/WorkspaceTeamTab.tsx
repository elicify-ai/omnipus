import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Graph, ListBullets, Plus, UsersThree } from '@phosphor-icons/react'
import { fetchAgents, fetchWorkspaceDelegation, workspacesQueryKeys } from '@/lib/api'
import { useOpenOmnipus } from '@/hooks/useOpenOmnipus'
import { useUiStore } from '@/store/ui'
import { AutoSaveIndicator } from '@/components/ui/AutoSaveIndicator'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { FilterMenu } from '@/components/ui/filter-menu'
import { SearchField, SearchToolbar } from '@/components/ui/search-field'
import { ViewSwitch } from '@/components/ui/view-switch'
import { useActiveWorkspace } from './WorkspaceTabContainer'
import { AddAgentPicker, type PickerListState } from './team/AddAgentPicker'
import { TeamGraphView } from './team/TeamGraphView'
import {
  TeamListView,
  isTeamFilterActive,
  teamListMembers,
  teamMemberMatches,
  type TeamKindFilter,
  type TeamListLoad,
  type TeamMemberFilter,
} from './team/TeamListView'
import { useTeamMembership } from './team/useTeamMembership'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'

// ── Team tab (omnipus-system-agent FR-102–FR-104, FR-109, FR-111, FR-112;
// F:D20, F:D21; ADR-20261011 OSA-10 U6/U7) ───────────────────────────────────
// The workspace's agent home: list first, delegation graph second (a
// catalogued ViewSwitch, arrow keys move between the two views). The one Add
// agent control offers "Create with Omnipus" (Omnipus's chat opens with W1
// for this workspace; the active workspace stays) and "Add an existing
// agent" (the eligibility picker). Membership writes from the list are
// explicit and truthful (useTeamMembership); the graph view keeps its own
// delegation autosave.
//
// Epic #2063 (docs/internal/specs/team-list-2063-spec.md, CA-1): this
// component renders both views, so it owns the ONE search text and the ONE
// Kind choice they share (US-8) and the one search row above them — search
// field, Kind filter, count line and Clear filters. Screen state only:
// nothing is stored, sent or put in the URL, and closing the panel resets it.
// ─────────────────────────────────────────────────────────────────────────────

type TeamView = 'list' | 'graph' // not-wire-format: which Team view is shown

interface WorkspaceTeamTabProps {
  workspaceId: string
}

// workspaceId is accepted for API symmetry with the route wrapper
// (workspaces.$workspaceId.team.tsx passes it through), but this component
// resolves the active workspace from WorkspaceTabContainer's context instead.
export function WorkspaceTeamTab(props: WorkspaceTeamTabProps) {
  void props
  const workspace = useActiveWorkspace()
  const [view, setView] = useState<TeamView>('list')
  const [search, setSearch] = useState('')
  const [kind, setKind] = useState<TeamKindFilter>('all')
  const searchFieldRef = useRef<HTMLInputElement>(null)
  const openOmnipus = useOpenOmnipus()
  const membership = useTeamMembership(workspace)

  // Close any open agent slide-over when leaving the Team tab so it doesn't
  // phantom-reopen on return.
  useEffect(() => () => useUiStore.getState().closeEditAgentSlideOver(), [])

  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents, staleTime: 60_000 })
  // Warm the delegation graph even while the list is shown, so switching to
  // Graph opens the editor at once (same key and freshness as the graph view).
  useQuery({
    queryKey: workspacesQueryKeys.delegation(workspace.id),
    queryFn: () => fetchWorkspaceDelegation(workspace.id),
    staleTime: 15_000,
    enabled: !!workspace.id,
  })
  const workspacesQuery = useQuery({
    ...activeWorkspacesQueryOptions,
    staleTime: 30_000,
  })

  const load: TeamListLoad = agentsQuery.isPending
    ? 'loading'
    : agentsQuery.isError
      ? (agentsQuery.data ? 'stale' : 'error')
      : 'ready'
  const pickerState: PickerListState = load
  const agents = agentsQuery.data ?? []
  const memberIds = new Set(workspace.core_team ?? [])
  const busy = membership.status.kind === 'saving'

  // FR-004: the search row shows while the team has members and the agents
  // list is loaded or cached — never while loading, after a failed first
  // load, or for an empty team. FR-009: the counts cover team-list members
  // only (not the Verifier, not Omnipus).
  const filter: TeamMemberFilter = { search, kind }
  const listMembers = load === 'ready' || load === 'stale' ? teamListMembers(workspace, agents) : []
  const shownCount = listMembers.filter((m) => teamMemberMatches(m.id, m.agent, filter)).length
  const clearFilters = () => {
    setSearch('')
    setKind('all')
    searchFieldRef.current?.focus()
  }
  const searchRow = listMembers.length > 0 ? (
    <TeamSearchRow
      search={search}
      onSearchChange={setSearch}
      kind={kind}
      onKindChange={setKind}
      shown={shownCount}
      total={listMembers.length}
      onClearFilters={clearFilters}
      searchFieldRef={searchFieldRef}
    />
  ) : null

  const startWorkflow = (workflow: 'W1' | 'W18') =>
    openOmnipus({ workflow, workspaceId: workspace.id, workspaceName: workspace.name })

  const addAgent = (
    <TeamAddAgentMenu
      onCreateWithOmnipus={() => startWorkflow('W1')}
      picker={(controlled) => (
        // ADR-075 FR-047: the browser-access disclosure travels inside the picker.
        <AddAgentPicker
          agents={agents}
          memberIds={memberIds}
          workspaces={workspacesQuery.data}
          listState={pickerState}
          onRetry={() => void agentsQuery.refetch()}
          controlled={controlled}
          onAdd={(agentId) => {
            const name = agents.find((agent) => agent.id === agentId)?.name ?? agentId
            void membership.add(agentId, name)
          }}
        />
      )}
    />
  )

  return (
    <div className="absolute inset-0 flex flex-col overflow-hidden" data-testid="workspace-team-tab">
      <div className="flex flex-wrap items-center gap-[var(--space-2-5)] border-b border-[var(--color-border)] bg-[var(--color-surface-1)] px-[var(--space-3)] py-[var(--space-2)]">
        <div className="flex min-w-0 flex-1 items-center gap-[var(--space-2)]">
          <UsersThree size={18} weight="duotone" className="shrink-0 text-[var(--color-accent)]" aria-hidden="true" />
          <h2 className="font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">Team &amp; delegation</h2>
        </div>
        <ViewSwitch<TeamView>
          aria-label="Team view"
          value={view}
          onValueChange={setView}
          options={[
            { value: 'list', label: 'List', icon: <ListBullets size={14} aria-hidden="true" />, testId: 'team-view-list' },
            { value: 'graph', label: 'Graph', icon: <Graph size={14} aria-hidden="true" />, testId: 'team-view-graph' },
          ]}
        />
        {/* The list view's Add agent menu; the graph view carries its own picker. */}
        {view === 'list' && addAgent}
      </div>

      {membership.status.kind === 'uncertain' && (
        <div
          role="status"
          data-testid="team-membership-uncertain"
          className="flex items-center gap-[var(--space-2)] bg-[var(--color-surface-2)] px-[var(--space-3)] py-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-warning)]"
        >
          <span className="flex-1">
            {membership.status.action === 'add' ? 'Adding' : 'Removing'} {membership.status.agentName} was not confirmed.
          </span>
          <Button variant="ghost" size="sm" onClick={() => void membership.retry()}>Retry</Button>
        </div>
      )}

      <div className="relative min-h-0 flex-1">
        {view === 'list' ? (
          <TeamListView
            workspace={workspace}
            agents={agents}
            load={load}
            onRetry={() => void agentsQuery.refetch()}
            workspaces={workspacesQuery.data}
            busy={busy}
            onRemove={(agentId, name) => void membership.remove(agentId, name)}
            onSetUpTeam={() => startWorkflow('W18')}
            addAgent={addAgent}
            search={search}
            kind={kind}
            onClearFilters={clearFilters}
            searchRow={searchRow}
          />
        ) : (
          <div className="absolute inset-0 flex flex-col">
            {searchRow}
            <div className="relative min-h-0 flex-1">
              <TeamGraphView
                renderSaveStatus={(state) => <AutoSaveIndicator {...state} />}
                onCreateWithOmnipus={() => startWorkflow('W1')}
                workspaces={workspacesQuery.data}
                filter={filter}
              />
            </div>
          </div>
        )}
      </div>
      {/* The unified global-agent editor is NOT mounted here: it is
          store-driven (reads editAgentId) and hosted ONCE in the app shell. */}
    </div>
  )
}

const KIND_LABEL: Record<Exclude<TeamKindFilter, 'all'>, string> = {
  conversation: 'Conversation agents',
  worker: 'Workers',
}

/**
 * The one search row above both views (#2063 FR-004, FR-007–FR-010): the kit
 * SearchField (Escape and × clear and keep focus), the Kind FilterMenu, a
 * polite count line and Clear filters while a search or Kind is active.
 */
function TeamSearchRow({
  search,
  onSearchChange,
  kind,
  onKindChange,
  shown,
  total,
  onClearFilters,
  searchFieldRef,
}: {
  search: string
  onSearchChange: (search: string) => void
  kind: TeamKindFilter
  onKindChange: (kind: TeamKindFilter) => void
  shown: number
  total: number
  onClearFilters: () => void
  searchFieldRef: React.Ref<HTMLInputElement>
}) {
  const query = search.trim()
  const count = query === '' ? `${shown} of ${total} agents` : `${shown} of ${total} agents matching “${query}”`
  return (
    <div className="flex flex-col gap-[var(--space-1)] border-b border-[var(--color-border)] px-[var(--space-3)] py-[var(--space-2)]" data-testid="team-search-row">
      <SearchToolbar>
        <SearchField
          ref={searchFieldRef}
          value={search}
          onValueChange={onSearchChange}
          placeholder="Search agents…"
          aria-label="Search agents"
          data-testid="team-search"
        />
        <FilterMenu
          mode="single"
          label={kind === 'all' ? 'Kind' : KIND_LABEL[kind]}
          aria-label="Filter by kind"
          clearLabel="All kinds"
          value={kind === 'all' ? null : kind}
          onChange={(value) => onKindChange(value === 'conversation' || value === 'worker' ? value : 'all')}
          options={[
            { value: 'conversation', label: KIND_LABEL.conversation },
            { value: 'worker', label: KIND_LABEL.worker },
          ]}
          data-testid="team-kind-filter"
        />
      </SearchToolbar>
      <div className="flex flex-wrap items-center gap-x-[var(--space-2)]">
        <p role="status" aria-live="polite" className="min-w-0 wrap-anywhere text-[length:var(--type-caption-size)] text-[var(--color-muted)]" data-testid="team-filter-count">
          {count}
        </p>
        {isTeamFilterActive({ search, kind }) && (
          <Button variant="link" size="sm" onClick={onClearFilters} data-testid="team-clear-filters">
            Clear filters
          </Button>
        )}
      </div>
    </div>
  )
}

type PickerControl = { open: boolean; onOpenChange: (open: boolean) => void; anchor: React.ReactNode } // not-wire-format: UI wiring between the Add menu and the picker

/**
 * FR-103: Team's Add agent is a menu with exactly two choices — "Create with
 * Omnipus" and "Add an existing agent" (the eligibility picker, anchored to
 * the same control). Opens on Enter/Space and on click, never on hover.
 */
function TeamAddAgentMenu({
  onCreateWithOmnipus,
  picker,
}: {
  onCreateWithOmnipus: () => void
  picker: (control: PickerControl) => React.ReactNode
}) {
  const [pickerOpen, setPickerOpen] = useState(false)
  // Set when "Add an existing agent" is chosen: the menu's own focus return
  // would otherwise dismiss the picker it is about to open.
  const openPickerOnClose = useRef(false)
  const menu = (
    <span className="inline-flex">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button size="sm" variant="outline" data-testid="team-add-agent-menu" className="gap-[var(--space-1)]">
            <Plus size={14} weight="bold" aria-hidden="true" />
            Add agent
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="min-w-[220px] border border-[var(--color-border)] bg-[var(--color-surface-1)]"
          onCloseAutoFocus={(event) => {
            if (!openPickerOnClose.current) return
            openPickerOnClose.current = false
            event.preventDefault()
            setPickerOpen(true)
          }}
        >
          <DropdownMenuItem data-testid="team-add-agent-create-with-omnipus" onSelect={onCreateWithOmnipus}>
            Create with Omnipus
          </DropdownMenuItem>
          <DropdownMenuItem
            data-testid="team-add-agent-existing"
            onSelect={() => { openPickerOnClose.current = true }}
          >
            Add an existing agent
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </span>
  )
  return <>{picker({ open: pickerOpen, onOpenChange: setPickerOpen, anchor: menu })}</>
}
