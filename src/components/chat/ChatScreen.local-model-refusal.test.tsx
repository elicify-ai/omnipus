import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act } from '@testing-library/react'
import { AT, SID, bucket, feed, lines, mount, reset } from '../../../tests/helper-model-notices/harness'
import { entry, page, pos, replay, snapshot } from '../../../tests/chat-history-paging/fixtures'
import { getMessages } from '@/store/chat'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import type { CatchUpCompleteFrame, DoneFrame, ErrorFrame, ReplayErrorFrame, SessionStateFrame, UserMessageFrame } from '@/lib/api/generated/asyncapi-types'
import { llmErrorMessageVariants, llmErrorUserMessages } from '@/lib/api/generated/llm-error-messages'

// Row 11 (FR-9/FR-11): the server selects the variant, not the code's default.
const refusal = llmErrorMessageVariants.model_unavailable!.no_reply
const input = 'Keep this message when a picked model cannot answer.'
const userMessage: UserMessageFrame = { type: 'user_message', session_id: SID, id: 'local-refused-user', content: input, timestamp: AT }
const typedError = { code: 'model_unavailable', message: refusal, retryable: false } as const

beforeEach(() => {
  expect(refusal, 'the no_reply catalogue variant exists').toMatch(/\S/)
  expect(refusal).not.toBe(llmErrorUserMessages.model_unavailable)
  expect(refusal).not.toMatch(/\b(?:reply|answer)\b/i)
  reset()
  useChatPreferencesStore.setState({ verboseChatEnabled: false })
})
afterEach(() => {
  reset()
  vi.unstubAllGlobals()
})

function expectVisibleOnce(container: HTMLElement, sentence: string, context: string) {
  const matches = lines(container, sentence)
  // Surface the rendered text in the assertion diagnostic rather than only
  // reporting zero matches when the UI has substituted the ordinary copy.
  expect(matches.map(el => el.textContent), `${context}; rendered chat: ${container.textContent}`).toEqual([sentence])
  expect(matches[0]).toBeVisible()
}

it('shows the short refusal from a typed live error and keeps the user message', async () => {
  let rendered!: ReturnType<typeof mount>
  await act(async () => { rendered = mount() })
  feed(userMessage)
  expectVisibleOnce(rendered.container, input, 'instrument: the live user message is visible before the refusal')
  const live: ErrorFrame = { type: 'error', session_id: SID, message: refusal, payload: { llm_error: typedError } }
  feed(live)
  expectVisibleOnce(rendered.container, input, 'the refused input stays visible')
  expectVisibleOnce(rendered.container, refusal, 'show the server’s no-reply sentence live')
})

it('shows the same short refusal from saved replay on a cold reload and keeps the user message', async () => {
  let rendered!: ReturnType<typeof mount>
  await act(async () => { rendered = mount() })
  expect(lines(rendered.container, input)).toEqual([])
  expect(lines(rendered.container, refusal)).toEqual([])
  expect(bucket() ? getMessages(bucket()) : []).toEqual([])

  const userRow = entry(1, { id: userMessage.id, content: input, timestamp: AT })
  const errorRow = entry(2, { id: 'local-refusal-transcript', type: 'system', role: 'system', status: 'error', content: refusal, timestamp: AT })
  const header = snapshot(page([userRow, errorRow], { sessionId: SID }))
  const saved: ReplayErrorFrame = {
    type: 'replay_error', session_id: SID, entry_id: errorRow.id, kind: 'error',
    history_origin: { position: pos(2), entry_id: errorRow.id },
    timestamp: AT, message: refusal, payload: { llm_error: typedError },
  }
  const state: SessionStateFrame = { type: 'session_state', session_id: SID, user_id: 'chat-person', pending_approvals: [], emitted_at: AT, history_state: { status: 'available' } }
  const done: DoneFrame = { type: 'done', session_id: SID, stats: { frames_emitted: 2 } }
  const complete: CatchUpCompleteFrame = { type: 'catch_up_complete', session_id: SID, mode: 'snapshot', seq: header.seq, boot_id: header.boot_id }
  feed(header, state, replay(userRow, SID), saved, done, complete)
  expect(bucket().history.historyLoaded, 'instrument: the snapshot commits instead of rejecting invalid history').toBe(true)
  expectVisibleOnce(rendered.container, input, 'saved history contains the refused input')
  expectVisibleOnce(rendered.container, refusal, 'show the stored no-reply sentence after reload')
})
