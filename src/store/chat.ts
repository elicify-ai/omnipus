

import { syncChatForeground, useChatStore } from './chat/store'
import { useConnectionStore } from '@/store/connection'

import {
  useSessionStore,
  registerChatSetReplaying,
  registerChatResetForReplay,
  registerGetSessionCursor,
  registerChatClearPendingAutoApprove,
  registerChatAbandonPendingFirstSend,
  registerReadPendingFirstSend,
  registerIsSessionReplaying,
  registerChatDropQueuedForDeletedChat,
} from '@/store/session'

import { registerSyncChatForeground } from '@/store/session'
import { registerOmnipusWorkflowSender } from '@/store/omnipusChat'

// Register callbacks with the session store to break circular imports.
registerChatSetReplaying((value) => useChatStore.getState().setReplaying(value))

registerChatResetForReplay((sessionId) => useChatStore.getState().resetSessionForReplay(sessionId))

// No session store read at import: the store starts with activeSessionId null,
// so null is the same starting point, and importing this module must not
// depend on another store being constructed (or mocked) first.
let previousHistorySession: string | null = null
registerSyncChatForeground(() => {
  const current = useSessionStore.getState().activeSessionId
  if (previousHistorySession && previousHistorySession !== '__pending' && previousHistorySession !== current) useChatStore.getState().releaseSessionHistory(previousHistorySession)
  previousHistorySession = current
  syncChatForeground()
  // #1428: a message queued for this chat waits until the chat is open; open
  // now, so release it (nothing happens when nothing waits or while offline).
  if (current && current !== '__pending' && useConnectionStore.getState().isConnected) {
    useChatStore.getState().drainOutboundQueue()
  }
})

// omnipus-system-agent K8: the Omnipus entry's workflow-start message goes
// out through the ordinary send (src/store/omnipusChat.ts).
registerOmnipusWorkflowSender((content, workflowStart) => useChatStore.getState().sendMessage(content, { workflowStart }))

registerIsSessionReplaying((sessionId) => useChatStore.getState().sessionsById[sessionId]?.isReplaying === true)

// #823 catch-up redesign (BE-DESIGN.md §6.1) — lets session.ts's
// attachToSession read a bucket's cursor without importing the chat store
// directly (same circular-import-break pattern as the three registrations
// above).
registerGetSessionCursor((sessionId) => {
  const bucket = useChatStore.getState().sessionsById[sessionId]
  return bucket?.historyNeedsSnapshot ? null : bucket?.cursor ?? null
})

// ADR-092 UX fix: see session.ts's registerChatClearPendingAutoApprove doc
// comment for why this is not folded into setReplaying/resetForReplay.
registerChatClearPendingAutoApprove(() => useChatStore.getState().setPendingAutoApproveChoice(null))
registerChatAbandonPendingFirstSend(() => useChatStore.getState().abandonPendingFirstSend())
// #1832: a successful chat delete (session.ts pruneSessionDescriptor) drops the
// chat's waiting messages from both queues and marks its "Not sent" rows as a
// deleted chat. A failed or cancelled delete never calls pruneSessionDescriptor.
registerChatDropQueuedForDeletedChat((sessionId) => useChatStore.getState().dropQueuedForDeletedChat(sessionId))
registerReadPendingFirstSend(() => {
  const state = useChatStore.getState()
  const pending = state.pendingFirstSend
  if (!pending) return null
  // Same rule as getPendingFirstSend: a cleared bucket no longer owns the slot.
  // A workspace-setup kickoff uses __pending without a user first-send bubble.
  const bucket = state.sessionsById[pending.sessionId ?? '__pending']
  const ownsBubble = !!bucket && Object.values(bucket.messagesById).some((message) =>
    message.role === 'user' && (message.clientMessageId === pending.clientMessageId || message.id === pending.clientMessageId),
  )
  if (!ownsBubble) return null
  const allowed = ['sending', 'unconfirmed', 'retrying', 'not_saved', 'check_failed', 'saved'] as const
  const status = (allowed as readonly string[]).includes(pending.status)
    ? pending.status as (typeof allowed)[number]
    : 'saved'
  return {
    sessionId: pending.sessionId,
    clientMessageId: pending.clientMessageId,
    text: typeof pending.payload.content === 'string' ? pending.payload.content : '',
    status,
  }
})

// ── Split modules (2026-09-16) ──────────────────────────────────────────────────
//
// api.ts is a barrel: every name below was declared in this file before the
// split and is re-exported here, so no caller had to change. The modules own
// the code; this file owns the public surface.
export * from './chat/frames'
export * from './chat/messages'
export * from './chat/store'
export { selectSessionHistory, emptyHistoryState } from './chat/history'
export type { SessionHistoryState, HistoryActionKind, HistoryPageSizing, HistoryRequestState, SessionHistoryRange, HistorySlice } from './chat/types'
export type { ChatMessage, ClientTruncatedResult, MediaAttachment, OutboundQueueItem, PositionedToolCall, QueuedOutboundMessage, RateLimitEventData, SessionChatState, SubagentSpan, SubagentSpanRunning, SubagentSpanTerminal } from './chat/types'

// F-S8: removed flat→bucket bidirectional sync subscriber.
// Tests now seed sessionsById directly (see resetStores() in test files).
// The subscriber was only needed for test scaffolding that set messages on the flat state;
// that pattern is no longer used.

// Detect direct useSessionStore.setState({activeSessionId: ...}) bypasses (used in tests).
// We intentionally do NOT auto-sync foreground here because it would overwrite flat fields
// (like isStreaming) that tests set directly before switching sessions. Foreground sync
// happens only through the store actions (setActiveSession, attachToSession, startNewSession).
// This comment documents the intentional gap for future maintainers.
