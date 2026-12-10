// useRunningActivity — Activity Bar data hook tests.
//
// Covers: zero running items, one running native-agent span, one running
// 3rd-party-agent span (agentType: '3p'), a running background bash item,
// an unmatched agentId (must resolve to 'unknown' without throwing), and a
// terminal span landing in recentlyFinished (not running).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { renderHook, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import React from 'react'
import { useChatStore } from '@/store/chat'
import type { ChatMessage, SubagentSpan } from '@/store/chat'
import type { Agent, ToolCall } from '@/lib/api'
import { useJudgeActivityStore } from '@/store/judgeActivity'
import type { JudgeVerdictFrame } from '@/lib/api/generated/asyncapi-types'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, fetchAgents: vi.fn() }
})

import { fetchAgents } from '@/lib/api'
import { makeAgent } from '@/test/factories'
import { useRunningActivity, mergeAndCapFinished } from './useRunningActivity'
import type { ActivityItem, AgentActivityItem, JudgeActivityItem } from './useRunningActivity'

// ── Wrapper (mirrors src/hooks/restart.test.ts's QueryClientProvider pattern) ──

function makeWrapper(client: QueryClient) {
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return React.createElement(QueryClientProvider, { client }, children)
  }
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

const AGENTS: Agent[] = [
  makeAgent({ id: 'ray', name: 'Ray', type: 'Subagent', locked: false, status: 'active', color: '#6E8BA8' }),
  makeAgent({ id: 'ext-1', name: 'ClaudeCode', type: 'subagent_3p', locked: false, status: 'active' }),
]

function makeAssistantMessage(overrides: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: overrides.id ?? 'msg_1',
    role: 'assistant',
    content: '',
    timestamp: new Date().toISOString(),
    status: 'done',
    ...overrides,
  } as ChatMessage
}

function makeSpan(overrides: Partial<SubagentSpan> & { status: SubagentSpan['status'] }): SubagentSpan {
  const base = {
    spanId: overrides.spanId ?? 'span_1',
    parentCallId: overrides.parentCallId ?? 'call_1',
    taskLabel: overrides.taskLabel ?? 'audit files',
    agentId: overrides.agentId,
    childSessionId: overrides.childSessionId,
    statusLine: overrides.statusLine,
    // A span is running ONLY via its lifecycleState (DEL-F27) — a fixture that
    // declares status:'running' is a genuinely running child, so it carries
    // lifecycleState:'running'. A success span is a completed child.
    lifecycleState:
      overrides.lifecycleState ??
      (overrides.status === 'running' ? 'running' : overrides.status === 'success' ? 'completed' : undefined),
    lastUpdateAt: overrides.lastUpdateAt,
  }
  if (overrides.status === 'running') {
    return { ...base, status: 'running' }
  }
  return {
    ...base,
    status: overrides.status,
    durationMs: (overrides as { durationMs?: number }).durationMs ?? 1234,
  }
}

function makeBashToolCall(overrides: Partial<ToolCall & { call_id: string }> = {}): ToolCall & { call_id: string } {
  return {
    id: overrides.id ?? 'call_bash_1',
    call_id: overrides.call_id ?? overrides.id ?? 'call_bash_1',
    tool: 'bash',
    params: { command: 'npm test', run_in_background: true, ...overrides.params },
    status: overrides.status ?? 'running',
    duration_ms: overrides.duration_ms,
  }
}

/**
 * A background-session dispatch call (`run_in_background: true`). This is
 * the crux of the bug being fixed: the CALL's own `status` is `'success'`
 * almost immediately (dispatching to the background is a fast, synchronous
 * operation), while the session itself is still running — the real
 * liveness signal is the `result` payload, a JSON-encoded
 * `pkg/tools/types.go` `ExecResponse` whose session-id field is `sessionId`
 * (camelCase — verified against the Go struct tag, see the doc comment on
 * `ParsedBashSessionResult` in useRunningActivity.ts).
 */
function makeBashDispatchCall(overrides: Partial<ToolCall & { call_id: string }> = {}): ToolCall & { call_id: string } {
  // Uses `'result' in overrides` (not `overrides.result ?? default`) so a
  // test can explicitly pass `result: undefined` to simulate a genuinely
  // missing result field — nullish-coalescing would otherwise silently fall
  // through to the default JSON and defeat that test case.
  const hasResultOverride = Object.prototype.hasOwnProperty.call(overrides, 'result')
  return {
    id: overrides.id ?? 'call_bash_1',
    call_id: overrides.call_id ?? overrides.id ?? 'call_bash_1',
    tool: 'bash',
    params: { command: 'sleep 15 && echo done', run_in_background: true, ...overrides.params },
    status: overrides.status ?? 'success',
    result: hasResultOverride ? overrides.result : JSON.stringify({ sessionId: 'abc123', status: 'running' }),
    duration_ms: overrides.duration_ms,
  }
}

/** A poll/read/kill call against an already-dispatched background session. */
function makeBashSessionActionCall(
  action: 'poll' | 'read' | 'kill',
  overrides: Partial<ToolCall & { call_id: string }> = {},
): ToolCall & { call_id: string } {
  const hasResultOverride = Object.prototype.hasOwnProperty.call(overrides, 'result')
  return {
    id: overrides.id ?? `call_${action}_1`,
    call_id: overrides.call_id ?? overrides.id ?? `call_${action}_1`,
    tool: 'bash',
    params: { action, session_id: 'abc123', ...overrides.params },
    status: overrides.status ?? 'success',
    result: hasResultOverride ? overrides.result : JSON.stringify({ sessionId: 'abc123', status: 'running' }),
    duration_ms: overrides.duration_ms,
  }
}

