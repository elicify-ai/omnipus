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
// The rows labelled RED (mark-ask-workspace) were written red before the
// implementation (b6d426f6f part 1, 7d127adfc part 2) and are green since.
//
// The refusal sentence is pinned EXACTLY (REFUSAL_TEXT below, a literal copy
// of src/lib/asserted-workspace-refusal.ts::ASSERTED_WORKSPACE_REFUSAL_TEXT,
// deliberately not imported, so a change to the product text fails here). It
// cannot be confused with the server's raw text (SERVER_REFUSAL), which also
// names the workspace.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import { submitMarkAsk } from './submitMarkAsk'
import { sendToChat, submitDraft } from '@/lib/bound-send'
import { getDraft, setDraftText } from '@/store/chat/drafts'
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
// The plain sentence the person sees for a refused asserted send.
const REFUSAL_TEXT =
  "I couldn't take this request: this chat belongs to a different workspace than the file you marked. Open a chat in the file's workspace and send it again."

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

/** A Mark & ask the server refused before taking it (send_refused): the
 *  ask's text is recovered into the chat's composer box (bound-send.ts
 *  onSendRefused -> restoreSubmission). Returns the ask frame. */
async function askRefusedIntoTheBox(): Promise<MessageFrame> {
  seedChatWorkspace(OTHER_WS)
  await ask()
  const askFrame = messageFrames()[0]
  expect(askFrame?.metadata?.workspace_id, 'instrument: the ask asserted the file workspace').toBe(FILE_WS)
  act(() => useChatStore.getState().handleFrame({
    type: 'send_refused', reason: 'wrong_chat', refused_frame: 'message', session_id: SESSION, client_message_id: askFrame.client_message_id,
  }))
  expect(getDraft(SESSION).text, 'instrument: the refused ask is back in the composer box').toContain(askFrame.content)
  // The ask flipped the chat to streaming; reset only that flag so Send takes
  // the ordinary send branch (same approach as chatSendPath.test.ts).
  const bucket = useChatStore.getState().sessionsById[SESSION]
  if (bucket) useChatStore.setState({ isStreaming: false, sessionsById: { [SESSION]: { ...bucket, isStreaming: false } } as never })
  return askFrame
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
    expect(errors.map((m) => m.content), 'exactly the plain sentence, not the server raw text').toContain(REFUSAL_TEXT)
    expect(errors.map((m) => m.content), 'the server raw text is not shown for the asserted send').not.toContain(SERVER_REFUSAL)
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
    expect(errors.map((m) => m.content), 'and not the exact file sentence').not.toContain(REFUSAL_TEXT)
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
    expect(errors.map((m) => m.content), 'and not the exact file sentence').not.toContain(REFUSAL_TEXT)
    expect(shown, "the server's own words are shown").toContain(SERVER_REFUSAL)
  })

  it('RED (mark-ask-retry): a Mark & ask send that failed on the wire, retried with Retry, still asserts the FILE workspace', async () => {
    // Chat in ws-other, file in ws-file. The first socket send fails (the
    // connection dropped: "press Retry to resend"); the person presses Retry
    // (the store's resendMessage). The resent frame must assert the file's
    // workspace like the first one did; asserting the chat's own workspace
    // would let the server accept the ask into a chat of another workspace,
    // which the client no longer refuses (founder Q3 A).
    seedChatWorkspace(OTHER_WS)
    let failNextMessage = true
    const socket = vi.fn((frame: ClientFrame) => {
      if (frame.type === 'message' && failNextMessage) {
        failNextMessage = false
        return false
      }
      return true
    })
    useConnectionStore.setState({ isConnected: true, connection: { send: socket } as never })

    // The failed first send may or may not reject submitMarkAsk; either way
    // the row must be kept for Retry, which is what is checked below.
    await ask().catch(() => undefined)
    const sentFrames = (): MessageFrame[] => socket.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
    expect(sentFrames(), 'instrument: the first send was attempted').toHaveLength(1)
    expect(sentFrames()[0].metadata?.workspace_id, 'instrument: the first send asserted the file workspace').toBe(FILE_WS)
    const messageId = sentFrames()[0].client_message_id!
    const row = useChatStore.getState().sessionsById[SESSION]?.messagesById[messageId]
    expect(row?.deliveryStatus, 'instrument: the row is kept as failed, so Retry is offered').toBe('failed')

    act(() => useChatStore.getState().resendMessage(messageId))
    const frames = sentFrames()
    expect(frames, 'the Retry put the ask back on the wire').toHaveLength(2)
    expect(frames[1].session_id, 'to the same chat').toBe(SESSION)
    expect(frames[1].client_message_id, 'the same message, resent in place').toBe(messageId)
    expect(frames[1].metadata?.workspace_id, "the retried ask asserts the FILE's workspace, not the chat's").toBe(FILE_WS)

    // The server refuses the retried ask: the person sees the plain sentence.
    act(() => useChatStore.getState().handleFrame({ type: 'error', session_id: SESSION, message: SERVER_REFUSAL }))
    const errors = getMessages(useChatStore.getState().sessionsById[SESSION]!).filter((m) => m.status === 'error')
    expect(errors.map((m) => m.content), 'the plain sentence after a retried asserted send').toContain(REFUSAL_TEXT)
  })

  it('mark-ask-retry: Retry of an ORDINARY failed message is unchanged: it carries the chat own workspace and the same fields', async () => {
    // Guard for the fix: only an asserted send keeps the file workspace on
    // Retry; an ordinary message keeps naming its chat's own workspace.
    seedChatWorkspace(OTHER_WS)
    let failNextMessage = true
    const socket = vi.fn((frame: ClientFrame) => {
      if (frame.type === 'message' && failNextMessage) {
        failNextMessage = false
        return false
      }
      return true
    })
    useConnectionStore.setState({ isConnected: true, connection: { send: socket } as never })

    await sendToChat('Plain message', { text: 'An ordinary message', sessionId: SESSION, agentId: AGENT, workspaceId: null, files: [] }).catch(() => undefined)
    const sentFrames = (): MessageFrame[] => socket.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
    expect(sentFrames(), 'instrument: the first send was attempted').toHaveLength(1)
    const first = sentFrames()[0]
    expect(first.metadata?.workspace_id, 'instrument: an ordinary send names the chat own workspace').toBe(OTHER_WS)
    const messageId = first.client_message_id!
    expect(useChatStore.getState().sessionsById[SESSION]?.messagesById[messageId]?.deliveryStatus, 'instrument: kept as failed').toBe('failed')

    act(() => useChatStore.getState().resendMessage(messageId))
    const frames = sentFrames()
    expect(frames, 'the Retry put the message back on the wire').toHaveLength(2)
    const resent = frames[1]
    expect(resent.session_id).toBe(SESSION)
    expect(resent.client_message_id, 'the same message, resent in place').toBe(messageId)
    expect(resent.content, 'the same text').toBe(first.content)
    expect(resent.metadata?.workspace_id, 'the chat own workspace, as before').toBe(OTHER_WS)
    expect(Object.keys(resent).sort(), 'the same wire fields as the first attempt').toEqual(Object.keys(first).sort())
  })

  it('RED (mark-ask-recover): a refused Mark & ask recovered into the box and sent again with Send still asserts the FILE workspace', async () => {
    const askFrame = await askRefusedIntoTheBox()
    expect(submitDraft(), 'Send took the recovered text').toBe(true)
    const frames = messageFrames()
    expect(frames, 'the recovered ask is on the wire again').toHaveLength(2)
    expect(frames[1].session_id).toBe(SESSION)
    expect(frames[1].content, 'the same ask text').toContain(askFrame.content)
    expect(frames[1].metadata?.workspace_id, "the recovered ask asserts the FILE's workspace, not the chat's").toBe(FILE_WS)
  })

  it('RED (mark-ask-recover): switching to another chat and back does not end the recovered ask workspace; Send asserts the FILE workspace', async () => {
    const askFrame = await askRefusedIntoTheBox()
    act(() => useSessionStore.setState({ activeSessionId: 'sess-2', activeAgentId: AGENT }))
    act(() => useSessionStore.setState({ activeSessionId: SESSION, activeAgentId: AGENT }))
    expect(getDraft(SESSION).text, 'instrument: the recovered text is still in the box').toContain(askFrame.content)
    expect(submitDraft(), 'Send took the recovered text').toBe(true)
    const frames = messageFrames()
    expect(frames, 'the recovered ask is on the wire again').toHaveLength(2)
    expect(frames[1].session_id).toBe(SESSION)
    expect(frames[1].metadata?.workspace_id, "after a chat change the recovered ask still asserts the FILE's workspace").toBe(FILE_WS)
  })

  it('mark-ask-recover: clearing the box ends the recovered ask workspace; a new message typed there names the chat own workspace', async () => {
    // Guard for the fix (Chief Architect rule: the workspace lives and dies
    // with the draft text). Green before the fix too, where no workspace is
    // ever kept with the box.
    await askRefusedIntoTheBox()
    act(() => setDraftText(SESSION, ''))
    act(() => setDraftText(SESSION, 'Something else entirely'))
    expect(submitDraft(), 'Send took the new text').toBe(true)
    const frames = messageFrames()
    expect(frames, 'the new message is on the wire').toHaveLength(2)
    expect(frames[1].content).toContain('Something else entirely')
    expect(frames[1].metadata?.workspace_id, "a new message after clearing the box names the chat's own workspace").toBe(OTHER_WS)
  })
})
