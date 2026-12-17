// TeamListView — the Team tab's first view (omnipus-system-agent FR-102,
// FR-004, FR-105, FR-109, FR-112; BDD-12.3, BDD-12.5, BDD-12.10, BDD-12.13,
// BDD-5.2; spec §6.3 row "Team list"; F:D20), built to the wireframe by epic
// #2063 (docs/internal/specs/team-list-2063-spec.md, US-1 to US-6).
//
// Two collapsible groups with counts — "Agents you chat with" and "Workers" —
// both collapsed when the view opens (founder S-Q12 A). One card per member:
// avatar, name, kind, role and model, the other workspaces it works in. A
// click (or Enter/Space) on the card body opens the agent's editor (founder
// Q149); the ⋯ button beside it offers Edit, Remove from this workspace and
// Delete everywhere — a sibling, never inside the card button. Omnipus is a
// hidden member of the default workspace and never appears here (its
// self-row lives in the graph view).
//
// Search and Kind (US-3/US-4): the values live in WorkspaceTeamTab, which
// shares them with the Graph and renders the one search row; this view gets
// the values, plus the row itself as a slot placed under the stale notice.
// A non-empty search opens every group with a match; the person may close a
// group again; clearing the search changes no group. A search or Kind with
// no match shows its own message with Clear filters instead of groups.
//
// States: first load → skeleton cards; first load failed → error + Retry
// (never the empty-team offer); refresh failed with cached data → the cached
// cards + "may be out of date"; true empty → "No agents yet" with Set up a
// team and Add agent. Actions are disabled while a membership write runs.
// Delete everywhere lists every workspace the agent is in before it can be
// confirmed, and stays disabled while that list cannot load. (The dependency
// list and "delete everything" of FR-243 arrive with WU-20.)
import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { DotsThree, UsersThree } from '@phosphor-icons/react'
import type { Agent, Workspace } from '@/lib/api'
import { deleteAgent } from '@/lib/api'
import { isOmnipusAgentId, teamKindOf } from '@/lib/omnipus'
import { ROLE_VOCABULARY } from '@/lib/agentIdentity'
import { mutationFailureMessage } from '@/lib/mutationOutcome'
import { useUiStore } from '@/store/ui'
import { AgentMark } from '@/components/agents/AgentMark'
import { providerBindingCopy } from '@/components/agents/AgentCard'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { ErrorState } from '@/components/ui/error-state'
import { IconButton } from '@/components/ui/icon-button'
import { ListGroup } from '@/components/ui/list-group'
import { Skeleton } from '@/components/ui/skeleton'

export type TeamListLoad = 'loading' | 'error' | 'stale' | 'ready' // not-wire-format: UI load state of the Team list's agents source

// ── The shared member filter (#2063 FR-005, FR-008, FR-021) ─────────────────
// One matching rule for the List, the Graph and the count line, so the two
// views always agree on which members match.

/** The Kind filter's value; 'all' = no Kind chosen. */
export type TeamKindFilter = 'all' | 'conversation' | 'worker' // not-wire-format: screen-only filter choice, never stored or sent

export interface TeamMemberFilter { // not-wire-format: screen-only filter state, never stored or sent
  /** The search text as typed (trimmed before matching). */
  search: string
  kind: TeamKindFilter
}

/** The search text matching uses: trimmed, case folded; '' = no search. */
export function normalizedTeamSearch(search: string): string {
  return search.trim().toLowerCase()
}

export function isTeamFilterActive(filter: TeamMemberFilter): boolean {
  return normalizedTeamSearch(filter.search) !== '' || filter.kind !== 'all'
}

/** The label of the agent's role slug (ROLE_VOCABULARY), or undefined. */
export function teamRoleLabel(agent: Agent): string | undefined {
  return ROLE_VOCABULARY.find((row) => row.slug === agent.role)?.label
}

/**
 * Whether a core_team id is shown on the team list: an unknown id (no loaded
 * agent) is, so it stays visible and removable; Omnipus — by its id, even when
 * its agent record is not loaded — and system agents (teamKindOf null) never
 * are.
 */
export function isTeamListMember(id: string, agent: Agent | undefined): boolean {
  if (isOmnipusAgentId(id)) return false
  return !agent || teamKindOf(agent) !== null
}

