// ProviderRetryIndicator.l2-retry-clause.test.tsx — notifications spec §7.4
// R2-MAJ-006: the server owns every word of a retry line except the countdown.
// The line is the frame's `text` (the finished cause sentence, WITHOUT any
// retry clause) followed by ONE fixed clause, `Retrying in {countdown}
// (attempt {attempt} of {max})…`, filled by the browser from the frame's
// typed facts only. "This is the one place the browser fills slots; it fills
// numbers only, and there is exactly one countdown composer, so no server
// text can carry a stale countdown."
//
// The composer is the EXISTING ProviderRetryIndicator (the spec names it and
// its formatRetryCountdown/remainingRetrySeconds with "today's skew-corrected
// rule (m:ss, e.g. "0:08", rounded to the nearest second and never 0 before
// retry_at"). RED (landing 2 UI): the indicator composes its own wording per
// error_code today ("OpenRouter is busy. Retrying automatically in 2:00
// (attempt 2 of 3).") and has no `text` prop — every assertion below is red
// for exactly that reason until the indicator renders frame text + the fixed
// clause.
//
// Oracles: docs/internal/specs/notifications-spec.md §7.4 R2-MAJ-006, §11.2
// retry row, §13.2 N2 lines ("Retry rows show the server's `text` followed by
// the one fixed retry clause … no server text contains a countdown"), §11.1
// announcements (line 949: a live line is announced once when it appears and
// once per new retry attempt — "the existing ProviderRetryIndicator
// once-per-attempt live region is kept"; the countdown is never announced).
// OPEN CA QUESTION (CHECK F1 last bullet): the kept MAJ-016 region freezes the
// full line INCLUDING the at-start mm:ss; §11.1's last clause read literally
// bans the countdown from the announcement. This file pins the KEPT contract
// (frozen full line once per attempt) — a one-line CA ruling decides; the
// assertion is passable against the reference build either way.
//
// The component reads Date.now() internally, so every render test runs under
// fake timers pinned to the frame's receipt instant; the pure-function tests
// pass an explicit `at` and need no clock.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { render } from '@testing-library/react'
import { ProviderRetryIndicator, providerRetryLineAt, formatRetryCountdown } from './ProviderRetryIndicator'

const SENT_AT = '2026-12-03T09:14:00.000Z'
const RECEIVED_AT = SENT_AT // live start: receipt == sent_at, elapsed 0
const RETRY_AT_8S = new Date(Date.parse(SENT_AT) + 8_000).toISOString()
const RETRY_AT_120S = new Date(Date.parse(SENT_AT) + 120_000).toISOString()
const CAUSE_TEXT = "I can't reach OpenRouter: connection refused."

function props(overrides: Partial<Parameters<typeof providerRetryLineAt>[0]> = {}) {
  return {
    provider: 'OpenRouter',
    model: 'deepseek/deepseek-v4.1-flash',
    retryAt: RETRY_AT_8S,
    sentAt: SENT_AT,
    receivedAt: RECEIVED_AT,
    attempt: 2,
    maxAttempts: 5,
    text: CAUSE_TEXT,
    ...overrides,
  }
}

