import { Fragment, useId, useState, type ReactNode } from 'react'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import type { ToolCall } from '@/lib/api'
import { formatDuration } from '@/lib/formatDuration'
import { humanizeToolName } from '@/lib/humanizeToolName'
import { statusDot } from '@/lib/toolStatusConfig'
import { rendersCompactToolLine } from '@/lib/toolVisibility'
import { displayShortenedToolText, displayToolResultText } from '@/lib/untrustedToolContent'
import { cn } from '@/lib/utils'
import { savedResultText } from '@/lib/savedToolResult'
import { useChatStore } from '@/store/chat'
import { CREATE_IMAGE_TOOL } from '../createdImageProjection'
import { isBashToolName } from './BashOutput'
import { StepRowDescriptionContext } from './stepRowDescriptionContext'
import { detectToolResultSentinels, isHistoryResultPreview } from './toolResultSentinels'
import { isMarshalErrorResult, resolveToolResult, ToolResultSentinelBody } from './toolResultDisplay'

const INLINE_FAILURE_PREVIEW_LIMIT = 4 * 1024

function inlineFailurePreview(text: string): string {
  const preview = displayShortenedToolText(text)
  return preview.length > INLINE_FAILURE_PREVIEW_LIMIT
    ? `${preview.slice(0, INLINE_FAILURE_PREVIEW_LIMIT)}…`
    : preview
}

export function hasStepFailureResult(result: unknown): boolean {
  return isMarshalErrorResult(result) || detectToolResultSentinels(result).any
}

// L6 compact rows qualify only when they are generic, not when a dedicated
// renderer or a saved-result preview owns the call's presentation.
export function isGenericStepCall(tool: string, params: Record<string, unknown> | undefined, result: unknown): boolean {
  // S-65 keeps a delegate status poll as its own name-only line. Questions stay
  // independently actionable (AC-1), including a failed question's own notice.
  if (tool === 'ask_user_question' || (tool === 'delegate' && params?.action === 'status')) return false
  return rendersCompactToolLine(tool, 'normal', params)
    && !isBashToolName(tool)
    && tool !== 'connect_channel'
    && tool !== CREATE_IMAGE_TOOL
    && !isHistoryResultPreview(result)
}

interface StepCallSpan { // not-wire-format: one finished call's start and end, epoch ms
  start: number
  end: number
}

interface StepCall { // not-wire-format: render-only projection of an eligible call
  tool: string
  activityDescription?: string
  /** Absent while the call runs, or when its start or end is unknown. */
  span?: StepCallSpan
  running: boolean
  failed: boolean
  error?: string
  result: unknown
  sessionId?: string
}

export interface StepRow { // not-wire-format: render-only grouping input
  key: string
  node: ReactNode
  call?: StepCall
}

/**
 * AC-9: a finished call's start and end, or undefined when either is unknown.
 * A successful call without duration_ms took less than 1 ms. A cancelled call
 * has no known end: Stop marks it in the page, whenever the work really ended.
 */
export function stepCallSpan(call: Pick<ToolCall, 'status' | 'started_at' | 'duration_ms'>): StepCallSpan | undefined {
  if (call.status === 'running' || call.status === 'cancelled' || !call.started_at) return undefined
  const duration = call.duration_ms ?? (call.status === 'success' ? 0 : NaN)
  const start = Date.parse(call.started_at)
  const end = start + duration
  return Number.isFinite(end) && end >= start ? { start, end } : undefined
}

function stepActionLabel(call: StepCall, others: number): string {
  const suffix = others > 0 ? ` +${others} more` : ''
  const label = call.activityDescription?.trim()
    || humanizeToolName(call.tool).replace(/\s+/gu, ' ').trim()
    || 'Tool'
  return `${Array.from(label).slice(0, 80 - suffix.length).join('').trimEnd()}${suffix}`
}

/** Select only eligible rows, in the order this surface renders them. */
export function runningStepLabel(rows: readonly (Pick<StepRow, 'key' | 'call'> | null)[]): string | null {
  const running = new Set<string>()
  let firstCall: StepCall | undefined
  for (const row of rows) {
    if (!row?.call?.running || running.has(row.key)) continue
    running.add(row.key)
    firstCall ??= row.call
  }
  if (!firstCall) return null
  return stepActionLabel(firstCall, running.size - 1)
}

/** AC-9: latest end minus earliest start, never a sum; null if any call's timing is unknown. */
function stepElapsed(rows: readonly { call: StepCall }[]): string | null {
  let start = Infinity
  let end = -Infinity
  for (const { call: { span } } of rows) {
    if (!span) return null
    start = Math.min(start, span.start)
    end = Math.max(end, span.end)
  }
  const elapsed = end - start
  return elapsed < 1 ? '<1 ms' : formatDuration(elapsed)
}

