import { useEffect, useState } from 'react'
import { Warning, Clock, X } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { IconButton } from '@/components/ui/icon-button'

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

/** The own limiter's line label (SEC-26); shared with the §11.2 adapter. */
export function rateLimitLabel(resource: string, tool?: string): string {
  const isToolCall = resource === 'tool_call' || !!tool
  return isToolCall ? `Tool call rate limited${tool ? ` (${tool})` : ''}` : 'LLM call rate limited'
}

export function RateLimitIndicator({
  resource,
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

  const label = rateLimitLabel(resource, tool)

  const canRetry = remaining <= 0

  return (
    <div
      className={cn(
        'flex items-start gap-[var(--space-2)] px-[var(--space-2-5)] py-[var(--space-2)] rounded-lg border text-[length:var(--type-utility-xs-size)]',
        canRetry
          ? 'border-[color-mix(in_srgb,var(--color-success)_30%,transparent)] bg-[color-mix(in_srgb,var(--color-success)_5%,transparent)] text-[var(--color-success)]'
          : 'border-[color-mix(in_srgb,var(--color-warning)_30%,transparent)] bg-[color-mix(in_srgb,var(--color-warning)_5%,transparent)] text-[var(--color-warning)]',
      )}
      role="status"
      aria-live="polite"
    >
      {canRetry ? (
        <Clock size={13} className="mt-[var(--space-0-5)] shrink-0 text-[var(--color-success)]" />
      ) : (
        <Warning size={13} className="mt-[var(--space-0-5)] shrink-0 text-[var(--color-warning)]" weight="fill" />
      )}

      <div className="flex-1 min-w-0">
        {canRetry ? (
          <span className="font-medium">Retry available — rate limit cleared</span>
        ) : (
          <>
            <span className="font-medium">{label}</span>
            <span className="mx-[var(--space-1)] text-[var(--color-muted)]">—</span>
            <span>
              Retry in{' '}
              <span className="font-mono font-semibold">{formatSeconds(remaining)}</span>
            </span>
          </>
        )}
      </div>

      <IconButton
        size="sm"
        variant="ghost"
        onClick={onDismiss}
        className="shrink-0 mt-[var(--space-0-5)]"
        aria-label="Dismiss rate limit notice"
      >
        <X size={12} />
      </IconButton>
    </div>
  )
}
