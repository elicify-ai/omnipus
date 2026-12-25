// Oracle: notifications spec §11.2, row "Browser handover notice, goal
// acknowledgement, clear-context divider" (line type info, no progress,
// min level normal, no action), and §11.1: every system line is drawn by
// SystemLine with its hidden type prefix (#1604, 25 Dec 2026). The rows keep
// their sentences and their test ids; none was announced, and none is now.
// Checked on both rendering paths: the live AssistantUI row (SystemMessage)
// and the history/reload row (VirtualSystemMessageRow).
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { ChatMessage } from '@/store/chat/types'
import { CLEAR_MARKER_TEXT } from '@/lib/clearMarker'

const liveId = vi.hoisted(() => ({ current: '' }))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: liveId.current, role: 'system', status: { type: 'complete' }, content: [] }),
}))

const HANDOVER = 'The agent handed the browser over to you.'
const GOAL_ACK = 'Goal set. Working out what done looks like.'

const handover = { id: 'browser-handover-notes-1', role: 'system', status: 'done', content: HANDOVER, timestamp: '2026-12-25T04:00:00Z', browserHandoverNoticeId: 'browser-handover-notes-1' } as ChatMessage
const goalAck = { id: 'goal-ack-notes-1', role: 'system', status: 'done', content: GOAL_ACK, timestamp: '2026-12-25T04:00:01Z', goalAckGoalId: 'goal_notes_1' } as ChatMessage
const clearMarker = { id: 'clear-notes-1', role: 'system', status: 'done', content: CLEAR_MARKER_TEXT, timestamp: '2026-12-25T04:00:02Z' } as ChatMessage

function expectGreyInfoLine(line: HTMLElement, text: string) {
  expect(line).toHaveAttribute('data-line-type', 'info')
  expect(line).not.toHaveAttribute('data-in-progress')
  expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'Info')
  expect(within(line).getByText('Info:', { exact: true }), 'hidden type prefix').toHaveClass('sr-only')
  expect(within(line).getByText(text, { exact: true })).toBeInTheDocument()
  expect(within(line).queryByRole('button'), 'no action on a small note').toBeNull()
  const root = line.closest('[data-testid="system-line-root"]')!
  expect(root.querySelector('[role="status"], [role="alert"], [aria-live]'), 'not announced').toBeNull()
  expect(root.closest('[data-chat-column]'), 'in the chat column').not.toBeNull()
  expect(root.querySelector('.rounded-full'), 'no grey pill').toBeNull()
}

async function renderRow(message: ChatMessage, path: 'live' | 'history') {
  if (path === 'history') {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    return render(<VirtualSystemMessageRow message={message} />)
  }
  const { useChatStore } = await import('@/store/chat')
  useChatStore.setState({ messagesById: { [message.id]: message } } as never)
  liveId.current = message.id
  const { SystemMessage } = await import('./SystemMessageRows')
  return render(<SystemMessage />)
}

afterEach(() => {
  cleanup()
})

describe.each(['history', 'live'] as const)('small notes are system lines (§11.2), %s row', (path) => {
  it('browser handover notice: its test id sits on exactly the sentence', async () => {
    await renderRow(handover, path)
    const text = screen.getByTestId('browser-handover-notice')
    expect(text.textContent).toBe(HANDOVER)
    expectGreyInfoLine(text.closest<HTMLElement>('[data-line-type]')!, HANDOVER)
  })

  it('goal acknowledgement: its test id sits on exactly the sentence', async () => {
    await renderRow(goalAck, path)
    const text = screen.getByTestId('goal-ack-line')
    expect(text.textContent).toBe(GOAL_ACK)
    expectGreyInfoLine(text.closest<HTMLElement>('[data-line-type]')!, GOAL_ACK)
  })

  it('clear-context marker: the line keeps its test id and the row its message marks', async () => {
    await renderRow(clearMarker, path)
    const line = screen.getByTestId('clear-context-divider')
    expectGreyInfoLine(line, CLEAR_MARKER_TEXT)
    const row = line.closest('[data-message-role="system"]')
    expect(row, 'the marker row is marked on both paths').not.toBeNull()
    expect(row).toHaveAttribute('data-message-id', clearMarker.id)
  })
})
