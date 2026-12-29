import { MessagePrimitive, useMessage } from '@assistant-ui/react'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import type { ChatMessage } from '@/store/chat/types'
import { runningTurnId } from '@/lib/running-turn-id'
import { isClearContextMarker } from '@/lib/clearMarker'
import { ProviderFallbackNoteLine } from './ProviderFallbackNoteLine'
import { GoalOutcomeRow } from './GoalOutcomeRow'
import { HelperEventRow } from './HelperEventRow'
import { FailedReplyLine, SavedSystemLine, SystemLine } from './SystemLine'
import { ChatColumn } from './ChatColumn'
import { carrierToSystemLine, type SystemLineContent } from '@/lib/system-line-adapter'
import type { ContextWindowNoticeFrame } from '@/lib/api/generated/asyncapi-types'

/** Shared by the live, virtualized and standalone system-message paths. */
export function OutcomeMessageContent({ message }: { message: ChatMessage }) {
  if (message.goalOutcome) return <GoalOutcomeRow outcome={message.goalOutcome} messageId={message.id} sessionId={message.session_id} />
  if (message.helperEvent) {
    return (
      <HelperEventRow
        event={message.helperEvent}
        messageId={message.id}
        sessionId={message.session_id}
        announce={message.announceHelperEvent}
        pending={message.id.startsWith('repair-pending-')}
      />
    )
  }
  return null
}

/**
 * §12.2 L8 (D75 b): a backup-model note shows at Normal only while its OWN
 * reply runs. A later reply running in the same chat does not bring an
 * earlier note back. A note whose turn is not known, or a running turn that
 * is not known, keeps the chat-wide streaming rule.
 */
function useFallbackNoteReplyRunning(note: ChatMessage | undefined): boolean {
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  return useChatStore((s) => {
    if (!note || !s.isStreaming) return false
    if (!note.turnId) return true
    const sessionId = note.session_id ?? activeSessionId
    const running = runningTurnId(sessionId ? s.sessionsById[sessionId] : undefined)
    return running === null || running === note.turnId
  })
}

/** The §11.2 adapter line of a small note row, or null for any other system row. */
function noteLine(message: ChatMessage): { line: SystemLineContent; testId?: string; textTestId?: string; marksOnLine?: boolean } | null {
  if (message.type === 'context_window_notice' && message.contextWindowNotice) {
    // The adapter reads the entry id, the notice and the time; the other
    // frame fields are carried as the store holds them.
    const carrier: ContextWindowNoticeFrame = {
      type: 'context_window_notice',
      session_id: message.session_id ?? '',
      turn_id: message.turnId ?? '',
      agent_id: message.agentId ?? '',
      entry_id: message.id,
      timestamp: message.timestamp,
      notice: message.contextWindowNotice,
    }
    const line = carrierToSystemLine(carrier)
    return line ? { line } : null
  }
  if (message.browserHandoverNoticeId) {
    const line = carrierToSystemLine({ type: 'browser_handover_notice', session_id: message.session_id ?? '', message_id: message.id, text: message.content ?? '' })
    return line ? { line, textTestId: 'browser-handover-notice' } : null
  }
  if (message.goalAckGoalId) {
    const line = carrierToSystemLine({ type: 'goal_acknowledgement', line_id: message.id, text: message.content ?? '' })
    return line ? { line, textTestId: 'goal-ack-line' } : null
  }
  if (isClearContextMarker(message)) {
    // A saved /clear marker separates context segments. The reached
    // boundary's Show earlier messages action belongs to HistoryBoundary,
    // not to every marker. The marker line itself carries the row's marks
    // on both paths, as the divider did.
    const line = carrierToSystemLine({ type: 'clear_context_divider', line_id: message.id, text: message.content ?? '' })
    return line ? { line, testId: 'clear-context-divider', marksOnLine: true } : null
  }
  return null
}

/**
 * One system row, drawn once for the live and the saved path. The two paths
 * differ only in their outer frame: the live path's frame is the AssistantUI
 * message root, the saved path's a plain element that always carries the
 * `data-message-*` marks (the live frame carries them only on the
 * failed-reply line, as before).
 */
