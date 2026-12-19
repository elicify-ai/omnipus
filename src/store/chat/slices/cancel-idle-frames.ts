// cancel-idle-frames.ts: #2043 HO-14 (contract CancelIdleFrame, #1841). The
// server answers a Stop that found nothing to stop in its chat with
// cancel_idle, sent only to the connection that pressed Stop. Before this
// handler the frame fell through to the reducer's unknown-frame diagnostic
// (chatUnknownFrameType) and the person saw "Stopping..." and then nothing.
//
// Own pre-switch handler (bound-send-frames.ts pattern): the main switch in
// slices/frames.ts::handleFrame is a grandfathered budget entry.
//
// What the frame means here:
//   - no terminal frame is owed for this Stop, so its cancel acknowledgement
//     and post-Stop token guard are settled (a later line in this chat, such
//     as a redirect's "Stopped. Your instruction was not run.", must not be
//     discarded as a late token of the stopped answer);
//   - the chat's busy flag has nothing behind it, so it is released and the
//     Stop control leaves "Stopping..." (useCancelState's reset effect);
//   - the person is told, in the notice region above the composer, that
//     nothing was running (bound-send.ts::SEND_TEXT.nothingStopped).
// The frame is never journaled or replayed, so nothing here survives a reload.

import type { CancelIdleFrame } from '@/lib/api/generated/asyncapi-types'
import { establishNothingStopped } from '../drafts'
import { endTurnState } from '../messages'
import { settleCancelAck } from '../stop-checkpoint'
import type { ChatStore, SessionChatState } from '../types'

type Frame = Parameters<ChatStore['handleFrame']>[0]
type WithBucket = (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void

/**
 * Releases the busy flag of a chat the server reported idle. A message that
 * is still streaming belongs to a turn that started after the server checked
 * (cancel_idle is unsequenced and can arrive after that turn's first token):
 * the flag is then backed and stays.
 */
function releaseIdleBusy(b: SessionChatState): Partial<SessionChatState> {
  if (!b.isStreaming) return {}
  const streamingMessage = b.messageOrder.some((id) => {
    const m = b.messagesById[id]
    return !!m && (m.isStreaming || m.status === 'streaming')
  })
  if (streamingMessage) return {}
  const turn = { activeTurnId: b.activeTurnId, activeTurnAgentId: b.activeTurnAgentId, idleArmedToolCalls: b.idleArmedToolCalls, providerRetryEvent: b.providerRetryEvent }
  endTurnState(turn)
  return { isStreaming: false, ...turn }
}

/** Returns true when the frame was a cancel_idle, applied to its own chat. */
export function handleCancelIdleFrame(frame: Frame, withBucket: WithBucket, maybeDrainNext: () => void): boolean {
  if (frame.type !== 'cancel_idle') return false
  const sid = (frame as CancelIdleFrame).session_id
  settleCancelAck(sid)
  withBucket(sid, releaseIdleBusy)
  establishNothingStopped(sid)
  maybeDrainNext()
  return true
}
