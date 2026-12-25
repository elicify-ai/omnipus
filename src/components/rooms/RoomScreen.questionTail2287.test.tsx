// #2287 (room surface) — a group room's question card names the agent, not its id.

import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { AskUserQuestionCard as AskUserCard } from '@/lib/api/generated/asyncapi-types'

const AGENT_ID = 'agent_01JXQZ7K3M9V2T8R5N4B6C1D0E'

const card: AskUserCard = {
  card_id: 'ask_room_2287',
  session_id: 'room-session',
  agent_id: AGENT_ID,
  status: 'pending',
  created_at: '2026-12-25T01:00:00Z',
  questions: [
    { header: 'Scope', question: 'Which emails?', options: [{ label: 'Only unanswered' }, { label: 'All' }] },
  ],
}

vi.mock('./useRoomView', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./useRoomView')>()),
  useRoomQuestionCards: () => [card],
}))

import { RoomQuestionTail } from './RoomScreen'

describe('RoomQuestionTail — agent name, not id (#2287)', () => {
  it('shows the name the room view resolves for the agent; the id appears nowhere', () => {
    render(<RoomQuestionTail roomId="r1" agentName={(id) => (id === AGENT_ID ? 'Mia Chen' : id)} />)
    const el = screen.getByTestId('ask-user-question-card')
    expect(el).toHaveAttribute('aria-label', 'Questions from Mia Chen')
    expect(el).toHaveTextContent('Mia Chen needs your input')
    expect(el.textContent ?? '').not.toContain(AGENT_ID)
  })

  it('keeps the id when the room view knows no name (it returns the id)', () => {
    render(<RoomQuestionTail roomId="r1" agentName={(id) => id} />)
    expect(screen.getByTestId('ask-user-question-card')).toHaveTextContent(`${AGENT_ID} needs your input`)
  })
})
