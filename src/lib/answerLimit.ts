// answerLimit.ts — the 15-second client limit and the two observed failure
// kinds of signed-in-browsers-spec.md FR-106 and "UI Screens and States".
//
// Every operation the Settings → Sign-in section starts (list, End, Sign out
// other browsers) and the account menu's manual Sign out end on the client
// within 15 seconds, counting everything the operation does: the request,
// the CSRF recovery (http.ts::withCsrfRetry forwards the same signal) and any
// retry. Giving up counts as "no answer": the screen never says the action
// happened or did not happen. An answer that arrives after the limit is
// ignored — the race below has already settled.

import { ApiError, isApiError, isPlantedCookieClearedError } from '@/lib/api-error'

export const CLIENT_ANSWER_LIMIT_MS = 15_000

/**
 * Runs `operation` with one AbortSignal that fires at the limit, and settles
 * at the limit even if the operation does not honour the signal. At the
 * limit it rejects with a status-0 ApiError ("no answer").
 */
export function withAnswerLimit<T>(
  operation: (signal: AbortSignal) => Promise<T>,
  limitMs: number = CLIENT_ANSWER_LIMIT_MS,
): Promise<T> {
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  const atLimit = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(() => {
      controller.abort()
      reject(new ApiError(0, 'No answer was received within the time limit.'))
    }, limitMs)
  })
  return Promise.race([operation(controller.signal), atLimit]).finally(() => clearTimeout(timer))
}

/**
 * How a failed operation ended, in the spec's two observed kinds plus the
 * sign-in ending meanwhile:
 * - `no_answer`: no HTTP answer — a network failure, the time limit, or a
 *   request the client never sent (the client-side CSRF gate). Nothing is
 *   claimed about whether the action happened.
 * - `unauthorized`: a 401 that is not a planted-cookie refusal; this
 *   browser's own sign-in may have ended (FR-097 decides through the recheck).
 * - `error_answer`: any other HTTP error answer, with or without a code.
 */
export type FailureKind = 'no_answer' | 'unauthorized' | 'error_answer'

export function failureKind(err: unknown): FailureKind {
  if (!isApiError(err)) {
    // A schema mismatch means the server answered, just not in the contract
    // shape; anything else thrown never reached an answer.
    return err instanceof Error && err.name === 'ApiSchemaError' ? 'error_answer' : 'no_answer'
  }
  if (err.status === 0 || err.code === 'csrf_missing') return 'no_answer'
  if (err.status === 401 && !isPlantedCookieClearedError(err)) return 'unauthorized'
  return 'error_answer'
}
