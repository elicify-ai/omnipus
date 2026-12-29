/**
 * ProviderFallbackNoteLine — provider-messages spec §6 (US-5, D12) and
 * notifications spec §11.2 (fallback row): the failover note, drawn by the
 * one system-line renderer as an info line — exact server-assembled text,
 * "Answered by the Fallback model ({X}) because {Y} was unavailable."
 * (never "backup"). For `unavailable_code === 'model_retired'` the line
 * carries the "Pick a new model" action (D12) in place of the saved hint
 * sentence.
 *
 * The note WRAPS (never truncates): its reason is the point of the note and
 * there is no hover tooltip (train 3 hands-on row F6).
 *
 * Notifications spec §7.4: the note quotes why the first model failed
 * (`providerSays`, masked by the server, cut at 300 code points) when the note
 * text does not already carry those words. §12.2 L8 (D75 b): the note shows at
 * every level while its reply runs, and only at Verbose and Debug once the
 * reply has ended (`replyRunning === false`).
 */
import { fallbackNoteToSystemLine } from '@/lib/system-line-adapter'
import { showsDetailRow } from '@/lib/detail-level'
import { useChatPreferencesStore } from '@/store/chatPreferences'
import { useSessionStore } from '@/store/session'
import { ChatColumn } from './ChatColumn'
import { SystemLine, useSystemLineNavigation } from './SystemLine'
import { useConversationKind } from './conversationSource'

export function ProviderFallbackNoteLine({
  messageId,
  sessionId,
  message,
  pickNewModelHint,
  providerSays,
  replyRunning,
}: {
  messageId: string
  /** The chat the note belongs to; the "Pick a new model" action needs it. */
  sessionId?: string
  message: string
  pickNewModelHint?: boolean
  /** §7.4: the provider's own words on why the first model failed. */
  providerSays?: string
  /**
   * §12.2 L8: false once the reply this note belongs to has ended. Undefined
   * when the caller does not know, which keeps the note visible.
   */
  replyRunning?: boolean
}) {
  const detailLevel = useChatPreferencesStore((s) => s.detailLevel)
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const navigate = useSystemLineNavigation()
  // A group chat has no model picker: no Pick a new model link, the saved sentence stays.
  const inRoom = useConversationKind() === 'room'
  if (replyRunning === false && !showsDetailRow(detailLevel, 'L8', { inProgress: false })) return null
  const line = fallbackNoteToSystemLine(messageId, { message, pickNewModelHint, providerSays }, inRoom ? undefined : (sessionId ?? activeSessionId ?? undefined), replyRunning !== false)
  if (line === null) return null
  // #2059 F07: the note sits in the composer's centred column (ChatColumn),
  // not the wider message column, on the live and the history path alike.
  // A saved note is history; it is never announced (§11.1).
  return (
    <ChatColumn inset={false}>
      <div className="min-w-0 py-[var(--space-0-5)]">
        {/* The line element carries the test id and the one 16 px text inset. */}
        <SystemLine line={line} provenance="history" onAction={navigate} testId="provider-fallback-note" textLayout="wrap" />
      </div>
    </ChatColumn>
  )
}
