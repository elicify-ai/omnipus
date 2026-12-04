// markAskWorkspace.test.ts — Mark & ask sends the FILE's workspace and lets
// the server decide (#2054, founder decision Q3 A, 4 Dec 01:46Z).
//
// The decision: submitMarkAsk sends the file's workspace as the ASSERTED
// workspace on every ask, so the message frame's metadata.workspace_id is the
// file's workspace whatever the chat's own workspace is (known and equal,
// known and different, unknown). The client no longer skips or reroutes when
// the chat belongs elsewhere; the server's existing check
// (pkg/session/workspace_binding.go ValidateWorkspaceReuse ->
// ErrWorkspaceImmutable, sent as an error frame by
// pkg/gateway/websocket_chat.go) refuses a mismatch, and the person sees a
// plain error in that chat.
//
// What is REAL: submitMarkAsk, sendToChat, the chat store's sendMessage and
// its frame building, and the store's handleFrame for the server's answer.
// Mocked at the edges only: the socket (connection.send captures the frame),
// the drift listing (fetchLibraryEntries) and uploadFiles (a tripwire).
//
// RED (mark-ask-workspace) rows, and why they fail today:
// - known and equal / unknown: the frame carries the chat's own id or none,
//   not an asserted id — the unknown case has no metadata.workspace_id.
// - known and different: submitMarkAsk refuses on the client with
//   MARK_ASK_TEXT.otherWorkspace (submitMarkAsk.ts, the chatWorkspace guard)
//   and nothing is sent.
// - the refusal row: same client refusal, so no frame and no server answer.
//
// The refusal sentence is XD's choice: the row asserts a PLACEHOLDER
// (REFUSAL_TEXT below, matched loosely on "workspace") until XD writes it;
// it is then pinned exactly.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { submitMarkAsk } from './submitMarkAsk'
import { sendToChat } from '@/lib/bound-send'
import { queryClient } from '@/lib/queryClient'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { getMessages } from '@/store/chat/messages'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import type { LibraryEntry } from '@/lib/api'
import type { ClientFrame, MessageFrame } from '@/lib/api/generated/asyncapi-types'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    uploadFiles: vi.fn(async () => {
      throw new Error('uploadFiles must never be called — stage 4 sends text only (founder Q136, 3 Dec 10:54Z)')
    }),
  }
})
vi.mock('@/lib/api/library', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api/library')>('@/lib/api/library')
  return { ...actual, fetchLibraryEntries: vi.fn() }
})

import { fetchLibraryEntries } from '@/lib/api/library'

const mockFetchLibraryEntries = vi.mocked(fetchLibraryEntries)
const sendFrameSpy = vi.fn((frame: ClientFrame) => {
  void frame
  return true
})

const SESSION = 'sess-1'
const AGENT = 'agent-1'
const FILE_WS = 'ws-file'
const OTHER_WS = 'ws-other'
// The server's ErrWorkspaceImmutable text today (pkg/session/workspace_binding.go).
const SERVER_REFUSAL = 'this conversation cannot change workspace; open the conversation in the workspace you want'
// PLACEHOLDER until XD writes the plain sentence the person sees; then pinned.
const REFUSAL_TEXT = /workspace/i

function makeEntry(): LibraryEntry {
  return {
    name: 'plan.xlsx',
    path: 'reports/q4/plan.xlsx',
    is_dir: false,
    is_hidden: false,
    size: 12345,
    modified_at: '2026-12-03T08:00:00Z',
    is_text_editable: false,
  }
}

function seedChatWorkspace(workspaceId: string): void {
  queryClient.setQueryData(['sessions'], [{ id: SESSION, agent_id: AGENT, title: 'A chat', workspace_id: workspaceId }])
}

async function ask(): Promise<void> {
  await submitMarkAsk({
    entry: makeEntry(),
    place: 'Sheet "Sales", cells B2:F11',
    content: 'Q1 | Q2',
    request: 'Move the totals row',
    sessionId: SESSION,
    agentId: AGENT,
    workspaceId: FILE_WS,
  })
}

function messageFrames(): MessageFrame[] {
  return sendFrameSpy.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
}

