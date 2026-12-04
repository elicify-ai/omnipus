// SystemLine.test.tsx — notifications spec §11.1: one renderer for every
// system message in a chat, live and replayed, server- or browser-originated
// (R-SL-1). RED (landing 2 UI): src/components/chat/SystemLine.tsx does not
// exist yet — this file is COMPILE-RED on that import until the frontend Opus
// lands the component (the provider-messages RED wave used the same pattern).
//
// Oracles come from the SPEC ONLY (docs/internal/specs/notifications-spec.md):
//   - §11.1 type table: per line_type — Phosphor icon, colour token, text
//     weight, visually hidden accessible prefix, example. A chat domain
//     component, NOT published to the design-system catalogue, composed of
//     catalogued primitives only (icon-button, button, disclosure-row,
//     tooltip); one compact message unit that wraps, never scrolls
//     horizontally (R-SL-2).
//   - §11.1 in progress: the icon pulses and the line ends with an animated
//     ellipsis; prefers-reduced-motion makes both static.
//   - §11.1 provider message: on the main line in quotes, plain text (no
//     Markdown/HTML), cut at 300 code points with "…" (§13.3).
//   - §11.1 action (R-SL-7): at most one, small text button at the END of the
//     line with its required ids (§7.6); a stale retry_reply says "This reply
//     can no longer be retried." instead of acting (§7.6).
//   - §11.1 technical details (L9): a disclosure-row "Technical details" —
//     Verbose collapsed, Debug open, never at Normal.
//   - §11.1 announcements: a live line is announced once when it appears;
//     replayed and paged history is never announced.
//   - §11.1 width: at 320 CSS px / 400 % zoom the text wraps and the action
//     stays operable, target ≥ 24 × 24 CSS px (design system: the
//     --target-touch-minimum token route, skill rule 12).
//   - Design system rule 7 (one focus ring): no per-component
//     focus-visible:ring / focus-visible:outline utility anywhere in the
//     rendered markup — the ring is globals.css's single :focus-visible rule.
//
// Component props contract pinned here (GREEN target): `line` — ONE object
// carrying every §7.5 field-table field (the CA ruling keeps every field in
// the component props; only the WIRE is trimmed to 5) — plus
// `provenance: 'live' | 'history'`. The current detail level is read from the
// chat preferences store (`detailLevel`, the §12.1 setting), not a prop.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { act } from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { SystemLine, type SystemLineProps } from './SystemLine'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { emptyHistoryFixture } from '../../../tests/chat-history-paging/empty-history'
import { makeBucketMessages } from '@/store/chat/messages'

const SID = 'system-line-render-sid'

function seedReply(turn: string | null) {
  act(() => {
    useChatStore.setState((state) => ({
      sessionsById: {
        ...state.sessionsById,
        [SID]: {
          ...emptyHistoryFixture(),
          // Every field of the session bucket the store requires — spreading
          // the history fixture alone misses messagesById / messageOrder /
          // trimmedCount etc. and cannot typecheck (CHECK F2).
          ...makeBucketMessages([]),
          toolCalls: {},
          toolCallOrder: [],
          textAtToolCallStart: {},
          isStreaming: false,
          isReplaying: false,
          replayCompletedForSession: null,
          sessionTokens: 0,
          sessionCost: 0,
          rateLimitEvent: null,
          lastUserMessageAt: null,
          cancelStage: null,
          lastReceivedEventTime: null,
          activeTurnId: turn,
        },
      },
    }))
  })
}

function line(overrides: Partial<SystemLineProps['line']> = {}): SystemLineProps['line'] {
  return {
    line_id: 'sl-render-1',
    line_type: 'warning',
    text: "I can't reach OpenRouter: connection refused. Retrying in 0:08 (attempt 2 of 5)…",
    min_level: 'normal',
    created_at: '2026-12-03T09:14:00Z',
    ...overrides,
  }
}

function renderLine(overrides: Partial<SystemLineProps> = {}) {
  return render(<SystemLine line={line()} provenance="live" {...overrides} />)
}

