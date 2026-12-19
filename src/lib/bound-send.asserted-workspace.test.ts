// bound-send.asserted-workspace.test.ts — Mark & ask sends the FILE's
// workspace to the server (#2054, founder decision Q3 A, 4 Dec 01:46Z).
//
// The decision: a send may carry an optional ASSERTED workspace (used only by
// Mark & ask). When present, that exact id is written into the message
// frame's metadata.workspace_id, overriding the chat's own loaded workspace,
// so the server's existing check (pkg/session/workspace_binding.go
// ValidateWorkspaceReuse -> ErrWorkspaceImmutable) decides a mismatch or an
// unknown chat workspace. A send WITHOUT the field is unchanged: the chat's
// own loaded workspace, never the ambient one, and none when unknown
// (outbound-lifecycle.ts outboundWorkspaceId).
//
// Assumed seam (XD writes it after these rows): sendToChat's pinned
// parameters gain `assertedWorkspaceId?: string`. The rows pass it through a
// cast so the tests project still type-checks before the field exists.
//
// What is REAL: sendToChat -> sendBound -> the chat store's sendMessage ->
// the frame building in outbound-lifecycle.ts. Mocked: the socket only
// (connection.send captures the wire frame).
//
// RED (mark-ask-workspace) rows fail today because sendToChat ignores the
// unknown field: the frame carries the chat's own workspace (or none).

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { sendToChat } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import type { ClientFrame, MessageFrame } from '@/lib/api/generated/asyncapi-types'

const sendFrameSpy = vi.fn((frame: ClientFrame) => {
  void frame
  return true
})

const SESSION = 'sess-1'
const AGENT = 'agent-1'
const FILE_WS = 'ws-file'
const CHAT_WS = 'ws-chat-other'
const AMBIENT_WS = 'ws-ambient'

/** The chat's own workspace, loaded the way the app loads it (sidebar list). */
function seedChatWorkspace(workspaceId: string | undefined): void {
  queryClient.setQueryData(['sessions'], [
    { id: SESSION, agent_id: AGENT, title: 'A chat', ...(workspaceId !== undefined ? { workspace_id: workspaceId } : {}) },
  ])
}

async function send(asserted?: string): Promise<MessageFrame> {
  const pinned = {
    text: 'Mark & ask text',
    sessionId: SESSION,
    agentId: AGENT,
    workspaceId: FILE_WS,
    files: [],
    ...(asserted !== undefined ? { assertedWorkspaceId: asserted } : {}),
  }
  await sendToChat('Library mark and ask', pinned as never)
  const frames = sendFrameSpy.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
  expect(frames, 'exactly one message frame reached the socket').toHaveLength(1)
  return frames[0]
}

describe('sendToChat — the asserted workspace (Mark & ask, founder Q3 A)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
    useSessionStore.setState({ activeSessionId: SESSION, activeAgentId: AGENT })
    useChatStore.setState({ isStreaming: false, sessionsById: {} })
    useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
    // An ambient workspace that must never leak into a saved chat's frame.
    useWorkspacesStore.setState({ activeWorkspaceId: AMBIENT_WS })
  })

  afterEach(() => {
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
  })

  it('mark-ask-workspace: an asserted workspace equal to the chat own is the frame metadata.workspace_id (green today: the two ids agree)', async () => {
    seedChatWorkspace(FILE_WS)
    const frame = await send(FILE_WS)
    expect(frame.session_id).toBe(SESSION)
    expect(frame.metadata?.workspace_id, 'exactly the asserted id').toBe(FILE_WS)
  })

  it('RED (mark-ask-workspace): with the chat workspace UNKNOWN, the frame still carries exactly the asserted id', async () => {
    // No loaded metadata for the chat: today the field is omitted.
    const frame = await send(FILE_WS)
    expect(frame.session_id).toBe(SESSION)
    expect(frame.metadata?.workspace_id, 'the asserted id, not omitted and not the ambient workspace').toBe(FILE_WS)
  })

  it('RED (mark-ask-workspace): when the chat own workspace DIFFERS, the asserted id wins (the server then refuses)', async () => {
    seedChatWorkspace(CHAT_WS)
    const frame = await send(FILE_WS)
    expect(frame.session_id).toBe(SESSION)
    expect(frame.metadata?.workspace_id, 'the asserted id overrides the chat own loaded workspace').toBe(FILE_WS)
  })

  it('regression: a send WITHOUT the field keeps the chat own loaded workspace (never the ambient one)', async () => {
    seedChatWorkspace(CHAT_WS)
    const frame = await send()
    expect(frame.metadata?.workspace_id).toBe(CHAT_WS)
  })

  it('regression: a send WITHOUT the field to a chat whose workspace is unknown carries no workspace_id', async () => {
    const frame = await send()
    expect(frame).not.toHaveProperty('metadata.workspace_id')
  })
})
