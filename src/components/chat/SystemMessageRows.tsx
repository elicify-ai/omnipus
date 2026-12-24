import { MessagePrimitive, useMessage } from '@assistant-ui/react'
import { useChatStore } from '@/store/chat'
import { useSessionStore } from '@/store/session'
import type { ChatMessage } from '@/store/chat/types'
import { runningTurnId } from '@/lib/running-turn-id'
import { isClearContextMarker } from '@/lib/clearMarker'
import { ClearContextDivider } from './ClearContextDivider'
import { ProviderFallbackNoteLine } from './ProviderFallbackNoteLine'
import { GoalOutcomeRow } from './GoalOutcomeRow'
import { HelperEventRow } from './HelperEventRow'

/** Shared by the live, virtualized and standalone system-message paths. */
export function OutcomeMessageContent({ message }: { message: ChatMessage }) {
  if (message.goalOutcome) return <GoalOutcomeRow outcome={message.goalOutcome} />
  if (message.helperEvent) {
    return (
      <HelperEventRow
        event={message.helperEvent}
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

/** Live AssistantUI path; structured payloads remain in the session store. */
export function SystemMessage() {
  const message = useMessage()
  const storeMsg = useChatStore((s) => s.messagesById[message.id])
  // §12.2 L8: the fallback note hides at Normal once its reply has ended.
  const replyRunning = useFallbackNoteReplyRunning(storeMsg?.providerFallbackNote ? storeMsg : undefined)
  if (storeMsg?.goalOutcome) {
    return (
      <MessagePrimitive.Root className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">
        <OutcomeMessageContent message={storeMsg} />
      </MessagePrimitive.Root>
    )
  }
  if (storeMsg?.helperEvent) {
    // HelperEventRow places itself in the composer column (#2059).
    return (
      <MessagePrimitive.Root>
        <OutcomeMessageContent message={storeMsg} />
      </MessagePrimitive.Root>
    )
  }
  if (storeMsg?.providerFallbackNote) {
    return (
      <MessagePrimitive.Root>
        <ProviderFallbackNoteLine
          message={storeMsg.providerFallbackNote.message}
          pickNewModelHint={storeMsg.providerFallbackNote.pickNewModelHint}
          providerSays={storeMsg.providerFallbackNote.providerSays}
          replyRunning={replyRunning}
        />
      </MessagePrimitive.Root>
    )
  }
  if (storeMsg && isClearContextMarker(storeMsg)) {
    return (
      <MessagePrimitive.Root className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">
        <ClearContextDivider messageId={storeMsg.id} content={storeMsg.content ?? ''} />
      </MessagePrimitive.Root>
    )
  }
  // N4 (fix round 3): same rule as VirtualSystemMessageRow's R5 branch — a
  // system row whose record says 'error' renders as the centred error notice
  // on this live AssistantUI path too, never as the neutral grey pill.
  if (storeMsg?.status === 'error') {
    return (
      <MessagePrimitive.Root
        className="flex justify-center py-[var(--space-2)]"
        data-message-role="system"
        data-message-id={storeMsg.id}
      >
        <div className="flex max-w-full flex-wrap items-baseline gap-x-[var(--space-2)] rounded-full bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
          <span>{storeMsg.content}</span>
          <span className="shrink-0 text-[length:var(--type-caption-size)] font-medium">Error</span>
        </div>
      </MessagePrimitive.Root>
    )
  }
  return (
    <MessagePrimitive.Root
      className="flex justify-center py-[var(--space-2)]"
      data-testid={storeMsg?.goalAckGoalId ? 'goal-ack-line' : storeMsg?.browserHandoverNoticeId ? 'browser-handover-notice' : undefined}
    >
      <div className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] rounded-full">
        <MessagePrimitive.Parts>
          {({ part }) => part.type === 'text' ? <span>{part.text}</span> : null}
        </MessagePrimitive.Parts>
      </div>
    </MessagePrimitive.Root>
  )
}

/** Historical/virtualized path, also used when ResizeObserver is unavailable. */
export function VirtualSystemMessageRow({ message }: { message: ChatMessage }) {
  const replyRunning = useFallbackNoteReplyRunning(message.providerFallbackNote ? message : undefined)
  if (message.goalOutcome) {
    return (
      <div data-message-role="system" data-message-id={message.id} className="flex justify-center px-[var(--space-3)] py-[var(--space-2)]">
        <OutcomeMessageContent message={message} />
      </div>
    )
  }
  if (message.helperEvent) {
    // HelperEventRow places itself in the composer column (#2059).
    return (
      <div data-message-role="system" data-message-id={message.id}>
        <OutcomeMessageContent message={message} />
      </div>
    )
  }
  if (message.providerFallbackNote) {
    return (
      <div data-message-role="system" data-message-id={message.id}>
        <ProviderFallbackNoteLine
          message={message.providerFallbackNote.message}
          pickNewModelHint={message.providerFallbackNote.pickNewModelHint}
          providerSays={message.providerFallbackNote.providerSays}
          replyRunning={replyRunning}
        />
      </div>
    )
  }
  if (isClearContextMarker(message)) {
    return <ClearContextDivider messageId={message.id} content={message.content ?? ''} />
  }
  // R5 (fix round 2): a saved system row whose record says 'error' renders
  // as the error notice — the same presentation a live error row gets (its
  // text plus an exact "Error" label in the error colour) — never as the
  // neutral grey pill, which would read as an ordinary completed line and
  // hide the failure at idle. Round 1 B1 made the REST adapter preserve the
  // saved status; this is its presentation half.
  if (message.status === 'error') {
    return (
      <div data-message-role="system" data-message-id={message.id} className="flex justify-center py-[var(--space-2)]">
        <div className="flex max-w-full flex-wrap items-baseline gap-x-[var(--space-2)] rounded-full bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">
          <span>{message.content}</span>
          <span className="shrink-0 text-[length:var(--type-caption-size)] font-medium">Error</span>
        </div>
      </div>
    )
  }
  return (
    <div
      data-message-role="system"
      data-message-id={message.id}
      data-testid={message.goalAckGoalId ? 'goal-ack-line' : message.browserHandoverNoticeId ? 'browser-handover-notice' : undefined}
      className="flex justify-center py-[var(--space-2)]"
    >
      <div className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] bg-[var(--color-surface-2)] px-[var(--space-2-5)] py-[var(--space-1)] rounded-full">
        <span>{message.content}</span>
      </div>
    </div>
  )
}
