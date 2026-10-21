// AskUserQuestionCard.test.tsx — manual-only answers (founder 2026-10-21).
// Tabs, explicit confirmation, recommendations, free text, collapsed records,
// composer-lock note and hostile-markdown inertness remain covered.
// Idle drafts and obsolete automatic-answer metadata must never send answers.

import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { AskUserQuestionCard, AskUserQuestionThreadTail } from './AskUserQuestionCard'
import { useChatStore } from '@/store/chat'
import type { AskUserQuestionCard as AskUserCard, AskUserAnswerFrame } from '@/lib/api/generated/asyncapi-types'

function makeCard(overrides: Partial<AskUserCard> = {}): AskUserCard {
  return {
    card_id: 'ask_1',
    session_id: 's1',
    agent_id: 'mia',
    status: 'pending',
    created_at: '2026-09-06T12:00:00Z',
    questions: [
      {
        header: 'Scope',
        question: 'Which emails should this goal cover?',
        options: [
          { label: 'Only unanswered', description: 'The 14 currently waiting.' },
          { label: 'All customer email' },
        ],
        recommended: 'Only unanswered',
      },
      {
        header: 'Sending',
        question: 'Draft or send directly?',
        options: [{ label: 'Draft only' }, { label: 'Send directly' }],
      },
    ],
    ...overrides,
  }
}

