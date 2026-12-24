// Oracle: #2059 (visual audit F07), review round 1 — the provider-fallback
// note is a chat notice, so it sits in the composer's centred column
// (ChatColumn: mx-auto, w-full, max-w-3xl), not the wider message column
// (max-w-4xl). Its text keeps the composer card's 16 px edge: the column's
// inset is applied exactly once between the column edge and the note text,
// never twice. Checked on both real rendering paths: the live AssistantUI row
// (SystemMessage) and the history/reload row (VirtualSystemMessageRow).
// jsdom has no layout, so the oracle is the class contract the browser lays
// out from (ChatColumn is the one place that width rule lives).
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { act, cleanup, render, screen } from '@testing-library/react'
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

// Notifications spec §12.2 row L8 (D75 b): once the reply
// has ended the backup-model note hides at Normal, so these checks of the
// note itself run at Verbose.
beforeEach(() => {
  useChatPreferencesStore.setState({ detailLevel: 'verbose' })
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

// Notifications spec §12.2 row L8 (D75 b; S-66): the backup-model
// note shows at Normal only while its own reply runs. After that it is hidden
// at Normal but stays saved, so raising the level shows it again.
describe('the backup-model note by detail level (notifications spec §12.2 row L8)', () => {
  const SID = 'fallback-note-session'
  const TURN = 'fallback-note-turn'

  async function seedSavedNote() {
    const { useChatStore } = await import('@/store/chat')
    const { useSessionStore } = await import('@/store/session')
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'mia' })
    const saved = { ...note(), session_id: SID, status: 'done', turnId: TURN } as ChatMessage
    useChatStore.getState().setMessages([saved])
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    return { useChatStore, saved }
  }

  const started = (turnId: string) => ({
    type: 'turn_started' as const, session_id: SID,
    active_turn: { turn_id: turnId, agent_id: 'mia', started_at: '2026-12-03T05:00:00Z' },
  })

  it('visible at Normal while its reply runs, gone at Normal when it ends, back at Verbose', async () => {
    const { useChatStore } = await seedSavedNote()
    useChatStore.getState().handleFrame(started(TURN))
    const { SystemMessage } = await import('./SystemMessageRows')
    render(<SystemMessage />)
    expect(screen.getByTestId('provider-fallback-note')).toHaveTextContent(NOTE)

    act(() => useChatStore.getState().handleFrame({ type: 'done', session_id: SID, turn_id: TURN }))
    expect(screen.queryByTestId('provider-fallback-note')).toBeNull()

    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    expect(screen.getByTestId('provider-fallback-note')).toHaveTextContent(NOTE)
  })

  it('after a reload (saved row, no reply running): hidden at Normal, shown at Verbose', async () => {
    const { saved } = await seedSavedNote()
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    render(<VirtualSystemMessageRow message={saved} />)
    expect(screen.queryByTestId('provider-fallback-note')).toBeNull()

    act(() => useChatPreferencesStore.setState({ detailLevel: 'verbose' }))
    expect(screen.getByTestId('provider-fallback-note')).toHaveTextContent(NOTE)
  })

  it('an earlier reply’s note stays hidden at Normal while a later reply runs', async () => {
    const { useChatStore, saved } = await seedSavedNote()
    useChatStore.getState().handleFrame(started('fallback-note-later-turn'))
    expect(useChatStore.getState().isStreaming, 'instrument: a later reply is running').toBe(true)
    const { VirtualSystemMessageRow } = await import('./SystemMessageRows')
    render(<VirtualSystemMessageRow message={saved} />)
    expect(screen.queryByTestId('provider-fallback-note')).toBeNull()
  })
})
