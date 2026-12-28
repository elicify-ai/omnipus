// savedAttachmentMedia.ts: the saved files of a sent message, in the shape the
// chat already draws for a message that was just sent.
//
// A saved attachment names a stored path, not an address. Two forms exist:
// a path inside the chat's workspace (the copy an upload leaves in the
// workspace's files), and a bare media reference for entries that have no
// workspace path. Each has one existing read address; nothing new is served.
import type { Attachment } from '@/lib/api/generated/openapi-types'
import { libraryDownloadUrl } from '@/lib/api'
import { mediaRefURL } from '@/lib/library-attachment'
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
