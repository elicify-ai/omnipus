import type { StoreApi } from 'zustand'
import { produce } from 'immer'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { generateId } from '@/lib/constants'
import { modelChoiceNow, modelChoiceOf, sendToChat } from '@/lib/bound-send'
import { mediaRefURL } from '@/lib/library-attachment'
import type { DraftFile } from '@/store/chat/draft-state'
import type { MessageFrame } from '@/lib/api/generated/asyncapi-types'
import type { WsConnection } from '@/lib/ws'
import { applyMessageArray } from './session'
import { addUnsentItem, canonical, readChatChoice } from './drafts'
import { markAbandonedQueueItems, withoutQueuedMessage } from './queue-target'
import type { ChatMessage, ChatStore, FirstSendStatus, MediaAttachment, PendingFirstSend, SessionChatState } from './types'

// Internal store wiring, not a gateway wire format.
export interface FirstSendContext {
  set: StoreApi<ChatStore>['setState']
  get: StoreApi<ChatStore>['getState']
  withBucket: (sid: string | null, updater: (bucket: SessionChatState) => Partial<SessionChatState>) => void
}

export function findFirstSendMessage(bucket: SessionChatState | undefined, clientMessageId: string): ChatMessage | undefined {
  return bucket && Object.values(bucket.messagesById).find((message) =>
    message.role === 'user' && (message.clientMessageId === clientMessageId || message.id === clientMessageId),
  )
}

export function getPendingFirstSend(state: ChatStore): PendingFirstSend | null {
  const pending = state.pendingFirstSend
  if (!pending) return null
  // A cleared/evicted bucket no longer owns the shared pending slot.
  return findFirstSendMessage(state.sessionsById[pending.sessionId ?? '__pending'], pending.clientMessageId)
    ? pending
    : null
}

/**
 * #1140: the first message was moved into another chat's list (a foreign
 * acknowledgement bound that chat, SF-2/F5), so its saved retry request can no
 * longer be found under the chat id it recorded. Returns the request and the
 * chat now holding the message, or null in every other case (no pending
 * request, request still found, message evicted).
 */
export function findOrphanedFirstSend(state: ChatStore): { pending: PendingFirstSend; holderSessionId: string } | null {
  const pending = state.pendingFirstSend
  if (!pending || getPendingFirstSend(state)) return null
  for (const [sessionId, bucket] of Object.entries(state.sessionsById)) {
    if (findFirstSendMessage(bucket, pending.clientMessageId)) return { pending, holderSessionId: sessionId }
  }
  return null
}

const UNSAVED_FIRST_SEND: ReadonlySet<FirstSendStatus> = new Set<FirstSendStatus>([
  'sending', 'unconfirmed', 'retrying', 'checking_chat', 'check_failed', 'not_saved',
])

/**
 * #1140, per message: a first message that was never confirmed saved, that now
 * sits in a real chat's list (a foreign acknowledgement moved it there), and
 * that is not the owner of the current valid retry request. Independent of the
 * shared pending slot, which a later first send or an abandon can replace.
 */
export function isOrphanedFirstSendMessage(state: ChatStore, message: ChatMessage, sessionId: string): boolean {
  if (message.role !== 'user' || sessionId === '__pending') return false
  if (!message.firstSendStatus || !UNSAVED_FIRST_SEND.has(message.firstSendStatus)) return false
  if (hasFirstSendReceipt(message)) return false
  return getPendingFirstSend(state)?.clientMessageId !== (message.clientMessageId ?? message.id)
}

export const ORPHANED_FIRST_SEND_REFUSAL = 'This message belongs to another chat, send it again.'

/** Retry refuses visibly instead of sending to the chat in front. */
export function refuseOrphanedFirstSendRetry(): void {
  useUiStore.getState().addToast({ message: ORPHANED_FIRST_SEND_REFUSAL, variant: 'error' })
}

/** A bound chat ID alone is not proof that its first user entry was saved. */
export function hasFirstSendReceipt(message: ChatMessage | undefined): boolean {
  return message?.deliveryStatus === 'received' || message?.deliveryStatus === 'working'
}

/**
 * A pending first send always blocks the outbound queue until a correlated
 * receipt (session_started/`message_status`, or recovered catch-up) confirms
 * it. The former `pending.status !== 'unconfirmed'` exception — which let a
 * bound-but-unconfirmed chat drain a queued send — is removed (DEL-F23): the
 * queue waits for a correlated save/recovery, never a legacy ack.
 */
export function firstSendBlocksQueue(state: ChatStore): boolean {
  return !!getPendingFirstSend(state)
}

