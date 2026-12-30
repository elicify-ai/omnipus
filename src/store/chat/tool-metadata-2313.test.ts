// #2313 F5/F6: descriptions and actual start times belong to the individual
// call, not the tool name or reply. Display metadata never changes tool args.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerFrame, ToolCallResultFrame, ToolCallStartFrame } from '@/lib/api/generated/asyncapi-types'
import type { Message, ToolCall } from '@/lib/api/generated/openapi-types'
import { queryClient } from '@/lib/queryClient'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { entry, expectValidFrame, expectValidPage, page, pos, session, SID } from '../../../tests/chat-history-paging/fixtures'
import { resetRealStores } from '../../../tests/l1-room-ui/harness'
import { __resetFinishedTurnIdsForTests } from './frames'
import { abortHistoryReads } from './history'
import { useChatStore } from './store'

const TOOL = 'bash'
const LIVE_OWNER = 'metadata-live-reply'
const SAVED_OWNER = 'metadata-saved-reply'
const TURN = 'metadata-live-turn'
const READ_SIZE = { limit: 20, min_rows: 1 }

const first = {
  id: 'metadata-first',
  params: { command: 'echo one', description: 'Original description for one' },
  metadata: { started_at: '2026-12-29T08:00:00.100Z', activity_description: 'Display action one' },
  duration_ms: 40,
  result: { text: 'one' },
}
const second = {
  id: 'metadata-second',
  params: { command: 'echo two', description: 'Original description for two' },
  metadata: { started_at: '2026-12-29T08:00:00.120Z', activity_description: 'Display action two' },
  duration_ms: 60,
  result: { text: 'two' },
}
const calls = [first, second]

beforeEach(() => {
  resetRealStores()
  __resetFinishedTurnIdsForTests()
  useSessionStore.getState().setActiveSession(SID, 'mia')
  queryClient.setQueryData(['sessions'], [session()])
})

afterEach(() => {
  abortHistoryReads(SID)
  __resetFinishedTurnIdsForTests()
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  queryClient.clear()
  vi.unstubAllGlobals()
})

function bucket() {
  return useChatStore.getState().sessionsById[SID]
}

function deliver(frame: ServerFrame) {
  expectValidFrame(frame)
  useChatStore.getState().handleFrame(frame)
}

function savedReply(toolCalls: ToolCall[]): Message {
  return entry(1, { id: SAVED_OWNER, role: 'assistant', content: '', type: 'tool_call', tool_calls: toolCalls })
}

