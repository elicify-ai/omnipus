/**
 * ProviderRetryIndicator — provider-messages spec §8 (TDD row 17/25/34),
 * flat per D10: no card, no border, no box — a muted mono line with one
 * kind-colored dot, in the grey event-line grammar the delegation lines use
 * (`DelegationEventLine.tsx`). It reuses `RateLimitIndicator`'s per-second
 * interval + `role="status"` pattern but deliberately does NOT copy its
 * success-colour-at-zero or its dismiss button — this indicator has NO
 * dismiss control and never shows success colour (the retrying-now state is
 * warning-toned, not success-toned).
 *
 * Countdown (C-11/C-15): the mm:ss is derived from `retry_at − serverNow`,
 * where `serverNow = sent_at + (clientNow − receivedAt)` and receivedAt is
 * the client-clock reading captured at frame receipt — clamped at 0. Clocks
 * are never compared directly.
 *
 * Live-region contract (MAJ-016): the `role="status" aria-live="polite"`
 * region announces the full line ONCE per attempt start, with the mm:ss
 * frozen at that moment. The per-second ticking mm:ss sits OUTSIDE the live
 * region so a 1-second tick never re-announces.
 *
 * Notifications spec §7.4 (R2-MAJ-006): when the frame carries the server's
 * finished cause sentence (`text`), the line is that sentence followed by the
 * ONE fixed retry clause `Retrying in {countdown} (attempt {attempt} of
 * {max})…`; the browser fills numbers only. Frames without `text` (the
 * contract makes it required together with its producer) keep the cause
 * wording below. The provider's own words are quoted after the sentence when
 * it does not already carry them (§11.1), and the technical facts (failure
 * class, reason, HTTP status) sit in a "Technical details" row at Verbose
 * (collapsed) and Debug (open), never at Normal (§12.2 L8/L9).
 */
import { useEffect, useState } from 'react'
import { flushSync } from 'react-dom'
import { DisclosureRow } from '@/components/ui/disclosure-row'
import { providerSaysForMainLine } from '@/lib/llm-error'
import { retryTechnicalDetails } from '@/lib/system-line-adapter'
import { useChatPreferencesStore } from '@/store/chatPreferences'

export interface ProviderRetryIndicatorProps {
  /** The candidate the chain is currently waiting on (e.g. "OpenRouter"). */
  provider: string
  /** The candidate model (e.g. "model-b"). */
  model: string
  /** ISO timestamp — when the next attempt fires (server clock). */
  retryAt: string
  /** ISO timestamp — when the backend sent the frame (server clock). */
  sentAt: string
  /** ISO timestamp — the client-clock reading at frame receipt. */
  receivedAt: string
  attempt: number
  maxAttempts: number
  /**
   * The retry cause class the backend classified the failure under — the
   * `provider_retry` frame's `error_code` (issues #1280/#1478 wording
   * round). The line says WHAT IS WRONG in plain English per code and never
   * renders the code text itself; a missing or unrecognized code (a newer
   * backend, an older frame) gets the generic clause.
   */
  errorCode?: string
  /**
   * §7.4: the frame's `text`, the server's finished cause sentence without a
   * retry clause (e.g. "I can't reach OpenRouter: connection refused.").
   * When present it replaces the cause wording above.
   */
  text?: string
  /** §7.4: the observed failure reason (technical details only). */
  reason?: string
  /** §7.4: the provider's HTTP status (technical details only, never the main line). */
  httpStatus?: number
  /** §7.4: the provider's own words, masked by the server (API class only). */
  providerSays?: string
  /** The chain's previous candidate — present only on a within-provider move (MIN-104). */
  previousProvider?: string
  previousModel?: string
  /**
   * #1537 — a main-chat named helper row: the helper's display name, shown
   * as "{label}: " before the unchanged sentence. Absent for a chat's own
   * notice.
   */
  label?: string
  /**
   * #1537 FR-010 — false inside the named-row area, which owns the single
   * polite live region for helper notices; this indicator then renders no
   * live region of its own. Defaults to true (a chat's own notice).
   */
  liveRegion?: boolean
  /** Root test id; defaults to "provider-retry-indicator". */
  testId?: string
}