/** A `delegate` tool call — the originating call a SubagentSpan's parentCallId points at. */
function makeDelegateToolCall(overrides: Partial<ToolCall & { call_id: string }> = {}): ToolCall & { call_id: string } {
  return {
    id: overrides.id ?? 'call_1',
    call_id: overrides.call_id ?? overrides.id ?? 'call_1',
    tool: 'delegate',
    params: { ...overrides.params },
    status: overrides.status ?? 'running',
    duration_ms: overrides.duration_ms,
  }
}

beforeEach(() => {
  vi.mocked(fetchAgents).mockReset()
  vi.mocked(fetchAgents).mockResolvedValue(AGENTS)
  act(() => {
    useChatStore.setState({ messages: [], toolCalls: {} })
  })
})

afterEach(() => {
  vi.resetAllMocks()
})

describe('useRunningActivity — empty state', () => {
  it('returns zero running items and empty arrays when nothing is active', async () => {
    const client = makeClient()
    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(fetchAgents).toHaveBeenCalled()
    })

    expect(result.current.runningCount).toBe(0)
    expect(result.current.running).toEqual([])
    expect(result.current.recentlyFinished).toEqual([])
    client.clear()
  })
})

describe('useRunningActivity — native agent span', () => {
  it('classifies a running span whose agentId matches a native agent as agentType native', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [makeSpan({ spanId: 'span_native', status: 'running', agentId: 'ray' })],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        expect(item.agentType).toBe('native')
        expect(item.agentName).toBe('Ray')
      }
    })
    expect(result.current.runningCount).toBe(1)
    expect(result.current.recentlyFinished).toEqual([])
    client.clear()
  })
})

describe('useRunningActivity — 3rd-party agent span', () => {
  it('classifies a running span whose agentId matches a subagent_3p agent as agentType 3p', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [makeSpan({ spanId: 'span_3p', status: 'running', agentId: 'ext-1' })],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        expect(item.agentType).toBe('3p')
      }
    })
    client.clear()
  })
})

// Finding 3 (ADR-091 seven-reviewer gate, 2026-09): useRunningActivity.ts
// builds each AgentActivityItem from a span, copying statusLine,
// childSessionId and lastUpdateAt (see the item literal in the hook's
// agentSpans loop) — but no test asserted they actually arrive on the item.
// If any one of the three were dropped, every row would silently lose it
// (childSessionId especially: the user's only route into a child session,
// via the Open control) and every test in the repo would still pass,
// because ActivityPanel.test.tsx hands the item in directly rather than
// going through this hook.
describe('useRunningActivity — span metadata hop (statusLine/childSessionId/lastUpdateAt)', () => {
  it('carries statusLine, childSessionId and lastUpdateAt from the span onto the running AgentActivityItem verbatim', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({
                spanId: 'span_metadata',
                status: 'running',
                agentId: 'ray',
                statusLine: 'reading 3 files',
                childSessionId: 'child-session-xyz',
                lastUpdateAt: '2026-09-23T10:15:00.000Z',
              }),
            ],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })

    const item = result.current.running[0]
    expect(item.kind).toBe('agent')
    if (item.kind !== 'agent') throw new Error('expected an agent item')
    expect(item.statusLine).toBe('reading 3 files')
    expect(item.childSessionId).toBe('child-session-xyz')
    expect(item.lastUpdateAt).toBe('2026-09-23T10:15:00.000Z')
    client.clear()
  })
})

describe('useRunningActivity — background bash item', () => {
  // The exact bug scenario, now fixed: a dispatch call whose OWN status is
  // already 'success' (dispatching to the background is fast/synchronous)
  // but whose `result` payload says the session itself is still running.
  // The old logic keyed off `tc.status === 'running'` and NEVER caught this
  // — it always showed "No active background work". Session-id correlation
  // (reading `result.sessionId`) is what fixes it.
  it('surfaces a bash session as running when the dispatch call\'s own status is already success but its result says the session is running', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_bash_1: makeBashDispatchCall({
            status: 'success',
            params: { command: 'sleep 15 && echo done', run_in_background: true },
            result: JSON.stringify({ sessionId: 'abc123', status: 'running' }),
          }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    const item = result.current.running[0]
    expect(item.kind).toBe('bash')
    if (item.kind === 'bash') {
      expect(item.command).toBe('sleep 15 && echo done')
      expect(item.status).toBe('running')
    }
    expect(result.current.runningCount).toBe(1)
    client.clear()
  })

  it('does not surface a foreground (non-background) bash call', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_fg: makeBashToolCall({ id: 'call_fg', params: { command: 'ls', run_in_background: false }, status: 'running' }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(fetchAgents).toHaveBeenCalled()
    })
    expect(result.current.running).toEqual([])
    expect(result.current.runningCount).toBe(0)
    client.clear()
  })
})

// ── Background bash session-id correlation (the Activity Bar bug fix) ──────
//
// Root cause: `tc.status` reflects whether the tool CALL itself completed,
// which for `run_in_background: true` happens almost instantly regardless of
// whether the spawned session is still alive. The real liveness signal is
// the session's own status, carried in each call's `result` JSON payload
// (`{sessionId, status, exitCode?, output?}`) and correlated across the
// dispatch call plus any later poll/read/kill calls by that shared
// `sessionId`.

