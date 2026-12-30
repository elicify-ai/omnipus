// #2487, snapshot attach refusal: confirmed history, one existing notice, and
// the same live answer. Real app route, WsConnection, reducer, and ChatScreen;
// only the HTTP and WebSocket servers are scripted.
import { act, screen, waitFor, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { ErrorFrame, ServerFrame } from '@/lib/api/generated/asyncapi-types'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import { sendFrames } from '../../../tests/chat-history-paging/application'
import { deferred, entry, page, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { json, MAIN_ID, TestSocket } from '../../../tests/l1-room-ui/harness'
import { mountStage1App, resetStage1App, settledMainChat, Stage1Network, stopStage1App } from '../../../tests/l1-room-ui/stage1-harness'

// The ruling preserves the existing gateway save refusal copy and ErrorFrame.
const REFUSAL = "Sorry, I couldn't save this chat. Repair the storage and restart Omnipus, then send your message again."
const SAVED = 'This question was saved before opening.'
const PREFIX = 'Here is the existing answer.'
const TAIL = ' It keeps going.'
const BOOT = 'history-boot'
const ANSWER = 'save-refusal-2487-answer'
let caseOrdinal = 0
const FIRST_CUT = 100
const FALLBACK_CUT = 120
const source = entry(1, { id: 'save-refusal-2487-saved', content: SAVED })
const history = page([source], { sessionId: MAIN_ID })
const notice: ErrorFrame = { type: 'error', session_id: MAIN_ID, message: REFUSAL }
let network: Stage1Network | undefined
let initialRest: ReturnType<typeof deferred<Response>> | undefined

async function openTab() {
  resetStage1App()
  // Let the real workspace click choose/attach the main chat on a fresh socket.
  act(() => useSessionStore.setState({ activeSessionId: null }))
  vi.stubGlobal('ResizeObserver', undefined)
  network = new Stage1Network()
  // Reconnecting reports the outage to the existing HTTP endpoint.
  network.respond('POST', '/api/v1/client-events/connection-outage', () => new Response(null, { status: 204 }))
  const held = deferred<Response>()
  initialRest = held
  network.respond('GET', `/api/v1/sessions/${MAIN_ID}/messages`, () => held.promise)
  const { socket } = await mountStage1App(undefined, { initialAttachResponse: 'caller' })
  await settledMainChat(socket, { initialAttachResponse: 'caller' })
  expect(socket.sent).toContainEqual(expect.objectContaining({ type: 'attach_session', session_id: MAIN_ID }))
  return socket
}

afterEach(async () => {
  initialRest?.resolve(json(history))
  await stopStage1App()
  expect(network?.unexpected, 'the app stayed on the declared provider-free transport').toStrictEqual([])
  initialRest = undefined
  network = undefined
})

function turnToken(turn: string, answer: string, content: string, seq?: number): ServerFrame {
  return { type: 'token', session_id: MAIN_ID, agent_id: 'mia', turn_id: turn, message_id: answer,
    content, ...(seq === undefined ? { replace: true } : { seq }) }
}

async function snapshotReply(socket: TestSocket, cut: number, active?: { turn: string; answer: string }, error?: ErrorFrame) {
  await sendFrames(socket, [
    { ...snapshot(history), seq: cut },
    { type: 'session_state', session_id: MAIN_ID, user_id: 'history-reader', history_state: { status: 'available' },
      pending_approvals: [], emitted_at: STAMP,
      ...(active ? { active_turn: { turn_id: active.turn, agent_id: 'mia', started_at: STAMP } } : {}) },
    replay(source, MAIN_ID),
    { type: 'done', session_id: MAIN_ID }, // Replay boundary, not the end of the actual answer.
    ...(active ? [turnToken(active.turn, active.answer, PREFIX)] : []),
    ...(error && error.seq === undefined ? [error] : []),
    { type: 'catch_up_complete', session_id: MAIN_ID, seq: cut, boot_id: BOOT, mode: 'snapshot' },
    // The real gateway releases held (sequenced) live frames at this boundary.
    ...(error?.seq !== undefined ? [error] : []),
  ])
  // Require real receipt of the complete boundary. A rendered old page alone
  // would otherwise let a rejected replacement / undelivered notice go unseen.
  await waitFor(() => expect(useChatStore.getState().sessionsById[MAIN_ID]?.cursor).toEqual({
    bootId: BOOT, seq: error?.seq ?? cut,
  }))
}

async function reconnect(socket: TestSocket) {
  await act(async () => socket.close(1006))
  await waitFor(() => expect(TestSocket.instances).toHaveLength(2), { timeout: 5000 })
  const next = TestSocket.instances[1]!
  await act(async () => next.open())
  await waitFor(() => expect(next.sent).toContainEqual(expect.objectContaining({
    type: 'attach_session', session_id: MAIN_ID, boot_id: BOOT, since_seq: FIRST_CUT,
  })))
  return next
}

const transcript = () => within(screen.getByRole('region', { name: 'Conversation history' }))
const answerRow = (id: string) => transcript().queryAllByTestId('assistant-message')
  .find(row => row.getAttribute('data-message-id') === id)

function expectOneNoticeAfterHistory() {
  const saved = transcript().getByText(SAVED, { exact: true })
  const notices = transcript().queryAllByText(REFUSAL, { exact: true })
  // Count and order are both required; keep driving the answer if one fails.
  expect.soft(notices, 'show the existing save refusal exactly once, in this chat').toHaveLength(1)
  if (notices.length === 1) {
    expect.soft(saved.compareDocumentPosition(notices[0]!) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the confirmed transcript is drawn before the attach notice').toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  }
}

it('opens an idle chat with one save notice and draws only one after a same-tab snapshot reconnect', async () => {
  const socket = await openTab()
  await snapshotReply(socket, FIRST_CUT, undefined, notice)
  expectOneNoticeAfterHistory()
  expect(screen.queryByTestId('stop-btn')).not.toBeInTheDocument()

  const next = await reconnect(socket)
  // A journal gap legitimately requests another snapshot of the same chat.
  // The repeated attach notice must not turn into a second visible row.
  await snapshotReply(next, FALLBACK_CUT, undefined, notice)
  expectOneNoticeAfterHistory()
  expect(transcript().getAllByText(SAVED, { exact: true })).toHaveLength(1)
})

it.each([false, true])('while opening a running answer, only a sequenced refusal ends it (sequenced=%s)', async (sequenced) => {
  const turn = `save-refusal-2487-turn-${++caseOrdinal}`
  const answer = `${ANSWER}-${caseOrdinal}`
  const active = { turn, answer }
  const socket = await openTab()
  await snapshotReply(socket, FIRST_CUT, active)
  expect(await screen.findByTestId('stop-btn'), 'instrument: real session state and token opened an actual Stop control').toBeEnabled()
  expect(answerRow(answer), 'instrument: the active answer was drawn under its wire message identity').toHaveTextContent(PREFIX)

  const next = await reconnect(socket)
  // Keep the text identical: attach phase + lack of sequence, not wording,
  // distinguish the opening notice from a genuine terminal save error.
  const error = sequenced ? { ...notice, seq: FALLBACK_CUT + 1 } : notice
  await snapshotReply(next, FALLBACK_CUT, active, error)
  expectOneNoticeAfterHistory()
  if (sequenced) {
    expect(screen.queryByTestId('stop-btn'), 'a genuine sequenced error still ends the same live answer').not.toBeInTheDocument()
    return
  }
  expect.soft(screen.queryByTestId('stop-btn'), 'a snapshot-only refusal must leave Stop available').toBeEnabled()
  await sendFrames(next, [turnToken(turn, answer, TAIL, FALLBACK_CUT + 1)])
  await waitFor(() => expect(useChatStore.getState().sessionsById[MAIN_ID]?.cursor?.seq).toBe(FALLBACK_CUT + 1))
  const continued = answerRow(answer)
  expect.soft(continued, 'the next token continues the very same answer, not a new message').toHaveTextContent(PREFIX + TAIL)
  expect.soft(continued, 'the snapshot notice must not replace or be embedded in that answer').not.toHaveTextContent(REFUSAL)
  expectOneNoticeAfterHistory()
})