/** A team-list member's kind; an unknown id is filed as an agent you chat with (CA-2). */
function memberKind(agent: Agent | undefined): 'conversation' | 'worker' {
  return agent && teamKindOf(agent) === 'worker' ? 'worker' : 'conversation'
}

/**
 * FR-005/FR-008: a team-list member matches when its kind fits the Kind
 * filter and the trimmed search text (ignoring case) is part of its name or
 * its role label — or, for an unknown or deleted member, of its id. Nothing
 * else is searched (not the model, the kind label or a graph subtitle).
 */
export function teamMemberMatches(id: string, agent: Agent | undefined, filter: TeamMemberFilter): boolean {
  if (filter.kind !== 'all' && memberKind(agent) !== filter.kind) return false
  const query = normalizedTeamSearch(filter.search)
  if (query === '') return true
  if (!agent) return id.toLowerCase().includes(query)
  const role = teamRoleLabel(agent)
  return agent.name.toLowerCase().includes(query) || (role !== undefined && role.toLowerCase().includes(query))
}

type Member = { id: string; agent: Agent | undefined } // not-wire-format: one core_team id with its loaded agent, UI only

/** The workspace's team-list members, in core_team order. */
export function teamListMembers(workspace: Workspace, agents: Agent[]): Member[] {
  const byId = new Map(agents.map((agent) => [agent.id, agent]))
  return (workspace.core_team ?? [])
    .map((id) => ({ id, agent: byId.get(id) }))
    .filter((member) => isTeamListMember(member.id, member.agent))
}

export interface TeamListViewProps {
  workspace: Workspace
  agents: Agent[]
  load: TeamListLoad
  onRetry: () => void
  /** Every active workspace (other-workspace names, Delete everywhere impact); undefined until loaded. */
  workspaces: Workspace[] | undefined
  /** True while a membership write runs — card actions are disabled. */
  busy: boolean
  onRemove: (agentId: string, agentName: string) => void
  onSetUpTeam: () => void
  /** The shared Add agent control, repeated in the empty state. */
  addAgent: React.ReactNode
  /** The shared search text (WorkspaceTeamTab owns it). */
  search?: string
  /** The shared Kind choice (WorkspaceTeamTab owns it). */
  kind?: TeamKindFilter
  /** Resets search and Kind — the no-match state's Clear filters. */
  onClearFilters?: () => void
  /** The shared search row, shown under the stale notice while the team has members. */
  searchRow?: React.ReactNode
}

type GroupKey = 'conversation' | 'worker' // not-wire-format: which List group, UI only
type GroupsOpen = Record<GroupKey, boolean> // not-wire-format: List group open state, UI only

const GROUP_LABEL: Record<GroupKey, string> = {
  conversation: 'Agents you chat with',
  worker: 'Workers',
}

const GROUPS_CLOSED: GroupsOpen = { conversation: false, worker: false }

/** FR-006: a search opens every group that has a match; the rest keep their state. */
function openGroupsWithMatches(open: GroupsOpen, shown: Record<GroupKey, Member[]>): GroupsOpen {
  return {
    conversation: open.conversation || shown.conversation.length > 0,
    worker: open.worker || shown.worker.length > 0,
  }
}

