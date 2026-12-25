// Oracle: notifications spec §11.1 (every system line is drawn by SystemLine
// with its hidden type prefix) and the #1604 build answer of 25 Dec 2026 on
// ordinary system rows ("Started a new chat.", the command list): a muted
// info sign, muted text, no action, announced as before (never), no grey
// pill, live and after reload; a long text is kept whole.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { ChatMessage } from '@/store/chat/types'

const BANNER_ID = 'banner-line-entry'
const STARTED = 'Started a new chat.'
const HELP = '**Omnipus commands:**\n- `/clear` — Clear the chat\n- `/model` — Pick a model\n\n**Tips:**\n- Press **Enter** to send, **Shift+Enter** for newline'

let liveText = STARTED

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: BANNER_ID, role: 'system', status: { type: 'complete' }, content: [{ type: 'text', text: liveText }] }),
}))

function banner(content: string): ChatMessage {
  return { id: BANNER_ID, session_id: 'banner-line-session', role: 'system', content, timestamp: '2026-12-25T04:40:00Z', status: 'done' } as ChatMessage
}

async function renderRow(path: 'history' | 'live', content: string) {
  if (path === 'history') {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    render(<VirtualSystemMessageRow message={banner(content)} />)
    return
  }
  liveText = content
  const { useChatStore } = await import('@/store/chat')
  useChatStore.setState({ messagesById: { [BANNER_ID]: banner(content) } } as never)
  const { SystemMessage } = await import('./SystemMessageRows')
  render(<SystemMessage />)
}

afterEach(() => {
  cleanup()
  liveText = STARTED
})

describe.each(['history', 'live'] as const)('an ordinary system row is a grey info line (%s)', (path) => {
  it('muted info sign and text, hidden prefix, no action, not announced, no pill', async () => {
    await renderRow(path, STARTED)
    const line = screen.getByTestId('system-line')
    expect(line).toHaveAttribute('data-line-type', 'info')
    expect(line).not.toHaveAttribute('data-in-progress')
    expect(line).toHaveClass('text-[var(--color-muted)]')
    expect(line.querySelector('[data-phosphor-icon]')).toHaveAttribute('data-phosphor-icon', 'Info')
    expect(within(line).getByText(STARTED, { exact: true })).toBeInTheDocument()
    expect(within(line).getByText('Info:', { exact: true })).toHaveClass('sr-only')
    expect(within(line).queryByRole('button'), 'no action').toBeNull()
    const root = screen.getByTestId('system-line-root')
    expect(root.querySelector('[role="status"], [role="alert"], [aria-live]'), 'not announced').toBeNull()
    expect(document.querySelector('.rounded-full'), 'no grey pill').toBeNull()
    expect(root.closest('[data-chat-column]'), 'in the chat column').not.toBeNull()
  })

  it('a long command list is kept whole, never cut', async () => {
    await renderRow(path, HELP)
    const line = screen.getByTestId('system-line')
    const text = line.querySelector('span:not(.sr-only)')
    expect(text?.textContent).toBe(HELP)
    expect(text).not.toHaveClass('truncate')
  })

  it('the command list keeps its line breaks on screen', async () => {
    await renderRow(path, HELP)
    const text = screen.getByTestId('system-line').querySelector('span:not(.sr-only)') as HTMLElement
    expect(text.textContent).toContain('\n')
    // jsdom applies no Tailwind styles, so the drawn-break rule is read from the class.
    expect(text.className, 'line breaks are drawn, not collapsed').toMatch(/(^|\s)whitespace-(pre-line|pre-wrap)(\s|$)/)
  })
})

describe('saved row marks', () => {
  it('the saved row carries its data-message marks', async () => {
    await renderRow('history', STARTED)
    const row = screen.getByTestId('system-line-root').closest('[data-message-role="system"]')
    expect(row).toHaveAttribute('data-message-id', BANNER_ID)
  })
})