describe('§7.4 R2-MAJ-006 — the composed retry line', () => {
  it('is the frame text followed by exactly one fixed clause filled from the typed facts', () => {
    expect(providerRetryLineAt(props(), Date.parse(SENT_AT))).toBe(
      "I can't reach OpenRouter: connection refused. Retrying in 0:08 (attempt 2 of 5)…",
    )
  })

  it('the countdown renders m:ss ("0:08"), not prose seconds and not a bare number (§7.4 R2-MAJ-006)', () => {
    const lineText = providerRetryLineAt(props(), Date.parse(SENT_AT))
    expect(lineText).toContain('Retrying in 0:08 (')
    expect(lineText).not.toContain('8 s')
  })

  it('a 120 s wait renders "2:00" (m:ss)', () => {
    const lineText = providerRetryLineAt(
      props({ retryAt: RETRY_AT_120S }),
      Date.parse(SENT_AT),
    )
    expect(lineText).toContain('Retrying in 2:00 (attempt 2 of 5)…')
  })

  it('the attempt counter comes from the frame facts: attempt 3 of 7 fills "(attempt 3 of 7)" — never hard-coded', () => {
    const lineText = providerRetryLineAt(props({ attempt: 3, maxAttempts: 7 }), Date.parse(SENT_AT))
    expect(lineText).toContain('(attempt 3 of 7)…')
  })

  it('never 0 before retry_at: 0.4 s remaining rounds to 1 (nearest-second rule, §7.4)', () => {
    const almost = Date.parse(RETRY_AT_8S) - 400
    const lineText = providerRetryLineAt(props(), almost)
    expect(lineText).toContain('Retrying in 0:01 (attempt 2 of 5)…')
  })

  it('skew-corrected: a client clock 30 s fast still shows the server\'s 8 s wait (§7.4 "today\'s skew-corrected rule": the countdown comes from retry_at and sent_at, and client-elapsed is measured on the client clock — clocks are never compared across)', () => {
    // Skew model: the frame ARRIVED when the client's fast clock already read
    // 30 s past sent_at — received_at is that client-clock reading. The
    // renderer runs at that same receipt instant (client-elapsed = 0), so the
    // wait is the server-stamp difference retry_at − sent_at = 8 s. The old
    // fixture modelled 30 s of genuine elapsed time instead of skew.
    const receivedOnFastClock = new Date(Date.parse(SENT_AT) + 30_000).toISOString()
    const nowOnFastClock = Date.parse(receivedOnFastClock)
    const lineText = providerRetryLineAt(props({ receivedAt: receivedOnFastClock }), nowOnFastClock)
    expect(lineText).toContain('Retrying in 0:08 (attempt 2 of 5)…')
  })

  it('no server text carries a countdown: the browser appends the clause from facts, so the sentence never goes stale (§13.2)', () => {
    const lineText = providerRetryLineAt(props(), Date.parse(SENT_AT) + 3_000)
    expect(lineText.match(/Retrying in/g) ?? []).toHaveLength(1)
    expect(lineText).toContain('Retrying in 0:05 (attempt 2 of 5)…')
  })

  it('formatRetryCountdown stays the m:ss composer (the ONE countdown composer, §7.4)', () => {
    expect(formatRetryCountdown(8)).toBe('0:08')
    expect(formatRetryCountdown(120)).toBe('2:00')
    expect(formatRetryCountdown(0)).toBe('0:00')
  })

  it('the frame text carries NO retry clause of its own — the browser would render it doubled if it did, so the composed line contains the FIXED clause exactly once at any text', () => {
    const suspicious = 'Provider said "Retrying in 9:99".'
    const lineText = providerRetryLineAt(props({ text: suspicious }), Date.parse(SENT_AT))
    expect(lineText).toContain('Retrying in 0:08')
    // The fixed clause is "Retrying in {m:ss} (attempt {n} of {max})…" — count
    // THAT shape, not the bare word: the server text's own "Retrying in 9:99"
    // lacks the attempt part and must not satisfy this count.
    expect((lineText.match(/Retrying in \d+:\d\d \(attempt \d+ of \d+\)…/g) ?? []).length).toBe(1)
  })
})

describe('§7.4 R2-MAJ-006 — the rendered retry line and its announcements', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(Date.parse(RECEIVED_AT))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('renders the composed line; the live region announces the line once per attempt with the frame text (§11.1, MAJ-016 kept)', () => {
    const { container } = render(
      <ProviderRetryIndicator
        provider="OpenRouter"
        model="deepseek/deepseek-v4.1-flash"
        retryAt={RETRY_AT_8S}
        sentAt={SENT_AT}
        receivedAt={RECEIVED_AT}
        attempt={2}
        maxAttempts={5}
        text={CAUSE_TEXT}
      />,
    )
    expect(container.textContent).toContain(
      "I can't reach OpenRouter: connection refused. Retrying in 0:08 (attempt 2 of 5)…",
    )
    const region = container.querySelector('[aria-live]')
    expect(region).not.toBeNull()
    // The full line — frame text AND the clause with its at-start countdown —
    // is announced ONCE per attempt start (MAJ-016, kept by §11.1). The
    // per-second ticking sits OUTSIDE the live region: a tick must not change
    // this text (the rerender-stability of announcements is pinned on the
    // SystemLine renderer; here the at-start announcement content is pinned).
    expect(region!.textContent).toBe(
      "I can't reach OpenRouter: connection refused. Retrying in 0:08 (attempt 2 of 5)…",
    )
  })

  it('renders no self-composed error_code wording — the server text IS the line (§11.4: the browser never composes wording from facts)', () => {
    const { container } = render(
      <ProviderRetryIndicator
        provider="OpenRouter"
        model="deepseek/deepseek-v4.1-flash"
        retryAt={RETRY_AT_8S}
        sentAt={SENT_AT}
        receivedAt={RECEIVED_AT}
        attempt={2}
        maxAttempts={5}
        errorCode="rate_limited"
        text={CAUSE_TEXT}
      />,
    )
    expect(container.textContent).not.toContain('is busy')
    expect(container.textContent).not.toContain('Retrying automatically')
  })
})
