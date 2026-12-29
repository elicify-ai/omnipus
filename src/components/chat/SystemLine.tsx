/**
 * SystemLine — notifications spec §11.1 (R-SL-1…7): the one renderer for a
 * system message in a chat, live and replayed, server- or browser-originated.
 * One compact message unit, not a card (R-SL-2): it wraps and never scrolls
 * sideways. A chat domain component, not published to the design-system
 * catalogue; it composes catalogued primitives only (`Button`,
 * `DisclosureRow`, `IconButton`, `Tooltip`).
 *
 * Props: `line` — every §7.5 field (`SystemLineContent`, filled by
 * src/lib/system-line-adapter.ts) — and `provenance`. The detail level is
 * read from the chat preferences store (§12.1), never passed in.
 */
import { useEffect, useRef, useState } from 'react'
import { useRouter, type RegisteredRouter } from '@tanstack/react-router'
import { Check, Clock, Info, Warning, X, XCircle, type Icon } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { cutProviderSays } from '@/lib/llm-error'
import { lineMeetsLevel } from '@/lib/detail-level'
import { carrierToSystemLine, failedReplyToSystemLine, newestToolLimitLineIndex, rateLimitLabel, TOOL_LIMIT_LINE_PREFIX, type SystemLineAction, type SystemLineContent, type SystemLineType } from '@/lib/system-line-adapter'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { openNotificationTarget } from '@/components/notifications/notificationTargets'
import { useConversationKind } from './conversationSource'

/**
 * A browser-side button on the line that calls an existing function of the
 * screen (§11.2 rows such as Generate again, Retry, Try again, [open]). It
 * carries no contract field; a line with an `action` shows that instead
 * (R-SL-7: at most one button).
 */
export interface SystemLineButton {
  label: string
  onClick: () => void
  /** Text of a tooltip on the button, when the button needs a warning beside it. */
  tooltip?: string
  testId?: string
  /**
   * The address the control opens, when it opens a screen of the app (a
   * group member's main chat, spec U37). The control is then a real link
   * (role link, with this href, so it can also open in a new tab); a plain
   * click calls `onClick` for the in-app navigation instead of reloading.
   */
  href?: string
}

export interface SystemLineProps {
  line: SystemLineContent
  /** `live` lines announce once when they appear; `history` copies never announce (§11.1). */
  provenance: 'live' | 'history'
  /** Called for a navigating action (§7.6). */
  onAction?: (action: SystemLineAction) => void
  /** The one optional click handler, with its label; ignored when the line has an `action`. */
  button?: SystemLineButton
  /** Optional trailing dismiss control for the rate-limit notice. */
  dismiss?: { label: string; onClick: () => void }
  /**
   * The text of the live region, when the caller decides when a line counts
   * as new (the retry line announces once per attempt, §11.1). Without it the
   * line's own text is announced once, frozen at first render.
   */
  announcement?: string
  /** With an explicit announcement, key just its live region to announce a new state. */
  announcementKey?: string
  /**
   * False when a surrounding area owns the one live region (the named helper
   * rows, #1537 FR-010). Defaults to true.
   */
  liveRegion?: boolean
  /** Test id of the line element; defaults to "system-line". */
  testId?: string
  /** Test id of the text element, for rows whose tests read the sentence alone. */
  textTestId?: string
  /** `data-*` attributes of the line element, beside its test id (message and event ids of the row it draws). */
  dataAttributes?: Record<`data-${string}`, string | undefined>
  /** `data-state` of the line element, for lines with a lifecycle (the retry line). */
  state?: string
  /**
   * How the text lays out: `fold` keeps one line until the surrounding
   * disclosure opens (helper and goal rows); `wrap` breaks long unbroken
   * words so nothing is cut off (the backup-model note). Default: wraps.
   */
  textLayout?: 'fold' | 'wrap'
  /**
   * Brighter text for a line the person must act on that is not red or
   * waiting for the person by type (the server's Stop-did-not-fully-work
   * line). Red and waiting lines are always bright.
   */
  emphasis?: boolean
  /**
   * The problem the line reports is over (a finished outcome, or a failure
   * the person has carried on from): grey sign and grey text, whatever the
   * type. The hidden prefix keeps the type. A settled red line also drops
   * its action and button.
   */
  settled?: boolean
}

interface LineTypeStyle {
  icon: Icon
  iconName: string
  /** Sign colour while the problem is open; a settled line's sign is grey. */
  colorClass: string
}

