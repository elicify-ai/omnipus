/**
 * The unavailable-chat line: shown when workspace entry is unavailable or a
 * restore failed. It retains the committed chat with send off; Retry
 * rechecks the target workspace. The composer draws it as one SystemLine
 * (notifications spec §11.2, red: nothing continues by itself).
 */
import { carrierToSystemLine } from '@/lib/system-line-adapter'
import { useSessionStore } from '@/store/session'
import { runWorkspaceEntry } from '@/store/session/workspaceEntryFlow'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { ChatNoticeLine } from './ConnectionStatus'

export const LINKED_CHAT_UNAVAILABLE_TEXT =
  'This linked conversation is unavailable. It may have been deleted or moved. Choose another chat, or Retry to check the link again.'
export const RESTORE_FAILED_TEXT = 'Could not restore your last conversation. Retry to try again.'
export const CHAT_UNAVAILABLE_TEXT = 'This chat is unavailable right now'

/** The unavailable-chat line and its Retry, or null while the chat is available. */
export function useUnavailableChatLine(): ChatNoticeLine | null {
  const entry = useSessionStore((state) => state.workspaceEntry)
  const workspaceId = useWorkspacesStore((state) => state.activeWorkspaceId)
  const status = entry?.status
  if (status !== 'unavailable' && status !== 'failed-attempt') return null
  const retryEntry = () => {
    if (!workspaceId) return
    void (entry?.linkedSessionId ? runWorkspaceEntry(workspaceId, entry.linkedSessionId) : runWorkspaceEntry(workspaceId))
  }
  const text = status === 'unavailable' && entry?.linkedSessionId
    ? LINKED_CHAT_UNAVAILABLE_TEXT
    : status === 'unavailable' && entry?.mainSessionError
      ? entry.mainSessionError
      : status === 'failed-attempt'
        ? RESTORE_FAILED_TEXT
        : CHAT_UNAVAILABLE_TEXT
  const line = carrierToSystemLine({
    type: 'unavailable_chat',
    session_id: entry?.linkedSessionId ?? workspaceId ?? 'workspace',
    text,
  })
  if (!line) return null
  return { line, ...(workspaceId ? { button: { label: 'Retry', onClick: retryEntry } } : {}) }
}
