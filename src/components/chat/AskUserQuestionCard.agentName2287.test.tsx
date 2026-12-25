// #2287 — the question card names the agent, not its id.
// For an agent a person created, the card read "<long id> needs your input" and
// its screen-reader label read "Questions from <long id>". Expected: the agent's
// name, whenever the name is known; the id only when no name is known.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { AskUserQuestionCard, AskUserQuestionThreadTail } from './AskUserQuestionCard'
import { useChatStore } from '@/store/chat'
import type { AskUserQuestionCard as AskUserCard } from '@/lib/api/generated/asyncapi-types'

const AGENT_ID = 'agent_01JXQZ7K3M9V2T8R5N4B6C1D0E'
const AGENT_NAME = 'Mia Chen'

function makeCard(overrides: Partial<AskUserCard> = {}): AskUserCard {
  return {
    card_id: 'ask_2287',
    session_id: 's2287',
    agent_id: AGENT_ID,
    status: 'pending',
    created_at: '2026-12-25T01:00:00Z',
    questions: [
      {
        header: 'Scope',
        question: 'Which emails should this goal cover?',
        options: [{ label: 'Only unanswered' }, { label: 'All customer email' }],
      },
    ],
    ...overrides,
  }
}

describe('AskUserQuestionCard — agent name, not id (#2287)', () => {
  beforeEach(() => {
    useChatStore.setState({ sendAskUserAnswer: vi.fn() })
  })

  afterEach(() => {
    useChatStore.setState({ pendingAsk: null })
  })

  it('card: header and screen-reader label use the given agent name; the id appears nowhere', () => {
    render(<AskUserQuestionCard card={makeCard()} agentName={AGENT_NAME} />)
    const card = screen.getByTestId('ask-user-question-card')
    expect(card).toHaveAttribute('aria-label', `Questions from ${AGENT_NAME}`)
    expect(card).toHaveTextContent(`${AGENT_NAME} needs your input`)
    expect(card.textContent ?? '').not.toContain(AGENT_ID)
    expect(card.getAttribute('aria-label') ?? '').not.toContain(AGENT_ID)
  })

  it('card: with no name known, it still shows the id (nothing is blank)', () => {
    render(<AskUserQuestionCard card={makeCard()} />)
    const card = screen.getByTestId('ask-user-question-card')
    expect(card).toHaveAttribute('aria-label', `Questions from ${AGENT_ID}`)
    expect(card).toHaveTextContent(`${AGENT_ID} needs your input`)
  })

  it('card: a name made only of spaces is not shown; the id is', () => {
    render(<AskUserQuestionCard card={makeCard()} agentName="   " />)
    expect(screen.getByTestId('ask-user-question-card')).toHaveTextContent(`${AGENT_ID} needs your input`)
  })

  it('thread tail: finds the name of the pending card\'s agent in the agent list it is given', () => {
    useChatStore.setState({ pendingAsk: makeCard() })
    render(
      <AskUserQuestionThreadTail
        agents={[
          { id: 'someone-else', name: 'Not This One' },
          { id: AGENT_ID, name: AGENT_NAME },
        ]}
      />,
    )
    const card = screen.getByTestId('ask-user-question-card')
    expect(card).toHaveAttribute('aria-label', `Questions from ${AGENT_NAME}`)
    expect(card).toHaveTextContent(`${AGENT_NAME} needs your input`)
    expect(card.textContent ?? '').not.toContain(AGENT_ID)
  })

  it('thread tail: an agent that is not in the list keeps the id', () => {
    useChatStore.setState({ pendingAsk: makeCard() })
    render(<AskUserQuestionThreadTail agents={[{ id: 'someone-else', name: 'Not This One' }]} />)
    expect(screen.getByTestId('ask-user-question-card')).toHaveTextContent(`${AGENT_ID} needs your input`)
  })

  it('thread tail: an agent whose name is empty keeps the id, never a blank name', () => {
    useChatStore.setState({ pendingAsk: makeCard() })
    render(<AskUserQuestionThreadTail agents={[{ id: AGENT_ID, name: '' }]} />)
    expect(screen.getByTestId('ask-user-question-card')).toHaveTextContent(`${AGENT_ID} needs your input`)
  })

  it('collapsed answer record also uses the name', () => {
    const card = makeCard({
      status: 'answered',
      answers: [
        { header: 'Scope', question: 'Which emails should this goal cover?', selected: ['Only unanswered'], auto_default: false },
      ],
    })
    render(<AskUserQuestionCard card={card} agentName={AGENT_NAME} />)
    const record = screen.getByTestId('ask-user-collapsed')
    expect(record).toHaveTextContent(`${AGENT_NAME}'s questions`)
    expect(record.textContent ?? '').not.toContain(AGENT_ID)
  })
})