function ChatToolStep({ rows, partial }: { rows: readonly (StepRow & { call: StepCall })[]; partial: boolean }) {
  const [expanded, setExpanded] = useState(false)
  const bodyId = useId()
  const failed = rows.some(({ call }) => call.failed)
  const failureLabel = failed ? 'Step failed' : ''
  const actionLabel = runningStepLabel(rows)
    ?? stepActionLabel(rows[rows.length - 1].call, partial ? 0 : new Set(rows.map(({ key }) => key)).size - 1)
  const label = failureLabel || `Step · ${actionLabel}`
  const elapsed = partial ? null : stepElapsed(rows)

  return (
    <div>
      <DisclosureRow expanded={expanded} onExpandedChange={setExpanded} expandable aria-controls={bodyId} className="w-full">
        {failed && statusDot('bg-[var(--color-error)]')}
        <span className={cn('min-w-0 whitespace-normal break-words', failed ? 'text-[var(--color-error)]' : 'text-[var(--color-muted)]')}>{label}</span>
        {elapsed && <>{' '}<span className="shrink-0 text-[var(--color-muted)]">· {elapsed}</span></>}
      </DisclosureRow>
      <span className="sr-only" aria-live="polite">{failureLabel}</span>
      <div id={bodyId} hidden={!expanded} className="pl-[var(--space-2-5)]">
        {expanded && rows.map(({ key, node, call }) => {
          const detail = call.failed ? resolveToolResult(call.result, call.error) : undefined
          const reason = call.failed ? call.error?.trim() || savedResultText(call.result) : undefined
          // References already carry a bounded preview. Never open the
          // shared result disclosure, which offers a full-output action.
          const preview = detail?.kind === 'ref' ? displayShortenedToolText(detail.sentinel.preview)
            : detail?.kind === 'json' && typeof reason !== 'string' ? inlineFailurePreview(detail.text)
            : undefined
          return (
            <Fragment key={key}>
              <StepRowDescriptionContext.Provider value={call.activityDescription?.trim() || undefined}>
                {node}
              </StepRowDescriptionContext.Provider>
              {call.failed && (
                <div className="whitespace-pre-wrap break-words text-[length:var(--type-caption-size)] text-[var(--color-error)]">
                  <span>Failed</span>
                  {preview !== undefined ? (
                    <pre tabIndex={0} role="region" aria-label="Tool output preview" className="whitespace-pre-wrap break-all max-h-48 overflow-auto">
                      {preview}
                    </pre>
                  ) : detail && detail.kind !== 'text' && detail.kind !== 'json' && detail.kind !== 'empty'
                    ? <ToolResultSentinelBody resolved={detail} />
                    : typeof reason === 'string' && reason && <div>{displayToolResultText(reason)}</div>}
                </div>
              )}
            </Fragment>
          )
        })}
      </div>
    </div>
  )
}

/** Which ends of this reply may continue in history the page has not loaded. */
export interface UnloadedReplyEdges { // not-wire-format: render-only grouping input
  earlier?: boolean
  later?: boolean
}

/** A reply's first or last loaded row may be a fragment while history goes on beyond it. */
export function useUnloadedReplyEdges(sessionId: string | null | undefined, replyId: string): UnloadedReplyEdges {
  const earlier = useChatStore((s) => {
    const bucket = sessionId ? s.sessionsById[sessionId] : undefined
    return !!bucket?.history?.hasEarlier && bucket.messageOrder[0] === replyId
  })
  const later = useChatStore((s) => {
    const bucket = sessionId ? s.sessionsById[sessionId] : undefined
    return !!bucket?.history?.hasLater && bucket.messageOrder.at(-1) === replyId
  })
  return { earlier, later }
}

/** One reply at a time. Keep source-position wrappers, but a wrapper edge
 * is not itself a boundary. Invisible rows supply no entry. A Step at an
 * unloaded edge makes no claim about its count or time (AC-1/7/8). */
export function groupToolSteps(
  sections: readonly (readonly (StepRow | null)[])[],
  unloaded: UnloadedReplyEdges = {},
): ReactNode[][] {
  const grouped: ReactNode[][] = sections.map(() => [])
  let anchorSection = 0
  let anchorKey = ''
  let run: (StepRow & { call: StepCall })[] = []
  let startsReply = true
  function flush(endsReply = false) {
    if (run.length) {
      const partial = (startsReply && !!unloaded.earlier) || (endsReply && !!unloaded.later)
      grouped[anchorSection].push(<ChatToolStep key={`step-${anchorKey}`} rows={run} partial={partial} />)
      run = []
    }
    startsReply = false
  }
  sections.forEach((rows, section) => {
    for (const row of rows) {
      if (!row) continue
      if (row.call) {
        // Keep the Step under its newest source wrapper so older paging
        // can prepend rows without remounting the focused disclosure.
        if (!run.length || anchorSection !== section) {
          anchorSection = section
          anchorKey = row.key
        }
        run.push({ ...row, call: row.call })
      } else {
        flush()
        grouped[section].push(<Fragment key={row.key}>{row.node}</Fragment>)
      }
    }
  })
  flush(true)
  return grouped
}
