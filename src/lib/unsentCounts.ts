// unsentCounts.ts — what an ended browser could not keep
// (signed-in-browsers-spec.md FR-097, rider #1146).
//
// When a browser's sign-in ends, its unsent work is not kept (the ended
// browser may be the lost one); the sign-in screen says how many messages
// were dropped and how many may not have been sent. Only these two numbers
// leave this module — never message text. bound-send.ts registers the
// counter with authLogout.ts::registerUnsentCounter; forceLogout calls it
// before the sign-out listeners drop the drafts.
//
// Not kept: a draft holding text, files or library picks; an Unsent-list
//   item that was never handed over (not_sent, deleted, new_chat_unsaved);
//   a message waiting in the outbound queue; a message whose send failed or
//   that is held unsaved.
// May not have been sent: a message handed to the server and not yet
//   confirmed (delivery state 'sending'), and Unsent-list items whose
//   delivery is uncertain (uncertain, new_chat_pending). These are never
//   called "not sent" (FR-097).

import type { UnsentCounts } from '@/lib/signOutCounter'
import { hasDraftInput, useDraftStore } from '@/store/chat/drafts'
import { useChatStore } from '@/store/chat/store'
import type { OutboundQueueItem } from '@/store/chat/types'

const UNCERTAIN_KINDS = new Set(['uncertain', 'new_chat_pending'])

function queueIds(items: readonly OutboundQueueItem[]): Set<string> {
  const ids = new Set<string>()
  for (const item of items) if (typeof item !== 'string') ids.add(item.id)
  return ids
}

export function countUnsentForSignOut(): UnsentCounts {
  let notKept = 0
  let mayNotBeSent = 0

  const { drafts, unsent } = useDraftStore.getState()
  notKept += Object.values(drafts).filter(hasDraftInput).length
  for (const item of unsent) {
    if (UNCERTAIN_KINDS.has(item.kind)) mayNotBeSent += 1
    else notKept += 1
  }

  const chat = useChatStore.getState()
  const queued = [...chat.outboundQueue, ...chat.pendingDrainQueue]
  notKept += queued.length
  // A queued message can also show as a bubble; it is counted once, as queued.
  const counted = queueIds(queued)
  for (const bucket of Object.values(chat.sessionsById)) {
    for (const message of Object.values(bucket.messagesById)) {
      if (message.role !== 'user') continue
      if (counted.has(message.id) || (message.clientMessageId && counted.has(message.clientMessageId))) continue
      if (message.deliveryStatus === 'failed' || message.deliveryStatus === 'unsaved') notKept += 1
      else if (message.deliveryStatus === 'sending') mayNotBeSent += 1
    }
  }
  return { notKept, mayNotBeSent }
}
