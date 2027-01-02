// ImportResultStep — the import's result (spec "Import · Result"): the
// summary at once, the server's warnings and secrets to enter again, Open
// Team and Import another. Several agents show the shared workspace or the
// number of distinct workspaces, with every final name and the one-after-another
// notice; the chat action is offered for a one-agent import only, several
// agents are opened from the Team. The chat action needs the new agent's type, so it
// is looked up once (a plain effect, never retried): a Main agent gets "Open
// chat"; a failed lookup keeps the result and points to the Team instead.
// While the agent is still starting (activation pending) the activation
// message is shown and there is no lookup and no chat action. The undone
// forms (ImportUndoneResult) name every agent the undo removed.
import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { fetchAgent, invalidateAfterAgentCreate } from '@/lib/api'
import {
  packageErrorText,
  PACKAGE_TEXT,
  type PackageImportRemovedAgent,
  type PackageImportResult,
  type PackageImportUndoResult,
  type PackageImportUndoneDetails,
} from '@/lib/api/packages'
import { Button } from '@/components/ui/button'
import { Callout, CalloutDescription } from '@/components/ui/callout'
import { Spinner } from '@/components/ui/spinner'
import { StepHeading } from './shared'
import { MessageList, SecretList, SeveralAgentsNotice } from './ImportPreviewStep'
import { ItemRows } from './ItemRows'
import { addedAgentsText, addedWorkspaceCount } from './importPlacement'
import { toItemMessages, toItemRows } from './itemRowsAdapter'
import { undoItemName, undoKeptFilesText, undoOutcomeText, undoUntilText, ITEM_ROWS_TEXT } from './itemRowsText'

interface ImportResultStepProps {
  result: PackageImportResult
  workspaceName: string
  onOpenTeam: () => void
  onImportAnother: () => void
  onOpenChat: (agentId: string) => void
  /** Starts "Undo this import" (one plain confirm, no password: CA ruling 55). */
  onUndo?: () => void
}

type Lookup = 'loading' | 'main' | 'other' | 'failed'

/** Undo is offered while undo_until has not passed (B8R-22, Q139). */
function undoOffered(undoUntil: string | undefined): undoUntil is string {
  if (!undoUntil) return false
  const until = Date.parse(undoUntil)
  return !Number.isNaN(until) && until > Date.now()
}

export function ImportResultStep({ result, workspaceName, onOpenTeam, onImportAnother, onOpenChat, onUndo }: ImportResultStepProps) {
  const queryClient = useQueryClient()
  // Every kind is in items (base 2.2); an answer without them keeps the landed form.
  const items = result.items && result.items.length > 0 ? result.items : undefined
  const several = result.created.length > 1
  const summary = addedAgentsText(result.created[0]?.name ?? '', result.created.length, addedWorkspaceCount(result.created), workspaceName)
  // The chat action and its lookup belong to a one-agent import only.
  const created = several ? undefined : result.created[0]
  const active = result.activation === 'active'
  const [lookup, setLookup] = useState<Lookup>('loading')

  // The agent and workspace lists change once per import.
  const invalidated = useRef(false)
  useEffect(() => {
    if (invalidated.current) return
    invalidated.current = true
    invalidateAfterAgentCreate(queryClient)
  }, [queryClient])

  const newId = created?.new_id
  useEffect(() => {
    if (!active || !newId) return
    let current = true
    fetchAgent(newId).then(
      (agent) => {
        if (current) setLookup(agent.type === 'Main' ? 'main' : 'other')
      },
      () => {
        if (current) setLookup('failed')
      },
    )
    return () => {
      current = false
    }
  }, [active, newId])

  return (
    <section className="flex flex-col gap-[var(--space-3)]">
      <StepHeading>Result</StepHeading>
      {summary && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">{summary}</p>
      )}
      {several && (
        <>
          <ul className="flex list-disc flex-col gap-[var(--space-1)] pl-[var(--space-4)] text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
            {result.created.map((row) => (
              <li key={row.new_id}>{row.name}</li>
            ))}
          </ul>
          <SeveralAgentsNotice count={result.created.length} />
        </>
      )}
      {result.activation_message && (
        <Callout variant="info">
          <CalloutDescription>{result.activation_message}</CalloutDescription>
        </Callout>
      )}
      {items ? (
        <ItemRows status="ready" tense="done" rows={toItemRows(items, 'done')} warnings={toItemMessages(result.warnings)} />
      ) : (
        result.warnings.length > 0 && <MessageList rows={result.warnings} />
      )}
      <SecretList secrets={result.needs_secrets} />
      {onUndo && undoOffered(result.undo_until) && (
        <div className="flex flex-wrap items-center justify-between gap-[var(--space-2)] rounded-md border border-[var(--color-border)] p-[var(--space-3)]">
          <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
            {undoUntilText(result.undo_until)}
          </p>
          <Button variant="outline" onClick={onUndo}>
            Undo this import
          </Button>
        </div>
      )}
      {active && lookup === 'failed' && (
        <p className="text-[length:var(--type-body-compact-size)] text-[var(--color-muted)]">Open it from the Team.</p>
      )}
      <div className="flex flex-wrap items-center gap-[var(--space-2)]">
        {/* Open Team opens the workspace of the first created (added) agent. A
            skill-only import, or one that only replaced or merged agents, has no
            created row (replaced rows carry target_id, no workspace_id), so the
            button could not work and is hidden (CA ruling 230). */}
        {result.created[0]?.workspace_id && (
          <Button variant="outline" onClick={onOpenTeam}>
            Open Team
          </Button>
        )}
        {active && newId && lookup === 'loading' && <Spinner label="Checking the new agent" />}
        {active && lookup === 'main' && newId && <Button onClick={() => onOpenChat(newId)}>Open chat</Button>}
        <Button variant="outline" onClick={onImportAnother}>
          Import another
        </Button>
      </div>
    </section>
  )
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

