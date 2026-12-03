// bound-send-frames.ts: #1428 step 2 frames that are fully consumed BEFORE the
// chat reducer, so the reducer must recognise them instead of counting them
// as unknown (chatUnknownFrameType). Own pre-switch handler
// (mail-panel-observer-frames.ts pattern): the main switch in
// slices/frames.ts::handleFrame is a grandfathered budget entry.
//
// #1928: cancel_idle (#1841, spec C r9 4.14) and tool_result_projection
// (ADR-066 D5) are consumed here too, so neither reaches the reducer's
// unknown-frame branch any more.

import { generateId } from '@/lib/constants'
import type { ChatMessage, ChatStore, SessionChatState } from '../types'
import { getMessages } from '../messages'
import { applyMessageArray } from '../session'

type Frame = Parameters<ChatStore['handleFrame']>[0]
type WithBucket = (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void

/**
 * The web client's answer to an accepted Stop or `/cancel` that found nothing
 * running (#1841). The same words the messenger command replies with
 * (pkg/commands/cmd_cancel.go, "Nothing to stop.") and the help page promises.
 */
export const CANCEL_IDLE_TEXT = 'Nothing to stop.'

/** Returns true when the frame was already handled outside the reducer. */
export function handleBoundSendFrame(frame: Frame, withBucket: WithBucket): boolean {
  switch (frame.type) {
    // server_capabilities (spec 4.10): decides the socket's send capability in lib/ws.ts::WsConnection (onmessage sniff, _decideCapability).
    // send_refused (spec 4.8): withdraws the refused message in lib/bound-send.ts::observeBoundSendFrame (onSendRefused).
    // command_received (spec 4.7): confirms the command record in lib/bound-send.ts::observeBoundSendFrame (onCommandReceived).
    case 'server_capabilities':
    case 'send_refused':
    case 'command_received':
      return true
    // cancel_idle (#1841, spec C r9 4.14): one local line in that chat. It is
    // sent only to the connection that asked, never journaled or replayed, so
    // the line is not saved either. N-4: never a "Not stopped" notice; the
    // turn state is untouched (nothing was running).
    case 'cancel_idle': {
      const line: ChatMessage = { id: generateId(), role: 'system', content: CANCEL_IDLE_TEXT, timestamp: new Date().toISOString(), status: 'done' }
      withBucket(frame.session_id, (bucket) => applyMessageArray([...getMessages(bucket), line], bucket))
      return true
    }
    // tool_result_projection (ADR-066 D5): the model's copy of an already
    // shown tool result was capped or emptied. The chat keeps showing the full
    // result it received, so nothing changes on screen; the contract's
    // Verbose-only recall mark has no decided design yet (#1928). Consumed
    // deliberately, so it is not reported as an unknown frame.
    case 'tool_result_projection':
      return true
    default:
      return false
  }
}
