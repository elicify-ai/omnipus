// Oracle: #2059 (visual audit F07), review round 1 — the provider-fallback
// note is a chat notice, so it sits in the composer's centred column
// (ChatColumn: mx-auto, w-full, max-w-3xl), not the wider message column
// (max-w-4xl). Its text keeps the composer card's 16 px edge: the column's
// inset is applied exactly once between the column edge and the note text,
// never twice. Checked on both real rendering paths: the live AssistantUI row
// (SystemMessage) and the history/reload row (VirtualSystemMessageRow).
// jsdom has no layout, so the oracle is the class contract the browser lays
// out from (ChatColumn is the one place that width rule lives).
import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import type { ChatMessage } from '@/store/chat/types'

const NOTE_ID = 'fallback-note-column'
const NOTE = 'Answered by the Fallback model (deepseek/deepseek-v4.1-flash) because the chosen model was not available.'

vi.mock('@assistant-ui/react', async () => (await import('@/test/assistantUiMock')).createAssistantUiMock({
  useMessage: () => ({ id: NOTE_ID, role: 'system', status: { type: 'complete' }, content: [] }),
}))

const INSET = 'px-[var(--space-3)]'

function note(): ChatMessage {
  return {
    id: NOTE_ID,
    role: 'system',
    content: NOTE,
    timestamp: '2026-12-03T05:00:00Z',
    providerFallbackNote: { message: NOTE, pickNewModelHint: false },
  } as ChatMessage
}

function expectInComposerColumn(row: HTMLElement) {
  const column = row.closest<HTMLElement>('[data-chat-column]')
  expect(column, 'the note sits in the chat column, not the message column').not.toBeNull()
  expect(column!.className.split(/\s+/)).toEqual(expect.arrayContaining(['mx-auto', 'w-full', 'max-w-3xl']))
  let insets = 0
  for (let el: HTMLElement | null = row; el; el = el.parentElement) {
    if (el.className.split(/\s+/).includes(INSET)) insets++
    if (el === column) break
  }
  expect(insets, 'the 16 px text inset is applied once, so the text lines up with the composer card').toBe(1)
}

afterEach(() => {
  cleanup()
})

describe('#2059 — the provider-fallback note sits in the composer column', () => {
  it('history/reload row', async () => {
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    render(<VirtualSystemMessageRow message={note()} />)
    expectInComposerColumn(screen.getByTestId('provider-fallback-note'))
  })

  it('live row', async () => {
    const { useChatStore } = await import('@/store/chat')
    useChatStore.setState({ messagesById: { [NOTE_ID]: note() } } as never)
    const { SystemMessage } = await import('./SystemMessageRows')
    render(<SystemMessage />)
    expectInComposerColumn(screen.getByTestId('provider-fallback-note'))
  })
})
