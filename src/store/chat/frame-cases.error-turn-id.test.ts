// Notifications spec §12.2 L11 and S-64: a reply that fails keeps the turn
// the browser already knows, so Debug can show its turn ID. The turn is read
// before the error ends the turn; when the browser knows no turn, the
// message gets none. Driven through the real useChatStore.handleFrame.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useChatStore } from './store'
import { emptySessionState } from './session'
import { useSessionStore } from '@/store/session'
import type { ServerFrame } from '@/lib/ws'
import type { ChatMessage } from './types'

vi.mock('@/lib/telemetry', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/telemetry')>()
  return { ...actual, logDiagnostic: vi.fn() }
})

const SID = 'session-error-turn-id'
const MESSAGE = 'The provider rejected the API key.'

function errorFrame(seq: number): ServerFrame {
  return {
    type: 'error',
    session_id: SID,
    message: MESSAGE,
    payload: { llm_error: { code: 'provider_auth_failed', message: MESSAGE, retryable: false } },
    seq,
  }
}

function seed(activeTurnId: string | null, messages: ChatMessage[] = []) {
  const messagesById = Object.fromEntries(messages.map((m) => [m.id, m]))
  useSessionStore.setState({ activeSessionId: SID })
  useChatStore.setState({
    sessionsById: {
      [SID]: { ...emptySessionState(), isStreaming: true, activeTurnId, messageOrder: messages.map((m) => m.id), messagesById },
    },
    messages: [],
    messagesById: {},
    isStreaming: true,
  })
}

function lastAssistant(): ChatMessage | undefined {
  const b = useChatStore.getState().sessionsById[SID]
  const ids = b.messageOrder.filter((id) => b.messagesById[id]?.role === 'assistant')
  return b.messagesById[ids[ids.length - 1]]
}

const user: ChatMessage = { id: 'user-1', role: 'user', content: 'Hello', timestamp: '2026-12-25T05:00:00Z', status: 'done', isStreaming: false } as ChatMessage

beforeEach(() => {
  seed(null)
})

describe('a failed reply keeps the known turn (S-64)', () => {
  it('a reply that fails before its first word gets the active turn', () => {
    seed('turn-9', [user])
    useChatStore.getState().handleFrame(errorFrame(1))
    const failed = lastAssistant()
    expect(failed?.status).toBe('error')
    expect(failed?.turnId).toBe('turn-9')
    expect(useChatStore.getState().sessionsById[SID].activeTurnId, 'instrument: the error ended the turn').toBeNull()
  })

  it('a streaming reply without a turn gets the active turn when it fails', () => {
    const streaming = { id: 'asst-1', role: 'assistant', content: '', timestamp: '2026-12-25T05:00:01Z', status: 'streaming', isStreaming: true } as ChatMessage
    seed('turn-9', [user, streaming])
    useChatStore.getState().handleFrame(errorFrame(1))
    const failed = lastAssistant()
    expect(failed?.id).toBe('asst-1')
    expect(failed?.status).toBe('error')
    expect(failed?.turnId).toBe('turn-9')
  })

  it('keeps a turn the reply already had', () => {
    const streaming = { id: 'asst-1', role: 'assistant', content: '', timestamp: '2026-12-25T05:00:01Z', status: 'streaming', isStreaming: true, turnId: 'turn-own' } as ChatMessage
    seed('turn-9', [user, streaming])
    useChatStore.getState().handleFrame(errorFrame(1))
    expect(lastAssistant()?.turnId).toBe('turn-own')
  })

  it('gives no turn when the browser knows none', () => {
    seed(null, [user])
    useChatStore.getState().handleFrame(errorFrame(1))
    const failed = lastAssistant()
    expect(failed?.status).toBe('error')
    expect(failed?.turnId).toBeUndefined()
  })
})
