// #1229 OPEN-2 (check-grok-2026-12-16.md): the unit tests stop at "replay emits
// no tool_call_result frame for a parked call" and never show what the person
// sees. This test feeds the REAL chat store the frame sequence a replay of a
// parked AskUserQuestion produces: one tool_call_start and NO tool_call_result.
// It asserts the stored call is in progress and the badge reads "Running...",
// never "Failed".
//
// Oracle (CA ruling 06:26Z 16 Dec 2026 and CA yes 09:09Z): a parked card is
// WAITING, not failed; the chip stays in progress until the answer arrives.
// Labels come from src/lib/toolStatusConfig.tsx, getToolBadgeStatusConfig:
//   case 'running' -> label 'Running...'   (toolStatusConfig.tsx:112-121)
//   case 'error'   -> label 'Failed'       (toolStatusConfig.tsx:128-131)
// and are pinned independently in src/lib/toolStatusConfig.test.tsx
// (the running and error label rows of the getToolBadgeStatusConfig describe block). No expected value here is
// read off the store's output.
import { describe, it, expect, beforeEach } from 'vitest'
import { act } from 'react'
import { useChatStore } from '../../chat'
import { useSessionStore } from '../../session'
import { getToolBadgeStatusConfig } from '../../../lib/toolStatusConfig'

const SID = 'sess-parked-start-no-result'
const CALL = 'ask-park-1'

describe('chat store: replay of a parked AskUserQuestion (start frame, no result frame)', () => {
  beforeEach(() => {
    act(() => {
      useChatStore.setState({
        sessionsById: {},
        messages: [],
        isStreaming: false,
        isReplaying: false,
        toolCalls: {},
        toolCallOrder: [],
        textAtToolCallStart: {},
      })
      useSessionStore.setState({ activeSessionId: SID })
    })
  })

  it('stores the call as running and its badge reads "Running...", not "Failed"', () => {
    act(() => {
      const chat = useChatStore.getState()
      chat.handleFrame({
        type: 'replay_message', id: 'm-user', role: 'user', content: 'please deploy the feature',
        timestamp: '2026-12-16T06:00:00Z', session_id: SID,
      })
      chat.handleFrame({
        type: 'replay_message', id: 'm-asst', role: 'assistant', content: 'Let me confirm the scope first.',
        agent_id: 'mia', timestamp: '2026-12-16T06:00:01Z', session_id: SID,
      })
      // The whole replay of the parked call: a start frame and NO result frame.
      chat.handleFrame({
        type: 'tool_call_start', call_id: CALL, tool: 'AskUserQuestion', agent_id: 'mia',
        params: { questions: [] }, session_id: SID,
      })
    })

    const stored = useChatStore.getState().toolCalls[CALL]
    expect(stored, 'the parked call must still have a chip (a stored row)').toBeDefined()
    expect(stored?.status, 'a start with no result is in progress, not an error').toBe('running')

    // What the person reads: the badge config for the stored status.
    const badge = getToolBadgeStatusConfig(stored!.status as 'running' | 'success' | 'error' | 'cancelled')
    expect(badge.label, 'toolStatusConfig.tsx case running').toBe('Running...')
    expect(badge.label, 'toolStatusConfig.tsx case error is the red chip #1229 reports').not.toBe('Failed')
  })
})