beforeEach(() => {
  act(() => {
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: null, activeAgentType: null })
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

// ── The §11.1 type table ───────────────────────────────────────────────────

describe('§11.1 one renderer — the line-type table', () => {
  it.each([
    ['info', 'Info', '--color-info', 'Info:'],
    ['warning', 'Warning', '--color-warning', 'Warning:'],
    ['error', 'XCircle', '--color-error', 'Error:'],
    ['resolved', 'CheckCircle', '--color-success', 'Resolved:'],
    ['needs_you', 'HandPalm', '--color-accent', 'Needs you:'],
  ] as const)('line_type %s renders the %s icon, the %s token and the "%s" accessible prefix', (lineType, icon, token, prefix) => {
    const { container } = renderLine({ line: line({ line_type: lineType, text: 'Example line.' }) })
    expect(container.querySelector(`[data-phosphor-icon="${icon}"]`)).not.toBeNull()
    // The token is checked ON THE ELEMENT, not in the file's innerHTML: one
    // shared class list carrying all five tokens would pass an innerHTML
    // sweep (CHECK F8).
    expect(container.querySelector('[data-line-type]')?.className).toContain(token)
    expect(screen.getByText(prefix)).not.toBeNull()
    expect(container.querySelector('[data-line-type]')?.getAttribute('data-line-type')).toBe(lineType)
  })

  it.each([
    ['info', 'font-normal'],
    ['warning', 'font-medium'],
    ['error', 'font-semibold'],
    ['resolved', 'font-normal'],
    ['needs_you', 'font-semibold'],
  ] as const)('line_type %s renders the §11.1 text weight (%s)', (lineType, weight) => {
    const { container } = renderLine({ line: line({ line_type: lineType, text: 'Example line.' }) })
    expect(container.querySelector('[data-line-type]')?.className).toContain(weight)
  })

  it('the line text renders once, as the server-authored final wording', () => {
    renderLine({ line: line({ text: 'Final wording stays exactly as authored.' }) })
    expect(screen.getByText('Final wording stays exactly as authored.')).not.toBeNull()
  })

  it('compact message unit: the text container wraps — no whitespace-nowrap, no horizontal overflow (R-SL-2)', () => {
    const { container } = renderLine({ line: line({ text: 'x'.repeat(400) }) })
    expect(container.innerHTML).not.toContain('whitespace-nowrap')
  })

  it('design system rule 7: no per-component focus ring — the single :focus-visible rule owns every cue', () => {
    const { container } = renderLine({
      line: line({ action: { kind: 'open_performance_settings', label: 'Open settings' } }),
    })
    expect(container.innerHTML).not.toContain('focus-visible:ring')
    expect(container.innerHTML).not.toContain('focus-visible:outline')
  })
})

// ── In progress (R-SL-4) ───────────────────────────────────────────────────

describe('§11.1 in-progress lines', () => {
  function motionReduce(value: boolean) {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: value && query.includes('prefers-reduced-motion'),
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }))
  }

  it('in_progress marks the line and animates: the icon pulses and the line ends with an animated ellipsis', () => {
    motionReduce(false)
    const { container } = renderLine({ line: line({ in_progress: true }) })
    const animated = [...container.querySelectorAll('[class]')]
      .map((el) => el.getAttribute('class') ?? '')
      .join(' ')
    expect(animated).toMatch(/animate-/)
    expect(container.querySelector('[data-in-progress="true"]')).not.toBeNull()
  })

  it('prefers-reduced-motion makes the pulse and the ellipsis static', () => {
    motionReduce(true)
    const { container } = renderLine({ line: line({ in_progress: true }) })
    const animated = [...container.querySelectorAll('[class]')]
      .map((el) => el.getAttribute('class') ?? '')
      .join(' ')
    expect(animated).not.toMatch(/animate-/)
  })

  it('a settled line carries no animation', () => {
    motionReduce(false)
    const { container } = renderLine({ line: line({ in_progress: false }) })
    const animated = [...container.querySelectorAll('[class]')]
      .map((el) => el.getAttribute('class') ?? '')
      .join(' ')
    expect(animated).not.toMatch(/animate-/)
  })
})

// ── Provider message (§13.3 through the renderer) ──────────────────────────

describe('§11.1 provider message on the main line', () => {
  it('the provider message renders quoted and PLAIN — HTML and Markdown chars never become markup', () => {
    const { container } = renderLine({
      line: line({ provider_says: '<b>Insufficient</b> **balance**' }),
    })
    expect(container.querySelector('b')).toBeNull()
    expect(container.textContent).toContain('<b>Insufficient</b> **balance**')
    expect(container.textContent).toContain('"')
  })

  it('a provider message longer than 300 code points is cut at 300 with an ellipsis (§13.3)', () => {
    const long = 'a'.repeat(301)
    const { container } = renderLine({ line: line({ provider_says: long }) })
    expect(container.textContent).toContain('a'.repeat(300) + '…')
    expect(container.textContent).not.toContain('a'.repeat(301))
  })

  it('exactly 300 code points shows whole — no ellipsis', () => {
    const exact = 'b'.repeat(300)
    const { container } = renderLine({ line: line({ provider_says: exact }) })
    expect(container.textContent).toContain(exact)
    expect(container.textContent).not.toContain('…' + 'b')
  })
})

// ── Action (R-SL-7, §7.6) ──────────────────────────────────────────────────

