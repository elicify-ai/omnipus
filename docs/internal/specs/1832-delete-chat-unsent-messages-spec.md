# #1832: deleting a chat removes its unsent messages (inside #1428)

Status: Draft
Revision note: draft 2 after the Chief Architect check ("fits with these changes", 23 Dec 2026 00:01Z). Author: Team C lead. No second CA check needed; red tests start after #1459.
Founder answer (22 Dec, relayed by the PM): the delete dialog says unsent messages are removed too. This is part of #1428, not a new package.

## Problem

A message queued for a chat that is deleted afterwards is never sent: the queue only sends a message to its own chat (`src/store/chat/queue-target.ts::queuedItemBelongsHere`, `firstDrainableIndex`). It stays in the queue. Only `outboundQueue` counts towards the limit of 5 queued messages (`src/store/chat/slices/outbound-lifecycle.ts`, `MAX_QUEUE = 5`); it is emptied into `pendingDrainQueue` on the next drain, so the slot is not blocked for good, but the message stays in `pendingDrainQueue` and is shown as queued for a chat that no longer exists, until a person finds and discards it.

## Rules

1. **Which messages belong to the chat (CA correction).** The composer's normal way queues a message with `submission` and WITHOUT `targetSessionId` (`src/lib/bound-send.ts`, the `enqueueOutboundMessage` call after the capability checks). So one helper, in `src/store/chat/queue-target.ts`, decides: an item belongs to chat `id` if `submission` is set and `keyOfOrigin(submission.origin) === id` (`src/store/chat/drafts.ts::keyOfOrigin`); otherwise if `targetSessionId === id`. String items and items of other chats do not belong. The same helper is used by the removal (rule 2) and by the count N in the dialog (rule 4). Matching on `targetSessionId` alone is wrong: it would miss exactly the messages people write.
2. **Where.** After a delete has succeeded, remove every belonging item from BOTH `outboundQueue` and `pendingDrainQueue`. Place: `src/store/session.ts::pruneSessionDescriptor` (called from `src/components/search/SearchModal.tsx`, the delete mutation's `onSuccess`). No new list and no new setting.
3. **A failed or cancelled delete removes nothing.** The queues are touched only in `onSuccess`. If the server refuses, the existing "Delete failed" toast shows and the messages stay.
   **Offline (addition, hands-on case 8, 2 January 2027).** A delete is tried once, at the click. Without a connection, or when the server answers with an error, it fails at once with the existing error toast, everything stays, and nothing is sent later. The delete mutation therefore has `networkMode: 'always'` and `retry: false`; with the presets, React Query held the delete while offline and sent it on reconnect.
   **Already deleted (addition, Chief Architect, 2 January 2027 13:36Z).** If the server answers the delete with a 404 whose error text is exactly "session not found", the chat is already gone (for example because the answer to an earlier delete was lost): the same clean-up as after a success runs and no error shows; no other answer counts as deleted, and no other 404 either (a proxy page, an unknown address).
4. **The dialog tells the person.** `src/components/sessions/SessionRow.tsx` shows `Delete "<title>"?` on one truncated line. When at least one belonging message waits, add one sentence on its OWN line that wraps (not inside the truncated title line, or nobody reads it on a phone): "It has N unsent messages. They will be deleted too." (singular: "It has 1 unsent message. It will be deleted too."). With none waiting the dialog is unchanged. N counts both queues with the helper of rule 1. Checked hands-on at phone width.
5. **Unsent text of the same chat ("Not sent" rows).** FACT: these rows live in a different store (`src/store/chat/draft-state.ts` `unsent`, shown by `src/components/chat/composer/UnsentNotice.tsx`). They stay (text a person wrote is not deleted silently). But such a row would keep an "Open" button to a chat that is gone. After a successful delete, the deleted chat's unsent items get the existing kind `deleted` ("Deleted chat", "This chat no longer exists", actions Copy / Discard / Move text here; `UnsentKind` in `draft-state.ts`). No new kind.
   **Text left in the message box (addition, Chief Architect, 2 January 2027 08:41Z).** Text or files still in the message box of the deleted chat are kept the same way, as a "Deleted chat" row. Four conditions:
   1. The row appears only after the delete has succeeded. If the delete fails, the text stays in the message box.
   2. An empty message box makes no row.
   3. Attached files are kept in the row; what happens to them is the files rule below.
   4. Once the row is discarded or its text moved, the browser no longer warns when leaving the page because of it.

   **First message still being checked (addition, review finding D1, 2 January 2027).** A new chat's first message can still be under check (`pendingFirstSend` with status `checking_chat` or `check_failed`) although its chat exists and is listed. When that chat is deleted, the record is cleared and its text becomes one "Deleted chat" row, so no "Open" or "Open and send" leads to the deleted chat. It is not part of the dialog's count, because its text stays. A first message of another chat is untouched.

   **Files in a "Deleted chat" row (addition, Chief Architect, 2 January 2027 11:49Z).**
   1. The row says how many files it holds ("1 file attached", "2 files attached").
   2. Files that exist only in this page (`kind: 'local'`) move together with the text into the open chat's draft. A file the draft already has is not added twice.
   3. Uploaded files and library picks do not move. The ref decides what the row says: `media://workspace/<id>/...` gives "2 files stay in workspace X". A library pick whose ref names no workspace (a created picture that was attached again) gives "1 file stays in the Library". An uploaded file whose ref names no workspace is in the deleted chat's own folder and gives "2 files were deleted with the chat". A file of a rescued first message (see above) whose ref names no workspace gives "1 file can't be moved. Check the Library or attach it again." or "2 files can't be moved. Check the Library or attach them again.": the sent message keeps only the ref, so an upload and a library pick cannot be told apart there (Chief Architect, 13:55Z). If more than one kind is present, all matching lines are shown (Chief Architect, 11:49Z and 13:36Z).
   4. The button says what moves: "Move text here", "Move text and files here" or "Move files here".
   5. Without text there is no Copy. With nothing that can move there is no Move, only Discard.
   6. After Move the row is gone, also when files stayed in a workspace.
6. **Chat deleted in another tab or on another device.** Named limit, no proof run and no build (CA ruling): this tab does not hear about it; the messages stay in the queue until a person discards them. The slot is not blocked for good (see Problem). This goes into the landing text as a known limit.

## Tests (each has one deliberate break)

- (a) After a successful delete of chat A: queues hold only chat B's items. The input has at least one message queued the real way (connection off, send through `sendBound`, so it has `submission` and no `targetSessionId`), one with `targetSessionId`, one for chat B, and items in BOTH queues. Break 1: drop one queue from the filter, red. Break 2: match only on `targetSessionId`, red.
- (b) A failed delete (mutation error): both queues unchanged, toast shown. Break: filter before the call, red.
- (c) Dialog: with 2 belonging messages "It has 2 unsent messages. They will be deleted too."; with 1 the singular; with none no extra sentence; the sentence is a separate wrapping element. Break: count only one queue, red.
- (d) "Not sent" rows of the deleted chat become kind `deleted` after a successful delete, and stay unchanged after a failed one. Break: leave the kind as it is, red.
- Existing `SearchModal.test.tsx` delete tests stay unchanged and green.

## Documentation

`docs/using-omnipus-ui.md`: one sentence in the chat-delete description that a chat's waiting unsent messages are deleted with it, and that "Not sent" text stays as "Deleted chat". docs-verifier checks it.

## Not in this work

Server-side delete, other-tab sync (rule 6), any new setting.