/**
 * Plain-English cause clause per `provider_retry` `error_code`. The code set
 * is the backend's own retry-cause vocabulary (pkg/providers/retry_plan.go):
 * `network` (DNS, refused, reset, TLS, connection lost, 408), `rate_limited`
 * (429; the gateway's providerRetryErrorCode maps the C-8 `rate_limit`
 * spelling onto this before the frame ships), `overloaded` (5xx/529) and
 * `stream_interrupted` (provider error mid-answer). Anything else — a code a
 * newer backend adds that this build doesn't know, or an older frame without
 * the field — gets the generic clause. NEVER the raw code text.
 */
export function retryProblemClause(errorCode: string | undefined): string {
  switch (errorCode) {
    case 'rate_limited':
      return 'is rate-limiting requests right now'
    case 'network':
      return 'could not be reached (network problem)'
    case 'overloaded':
      return 'is overloaded or returning server errors'
    case 'stream_interrupted':
      return 'stopped responding mid-answer'
    // Issue #1664 B5 (founder Q2): a header timeout, or a stall before
    // anything streamed, made the loop retry the call.
    case 'no_response':
      return 'did not start answering in time'
    // Issue #1664 Q4 A (founder 2026-11-08): the stream ended with nothing
    // in it — no text, no tool call, no finish reason.
    case 'empty_reply':
      return 'sent an empty reply'
    default:
      return 'ran into a problem'
  }
}

/** C-15 mm:ss — "2:00", "1:59", "0:20". Negative clamps to "0:00". */
export function formatRetryCountdown(totalSeconds: number): string {
  const safe = Math.max(0, Math.floor(totalSeconds))
  const minutes = Math.floor(safe / 60)
  const seconds = safe % 60
  return `${minutes}:${String(seconds).padStart(2, '0')}`
}

/** The largest delay a browser `setTimeout` honours (signed 32-bit ms). */
const MAX_TIMER_DELAY_MS = 2_147_483_647

/**
 * The raw C-11 skew-corrected remaining milliseconds; 0 for any unparseable
 * timestamp.
 */
function remainingRetryMs(retryAt: string, sentAt: string, receivedAt: string, nowMs: number): number {
  const retryMs = Date.parse(retryAt)
  const sentMs = Date.parse(sentAt)
  const receivedMs = Date.parse(receivedAt)
  if (!Number.isFinite(retryMs) || !Number.isFinite(sentMs) || !Number.isFinite(receivedMs)) return 0
  return retryMs - (sentMs + (nowMs - receivedMs))
}

/**
 * C-11 skew-corrected remaining seconds: `retry_at − (sent_at + (clientNow −
 * receivedAt))`, clamped at 0. Any unparseable timestamp renders as 0
 * (→ "Retrying now…") rather than NaN.
 *
 * #1537 FR-008 (chief Q8 A): the digits round to the NEAREST second,
 * half-second ties up (29.5 s → 30), but never below 1 while any time
 * remains — so 0 ("Retrying now…") means the raw remaining milliseconds are
 * ≤ 0: never before `retry_at`, and every positive wait shows the cause
 * sentence. Live and restored rows and the helper's own chat alike.
 */
export function remainingRetrySeconds(
  retryAt: string,
  sentAt: string,
  receivedAt: string,
  nowMs: number,
): number {
  const remainingMs = remainingRetryMs(retryAt, sentAt, receivedAt, nowMs)
  if (remainingMs <= 0) return 0
  // Math.round rounds .5 up for positive values; a sub-half-second remainder
  // still reads 0:01, not "Retrying now…".
  return Math.max(1, Math.round(remainingMs / 1000))
}

/**
 * Causes whose founder-approved sentence names the MODEL as the subject
 * (issue #1664 B5 and Q4 A): "<model> did not start answering in time …",
 * "<model> sent an empty reply …". The other causes describe the provider
 * (rate limits, reachability, server errors) and keep the provider subject.
 */
const MODEL_SUBJECT_CAUSES: ReadonlySet<string> = new Set(['no_response', 'empty_reply'])

/** §7.4: the server's sentence, when the frame carries a non-blank one. */
function serverSentence(props: ProviderRetryIndicatorProps): string | undefined {
  return typeof props.text === 'string' && props.text.trim().length > 0 ? props.text.trim() : undefined
}

