/**
 * SystemLine — notifications spec §11.1 (R-SL-1…7): the one renderer for a
 * system message in a chat, live and replayed, server- or browser-originated.
 * One compact message unit, not a card (R-SL-2): it wraps and never scrolls
 * sideways. A chat domain component, not published to the design-system
 * catalogue; it composes catalogued primitives only (`Button`,
 * `DisclosureRow`).
 *
 * Props: `line` — every §7.5 field (`SystemLineContent`, filled by
 * src/lib/system-line-adapter.ts) — and `provenance`. The detail level is
 * read from the chat preferences store (§12.1), never passed in.
 */
import { useEffect, useRef, useState } from 'react'
import { CheckCircle, HandPalm, Info, Warning, XCircle, type Icon } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { cn } from '@/lib/utils'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useChatStore } from '@/store/chat'
import type { SystemLineAction, SystemLineContent, SystemLineType } from '@/lib/system-line-adapter'
import type { SystemLineEntry } from '@/store/chat/system-lines'
import { lineMeetsLevel } from '@/lib/detail-level'
import { useRouter } from '@tanstack/react-router'
import { ChatColumn } from './ChatColumn'

export interface SystemLineProps {
  line: SystemLineContent
  /** `live` lines announce once when they appear; `history` copies never announce (§11.1). */
  provenance: 'live' | 'history'
  /**
   * Called for a navigating action (§7.6). `retry_reply` is handled here,
   * through the existing regenerate path, and never reaches this callback.
   */
  onAction?: (action: SystemLineAction) => void
}

interface LineTypeStyle {
  icon: Icon
  iconName: string
  colorClass: string
  weightClass: string
  prefix: string
}

// §11.1 type table.
const LINE_TYPE_STYLE: Record<SystemLineType, LineTypeStyle> = {
  info: { icon: Info, iconName: 'Info', colorClass: 'text-[var(--color-info)]', weightClass: 'font-[var(--font-weight-regular)]', prefix: 'Info:' },
  warning: { icon: Warning, iconName: 'Warning', colorClass: 'text-[var(--color-warning)]', weightClass: 'font-[var(--font-weight-medium)]', prefix: 'Warning:' },
  error: { icon: XCircle, iconName: 'XCircle', colorClass: 'text-[var(--color-error)]', weightClass: 'font-[var(--font-weight-semibold)]', prefix: 'Error:' },
  resolved: { icon: CheckCircle, iconName: 'CheckCircle', colorClass: 'text-[var(--color-success)]', weightClass: 'font-[var(--font-weight-regular)]', prefix: 'Resolved:' },
  needs_you: { icon: HandPalm, iconName: 'HandPalm', colorClass: 'text-[var(--color-accent)]', weightClass: 'font-[var(--font-weight-semibold)]', prefix: 'Needs you:' },
}

/** §13.3: the provider's own words on the main line are cut at 300 code points. */
const PROVIDER_SAYS_MAX_CODE_POINTS = 300

export function cutProviderSays(text: string): string {
  const codePoints = Array.from(text)
  return codePoints.length > PROVIDER_SAYS_MAX_CODE_POINTS
    ? codePoints.slice(0, PROVIDER_SAYS_MAX_CODE_POINTS).join('') + '…'
    : text
}

function readReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

// The pulse and the ellipsis are switched in script, not with a
// `motion-reduce:` utility, so a reduced-motion reader gets no animation
// class at all (§11.1: prefers-reduced-motion makes both static).
function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(readReducedMotion)
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return undefined
    const query = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(query.matches)
    query.addEventListener?.('change', onChange)
    return () => query.removeEventListener?.('change', onChange)
  }, [])
  return reduced
}

/** §7.6 retry_reply: the reply can be retried only while its turn is the chat's latest. */
function isLatestTurn(sessionId: string, turnId: string): boolean {
  const bucket = useChatStore.getState().sessionsById[sessionId]
  return bucket?.activeTurnId === turnId
}

/** The user message the reply of `sessionId` answered — the regenerate path re-sends it. */
function lastUserMessageId(sessionId: string): string | null {
  const bucket = useChatStore.getState().sessionsById[sessionId]
  if (!bucket) return null
  for (let i = bucket.messageOrder.length - 1; i >= 0; i--) {
    const message = bucket.messagesById[bucket.messageOrder[i]]
    if (message?.role === 'user') return message.id
  }
  return null
}