describe('useRunningActivity — bash session-id correlation', () => {
  it('full lifecycle: dispatch (running) -> poll (still running) -> poll (done) ends with 1 finished, 0 running, command preserved from dispatch', async () => {
    const client = makeClient()

    // Step 1: dispatch only.
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_bash_1: makeBashDispatchCall({
            params: { command: 'sleep 15 && echo done', run_in_background: true },
            result: JSON.stringify({ sessionId: 'abc123', status: 'running' }),
          }),
        },
      })
    })
    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    expect(result.current.recentlyFinished).toHaveLength(0)

    // Step 2: a poll call for the same session, still running.
    act(() => {
      useChatStore.setState((s) => ({
        toolCalls: {
          ...s.toolCalls,
          call_poll_1: makeBashSessionActionCall('poll', {
            result: JSON.stringify({ sessionId: 'abc123', status: 'running' }),
          }),
        },
      }))
    })
    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    expect(result.current.recentlyFinished).toHaveLength(0)

    // Step 3: a second poll call for the same session, now done.
    act(() => {
      useChatStore.setState((s) => ({
        toolCalls: {
          ...s.toolCalls,
          call_poll_2: makeBashSessionActionCall('poll', {
            id: 'call_poll_2',
            call_id: 'call_poll_2',
            result: JSON.stringify({ sessionId: 'abc123', status: 'done', exitCode: 0, output: 'done\n' }),
          }),
        },
      }))
    })
    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(1)
    })
    expect(result.current.running).toHaveLength(0)
    expect(result.current.runningCount).toBe(0)
    const finished = result.current.recentlyFinished[0]
    expect(finished.kind).toBe('bash')
    if (finished.kind === 'bash') {
      expect(finished.command).toBe('sleep 15 && echo done')
      expect(finished.status).toBe('success')
    }
    client.clear()
  })

  it('silently skips a bash call with a malformed/unparseable result — no crash, not running, not finished', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_bash_bad_1: makeBashDispatchCall({
            id: 'call_bash_bad_1',
            call_id: 'call_bash_bad_1',
            result: 'not json at all',
          }),
          call_bash_bad_2: makeBashDispatchCall({
            id: 'call_bash_bad_2',
            call_id: 'call_bash_bad_2',
            params: { command: 'echo hi', run_in_background: true },
            result: undefined,
          }),
        },
      })
    })

    expect(() =>
      renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) }),
    ).not.toThrow()

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await waitFor(() => {
      expect(fetchAgents).toHaveBeenCalled()
    })
    expect(result.current.running).toEqual([])
    expect(result.current.recentlyFinished).toEqual([])
    expect(result.current.runningCount).toBe(0)
    client.clear()
  })

  it('correctly buckets two concurrent independent sessions — one running, one finished', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_bash_run: makeBashDispatchCall({
            id: 'call_bash_run',
            call_id: 'call_bash_run',
            params: { command: 'tail -f app.log', run_in_background: true },
            result: JSON.stringify({ sessionId: 'session-running', status: 'running' }),
          }),
          call_bash_done: makeBashDispatchCall({
            id: 'call_bash_done',
            call_id: 'call_bash_done',
            params: { command: 'npm run build', run_in_background: true },
            result: JSON.stringify({ sessionId: 'session-done', status: 'running' }),
          }),
          call_poll_done: makeBashSessionActionCall('poll', {
            id: 'call_poll_done',
            call_id: 'call_poll_done',
            params: { action: 'poll', session_id: 'session-done' },
            result: JSON.stringify({ sessionId: 'session-done', status: 'done', exitCode: 0, output: 'built\n' }),
          }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
      expect(result.current.recentlyFinished).toHaveLength(1)
    })

    const runningItem = result.current.running[0]
    expect(runningItem.kind).toBe('bash')
    if (runningItem.kind === 'bash') {
      expect(runningItem.key).toBe('session-running')
      expect(runningItem.command).toBe('tail -f app.log')
      expect(runningItem.status).toBe('running')
    }

    const finishedItem = result.current.recentlyFinished[0]
    expect(finishedItem.kind).toBe('bash')
    if (finishedItem.kind === 'bash') {
      expect(finishedItem.key).toBe('session-done')
      expect(finishedItem.command).toBe('npm run build')
      expect(finishedItem.status).toBe('success')
    }
    client.clear()
  })

  // Status-mapping decision (documented in useRunningActivity.ts's
  // mapBashSessionStatus doc comment): BashActivityItem only supports
  // 'running'|'success'|'error'|'cancelled', so "timeout" -> 'error'
  // (closest fit: it failed to finish) and "killed" -> 'cancelled'
  // (closest fit: something stopped it).
  it('maps a timed-out session to error and a killed session to cancelled in recentlyFinished', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        toolCalls: {
          call_bash_timeout: makeBashDispatchCall({
            id: 'call_bash_timeout',
            call_id: 'call_bash_timeout',
            params: { command: 'sleep 999999', run_in_background: true, timeout_seconds: 5 },
            result: JSON.stringify({ sessionId: 'session-timeout', status: 'running' }),
          }),
          call_poll_timeout: makeBashSessionActionCall('poll', {
            id: 'call_poll_timeout',
            call_id: 'call_poll_timeout',
            params: { action: 'poll', session_id: 'session-timeout' },
            result: JSON.stringify({ sessionId: 'session-timeout', status: 'timeout', exitCode: -1 }),
          }),
          call_bash_killed: makeBashDispatchCall({
            id: 'call_bash_killed',
            call_id: 'call_bash_killed',
            params: { command: 'yes > /dev/null', run_in_background: true },
            result: JSON.stringify({ sessionId: 'session-killed', status: 'running' }),
          }),
          call_kill: makeBashSessionActionCall('kill', {
            id: 'call_kill',
            call_id: 'call_kill',
            params: { action: 'kill', session_id: 'session-killed' },
            result: JSON.stringify({ sessionId: 'session-killed', status: 'killed', exitCode: -1 }),
          }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(2)
    })
    expect(result.current.running).toHaveLength(0)

    const byKey = Object.fromEntries(result.current.recentlyFinished.map((i) => [i.key, i]))
    const timeoutItem = byKey['session-timeout']
    const killedItem = byKey['session-killed']
    expect(timeoutItem?.kind).toBe('bash')
    expect(killedItem?.kind).toBe('bash')
    if (timeoutItem?.kind === 'bash') expect(timeoutItem.status).toBe('error')
    if (killedItem?.kind === 'bash') expect(killedItem.status).toBe('cancelled')
    client.clear()
  })
})