/** §11.1: the server's sentence plus the provider's quoted words when the sentence lacks them. */
function serverCause(text: string, providerSays: string | undefined): string {
  const quote = providerSaysForMainLine(providerSays, text)
  return quote !== undefined ? `${text} "${quote}"` : text
}

function buildWaitingLine(props: ProviderRetryIndicatorProps, remainingSecondsValue: number): string {
  const { provider, model, previousProvider, previousModel, attempt, maxAttempts, errorCode } = props
  const countdown = formatRetryCountdown(remainingSecondsValue)
  const text = serverSentence(props)
  if (text !== undefined) {
    // §7.4: the one fixed retry clause, numbers filled from the typed facts.
    return `${serverCause(text, props.providerSays)} Retrying in ${countdown} (attempt ${attempt} of ${maxAttempts})…`
  }
  if (errorCode !== undefined && MODEL_SUBJECT_CAUSES.has(errorCode)) {
    return `${model} ${retryProblemClause(errorCode)}. Retrying automatically in ${countdown} (attempt ${attempt} of ${maxAttempts}).`
  }
  // MIN-104 — the model-switch qualifier applies only when the chain moved
  // within ONE provider (openrouter/model-a → openrouter/model-b). A
  // same-model retry or a cross-provider move renders the plain provider line.
  const showModelQualifier =
    previousProvider === provider && previousModel !== undefined && previousModel !== model
  const displayName = showModelQualifier ? `${provider} (${model})` : provider
  // Issues #1280/#1478 wording round — the cause in plain words per
  // error_code (retryProblemClause), never the blanket "is busy" and never
  // the raw code.
  return `${displayName} ${retryProblemClause(errorCode)}. Retrying automatically in ${countdown} (attempt ${attempt} of ${maxAttempts}).`
}

/**
 * #1537 — the line exactly as this indicator shows it at `nowMs` ("Retrying
 * now…" once the wait has run out). The named-row area uses it for its own
 * frozen announcement, so announced and visible sentences cannot drift.
 */
export function providerRetryLineAt(props: ProviderRetryIndicatorProps, nowMs: number): string {
  const remaining = remainingRetrySeconds(props.retryAt, props.sentAt, props.receivedAt, nowMs)
  return remaining > 0 ? buildWaitingLine(props, remaining) : 'Retrying now…'
}

// MAJ-016 — one {key, text} pair for the frozen announcement: the key
// identifies the attempt (so the effect below can tell "still this attempt"
// from "a new attempt started"), the text is the line at THIS computation's
// now(). Shared by the initial state and the attempt-change effect so the
// two never drift.
function computeAnnouncement(props: ProviderRetryIndicatorProps): { key: string; text: string } {
  const { provider, model, retryAt, sentAt, receivedAt, attempt, maxAttempts, errorCode, text } = props
  return {
    key: `${provider}|${model}|${retryAt}|${attempt}|${maxAttempts}|${errorCode ?? ''}|${text ?? ''}`,
    text: buildWaitingLine(props, remainingRetrySeconds(retryAt, sentAt, receivedAt, Date.now())),
  }
}