export function removeFirstSendPlaceholder(bucket: SessionChatState, placeholderId: string): void {
  const placeholder = bucket.messagesById[placeholderId]
  if (placeholder?.role !== 'assistant' || placeholder.content.trim() || placeholder.tool_calls?.length) return
  delete bucket.messagesById[placeholderId]
  bucket.messageOrder = bucket.messageOrder.filter((id) => id !== placeholderId)
}

export function setFirstSendStatus(context: FirstSendContext, pending: PendingFirstSend, status: FirstSendStatus): void {
  const { set, get, withBucket } = context
  if (getPendingFirstSend(get())?.clientMessageId !== pending.clientMessageId) return
  set({ pendingFirstSend: { ...pending, status } })
  withBucket(pending.sessionId ?? '__pending', (bucket) => produce(bucket, (draft) => {
    const message = findFirstSendMessage(draft, pending.clientMessageId)
    if (message) {
      message.firstSendStatus = status
      message.status = status === 'not_saved' ? 'error' : 'done'
      message.deliveryStatus = hasFirstSendReceipt(message) ? 'received' : status === 'not_saved' ? 'failed' : 'sending'
    }
    removeFirstSendPlaceholder(draft, pending.assistantPlaceholderId)
    draft.isStreaming = false
    draft.isReplaying = status === 'checking_chat'
    draft.awaitingCatchUp = status === 'checking_chat'
  }) as Partial<SessionChatState>)
}

/**
 * #1428: how long a sent first message may wait for its receipt before the user
 * is told "Delivery not confirmed". The receipt waits only for the save, not for
 * the AI answer, and the heartbeat closes a dead connection after 60 s at the
 * earliest, so 30 s warns sooner.
 */
export const FIRST_SEND_DELIVERY_DEADLINE_MS = 30_000

/**
 * Call only after the send returned true. Takes the attempt's identity, never the
 * pending record: writing an old copy back would undo a model picked meanwhile.
 * The timer is never cleared. An attempt that was confirmed, abandoned or replaced no longer
 * matches. Signing out, closing the view or switching to another chat does not end an
 * attempt: the timer still marks it "not confirmed", and the unsent notice shows that.
 */
function armFirstSendDeadline(context: FirstSendContext, clientMessageId: string, attemptGeneration: number): void {
  setTimeout(() => {
    const current = getPendingFirstSend(context.get())
    // Retry keeps the message ID, so only the generation tells attempts apart.
    if (current?.clientMessageId !== clientMessageId || current.attemptGeneration !== attemptGeneration) return
    if (current.status !== 'sending' && current.status !== 'retrying') return
    setFirstSendStatus(context, current, 'unconfirmed')
  }, FIRST_SEND_DELIVERY_DEADLINE_MS)
}

/** Recovery acknowledges a saved entry, not an active turn or a usable cursor. */
export function attachRecoveredFirstSend(context: FirstSendContext, sender?: Pick<WsConnection, 'send'>): boolean {
  const pending = getPendingFirstSend(context.get())
  if (!pending?.sessionId) return false
  const { connection, isConnected } = useConnectionStore.getState()
  const attachSender = sender ?? connection
  if (!attachSender || (!sender && !isConnected)) {
    setFirstSendStatus(context, pending, 'check_failed')
    return false
  }
  const attemptGeneration = context.get().firstSendGeneration + 1
  const checking = { ...pending, status: 'checking_chat' as const, attemptGeneration }
  context.set({ firstSendGeneration: attemptGeneration, pendingFirstSend: checking })
  setFirstSendStatus(context, checking, 'checking_chat')
  context.withBucket(pending.sessionId, () => ({
    cursor: null,
    recoveredFirstSend: { clientMessageId: pending.clientMessageId, attemptGeneration, reconciled: false },
  }))
  const sent = attachSender.send({ type: 'attach_session', session_id: pending.sessionId })
  if (!sent) {
    setFirstSendStatus(context, checking, 'check_failed')
    useConnectionStore.getState().setConnectionError('Could not check this chat — reconnect and press Retry.')
  }
  return sent
}

