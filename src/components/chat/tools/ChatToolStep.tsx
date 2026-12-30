import { Fragment, useId, useState, type ReactNode } from 'react'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { humanizeToolName } from '@/lib/humanizeToolName'
import { statusDot } from '@/lib/toolStatusConfig'
import { rendersCompactToolLine } from '@/lib/toolVisibility'
import { displayShortenedToolText, displayToolResultText } from '@/lib/untrustedToolContent'
import { savedResultText } from '@/lib/savedToolResult'
import { CREATE_IMAGE_TOOL } from '../createdImageProjection'
import { isBashToolName } from './BashOutput'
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

interface StepCall { // not-wire-format: render-only projection of an eligible call
  tool: string
  activityDescription?: string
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
  const suffix = running.size > 1 ? ` +${running.size - 1} more` : ''
  const label = firstCall.activityDescription?.trim()
    || humanizeToolName(firstCall.tool).replace(/\s+/gu, ' ').trim()
    || 'Tool'
  return `${Array.from(label).slice(0, 80 - suffix.length).join('').trimEnd()}${suffix}`
}

function ChatToolStep({ rows }: { rows: readonly (StepRow & { call: StepCall })[] }) {
  const [expanded, setExpanded] = useState(false)
  const bodyId = useId()
  const failed = rows.some(({ call }) => call.failed)
  const failureLabel = failed ? 'Step failed' : ''
  const actionLabel = failed ? null : runningStepLabel(rows)
  const label = failureLabel || (actionLabel ? `Step · ${actionLabel}` : 'Step')

  return (
    <div>
      <DisclosureRow expanded={expanded} onExpandedChange={setExpanded} expandable aria-controls={bodyId} className="w-full">
        {failed && statusDot('bg-[var(--color-error)]')}
        <span className={failed ? 'text-[var(--color-error)]' : 'text-[var(--color-muted)]'}>{label}</span>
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
              {node}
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

/** One reply at a time. Keep source-position wrappers, but a wrapper edge
 * is not itself a boundary. Invisible rows supply no entry. */
export function groupToolSteps(sections: readonly (readonly (StepRow | null)[])[]): ReactNode[][] {
  const grouped: ReactNode[][] = sections.map(() => [])
  let anchorSection = 0
  let anchorKey = ''
  let run: (StepRow & { call: StepCall })[] = []
  function flush() {
    if (!run.length) return
    grouped[anchorSection].push(<ChatToolStep key={`step-${anchorKey}`} rows={run} />)
    run = []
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
  flush()
  return grouped
}