describe('submitMarkAsk — the file workspace goes to the server (founder Q3 A)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
    useSessionStore.setState({ activeSessionId: SESSION, activeAgentId: AGENT })
    useChatStore.setState({ isStreaming: false, sessionsById: {} })
    useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    mockFetchLibraryEntries.mockResolvedValue([makeEntry()])
  })

  afterEach(() => {
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
  })

  it('mark-ask-workspace: chat workspace known and EQUAL -> one frame with metadata.workspace_id = the file workspace', async () => {
    seedChatWorkspace(FILE_WS)
    await ask()
    const frames = messageFrames()
    expect(frames).toHaveLength(1)
    expect(frames[0].session_id).toBe(SESSION)
    expect(frames[0].metadata?.workspace_id).toBe(FILE_WS)
  })

  it('RED (mark-ask-workspace): chat workspace UNKNOWN -> the frame still carries the file workspace', async () => {
    await ask()
    const frames = messageFrames()
    expect(frames, 'the ask is sent, not skipped').toHaveLength(1)
    expect(frames[0].session_id).toBe(SESSION)
    expect(frames[0].metadata?.workspace_id, 'the file workspace, asserted to the server').toBe(FILE_WS)
  })

  it('RED (mark-ask-workspace): chat workspace known and DIFFERENT -> no client refusal, no reroute; the frame asserts the file workspace', async () => {
    seedChatWorkspace(OTHER_WS)
    await expect(ask(), 'the client no longer refuses: the server decides').resolves.toBeUndefined()
    const frames = messageFrames()
    expect(frames, 'exactly one frame, to the captured chat').toHaveLength(1)
    expect(frames[0].session_id, 'not rerouted to another chat').toBe(SESSION)
    expect(frames[0].metadata?.workspace_id, 'the file workspace, not the chat own one').toBe(FILE_WS)
  })

  it('RED (mark-ask-workspace): the server workspace-immutable refusal reaches the person as a plain error in that chat', async () => {
    seedChatWorkspace(OTHER_WS)
    await ask()
    expect(messageFrames(), 'the ask reached the server').toHaveLength(1)
    // The server's answer, shaped as pkg/gateway/websocket_chat.go sends it
    // after ValidateWorkspaceReuse fails: an error frame tagged with the chat.
    act(() => useChatStore.getState().handleFrame({ type: 'error', session_id: SESSION, message: SERVER_REFUSAL }))
    const bucket = useChatStore.getState().sessionsById[SESSION]
    expect(bucket, 'the chat has a bucket').toBeDefined()
    const errors = getMessages(bucket!).filter((m) => m.status === 'error')
    expect(errors.length, 'one visible error in that chat').toBeGreaterThanOrEqual(1)
    expect(errors.map((m) => m.content).join('\n'), 'the error names the workspace refusal (placeholder until XD pins it)').toMatch(REFUSAL_TEXT)
  })

  it('mark-ask-workspace: an ACCEPTED asserted send is answered; a later unrelated refusal with the same server text keeps the server words', async () => {
    // The file sentence ("...a different workspace than the file you
    // marked...") belongs only to a refusal of the asserted send itself.
    // Here the asserted send is accepted, so a later refusal in the same
    // chat with the same server text came from another path and must show
    // the server's own words.
    seedChatWorkspace(FILE_WS)
    await ask()
    const frames = messageFrames()
    expect(frames, 'the ask reached the server').toHaveLength(1)
    expect(frames[0].metadata?.workspace_id, 'instrument: the send asserted the file workspace').toBe(FILE_WS)
    const clientMessageId = frames[0].client_message_id
    expect(clientMessageId, 'instrument: the ask carries a client message id the server can answer').toBeTruthy()

    // The server accepts the ask (message_status received; no done, so the
    // acceptance alone must answer the asserted send). Through the store's
    // handleFrame, as the socket delivers it.
    act(() => {
      useChatStore.getState().handleFrame({ type: 'message_status', session_id: SESSION, client_message_id: clientMessageId!, state: 'received' })
    })
    const before = getMessages(useChatStore.getState().sessionsById[SESSION]!).filter((m) => m.status === 'error')
    expect(before, 'instrument: no error in the chat after the accepted send').toHaveLength(0)

    // Later, unrelated: the same server text, same chat, no asserted send.
    act(() => useChatStore.getState().handleFrame({ type: 'error', session_id: SESSION, message: SERVER_REFUSAL }))
    const errors = getMessages(useChatStore.getState().sessionsById[SESSION]!).filter((m) => m.status === 'error')
    const shown = errors.map((m) => m.content).join('\n')
    expect(errors.length, 'the refusal is visible in that chat').toBeGreaterThanOrEqual(1)
    expect(shown, 'the file sentence is not used for a refusal of something else').not.toMatch(/different workspace than the file/i)
    expect(shown, "the server's own words are shown").toContain(SERVER_REFUSAL)
  })

  it('mark-ask-workspace: the next PLAIN send to the chat ends the asserted claim; a refusal after it keeps the server words', async () => {
    // An asserted ask goes out and is never answered; the person then sends
    // an ordinary message to the same chat. A refusal arriving after that
    // belongs to the plain send, not to the file, so it keeps the server's
    // own words.
    seedChatWorkspace(OTHER_WS)
    await ask()
    expect(messageFrames(), 'the ask reached the server').toHaveLength(1)
    expect(messageFrames()[0].metadata?.workspace_id, 'instrument: the ask asserted the file workspace').toBe(FILE_WS)

    // The ask flipped the chat to streaming; reset only that flag so the plain
    // send takes the ordinary send branch (same approach as chatSendPath.test.ts).
    const bucket = useChatStore.getState().sessionsById[SESSION]
    useChatStore.setState({ isStreaming: false, sessionsById: { [SESSION]: { ...bucket!, isStreaming: false } } as never })

    await sendToChat('Plain follow-up', { text: 'A plain follow-up', sessionId: SESSION, agentId: AGENT, workspaceId: null, files: [] })
    const frames = messageFrames()
    expect(frames, 'instrument: the plain send reached the server').toHaveLength(2)
    expect(frames[1].session_id).toBe(SESSION)
    expect(frames[1].metadata?.workspace_id, 'instrument: the plain send asserts nothing beyond the chat own workspace').not.toBe(FILE_WS)

    act(() => useChatStore.getState().handleFrame({ type: 'error', session_id: SESSION, message: SERVER_REFUSAL }))
    const errors = getMessages(useChatStore.getState().sessionsById[SESSION]!).filter((m) => m.status === 'error')
    const shown = errors.map((m) => m.content).join('\n')
    expect(errors.length, 'the refusal is visible in that chat').toBeGreaterThanOrEqual(1)
    expect(shown, 'the file sentence is not used for the plain send refusal').not.toMatch(/different workspace than the file/i)
    expect(shown, "the server's own words are shown").toContain(SERVER_REFUSAL)
  })
})