export function startOrdinaryFirstSend(
  context: FirstSendContext,
  outbound: MessageFrame & { client_message_id: string },
  queuedAt: string,
  workspaceId: string | null,
  attachments: MediaAttachment[],
): void {
  const payload = structuredClone(outbound)
  const attemptGeneration = context.get().firstSendGeneration + 1
  const assistantPlaceholderId = generateId()
  const newChatKey = payload.origin?.new_chat_key
  const choice = newChatKey ? readChatChoice(newChatKey).choice : null
  const pending: PendingFirstSend = {
    clientMessageId: payload.client_message_id,
    payload,
    workspaceId,
    attemptGeneration,
    sessionId: null,
    assistantPlaceholderId,
    status: 'sending',
    // Initialize a separate message-owned preference. Later same-chat picks
    // may update it without changing payload or borrowing another chat's choice.
    ...(choice ? { modelChoice: { ...choice } } : {}),
  }
  const sentModel = modelChoiceOf(payload.metadata)
  const user: ChatMessage = {
    id: pending.clientMessageId,
    clientMessageId: pending.clientMessageId,
    session_id: '__pending',
    role: 'user',
    content: payload.content,
    timestamp: queuedAt,
    status: 'done',
    deliveryStatus: 'sending',
    firstSendStatus: 'sending',
    ...(payload.media?.length ? { mediaRefs: [...payload.media] } : {}),
    ...(sentModel ? { sentModel } : {}),
    ...(attachments.length ? { media: structuredClone(attachments) } : {}),
  }
  const assistant: ChatMessage = {
    id: assistantPlaceholderId,
    session_id: '__pending',
    role: 'assistant',
    content: '',
    timestamp: new Date().toISOString(),
    status: 'streaming',
    isStreaming: true,
  }
  // A different, still-pending first send is replaced here: its follow-ups can never be bound now, so hold them (#1833).
  context.set((state) => ({
    pendingFirstSend: pending,
    firstSendGeneration: attemptGeneration,
    ...(state.pendingFirstSend && state.pendingFirstSend.clientMessageId !== pending.clientMessageId
      ? markAbandonedQueueItems(state, state.pendingFirstSend.clientMessageId)
      : {}),
  }))
  context.withBucket('__pending', (bucket) => ({
    ...applyMessageArray([user, assistant], bucket),
    isStreaming: true,
    lastUserMessageAt: Date.now(),
  }))
  useSessionStore.getState().setActiveSession('__pending', payload.agent_id)
  context.get()._validateOutboundFrame(payload, '__pending')
  if (!useConnectionStore.getState().connection?.send(payload)) {
    setFirstSendStatus(context, pending, 'unconfirmed')
    useConnectionStore.getState().setConnectionError('Delivery not confirmed — reconnect and press Retry.')
    return
  }
  armFirstSendDeadline(context, pending.clientMessageId, attemptGeneration)
}

/** The uploaded files of a sent message: its refs, with the names and previews its bubble shows. */
function uploadedFilesOf(refs: readonly string[] | undefined, shown: readonly MediaAttachment[] | undefined): DraftFile[] {
  return (refs ?? []).map((ref, index) => {
    const media = shown?.[index]
    return { kind: 'uploaded', id: ref, ref, workspaceId: null, name: media?.filename ?? ref, mime: media?.contentType ?? '', previewUrl: media?.url ?? mediaRefURL(ref) }
  })
}

/**
 * #1832: chat `sessionId` was deleted while this tab still checked its first
 * message (`checking_chat` / `check_failed`). That record offers Open to the
 * chat, so it is cleared and its text becomes a "Deleted chat" row. Reads the
 * raw record, as the Unsent list does: the chat's messages may be released by
 * now. Its id counts as abandoned, so a late answer is ignored.
 */
export function keepFirstSendOfDeletedChat({ get, set }: Pick<FirstSendContext, 'get' | 'set'>, sessionId: string): void {
  const pending = get().pendingFirstSend
  if (!pending) return
  const { payload, clientMessageId } = pending
  if (pending.sessionId !== sessionId && canonical(payload.origin?.new_chat_key) !== sessionId) return
  const shown = findFirstSendMessage(get().sessionsById[sessionId], clientMessageId)?.media
  set((state) => ({
    pendingFirstSend: null,
    abandonedFirstSendIds: [...state.abandonedFirstSendIds, clientMessageId],
    firstSendGeneration: state.firstSendGeneration + 1,
  }))
  addUnsentItem({
    kind: 'deleted', key: sessionId, text: payload.content, files: uploadedFilesOf(payload.media, shown), libraryPicks: [],
    reason: null, agentId: payload.agent_id ?? null, workspaceId: pending.workspaceId,
  })
}

export function createFirstSendActions(context: FirstSendContext): Pick<ChatStore,
  'retryFirstSend' | 'reattachFirstSend' | 'markFirstSendDisconnected' | 'abandonPendingFirstSend' | 'discardQueuedMessage' | 'generateFirstSendAgain'
