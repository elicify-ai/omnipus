// ExportChooseStep — the export wizard's agent choice (spec "Export · Choose
// agent", B2A-01): the person's own agents only (built-in, locked and system
// agents are never offered), a group of checkboxes with kind labels, a search
// field, the 500-agent note and the "<n> chosen" count, Review gating, the
// empty state and the refusal shown inline. A bundle holds 1 to 500 agents;
// at 500 every unticked box is unavailable.
//
// Review asks the server for the review of every ticked agent (POST
// /packages/export/plan); a refusal there (blank prompt, unreadable file, a
// broken agent rule) is shown above Review, prefixed with the refused agent's
// name when the answer names one (B2A-03), and the step stays with its ticks.
import { useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Check } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { fetchAgents, type Agent } from '@/lib/api'
import { createPackageExportPlan, packageErrorAgentId, packageErrorMessage } from '@/lib/api/packages'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { SearchField } from '@/components/ui/search-field'
import { QueryErrorState } from '@/components/ui/query-error-state'
import { Skeleton } from '@/components/ui/skeleton'
import { BusyNotice, InlineError, StepHeading } from './shared'

/** Most agents one bundle holds (B2A-01, B2A-03). */
export const MAX_AGENTS_PER_BUNDLE = 500 // founder Q125 (3 Dec), base r7 I28

export const EXPORT_CAP_NOTE = 'A bundle can hold up to 500 agents.'

export const EXPORT_EXPIRED_NOTICE = 'The review expired. Check your choice and review again.'

const KIND_LABELS: Partial<Record<Agent['type'], string>> = {
  Main: 'Main',
  Subagent: 'Worker',
  subagent_3p: 'External worker',
}

/** Built-in agents are on every install: locked agents and the core/system types. */
export function isBuiltInAgent(agent: Pick<Agent, 'type' | 'locked'>): boolean {
  return agent.locked || agent.type === 'core' || agent.type === 'system'
}

type PreselectResult = { id: string } | { notice: string } | null

/** Reads `preselect=agent:<id>` against the full agent list (spec US-3.3, Dataset D3). */
function resolvePreselect(preselect: string | undefined, agents: Agent[]): PreselectResult {
  if (preselect === undefined) return null
  const match = /^agent:(.+)$/.exec(preselect)
  if (!match) return { notice: 'This kind of item cannot be exported yet.' }
  const agent = agents.find((a) => a.id === match[1])
  if (!agent) return { notice: 'The agent chosen from its page no longer exists.' }
  if (isBuiltInAgent(agent)) return { notice: 'Built-in agents are on every install and cannot be exported.' }
  return { id: agent.id }
}

interface ExportChooseStepProps {
  preselect?: string
  /** The agents chosen before going to Review and back. */
  initialChosen?: string[]
  /** A notice from a later step (the review expired). */
  notice?: string
  onReviewed: (planId: string, agentIds: string[]) => void
}

