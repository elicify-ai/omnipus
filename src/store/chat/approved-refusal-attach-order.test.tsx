// #2310 §2, row C: the gateway wire can contain replay and live results with
// the same ID. The actual chat page must still draw one call entry.
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it } from 'vitest'
import { useChatStore } from '@/store/chat'
import { openHistory, sendFrames, stopHistory } from '../../../tests/chat-history-paging/application'
import { entry, page, pos, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { MAIN_ID } from '../../../tests/l1-room-ui/harness'

const CALL = 'approved-refusal-attach-order'
const TOOL = 'd16_external_boundary'
const REFUSAL = 'Not run: the turn was stopped before this tool call could start.'
let app: Awaited<ReturnType<typeof openHistory>> | undefined

afterEach(async () => {
  await stopHistory(app)
  app = undefined
})

it('draws one call on the attached page when its saved refusal is followed by the held live refusal', async () => {
  const narration = entry(1, { content: 'Run the ordinary fixture call.' })
  app = await openHistory(page([narration], { sessionId: MAIN_ID }))
  const source = entry(2, {
    id: 'saved-refusal', type: 'tool_call', role: 'assistant', content: '', turn_id: 'approved-then-stopped',
    tool_calls: [{
      id: CALL, tool: TOOL, parameters: { step: 'completed' }, status: 'denied', content_state: 'full',
      result: { error: true, text: REFUSAL, reason: 'stop accepted', permanent: true },
    }],
  })
  const historyOrigin = { entry_id: source.id, position: pos(2), turn_id: 'approved-then-stopped' }
  const history = page([narration, source], { sessionId: MAIN_ID, rows: 2 })
  const countRows = () => document.querySelectorAll(`[data-history-tool-row="${CALL}"]`).length
  await sendFrames(app.socket, [
    { ...snapshot(history), seq: 101 },
    { type: 'session_state', session_id: MAIN_ID, user_id: 'history-reader', history_state: { status: 'available' }, pending_approvals: [], emitted_at: STAMP },
    replay(narration, MAIN_ID),
    { type: 'tool_call_start', session_id: MAIN_ID, call_id: CALL, tool: TOOL, params: { step: 'completed' }, agent_id: 'mia', history_origin: historyOrigin },
    { type: 'tool_call_result', session_id: MAIN_ID, call_id: CALL, tool: TOOL, status: 'error', result: source.tool_calls![0].result, agent_id: 'mia', history_origin: historyOrigin },
    { type: 'done', session_id: MAIN_ID },
    { type: 'catch_up_complete', session_id: MAIN_ID, seq: 101, boot_id: 'history-boot', mode: 'snapshot' },
  ])
  // #2313 AC-2: the failed Step discloses the saved refusal on demand.
  const step = await screen.findByRole('button', { name: 'Step failed', expanded: false })
  expect(countRows(), 'the collapsed Step hides the refusal row').toBe(0)
  await userEvent.setup().click(step)
  await waitFor(() => expect(countRows(), 'instrument: the saved refusal is actually rendered').toBe(1))
  await sendFrames(app.socket, [{
    type: 'tool_call_result', session_id: MAIN_ID, seq: 102, agent_id: 'mia',
    call_id: CALL, tool: TOOL, status: 'error', result: REFUSAL, error: REFUSAL,
  }])
  await waitFor(() => expect(useChatStore.getState().sessionsById[MAIN_ID]?.cursor).toStrictEqual({ bootId: 'history-boot', seq: 102 }))
  expect(countRows(), 'the live result updates the one row instead of adding another').toBe(1)
})
