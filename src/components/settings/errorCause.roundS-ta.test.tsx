/**
 * errorCause — the two RS-S03 details (Settings #1519, CHECK round S):
 *   (1) a gateway message that ends in a full stop is quoted without
 *       doubling the stop (the sentence ends with exactly one);
 *   (2) when both are present, the status line comes BEFORE the quote.
 *
 * Pure-function unit tests; the inputs (status, userMessage, server body)
 * are fixtures, and the composed-sentence shape is the S-03 oracle
 * ("The gateway answered: "…"", after the line that says what failed).
 * Gap closures over release code — a red run against the release is NOT
 * the expected result here.
 */
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/lib/api-error'
import { errorCause } from './errorCause'

describe('errorCause — RS-S03 details', () => {
  it('a server text that ends in a full stop is quoted with exactly one final stop', () => {
    const err = new ApiError(503, 'context settings unreadable.', {
      body: JSON.stringify({ error: 'context settings unreadable.' }),
    })
    const cause = errorCause(err, 'The gateway did not answer.')
    expect(cause).toBe('The gateway answered: "context settings unreadable".')
    expect(cause.endsWith('.')).toBe(true)
    expect(cause.endsWith('..')).toBe(false)
  })

  it('the status line comes first, then the quoted server text', () => {
    const err = new ApiError(503, 'The server is unavailable. Please try again in a moment.', {
      body: JSON.stringify({ error: 'context settings unreadable' }),
    })
    const cause = errorCause(err, 'The gateway did not answer.')
    expect(cause).toBe(
      'The server is unavailable. Please try again in a moment. The gateway answered: "context settings unreadable".',
    )
    expect(cause.indexOf('unavailable')).toBeLessThan(cause.indexOf('The gateway answered:'))
  })

  it('a message without its own final mark still ends with exactly one', () => {
    const err = new ApiError(500, 'context settings unreadable', {
      body: JSON.stringify({ error: 'context settings unreadable' }),
    })
    expect(errorCause(err, 'The gateway did not answer.')).toBe('The gateway answered: "context settings unreadable".')
  })
})
