import { useEffect, useState } from 'react'
import { X } from '@phosphor-icons/react'
import { IconButton } from '@/components/ui/icon-button'
import { carrierToSystemLine, rateLimitLabel, type SystemLineContent } from '@/lib/system-line-adapter'
import { SystemLine, systemLineAnnouncement } from './SystemLine'

export interface RateLimitIndicatorProps {
  scope: 'agent' | 'channel' | 'global'
  resource: string
  policyRule: string
  retryAfterSeconds: number
  tool?: string
  onDismiss: () => void
}

function formatSeconds(raw: number): string {
  if (raw <= 0) return '0s'
  // #1857: the server sends a fractional wait (e.g. 3591.75); show whole
  // seconds, rounded up so the banner never reads 0s while a wait remains.
  const s = Math.ceil(raw)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  const rem = s % 60
  return rem > 0 ? `${m}m ${rem}s` : `${m}m`
}

/** Omnipus's own model-request limit ends the reply; its failed reply is the one line (§11.2, agent_request_limit). */
function isModelRequestLimit(resource: string, tool?: string): boolean {
  return rateLimitLabel(resource, tool) === rateLimitLabel('llm_call')
}

export const RATE_LIMIT_CLEARED_TEXT = 'Retry available — rate limit cleared'

/**
 * Omnipus's own tool-call limit (SEC-26) as one amber SystemLine with the
 * countdown, then a grey line once the wait is over, until dismissed. The
 * model-request limit draws nothing here: the reply fails with the server's
 * sentence, and that failed reply is the only line. Each state is a new line
 * (key), so a screen reader hears it once and never the countdown.
 */
export function RateLimitIndicator({
  scope,
  resource,
  policyRule,
  retryAfterSeconds,
  tool,
  onDismiss,
}: RateLimitIndicatorProps) {
  const [remaining, setRemaining] = useState(Math.max(0, retryAfterSeconds))

  // Reset the countdown when a new event arrives (prop change). The previous
  // implementation only ran setState on first mount, so a new event arriving
  // on the same mounted component would show a stale countdown — possibly
  // already at 0 even though the new event has 90 seconds remaining.
  useEffect(() => {
    setRemaining(Math.max(0, retryAfterSeconds))
  }, [retryAfterSeconds])

  // Tick the countdown every second. Cleanup runs when the component
  // unmounts OR when `remaining` transitions past zero and the effect
  // re-runs without scheduling a new interval.
  useEffect(() => {
    if (remaining <= 0) return
    const id = setInterval(() => {
      setRemaining((prev) => Math.max(0, prev - 1))
    }, 1000)
    return () => clearInterval(id)
  }, [remaining])

  if (isModelRequestLimit(resource, tool)) return null

  const waiting = carrierToSystemLine({
    type: 'rate_limit',
    session_id: '',
    scope,
    resource,
    policy_rule: policyRule,
    retry_after_seconds: retryAfterSeconds,
    ...(tool ? { tool } : {}),
  })
  if (!waiting) return null
  const canRetry = remaining <= 0
  const line: SystemLineContent = canRetry
    ? { line_id: waiting.line_id, line_type: 'resolved', text: RATE_LIMIT_CLEARED_TEXT, min_level: 'normal' }
    : { ...waiting, text: `${waiting.text} — Retry in ${formatSeconds(remaining)}` }

  return (
    <div className="flex min-w-0 items-center" data-testid="rate-limit-indicator">
      <div className="min-w-0 flex-1">
        {/* Announced once per state, without the countdown: a number frozen at
            first render would be wrong a second later. */}
        <SystemLine
          key={canRetry ? 'cleared' : 'waiting'}
          line={line}
          provenance="live"
          announcement={systemLineAnnouncement(canRetry ? line : waiting)}
          testId="rate-limit-line"
        />
      </div>
      <IconButton
        size="sm"
        variant="ghost"
        onClick={onDismiss}
        className="shrink-0"
        aria-label="Dismiss rate limit notice"
      >
        <X size={12} />
      </IconButton>
    </div>
  )
}
