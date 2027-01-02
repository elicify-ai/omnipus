// TaskWebsiteLogins shows which of an agent's website logins a task may use
// unattended. Both task screens share the field and its state hook: Calendar
// saves with its Save button, while the task panel saves each change at once.
import { useId } from 'react'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ErrorState } from '@/components/ui/error-state'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { MAX_TASK_LOGINS, type TaskWebsiteLoginRow, type TaskWebsiteLoginsState } from './useTaskWebsiteLogins'

export function TaskWebsiteLogins({
  logins,
  onToggle,
  disabled = false,
  locked = false,
  labelStyle = 'form',
}: {
  logins: TaskWebsiteLoginsState
  onToggle: (reference: string, tick: boolean) => void
  disabled?: boolean
  /** A save is running: nothing can be ticked, but the focus stays on its box. */
  locked?: boolean
  /** Presentation only: the task panel labels its fields in small capitals. */
  labelStyle?: 'form' | 'section'
}) {
  const headingId = useId()
  return (
    <div className="flex flex-col gap-[var(--space-2)]" data-testid="task-website-logins">
      {labelStyle === 'section' ? (
        <p id={headingId} className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider text-[var(--color-muted)]">
          Website logins
        </p>
      ) : (
        <Label id={headingId}>Website logins</Label>
      )}
      <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
        With Auto off, the task may use these logins without asking.
      </p>
      {logins.ticksLost && (
        <p role="status" className="text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]">
          Approvals belong to the agent. Choose again.
        </p>
      )}
      <LoginList logins={logins} onToggle={onToggle} disabled={disabled} locked={locked} headingId={headingId} />
    </div>
  )
}

function LoginList({
  logins,
  onToggle,
  disabled,
  locked,
  headingId,
}: {
  logins: TaskWebsiteLoginsState
  onToggle: (reference: string, tick: boolean) => void
  disabled: boolean
  locked: boolean
  headingId: string
}) {
  if (!logins.agentChosen) {
    return <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Choose an agent first.</p>
  }
  if (logins.loadFailed) {
    return <ErrorState className="py-[var(--space-2)]" message="Could not load this agent's website logins." onRetry={() => void logins.reload()} />
  }
  if (logins.isLoading) {
    return (
      <div className="space-y-[var(--space-2)]" aria-busy="true" data-testid="task-website-logins-loading">
        <Skeleton className="h-[var(--space-6)] w-full" />
        <Skeleton className="h-[var(--space-6)] w-full" />
      </div>
    )
  }
  return (
    <>
      {logins.refreshFailed && (
        <div role="status" className="flex items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]">
          <span className="flex-1">The logins can&rsquo;t be checked right now — this list may be out of date.</span>
          <Button type="button" variant="ghost" size="sm" onClick={() => void logins.reload()}>Retry</Button>
        </div>
      )}
      {logins.rows.length > 0 && (
        <div role="group" aria-labelledby={headingId} className="flex flex-col gap-[var(--space-2-5)]">
          {logins.rows.map((row) => (
            <LoginRow
              key={row.reference}
              row={row}
              disabled={disabled || (logins.limitReached && !row.ticked)}
              locked={locked}
              onToggle={onToggle}
              onRemove={logins.removeLost}
            />
          ))}
        </div>
      )}
      {logins.limitReached && (
        <p role="status" className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          At most {MAX_TASK_LOGINS} website logins per task.
        </p>
      )}
      {!logins.rows.some((row) => row.state === 'current') && (
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          This agent has no website logins here. Ask it in the chat to sign in somewhere; it will ask you with a secure card.
        </p>
      )}
    </>
  )
}

function LoginRow({
  row,
  disabled,
  locked,
  onToggle,
  onRemove,
}: {
  row: TaskWebsiteLoginRow
  disabled: boolean
  locked: boolean
  onToggle: (reference: string, tick: boolean) => void
  onRemove: (reference: string) => void
}) {
  const id = useId()
  const noteId = `${id}-note`
  const isCurrent = row.state === 'current'
  return (
    <div className="flex items-start gap-[var(--space-2)]">
      <Checkbox
        id={id}
        className="mt-[var(--space-0-5)] aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
        checked={row.ticked}
        disabled={disabled || !isCurrent}
        aria-disabled={locked || undefined}
        aria-describedby={isCurrent ? undefined : noteId}
        onCheckedChange={(value) => { if (!locked) onToggle(row.reference, value === true) }}
      />
      <div className="min-w-0 flex-1 space-y-[var(--space-0-5)]">
        <Label htmlFor={id} className="block space-y-[var(--space-0-5)] text-[length:var(--type-body-compact-size)]">
          <span className="block break-words">{row.site}</span>{' '}
          <span className="block break-words text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
            {[row.label, row.username].filter(Boolean).join(' · ')}
          </span>
        </Label>
        {!isCurrent && (
          <p id={noteId} className="text-[length:var(--type-utility-xs-size)] text-[var(--color-warning)]">
            {row.state === 'ended'
              ? 'No longer valid: this login was replaced or deleted.'
              : 'Replaced or deleted since you ticked it. Tick the new login, or remove this one.'}
          </p>
        )}
      </div>
      {row.state === 'lost' && (
        <Button type="button" variant="ghost" size="sm" aria-describedby={noteId} onClick={() => onRemove(row.reference)}>
          Remove
        </Button>
      )}
    </div>
  )
}