async function loadSavedReply(toolCalls: ToolCall[]) {
  const history = page([savedReply(toolCalls)], { rows: toolCalls.length, info: READ_SIZE })
  expectValidPage(history, [pos(1)], toolCalls.length)
  const fetchHistory = vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(input instanceof Request ? input.url : String(input), 'http://localhost')
    expect(url.pathname, 'instrument: read from the REST history endpoint').toBe(`/api/v1/sessions/${SID}/messages`)
    return new Response(JSON.stringify(history), { headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchHistory)
  await useChatStore.getState().loadLatestHistory(SID, READ_SIZE)
  expect(fetchHistory, 'instrument: one REST history read').toHaveBeenCalledTimes(1)
  expect(bucket()?.history.historyLoaded, 'instrument: the saved history page committed').toBe(true)
  expect(bucket()?.messageOrder, 'instrument: the saved owner is present once').toStrictEqual([SAVED_OWNER])
}

function settled(call: (typeof calls)[number]) {
  return {
    id: call.id, tool: TOOL, params: call.params,
    status: 'success', duration_ms: call.duration_ms, result: call.result, ...call.metadata,
  }
}

function expectNoMetadata(call: unknown) {
  expect(call, 'no actual start time is invented').not.toHaveProperty('started_at')
  expect(call, 'no display description is invented').not.toHaveProperty('activity_description')
}

describe('#2313 per-occurrence tool metadata in the chat store', () => {
  it('keeps each start and description through reverse-order results and final reply settlement', () => {
    deliver({ type: 'token', session_id: SID, agent_id: 'mia', turn_id: TURN, message_id: LIVE_OWNER, content: 'Checking.' })
    for (const call of calls) {
      const start: ToolCallStartFrame = {
        type: 'tool_call_start', session_id: SID, agent_id: 'mia', call_id: call.id, tool: TOOL,
        params: { ...call.params }, ...call.metadata,
      }
      deliver(start)
    }
    for (const call of calls) {
      expect(bucket()?.toolCalls[call.id], `running occurrence ${call.id}`).toMatchObject({
        id: call.id, tool: TOOL, params: call.params, status: 'running', ...call.metadata,
      })
      expect(bucket()?.toolCalls[call.id]?.params, `running args for ${call.id}`).toStrictEqual(call.params)
    }
    for (const call of [second, first]) {
      const result: ToolCallResultFrame = {
        type: 'tool_call_result', session_id: SID, agent_id: 'mia', call_id: call.id, tool: TOOL,
        status: 'success', result: call.result, duration_ms: call.duration_ms,
        // The older-shaped result for the first call must not erase its start metadata.
        ...(call === second ? call.metadata : {}),
      }
      deliver(result)
    }
    deliver({ type: 'done', session_id: SID, turn_id: TURN })
    expect(bucket()?.toolCallOrder, 'settled calls no longer occupy the live queue').toStrictEqual([])
    const owned = bucket()?.messagesById[LIVE_OWNER]?.tool_calls
    expect(owned, 'both calls keep their own metadata in original invocation order').toMatchObject(calls.map(settled))
    expect(owned?.map(call => call.params), 'settled args have no display metadata added').toStrictEqual(calls.map(call => call.params))
  })

  it('applies a reconnect result with no matching start frame to its saved owner only', async () => {
    await loadSavedReply(calls.map(call => ({
      id: call.id, tool: TOOL, status: 'running', content_state: 'full', parameters: { ...call.params },
    })))
    expect(bucket()?.toolCallOrder, 'instrument: no live start is queued').toStrictEqual([])
    const owned = () => bucket()?.messagesById[SAVED_OWNER]?.tool_calls
    expect(owned()?.map(call => call.status), 'instrument: only saved running calls are present').toStrictEqual(['running', 'running'])

    const result: ToolCallResultFrame = {
      type: 'tool_call_result', session_id: SID, agent_id: 'mia', call_id: second.id, tool: TOOL,
      status: 'success', result: second.result, duration_ms: second.duration_ms, ...second.metadata,
    }
    deliver(result)

    expect(bucket()?.messageOrder, 'no duplicate owner or unmatched-result row').toStrictEqual([SAVED_OWNER])
    expect(bucket()?.toolCallOrder, 'no synthetic start is queued').toStrictEqual([])
    expect(owned(), 'only the matching saved occurrence settles').toMatchObject([
      { id: first.id, tool: TOOL, status: 'running' }, settled(second),
    ])
    expectNoMetadata(owned()?.[0])
    expect(owned()?.map(call => call.params), 'result-only reconciliation keeps genuine args').toStrictEqual(calls.map(call => call.params))
  })

  it('loads each saved REST occurrence with its exact start, description, duration and args', async () => {
    await loadSavedReply(calls.map(call => ({
      id: call.id, tool: TOOL, status: 'success', content_state: 'full', parameters: { ...call.params },
      result: call.result, duration_ms: call.duration_ms, ...call.metadata,
    })))
    const owned = bucket()?.messagesById[SAVED_OWNER]?.tool_calls
    expect(owned, 'the REST adapter keeps metadata on the corresponding saved call').toMatchObject(calls.map(settled))
    expect(owned?.map(call => call.params), 'REST args have no display metadata added').toStrictEqual(calls.map(call => call.params))
  })

  it('leaves both optional values absent on legacy REST history even with a duration and a genuine description arg', async () => {
    await loadSavedReply([{
      id: first.id, tool: TOOL, status: 'success', content_state: 'full', parameters: { ...first.params },
      result: first.result, duration_ms: first.duration_ms,
    }])
    const owned = bucket()?.messagesById[SAVED_OWNER]?.tool_calls
    expect(owned, 'the legacy occurrence loaded normally').toMatchObject([
      { id: first.id, tool: TOOL, status: 'success', duration_ms: first.duration_ms, result: first.result },
    ])
    expectNoMetadata(owned?.[0])
    expect(owned?.[0]?.params, 'legacy args remain exactly as saved').toStrictEqual(first.params)
  })
})
