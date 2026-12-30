// #1857 X1 (diagnosis fix D): the server sends retry_after_seconds as a float
// (for example 3591.75184). The banner must show whole seconds, never a decimal
// point. The expected format is the component's existing integer case: 90
// seconds reads "1m 30s", 120 reads "2m", 45 reads "45s".

import { afterEach, describe, it, expect, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { RateLimitIndicator } from './RateLimitIndicator'

afterEach(() => cleanup())

// Only the tool-call form of the limit draws a line (notifications spec §11.1
// LK-7); the countdown is read from the visible line.
function renderBanner(retryAfterSeconds: number) {
  render(
    <RateLimitIndicator
      scope="agent"
      resource="tool_call"
      policyRule="agent_max_tool_calls_per_minute"
      retryAfterSeconds={retryAfterSeconds}
      onDismiss={vi.fn()}
    />,
  )
  return screen.getByTestId('rate-limit-line')
}

describe('#1857 RateLimitIndicator shows whole seconds', () => {
  it('control: the integer case reads minutes and seconds', () => {
    expect(renderBanner(90).textContent).toContain('1m 30s')
  })

  it('shows no decimal point when the server sends a fractional wait', () => {
    const banner = renderBanner(3591.75184)
    const text = banner.textContent ?? ''
    expect(text, `banner text must carry no decimal point, saw "${text}"`).not.toContain('.')
    // 3591.75184 s rounds UP to 3592 s = 59 min 52 s (never 51 s: the banner
    // must not read shorter than the wait that remains).
    expect(text, `banner must show exactly 59m 52s, saw "${text}"`).toContain('Retry in 59m 52s')
  })
})
