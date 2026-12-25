// ErrorDetailDisclosure — the verbose-only "Technical details" disclosure for
// typed LLM errors (ADR-051). Extracted verbatim from ChatScreen.tsx's
// VirtualAssistantMessageRow (the historical/replay render path) so the U8
// participant-label work could keep that grandfathered file from growing; the
// JSX is unchanged. Mounted ONLY when (status==='error' && errorCode &&
// verbose && (errorDetail || a live fact || a Debug ID row)), ABSENT from the
// DOM otherwise; so a reloaded error shows only at Debug, with its IDs. Replay frames carry
// no errorDetail (the gateway strips it before persisting), so on the
// historical path this effectively fires only when a live error bubble with
// detail set is still in the ring buffer after a reload. MessageItem.tsx
// (live render path) keeps its own near-identical block — it additionally
// renders the provider/model/request-id facts disclosure, which the replay
// payload never carries.

import { cn } from '@/lib/utils'
import { formatErrorDetail, llmErrorTechnicalDetails, type LLMError } from '@/lib/llm-error'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'

/**
 * §12.2 L11 (S-64): at Debug, the failed reply's Technical details add the
 * chat ID and the turn ID the browser already holds. An ID it does not know
 * is left out; below Debug there are none.
 */
export function useDebugIdRows(message: { session_id?: string; turnId?: string }): string[] {
  const debug = useChatPreferencesStore((s) => s.detailLevel === 'debug')
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  if (!debug) return []
  const chatId = message.session_id ?? activeSessionId ?? undefined
  const rows: string[] = []
  if (chatId) rows.push(`Chat ID: ${chatId}`)
  if (message.turnId) rows.push(`Turn ID: ${message.turnId}`)
  return rows
}

/** The ID rows inside a Technical details disclosure. */
export function DebugIdRows({ rows }: { rows: readonly string[] }) {
  if (rows.length === 0) return null
  return (
    <div
      data-testid="error-detail-ids"
      className="mt-[var(--space-1)] px-[var(--space-2)] font-mono text-[length:var(--type-caption-size)] text-[var(--color-muted)] flex flex-col gap-[var(--space-0-5)]"
    >
      {rows.map((row) => <div key={row}>{row}</div>)}
    </div>
  )
}

// ADR-051 — cap on the disclosure content, mirrored between the two render
// paths so live and replay show the same truncated length when a provider's
// error payload is verbose.
const ERROR_DETAIL_MAX_CHARS = 512

export function ErrorDetailDisclosure({ message, verboseChatEnabled, openByDefault = false }: {
  message: { status?: string; errorCode?: string; errorDetail?: string; errorFacts?: LLMError['facts']; session_id?: string; turnId?: string }
  verboseChatEnabled: boolean
  /** §12.2 L3/L9 (FR-041): true at Debug, where the details start open. */
  openByDefault?: boolean
}) {
  // §12.2 L3: the live facts (HTTP status, request ID) sit above the text.
  // A reloaded error carries neither facts nor text, so it mounts nothing.
  const facts = llmErrorTechnicalDetails({ facts: message.errorFacts })
  const hasDetail = !!message.errorDetail && message.errorDetail.length > 0
  // A reloaded error at Debug still shows its IDs (S-64).
  const idRows = useDebugIdRows(message)
  if (!(message.status === 'error' && message.errorCode && verboseChatEnabled && (hasDetail || facts !== undefined || idRows.length > 0))) {
    return null
  }
  return (
    <details open={openByDefault} className="px-[var(--space-1)] mt-[var(--space-1)]" data-testid="error-detail-disclosure">
      <summary
        tabIndex={0}
        className={cn(
          'text-[length:var(--type-caption-size)] text-[var(--color-muted)] cursor-pointer select-none',
          'inline-flex items-center gap-[var(--space-1)] hover:text-[var(--color-secondary)] transition-colors',
        )}
      >
        Technical details
      </summary>
      <DebugIdRows rows={idRows} />
      {facts !== undefined && (
        <div
          data-testid="error-detail-facts"
          className="mt-[var(--space-1)] px-[var(--space-2)] font-mono text-[length:var(--type-caption-size)] text-[var(--color-muted)] flex flex-col gap-[var(--space-0-5)]"
        >
          {facts.split('\n').map((line) => <div key={line}>{line}</div>)}
        </div>
      )}
      {hasDetail && <pre
        className={cn(
          'mt-[var(--space-1)] px-[var(--space-2)] py-[var(--space-1)] rounded-md',
          'bg-[var(--color-surface-2)] text-[var(--color-secondary)]',
          'font-mono text-[length:var(--type-caption-size)] leading-relaxed whitespace-pre-wrap break-all',
          'max-h-40 overflow-y-auto',
        )}
      >
        {formatErrorDetail(message.errorDetail ?? '').slice(0, ERROR_DETAIL_MAX_CHARS)}
      </pre>}
    </details>
  )
}