// §11.1 type table, accessible prefix column (visually hidden). Kept apart
// from the style table so the announcement reads it without the styles.
const LINE_PREFIX: Record<SystemLineType, string> = {
  info: 'Info:',
  warning: 'Warning:',
  error: 'Error:',
  resolved: 'Resolved:',
  needs_you: 'Needs you:',
}

// §11.1 type table: sign and its colour. Only the sign carries colour, and
// only while the problem is open (red: blocked; amber: a problem that does
// not block yet); everything else has a grey sign. A waiting-for-you line
// looks like a warning.
const LINE_TYPE_STYLE: Record<SystemLineType, LineTypeStyle> = {
  info: { icon: Info, iconName: 'Info', colorClass: 'text-[var(--color-muted)]' },
  warning: { icon: Warning, iconName: 'Warning', colorClass: 'text-[var(--color-warning)]' },
  error: { icon: XCircle, iconName: 'XCircle', colorClass: 'text-[var(--color-error)]' },
  resolved: { icon: Check, iconName: 'Check', colorClass: 'text-[var(--color-muted)]' },
  needs_you: { icon: Warning, iconName: 'Warning', colorClass: 'text-[var(--color-warning)]' },
}

// Lines whose text is drawn brighter because the person must act: every
// blocked (red) line and every line that waits for the person.
const EMPHASIS_TYPES: ReadonlySet<SystemLineType> = new Set(['error', 'needs_you'])

function readReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

// The pulse and the ellipsis animation are switched in script, not with a
// `motion-reduce:` utility, so a reduced-motion reader gets no animation
// class at all (§11.1: prefers-reduced-motion makes both static).
function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(readReducedMotion)
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return undefined
    const query = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(query.matches)
    query.addEventListener?.('change', onChange)
    return () => query.removeEventListener?.('change', onChange)
  }, [])
  return reduced
}

/** What a live line says once when it appears: its hidden prefix, its text and the provider's quoted words (§11.1). */
export function systemLineAnnouncement(line: SystemLineContent): string {
  const prefix = LINE_PREFIX[line.line_type] ?? LINE_PREFIX.info
  const providerSays = typeof line.provider_says === 'string' && line.provider_says.trim().length > 0
    ? cutProviderSays(line.provider_says)
    : null
  return `${prefix} ${line.text}${providerSays !== null ? ` "${providerSays}"` : ''}`
}

// The visible control fits the text's row. globals.css supplies the larger
// pointer target without making it part of the sentence's inline layout.
const LINE_ACTION_CLASS = 'h-auto pointer-coarse:min-h-0 align-top max-w-full whitespace-normal wrap-anywhere px-[var(--space-1)] text-[length:var(--type-caption-size)]'

