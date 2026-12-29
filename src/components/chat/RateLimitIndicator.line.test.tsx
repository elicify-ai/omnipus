// Notifications spec §11.2 row "RateLimitFrame", chat-message look of 25 Dec
// 2026: Omnipus's own model-request limit draws no line of its own (the
// failed reply with the server's sentence is the one line); the tool-call
// limit is always a warning line with its countdown and X; its sign turns
// grey once the wait is over (LK-7); each state is announced once, the countdown never.
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { RateLimitIndicator } from './RateLimitIndicator'
import { FailedReplyLine } from './SystemLine'

const props = { scope: 'agent' as const, policyRule: 'per-hour', onDismiss: () => {} }

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  vi.useRealTimers()
  cleanup()
})

function liveRegions(container: HTMLElement): string[] {
  return Array.from(container.querySelectorAll('[role="status"]')).map((el) => el.textContent ?? '')
}

describe('RateLimitIndicator', () => {
  it('draws nothing for the model-request limit, so the failed reply is the only line', () => {
    const { container } = render(
      <>
        <FailedReplyLine
          message={{
            id: 'limit-reply',
            content: llmErrorUserMessages.agent_request_limit.replace('{minutes}', '12'),
            errorCode: 'agent_request_limit',
            session_id: 'limit-session',
          }}
        />
        <RateLimitIndicator {...props} resource="llm_call" retryAfterSeconds={720} />
      </>,
    )
    expect(container.querySelectorAll('[data-line-id]')).toHaveLength(1)
    expect(screen.getByTestId('failed-reply-line')).toBeInTheDocument()
    expect(screen.queryByTestId('rate-limit-line')).not.toBeInTheDocument()
  })

  it('draws the tool-call limit as one amber line in progress with the countdown', () => {
    const { container } = render(<RateLimitIndicator {...props} resource="tool_call" tool="web_search" retryAfterSeconds={42} />)
    const row = screen.getByTestId('rate-limit-line')
    expect(row).toHaveAttribute('data-line-type', 'warning')
    expect(row).toHaveAttribute('data-in-progress', 'true')
    expect(row).toHaveTextContent('Tool call rate limited (web_search) — Retry in 42s')
    expect(container.querySelector('[data-phosphor-icon]')?.getAttribute('class')).toContain('text-[var(--color-warning)]')
  })

  it('counts down without a new announcement, then announces the cleared state once in grey', () => {
    const { container } = render(<RateLimitIndicator {...props} resource="tool_call" retryAfterSeconds={3} />)
    expect(liveRegions(container)).toEqual(['Warning: Tool call rate limited'])
    act(() => vi.advanceTimersByTime(1000))
    expect(screen.getByTestId('rate-limit-line')).toHaveTextContent('Retry in 2s')
    expect(liveRegions(container)).toEqual(['Warning: Tool call rate limited'])
    act(() => vi.advanceTimersByTime(2000))
    const row = screen.getByTestId('rate-limit-line')
    expect(row).toHaveAttribute('data-line-type', 'warning')
    expect(row).toHaveTextContent('Retry available — rate limit cleared')
    expect(liveRegions(container)).toEqual(['Warning: Retry available — rate limit cleared'])
    expect(container.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'Warning')
    expect(container.querySelector('[data-phosphor-icon]')?.getAttribute('class')).toContain('text-[var(--color-muted)]')
    expect(screen.getByRole('button', { name: 'Dismiss rate limit notice' })).toBeInTheDocument()
  })

  it('keeps the same dismiss button focused at zero and announces the cleared state once', () => {
    const { container } = render(<RateLimitIndicator {...props} resource="tool_call" retryAfterSeconds={2} />)
    const notice = within(screen.getByTestId('rate-limit-indicator'))
    const dismiss = notice.getByRole('button', { name: 'Dismiss rate limit notice' })
    const waiting = notice.getByRole('status')
    dismiss.focus()
    expect(dismiss).toHaveFocus()
    expect(liveRegions(container)).toEqual(['Warning: Tool call rate limited'])

    act(() => vi.advanceTimersByTime(1000))
    expect(screen.getByTestId('rate-limit-line')).toHaveTextContent('Retry in 1s')
    expect(notice.getByRole('status')).toBe(waiting)
    expect(liveRegions(container)).toEqual(['Warning: Tool call rate limited'])

    act(() => vi.advanceTimersByTime(1000))
    expect(screen.getByTestId('rate-limit-line')).toHaveTextContent('Retry available — rate limit cleared')
    const cleared = notice.getByRole('status')
    expect(cleared).not.toBe(waiting)
    expect(waiting).not.toBeInTheDocument()
    expect(liveRegions(container)).toEqual(['Warning: Retry available — rate limit cleared'])
    expect(dismiss, 'dismiss remains focused after the countdown reaches zero').toHaveFocus()
    expect(notice.getByRole('button', { name: 'Dismiss rate limit notice' })).toBe(dismiss)

    act(() => vi.advanceTimersByTime(2000))
    expect(notice.getByRole('status')).toBe(cleared)
    expect(liveRegions(container)).toEqual(['Warning: Retry available — rate limit cleared'])
  })

  it('keeps the X, which dismisses the notice', () => {
    const onDismiss = vi.fn()
    render(<RateLimitIndicator {...props} resource="tool_call" retryAfterSeconds={42} onDismiss={onDismiss} />)
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss rate limit notice' }))
    expect(onDismiss).toHaveBeenCalledTimes(1)
  })
})