describe('useRunningActivity — bash session tracking survives turn finalization', () => {
  // Regression test for the second bug found via live Playwright verification:
  // chat.ts "bakes" a finished turn's live toolCalls into that message's own
  // `tool_calls` array and clears the flat `toolCalls` map the moment the
  // turn completes (see `draft.toolCalls = {}` sites in chat.ts). A dispatch
  // reported live (still in the flat map) correctly showed as running, but
  // the instant its turn finished (baked into `message.tool_calls`, flat map
  // cleared), the session vanished from the Activity Bar entirely — not
  // moved to recentlyFinished, just gone — even though the real background
  // process kept running server-side. groupBashSessions/resolveSpanAgentId
  // must read BOTH the live flat map and every finalized message's baked
  // tool_calls.
  it('a dispatch+poll pair baked into a finalized message (not the live flat map) still counts as running', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            id: 'msg_finalized',
            status: 'done',
            tool_calls: [
              makeBashDispatchCall({
                params: { command: 'sleep 90 && echo alldone', run_in_background: true },
                result: JSON.stringify({ sessionId: 'baked-session', status: 'running' }),
              }),
              makeBashSessionActionCall('poll', {
                id: 'call_poll_baked',
                call_id: 'call_poll_baked',
                params: { action: 'poll', session_id: 'baked-session' },
                result: JSON.stringify({ sessionId: 'baked-session', status: 'running' }),
              }),
            ],
          }),
        ],
        toolCalls: {}, // the live flat map is empty — this turn has already finished and been baked
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    expect(result.current.recentlyFinished).toHaveLength(0)
    const item = result.current.running[0]
    expect(item.kind).toBe('bash')
    if (item.kind === 'bash') {
      expect(item.command).toBe('sleep 90 && echo alldone')
      expect(item.status).toBe('running')
    }
    client.clear()
  })

  it('a session that finishes in a LATER finalized turn moves to recentlyFinished, not vanishing', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            id: 'msg_finalized_1',
            status: 'done',
            tool_calls: [
              makeBashDispatchCall({
                id: 'call_dispatch_baked',
                call_id: 'call_dispatch_baked',
                params: { command: 'sleep 5 && echo ok', run_in_background: true },
                result: JSON.stringify({ sessionId: 'baked-session-2', status: 'running' }),
              }),
            ],
          }),
          makeAssistantMessage({
            id: 'msg_finalized_2',
            status: 'done',
            tool_calls: [
              makeBashSessionActionCall('poll', {
                id: 'call_poll_baked_2',
                call_id: 'call_poll_baked_2',
                params: { action: 'poll', session_id: 'baked-session-2' },
                result: JSON.stringify({ sessionId: 'baked-session-2', status: 'done', exitCode: 0, output: 'ok\n' }),
              }),
            ],
          }),
        ],
        toolCalls: {},
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(1)
    })
    expect(result.current.running).toHaveLength(0)
    const item = result.current.recentlyFinished[0]
    expect(item.kind).toBe('bash')
    if (item.kind === 'bash') {
      expect(item.command).toBe('sleep 5 && echo ok')
      expect(item.status).toBe('success')
    }
    client.clear()
  })

  it('uses the stamped span.agentId even when the originating delegate call is baked into a finalized message (DEL-F26)', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            id: 'msg_delegate_baked',
            status: 'done',
            tool_calls: [makeDelegateToolCall({ id: 'call_delegate_baked', call_id: 'call_delegate_baked', params: { agent_id: 'jim-parent' } })],
            spans: [makeSpan({ status: 'running', parentCallId: 'call_delegate_baked', agentId: 'ray' })],
          }),
        ],
        toolCalls: {}, // the delegate call has already been baked out of the live map
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        // The span's own stamped agentId ('ray') decides — the baked delegate
        // call's params.agent_id ('jim-parent') is never consulted.
        expect(item.agentId).toBe('ray')
        expect(item.agentName).toBe('Ray')
      }
    })
    client.clear()
  })
})

describe('useRunningActivity — unmatched agentId', () => {
  it('resolves an agentId with no matching agent to agentType unknown without throwing', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [makeSpan({ spanId: 'span_ghost', status: 'running', agentId: 'ghost-agent' })],
          }),
        ],
      })
    })

    expect(() => renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })).not.toThrow()

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    const item = result.current.running[0]
    expect(item.kind).toBe('agent')
    if (item.kind === 'agent') {
      expect(item.agentType).toBe('unknown')
    }
    client.clear()
  })
})

describe('useRunningActivity — terminal span', () => {
  it('places a terminal (success) span in recentlyFinished, not running', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [makeSpan({ spanId: 'span_done', status: 'success', agentId: 'ray', durationMs: 4200 })],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(1)
    })
    expect(result.current.running).toEqual([])
    expect(result.current.runningCount).toBe(0)
    const item = result.current.recentlyFinished[0]
    expect(item.kind).toBe('agent')
    if (item.kind === 'agent') {
      expect(item.status).toBe('success')
      expect(item.durationMs).toBe(4200)
    }
    client.clear()
  })
})

