import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook } from '@testing-library/react'
import { createElement, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { makeAgent } from '@/test/factories'
import { useRunningActivity } from './useRunningActivity'

const A = '2313-chat-a'
const B = '2313-helper-b'
const C = '2313-helper-c'
const AB = { parent: A, child: B, span: 'span-a-to-b', agent: 'helper-b' }
const BC = { parent: B, child: C, span: 'span-b-to-c', agent: 'helper-c' }

let client: QueryClient

beforeEach(() => {
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['agents'], [
    makeAgent({ id: AB.agent, type: 'Subagent' }),
    makeAgent({ id: BC.agent, type: 'Subagent' }),
  ])
})

afterEach(() => {
  cleanup()
  client.clear()
  useChatStore.setState(useChatStore.getInitialState(), true)
  useSessionStore.setState(useSessionStore.getInitialState(), true)
})

function updateLifecycle(edge: typeof AB, state: 'running' | 'completed' | 'failed') {
  useChatStore.getState().handleFrame({
    type: 'subagent_state',
    session_id: edge.parent,
    child_session_id: edge.child,
    span_id: edge.span,
    state,
    created_at: state === 'running' ? '2026-10-21T10:00:00Z' : '2026-10-21T10:00:01Z',
  })
}

function renderForegroundActivity(foreground: string) {
  // This sets the foreground for one view, not an authorized attach or chat switch.
  act(() => {
    useSessionStore.getState().setActiveSession(foreground)
    // Both live spans enter the real store, using the immediate-parent routing
    // and child identity from chat.subagent-producing-session-id.test.ts.
    for (const edge of [AB, BC]) {
      useChatStore.getState().handleFrame({
        type: 'subagent_start',
        session_id: edge.parent,
        child_session_id: edge.child,
        span_id: edge.span,
        parent_call_id: `call-${edge.span}`,
        task_label: `Work for ${edge.child}`,
        agent_id: edge.agent,
      })
      updateLifecycle(edge, 'running')
    }
  })
  return renderHook(useRunningActivity, {
    wrapper: ({ children }: { children: ReactNode }) => createElement(QueryClientProvider, { client }, children),
  })
}

// Part 2 H1: direct helpers only. Check panel rows, pill items, and both counts.
describe('useRunningActivity — #2313 direct helpers', () => {
  it.each([
    { view: 'A', foreground: A, child: B, span: 'span-a-to-b' },
    { view: 'B', foreground: B, child: C, span: 'span-b-to-c' },
  ])('$view shows and counts only its direct running helper', ({ foreground, child, span }) => {
    const { result } = renderForegroundActivity(foreground)

    expect(result.current.running.map((item) => ({ key: item.key, kind: item.kind, status: item.status })))
      .toStrictEqual([{ key: span, kind: 'agent', status: 'running' }])
    expect(result.current.runningChildItems.map((item) => item.childSessionId)).toStrictEqual([child])
    expect(result.current.runningChildren).toBe(1)
    expect(result.current.runningCount).toBe(1)
    expect(result.current.recentlyFinished).toStrictEqual([])
  })

  it.each([
    { state: 'completed', status: 'success' },
    { state: 'failed', status: 'error' },
  ] as const)('B no longer counts C after $state, even before subagent_end', ({ state, status }) => {
    const { result } = renderForegroundActivity(B)
    expect(result.current.runningChildItems.map((item) => item.childSessionId)).toStrictEqual([C])
    expect(result.current.runningChildren).toBe(1)
    expect(result.current.runningCount).toBe(1)

    act(() => updateLifecycle(BC, state))

    expect(result.current.running).toStrictEqual([])
    expect(result.current.runningChildItems).toStrictEqual([])
    expect(result.current.runningChildren).toBe(0)
    expect(result.current.runningCount).toBe(0)
    expect(result.current.recentlyFinished.map((item) => ({ key: item.key, kind: item.kind, status: item.status })))
      .toStrictEqual([{ key: 'span-b-to-c', kind: 'agent', status }])
  })
})
