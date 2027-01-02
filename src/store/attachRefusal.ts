/**
 * The last open request the gateway refused. A chat counts as open as soon as
 * its attach is sent, so that a normal open shows the chat at once; a refusal
 * arrives later and is kept here for the screen that has to say so.
 */
import { create } from 'zustand'
import { isRefusedAttachFrame } from '@/lib/attach-replay'
import type { ServerFrame } from '@/lib/api/generated/asyncapi-types'

/** One refusal. Each is its own object, so a screen can tell a new one from the one Retry was pressed for. */
export interface AttachRefusal { readonly sessionId: string } // not-wire-format: in-browser record of a refused open

export const useAttachRefusalStore = create<{ refusal: AttachRefusal | null }>(() => ({ refusal: null }))

export function isAttachRefused(sessionId: string): boolean {
  return useAttachRefusalStore.getState().refusal?.sessionId === sessionId
}

/** A new attach for this session was sent, or the gateway served it after all. */
export function clearAttachRefusal(sessionId: string): void {
  if (isAttachRefused(sessionId)) useAttachRefusalStore.setState({ refusal: null })
}

/** Reads the answer to an attach from the frames that are delivered to the chat. */
export function trackAttachAnswer(frame: ServerFrame): void {
  if (isRefusedAttachFrame(frame)) {
    if (frame.type === 'error' && frame.session_id) useAttachRefusalStore.setState({ refusal: { sessionId: frame.session_id } })
    return
  }
  // A history that could not be read answers with the same error, then with a
  // failed "done": the session exists, and the chat has its own Retry for it.
  const served = frame.type === 'session_snapshot' || frame.type === 'catch_up_complete' ||
    (frame.type === 'done' && frame.stats?.replay_error === true)
  if (served && frame.session_id) clearAttachRefusal(frame.session_id)
}