// ── Agent identity resolution — the stamped span.agentId is authoritative ────
//
// DEL-F26: a span's own emitted `agentId` (set by the start/end reducer from
// SubagentStartFrame.AgentId / SubagentEndFrame.AgentId) is the only source of
// truth. The former originating-`delegate`-call `params.agent_id` workaround is
// gone, so a delegate call naming a different agent must NOT override it.

describe('useRunningActivity — agent identity resolution (stamped span.agentId)', () => {
  it('uses the stamped span.agentId even when an originating delegate call names a different agent', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({
                spanId: 'span_mismatch',
                status: 'running',
                agentId: 'ray',
                parentCallId: 'call_delegate_1',
              }),
            ],
          }),
        ],
        toolCalls: {
          call_delegate_1: makeDelegateToolCall({
            id: 'call_delegate_1',
            params: { agent_id: 'jim-parent' }, // disagrees with the stamped span.agentId
          }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    // A second waitFor: the first render (before the ['agents'] query
    // resolves) has agentName === agentId as a placeholder — wait for the
    // agents list to resolve and the name to be looked up for real.
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        // Resolved from the stamped span.agentId ('ray'), NOT the delegate
        // call's params.agent_id ('jim-parent').
        expect(item.agentId).toBe('ray')
        expect(item.agentName).toBe('Ray')
        expect(item.agentType).toBe('native')
      }
    })
    client.clear()
  })

  it('uses span.agentId without crashing when the originating call is not found (scrolled out)', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({
                spanId: 'span_scrolled',
                status: 'running',
                agentId: 'ray',
                parentCallId: 'call_gone', // not present in toolCalls at all
              }),
            ],
          }),
        ],
        toolCalls: {},
      })
    })

    expect(() =>
      renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) }),
    ).not.toThrow()

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        expect(item.agentId).toBe('ray')
        expect(item.agentName).toBe('Ray')
      }
    })
    client.clear()
  })

  it('uses span.agentId for an untargeted delegate call (no agent_id param)', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({
                spanId: 'span_untargeted',
                status: 'running',
                agentId: 'ray',
                parentCallId: 'call_delegate_untargeted',
              }),
            ],
          }),
        ],
        toolCalls: {
          call_delegate_untargeted: makeDelegateToolCall({
            id: 'call_delegate_untargeted',
            params: {}, // no agent_id — untargeted delegate() call
          }),
        },
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(1)
    })
    await waitFor(() => {
      const item = result.current.running[0]
      expect(item.kind).toBe('agent')
      if (item.kind === 'agent') {
        expect(item.agentId).toBe('ray')
        expect(item.agentName).toBe('Ray')
      }
    })
    client.clear()
  })
})

// ── Cap ownership: running is uncapped, recentlyFinished is capped ──────────
//
// ActivityBar.tsx owns MAX_STACK_AVATARS=4 for the avatar STACK display —
// that's a presentation concern, not this hook's. The hook itself must
// return every running item uncapped; only the finished-history retention
// (RECENTLY_FINISHED_CAP) is the hook's own concern.

