# #1832: deleting a chat removes its unsent messages (inside #1428)

Status: DRAFT 1 for the Chief Architect check, 22 Dec 2026. Author: Team C lead. No test and no code before the check.
Founder answer (22 Dec, relayed by the PM): the delete dialog says unsent messages are removed too. This is part of #1428, not a new package.

## Problem

A message queued for a chat that is deleted afterwards is never sent: the queue only sends a message to its own chat (`src/store/chat/queue-target.ts::queuedItemBelongsHere`, `firstDrainableIndex`). It stays in the queue, counts against the limit of 5 queued messages (`src/store/chat/slices/outbound-lifecycle.ts:505`, `MAX_QUEUE = 5`) and can never be removed except by a person finding it.

## Rules

1. **Where.** After a delete has succeeded, remove every message whose `targetSessionId` is the deleted chat from BOTH `outboundQueue` and `pendingDrainQueue` (`src/store/chat/types.ts:1309`, `:1330`). Place: `src/store/session.ts::pruneSessionDescriptor` (called from `src/components/search/SearchModal.tsx:237`, the delete mutation's `onSuccess`). No new list and no new setting. A helper next to `withoutQueuedMessage` in `queue-target.ts` does the filtering; string items and messages of other chats stay.
2. **A failed or cancelled delete removes nothing.** The queue is touched only in `onSuccess`, never on click or confirm. If the server refuses, the existing "Delete failed" toast shows and the messages stay.
3. **The dialog tells the person.** `src/components/sessions/SessionRow.tsx:112-127` shows `Delete "<title>"?`. When at least one message for that chat is waiting, add one sentence: "It has N unsent messages. They will be deleted too." (singular: "It has 1 unsent message. It will be deleted too."). With none waiting the dialog is unchanged. N counts both queues for that chat.
4. **Unsent text of the same chat (drafts, "Not sent" rows).** FACT from the code (`src/components/chat/composer/UnsentNotice.tsx:110-135`): the "Not sent" list is a different store (`useDrafts().unsent` and `drafts`, keyed by chat), not the two queues. This spec does NOT remove them: they stay visible and the person decides (Copy, Discard, Move). The dialog sentence therefore counts only queued messages, and says so in the wording ("unsent messages" = the queued ones). OPEN for the CA: should the deleted chat's own "Not sent" rows also go, or stay? Recommendation: stay (text the person wrote is not deleted silently).
5. **Chat deleted in another tab or on another device.** 🔶 Inferred (medium confidence): nothing in this tab hears about it (no delete frame in `src/`), so the queued messages stay, count against the 5, and a send to the dead chat fails at send time. This spec does not change that. Before building anything the lead proves it with a test or a live check and reports to the CA; if the slot is blocked there too, the CA decides whether it joins this work.

## Tests (each has one deliberate break)

- (a) After a successful delete of chat A with messages queued for A in both queues and one for chat B: the queues hold only B's message; sending in B still works. Break: drop one of the two queues from the filter, red.
- (b) A failed delete (mutation error): both queues unchanged, toast shown. Break: filter before the call, red.
- (c) Dialog: with 2 queued messages for the chat it shows "It has 2 unsent messages. They will be deleted too."; with 1 the singular; with none no extra sentence. Break: count only one queue, red.
- Existing `SearchModal.test.tsx` delete tests stay unchanged and green.

## Not in this work

Server-side delete, "Not sent" rows (rule 4, until decided), other-tab sync (rule 5), any new setting.
