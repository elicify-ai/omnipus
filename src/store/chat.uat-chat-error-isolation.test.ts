import { act } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ErrorFrame, SubagentStateFrame } from '@/lib/api/generated/asyncapi-types'
import type { WsConnection } from '@/lib/ws'
import { getMessages, useChatStore } from './chat'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { entry, expectValidPage, page, pos } from '../../tests/chat-history-paging/fixtures'
import { reopenFixtureHistory } from '../../tests/chat-history-paging/reopen-fixture-history'

// U5-R1: per-chat errors never become an app-wide connection problem.
// Real stores, send/steer, navigation, routing and foreground synchronization.
// Socket plus declared raw HTTP for D9 reopen are process-edge fixtures.
// Live refusal remains frame-driven; synthetic saved pages prove the client
// read/restore path, not backend durable writes or terminal-status shortcuts.
// The untagged refusal below matches today's gateway shape; the late TAGGED
// cases test frontend isolation, not the separately needed backend correlation.
const HELPER = 'uat-error-helper'
const PARENT = 'uat-error-parent'
const REFUSAL = 'this agent is a worker and cannot be a chat target — workers are invoked via delegation'
const sender = { send: vi.fn<WsConnection['send']>() }

function reset() {
  act(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  })
}
beforeEach(() => {
  reset()
  sender.send.mockReset().mockReturnValue(true)
  act(() => {
    useConnectionStore.getState().setConnection(sender as unknown as WsConnection)
    useConnectionStore.getState().setConnected(true)
    useSessionStore.getState().setActiveSession(HELPER, 'worker')
  })
})
afterEach(() => { reset(); vi.unstubAllGlobals() })

function streamAndSteerHelper() {
  act(() => {
    useChatStore.getState().sendMessage('Report progress', { clientMessageId: 'uat-helper-first' })
    useChatStore.getState().handleFrame({ type: 'token', session_id: HELPER, content: 'Original progress' })
    useChatStore.getState().sendMessage('Focus on the next step', { clientMessageId: 'uat-helper-steer' })
  })
  expect(getMessages(useChatStore.getState().sessionsById[HELPER]).filter((message) => message.content === 'Original progress').map((message) => message.closedBySteer)).toStrictEqual([true])
  expect(sender.send.mock.calls.map(([frame]) => frame.type)).toStrictEqual(['message', 'message'])
}

// Q21 A: a TAGGED (message-scoped) uncoded refusal is the centred system Error notice; an
// UNTAGGED error frame is not message-scoped and keeps its assistant error row.
function assertLocalRefusal(released = false, role: 'system' | 'assistant' = 'system') {
  const messages = getMessages(useChatStore.getState().sessionsById[HELPER])
  expect(messages.filter((message) => message.status === 'error').map(({ content, role }) => ({ content, role }))).toStrictEqual([{ content: REFUSAL, role }])
  if (released) {
    expect(messages.filter((message) => message.content === 'Original progress'),
      'D9: the old closed body is released, not retained in every inactive bucket').toStrictEqual([])
  } else {
    expect(messages.filter((message) => message.content === 'Original progress').map((message) => message.closedBySteer)).toStrictEqual([true])
  }
  expect(useConnectionStore.getState().isConnected).toBe(true)
  expect(useConnectionStore.getState().connectionError, 'U5: a chat refusal is not a lost connection').toBeNull()
}

