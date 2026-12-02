// errorCause — the observed cause of a failed Settings read, as one sentence
// (Settings redesign #1519, S-03: US-9 AS2, BDD "quoting its cause").
//
// When the gateway answered with its own error text, that text is quoted
// ("The gateway answered: "context settings unreadable".") after the status
// line; otherwise the error's own message is used. The
// sentence always ends with exactly one full stop, so a message that already
// ends in one is not doubled (O44: "Check your connection..").

import { getErrorMessage, isApiError, parseServerErrorField } from '@/lib/api-error'

/** Ends text with one sentence mark: a message that has one keeps it. */
export function asSentence(text: string): string {
  const t = text.trim()
  if (!t) return t
  return /[.!?…]$/.test(t) ? t : `${t}.`
}

export function errorCause(err: unknown, fallback: string): string {
  const message = asSentence(getErrorMessage(err, fallback))
  if (isApiError(err) && err.status > 0) {
    const server = parseServerErrorField(err.body)?.trim().replace(/[.\s]+$/, '')
    // The status line (for example "The server is unavailable. Please try
    // again in a moment.") comes first; the gateway's own text follows,
    // unless the status line already is that text.
    if (server && server !== message.replace(/[.\s]+$/, '')) return `${message} The gateway answered: "${server}".`
    if (server) return `The gateway answered: "${server}".`
  }
  return message
}

/**
 * The gateway's own reason for a write it refused as a conflict (409), as one
 * sentence that keeps its own final mark, for example S1 FR-048's
 * "GH_TOKEN belongs to the program GitHub. Change it in Settings → Programs."
 * Undefined for any other failure, which keeps the app-wide message from
 * getErrorMessage. errorCause above is unchanged: it quotes a read failure's
 * cause and leaves the gateway's final full stop outside the quote.
 */
export function conflictRefusal(err: unknown): string | undefined {
  if (!isApiError(err) || err.status !== 409) return undefined
  const server = parseServerErrorField(err.body)
  return server ? asSentence(server) : undefined
}