export function ExportChooseStep({ preselect, initialChosen, notice, onReviewed }: ExportChooseStepProps) {
  const agentsQuery = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })
  const [filter, setFilter] = useState('')
  // null until the person ticks or unticks a box: until then the choice is
  // the preselected agent (Quick Export), if any.
  const [chosen, setChosen] = useState<string[] | null>(initialChosen && initialChosen.length > 0 ? initialChosen : null)

  const agents = useMemo(() => agentsQuery.data ?? [], [agentsQuery.data])
  const own = useMemo(
    () =>
      agents
        .filter((a) => !isBuiltInAgent(a))
        .sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' })),
    [agents],
  )
  const duplicateNames = useMemo(() => {
    const counts = new Map<string, number>()
    for (const a of own) counts.set(a.name, (counts.get(a.name) ?? 0) + 1)
    return new Set([...counts].filter(([, n]) => n > 1).map(([name]) => name))
  }, [own])

  const preselected = agentsQuery.data ? resolvePreselect(preselect, agents) : null
  // Only agents still offered count: an id that left the list is never sent.
  const chosenIds = useMemo(() => {
    const base = chosen ?? (preselected && 'id' in preselected ? [preselected.id] : [])
    const offered = new Set(own.map((a) => a.id))
    return base.filter((id) => offered.has(id))
  }, [chosen, preselected, own])
  const chosenSet = new Set(chosenIds)
  const atCap = chosenIds.length >= MAX_AGENTS_PER_BUNDLE

  function toggle(id: string, tick: boolean) {
    if (tick && (chosenSet.has(id) || atCap)) return
    setChosen(tick ? [...chosenIds, id] : chosenIds.filter((c) => c !== id))
  }

  const plan = useMutation({
    mutationFn: (agentIds: string[]) => createPackageExportPlan({ scope: 'agents', agent_ids: agentIds }),
    retry: false,
    onSuccess: (result, agentIds) => onReviewed(result.plan_id, agentIds),
  })

  // The refusal text; an answer that names one agent (details.agent_id) is
  // prefixed with that agent's name (B2A-03).
  let refusalText: string | null = null
  if (plan.isError) {
    const base = packageErrorMessage(plan.error, 'export')
    const refusedId = packageErrorAgentId(plan.error)
    const refused = refusedId ? agents.find((a) => a.id === refusedId) : undefined
    refusalText = refused ? `${refused.name}: ${base}` : base
  }

  const query = filter.trim().toLowerCase()
  const shown = query === '' ? own : own.filter((a) => a.name.toLowerCase().includes(query))

  return (
    <section className="flex flex-col gap-[var(--space-3)]">
      <StepHeading>Choose agents</StepHeading>
      <p id="export-cap-note" className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
        {EXPORT_CAP_NOTE}
      </p>
      {/* Shown with the list it refers to, once the list has loaded. */}
      {notice && !agentsQuery.isPending && (
        <Callout variant="info">
          <CalloutDescription>{notice}</CalloutDescription>
        </Callout>
      )}
      {preselected && 'notice' in preselected && (
        <Callout variant="info">
          <CalloutDescription>{preselected.notice}</CalloutDescription>
        </Callout>
      )}
      {agentsQuery.isPending && (
        <div className="flex flex-col gap-[var(--space-2)]" aria-hidden="true">
          <Skeleton className="h-[var(--space-7)] w-full" />
          <Skeleton className="h-[var(--space-7)] w-full" />
        </div>
      )}
      {agentsQuery.isError && (
        <QueryErrorState
          layout="fill"
          message="The agent list could not be loaded."
          onRetry={() => void agentsQuery.refetch()}
        />
      )}
      {agentsQuery.isSuccess && own.length === 0 && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">
          You have no agents of your own yet. Built-in agents are on every install and are not exported.
        </p>
      )}
      {agentsQuery.isSuccess && own.length > 0 && (
        <>
          <SearchField
            value={filter}
            onValueChange={setFilter}
            placeholder="Search agents…"
            aria-label="Search agents"
          />
          {shown.length === 0 ? (
            <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">No agent matches.</p>
          ) : (
            <fieldset className="flex flex-col gap-[var(--space-1)]">
              <legend className="sr-only">Agents to export</legend>
              {shown.map((agent) => {
                const kind = KIND_LABELS[agent.type]
                const label = duplicateNames.has(agent.name) ? `${agent.name} (${agent.id.slice(0, 8)})` : agent.name
                const ticked = chosenSet.has(agent.id)
                const unavailable = !ticked && atCap
                const disabled = unavailable || plan.isPending
                return (
                  <label
                    key={agent.id}
                    className="grid cursor-pointer grid-cols-[auto_minmax(0,1fr)] items-center gap-x-[var(--space-2-5)] gap-y-[var(--space-1)] rounded-[var(--radius-small)] px-[var(--space-2)] py-[var(--space-1)] has-[:disabled]:cursor-not-allowed"
                  >
                    {/*
                      A native checkbox, not the catalogued Radix Checkbox: this
                      list is a plain multi-select whose rows read the box's own
                      checked and disabled state (Space toggles, the disabled
                      state at 500 is announced with the cap note through
                      aria-describedby); the Radix Checkbox is a button that
                      exposes neither as element properties. It wears the
                      catalogued Checkbox's look (src/components/ui/checkbox.tsx:
                      border and surface when unticked, accent fill with a dark
                      tick when ticked, the same forced-colors pairs) instead of
                      the browser's white native box. The disabled dim rides
                      this wrapper, the catalogued Checkbox root's analogue, so
                      box and tick fade together. The row is a two-column grid:
                      the box shares the first grid row with the name line and
                      is centred on it (whatever the badge's height), the
                      description sits under the name in the second column.
                    */}
                    <span className={cn('relative flex h-4 w-4 shrink-0', disabled ? 'opacity-50' : '')}>
                      <input
                        type="checkbox"
                        tabIndex={0}
                        checked={ticked}
                        disabled={disabled}
                        aria-label={label}
                        aria-describedby={unavailable ? 'export-cap-note' : undefined}
                        onChange={(event) => toggle(agent.id, event.target.checked)}
                        className="peer m-0 h-4 w-4 shrink-0 cursor-pointer appearance-none rounded-sm border border-[var(--color-border)] bg-[var(--color-surface-1)] checked:border-[var(--color-accent)] checked:bg-[var(--color-accent)] checked:forced-colors:border-[HighlightText] checked:forced-colors:bg-[Highlight] disabled:cursor-not-allowed"
                      />
                      <Check
                        size={10}
                        weight="bold"
                        aria-hidden="true"
                        className="pointer-events-none absolute inset-0 m-auto hidden text-[var(--color-primary)] peer-checked:block peer-checked:forced-colors:text-[HighlightText]"
                      />
                    </span>
                    <span className="flex min-w-0 flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                      <span>{label}</span>
                      {kind && <Badge variant="outline">{kind}</Badge>}
                    </span>
                    {agent.description && (
                      <span className="col-start-2 justify-self-start whitespace-normal text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                        {agent.description}
                      </span>
                    )}
                  </label>
                )
              })}
            </fieldset>
          )}
          <InlineError text={refusalText} />
          {plan.isPending && <BusyNotice>Preparing the review…</BusyNotice>}
          <div className="flex flex-wrap items-center gap-[var(--space-2-5)]">
            <Button disabled={chosenIds.length === 0 || plan.isPending} onClick={() => plan.mutate(chosenIds)}>
              Review
            </Button>
            {chosenIds.length === 0 ? (
              <span className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                Choose at least one agent to continue.
              </span>
            ) : (
              <span aria-live="polite" className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
                {`${chosenIds.length} chosen`}
              </span>
            )}
          </div>
        </>
      )}
    </section>
  )
}