export function ProviderRetryIndicator(props: ProviderRetryIndicatorProps) {
  const { provider, model, retryAt, sentAt, receivedAt, attempt, maxAttempts, previousProvider, previousModel, errorCode, text, label, liveRegion = true, testId = 'provider-retry-indicator' } = props
  const [nowMs, setNowMs] = useState(() => Date.now())
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const details = retryTechnicalDetails({
    error_code: errorCode ?? '',
    ...(isFailureReason(props.reason) ? { reason: props.reason } : {}),
    ...(typeof props.httpStatus === 'number' ? { http_status: props.httpStatus } : {}),
  })
  const showDetails = details !== undefined && detailLevel !== 'normal'
  const [detailsOpen, setDetailsOpen] = useState(detailLevel === 'debug')
  useEffect(() => {
    setDetailsOpen(detailLevel === 'debug')
  }, [detailLevel])

  useEffect(() => {
    const interval = setInterval(() => {
      // The per-second mm:ss is delivered in the tick it is computed: a
      // countdown is a status line whose every second is user-visible, so the
      // render is flushed synchronously rather than left to the scheduler
      // (a plain setState here lands a frame LATE whenever the timer fires
      // outside React's scheduling — one skipped second on a slow frame).
      flushSync(() => setNowMs(Date.now()))
    }, 1000)
    return () => clearInterval(interval)
  }, [])

  // #1537 FR-008 (chief Q8 A): "Retrying now…" appears exactly at retry_at,
  // not at the next mount-aligned tick — one timeout at the raw remaining
  // milliseconds forces that render. Re-armed on every render input change
  // (each tick included), cleared on unmount and when retry_at changes.
  const rawRemainingMs = remainingRetryMs(retryAt, sentAt, receivedAt, nowMs)
  useEffect(() => {
    if (rawRemainingMs <= 0) return
    // #1537 S2: browsers overflow a delay above 2^31 − 1 ms into a
    // near-immediate callback. A longer wait arms the maximum; its render
    // re-arms with the time still remaining.
    const timeout = setTimeout(() => {
      flushSync(() => setNowMs(Date.now()))
    }, Math.min(rawRemainingMs, MAX_TIMER_DELAY_MS))
    return () => clearTimeout(timeout)
  }, [rawRemainingMs])

  const remaining = remainingRetrySeconds(retryAt, sentAt, receivedAt, nowMs)
  const waiting = remaining > 0

  // MAJ-016 — the announcement freezes at attempt start: captured once per
  // candidate/attempt change, never recomputed by the 1-second tick. A
  // mid-wait attach announces the CURRENT line once (its attempt start, for
  // this client).
  const [announcement, setAnnouncement] = useState(() => computeAnnouncement(props))
  useEffect(() => {
    const next = computeAnnouncement(props)
    if (announcement.key === next.key) return
    setAnnouncement(next)
  }, [provider, model, retryAt, sentAt, receivedAt, attempt, maxAttempts, previousProvider, previousModel, errorCode, text, announcement.key, props])

  const announcementText = waiting ? announcement.text : 'Retrying now…'
  const visibleText = waiting ? buildWaitingLine(props, remaining) : 'Retrying now…'

  const line = (
    <div
      data-testid={testId}
      data-state={waiting ? 'waiting' : 'retrying-now'}
      className="flex min-w-0 items-center gap-[var(--space-1)] px-[var(--space-3)] py-[var(--space-0-5)]"
    >
      <span aria-hidden className="size-2 shrink-0 rounded-full bg-[var(--color-warning)]" />
      {/* MAJ-016 — the frozen full line is announced once per attempt; the
          ticking mm:ss span below sits OUTSIDE this live region. #1537: a
          named helper row leaves announcing to the named-row area. */}
      {liveRegion && (
        <div role="status" aria-live="polite" className="sr-only">
          {announcementText}
        </div>
      )}
      {/* 6b U3b — wraps, never truncates: at the narrow width the Team panel
          leaves, the cause, countdown and "(attempt N of M)" stay readable. */}
      <span className="min-w-0 break-words font-mono text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
        {label !== undefined && `${label}: `}
        {visibleText}
      </span>
    </div>
  )
  if (!showDetails) return line
  return (
    <div className="min-w-0">
      {line}
      <div className="px-[var(--space-3)]" data-testid={`${testId}-details`}>
        <DisclosureRow expanded={detailsOpen} onExpandedChange={setDetailsOpen} expandable>
          <span>Technical details</span>
        </DisclosureRow>
        {detailsOpen && (
          <pre className="whitespace-pre-wrap break-words font-mono text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
            {details}
          </pre>
        )}
      </div>
    </div>
  )
}

type FailureReason = NonNullable<Parameters<typeof retryTechnicalDetails>[0]['reason']>

const FAILURE_REASONS: ReadonlySet<string> = new Set<FailureReason>([
  'dns_failure', 'connection_refused', 'network_unreachable', 'tls_failure', 'timed_out',
  'connection_dropped', 'http_status', 'invalid_response', 'unknown',
])

function isFailureReason(value: unknown): value is FailureReason {
  return typeof value === 'string' && FAILURE_REASONS.has(value)
}
