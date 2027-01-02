// savedAttachmentMedia.ts: the saved files of a sent message, in the shape the
// chat already draws for a message that was just sent.
//
// A saved attachment names a stored path, not an address. Two forms exist:
// a path inside the chat's workspace (the copy an upload leaves in the
// workspace's files), and a bare media reference for entries that have no
// workspace path. Each has one existing read address; nothing new is served.
import { useMemo, useSyncExternalStore } from 'react'
import type { Attachment } from '@/lib/api/generated/openapi-types'
import { libraryDownloadUrl } from '@/lib/api'
import { mediaRefURL } from '@/lib/library-attachment'
import { queryClient } from '@/lib/queryClient'
import { loadedSessionWorkspaceId } from '@/store/chat/slices/outbound-lifecycle'
import type { MediaAttachment } from '@/store/chat/types'

const MEDIA_REF_PREFIX = 'media://'

/** Shown where the record holds no file name (a bare media reference). */
const UNNAMED_ATTACHMENT = 'Attachment'

function fileNameOf(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}

/**
 * One display item per saved attachment, in the saved order. `url` is empty
 * when no address can be derived: a workspace path needs the chat's workspace,
 * and a guessed workspace could show another file of the same name. The caller
 * then draws the file line without a picture and without a download.
 */
export function savedAttachmentMedia(
  attachments: readonly Attachment[] | undefined,
  workspaceId: string | null | undefined,
): MediaAttachment[] {
  return (attachments ?? []).map((attachment) => {
    const isMediaRef = attachment.path.startsWith(MEDIA_REF_PREFIX)
    const url = isMediaRef
      ? mediaRefURL(attachment.path)
      : workspaceId ? libraryDownloadUrl(workspaceId, attachment.path) : ''
    return {
      type: attachment.type,
      url,
      filename: isMediaRef ? UNNAMED_ATTACHMENT : fileNameOf(attachment.path) || UNNAMED_ATTACHMENT,
      contentType: attachment.mime_type,
    }
  })
}

/**
 * The one list of files a message shows. Files this tab sent are shown as sent,
 * unless each of them is also in the saved list under the same address: then
 * the saved list is the complete one, and the sent items only lend it their
 * names. The address decides, never the file name.
 */
export function messageFiles(sent: readonly MediaAttachment[] | undefined, saved: readonly MediaAttachment[]): readonly MediaAttachment[] {
  if (!sent?.length) return saved
  const savedUrls = new Set(saved.map((file) => file.url))
  if (!sent.every((file) => savedUrls.has(file.url))) return sent
  return saved.map((file) => sent.find((item) => item.url === file.url) ?? file)
}

/** The chat's workspace comes from loaded chat metadata, which lives in the query cache. */
function subscribeToChatMetadata(onChange: () => void): () => void {
  return queryClient.getQueryCache().subscribe(onChange)
}

function noSubscription(): () => void {
  return () => {}
}

/**
 * The saved files of one message of the chat `sessionId`, ready to draw.
 * After a reload the message can be on screen before the chat's metadata has
 * arrived; the row follows the metadata, so the picture appears by itself
 * once the workspace is known. Only a row that holds a workspace path
 * listens: every other row has nothing to wait for.
 */
export function useSavedAttachmentMedia(attachments: readonly Attachment[] | undefined, sessionId: string): MediaAttachment[] {
  const needsWorkspace = !!attachments?.some((attachment) => !attachment.path.startsWith(MEDIA_REF_PREFIX))
  const workspaceId = useSyncExternalStore(
    needsWorkspace ? subscribeToChatMetadata : noSubscription,
    () => (needsWorkspace && sessionId ? loadedSessionWorkspaceId(sessionId) : undefined),
  )
  return useMemo(() => savedAttachmentMedia(attachments, workspaceId), [attachments, workspaceId])
}