export function SystemLine({ line, provenance, onAction, button, dismiss, announcement: announcementOverride, announcementKey, liveRegion = true, testId = 'system-line', textTestId, dataAttributes, state, textLayout, emphasis = false, settled: settledProp = false }: SystemLineProps) {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const reducedMotion = usePrefersReducedMotion()
  const style = LINE_TYPE_STYLE[line.line_type] ?? LINE_TYPE_STYLE.info
  const inProgress = line.in_progress === true
  // A line still in progress shows a clock; the colour stays the type's.
  const IconComponent = inProgress ? Clock : style.icon
  const iconName = inProgress ? 'Clock' : style.iconName
  // A line the adapter knows to be over (a finished event) is settled too.
  const settled = settledProp || line.settled === true
  const bright = !settled && (emphasis || EMPHASIS_TYPES.has(line.line_type))
  const animate = inProgress && !reducedMotion

  // L9: technical details only at Verbose (collapsed) and Debug (open). The
  // details stay in the line whatever the level, so raising the level later
  // shows them (§11.1).
  const hasDetails = typeof line.details === 'string' && line.details.trim().length > 0
  const showDetails = hasDetails && detailLevel !== 'normal'
  const [detailsOpen, setDetailsOpen] = useState(detailLevel === 'debug')
  useEffect(() => {
    setDetailsOpen(detailLevel === 'debug')
  }, [detailLevel])

  // §11.1 / §13.3: the provider's own words on the main line, in quotes,
  // plain text, cut at 300 code points.
  const providerSays = typeof line.provider_says === 'string' && line.provider_says.trim().length > 0
    ? cutProviderSays(line.provider_says)
    : null

  // §11.1: a live line is announced once when it appears; the text is frozen
  // at first render so a re-render never re-announces. History never announces.
  const ownAnnouncement = useRef(systemLineAnnouncement(line))
  const announcement = announcementOverride ?? ownAnnouncement.current
  // An open red line is announced as an alert, every other line as a status.
  // Frozen with the text, so settling later never re-announces it.
  const alertRegion = useRef(line.line_type === 'error' && !settled).current

  // A settled red line loses its action with its colour (Switch model,
  // Generate again, Ask again); text, hidden prefix and technical details stay.
  const actionGone = settled && line.line_type === 'error'
  const action = actionGone ? undefined : line.action
  const localButton = !action && !actionGone ? button : undefined
  const hasControl = !!(action || localButton || dismiss)
  const text = (
    <span
      data-testid={textTestId}
      className={cn(
        'min-w-0 break-words',
        textLayout === 'fold' && 'flex-1 truncate group-open:overflow-visible group-open:whitespace-pre-wrap',
        textLayout === 'wrap' && 'wrap-break-word whitespace-pre-line',
      )}
    >
      {line.text}
      {providerSays !== null && (
        <>
          {' '}
          <q className="whitespace-pre-wrap">{providerSays}</q>
        </>
      )}
    </span>
  )

  return (
    <div className="min-w-0" data-testid="system-line-root">
      <div
        {...dataAttributes}
        data-testid={testId}
        data-state={state}
        data-line-type={line.line_type}
        data-line-id={line.line_id}
        data-in-progress={inProgress ? 'true' : undefined}
        className={cn(
          'grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-[var(--space-1)] px-[var(--space-3)] text-[length:var(--type-caption-size)]',
          // Leave room outside the sentence for the hit-area overhang so
          // consecutive notices never share the same tap target.
          hasControl ? 'py-[var(--space-1)] pointer-coarse:py-[var(--space-3)]' : 'py-[var(--space-0-5)]',
          bright ? 'text-[var(--color-secondary)]' : 'text-[var(--color-muted)]',
        )}
      >
        {/* Share the first text baseline, not the centre of the sentence. */}
        <div>
          <IconComponent
            data-phosphor-icon={iconName}
            size={15}
            aria-hidden="true"
            className={cn('inline-block align-middle', settled ? 'text-[var(--color-muted)]' : style.colorClass, animate && 'animate-pulse')}
          />
        </div>
        {provenance === 'live' && liveRegion && (
          <div key={announcementKey} role={alertRegion ? 'alert' : 'status'} aria-live={alertRegion ? 'assertive' : 'polite'} className="sr-only">
            {announcement}
          </div>
        )}
        {/* The hidden prefix sits beside the text, not inside it, so the
            text element holds exactly what a sighted person reads. */}
        <div className="sr-only">{LINE_PREFIX[line.line_type] ?? LINE_PREFIX.info} </div>
        {/* Actionless text is itself the second grid cell. Add a shared flow
            only when there is a control to wrap like the next word. */}
        {hasControl ? (
          <div className={textLayout === 'fold' ? 'flex items-baseline group-open:block' : undefined}>
            {text}
            {action && (
              <>
                {' '}
                <Button variant="link" size="sm" onClick={() => onAction?.(action)} className={LINE_ACTION_CLASS}>
                  {action.label}
                </Button>
              </>
            )}
            {localButton && (
              <>
                {' '}
                <SystemLineButtonControl button={localButton} />
              </>
            )}
            {dismiss && (
              <>
                {' '}
                <IconButton size="sm" variant="ghost" onClick={dismiss.onClick} aria-label={dismiss.label} className="h-lh pointer-coarse:min-h-0 align-top">
                  <X size={12} />
                </IconButton>
              </>
            )}
          </div>
        ) : text}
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

function SystemLineButtonControl({ button }: { button: SystemLineButton }) {
  const { href, onClick } = button
  const control = href ? (
    <Button asChild variant="link" size="sm" className={LINE_ACTION_CLASS}>
      <a
        href={href}
        data-testid={button.testId}
        onClick={(event) => {
          // A modified or middle click keeps the browser's own behaviour
          // (new tab or window); a plain click navigates inside the app.
          if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
          event.preventDefault()
          onClick()
        }}
      >
        {button.label}
      </a>
    </Button>
  ) : (
    <Button
      variant="link"
      size="sm"
      onClick={button.onClick}
      data-testid={button.testId}
      className={LINE_ACTION_CLASS}
    >
      {button.label}
    </Button>
  )
  if (!button.tooltip) return control
  return (
    <Tooltip>
      <TooltipTrigger asChild>{control}</TooltipTrigger>
      <TooltipContent>{button.tooltip}</TooltipContent>
    </Tooltip>
  )
}

// ── Server system lines (§7.5): navigation and the list row ───────────────

/**
 * §7.6 navigating actions. The destination screen loads its own object and
 * says when it is gone (openNotificationTarget). `switch_model` opens the
 * composer's model picker: at once in the open chat, otherwise after the
 * chat has opened.
 */
type TargetNavigate = Parameters<typeof openNotificationTarget>[1]

export function useSystemLineNavigation(): (action: SystemLineAction) => void {
  // Guarded like the other chat-side callers: outside a router (isolated
  // renders) an action does nothing instead of throwing.
  const router = useRouter({ warn: false }) as RegisteredRouter | undefined
  return (action) => {
    if (!router) return
    const navigate = ((options: Parameters<RegisteredRouter['navigate']>[0]) => router.navigate(options)) as unknown as TargetNavigate
    switch (action.kind) {
      case 'open_provider_settings':
        openNotificationTarget({ screen: 'providers_settings', ...(action.provider_id ? { provider_id: action.provider_id } : {}) }, navigate)
        return
      case 'open_performance_settings':
        openNotificationTarget({ screen: 'performance_settings' }, navigate)
        return
      case 'open_task':
        if (action.workspace_id && action.task_id) {
          openNotificationTarget({ screen: 'task', workspace_id: action.workspace_id, task_id: action.task_id }, navigate)
        }
        return
      case 'switch_model': {
        if (!action.session_id) return
        const openPicker = () => useUiStore.getState().setModelSelectorOpen(true)
        if (action.session_id === useSessionStore.getState().activeSessionId) {
          openPicker()
          return
        }
        const navigateThenOpen = ((options: Parameters<RegisteredRouter['navigate']>[0]) =>
          router.navigate(options).then(openPicker)) as unknown as TargetNavigate
        openNotificationTarget({ screen: 'chat', session_id: action.session_id }, navigateThenOpen)
        return
      }
      case 'review':
        if (action.session_id) openNotificationTarget({ screen: 'chat', session_id: action.session_id }, navigate)
        return
    }
  }
}

/**
 * Once the person has sent a newer message, a line no longer blocks: it
 * settles to grey (sign and text). True when a user message follows
 * `messageId` in the chat's list.
 */
function useCarriedOn(sessionId: string | undefined, messageId: string): boolean {
  return useChatStore((s) => {
    const bucket = sessionId ? s.sessionsById[sessionId] : undefined
    if (!bucket) return false
    for (let i = bucket.messageOrder.length - 1; i >= 0; i--) {
      const id = bucket.messageOrder[i]
      if (id === messageId) return false
      if (bucket.messagesById[id]?.role === 'user') return true
    }
    return false
  })
}

/**
 * Whether the saved limit line `messageId` tells the same denial as the live
 * notice above the message box: the notice is up with the same sentence, no
 * later saved line carries that sentence, and the line is not one of an
 * earlier denial.
 */
function toolLimitNoticeIsUp(
  state: Pick<ReturnType<typeof useChatStore.getState>, 'messages' | 'rateLimitEvent'>,
  messageId: string,
): boolean {
  const notice = state.rateLimitEvent
  if (!notice) return false
  if (messageId === notice.earlierLineId) return false
  const at = newestToolLimitLineIndex(state.messages, rateLimitLabel(notice.resource, notice.tool))
  return at >= 0 && state.messages[at].id === messageId
}

/**
 * A server-authored system line (§7.5: the Stop outcome line, the connection
 * record line) drawn as its message-list row, live and after a reload. Shown
 * only at the detail level its `min_level` allows; never announced by the row
 * itself (SystemLineAnnouncer does that once). The Stop-did-not-fully-work
 * line asks the person to press Stop again: its text is bright until the
 * person sends a newer message. The tool-call limit line stays muted (LK-4),
 * and is left out while its live notice above the message box is still up.
 */
export function SavedSystemLine({ message }: { message: Pick<ChatMessage, 'id' | 'session_id' | 'systemLine'> }) {
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const navigate = useSystemLineNavigation()
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const sessionId = message.session_id ?? activeSessionId ?? undefined
  const carriedOn = useCarriedOn(sessionId, message.id)
  const wire = message.systemLine
  const isToolLimit = wire?.line_id.startsWith(TOOL_LIMIT_LINE_PREFIX) === true
  const noticeIsUp = useChatStore((s) => isToolLimit && toolLimitNoticeIsUp(s, message.id))
  const line = wire ? carrierToSystemLine({ type: 'system_line', session_id: sessionId ?? '', line: wire }) : null
  if (line === null || noticeIsUp || !lineMeetsLevel(line.min_level, detailLevel)) return null
  // The row holds no live region: a list row is drawn again when it scrolls
  // back into view. SystemLineAnnouncer says a new live line once.
  return (
    <SystemLine
      line={line}
      provenance="history"
      onAction={navigate}
      emphasis={line.line_type === 'warning' && !isToolLimit}
      settled={carriedOn}
    />
  )
}

/** How many announced lines each hidden announcer region keeps. */
const ANNOUNCED_LINES_KEPT = 5

/**
 * The chat's one announcer for server system lines (§11.1: a live line is
 * announced once when it appears; history never). Mounted once beside the
 * message list, so scrolling a row out and back never repeats it, and a line
 * already there when the chat opened is not announced. An error line is an
 * alert, every other line a status.
 */
export function SystemLineAnnouncer() {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const messages = useChatStore((s) => s.messages)
  // Whether each line is spoken, decided once: when the chat opens (history,
  // never spoken) or when the line first arrives (its level against the
  // level at that moment), so a later switch to Verbose reads nothing old.
  const spokenById = useRef<Map<string, boolean> | null>(null)
  const firstRender = spokenById.current === null
  const decided = (spokenById.current ??= new Map())
  // Frames arrive in batches, so several lines can land in one render: keep
  // every new one in arrival order, each checked on its own, so a Verbose
  // line never hides a Normal one.
  const shown: SystemLineContent[] = []
  for (const m of messages) {
    if (!m.systemLine || m.announceSystemLine !== true) continue
    const line = carrierToSystemLine({ type: 'system_line', session_id: m.session_id ?? '', line: m.systemLine })
    if (!line) continue
    if (!decided.has(m.id)) decided.set(m.id, !firstRender && lineMeetsLevel(line.min_level, detailLevel))
    if (decided.get(m.id)) shown.push(line)
  }
  // One element per line, keyed by its id: React adds only the new ones, and
  // aria-atomic false makes a reader speak only those, never the whole list
  // again. Only the last few stay in the hidden list.
  const spoken = (urgent: boolean) => shown
    .filter((line) => (line.line_type === 'error') === urgent)
    .slice(-ANNOUNCED_LINES_KEPT)
    .map((line) => <span key={line.line_id}>{systemLineAnnouncement(line)}</span>)
  const urgent = spoken(true)
  // The urgent region is a live region from the start (aria-live), so a
  // reader already watches it when the first red line lands. It is an alert
  // only while it holds one: an empty alert is a false alert to anything
  // that lists the page's alerts.
  return (
    <>
      <div role="status" aria-live="polite" aria-atomic="false" className="sr-only" data-testid="system-line-announcer">
        {spoken(false)}
      </div>
      <div
        role={urgent.length > 0 ? 'alert' : undefined}
        aria-live="assertive"
        aria-atomic="false"
        className="sr-only"
        data-testid="system-line-announcer-alert"
      >
        {urgent}
      </div>
    </>
  )
}

// ── FailedReplyLine: a reply that ended in failure (§11.2 row 1) ──────────

/**
 * The failed reply's line: sign, hidden prefix, the error sentence and the
 * action for its code, drawn by `SystemLine`. Drawn as history: a list row
 * remounts when it scrolls back into view, so it holds no live region; the
 * chat's own reply announcer (ChatScreen) says it once when it arrives.
 */
export function FailedReplyLine({ message }: { message: Pick<ChatMessage, 'id' | 'content' | 'errorCode' | 'session_id'> }) {
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const navigate = useSystemLineNavigation()
  const sessionId = message.session_id ?? activeSessionId ?? undefined
  // A group chat has no model picker, so its failed replies get no Switch model link.
  const inRoom = useConversationKind() === 'room'
  const line = failedReplyToSystemLine(message, inRoom ? undefined : sessionId)
  // Once the person has sent a newer message, the failure is no longer
  // blocking: the line settles to grey (sign and text).
  const carriedOn = useCarriedOn(sessionId, message.id)
  return <SystemLine line={line} provenance="history" onAction={navigate} testId="failed-reply-line" settled={carriedOn} />
}
