import { afterEach, expect, it } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ErrorFrame, ReplayErrorFrame } from '@/lib/api/generated/asyncapi-types'
import { llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'
import { getMessages, useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { MAIN_ID } from '../../../tests/l1-room-ui/harness'
import { entry, page, pos, replay, snapshot, STAMP } from '../../../tests/chat-history-paging/fixtures'
import { openHistory, sendFrames, sentMessages, stopHistory } from '../../../tests/chat-history-paging/application'

const input = 'Keep this message when the local provider cannot answer.'
const general = llmErrorUserMessages.provider_error
const unreachable = llmErrorUserMessages.network
const contextLength = llmErrorUserMessages.context_window_unknown
let app: Awaited<ReturnType<typeof openHistory>> | undefined

afterEach(async () => { await stopHistory(app); app = undefined })

it.each([
  { code: 'provider_error', sentence: general, retryable: false },
  { code: 'network', sentence: unreachable, retryable: true },
] as const)('shows $code once, keeps the sent message in chat, and leaves the composer ready', async ({ code, sentence, retryable }) => {
  app = await openHistory(page([], { sessionId: MAIN_ID }), { sendOrigin: true })
  expect(useConnectionStore.getState().connection?.sendCapability, 'the gateway supports sending from this chat').toBe('supported')
  const user = userEvent.setup()
  const composer = screen.getByRole('combobox', { name: 'Message input' })
  await waitFor(() => expect(composer, 'the composer is ready after opening history').toBeEnabled())
  await user.type(composer, input)
  expect(composer).toHaveValue(input)
  expect(composer, 'plain text leaves suggestions closed').toHaveAttribute('aria-expanded', 'false')
  await user.keyboard('{Enter}')
  const sends = sentMessages(app.socket)
  expect(sends.map(frame => frame.content), 'the real composer submitted the exact text once').toEqual([input])
  expect(sends[0]?.session_id).toBe(MAIN_ID)
  expect(composer, 'the submitted text was cleared before the provider outcome').toHaveValue('')

  const live: ErrorFrame = { type: 'error', session_id: MAIN_ID, message: sentence, payload: { llm_error: { code, message: sentence, retryable } } }
  await sendFrames(app.socket, [live])
  expect(await screen.findByText(sentence, { exact: true })).toBeVisible()
  expect(screen.getAllByText(sentence, { exact: true })).toHaveLength(1)
  expect(screen.queryByText(contextLength, { exact: true })).not.toBeInTheDocument()
  await waitFor(() => {
    const sent = screen.getAllByText(input, { exact: true })
    expect(sent).toHaveLength(1)
    expect(sent[0]).toBeVisible()
    expect(composer).toHaveValue('')
    expect(composer).toBeEnabled()
    expect(composer).not.toHaveAttribute('readonly')
  })
  expect(getMessages(useChatStore.getState().sessionsById[MAIN_ID]).filter(m => m.role === 'assistant' && m.status !== 'error' && m.content)).toEqual([])
  expect(sentMessages(app.socket)).toEqual(sends)
})

it.each([
  { code: 'provider_error', sentence: general },
  { code: 'context_window_unknown', sentence: contextLength },
] as const)('shows the saved $code once when reopening the chat', async ({ code, sentence }) => {
  app = await openHistory(page([], { sessionId: MAIN_ID }))
  expect(screen.queryByText(sentence, { exact: true })).not.toBeInTheDocument()
  expect(useConnectionStore.getState().connection?.send({ type: 'attach_session', session_id: MAIN_ID, since_seq: 100, boot_id: 'history-boot' })).toBe(true)
  const original = entry(1, { id: 'local-size-input', role: 'user', content: input })
  const refusal = entry(2, { id: 'local-size-refusal', type: 'system', role: 'system', status: 'error', content: sentence })
  const history = page([original, refusal], { sessionId: MAIN_ID })
  const saved: ReplayErrorFrame = {
    type: 'replay_error', session_id: MAIN_ID, entry_id: refusal.id, kind: 'error',
    history_origin: { position: pos(2), entry_id: refusal.id },
    timestamp: STAMP, message: sentence, payload: { llm_error: { code, message: sentence, retryable: false } },
  }
  await sendFrames(app.socket, [
    { ...snapshot(history), seq: 200 },
    { type: 'session_state', session_id: MAIN_ID, user_id: 'history-reader', history_state: { status: 'available' }, pending_approvals: [], emitted_at: STAMP },
    replay(original, MAIN_ID), saved, { type: 'done', session_id: MAIN_ID },
    { type: 'catch_up_complete', session_id: MAIN_ID, boot_id: 'history-boot', seq: 200, mode: 'snapshot' },
  ])
  await waitFor(() => expect(useChatStore.getState().sessionsById[MAIN_ID]?.cursor).toEqual({ bootId: 'history-boot', seq: 200 }))
  expect(await screen.findByText(sentence, { exact: true })).toBeVisible()
  expect(screen.getAllByText(sentence, { exact: true })).toHaveLength(1)
  expect(screen.getByText(input, { exact: true })).toBeVisible()
  expect(sentMessages(app.socket)).toEqual([])
})
