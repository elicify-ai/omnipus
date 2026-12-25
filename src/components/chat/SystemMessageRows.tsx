import type { ReactNode } from 'react'
import { MessagePrimitive, useMessage } from '@assistant-ui/react'
import { Separator } from '@/components/ui/separator'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import type { ChatMessage } from '@/store/chat/types'
import { runningTurnId } from '@/lib/running-turn-id'
import { isClearContextMarker } from '@/lib/clearMarker'
import { ProviderFallbackNoteLine } from './ProviderFallbackNoteLine'
import { GoalOutcomeRow } from './GoalOutcomeRow'
import { HelperEventRow } from './HelperEventRow'
import { FailedReplyLine, SystemLine } from './SystemLine'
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
function noteLine(message: ChatMessage): { line: SystemLineContent; textTestId?: string } | null {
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
  live,
  replyRunning,
  pillText,
}: {
  message: ChatMessage | undefined
  live: boolean
  replyRunning: boolean
  pillText: ReactNode
}) {
  const Frame = live ? MessagePrimitive.Root : 'div'
  const savedMarks = !live && message ? { 'data-message-role': 'system', 'data-message-id': message.id } : {}
  if (message?.goalOutcome) {
    return (
      <Frame {...savedMarks} className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">
        <OutcomeMessageContent message={message} />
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
  if (message && isClearContextMarker(message)) {
    // A saved /clear marker separates context segments. The reached
    // boundary's Show earlier messages action belongs to HistoryBoundary,
    // not to every marker. The divider carries its own marks, so the saved
    // path draws it with no frame.
    const divider = (
      <div data-message-role="system" data-message-id={message.id}>
        <div data-testid="clear-context-divider" className="flex items-center gap-[var(--space-2)] px-[var(--space-3)] py-[var(--space-2)]">
          <div className="min-w-0 flex-1"><Separator /></div>
          <span className="whitespace-nowrap text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">{message.content ?? ''}</span>
          <div className="min-w-0 flex-1"><Separator /></div>
        </div>
      </div>
    )
    if (!live) return divider
    return <Frame className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">{divider}</Frame>
  }
  // A system row whose record says 'error' renders as the failed-reply line
  // (§11.2 row 1: sign, hidden prefix, text) on both paths, never as the
  // neutral grey pill, which would read as an ordinary completed line and
  // hide the failure at idle (fix rounds 2 and 3).
  if (message?.status === 'error') {
    return (
      <Frame className="py-[var(--space-2)]" data-message-role="system" data-message-id={message.id}>
        <FailedReplyLine message={message} />
      </Frame>
    )
  }
  // §11.2 small notes are grey system lines, not announced (as before).
  // A row's test id, when it has one, sits on the sentence itself.
  const note = message ? noteLine(message) : null
  if (note) {
    return (
      <Frame {...savedMarks}>
        <ChatColumn inset={false}>
          <SystemLine line={note.line} provenance={live ? 'live' : 'history'} liveRegion={false} textTestId={note.textTestId} />
        </ChatColumn>
      </Frame>
    )
  }
  return (
    <Frame
      {...savedMarks}
      data-testid={message?.goalAckGoalId ? 'goal-ack-line' : message?.browserHandoverNoticeId ? 'browser-handover-notice' : undefined}
      className="flex justify-center py-[var(--space-2)]"
    >
      <div className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] rounded-full">
        {pillText}
      </div>
    </Frame>
  )
}

/** Live AssistantUI path; structured payloads remain in the session store. */
export function SystemMessage() {
  const message = useMessage()
  const storeMsg = useChatStore((s) => s.messagesById[message.id])
  // §12.2 L8: the fallback note hides at Normal once its reply has ended.
  const replyRunning = useFallbackNoteReplyRunning(storeMsg?.providerFallbackNote ? storeMsg : undefined)
  return (
    <SystemRow
      message={storeMsg}
      live
      replyRunning={replyRunning}
      pillText={
        <MessagePrimitive.Parts>
          {({ part }) => part.type === 'text' ? <span>{part.text}</span> : null}
        </MessagePrimitive.Parts>
      }
    />
  )
}

/** Historical/virtualized path, also used when ResizeObserver is unavailable. */
export function VirtualSystemMessageRow({ message }: { message: ChatMessage }) {
  const replyRunning = useFallbackNoteReplyRunning(message.providerFallbackNote ? message : undefined)
  return <SystemRow message={message} live={false} replyRunning={replyRunning} pillText={<span>{message.content}</span>} />
}