function SystemRow({
  message,
  rowId,
  live,
  replyRunning,
  text,
}: {
  message: ChatMessage | undefined
  rowId: string
  live: boolean
  replyRunning: boolean
  text: string
}) {
  const Frame = live ? MessagePrimitive.Root : 'div'
  const savedMarks = !live && message ? { 'data-message-role': 'system', 'data-message-id': message.id } : {}
  if (message?.goalOutcome) {
    return (
      <Frame {...savedMarks} className="py-[var(--space-2)]">
        {/* In the message column like every other system line, no centred wrapper. */}
        <ChatColumn inset={false}>
          <OutcomeMessageContent message={message} />
        </ChatColumn>
      </Frame>
    )
  }
  if (message?.helperEvent) {
    // HelperEventRow places itself in the composer column (#2059).
    return (
      <Frame {...savedMarks}>
        <OutcomeMessageContent message={message} />
      </Frame>
    )
  }
  if (message?.providerFallbackNote) {
    return (
      <Frame {...savedMarks}>
        <ProviderFallbackNoteLine
          messageId={message.id}
          sessionId={message.session_id}
          message={message.providerFallbackNote.message}
          pickNewModelHint={message.providerFallbackNote.pickNewModelHint}
          providerSays={message.providerFallbackNote.providerSays}
          replyRunning={replyRunning}
        />
      </Frame>
    )
  }
  // §7.5: a server-authored system line (Stop outcome, connection record) is
  // this row, live and after a reload, filtered by its detail level.
  if (message?.systemLine) {
    return (
      <Frame {...savedMarks}>
        <ChatColumn inset={false}>
          <SavedSystemLine message={message} />
        </ChatColumn>
      </Frame>
    )
  }
  // §11.2 small notes (chat shortened, browser handover, goal
  // acknowledgement, clear-context marker) are grey system lines, not
  // announced (as before). The handover and goal test ids sit on the
  // sentence itself; the marker's on the line.
  const note = message ? noteLine(message) : null
  if (note) {
    return (
      <Frame {...(note.marksOnLine ? {} : savedMarks)}>
        <ChatColumn inset={false}>
          <SystemLine
            line={note.line}
            provenance={live ? 'live' : 'history'}
            liveRegion={false}
            testId={note.testId}
            textTestId={note.textTestId}
            dataAttributes={note.marksOnLine && message ? { 'data-message-role': 'system', 'data-message-id': message.id } : undefined}
          />
        </ChatColumn>
      </Frame>
    )
  }
  // A system row whose record says 'error' renders as the failed-reply line
  // (§11.2 row 1: sign, hidden prefix, text) on both paths, never as the
  // neutral grey pill, which would read as an ordinary completed line and
  // hide the failure at idle (fix rounds 2 and 3). It sits in the message
  // column like every other system line, with no centred wrapper.
  if (message?.status === 'error') {
    return (
      <Frame className="py-[var(--space-2)]" data-message-role="system" data-message-id={message.id}>
        <ChatColumn inset={false}>
          <FailedReplyLine message={message} />
        </ChatColumn>
      </Frame>
    )
  }
  // A saved row without text has nothing to say: a sign alone is not a line.
  // After a reload, the record that a hand-back was received arrives so.
  if (text.trim() === '') return null
  // Every other system row (a started chat, the command list, a refused
  // command) is a plain grey info line with no action, on both paths. It was
  // never announced and still is not. The text wraps and is never cut.
  const line = carrierToSystemLine({
    type: 'system_line',
    session_id: message?.session_id ?? '',
    line: { line_id: `system:${rowId}`, line_type: 'info', text, min_level: 'normal', created_at: message?.timestamp ?? '' },
  })
  if (!line) return null
  return (
    <Frame {...savedMarks}>
      <ChatColumn inset={false}>
        <SystemLine line={line} provenance={live ? 'live' : 'history'} liveRegion={false} textLayout="wrap" />
      </ChatColumn>
    </Frame>
  )
}

/** Live AssistantUI path; structured payloads remain in the session store. */
export function SystemMessage() {
  const message = useMessage()
  const storeMsg = useChatStore((s) => s.messagesById[message.id])
  // §12.2 L8: the fallback note hides at Normal once its reply has ended.
  const replyRunning = useFallbackNoteReplyRunning(storeMsg?.providerFallbackNote ? storeMsg : undefined)
  const text = message.content.map((part) => (part.type === 'text' ? part.text : '')).join('')
  return <SystemRow message={storeMsg} rowId={message.id} live replyRunning={replyRunning} text={text} />
}

/** Historical/virtualized path, also used when ResizeObserver is unavailable. */
export function VirtualSystemMessageRow({ message }: { message: ChatMessage }) {
  const replyRunning = useFallbackNoteReplyRunning(message.providerFallbackNote ? message : undefined)
  return <SystemRow message={message} rowId={message.id} live={false} replyRunning={replyRunning} text={message.content ?? ''} />
}