export function TeamListView(props: TeamListViewProps) {
  const { workspace, agents, load, onRetry, search = '', kind = 'all' } = props
  const query = normalizedTeamSearch(search)
  const filter: TeamMemberFilter = { search, kind }
  const members = teamListMembers(workspace, agents)
  const shownMembers = members.filter((m) => teamMemberMatches(m.id, m.agent, filter))
  const shown: Record<GroupKey, Member[]> = {
    conversation: shownMembers.filter((m) => memberKind(m.agent) === 'conversation'),
    worker: shownMembers.filter((m) => memberKind(m.agent) === 'worker'),
  }

  // Groups start collapsed (S-Q12 A); a search present when the view opens
  // (returning from the Graph) opens the groups that match it (FR-029).
  const [groupsOpen, setGroupsOpen] = useState<GroupsOpen>(() =>
    query === '' ? GROUPS_CLOSED : openGroupsWithMatches(GROUPS_CLOSED, shown),
  )
  // FR-006: react to a CHANGE of the search text only — a re-render with the
  // same text never reopens a group the person closed.
  const [lastQuery, setLastQuery] = useState(query)
  if (query !== lastQuery) {
    setLastQuery(query)
    if (query !== '') setGroupsOpen(openGroupsWithMatches(groupsOpen, shown))
  }

  if (load === 'loading') return <TeamListSkeleton />
  if (load === 'error') {
    return <ErrorState message="Could not load this team." onRetry={onRetry} className="h-full" />
  }

  return (
    <div className="flex h-full flex-col" data-testid="team-list-view">
      {load === 'stale' && (
        <div role="status" className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] pt-[var(--space-2-5)] text-[length:var(--type-caption-size)] text-[var(--color-warning)]" data-testid="team-list-stale">
          <span className="flex-1">Could not refresh — this team may be out of date.</span>
          <Button variant="ghost" size="sm" onClick={onRetry}>Retry</Button>
        </div>
      )}
      {members.length > 0 && props.searchRow}
      {/* The list's own width sets the columns (FR-013): a container query,
          never the window's width. */}
      <div className="@container min-h-0 flex-1 overflow-y-auto p-[var(--space-3)]">
        {members.length === 0 ? (
          <TeamEmptyState onSetUpTeam={props.onSetUpTeam} addAgent={props.addAgent} />
        ) : shownMembers.length === 0 ? (
          <TeamNoMatch search={search.trim()} kind={kind} onClearFilters={props.onClearFilters} />
        ) : (
          (['conversation', 'worker'] as const).map((group) =>
            shown[group].length === 0 ? null : (
              <ListGroup
                key={group}
                label={GROUP_LABEL[group]}
                count={shown[group].length}
                expanded={groupsOpen[group]}
                onExpandedChange={(expanded) => setGroupsOpen((open) => ({ ...open, [group]: expanded }))}
                className="mb-[var(--space-3)]"
                data-testid={`team-group-${group}`}
              >
                <ul className="mt-[var(--space-2)] grid grid-cols-1 gap-[var(--space-2-5)] @min-[560px]:grid-cols-2 @min-[900px]:grid-cols-3">
                  {shown[group].map((member) => (
                    <li key={member.id} className="min-w-0">
                      <TeamAgentCard member={member} {...props} />
                    </li>
                  ))}
                </ul>
              </ListGroup>
            ),
          )
        )}
      </div>
    </div>
  )
}

/** FR-011: the List's no-match state, in place of the groups. */
function TeamNoMatch({ search, kind, onClearFilters }: { search: string; kind: TeamKindFilter; onClearFilters?: () => void }) {
  const title = search !== ''
    ? `No agents match “${search}”`
    : kind === 'worker'
      ? 'No workers on this team'
      : 'No conversation agents on this team'
  return (
    <div className="flex flex-col items-center gap-[var(--space-2)] p-[var(--space-5)] text-center" data-testid="team-no-match">
      <p className="font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">{title}</p>
      {search !== '' && (
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Try a shorter word, or another kind.</p>
      )}
      {onClearFilters && (
        <Button variant="link" size="sm" onClick={onClearFilters}>Clear filters</Button>
      )}
    </div>
  )
}

function kindLabel(agent: Agent | undefined): string {
  if (!agent) return 'Unknown agent'
  if (agent.type === 'subagent_3p') return 'Worker · external program'
  return teamKindOf(agent) === 'worker' ? 'Worker' : 'Conversation agent'
}

function workspacesWith(agentId: string, workspaces: Workspace[] | undefined): Workspace[] | undefined {
  return workspaces?.filter((w) => (w.core_team ?? []).includes(agentId))
}