describe('useRunningActivity — running is uncapped, recentlyFinished is capped', () => {
  it('returns all running items uncapped, even with more than 4 (ActivityBar owns the display cap)', async () => {
    const client = makeClient()
    const spans = Array.from({ length: 6 }, (_, i) =>
      makeSpan({
        spanId: `span_run_${i}`,
        status: 'running',
        agentId: 'ray',
        parentCallId: `call_run_${i}`,
      }),
    )
    act(() => {
      useChatStore.setState({
        messages: [makeAssistantMessage({ spans })],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.running).toHaveLength(6)
    })
    expect(result.current.runningCount).toBe(6)
    client.clear()
  })

  it('caps recentlyFinished at 8, ordered most-recent-first', async () => {
    const client = makeClient()
    const spans = Array.from({ length: 10 }, (_, i) =>
      makeSpan({
        spanId: `span_fin_${i}`,
        status: 'success',
        agentId: 'ray',
        durationMs: 100 + i,
        parentCallId: `call_fin_${i}`,
      }),
    )
    act(() => {
      useChatStore.setState({
        messages: [makeAssistantMessage({ spans })],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished.length).toBeGreaterThan(0)
    })
    // RECENTLY_FINISHED_CAP in useRunningActivity.ts is 8.
    expect(result.current.recentlyFinished).toHaveLength(8)
    // Most-recent-first: the last-seeded span (span_fin_9) leads; the two
    // oldest (span_fin_0, span_fin_1) are dropped by the cap.
    expect(result.current.recentlyFinished[0].key).toBe('span_fin_9')
    expect(result.current.recentlyFinished[7].key).toBe('span_fin_2')
    client.clear()
  })
})

// ── Judge-verdict recency merge (14-reviewer sign-off Finding #2) ──────────
//
// Judge verdicts are a GLOBAL, app-lifetime feed (judgeActivity.ts, capped
// at 8 independently of this hook's own RECENTLY_FINISHED_CAP=8). Before the
// fix, the hook unconditionally tail-appended judge items to
// `recentlyFinished` AFTER every agent/bash item, so a STALE judge verdict
// (arbitrarily old `judged_at`) always survived `.slice(-CAP)` and evicted
// genuinely more-recently-finished agent/bash items instead — breaking the
// documented "most-recent-first" invariant. The fix merges all three
// sources by a real, comparable recency signal (`judged_at` for judge items,
// an observed-finish stamp for agent/bash items) before capping.
//
// This suite tests it TWO ways: a focused pure-function test of
// `mergeAndCapFinished` (the sort/cap contract in isolation), and an
// integration test through the REAL hook (renderHook), driving both
// `useChatStore` and `useJudgeActivityStore` together — the prior judge
// coverage (ActivityPanel.judge-row.test.tsx) injects a JudgeActivityItem
// directly as a prop and never exercises this hook's own merge at all.

function makeJudgeVerdictFrame(overrides: Partial<JudgeVerdictFrame> = {}): JudgeVerdictFrame {
  return {
    type: 'judge_verdict',
    id: overrides.id ?? 'verdict_1',
    scope: 'task',
    round: 1,
    met: true,
    per_criterion: [],
    model: 'test-model',
    judge_agent_id: 'jim',
    judged_at: '2000-01-01T00:00:00.000Z',
    ...overrides,
  }
}

describe('mergeAndCapFinished — pure sort/cap contract', () => {
  function stubItem(key: string): AgentActivityItem {
    return {
      kind: 'agent',
      key,
      agentName: key,
      agentType: 'unknown',
      taskLabel: 'x',
      status: 'success',
    }
  }

  it('sorts most-recent-first by `time` regardless of push order', () => {
    const old = { item: stubItem('old'), time: 1000, seq: 0 }
    const mid = { item: stubItem('mid'), time: 2000, seq: 1 }
    const newest = { item: stubItem('newest'), time: 3000, seq: 2 }
    // Pushed out of chronological order — the sort, not push order, must win.
    const result = mergeAndCapFinished([mid, old, newest])
    expect(result.map((i) => i.key)).toEqual(['newest', 'mid', 'old'])
  })

  it('breaks an exact `time` tie using `seq` descending (higher seq = more recently observed)', () => {
    const a = { item: stubItem('a'), time: 5000, seq: 0 }
    const b = { item: stubItem('b'), time: 5000, seq: 1 }
    const result = mergeAndCapFinished([a, b])
    expect(result.map((i) => i.key)).toEqual(['b', 'a'])
  })

  it('caps at RECENTLY_FINISHED_CAP (8), keeping only the most-recent 8 of a larger candidate set', () => {
    const candidates = Array.from({ length: 12 }, (_, i) => ({
      item: stubItem(`item_${i}`),
      time: i, // ascending — item_11 is the most recent
      seq: i,
    }))
    const result = mergeAndCapFinished(candidates)
    expect(result).toHaveLength(8)
    expect(result.map((i) => i.key)).toEqual([
      'item_11', 'item_10', 'item_9', 'item_8', 'item_7', 'item_6', 'item_5', 'item_4',
    ])
  })
})

describe('useRunningActivity — judge verdict recency merge (real hook)', () => {
  beforeEach(() => {
    act(() => {
      useJudgeActivityStore.getState().reset()
    })
  })

  afterEach(() => {
    act(() => {
      useJudgeActivityStore.getState().reset()
    })
  })

  it('does not let 8 STALE (ancient judged_at) judge verdicts evict genuinely more-recent finished agent items', async () => {
    const client = makeClient()
    act(() => {
      useJudgeActivityStore.setState({
        verdicts: Array.from({ length: 8 }, (_, i) =>
          makeJudgeVerdictFrame({ id: `verdict_${i}`, judged_at: '2000-01-01T00:00:00.000Z' }),
        ),
      })
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({ spanId: 'span_fresh_1', status: 'success', agentId: 'ray', durationMs: 10 }),
              makeSpan({ spanId: 'span_fresh_2', status: 'success', agentId: 'ray', durationMs: 10 }),
              makeSpan({ spanId: 'span_fresh_3', status: 'success', agentId: 'ray', durationMs: 10 }),
            ],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(8)
    })

    const kinds = result.current.recentlyFinished.map((i: ActivityItem) => i.kind)
    // All 3 fresh (real-time-observed) agent items must survive the cap —
    // they are genuinely more recent than every stale (year-2000) verdict.
    // Under the pre-fix behavior, this would be 0 — all 3 agent items were
    // silently dropped because judge verdicts were always pushed/kept last.
    expect(kinds.filter((k) => k === 'agent')).toHaveLength(3)
    expect(kinds.filter((k) => k === 'judge')).toHaveLength(5)
    // Every agent item sorts strictly ahead of every judge item.
    const firstJudgeIndex = kinds.indexOf('judge')
    expect(firstJudgeIndex).toBeGreaterThan(-1)
    expect(kinds.slice(0, firstJudgeIndex).every((k) => k === 'agent')).toBe(true)
    client.clear()
  })

  it('a judge verdict with a judged_at NEWER than a finished agent span sorts ahead of it', async () => {
    const client = makeClient()
    const farFuture = new Date(Date.now() + 365 * 24 * 60 * 60 * 1000).toISOString()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [makeSpan({ spanId: 'span_old_ish', status: 'success', agentId: 'ray', durationMs: 10 })],
          }),
        ],
      })
      useJudgeActivityStore.setState({
        verdicts: [makeJudgeVerdictFrame({ id: 'verdict_future', judged_at: farFuture })],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })

    await waitFor(() => {
      expect(result.current.recentlyFinished).toHaveLength(2)
    })
    // The judge item (dated a year in the future relative to the agent
    // span's real-time observation) must be the most recent — real recency
    // wins regardless of which source was iterated first internally.
    expect(result.current.recentlyFinished[0].kind).toBe('judge')
    expect((result.current.recentlyFinished[0] as JudgeActivityItem).key).toBe('verdict_future')
    expect(result.current.recentlyFinished[1].kind).toBe('agent')
    client.clear()
  })
})

// ── Elapsed-time ticking ──────────────────────────────────────────────────
//
// With fake timers, this suite drains microtasks inside act() after each
// timer advance instead of relying on waitFor's polling clock.

