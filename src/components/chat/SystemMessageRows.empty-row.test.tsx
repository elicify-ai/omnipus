// Notifications spec §11.1: a system line has a sign, a hidden type prefix
// and a sentence. A plain record with no sentence must not draw a line (#1604).
import { cleanup, render, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { SystemMessage, VirtualSystemMessageRow } from './SystemMessageRows'

const ROW_ID = 'empty-system-row'
const SENTENCE = 'The scheduled run finished.'
const liveInput = vi.hoisted(() => ({ text: '' }))

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: ROW_ID, role: 'system', status: { type: 'complete' }, content: [{ type: 'text', text: liveInput.text }] }),
}))

const originalMessages = useChatStore.getState().messagesById

afterEach(() => {
  cleanup()
  useChatStore.setState({ messagesById: originalMessages })
  liveInput.text = ''
})

function renderRow(path: 'live' | 'history', content: string, status: 'done' | 'error' = 'done') {
  const message: ChatMessage = { id: ROW_ID, role: 'system', content, status, timestamp: '2026-12-29T00:00:00Z' }
  if (path === 'history') return render(<VirtualSystemMessageRow message={message} />).container
  liveInput.text = content
  useChatStore.setState({ messagesById: { [ROW_ID]: message } })
  return render(<SystemMessage />).container
}

describe.each(['live', 'history'] as const)('%s plain system rows', (path) => {
  it.each([
    { kind: 'empty', text: '' },
    { kind: 'whitespace-only', text: ' \t\n  ' },
  ])('renders no DOM nodes for $kind text', ({ text }) => {
    const container = renderRow(path, text)
    expect(container, 'no outer row, information sign, or text should render').toBeEmptyDOMElement()
  })

  it('draws the information sign, hidden prefix, and exact sentence when text is present', () => {
    const container = renderRow(path, SENTENCE)
    const line = within(container).getByTestId('system-line')
    expect(line).toHaveAttribute('data-line-type', 'info')
    expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'Info')
    expect(within(line).getByText('Info:', { exact: true })).toHaveClass('sr-only')
    expect(within(line).getByText(SENTENCE, { exact: true }).textContent).toBe(SENTENCE)
  })

  // Characterization control: the empty-plain-row repair does not hide a failure.
  it('keeps the existing failed-reply sign and hidden prefix for an empty error', () => {
    const container = renderRow(path, '', 'error')
    const line = within(container).getByTestId('failed-reply-line')
    expect(line).toHaveAttribute('data-line-type', 'error')
    expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'XCircle')
    expect(within(line).getByText('Error:', { exact: true })).toHaveClass('sr-only')
    expect(line.textContent?.trim(), 'no new error sentence is invented').toBe('Error:')
  })
})
