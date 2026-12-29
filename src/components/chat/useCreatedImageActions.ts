import { useCallback } from 'react'
import { captureForOpenKey, sendBound } from '@/lib/bound-send'
import { addLibraryAttachment, getLibraryAttachments } from '@/lib/library-attachment'
import { openDraftKey, NO_CHAT_KEY } from '@/store/chat/drafts'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import type { MediaAttachment } from '@/store/chat/types'
import { useConversationKind } from './conversationSource'

/** MediaPart.url is the existing server reference encoded as a relative media URL.
 * Do not substitute LibraryRef.path (which is for navigation, not attachments). */
export function mediaUrlToCreatedImageRef(url: string): string | undefined {
  const match = /^\/api\/v1\/media\/([\w-]+|workspace\/[\w-]+\/[\w-]+)$/.exec(url)
  return match ? `media://${match[1]}` : undefined
}

export function stageCreatedImageAttachment(media: MediaAttachment, draftKey: string): boolean {
  if (!media.libraryRef || draftKey === NO_CHAT_KEY || openDraftKey() !== draftKey) return false
  const ref = mediaUrlToCreatedImageRef(media.url)
  if (!ref) return false
  if (!getLibraryAttachments().some(item => item.ref === ref)) {
    addLibraryAttachment({ ref, mediaId: ref.slice(ref.lastIndexOf('/') + 1), filename: media.filename, contentType: media.contentType })
  }
  return true
}

/** The active chat exposes one textarea. Never hand focus to a hidden retained tab. */
export function createdImageComposer(): HTMLElement | undefined {
  const candidates = [...document.querySelectorAll<HTMLElement>('[data-testid="chat-input"]')]
    .filter(input => !input.closest('[inert], [hidden], [aria-hidden="true"]'))
  return candidates.find(input => input.getClientRects().length > 0) ?? (candidates.length === 1 ? candidates[0] : undefined)
}

export function useCreatedImageActions(media: MediaAttachment) {
  const kind = useConversationKind()
  const openViewer = useCallback((opener?: HTMLElement) => {
    const draftKey = kind === 'session' ? openDraftKey() : NO_CHAT_KEY
    useUiStore.getState().openMediaLightbox({
      kind: 'image', src: media.url, filename: media.filename, alt: media.filename,
      createdPicture: {
        opener,
        libraryRef: media.libraryRef,
        stageChange: draftKey !== NO_CHAT_KEY && media.libraryRef && mediaUrlToCreatedImageRef(media.url)
          ? () => stageCreatedImageAttachment(media, draftKey)
          : undefined,
      },
    })
  }, [media, kind])
  const change = useCallback(() => {
    if (kind === 'session' && stageCreatedImageAttachment(media, openDraftKey())) createdImageComposer()?.focus({ preventScroll: true })
  }, [media, kind])
  return { openViewer, change: kind === 'session' && media.libraryRef && mediaUrlToCreatedImageRef(media.url) ? change : undefined }
}

// Scope the one-shot to a call occurrence, not a component mount: moving a
// line below a row or scrolling it out of the list must not re-arm it.
const retriedOccurrences = new Set<string>()

/** Use the existing normal send and its frozen target. Never submit the current draft. */
export function retryImageCall(sessionId: string, messageId: string, callId: string, text: string): boolean {
  const key = openDraftKey()
  if (key === NO_CHAT_KEY || useSessionStore.getState().activeSessionId !== sessionId) return false
  const occurrence = JSON.stringify([sessionId, messageId, callId])
  if (retriedOccurrences.has(occurrence)) return false
  const submission = captureForOpenKey('Picture retry', key, { text, files: [], libraryPicks: [] }, false)
  if (submission.target !== sessionId) return false
  retriedOccurrences.add(occurrence)
  void sendBound(submission)
  return true
}