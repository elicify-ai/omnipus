// clientLimit.ts: the 15-second client limit of the Sign-in section's
// operations and of the manual Sign out (signed-in-browsers-spec.md FR-106).
//
// One AbortSignal covers the whole operation: the request, the CSRF recovery
// fetch and the one retry (http.ts::withCsrfRetry forwards it). At the limit
// the signal is aborted and the operation counts as "no answer", whether or
// not the transport honours the abort; an answer arriving later is ignored.

import { isApiError } from '../api-error'

export const CLIENT_LIMIT_MS = 15_000

/** How a limited operation ended. `no-answer` never says whether the action happened. */
export type LimitedOutcome<T> = // not-wire-format: client-side outcome of one limited call
  | { kind: 'answer'; value: T }
  | { kind: 'error'; error: unknown }
  | { kind: 'no-answer' }

/**
 * True for a failure that carried no HTTP answer: a transport failure, an
 * abort, or http.ts's local CSRF refusal (`csrf_missing`, a 403 the client
 * makes up without sending anything), so the copy never says the server
 * answered when it was not asked.
 */
export function isNoAnswer(err: unknown): boolean {
  if (isApiError(err)) return err.status === 0 || err.code === 'csrf_missing'
  return typeof err === 'object' && err !== null && (err as { name?: unknown }).name === 'AbortError'
}

/** Runs `op` with one AbortSignal that fires after `limitMs`; resolves once, at the answer or at the limit. */
export function runWithClientLimit<T>(
  op: (signal: AbortSignal) => Promise<T>,
  limitMs: number = CLIENT_LIMIT_MS,
): Promise<LimitedOutcome<T>> {
  const controller = new AbortController()
  return new Promise<LimitedOutcome<T>>((resolve) => {
    let settled = false
    const finish = (outcome: LimitedOutcome<T>) => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      resolve(outcome)
    }
    const timer = setTimeout(() => {
      controller.abort()
      finish({ kind: 'no-answer' })
    }, limitMs)
    let pending: Promise<T>
    try {
      pending = op(controller.signal)
    } catch (err) {
      finish(isNoAnswer(err) ? { kind: 'no-answer' } : { kind: 'error', error: err })
      return
    }
    pending.then(
      (value) => finish({ kind: 'answer', value }),
      (err: unknown) => finish(isNoAnswer(err) ? { kind: 'no-answer' } : { kind: 'error', error: err }),
    )
  })
}
