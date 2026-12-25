// Oracle: notifications spec §11.2, row `ContextWindowNoticeFrame` (line
// type info, min level normal while happening, verbose after), and §11.1:
// every system line is drawn by SystemLine with its hidden type prefix; the
// chat-shortened notice reports what happened and shows no progress (#1604,
// 25 Dec 2026). The notice was never announced, and still is not. Checked
// on both rendering paths: the live AssistantUI row (SystemMessage) and the
// history/reload row (VirtualSystemMessageRow).
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { ChatMessage } from '@/store/chat/types'

const NOTICE_ID = 'context-notice-line-entry'
const NOTICE = 'Context window exceeded. Compressing history and retrying...'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: NOTICE_ID, role: 'system', status: { type: 'complete' }, content: [{ type: 'text', text: NOTICE }] }),
}))

function notice(): ChatMessage {
  return {
    id: NOTICE_ID,
    session_id: 'context-notice-line-session',
    role: 'system',
    type: 'context_window_notice',
    content: NOTICE,
    timestamp: '2026-12-25T04:00:00Z',
    status: 'done',
    agentId: 'mia',
    turnId: 'context-notice-line-turn',
    contextWindowNotice: { kind: 'mid_turn', message: NOTICE },
  } as ChatMessage
}

function expectNoticeLine() {
  const line = screen.getByTestId('system-line')
  expect(line).toHaveAttribute('data-line-type', 'info')
  expect(line, 'the notice shows no progress').not.toHaveAttribute('data-in-progress')
  expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'Info')
  expect(within(line).getByText(NOTICE, { exact: true })).toBeInTheDocument()
  expect(within(line).getByText('Info:', { exact: true }), 'hidden type prefix').toHaveClass('sr-only')
  const root = screen.getByTestId('system-line-root')
  expect(root.querySelector('[role="status"], [role="alert"], [aria-live]'), 'the notice is not announced').toBeNull()
  expect(screen.queryByText(NOTICE, { exact: true })?.closest('.rounded-full'), 'no grey pill').toBeNull()
  expect(root.closest('[data-chat-column]'), 'the line sits in the chat column').not.toBeNull()
}

afterEach(() => {
  cleanup()
})

describe('the chat-shortened notice is a system line (§11.2)', () => {
  it('history/reload row', async () => {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    render(<VirtualSystemMessageRow message={notice()} />)
    expectNoticeLine()
    const row = screen.getByTestId('system-line-root').closest('[data-message-role="system"]')
    expect(row).toHaveAttribute('data-message-id', NOTICE_ID)
  })

  it('live row', async () => {
    const { useChatStore } = await import('@/store/chat')
    useChatStore.setState({ messagesById: { [NOTICE_ID]: notice() } } as never)
    const { SystemMessage } = await import('./SystemMessageRows')
    render(<SystemMessage />)
    expectNoticeLine()
  })

  it('CONTROL: an ordinary system message with the same words is not the notice line', async () => {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    const ordinary = { id: 'ordinary-copy', role: 'system', content: NOTICE, timestamp: '2026-12-25T04:00:00Z', status: 'done' } as ChatMessage
    render(<VirtualSystemMessageRow message={ordinary} />)
    expect(screen.getByText(NOTICE, { exact: true })).toBeInTheDocument()
    expect(screen.getByTestId('system-line'), 'the record, not the words, makes the notice').not.toHaveAttribute('data-line-id', 'context:ordinary-copy')
  })
})