> {
  const { set, get, withBucket } = context
  return {
    retryFirstSend: () => {
      const pending = getPendingFirstSend(get())
      if (!pending && findOrphanedFirstSend(get())) {
        refuseOrphanedFirstSendRetry()
        return
      }
      const { connection, isConnected } = useConnectionStore.getState()
      if (!pending || !connection || !isConnected) return
      if (pending.status !== 'unconfirmed' && pending.status !== 'not_saved' && pending.status !== 'check_failed') return
      const message = findFirstSendMessage(get().sessionsById[pending.sessionId ?? '__pending'], pending.clientMessageId)
      if (pending.sessionId && hasFirstSendReceipt(message)) {
        attachRecoveredFirstSend(context)
        return
      }
      const attemptGeneration = get().firstSendGeneration + 1
      const retrying = { ...pending, status: 'retrying' as const, attemptGeneration }
      // Claim the attempt before send: another click cannot transmit concurrently.
      set({ firstSendGeneration: attemptGeneration, pendingFirstSend: retrying })
      setFirstSendStatus(context, retrying, 'retrying')
      get()._validateOutboundFrame(pending.payload, '__pending')
      if (!connection.send(pending.payload)) {
        setFirstSendStatus(context, retrying, 'unconfirmed')
        useConnectionStore.getState().setConnectionError('Delivery not confirmed — reconnect and press Retry.')
        return
      }
      armFirstSendDeadline(context, retrying.clientMessageId, attemptGeneration)
    },
    reattachFirstSend: (connection) => attachRecoveredFirstSend(context, connection),
    markFirstSendDisconnected: () => {
      const pending = getPendingFirstSend(get())
      if (!pending) return
      const message = findFirstSendMessage(get().sessionsById[pending.sessionId ?? '__pending'], pending.clientMessageId)
      setFirstSendStatus(context, pending, hasFirstSendReceipt(message) ? 'check_failed' : pending.status === 'not_saved' ? 'not_saved' : 'unconfirmed')
    },
    // #1833: remove one message held because its chat was never saved.
    discardQueuedMessage: (id) => set((state) => withoutQueuedMessage(state, id)),
    abandonPendingFirstSend: () => {
      const pending = getPendingFirstSend(get())
      if (pending?.sessionId) {
        withBucket(pending.sessionId, (bucket) => produce(bucket, (draft) => {
          draft.recoveredFirstSend = undefined
          draft.isReplaying = false
          draft.awaitingCatchUp = false
          const message = findFirstSendMessage(draft, pending.clientMessageId)
          if (message && hasFirstSendReceipt(message)) message.firstSendStatus = 'saved'
        }) as Partial<SessionChatState>)
      }
      set((state) => {
        const sessionsById = { ...state.sessionsById }
        delete sessionsById.__pending
        return {
          sessionsById,
          // The raw record, not `pending`: after a foreign acknowledgement moved the message the filtered
          // record is null, but its follow-ups are still owned by it and must be held (#1833).
          ...(state.pendingFirstSend ? markAbandonedQueueItems(state, state.pendingFirstSend.clientMessageId) : {}),
          pendingFirstSend: null,
          abandonedFirstSendIds: pending
            ? [...state.abandonedFirstSendIds, pending.clientMessageId]
            : state.abandonedFirstSendIds,
          firstSendGeneration: state.firstSendGeneration + 1,
        }
      })
    },
    generateFirstSendAgain: (messageId) => {
      const sid = useSessionStore.getState().activeSessionId
      if (!sid || sid === '__pending') return
      const bucket = get().sessionsById[sid]
      const message = bucket?.messagesById[messageId]
      if (!message || (message.firstSendStatus !== 'unfinished' && message.firstSendStatus !== 'answer_not_started')) return
      if (!useConnectionStore.getState().isConnected || bucket.isStreaming || bucket.isReplaying) return
      withBucket(sid, (current) => produce(current, (draft) => {
        draft.messagesById[messageId].firstSendStatus = 'saved'
        draft.unansweredLastUserMessageId = null
      }) as Partial<SessionChatState>)
      // This is a new turn in a known session, never a same-ID delivery retry.
      // #1428 step 2 (spec 4.6.1, Generate again row): captured at the click,
      // through the send pipeline, origin {chat, that chat}, not navigation-sensitive.
      const files = uploadedFilesOf(message.mediaRefs, message.media)
      void sendToChat('Generate again', {
        text: message.content,
        sessionId: sid,
        agentId: useSessionStore.getState().activeAgentId ?? '',
        workspaceId: null,
        files,
        // A new answer now, so with what the open chat's box shows, unlike Retry.
        model: modelChoiceNow(sid),
      })
    },
  }
}
