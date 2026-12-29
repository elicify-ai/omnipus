// submitMarkAsk — sends a mark-and-ask request to the chat (#2054 stage 4,
// part-stage4.md M-7 / M-11 / M-12). The working precedent is the browser
// annotate flow (src/lib/browserAnnotate.ts::submitAnnotation): freeze the
// target, refuse before anything is sent, then hand one message to the
// send pipeline pinned to the frozen chat (src/lib/bound-send.ts::sendToChat).
//
// Order, each step refusing with one honest sentence:
//   1. no chat open                 -> refuse
//   2. that chat has a turn running -> MarkAskBusyError
//   3. not connected                -> refuse
//   4. the file changed, or is gone, since the preview opened (the light
//      directory-listing check, M-11) -> MarkAskDriftError
//   5. send the text, pinned to the session captured in step 1, asserting
//      the file's workspace: the server refuses a chat bound to another
//      workspace (founder Q3 A), and the chat shows that refusal
//      (src/lib/asserted-workspace-refusal.ts)
//
// No picture and no upload (founder, Q136, 3 Dec 10:54Z: no picture in
// stage 4; the text carries enough for the agent). The ask is one text
// message: file, place, context, marked content, request
// (composeAskMessage.ts).
//
// Aborting `signal` (pane closed, file switched) rejects with an AbortError at
// any step, so nothing is sent after the person left the file.

import { fetchLibraryEntries } from '@/lib/api/library'
import type { LibraryEntry } from '@/lib/api'
import { modelChoiceNow, sendToChat, SEND_TEXT } from '@/lib/bound-send'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { composeAskMessage } from './composeAskMessage'

export const MARK_ASK_TEXT = {
  noChat: 'There is no chat open to send to. Open a chat in this workspace, then send.',
  busy: 'The agent is busy. Wait for it to finish, then send.',
  notConnected: SEND_TEXT.notConnected,
  changed: 'This file changed since you opened it. Refresh the preview and mark it again.',
  gone: 'This file is no longer here. It was deleted or renamed since you opened it.',
} as const

/** The target chat already has a turn running: sendMessage would silently
 *  drop the message, so this is refused before anything is sent. */
export class MarkAskBusyError extends Error {}

/** The file changed or disappeared since the preview opened (M-11). The
 *  composer shows the sentence with a Refresh action. */
export class MarkAskDriftError extends Error {}

export interface SubmitMarkAskParams { // not-wire-format: local params of the submit orchestration
  /** The entry as the preview opened it (its size and modified_at are the
   *  drift baseline). */
  entry: LibraryEntry
  place: string
  request: string
  /** Extra text that pins the place down (Word: the text around the
   *  selection; PowerPoint: the shape's name). Optional. */
  context?: string
  /** The marked content as text (cell values, the shape's text). Optional. */
  content?: string
  /** The chat that receives the ask, captured when Send is pressed. */
  sessionId: string
  agentId: string
  /** The file's workspace. */
  workspaceId: string
  signal?: AbortSignal
}

function abortError(): DOMException {
  return new DOMException('The ask was cancelled.', 'AbortError')
}

function throwIfAborted(signal: AbortSignal | undefined): void {
  if (signal?.aborted) throw abortError()
}

/** The annotate flow's busy guard: the session's own bucket, and the
 *  foreground flag only when that session is in the foreground. */
function sessionBusy(sessionId: string): boolean {
  const chat = useChatStore.getState()
  if (chat.sessionsById[sessionId]?.isStreaming) return true
  return useSessionStore.getState().activeSessionId === sessionId && chat.isStreaming
}

function parentDir(path: string): string {
  const slash = path.lastIndexOf('/')
  return slash < 0 ? '' : path.slice(0, slash)
}

async function checkNotChanged(entry: LibraryEntry, workspaceId: string): Promise<void> {
  const listing = await fetchLibraryEntries(workspaceId, parentDir(entry.path))
  const now = listing.find((candidate) => candidate.path === entry.path && !candidate.is_dir)
  if (!now) throw new MarkAskDriftError(MARK_ASK_TEXT.gone)
  if (now.size !== entry.size || now.modified_at !== entry.modified_at) {
    throw new MarkAskDriftError(MARK_ASK_TEXT.changed)
  }
}

export async function submitMarkAsk({ entry, place, request, context, content, sessionId, agentId, workspaceId, signal }: SubmitMarkAskParams): Promise<void> {
  throwIfAborted(signal)
  if (!sessionId || !agentId) throw new Error(MARK_ASK_TEXT.noChat)
  if (sessionBusy(sessionId)) throw new MarkAskBusyError(MARK_ASK_TEXT.busy)
  if (!useConnectionStore.getState().isConnected) throw new Error(MARK_ASK_TEXT.notConnected)
  // Frozen before any wait: the model choice of this send.
  const model = modelChoiceNow(sessionId)

  await checkNotChanged(entry, workspaceId)
  throwIfAborted(signal)
  // A turn may have started while the listing was read.
  if (sessionBusy(sessionId)) throw new MarkAskBusyError(MARK_ASK_TEXT.busy)

  await sendToChat('Library mark and ask', {
    text: composeAskMessage({ path: entry.path, place, context, content, request }),
    sessionId,
    agentId,
    workspaceId,
    // The file's workspace goes to the server as the asserted workspace
    // (founder Q3 A): the server's own check refuses a chat bound elsewhere.
    assertedWorkspaceId: workspaceId,
    files: [],
    ...(model ? { model } : {}),
  })
}
