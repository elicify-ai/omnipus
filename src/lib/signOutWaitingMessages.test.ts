// Signing out from the account menu leaves no message waiting in the page, and
// waiting messages alone no longer make the browser warn before the page is left.
// The server logout is the only double; the Sign out, the sign-out listeners,
// the chat store and the leave warning are the real ones.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  logout: vi.fn().mockResolvedValue(undefined),
}))

import '@/lib/bound-send'
import { signOutHere } from '@/lib/signIn'
import { useAuthStore } from '@/store/auth'
import { useChatStore } from '@/store/chat'
import { hasUnsavedInput } from '@/store/chat/drafts'

/** True when the app asks the browser to warn before the page is left. */
function leaveIsWarned(): boolean {
  const leaving = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(leaving)
  return leaving.defaultPrevented
}

const waiting = (id: string) => ({ id, content: id, timestamp: '2026-12-28T12:00:00Z', targetSessionId: 'chat-a' })

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  useAuthStore.setState({ username: 'ada' })
  useChatStore.setState(useChatStore.getInitialState(), true)
})

describe('Sign out with messages still waiting', () => {
  it('empties both queues and the pending first send, so nothing asks to stay on the page', async () => {
    useChatStore.setState({
      outboundQueue: [waiting('waiting-outbound')],
      pendingDrainQueue: [waiting('waiting-drain')],
      pendingFirstSend: {
        clientMessageId: 'first-pending',
        payload: { type: 'message', content: 'first message of a new chat', agent_id: 'mia', client_message_id: 'first-pending' },
        workspaceId: null, attemptGeneration: 1, sessionId: null,
        assistantPlaceholderId: 'first-placeholder', status: 'unconfirmed',
      },
    })
    expect(hasUnsavedInput(), 'no typed or unsent text: only the queues can warn').toBe(false)
    expect(leaveIsWarned(), 'waiting messages warn before the sign-out').toBe(true)

    await signOutHere(new QueryClient())

    expect(useAuthStore.getState().username).toBeNull()
    const { outboundQueue, pendingDrainQueue, pendingFirstSend } = useChatStore.getState()
    expect({ outboundQueue, pendingDrainQueue, pendingFirstSend }).toEqual({
      outboundQueue: [], pendingDrainQueue: [], pendingFirstSend: null,
    })
    expect(leaveIsWarned(), 'no leave warning is left behind by the removed messages').toBe(false)
  })
})
