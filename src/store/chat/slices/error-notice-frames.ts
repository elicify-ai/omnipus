import { generateId } from '@/lib/constants'
import {
  getLLMErrorDisplay,
  readEntryIdFromFrame,
  readLLMErrorFromFrame,
  readLLMErrorFromReplayFrame,
  type LLMError,
} from '@/lib/llm-error'
import { useConnectionStore } from '@/store/connection'
import { getMessages } from '../messages'
import { applyMessageArray } from '../session'
import type { ChatMessage, ChatStore, SessionChatState } from '../types'

type Frame = Parameters<ChatStore['handleFrame']>[0]
type WithBucket = (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void

/** Append a non-terminal error notice without changing the reply or turn state. */
export function appendErrorNotice(
  bucket: SessionChatState,
  message: string,
  llmError: LLMError | undefined,
  entryId: string | undefined,
  detail: string | undefined,
  unsavedNotice?: ChatMessage['unsavedNotice'],
): Partial<SessionChatState> {
  const messages = getMessages(bucket)
  if (entryId && messages.some((m) => m.errorEntryId === entryId)) return {}
  const notice: ChatMessage = {
    id: generateId(),
    role: 'assistant',
    content: message,
    timestamp: new Date().toISOString(),
    status: 'error',
    isStreaming: false,
    refusalNotice: true,
    ...(unsavedNotice ? { unsavedNotice } : {}),
    ...(entryId ? { errorEntryId: entryId } : {}),
    ...(llmError
      ? {
          errorCode: llmError.code,
          ...(detail !== undefined ? { errorDetail: detail } : {}),
          ...(llmError.facts ? { errorFacts: llmError.facts } : {}),
        }
      : {}),
  }
  return applyMessageArray([...messages, notice], bucket)
}

/**
 * N4 (fix round 3): an uncoded saved error — a failed background command, a
 * task-chat refusal — is persisted as a role "system", status "error"
 * transcript entry, so the row built from its replay frame must be one too.
 * The production list then draws it through the one system-error notice
 * renderer on every path (live frame, socket-snapshot reload, REST history
 * page) instead of an assistant bubble that carries no error presentation
 * (architect round-3 N4). Same entry-id dedup as `appendErrorNotice`; never
 * `refusalNotice` — that marker is assistant-row bookkeeping (the busy-flag
 * scan already skips system rows by role), and keeping it off also keeps the
 * no-code live-copy adoption (`findLiveCopyOfSavedError`) from matching this
 * row as an assistant refusal bubble.
 */
export function appendSystemErrorNotice(
  bucket: SessionChatState,
  message: string,
  entryId: string | undefined,
  unsavedNotice?: ChatMessage['unsavedNotice'],
): Partial<SessionChatState> {
  const messages = getMessages(bucket)
  if (entryId && messages.some((m) => m.errorEntryId === entryId)) return {}
  const notice: ChatMessage = {
    id: generateId(),
    role: 'system',
    content: message,
    timestamp: new Date().toISOString(),
    status: 'error',
    isStreaming: false,
    ...(unsavedNotice ? { unsavedNotice } : {}),
    ...(entryId ? { errorEntryId: entryId } : {}),
  }
  return applyMessageArray([...messages, notice], bucket)
}

/** Conclusion handling is an operational notice, never evidence that a turn ended. */
export function handleJudgeConclusionErrorFrame(frame: Frame, withBucket: WithBucket): boolean {
  if (frame.type !== 'error' && frame.type !== 'replay_error') return false
  const llmError = frame.type === 'error'
    ? readLLMErrorFromFrame(frame)
    : readLLMErrorFromReplayFrame(frame)
  if (llmError?.code !== 'judge_conclusion_failed') return false
  // FR-040: keep the detail at every level; the Technical details row decides
  // at render time (row L9) whether to show it.
  const { message, detail } = getLLMErrorDisplay(llmError, true)
  // Never guess another session or invoke the global terminal-error sweep.
  if (!frame.session_id) {
    useConnectionStore.getState().setConnectionError(message)
    return true
  }
  const entryId = readEntryIdFromFrame(frame)
  withBucket(frame.session_id, (bucket) => appendErrorNotice(bucket, message, llmError, entryId, detail))
  return true
}