/**
 * True when the undo removed work made with an agent: a chat deleted, a task
 * assignment removed or a delegation line removed. Its place in a workspace
 * team (the import itself adds it) and chats kept because shared are not work
 * removed, so they alone keep the plain undone lead.
 */
function removedWork(row: PackageImportRemovedAgent): boolean {
  return row.sessions_deleted > 0 || row.tasks_unassigned > 0 || row.delegation_lines_removed > 0
}

/** What the cascade removed and kept for one agent; parts with a zero count are left out. */
export function removedWorkText(row: PackageImportRemovedAgent): string {
  const removed: string[] = []
  if (row.sessions_deleted > 0) removed.push(plural(row.sessions_deleted, 'chat', 'chats'))
  if (row.tasks_unassigned > 0) {
    removed.push(`${plural(row.tasks_unassigned, 'task assignment', 'task assignments')} (the tasks are kept)`)
  }
  if (row.delegation_lines_removed > 0) {
    removed.push(plural(row.delegation_lines_removed, 'delegation line', 'delegation lines'))
  }
  if (row.workspaces_updated > 0) {
    removed.push(`its place in ${plural(row.workspaces_updated, 'workspace team', 'workspace teams')}`)
  }
  const parts: string[] = []
  if (removed.length > 0) parts.push(`Removed: ${removed.join(', ')}.`)
  if (row.sessions_kept_shared > 0) {
    parts.push(`Kept: ${plural(row.sessions_kept_shared, 'chat', 'chats')} shared with other agents.`)
  }
  return parts.join(' ')
}

interface ImportUndoneResultProps {
  details: PackageImportUndoneDetails | undefined
  onStartOver: () => void
}

/** Shows what automatic rollback removed and which files it kept. */
export function ImportUndoneResult({ details, onStartOver }: ImportUndoneResultProps) {
  const removed = details?.removed_with_work ?? []
  const keptFiles = undoKeptFilesText(details?.leftovers, details?.leftover_count, details?.removed_items ?? [])
  const lead = keptFiles ? PACKAGE_TEXT.importWasUndone : packageErrorText.import_rolled_back
  return (
    <section className="flex flex-col gap-[var(--space-3)]">
      <StepHeading>Result</StepHeading>
      <Callout variant="error">
        <CalloutDescription>{removed.some(removedWork) ? `${lead} ${PACKAGE_TEXT.undoRemovedWork}` : lead}</CalloutDescription>
      </Callout>
      {keptFiles && (
        <Callout variant="warning">
          <CalloutDescription>{keptFiles}</CalloutDescription>
        </Callout>
      )}
      {removed.length > 0 && (
        <ul className="flex list-disc flex-col gap-[var(--space-2)] pl-[var(--space-4)]">
          {removed.map((row) => {
            const detail = removedWorkText(row)
            return (
              <li key={row.new_id} className="text-[length:var(--type-body-compact-size)] text-[var(--color-secondary)]">
                <span className="font-semibold">{row.name}</span>
                {detail && (
                  <span className="block text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{detail}</span>
                )}
              </li>
            )
          })}
        </ul>
      )}
      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button onClick={onStartOver}>Start over</Button>
      </div>
    </section>
  )
}

interface ImportUndoOutcomeProps {
  result: PackageImportUndoResult
  onStartOver: () => void
}

/**
 * The outcome of "Undo this import" (B8R-27): what was put back, every kept
 * item and file with its place, undo warnings, and the removed and restored rows.
 * Focus goes to the heading.
 */
export function ImportUndoOutcome({ result, onStartOver }: ImportUndoOutcomeProps) {
  const kept = result.kept_items.map(undoItemName)
  const keptFiles = undoKeptFilesText(result.leftovers, result.leftover_count, [...result.kept_items, ...result.removed_items])
  const warnings = result.warnings ?? []
  return (
    <section className="flex flex-col gap-[var(--space-3)]">
      <StepHeading>Import undone</StepHeading>
      <Callout variant={kept.length > 0 ? 'warning' : 'info'}>
        <CalloutDescription>{undoOutcomeText(result.removed_items.length, kept)}</CalloutDescription>
      </Callout>
      {keptFiles && (
        <Callout variant="warning">
          <CalloutDescription>{keptFiles}</CalloutDescription>
        </Callout>
      )}
      {warnings.length > 0 && (
        <Callout variant="warning" data-testid="import-undo-warnings">
          <MessageList rows={warnings} />
        </Callout>
      )}
      {result.removed_items.length > 0 && (
        <ItemRows status="ready" tense="done" rows={toItemRows(result.removed_items, 'done')} />
      )}
      <div className="flex flex-wrap gap-[var(--space-2)]">
        <Button onClick={onStartOver}>{ITEM_ROWS_TEXT.startOver}</Button>
      </div>
    </section>
  )
}