describe('useRunningActivity — elapsed time ticking', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  async function flush() {
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
      await Promise.resolve()
    })
  }

  it('grows a running item\'s durationMs across multiple tick advances, and resets first-seen tracking once the item leaves the running set', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({ spanId: 'span_tick', status: 'running', agentId: 'ray', parentCallId: 'call_tick' }),
            ],
          }),
        ],
      })
    })

    const { result } = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await flush()

    act(() => {
      vi.advanceTimersByTime(1000)
    })
    await flush()
    const afterFirstTick = result.current.running.find((i) => i.key === 'span_tick')
    expect(afterFirstTick).toBeDefined()
    const durationAfterFirstTick = afterFirstTick!.durationMs ?? 0
    expect(durationAfterFirstTick).toBeGreaterThanOrEqual(1000)

    act(() => {
      vi.advanceTimersByTime(2000)
    })
    await flush()
    const afterSecondTick = result.current.running.find((i) => i.key === 'span_tick')
    expect(afterSecondTick).toBeDefined()
    const durationAfterSecondTick = afterSecondTick!.durationMs ?? 0
    // Not just re-asserting once — confirm real growth between the two advances.
    expect(durationAfterSecondTick).toBeGreaterThan(durationAfterFirstTick)
    expect(durationAfterSecondTick).toBeGreaterThanOrEqual(3000)

    // Now finish the span. It must leave `running`, land in `recentlyFinished`
    // with the terminal durationMs, and its first-seen stamp must be cleared.
    act(() => {
      useChatStore.setState((s) => ({
        messages: s.messages.map((m) => ({
          ...m,
          spans: (m.spans ?? []).map((sp) =>
            sp.spanId === 'span_tick' ? { ...sp, status: 'success' as const, lifecycleState: 'completed' as const, durationMs: 9999 } : sp,
          ),
        })),
      }))
    })
    await flush()

    expect(result.current.running.find((i) => i.key === 'span_tick')).toBeUndefined()
    const finished = result.current.recentlyFinished.find((i) => i.key === 'span_tick')
    expect(finished).toBeDefined()
    expect(finished!.durationMs).toBe(9999)

    // Advance time while finished — must not affect the (now-fixed) terminal duration.
    act(() => {
      vi.advanceTimersByTime(5000)
    })
    await flush()
    expect(result.current.recentlyFinished.find((i) => i.key === 'span_tick')!.durationMs).toBe(9999)

    // Contrived re-run of the same spanId as running again: proves the
    // first-seen stamp was actually cleared (not left stale) when the item
    // left the running set — if it hadn't been cleared, this fresh running
    // duration would either continue from ~3000ms+ or blow up from the
    // stale timestamp instead of starting near zero.
    act(() => {
      useChatStore.setState((s) => ({
        messages: s.messages.map((m) => ({
          ...m,
          spans: (m.spans ?? []).map((sp) =>
            sp.spanId === 'span_tick' ? { spanId: sp.spanId, parentCallId: sp.parentCallId, taskLabel: sp.taskLabel, agentId: sp.agentId, status: 'running' as const, lifecycleState: 'running' as const } : sp,
          ),
        })),
      }))
    })
    await flush()
    act(() => {
      vi.advanceTimersByTime(500)
    })
    await flush()
    const restarted = result.current.running.find((i) => i.key === 'span_tick')
    expect(restarted).toBeDefined()
    expect(restarted!.durationMs ?? 0).toBeLessThan(1000)

    client.clear()
  })
})

// ── Elapsed-time survives unmount+remount (route navigation regression) ────
//
// Regression coverage for the bug fixed in this branch: firstSeenAtRef used
// to be a per-mount useRef, scoped to ActivityBar's mount lifetime. Since
// ActivityBar mounts inside ChatScreen — a different TanStack Router route
// than Settings — navigating Chat -> Settings -> Chat unmounts and remounts
// ChatScreen/ActivityBar, which wiped the ref and reset a still-running
// task's displayed elapsed time toward 0 even though the real task kept
// running. The fix hoists the stamp tracking to a module-level singleton
// Map so it survives the hook instance being unmounted and a fresh one
// mounted later in the same page load.

describe('useRunningActivity — elapsed time survives hook unmount+remount (route navigation)', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  async function flush() {
    await act(async () => {
      await Promise.resolve()
      await Promise.resolve()
      await Promise.resolve()
    })
  }

  it('keeps accumulating the same running item\'s elapsed time across an unmount+remount instead of resetting toward 0', async () => {
    const client = makeClient()
    act(() => {
      useChatStore.setState({
        messages: [
          makeAssistantMessage({
            spans: [
              makeSpan({
                spanId: 'span_route_nav',
                status: 'running',
                agentId: 'ray',
                parentCallId: 'call_route_nav',
              }),
            ],
          }),
        ],
      })
    })

    // First "mount" — e.g. the user is on the Chat screen with ActivityBar showing.
    const first = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await flush()

    act(() => {
      vi.advanceTimersByTime(3000)
    })
    await flush()

    const beforeUnmount = first.result.current.running.find((i) => i.key === 'span_route_nav')
    expect(beforeUnmount).toBeDefined()
    const durationBeforeUnmount = beforeUnmount!.durationMs ?? 0
    expect(durationBeforeUnmount).toBeGreaterThanOrEqual(3000)

    // Simulate navigating away to Settings: ChatScreen/ActivityBar (and this
    // hook) unmount entirely.
    first.unmount()

    // Time passes while Settings is showing and no ActivityBar is mounted.
    act(() => {
      vi.advanceTimersByTime(2000)
    })

    // Simulate navigating back to Chat: a brand-new hook instance mounts.
    // With the old per-mount useRef, this would stamp a fresh "first seen"
    // and report ~0ms elapsed for the still-running span. With the
    // module-level map, it must pick up where the original stamp left off.
    const second = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    await flush()

    const afterRemount = second.result.current.running.find((i) => i.key === 'span_route_nav')
    expect(afterRemount).toBeDefined()
    const durationAfterRemount = afterRemount!.durationMs ?? 0
    // Real elapsed since the original first-seen stamp is now >= 3000ms
    // (first window) + 2000ms (unmounted window) = 5000ms. A regression
    // back to a per-mount ref would show this near 0 instead.
    expect(durationAfterRemount).toBeGreaterThanOrEqual(5000)

    client.clear()
  })
})