describe('U5 — routed chat errors stay with their originating transcript', () => {
  it('an actual untagged worker refusal after a real mid-turn send does not leak into parent or new chats', async () => {
    streamAndSteerHelper()
    act(() => useChatStore.getState().handleFrame({ type: 'error', message: REFUSAL }))
    assertLocalRefusal(false, 'assistant')
    const pending = structuredClone(getMessages(useChatStore.getState().sessionsById[HELPER]).filter(message => message.role === 'user'))
    expect(pending.map(message => message.content), 'instrument: both unacknowledged original inputs still belong to the helper').toStrictEqual(['Report progress', 'Focus on the next step'])
    act(() => useSessionStore.getState().setActiveSession(PARENT, 'jim'))
    expect(useChatStore.getState().messages).toStrictEqual([])
    expect(useConnectionStore.getState().connectionError).toBeNull()
    act(() => useSessionStore.getState().startNewSession())
    expect(useChatStore.getState().messages).toStrictEqual([])
    expect(useChatStore.getState().isStreaming).toBe(false)
    expect(getMessages(useChatStore.getState().sessionsById[HELPER]),
      'D9: release closed bodies but preserve the original pending inputs exactly').toStrictEqual(pending)
    expect(useChatStore.getState().sessionsById[HELPER].history.readerPositions).toStrictEqual([])
    expect(useChatStore.getState().sessionsById[HELPER].history.tailEntries).toStrictEqual([])
    expect(useConnectionStore.getState().connectionError).toBeNull()

    // Independent declared archive data, not a clone of a supposedly durable
    // in-memory transcript. Exercise actual HTTP validation/adapter/reopen.
    const saved = page([
      entry(1, { id: 'saved-helper-first', role: 'user', content: 'Report progress', client_message_id: 'uat-helper-first' }),
      entry(2, { id: 'saved-helper-progress', role: 'assistant', content: 'Original progress', status: 'ok' }),
      entry(3, { id: 'saved-helper-steer', role: 'user', content: 'Focus on the next step', client_message_id: 'uat-helper-steer' }),
      entry(4, { id: 'saved-helper-refusal', role: 'assistant', content: REFUSAL, status: 'error' }),
    ], { sessionId: HELPER })
    expectValidPage(saved, [pos(1), pos(2), pos(3), pos(4)], 4)
    const sentBeforeRead = structuredClone(sender.send.mock.calls)
    act(() => useSessionStore.getState().setActiveSession(HELPER, 'worker'))
    let reads!: string[]
    await act(async () => { reads = await reopenFixtureHistory(useChatStore, HELPER, saved) })
    expect(reads).toStrictEqual([`GET /api/v1/sessions/${HELPER}/messages?limit=40&min_rows=20`])
    expect(getMessages(useChatStore.getState().sessionsById[HELPER]).map(({ content, role, status }) => ({ content, role, status }))).toStrictEqual([
      { content: 'Report progress', role: 'user', status: 'done' },
      { content: 'Original progress', role: 'assistant', status: 'done' },
      { content: 'Focus on the next step', role: 'user', status: 'done' },
      { content: REFUSAL, role: 'assistant', status: 'error' },
    ])
    expect(useChatStore.getState().sessionsById[HELPER].history.readerPositions).toStrictEqual([pos(1), pos(2), pos(3), pos(4)])
    expect(sender.send.mock.calls, 'history reopen is not a resend').toStrictEqual(sentBeforeRead)
    expect(useConnectionStore.getState().connectionError).toBeNull()
  })

  it.each(['streaming parent', 'new chat'] as const)('a delayed tagged helper refusal cannot change an already-open %s', (destination) => {
    streamAndSteerHelper()
    act(() => {
      if (destination === 'new chat') useSessionStore.getState().startNewSession()
      else {
        useSessionStore.getState().setActiveSession(PARENT, 'jim')
        useChatStore.getState().sendMessage('Keep working', { clientMessageId: 'uat-parent-user' })
        useChatStore.getState().handleFrame({ type: 'token', session_id: PARENT, content: 'Parent is working' })
      }
    })
    const foreground = structuredClone(useChatStore.getState().messages)
    const wasStreaming = useChatStore.getState().isStreaming
    const parent = structuredClone(useChatStore.getState().sessionsById[PARENT])
    const frame: ErrorFrame = { type: 'error', session_id: HELPER, client_message_id: 'uat-helper-steer', message: REFUSAL }
    act(() => useChatStore.getState().handleFrame(frame))
    assertLocalRefusal(true)
    expect(useChatStore.getState().messages).toStrictEqual(foreground)
    expect(useChatStore.getState().isStreaming).toBe(wasStreaming)
    expect(useChatStore.getState().sessionsById[PARENT]).toStrictEqual(parent)
    expect(useSessionStore.getState().activeSessionId).toBe(destination === 'new chat' ? null : PARENT)
  })

  it('preserves an unrouteable global protocol error instead of silently discarding it', () => {
    act(() => {
      useSessionStore.getState().startNewSession()
      useChatStore.getState().handleFrame({ type: 'error', message: 'Unsupported protocol version' })
    })
    expect(useConnectionStore.getState().connectionError).toBe('Unsupported protocol version')
    expect(useChatStore.getState().messages).toStrictEqual([])
  })

  it('still shows a global routing-protocol failure when a required session ID is missing', () => {
    streamAndSteerHelper()
    const saved = structuredClone(useChatStore.getState().sessionsById[HELPER])
    // Deliberately malformed server input, not a legal new wire type.
    const frame = { type: 'subagent_state', span_id: 'broken', state: 'stopped', created_at: '2026-10-06T00:00:00Z' } as SubagentStateFrame
    act(() => useChatStore.getState().handleFrame(frame))
    expect(useConnectionStore.getState().connectionError).toBe('internal: server frame missing session_id — please reload')
    expect(useChatStore.getState().sessionsById[HELPER]).toStrictEqual(saved)
  })
})