/** The card's text: name, kind, "<role> · Model <model>", other workspaces (FR-014, FR-016). */
function TeamAgentCardText({ member, others }: { member: Member; others: Workspace[] | undefined }) {
  const { agent, id } = member
  const name = agent?.name ?? id
  const binding = agent ? providerBindingCopy(agent) : null
  const role = agent ? teamRoleLabel(agent) : undefined
  return (
    // Spans, not paragraphs: this text sits inside the card button. Every
    // line wraps instead of being cut with "…" — wrap-anywhere also breaks
    // one long unbroken name or model inside the card (FR-014, Dataset C).
    <span className="flex min-w-0 flex-1 flex-col wrap-anywhere">
      <span className="font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">{name}</span>
      <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]" data-testid={`team-card-kind-${id}`}>{kindLabel(agent)}</span>
      <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]" data-testid={`team-card-model-${id}`}>
        {role ? `${role} · ` : ''}
        {agent?.model ? <>Model <span className="text-[var(--color-secondary)]">{agent.model}</span></> : 'No model set'}
        {binding ? ` · ${binding}` : ''}
      </span>
      <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]" data-testid={`team-card-workspaces-${id}`}>
        {others === undefined
          ? 'Other workspaces unknown'
          : others.length === 0
            ? 'Only in this workspace'
            : `Also in ${others.map((w) => w.name).join(', ')}`}
      </span>
    </span>
  )
}

function TeamAgentCard({ member, workspace, workspaces, busy, onRemove }: TeamListViewProps & { member: Member }) {
  const openEditAgentSlideOver = useUiStore((s) => s.openEditAgentSlideOver)
  const [confirm, setConfirm] = useState<'remove' | 'delete' | null>(null)
  const [menuOpen, setMenuOpen] = useState(false)
  const { agent, id } = member
  const name = agent?.name ?? id
  const memberOf = workspacesWith(id, workspaces)
  const others = memberOf?.filter((w) => w.id !== workspace.id)
  const deleteImpactKnown = memberOf !== undefined
  // Every listed agent offers Delete everywhere (F:D20; BDD-12.18 deletes
  // built-in Mia too) — the server decides and refuses visibly.
  const canDelete = !!agent
  const body = (
    <>
      <AgentMark agent={agent} name={name} size={40} />
      <TeamAgentCardText member={member} others={others} />
    </>
  )

  return (
    <Card className="flex h-full min-w-0 items-start gap-[var(--space-1)] p-[var(--space-1)]" data-testid={`team-card-${id}`}>
      {/* FR-012 (founder Q149): the card body opens the agent's editor. It
          writes nothing, so it stays usable while a membership write runs.
          An unknown member has no agent to edit: its body is plain text. */}
      {agent ? (
        <Button
          variant="ghost"
          aria-label={`Open ${name} in the agent editor`}
          className="h-auto min-w-0 flex-1 items-start justify-start gap-[var(--space-2-5)] whitespace-normal p-[var(--space-2)] text-left font-[var(--font-weight-regular)]"
          onClick={() => openEditAgentSlideOver(id, workspace.id)}
        >
          {body}
        </Button>
      ) : (
        <div className="flex min-w-0 flex-1 items-start gap-[var(--space-2-5)] p-[var(--space-2)]">{body}</div>
      )}
      {/* §6.8 "Popover menu (actions)": a button opens plain buttons — every
          action is reachable by keyboard focus and touch, no hover (BDD-12.10). */}
      <Popover open={menuOpen} onOpenChange={setMenuOpen}>
        <PopoverTrigger asChild>
          <IconButton
            aria-label={`Actions for ${name}`}
            data-testid={`team-card-actions-${id}`}
            disabled={busy}
            className="h-auto w-auto shrink-0 rounded p-[var(--space-1)] text-[var(--color-muted)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-secondary)] pointer-coarse:min-h-[var(--target-touch-minimum)] pointer-coarse:min-w-[var(--target-touch-minimum)]"
          >
            <DotsThree size={18} weight="bold" />
          </IconButton>
        </PopoverTrigger>
        {/* w-56 (224 px) is narrower than the narrowest card column (FR-015);
            long labels wrap inside it. */}
        <PopoverContent align="end" className="flex w-56 flex-col border-[var(--color-border)] bg-[var(--color-surface-1)] p-[var(--space-1)]">
          {/* An unknown member has no profile to edit: Remove only (US-1 AS-4). */}
          {agent && (
            <Button
              variant="ghost"
              className="h-auto justify-start whitespace-normal text-left"
              aria-label={`Edit ${name}`}
              onClick={() => { setMenuOpen(false); openEditAgentSlideOver(id, workspace.id) }}
            >
              Edit
            </Button>
          )}
          <Button variant="ghost" className="h-auto justify-start whitespace-normal text-left" onClick={() => { setMenuOpen(false); setConfirm('remove') }}>
            Remove from this workspace
          </Button>
          {canDelete && (
            <Button
              variant="ghost"
              className="h-auto justify-start whitespace-normal text-left text-[var(--color-error)]"
              disabled={!deleteImpactKnown}
              onClick={() => { setMenuOpen(false); setConfirm('delete') }}
            >
              {deleteImpactKnown ? 'Delete everywhere…' : 'Delete everywhere (workspaces not loaded)'}
            </Button>
          )}
        </PopoverContent>
      </Popover>
      <ConfirmDialog
        open={confirm === 'remove'}
        onOpenChange={(open) => { if (!open) setConfirm(null) }}
        title={`Remove ${name} from ${workspace.name}?`}
        description={`${name} stays available in its other workspaces and can be added back later.`}
        confirmLabel="Remove"
        destructive
        onConfirm={() => {
          setConfirm(null)
          onRemove(id, name)
        }}
      />
      {canDelete && memberOf && (
        <DeleteEverywhereDialog
          open={confirm === 'delete'}
          onOpenChange={(open) => { if (!open) setConfirm(null) }}
          agent={agent}
          memberOf={memberOf}
        />
      )}
    </Card>
  )
}