export function SystemLine({ line, provenance, onAction }: SystemLineProps) {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const reducedMotion = usePrefersReducedMotion()
  const style = LINE_TYPE_STYLE[line.line_type] ?? LINE_TYPE_STYLE.info
  const IconComponent = style.icon
  const animate = line.in_progress === true && !reducedMotion
  const [retryStale, setRetryStale] = useState(false)

  // L9: technical details only at Verbose (collapsed) and Debug (open).
  const showDetails = typeof line.details === 'string' && line.details.trim().length > 0 && detailLevel !== 'normal'
  const [detailsOpen, setDetailsOpen] = useState(detailLevel === 'debug')
  useEffect(() => {
    setDetailsOpen(detailLevel === 'debug')
  }, [detailLevel])

  const providerSays = typeof line.provider_says === 'string' && line.provider_says.length > 0
    ? cutProviderSays(line.provider_says)
    : null
  const mainText = providerSays !== null ? `${line.text} "${providerSays}"` : line.text

  // §11.1: a live line is announced once when it appears; the announcement
  // is frozen at first render so a re-render never re-announces.
  const announcement = useRef(`${style.prefix} ${mainText}`)

  const action = line.action
  const handleAction = () => {
    if (!action) return
    if (action.kind === 'retry_reply') {
      if (!action.session_id || !action.turn_id || !isLatestTurn(action.session_id, action.turn_id)) {
        setRetryStale(true)
        return
      }
      const messageId = lastUserMessageId(action.session_id)
      if (messageId === null) {
        setRetryStale(true)
        return
      }
      useChatStore.getState().resendMessage(messageId)
      return
    }
    onAction?.(action)
  }

  return (
    <div className="min-w-0">
      <div
        data-testid="system-line"
        data-line-type={line.line_type}
        data-line-id={line.line_id}
        data-in-progress={line.in_progress === true ? 'true' : undefined}
        className="flex min-w-0 flex-wrap items-center gap-x-[var(--space-1)] gap-y-[var(--space-0-5)] px-[var(--space-3)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
      >
        <IconComponent
          data-phosphor-icon={style.iconName}
          size={15}
          aria-hidden="true"
          className={cn('shrink-0', style.colorClass, animate && 'animate-pulse')}
        />
        {provenance === 'live' && (
          <span role="status" aria-live="polite" className="sr-only">
            {announcement.current}
          </span>
        )}
        <span className={cn('min-w-0 break-words', style.weightClass)}>
          <span className="sr-only">{style.prefix} </span>
          {line.text}
          {providerSays !== null && (
            <>
              {' '}
              <q className="whitespace-pre-wrap">{providerSays}</q>
            </>
          )}
          {line.in_progress === true && (
            <span aria-hidden="true" className={cn(animate && 'animate-pulse')}>…</span>
          )}
          {retryStale && <span>{' '}This reply can no longer be retried.</span>}
        </span>
        {action && (
          <Button variant="link" size="sm" onClick={handleAction} className="h-auto px-[var(--space-1)] text-[length:var(--type-caption-size)]">
            {action.label}
          </Button>
        )}
      </div>
      {showDetails && (
        <div className="px-[var(--space-3)]">
          <DisclosureRow expanded={detailsOpen} onExpandedChange={setDetailsOpen} expandable>
            <span>Technical details</span>
          </DisclosureRow>
          {detailsOpen && (
            <pre className="whitespace-pre-wrap break-words font-mono text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
              {line.details}
            </pre>
          )}
        </div>
      )}
    </div>
  )
}

// ── ChatSystemLines: the chat's server-authored lines (§7.5) ──────────────

const NO_ENTRIES: readonly SystemLineEntry[] = []

/**
 * §7.6 navigating actions. The destination screen loads its own object;
 * an action without a destination for its kind does nothing.
 */
function useSystemLineNavigation(): (action: SystemLineAction) => void {
  const router = useRouter({ warn: false })
  return (action) => {
    if (!router) return
    if (action.kind === 'open_provider_settings') {
      void router.navigate({ to: '/settings', search: { tab: 'providers' } })
    } else if (action.kind === 'open_performance_settings') {
      void router.navigate({ to: '/settings', search: { tab: 'limits' } })
    } else if (action.kind === 'review' && action.session_id) {
      void router.navigate({ to: '/sessions/$sessionId', params: { sessionId: action.session_id } })
    }
  }
}

function NavigableSystemLine({ entry }: { entry: SystemLineEntry }) {
  const navigate = useSystemLineNavigation()
  return <SystemLine line={entry} provenance={entry.provenance} onAction={navigate} />
}

/** The system lines of `sessionId` that meet the current detail level, in arrival order. */
export function ChatSystemLines({ sessionId }: { sessionId: string | null }) {
  const lines = useChatStore((s) => (sessionId ? s.sessionsById[sessionId]?.systemLines : undefined) ?? NO_ENTRIES)
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const visible = lines.filter((line) => lineMeetsLevel(line.min_level, detailLevel))
  if (visible.length === 0) return null
  return (
    <ChatColumn spacing="stack">
      {visible.map((entry) => (
        <NavigableSystemLine key={entry.line_id} entry={entry} />
      ))}
    </ChatColumn>
  )
}