// P6 F-c D3/D4 T3: oracles are Unix-second arithmetic from DECISION-fc.md,
// not observations of trackDurationMs. Each case owns a different session id
// because the real hook's first-seen map survives between mounts.
describe('useRunningActivity — F-c wire startedAt', () => {
  const T = Date.parse('2026-12-05T12:00:00.000Z')
  let client: QueryClient
  let dispose: () => void

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T)
    client = makeClient()
    dispose = () => {}
  })

  afterEach(() => {
    dispose()
    client.clear()
    vi.useRealTimers()
  })

  function renderActivity() {
    const view = renderHook(() => useRunningActivity(), { wrapper: makeWrapper(client) })
    dispose = view.unmount
    return view.result
  }

  it('shows 90 seconds on the first render and 91 seconds after one tick from the dispatch start', async () => {
    const sessionId = 'fc-start-first-render'
    act(() => {
      useChatStore.setState({
        toolCalls: {
          fc_dispatch: makeBashDispatchCall({
            id: 'fc_dispatch',
            result: JSON.stringify({ sessionId, status: 'running', startedAt: T / 1000 - 90 }),
          }),
        },
      })
    })
    const result = renderActivity()

    // Deliberately no waitFor, tick or microtask flush before this assertion:
    // the real start must be used on the very first render.
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0], 'D4 T3: now minus (now−90s) is exactly 90,000ms immediately').toMatchObject({
      kind: 'bash', key: sessionId, status: 'running', durationMs: 90_000,
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.running[0].durationMs, 'one second later is 91,000ms, not a new first-seen timer').toBe(91_000)
  })

  it('keeps the first-seen fallback when a legacy result has no startedAt', async () => {
    const sessionId = 'fc-start-legacy-fallback'
    act(() => {
      useChatStore.setState({
        toolCalls: {
          fc_legacy: makeBashDispatchCall({
            id: 'fc_legacy',
            result: JSON.stringify({ sessionId, status: 'running' }),
          }),
        },
      })
    })
    const result = renderActivity()
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0]).toMatchObject({ kind: 'bash', key: sessionId, durationMs: 0 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.running[0].durationMs, 'D3 keeps the legacy first-seen clock').toBe(1000)
  })

  it('re-anchors a poll-only first view when the dispatch page arrives and freezes from that corrected start', async () => {
    const sessionId = 'fc-start-late-dispatch'
    const poll = makeBashSessionActionCall('poll', {
      id: 'fc_poll_only',
      params: { action: 'poll', session_id: sessionId },
      result: JSON.stringify({ sessionId, status: 'running' }),
    })
    act(() => { useChatStore.setState({ toolCalls: { fc_poll_only: poll } }) })
    const result = renderActivity()
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0]).toMatchObject({ key: sessionId, durationMs: 0 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.running[0].durationMs).toBe(1000)

    // The older dispatch loads into baked history; the later live poll is
    // still present. The late page must overwrite the existing first-seen
    // stamp, not just fill a missing entry or rely on object iteration order.
    act(() => {
      useChatStore.setState({
        messages: [makeAssistantMessage({
          id: 'fc_dispatch_page',
          tool_calls: [makeBashDispatchCall({
            id: 'fc_older_dispatch',
            result: JSON.stringify({ sessionId, status: 'running', startedAt: T / 1000 - 90 }),
          })],
        })],
      })
    })
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0].durationMs, 'D3 overwrites the poll-only stamp: 90s before T plus one elapsed tick').toBe(91_000)
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.running[0].durationMs).toBe(92_000)

    act(() => {
      useChatStore.setState({
        toolCalls: {
          fc_poll_done: makeBashSessionActionCall('poll', {
            id: 'fc_poll_done',
            params: { action: 'poll', session_id: sessionId },
            result: JSON.stringify({ sessionId, status: 'done' }),
          }),
        },
      })
    })
    expect(result.current.running).toEqual([])
    expect(result.current.recentlyFinished).toHaveLength(1)
    expect(result.current.recentlyFinished[0], 'D3: the finished-freeze path must use the overwritten real-start stamp').toMatchObject({
      key: sessionId, status: 'success', durationMs: 92_000,
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.recentlyFinished[0].durationMs).toBe(92_000)
  })

  it('clamps a future server start to zero instead of going negative or starting a new local clock', async () => {
    const sessionId = 'fc-start-clock-skew'
    act(() => {
      useChatStore.setState({
        toolCalls: {
          fc_future: makeBashDispatchCall({
            id: 'fc_future',
            result: { sessionId, status: 'running', startedAt: T / 1000 + 90 },
          }),
        },
      })
    })
    const result = renderActivity()
    expect(result.current.running).toHaveLength(1)
    expect(result.current.running[0]).toMatchObject({ key: sessionId, durationMs: 0 })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    expect(result.current.running[0].durationMs, 'D3 max(0, now−start): the server start is still 89 seconds in the future').toBe(0)
  })
})
