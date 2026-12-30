import { useEffect, useState } from 'react'

export interface ApprovalCountdown {
  /** False: the request has no time limit. It never expires, and there is nothing to count down. */
  hasTimeLimit: boolean
  hasExpired: boolean
  /** The time left in words, e.g. "9m 58s"; empty without a time limit. */
  timeLeft: string
  /** How much of the time has passed, 0 to 100; 0 without a time limit. */
  progressPct: number
}

function formatTimeLeft(ms: number): string {
  const secs = Math.ceil(ms / 1000)
  if (secs < 60) return `${secs}s`
  return `${Math.floor(secs / 60)}m ${secs % 60}s`
}

/**
 * The countdown of an approval card. `expiresAt` is an absolute local time in
 * ms (src/store/toolApproval.ts); Infinity means the server set no time limit.
 */
export function useApprovalCountdown(expiresAt: number): ApprovalCountdown {
  const hasTimeLimit = Number.isFinite(expiresAt)
  // Fixed at the first render, so that the bar doesn't jump.
  const [shownSince] = useState(() => Date.now())
  const [now, setNow] = useState(shownSince)

  useEffect(() => {
    if (!hasTimeLimit) return undefined
    const tick = () => {
      const current = Date.now()
      setNow(current)
      return current
    }
    tick()
    const interval = setInterval(() => {
      if (tick() >= expiresAt) clearInterval(interval)
    }, 500)
    // Browsers slow the timers of a background tab down to as little as once
    // a minute. One tick when the tab comes back shows the true time again.
    const onVisible = () => {
      if (document.visibilityState === 'visible') tick()
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearInterval(interval)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [expiresAt, hasTimeLimit])

  if (!hasTimeLimit) return { hasTimeLimit, hasExpired: false, timeLeft: '', progressPct: 0 }
  const remainingMs = Math.max(0, expiresAt - now)
  const totalMs = Math.max(1, expiresAt - shownSince)
  return {
    hasTimeLimit,
    hasExpired: remainingMs === 0,
    timeLeft: formatTimeLeft(remainingMs),
    progressPct: Math.min(100, Math.max(0, ((totalMs - remainingMs) / totalMs) * 100)),
  }
}