describe('AskUserQuestionCard — pending card', () => {
  let sendSpy: ReturnType<typeof vi.fn<(answer: Omit<AskUserAnswerFrame, 'type'>) => void>>

  beforeEach(() => {
    sendSpy = vi.fn<(answer: Omit<AskUserAnswerFrame, 'type'>) => void>()
    useChatStore.setState({ sendAskUserAnswer: sendSpy })
  })

  it('shows one question at a time via tabs, with an n/M counter', () => {
    render(<AskUserQuestionCard card={makeCard()} />)
    expect(screen.getByText('Which emails should this goal cover?')).toBeInTheDocument()
    expect(screen.queryByText('Draft or send directly?')).toBeNull()
    expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('0 / 2 answered')

    fireEvent.click(screen.getByTestId('ask-user-tab-1'))
    expect(screen.getByText('Draft or send directly?')).toBeInTheDocument()
    expect(screen.queryByText('Which emails should this goal cover?')).toBeNull()
  })

  it('lists the recommended option FIRST with a badge, never pre-selected', () => {
    render(<AskUserQuestionCard card={makeCard()} />)
    const options = screen.getAllByTestId('ask-user-option')
    expect(options[0]).toHaveTextContent('Only unanswered')
    expect(screen.getByTestId('ask-user-recommended-badge')).toBeInTheDocument()
    for (const o of options) {
      expect(o).toHaveAttribute('aria-pressed', 'false')
    }
    expect(screen.getByTestId('ask-user-submit')).toBeDisabled()
  })

  it('selecting answers marks the tab, explicit confirmation advances, and Answer enables only when all are answered', () => {
    vi.useFakeTimers()
    try {
      render(<AskUserQuestionCard card={makeCard()} />)
      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      act(() => {
        vi.runOnlyPendingTimers()
      })
      // #1066: selection alone remains on Scope even after pending callbacks.
      expect(screen.getByText('Which emails should this goal cover?')).toBeInTheDocument()
      expect(screen.queryByText('Draft or send directly?')).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: /^(next|confirm|continue)(?: question| selection| answer)?$/i }))
      expect(screen.getByText('Draft or send directly?')).toBeInTheDocument()
      expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('1 / 2 answered')
      expect(screen.getByTestId('ask-user-submit')).toBeDisabled()

      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      act(() => {
        vi.runOnlyPendingTimers()
      })
      expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('2 / 2 answered')
      expect(screen.getByTestId('ask-user-submit')).toBeEnabled()

      fireEvent.click(screen.getByTestId('ask-user-submit'))
      expect(sendSpy).toHaveBeenCalledWith({
        card_id: 'ask_1',
        session_id: 's1',
        answers: [
          { header: 'Scope', selected: ['Only unanswered'] },
          { header: 'Sending', selected: ['Draft only'] },
        ],
      })
    } finally {
      vi.useRealTimers()
    }
  })

  it('free text is an underline input; typing deselects, re-selecting drops the text (EC-3)', () => {
    render(<AskUserQuestionCard card={makeCard()} />)
    fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
    const input = screen.getByTestId('ask-user-free-text')
    fireEvent.change(input, { target: { value: 'my own scope' } })
    // Typing deselected the option.
    expect(screen.getAllByTestId('ask-user-option')[0]).toHaveAttribute('aria-pressed', 'false')
    // Re-selecting drops the free text.
    fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
    expect(screen.getByTestId('ask-user-free-text')).toHaveValue('')
  })

  it('Cancel is always present and sends the cancel frame', () => {
    render(<AskUserQuestionCard card={makeCard()} />)
    fireEvent.click(screen.getByTestId('ask-user-cancel'))
    expect(sendSpy).toHaveBeenCalledWith({ card_id: 'ask_1', session_id: 's1', cancel: true })
  })

  it('has no countdown UI, even with obsolete timing metadata on an in-memory card', () => {
    vi.useFakeTimers()
    try {
      vi.setSystemTime(new Date('2026-10-21T12:00:00Z'))
      // Adversarial extra properties, not a valid wire fixture: removed
      // metadata must not revive automatic-answer UI or behavior.
      const question = { ...makeCard().questions[0], default_safe: true }
      const card = {
        ...makeCard({ questions: [question] }),
        default_safe_at: '2026-10-21T12:30:00Z',
      }
      render(<AskUserQuestionCard card={card} />)
      expect(screen.queryByTestId('ask-user-countdown')).toBeNull()
      expect(screen.queryByText(/chosen automatically/i)).toBeNull()
      act(() => { vi.advanceTimersByTime(30 * 60 * 1000) })
      expect(screen.queryByTestId('ask-user-countdown')).toBeNull()
      expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('0 / 1 answered')
      expect(screen.getByTestId('ask-user-submit')).toBeDisabled()
      expect(sendSpy.mock.calls).toEqual([])
    } finally {
      vi.useRealTimers()
    }
  })

  it('never substitutes a recommendation for an untouched question when Answer is attempted', () => {
    // Deliberately inject a retired property outside the wire contract to
    // prove it cannot mark an untouched question answered or supply a choice.
    const card = {
      ...makeCard({ questions: [makeCard().questions[0], { ...makeCard().questions[1], recommended: 'Draft only' }] }),
      auto_resolved: ['Sending'],
    }
    render(<AskUserQuestionCard card={card} />)
    fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
    expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('1 / 2 answered')
    expect(screen.getByTestId('ask-user-submit')).toBeDisabled()
    fireEvent.click(screen.getByTestId('ask-user-submit'))
    expect(sendSpy.mock.calls).toEqual([])

    fireEvent.click(screen.getByTestId('ask-user-tab-1'))
    expect(screen.queryByTestId('ask-user-auto-resolved')).toBeNull()
    for (const option of screen.getAllByTestId('ask-user-option')) {
      expect(option).toHaveAttribute('aria-pressed', 'false')
    }
    fireEvent.click(screen.getAllByTestId('ask-user-option')[1])
    expect(screen.getByTestId('ask-user-submit')).toBeEnabled()
    expect(sendSpy.mock.calls).toEqual([])
    fireEvent.click(screen.getByTestId('ask-user-submit'))
    expect(sendSpy.mock.calls).toEqual([[{
      card_id: 'ask_1',
      session_id: 's1',
      answers: [
        { header: 'Scope', selected: ['Only unanswered'] },
        { header: 'Sending', selected: ['Send directly'] },
      ],
    }]])
  })

  it('renders hostile markdown context INERT through the sanitized chat pipeline', () => {
    const hostile =
      'Look: <img src=x onerror="window.__pwned=1"> and <script>window.__pwned=2</script> **bold ok**'
    const card = makeCard({
      questions: [
        {
          header: 'Scope',
          question: 'Q?',
          options: [{ label: 'A' }, { label: 'B' }],
          context: hostile,
        },
      ],
    })
    render(<AskUserQuestionCard card={card} />)
    const ctx = screen.getByTestId('ask-user-context')
    // Raw HTML never materializes as elements — no img, no script.
    expect(ctx.querySelector('img')).toBeNull()
    expect(ctx.querySelector('script')).toBeNull()
    expect((window as unknown as Record<string, unknown>).__pwned).toBeUndefined()
    // Legitimate markdown still renders.
    expect(ctx.textContent).toContain('bold ok')
  })
})