function DeleteEverywhereDialog({
  open,
  onOpenChange,
  agent,
  memberOf,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent: Agent
  memberOf: Workspace[]
}) {
  const queryClient = useQueryClient()
  const addToast = useUiStore((s) => s.addToast)
  const mutation = useMutation({
    mutationFn: () => deleteAgent(agent.id, agent.revision),
    onSuccess: () => {
      onOpenChange(false)
      void queryClient.invalidateQueries({ queryKey: ['agents'] })
      void queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      addToast({ variant: 'success', message: `Deleted ${agent.name} everywhere` })
    },
    onError: (error: unknown) => {
      onOpenChange(false)
      void queryClient.invalidateQueries({ queryKey: ['agents'] })
      addToast({ variant: 'error', message: `Could not delete ${agent.name}: ${mutationFailureMessage(error)}` })
    },
  })
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={onOpenChange}
      title={`Delete ${agent.name} everywhere?`}
      description={
        <span data-testid="team-delete-impact">
          {memberOf.length === 0
            ? `${agent.name} is in no workspace. Deleting removes the agent for good.`
            : `${agent.name} is removed from every workspace it works in: ${memberOf.map((w) => w.name).join(', ')}. Deleting removes the agent for good.`}
        </span>
      }
      confirmLabel="Delete everywhere"
      destructive
      pending={mutation.isPending}
      onConfirm={() => mutation.mutate()}
    />
  )
}

function TeamEmptyState({ onSetUpTeam, addAgent }: { onSetUpTeam: () => void; addAgent: React.ReactNode }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-[var(--space-2-5)] rounded-xl border border-dashed border-[var(--color-border)] bg-[var(--color-surface-0)] p-[var(--space-5)] text-center" data-testid="team-empty">
      <UsersThree size={32} weight="duotone" className="text-[var(--color-muted)]" aria-hidden="true" />
      <div>
        <p className="font-headline text-[length:var(--type-body-compact-size)] font-bold text-[var(--color-secondary)]">No agents yet</p>
        <p className="mt-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          Let Omnipus set up a whole team for this workspace, or add one agent.
        </p>
      </div>
      <div className="flex flex-wrap items-center justify-center gap-[var(--space-2)]">
        <Button data-testid="team-set-up-team" onClick={onSetUpTeam}>Set up a team</Button>
        {addAgent}
      </div>
    </div>
  )
}

function TeamListSkeleton() {
  return (
    <div className="@container h-full p-[var(--space-3)]">
      <div className="grid grid-cols-1 gap-[var(--space-2-5)] @min-[560px]:grid-cols-2 @min-[900px]:grid-cols-3" data-testid="team-list-loading" aria-busy="true">
        {[0, 1, 2].map((i) => (
          <Skeleton key={i} className="h-[var(--space-8)] w-full rounded-xl" />
        ))}
      </div>
    </div>
  )
}
