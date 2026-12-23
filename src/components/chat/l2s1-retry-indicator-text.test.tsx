// l2s1-retry-indicator-text.test.tsx — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-spec.md §7.4 ProviderRetryFrame (new
// required `text` — the finished cause sentence assembled by the server
// WITHOUT the retry clause), §11.4 item 3 + §13.2 (the line is the frame's
// text followed by the one fixed retry clause `Retrying in {countdown}
// (attempt {attempt} of {max})…`), R2-MAJ-006 (the browser fills numbers
// only, from the typed facts — one countdown composer)).
//
// RED today: the frame carries no `text`, so no cause sentence renders, and
// the clause still reads "Retrying automatically in". `text` is not on the
// component's prop type yet — it enters through a cast that collapses at
// GREEN when the generated contract type carries it (test-side
// reconciliation, same author). The attempt/max slots come from the typed
// facts today — that stays green and must stay green (MIN-104).
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { ComponentProps } from 'react'
import { ProviderRetryIndicator } from './ProviderRetryIndicator'

type RetryProps = ComponentProps<typeof ProviderRetryIndicator>

const l2s1RetryBase: RetryProps = {
  provider: 'OpenRouter',
  model: 'primary-m',
  retryAt: new Date(Date.now() + 8_000).toISOString(),
  sentAt: new Date(Date.now()).toISOString(),
  receivedAt: new Date(Date.now()).toISOString(),
  attempt: 2,
  maxAttempts: 5,
  errorCode: 'network',
}

const l2s1RetryWithText = {
  ...l2s1RetryBase,
  text: "I can't reach OpenRouter: connection refused.",
} as unknown as RetryProps

describe('landing 2 retry line text (§7.4, §11.4 item 3, R2-MAJ-006)', () => {
  it('renders the server-assembled cause sentence', () => {
    render(<ProviderRetryIndicator {...l2s1RetryWithText} />)
    const line = screen.getByTestId('provider-retry-indicator').textContent ?? ''
    expect(line).toContain("I can't reach OpenRouter: connection refused.")
  })

  it('reads the fixed clause Retrying in <countdown> (attempt 2 of 5) — no "automatically", facts fill the slots', () => {
    render(<ProviderRetryIndicator {...l2s1RetryWithText} />)
    const line = screen.getByTestId('provider-retry-indicator').textContent ?? ''
    expect(line).toMatch(/Retrying in \d+:\d\d \(attempt 2 of 5\)/)
    expect(line).not.toContain('automatically')
  })

  it('the cause sentence comes before the clause (one line, server text first)', () => {
    render(<ProviderRetryIndicator {...l2s1RetryWithText} />)
    const line = screen.getByTestId('provider-retry-indicator').textContent ?? ''
    const cause = line.indexOf("I can't reach OpenRouter: connection refused.")
    const clause = line.search(/Retrying in \d+:\d\d/)
    expect(cause).toBeGreaterThanOrEqual(0)
    expect(clause).toBeGreaterThan(cause)
  })

  it('typed facts still fill attempt/max with no text present (control — green today and at GREEN)', () => {
    render(<ProviderRetryIndicator {...l2s1RetryBase} />)
    const line = screen.getByTestId('provider-retry-indicator').textContent ?? ''
    expect(line).toContain('(attempt 2 of 5)')
  })
})