describe('§11.1 action on the line', () => {
  it('exactly one action renders as a text button at the end of the line, through the catalogued primitive', async () => {
    const user = userEvent.setup()
    const { container } = renderLine({
      line: line({ action: { kind: 'open_provider_settings', label: 'Open provider settings', provider_id: 'openrouter' } }),
    })
    const buttons = container.querySelectorAll('button')
    expect(buttons).toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Open provider settings' })).not.toBeNull()
    // Catalogued primitive marker (design-system lock: never a hand-built control).
    expect(buttons[0].hasAttribute('data-ds-action')).toBe(true)
    // At the end of the line: the action is the line's last element child.
    const lineEl = container.querySelector('[data-line-type]')
    expect(lineEl?.lastElementChild).toBe(buttons[0])
    await user.click(buttons[0])
  })

  it('a line with no action renders no button', () => {
    const { container } = renderLine({ line: line({}) })
    expect(container.querySelectorAll('button')).toHaveLength(0)
  })

  it('clicking a fresh retry_reply re-sends through the existing path (§7.6: the regenerate path)', async () => {
    const user = userEvent.setup()
    const resend = vi.fn()
    act(() => {
      useChatStore.setState({ resendMessage: resend as unknown as ReturnType<typeof useChatStore.getState>['resendMessage'] })
    })
    seedReply('turn-latest')
    const { container } = renderLine({
      line: line({ action: { kind: 'retry_reply', label: 'Retry reply', session_id: SID, turn_id: 'turn-latest' } }),
    })
    await user.click(screen.getByRole('button', { name: 'Retry reply' }))
    expect(resend).toHaveBeenCalledTimes(1)
    expect(container.textContent).not.toContain('This reply can no longer be retried.')
  })

  it('a STALE retry_reply (the turn is no longer the latest) says so and does nothing (§7.6)', async () => {
    const user = userEvent.setup()
    const resend = vi.fn()
    act(() => {
      useChatStore.setState({ resendMessage: resend as unknown as ReturnType<typeof useChatStore.getState>['resendMessage'] })
    })
    seedReply('turn-newer')
    renderLine({
      line: line({ action: { kind: 'retry_reply', label: 'Retry reply', session_id: SID, turn_id: 'turn-older' } }),
    })
    await user.click(screen.getByRole('button', { name: 'Retry reply' }))
    expect(resend).not.toHaveBeenCalled()
    expect(screen.getByText('This reply can no longer be retried.')).not.toBeNull()
  })
})

// ── Technical details (L9) ─────────────────────────────────────────────────

describe('§11.1 technical details disclosure per detail level (L9)', () => {
  const detailed = line({
    line_type: 'error',
    text: 'OpenRouter answered with an error.',
    details: 'http_status=402 request_id=req-1',
  })

  it('never at Normal', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'normal' }))
    renderLine({ line: detailed })
    expect(screen.queryByText('Technical details')).toBeNull()
  })

  it('at Verbose: present, collapsed', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    const { container } = renderLine({ line: detailed })
    const trigger = screen.getByText('Technical details')
    expect(trigger).not.toBeNull()
    const control = trigger.closest('[aria-expanded], [data-state]')
    expect(control?.getAttribute('aria-expanded')).toBe('false')
    expect(container.textContent).not.toContain('http_status=402')
  })

  it('at Debug: present, open — the detail text visible', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'debug' }))
    const { container } = renderLine({ line: detailed })
    const trigger = screen.getByText('Technical details')
    const control = trigger.closest('[aria-expanded], [data-state]')
    expect(control?.getAttribute('aria-expanded')).toBe('true')
    expect(container.textContent).toContain('http_status=402')
  })

  it('a line without details renders no disclosure at any level', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'debug' }))
    renderLine({ line: line({ line_type: 'error' }) })
    expect(screen.queryByText('Technical details')).toBeNull()
  })
})

// ── Announcements (§11.1) ──────────────────────────────────────────────────

describe('§11.1 announcements', () => {
  it('a live line announces exactly once when it appears, and a re-render of the same line does not re-announce', () => {
    const { rerender, container } = renderLine({ line: line(), provenance: 'live' })
    const regions = container.querySelectorAll('[aria-live]')
    expect(regions).toHaveLength(1)
    expect(regions[0].textContent).toContain("I can't reach OpenRouter")
    const first = regions[0].textContent
    rerender(<SystemLine line={line()} provenance="live" />)
    const regionsAfter = container.querySelectorAll('[aria-live]')
    expect(regionsAfter).toHaveLength(1)
    expect(regionsAfter[0].textContent).toBe(first)
  })

  it('a history copy (replayed or paged) is never announced', () => {
    const { container } = renderLine({ line: line(), provenance: 'history' })
    expect(container.querySelectorAll('[aria-live]')).toHaveLength(0)
  })
})

// ── Width and touch (§11.1 last bullet; design system rule 12) ─────────────

describe('§11.1 narrow-screen rules', () => {
  it('the action stays operable at touch size: its hit region rides the touch-minimum token (≥ 24 × 24 CSS px)', () => {
    const { container } = renderLine({
      line: line({ action: { kind: 'open_performance_settings', label: 'Open settings' } }),
    })
    const button = container.querySelector('button')
    expect(button?.getAttribute('class')).toMatch(/--target-touch-minimum|--icon-target-touch/)
  })

  it('the disclosure trigger rides the same touch minimum when present', () => {
    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    const { container } = renderLine({
      line: line({ line_type: 'error', details: 'http_status=402' }),
    })
    const triggers = [...container.querySelectorAll('button')]
    expect(triggers.some((b) => (b.getAttribute('class') ?? '').match(/--target-touch-minimum|--icon-target-touch/))).toBe(true)
  })
})
