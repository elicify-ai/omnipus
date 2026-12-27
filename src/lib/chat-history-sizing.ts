import type { AttachSessionFrame } from '@/lib/api/generated/asyncapi-types'
import type { HistoryPageSizing } from '@/store/chat/types'

/**
 * Latest 100 distinct stable drawn rows in one width/presentation generation.
 * A row seen again counts as the latest one, also at an unchanged height: with
 * more than 100 rows drawn, the same rows then always give the same average,
 * whatever order they were first seen in (#1772).
 */
export class HistoryRowMeasurements {
  private samples = new Map<string, number>()
  get average(): number {
    if (!this.samples.size) return 80
    let total = 0
    for (const height of this.samples.values()) total += height
    return Math.max(1, total / this.samples.size)
  }
  get count(): number { return this.samples.size }
  observe(key: string, height: number, stable = true): boolean {
    if (!stable || !Number.isFinite(height) || height <= 0) return false
    const changed = this.samples.get(key) !== height
    this.samples.delete(key)
    this.samples.set(key, height)
    if (this.samples.size > 100) this.samples.delete(this.samples.keys().next().value!)
    return changed
  }
  retainPositions(positions: ReadonlySet<string>): void {
    for (const key of this.samples.keys()) {
      let kept = positions.has(key)
      for (let i = key.indexOf(':'); !kept && i !== -1; i = key.indexOf(':', i + 1)) kept = positions.has(key.slice(0, i))
      if (!kept) this.samples.delete(key)
    }
  }
  reset(): void { this.samples.clear() }
}
/**
 * How many screens of history a conversation opens with, and a return to the
 * latest end loads (D5; founder decision 2026-10-30: three, was four). The
 * older-scroll trigger and every later prefetch stay at two screens.
 */
export const HISTORY_OPENING_SCREENS = 3
export function historyPageSizing(height: number, average: number, screens = 2): HistoryPageSizing {
  const floor = Math.max(1, Math.ceil(2 * height / Math.max(1, average)))
  const limit = Math.min(100, Math.max(20, Math.ceil(screens * height / Math.max(1, average))))
  return { limit, min_rows: Math.min(limit, floor) }
}
export function historyPixelTrigger(distance: number, height: number, visible = true): boolean {
  return visible && Number.isFinite(height) && height > 0 && Number.isFinite(distance) && distance <= 2 * height
}
const geometry = new Map<string, { height: number; average: number }>()
export function recordHistoryGeometry(sessionId: string, height: number, average: number): void { geometry.set(sessionId, { height, average }) }
export function forgetHistoryGeometry(sessionId: string): void { geometry.delete(sessionId) }
export function historyAttachSizing(sessionId: string): Pick<AttachSessionFrame, 'history_limit' | 'history_min_rows'> {
  const sample = geometry.get(sessionId)
  if (!sample || !Number.isFinite(sample.height) || sample.height <= 0) return {}
  const size = historyPageSizing(sample.height, sample.average, HISTORY_OPENING_SCREENS)
  return { history_limit: size.limit, history_min_rows: size.min_rows }
}
