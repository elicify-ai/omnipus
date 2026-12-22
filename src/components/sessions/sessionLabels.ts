// Session row words for the Sessions view (Wave 1, FR-025/FR-026/FR-036).
// Labels come from lifecycle_state, execution, and type. Coarse `status`
// never becomes Working: `active` covers working, waiting, and stopped.

import type { Session } from '@/lib/api'

export type SessionStatusTone =
  | 'working'
  | 'waiting'
  | 'queued'
  | 'done'
  | 'failed'
  | 'stopped'
  | 'interrupted'
  | 'no_activity'
  | 'unavailable'

export interface SessionStatusLabel {
  text: string
  tone: SessionStatusTone
}

const STOP_CAUSE_WORDS: Record<NonNullable<Session['stop_note']>['cause'], string> = {
  stop: 'stop',
  redirect_pause: 'redirect pause',
  cascade: 'cascade',
  restart: 'restart',
  timeout: 'timeout',
}

export interface SessionStatusContext {
  /** True only when the server reported this session's lifecycle record as
   *  unreadable (see lifecycleReadFailedSessionIds). */
  lifecycleReadFailed?: boolean
}

/**
 * Queued wins over Working. With no lifecycle_state (#2060, F34):
 * - archived reads Done;
 * - a real read failure reads Unavailable;
 * - no record and no messages: the session never ran, "No activity yet";
 * - no record but messages: it ran, and its record is gone (pruned 90 days
 *   after it last ran). It has no state to report, so no status word (null)
 *   rather than a false "No activity yet" or a false "Unavailable".
 */
export function sessionStatusLabel(session: Session, context: SessionStatusContext = {}): SessionStatusLabel | null {
  if (session.execution === 'queued') return { text: 'Queued', tone: 'queued' }
  switch (session.lifecycle_state) {
    case 'working':
      return { text: 'Working', tone: 'working' }
    case 'waiting_for_answer':
      return { text: 'Waiting', tone: 'waiting' }
    case 'done':
      return { text: 'Done', tone: 'done' }
    case 'failed':
      return { text: 'Failed', tone: 'failed' }
    case 'stopped':
      return { text: stoppedText(session), tone: 'stopped' }
    case 'interrupted':
      return { text: 'Interrupted', tone: 'interrupted' }
    default:
      if (session.status === 'archived') return { text: 'Done', tone: 'done' }
      if (context.lifecycleReadFailed) return { text: 'Unavailable', tone: 'unavailable' }
      if (session.message_count > 0) return null
      return { text: 'No activity yet', tone: 'no_activity' }
  }
}

const LIFECYCLE_READ_FAILED_TOKEN = /^session=(.+): lifecycle_read_unavailable$/

/**
 * Session ids whose lifecycle record the server could not read. GET /sessions
 * reports each such row in `partial_errors` as
 * `session=<id>: lifecycle_read_unavailable` (contracts/openapi.yaml,
 * SessionPage.partial_errors); a missing record adds no token. Other tokens
 * (for example `agent=<id>: session_list_failed`) are ignored here.
 */
export function lifecycleReadFailedSessionIds(partialErrors: readonly string[]): ReadonlySet<string> {
  const ids = new Set<string>()
  for (const token of partialErrors) {
    const match = LIFECYCLE_READ_FAILED_TOKEN.exec(token)
    if (match) ids.add(match[1])
  }
  return ids
}

function stoppedText(session: Session): string {
  const cause = session.stop_note?.cause
  if (!cause) return 'Stopped'
  return `Stopped · ${STOP_CAUSE_WORDS[cause]}`
}

/** Real kind. delegate is Helper, main is Main chat (FR-002). Never the old "HB" abbreviation. */
export function sessionKindLabel(type: Session['type']): string {
  switch (type) {
    case 'delegate':
      return 'Helper'
    case 'channel':
      return 'Channel'
    case 'main':
      return 'Main chat'
    case 'chat':
      return 'Chat'
    case 'task':
      return 'Task'
    case 'scheduled':
      return 'Scheduled'
    case 'verifier':
      return 'Verifier'
    default: {
      const unexpected: never = type
      return unexpected
    }
  }
}

/**
 * Origin-row shell sentence. Undefined (unknown) and 0 (checked, none) draw
 * nothing. Not a roll-up of child sessions — the caller passes this session's
 * own count.
 */
export function backgroundCommandSentence(count: number | undefined): string | null {
  if (count === undefined || count <= 0) return null
  const noun = count === 1 ? 'command' : 'commands'
  return `${count} background ${noun} running`
}
