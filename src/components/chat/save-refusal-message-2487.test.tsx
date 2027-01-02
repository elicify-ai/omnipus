// Screen behaviour for a chat whose storage refuses to confirm a save: the
// person reads the agreed sentence in the chat, never the code's own main
// sentence, and an ordinary save failure keeps its existing sentence.
//
// The real chat store and the real message component render the frame.
import { act, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import type { LLMError, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { getMessages, useChatStore, type ChatMessage } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { MessageItem } from './MessageItem'

const SID = 'save-refusal-message-chat'
const REFUSAL =
  "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
const MAIN =
  "This turn finished, but I couldn't save its final state. Recent messages may be missing from your history; check the answer above before repeating anything."

function reset() {
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useChatPreferencesStore.setState({ detailLevel: 'normal' })
    useSessionStore.setState({ activeSessionId: SID, activeAgentId: 'mia' })
  })
}

beforeEach(() => { reset() })
afterEach(() => { reset() })

function receive(frame: ServerFrame) {
  act(() => { useChatStore.getState().handleFrame(frame) })
}

function renderWithQuery(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

function errorMessage(): ChatMessage {
  const messages = getMessages(useChatStore.getState().sessionsById[SID]!)
  const found = messages.find((m) => m.status === 'error')
  if (!found) throw new Error('no error message in the chat store')
  return found
}

describe('refused chat save message on screen', () => {
  it('shows the agreed refusal sentence for the refused-confirmation frame', () => {
    const llm: LLMError = {
      code: 'transcript_save_failed',
      message: REFUSAL,
      retryable: false,
      message_assembled: true,
    }
    receive({ type: 'error', session_id: SID, message: REFUSAL, payload: { llm_error: llm } })
    const message = errorMessage()
    renderWithQuery(<MessageItem message={message} />)
    expect(screen.queryByText(REFUSAL, { exact: true }), 'the agreed sentence is shown').not.toBeNull()
    expect(screen.queryByText(MAIN, { exact: true }), 'the main sentence of the code is not shown').toBeNull()
  })

  it('guard: an ordinary transcript save failure keeps its existing sentence', () => {
    const llm: LLMError = {
      code: 'transcript_save_failed',
      message: MAIN,
      retryable: false,
    }
    receive({ type: 'error', session_id: SID, message: MAIN, payload: { llm_error: llm } })
    const message = errorMessage()
    renderWithQuery(<MessageItem message={message} />)
    expect(screen.queryByText(MAIN, { exact: true }), 'the ordinary save failure keeps its sentence').not.toBeNull()
    expect(screen.queryByText(REFUSAL, { exact: true }), 'the refusal sentence is not shown').toBeNull()
  })
})
