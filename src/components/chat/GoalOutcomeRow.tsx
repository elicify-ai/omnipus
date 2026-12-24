// The lasting goal-ending line. Copy comes from src/lib/goalOutcome.ts;
// native disclosure behaviour is shared with helper events (spec §19–20).
// The headline is drawn by the one system-line renderer (notifications spec
// §11.1, §11.2 goal row): met is a resolved line, not met (rounds used up or
// another ending) a warning line, stopped by you an info line.
import type { ReactNode } from 'react'
import { carrierToSystemLine } from '@/lib/system-line-adapter'
import { describeGoalOutcome, type GoalOutcome } from '@/lib/goalOutcome'
import { OutcomeDisclosure } from './OutcomeDisclosure'
import { SystemLine } from './SystemLine'

export interface GoalOutcomeRowProps {
  outcome: GoalOutcome
  /** The transcript entry id of the ending; names the line (the goal id when absent). */
  messageId?: string
  sessionId?: string
}

export function GoalOutcomeRow({ outcome, messageId, sessionId }: GoalOutcomeRowProps): ReactNode {
  const copy = describeGoalOutcome(outcome)
  const line = carrierToSystemLine({ type: 'goal_outcome', session_id: sessionId ?? '', message_id: messageId ?? outcome.goal_id, outcome })
  if (line === null) return null
  return (
    <OutcomeDisclosure
      label={line.text}
      data-testid="goal-outcome-line"
      data-goal-ending={outcome.ending}
      data-goal-tone={copy.tone}
      detail={copy.detail && (
        <p
          data-testid="goal-outcome-detail"
          className="ml-[var(--space-4)] mt-[var(--space-1)] whitespace-pre-wrap break-words text-[var(--color-secondary)]"
        >
          {copy.detail}
        </p>
      )}
    >
      {/* A lasting ending is part of the record: it is never announced (§11.1). */}
      <SystemLine
        line={line}
        provenance="history"
        testId="goal-outcome-headline"
        textClassName="flex-1 truncate group-open:whitespace-normal group-open:break-words"
      />
      {copy.summary && (
        <span
          data-testid="goal-outcome-summary"
          className="block truncate text-[var(--color-muted)] group-open:whitespace-pre-wrap group-open:break-words"
        >
          {copy.summary}
        </span>
      )}
    </OutcomeDisclosure>
  )
}