describe('AskUserQuestionCard — idle drafts require explicit submission', () => {
  let sendSpy: ReturnType<typeof vi.fn<(answer: Omit<AskUserAnswerFrame, 'type'>) => void>>

  beforeEach(() => {
    sendSpy = vi.fn<(answer: Omit<AskUserAnswerFrame, 'type'>) => void>()
    useChatStore.setState({ sendAskUserAnswer: sendSpy })
  })

  it('never submits a filled card left idle past five minutes; Answer sends the latest choices', () => {
    vi.useFakeTimers()
    try {
      render(<AskUserQuestionCard card={makeCard()} />)
      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      fireEvent.click(screen.getByTestId('ask-user-next'))
      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      fireEvent.click(screen.getByTestId('ask-user-tab-0'))
      fireEvent.click(screen.getAllByTestId('ask-user-option')[1])
      expect(screen.getByTestId('ask-user-progress')).toHaveTextContent('2 / 2 answered')
      expect(screen.getByTestId('ask-user-submit')).toBeEnabled()
      expect(sendSpy.mock.calls).toEqual([])

      // Founder removed the five-minute trigger: test either side of that
      // former boundary and well beyond it (thirty minutes), using fake time.
      const fiveMinutes = 5 * 60 * 1000
      let elapsed = 0
      for (const checkpoint of [fiveMinutes - 1, fiveMinutes, fiveMinutes + 1, 30 * 60 * 1000]) {
        act(() => { vi.advanceTimersByTime(checkpoint - elapsed) })
        elapsed = checkpoint
        expect(sendSpy.mock.calls, `no submission after ${checkpoint}ms`).toEqual([])
      }
      expect(screen.getByTestId('ask-user-question-card')).toBeInTheDocument()
      fireEvent.click(screen.getByTestId('ask-user-submit'))
      expect(sendSpy.mock.calls).toEqual([[{
        card_id: 'ask_1',
        session_id: 's1',
        answers: [
          { header: 'Scope', selected: ['All customer email'] },
          { header: 'Sending', selected: ['Draft only'] },
        ],
      }]])
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps edited free text unsent after thirty idle minutes until Answer is chosen', () => {
    vi.useFakeTimers()
    try {
      render(<AskUserQuestionCard card={makeCard()} />)
      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      fireEvent.click(screen.getByTestId('ask-user-next'))
      fireEvent.click(screen.getAllByTestId('ask-user-option')[0])
      fireEvent.change(screen.getByTestId('ask-user-free-text'), {
        target: { value: 'draft, but flag urgent ones' },
      })
      expect(screen.getByTestId('ask-user-submit')).toBeEnabled()
      act(() => { vi.advanceTimersByTime(30 * 60 * 1000) })
      expect(sendSpy.mock.calls).toEqual([])
      expect(screen.getByTestId('ask-user-free-text')).toHaveValue('draft, but flag urgent ones')

      fireEvent.click(screen.getByTestId('ask-user-submit'))
      expect(sendSpy.mock.calls).toEqual([[{
        card_id: 'ask_1',
        session_id: 's1',
        answers: [
          { header: 'Scope', selected: ['Only unanswered'] },
          { header: 'Sending', free_text: 'draft, but flag urgent ones' },
        ],
      }]])
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('AskUserQuestionCard — collapsed record', () => {
  beforeEach(() => {
    useChatStore.setState({ sendAskUserAnswer: vi.fn() })
  })

  it('renders explicit answers from the registry record without automatic-origin markers', () => {
    const card = makeCard({
      status: 'answered',
      answers: [
        {
          header: 'Scope',
          question: 'Which emails should this goal cover?',
          selected: ['Only unanswered'],
        },
        {
          header: 'Sending',
          question: 'Draft or send directly?',
          selected: ['Draft only'],
        },
      ],
    })
    render(<AskUserQuestionCard card={card} />)
    const rows = screen.getAllByTestId('ask-user-record-row')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('Which emails should this goal cover?')
    expect(rows[0]).toHaveTextContent('Only unanswered')
    expect(rows[1]).toHaveTextContent('Draft or send directly?')
    expect(rows[1]).toHaveTextContent('Draft only')
    expect(screen.queryByTestId('ask-user-auto-marker')).toBeNull()
    // The question zone is gone.
    expect(screen.queryByTestId('ask-user-question-card')).toBeNull()
  })

  it('renders a cancelled record with no answers', () => {
    render(<AskUserQuestionCard card={makeCard({ status: 'cancelled' })} />)
    expect(screen.getByTestId('ask-user-collapsed')).toHaveTextContent('Cancelled')
    expect(screen.queryAllByTestId('ask-user-record-row')).toHaveLength(0)
  })
})

describe('AskUserQuestionThreadTail — composer lock note', () => {
  afterEach(() => {
    useChatStore.setState({ pendingAsk: null })
  })

  it('renders nothing without a card', () => {
    useChatStore.setState({ pendingAsk: null, sendAskUserAnswer: vi.fn() })
    const { container } = render(<AskUserQuestionThreadTail />)
    expect(container).toBeEmptyDOMElement()
  })

  it('shows the card + locked-composer note while pending, and disappears entirely once terminal', () => {
    useChatStore.setState({ pendingAsk: makeCard(), sendAskUserAnswer: vi.fn() })
    const { rerender, container } = render(<AskUserQuestionThreadTail />)
    expect(screen.getByTestId('ask-user-question-card')).toBeInTheDocument()
    expect(screen.getByTestId('ask-user-composer-note')).toHaveTextContent(/locked while questions are pending/)

    // Once answered/cancelled the docked card leaves NO lingering summary on the
    // page (operator directive 2026-09-06): ThreadTail renders nothing.
    useChatStore.setState({ pendingAsk: makeCard({ status: 'cancelled' }) })
    rerender(<AskUserQuestionThreadTail />)
    expect(screen.queryByTestId('ask-user-composer-note')).toBeNull()
    expect(screen.queryByTestId('ask-user-collapsed')).toBeNull()
    expect(screen.queryByTestId('ask-user-question-card')).toBeNull()
    expect(container).toBeEmptyDOMElement()
  })
})
