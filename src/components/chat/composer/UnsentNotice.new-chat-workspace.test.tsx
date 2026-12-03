// #1930 — "Open" on an Unsent item for an unsaved new chat must switch to the
// item's workspace. The Open path re-enters the item's new-chat key K
// (UnsentNotice.tsx::openRow's enterNewChat path — correct today, and the
// issue's own account of what works), but nothing switches the active
// workspace: a person who has since moved to another workspace gets K's
// composer over the other workspace's chrome — "the same class of mismatch as
// the saved-chat case fixed in #1925".
//
// Oracle: the issue only. What it states: (1) Open must land in the item's
// own workspace; (2) Open re-enters the SAME new-chat key K, and the fix must
// not let the workspace's remembered chat replace K (the issue's fix note).
// Mechanism (appNavigate arguments, route shape) is left to the fix — the
// issue explicitly leaves it open. Real: the composer harness
// (sendBinding1428), the real queue and Unsent list; the offline-queue
// sequence mirrors send-binding.offline-first-queue.test.ts (UAT-16).
import { describe, expect, it } from 'vitest'
import { act } from 'react'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  apiMocks, assertNewChatKey, deleteOpenChatThroughSidebar, makeAgent, makeSession, makeWorkspace,
  mountComposer, resetBindingWorld, seedSavedChat, typeIntoComposer,
} from '@/test/sendBinding1428'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useWorkspacesStore } from '@/store/workspacesStore'

async function queueFirstInNewChatOfW1(text: string): Promise<string> {
  resetBindingWorld()
  apiMocks.fetchWorkspaces.mockResolvedValue([makeWorkspace({ id: 'w1', name: 'W1' }), makeWorkspace({ id: 'w2', name: 'W2' })])
  mountComposer({ sidebar: true })
  const saved = makeSession({ id: 'saved-q', title: 'Saved Q', workspace_id: 'w1', agent_id: 'mia' })
  seedSavedChat(saved, undefined, undefined)
  apiMocks.fetchSessions.mockResolvedValue([saved])
  apiMocks.fetchAgents.mockResolvedValue([makeAgent({ id: 'mia', name: 'Mia' })])
  // Spec 4.4.4: reach the new chat through the real sidebar delete path.
  await deleteOpenChatThroughSidebar('Saved Q')
  const key = assertNewChatKey(useSessionStore.getState().newChatKey)
  act(() => { useConnectionStore.setState({ isConnected: false, reconnectPhase: 'reconnecting' }) })
  const user = userEvent.setup()
  await typeIntoComposer(text)
  await user.click(screen.getByRole('button', { name: /Queue message|Send message/ }))
  return key
}

describe('#1930: Open on an unsaved new-chat item switches to the item\'s workspace', () => {
  it('Open and send from a chat in w2 lands in K\'s workspace w1 and re-enters K', async () => {
    const key = await queueFirstInNewChatOfW1('first-1930')

    // The person has since moved to another workspace's chat.
    const nova = makeSession({ id: 'chat-n', title: 'Nova chat', workspace_id: 'w2', agent_id: 'nova' })
    apiMocks.fetchSessions.mockResolvedValue([nova])
    apiMocks.fetchAgents.mockResolvedValue([makeAgent({ id: 'nova', name: 'Nova' })])
    act(() => {
      useWorkspacesStore.getState().setActiveWorkspaceId('w2')
      useSessionStore.getState().setActiveSession('chat-n', 'nova', 'core')
    })
    expect(useWorkspacesStore.getState().activeWorkspaceId, 'fixture: the person is in w2 now').toBe('w2')
    expect(await screen.findByText('New chat with Mia, not saved yet'), '#1930: K\'s queued item is listed from w2').toBeTruthy()

    act(() => { useConnectionStore.setState({ isConnected: true, reconnectPhase: null }) })
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Open and send' }))

    expect(
      useWorkspacesStore.getState().activeWorkspaceId,
      '#1930: Open must switch to the item\'s workspace (w1), not stay in the one the person happens to be in',
    ).toBe('w1')
    expect(
      useSessionStore.getState().newChatKey,
      '#1930: Open re-enters the item\'s own new-chat key K; the workspace\'s remembered chat must not replace it',
    ).toBe(key)
  })
})
