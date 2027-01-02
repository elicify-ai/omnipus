import { act, cleanup, fireEvent, render, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ToolCall } from '@/lib/api'
import { getMessages, useChatStore } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { page, pos, STAMP } from '../../../../tests/chat-history-paging/fixtures'
import { reopenFixtureHistory } from '../../../../tests/chat-history-paging/reopen-fixture-history'
import { ToolCallBadge } from '../ToolCallBadge'
import { BashOutputBlock } from './BashOutput'
import { GenericToolCall } from './GenericToolCall'
import { renderHistoricalToolCall } from './HistoricalToolCallBlock'

const grepArgs = { pattern: 'argument-marker' }
const bashArgs = { command: 'printf command-marker', cwd: 'argument-marker' }
const output = 'result-marker'
const error = 'error-marker'
const callId = 'compact-cancelled-call'

beforeEach(() => {
  useChatPreferencesStore.getState().setDetailLevel('normal')
})

afterEach(() => {
  cleanup()
  useChatPreferencesStore.setState(useChatPreferencesStore.getInitialState(), true)
})

// Notifications spec §12.2 L6 / S-65: the name only, except for the exact
// word "Cancelled" on a confirmed cancellation. No detail or expansion (#1604).
function expectCompactLine(container: HTMLElement, label: string, cancelled: boolean) {
  const view = within(container)
  const line = view.getByTestId('tool-call-compact-line')
  expect(within(line).getByText(label, { exact: true }), 'tool name is visible').toBeVisible()
  const exactText = cancelled ? new RegExp(`^${label}\\s*Cancelled$`) : new RegExp(`^${label}$`)
  expect(container, 'all row text, including any leaked command, arguments, or result').toHaveTextContent(exactText)
  if (cancelled) {
    expect(within(line).getByText('Cancelled', { exact: true }), 'exact cancellation label is visible').toBeVisible()
  }
  expect(view.queryByRole('button', { hidden: true }), 'no disclosure button').toBeNull()
  expect(container.querySelector('[aria-expanded], details, summary'), 'no expandable region or trigger').toBeNull()
  fireEvent.click(line)
  expect(container, 'clicking the compact line cannot reveal any detail').toHaveTextContent(exactText)
}

const callers = [
  {
    caller: 'GenericToolCall',
    label: 'Grep',
    renderCall: (status: ToolCall['status']) => (
      <GenericToolCall
        toolName="grep"
        args={grepArgs}
        result={status === 'running' ? undefined : output}
        error={status === 'error' ? error : undefined}
        isError={status === 'error'}
        status={status === 'cancelled' ? { type: 'incomplete', reason: 'cancelled' }
          : status === 'running' ? { type: 'running' } : { type: 'complete' }}
      />
    ),
  },
  {
    caller: 'BashOutput',
    label: 'bash',
    renderCall: (status: ToolCall['status']) => (
      <BashOutputBlock
        toolName="bash"
        args={bashArgs}
        result={status === 'running' ? null : output}
        error={status === 'error' ? error : undefined}
        isRunning={status === 'running'}
        isError={status === 'error'}
        isCancelled={status === 'cancelled'}
      />
    ),
  },
  {
    caller: 'ToolCallBadge',
    label: 'Grep',
    renderCall: (status: ToolCall['status']) => (
      <ToolCallBadge toolCall={{
        id: callId,
        call_id: callId,
        tool: 'grep',
        params: grepArgs,
        status,
        result: status === 'running' ? undefined : output,
        error: status === 'error' ? error : undefined,
      }} />
    ),
  },
]

describe.each(callers)('$caller at Normal', ({ label, renderCall }) => {
  it('shows only the tool name and Cancelled, with no way to expand the row', () => {
    const { container } = render(renderCall('cancelled'))
    expectCompactLine(container, label, true)
  })

  it.each(['running', 'success', 'error'] as const)('shows exactly the tool name for status %s', (status) => {
    const { container } = render(renderCall(status))
    expectCompactLine(container, label, false)
  })
})

it('BashOutput at Normal shows bash and Cancelled even when the stopped call has no result', () => {
  const { container } = render(
    <BashOutputBlock toolName="bash" args={bashArgs} result={null} isRunning={false} isCancelled />,
  )
  expectCompactLine(container, 'bash', true)
})

it('BashOutput at Normal still shows only bash while running with the cancel flag set', () => {
  const { container } = render(
    <BashOutputBlock toolName="bash" args={bashArgs} result={null} isRunning isCancelled />,
  )
  expectCompactLine(container, 'bash', false)
})

// Chat history paging spec D16 / B52 / T40 / FR-026: the same tool identity
// and confirmed Cancelled outcome must be visible live and after reopening.
describe('live and reopened history show the same cancelled line at Normal', () => {
  const sessionId = 'compact-cancelled-session'

  beforeEach(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.getState().setActiveSession(sessionId, 'mia')
  })

  afterEach(() => {
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useChatStore.setState(useChatStore.getInitialState(), true)
    vi.unstubAllGlobals()
  })

  it('shows exactly Grep and Cancelled after a live result confirms the call stopped', () => {
    const address = { session_id: sessionId, tool: 'grep', call_id: callId }
    const call = () => useChatStore.getState().sessionsById[sessionId]?.toolCalls[callId]
    act(() => {
      useChatStore.getState().handleFrame({ ...address, type: 'tool_call_start', params: grepArgs })
    })
    expect(call(), 'the live start is processed before cancellation').toMatchObject({ id: callId, status: 'running' })
    act(() => {
      useChatStore.getState().handleFrame({ ...address, type: 'tool_call_result', status: 'cancelled', result: null })
    })
    const cancelled = call()
    if (!cancelled) throw new Error('The live store did not retain the stopped call')
    expect(cancelled).toMatchObject({ id: callId, tool: 'grep', status: 'cancelled', params: grepArgs })
    const { container } = render(<ToolCallBadge toolCall={cancelled} />)
    expectCompactLine(container, 'Grep', true)
  })

  it('shows exactly Grep and Cancelled from the saved call loaded by the real history store', async () => {
    const saved = page([{
      id: callId,
      type: 'tool_call',
      agent_id: 'mia',
      timestamp: STAMP,
      history_position: pos(1),
      turn_id: 'compact-cancelled-turn',
      tool_calls: [{
        id: callId, tool: 'grep', status: 'cancelled', parameters: grepArgs, content_state: 'full',
      }],
    }], { sessionId, rows: 1 })
    const reads = await reopenFixtureHistory(useChatStore, sessionId, saved)
    expect(reads.map(read => read.split('?')[0]), 'the history path fetched the addressed saved page').toEqual([
      `GET /api/v1/sessions/${sessionId}/messages`,
    ])
    const bucket = useChatStore.getState().sessionsById[sessionId]
    expect(bucket?.history.readerPositions, 'the saved page was committed').toEqual([pos(1)])
    expect(bucket.toolCalls[callId], 'the replay cannot get its outcome from a live call').toBeUndefined()
    const calls = getMessages(bucket).flatMap(message => message.tool_calls ?? [])
    expect(calls, 'one saved call keeps the same identity and confirmed state').toMatchObject([
      { id: callId, tool: 'grep', status: 'cancelled', params: grepArgs },
    ])
    const { container } = render(<>{renderHistoricalToolCall({
      tc: calls[0],
      callId,
      activeSessionId: sessionId,
      historyPosition: pos(1),
      inlineEvents: undefined,
      verboseChatEnabled: false,
      goalRecordEmpty: false,
      liteMode: false,
    })}</>)
    expectCompactLine(container, 'Grep', true)
  })
})
