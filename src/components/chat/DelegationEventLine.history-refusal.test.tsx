// Oracle: #2059 hands-on round 6 (VA-01c, validator report on fdcc02fb9) — a
// refused delegation reads the same after a reload as it did live:
// "Delegation refused · <the gateway's reason>". Live, the tool result frame
// carries the denial JSON as a bare string. A saved history page carries the
// same JSON wrapped as { error: true, text: "<denial JSON>" } (the exact entry
// below is copied from the validator instance's GET /sessions/{id}/messages
// response for Jim's chat). The reload path here is the real one end to end:
// the REST page goes through the real fetchSessionMessages adapter into a
// store bucket, the real useDelegationEvents hook derives the line from that
// bucket, and the real DelegationEventLine renders it.
import { afterEach, describe, expect, it, vi } from 'vitest'
import * as React from 'react'
import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fetchSessionMessages } from '@/lib/api/sessions'
import { useDelegationEvents } from '@/hooks/useDelegationEvents'
import { useChatStore, makeBucketMessages } from '@/store/chat'
import type { ChatMessage } from '@/store/chat/types'
import { DelegationEventLine } from './DelegationEventLine'
import { entry, page, SID } from '../../../tests/chat-history-paging/fixtures'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))

const REASON = 'delegation to agent "mia" is not permitted in this workspace'
const DENIAL = JSON.stringify({ error: 'delegation_denied', policy: 'trust_set', reason: REASON, target_agent_id: 'mia', tool: 'delegate' })
const EXPECTED = `Delegation refused · ${REASON}`

// The saved entry exactly as the validator's history page returned it.
function savedRefusal() {
  return entry(1, {
    id: 'chatcmpl-tool-8650a6c9a2762ba1',
    type: 'tool_call',
    role: undefined,
    content: undefined,
    agent_id: 'jim',
    turn_id: 'jim-turn-11',
    view_membership: 'chat',
    tool_calls: [{
      id: 'chatcmpl-tool-8650a6c9a2762ba1',
      tool: 'delegate',
      status: 'error',
      duration_ms: 101,
      content_state: 'full',
      parameters: { action: 'run', agent_id: 'mia', label: 'Check the harbour log', task: 'Task title: Check the harbour log.' },
      result: { error: true, text: DENIAL },
    }],
  } as never)
}

/** Seeds the session bucket the chat reads and returns the refused lines the real hook derives from it. */
function refusedLines(messages: ChatMessage[]) {
  act(() => {
    useChatStore.setState((s) => ({
      ...s,
      sessionsById: {
        ...s.sessionsById,
        [SID]: { ...(s.sessionsById?.[SID] ?? {}), ...makeBucketMessages(messages), toolCalls: {}, toolCallOrder: [], toolCallOwnerMessageId: {} },
      },
    }) as never)
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  client.setQueryData(['agents'], [{ id: 'mia', name: 'Mia' }])
  const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  const { result } = renderHook(() => useDelegationEvents(SID), { wrapper })
  return result.current.filter((event) => event.kind === 'refused')
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('#2059 VA-01c — a refused delegation keeps its reason after a reload', () => {
  it('history/reload: the saved { error, text } result still yields the full reason', async () => {
    vi.stubGlobal('fetch', async () => new Response(JSON.stringify(page([savedRefusal()])), { status: 200, headers: { 'Content-Type': 'application/json' } }))
    const history = await fetchSessionMessages(SID)
    expect(history.entries[0]?.tool_calls?.[0]?.result, 'instrument: the adapter kept the saved envelope as the SPA receives it').toEqual({ error: true, text: DENIAL })

    const events = refusedLines(history.entries as ChatMessage[])
    expect(events, 'instrument: the reload path derives exactly one refused line').toHaveLength(1)
    render(<DelegationEventLine event={events[0]} />)
    expect(screen.getByTestId('delegation-event-line').textContent, 'same sentence as live, reason included').toContain(EXPECTED)
  })

  it('live control: the bare denial string yields the same sentence', () => {
    const live = {
      id: 'live-reply',
      role: 'assistant',
      content: '',
      timestamp: '2026-12-04T04:20:09Z',
      status: 'done',
      tool_calls: [{ id: 'call-live', tool: 'delegate', status: 'error', params: { action: 'run', agent_id: 'mia', label: 'Check the harbour log' }, result: DENIAL }],
    } as ChatMessage
    const events = refusedLines([live])
    expect(events).toHaveLength(1)
    render(<DelegationEventLine event={events[0]} />)
    expect(screen.getByTestId('delegation-event-line').textContent).toContain(EXPECTED)
  })
})
