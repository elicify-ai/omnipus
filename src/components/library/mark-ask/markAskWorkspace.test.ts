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
import { aliasNewChat, getDraft, restoreIntoDraft, setDraftText, useDraftStore } from '@/store/chat/drafts'
import { initialDraftState } from '@/store/chat/draft-state'
import { queryClient } from '@/lib/queryClient'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { getMessages } from '@/store/chat/messages'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import { useUiStore } from '@/store/ui'
import { ASKS_IN_TWO_WORKSPACES_TEXT } from '@/lib/asserted-workspace-refusal'
import { WsConnection } from '@/lib/ws'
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

beforeEach(() => {
  vi.clearAllMocks()
  // No queued or draining send carries over from an earlier row.
  useChatStore.setState({ outboundQueue: [], pendingDrainQueue: [] })
  queryClient.removeQueries({ queryKey: ['sessions'] })
  queryClient.removeQueries({ queryKey: ['session-detail'] })
  useSessionStore.setState({ activeSessionId: SESSION, activeAgentId: AGENT })
  useChatStore.setState({ isStreaming: false, sessionsById: {} })
  useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
  useWorkspacesStore.setState({ activeWorkspaceId: null })
  mockFetchLibraryEntries.mockResolvedValue([makeEntry()])
  // Each row starts with empty composer boxes: a row that ends with a box
  // left unchanged (the local-refusal rows) must not seed the next row.
  useDraftStore.setState(initialDraftState())
})

afterEach(() => {
  queryClient.removeQueries({ queryKey: ['sessions'] })
  queryClient.removeQueries({ queryKey: ['session-detail'] })
})

describe('submitMarkAsk — the file workspace goes to the server (founder Q3 A)', () => {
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

})

describe('submitMarkAsk — retry keeps the original workspace', () => {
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

})

describe('submitMarkAsk — recovered asks keep their workspace', () => {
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

// ── Reader #2 round (recovered-draft asserted workspace), on 134f7b2af.
// Fix rule (XD's proposal, accepted by the coordinator): the draft holds
// the recovered asks, each with its file workspace; at Send an ask counts
// while its `File: <path>` line (composeAskMessage.ts writes it first) is
// still in the box (Chief Architect key, not the exact text). None ->
// the chat's own workspace; all one workspace Y -> assert Y (ordinary text
// merged next to an ask goes out under Y: the server can only refuse);
// two or more different workspaces -> Send is refused locally (no frame,
// box unchanged; the sentence is not final and is not pinned here).

/** The last message frame on the wire is refused before the server took it
 *  (send_refused): its text is recovered into its chat's composer box. */
function refuseLastMessage(): MessageFrame {
  const frames = messageFrames()
  const last = frames[frames.length - 1]
  act(() => useChatStore.getState().handleFrame({
    type: 'send_refused', reason: 'wrong_chat', refused_frame: 'message', session_id: SESSION, client_message_id: last.client_message_id,
  }))
  const bucket = useChatStore.getState().sessionsById[SESSION]
  if (bucket) useChatStore.setState({ isStreaming: false, sessionsById: { [SESSION]: { ...bucket, isStreaming: false } } as never })
  return last
}

async function askFor(workspaceId: string, request: string): Promise<MessageFrame> {
  await submitMarkAsk({
    entry: makeEntry(), place: 'Sheet "Sales", cells B2:F11', content: 'Q1 | Q2', request,
    sessionId: SESSION, agentId: AGENT, workspaceId,
  })
  const frames = messageFrames()
  return frames[frames.length - 1]
}

async function ordinarySend(text: string): Promise<void> {
  await sendToChat('Plain message', { text, sessionId: SESSION, agentId: AGENT, workspaceId: null, files: [] })
}

/** Send the box and return the frame that went out. */
function sendTheBox(): MessageFrame {
  const before = messageFrames().length
  expect(submitDraft(), 'Send took the box').toBe(true)
  const frames = messageFrames()
  expect(frames.length, 'the box went on the wire').toBe(before + 1)
  return frames[frames.length - 1]
}

const ORDINARY = 'An ordinary question about something else'

describe('submitMarkAsk — merged and edited recovered asks', () => {
  it('mark-ask-merge guard: an ordinary send recovered into a box that holds a recovered ask goes out, with the ask, under the file workspace', async () => {
    seedChatWorkspace(OTHER_WS)
    await askFor(FILE_WS, 'Move the totals row')
    refuseLastMessage()
    await ordinarySend(ORDINARY)
    refuseLastMessage()
    expect(getDraft(SESSION).text, 'instrument: both texts are in the box').toContain(ORDINARY)
    const out = sendTheBox()
    expect(out.content, 'both texts go out together').toContain(ORDINARY)
    expect(out.metadata?.workspace_id, 'the ask text is still in the box: the file workspace is asserted').toBe(FILE_WS)
  })

  it('mark-ask-merge guard: ordinary text recovered FIRST, then an ask recovered into the same box: the box goes out under the file workspace', async () => {
    seedChatWorkspace(OTHER_WS)
    await ordinarySend(ORDINARY)
    refuseLastMessage()
    await askFor(FILE_WS, 'Move the totals row')
    refuseLastMessage()
    expect(getDraft(SESSION).text, 'instrument: both texts are in the box').toContain(ORDINARY)
    const out = sendTheBox()
    expect(out.content, 'both texts go out together').toContain(ORDINARY)
    expect(out.metadata?.workspace_id, 'the ask text is in the box: the file workspace is asserted').toBe(FILE_WS)
  })

  it('RED (mark-ask-merge): two asks from files of different workspaces recovered into one box: Send is refused locally, no frame, box unchanged', async () => {
    const FILE_WS_2 = 'ws-file-2'
    seedChatWorkspace(OTHER_WS)
    const first = await askFor(FILE_WS, 'First ask, about the first file')
    expect(first.metadata?.workspace_id, 'instrument: ask 1 asserted its file workspace').toBe(FILE_WS)
    refuseLastMessage()
    const second = await askFor(FILE_WS_2, 'Second ask, about the second file')
    expect(second.metadata?.workspace_id, 'instrument: ask 2 asserted its file workspace').toBe(FILE_WS_2)
    refuseLastMessage()
    const boxBefore = getDraft(SESSION).text
    expect(boxBefore, 'instrument: both asks are in the box').toContain('First ask, about the first file')
    expect(boxBefore, 'instrument: both asks are in the box').toContain('Second ask, about the second file')
    const framesBefore = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'no frame goes out for a box naming two workspaces').toBe(framesBefore)
    expect(getDraft(SESSION).text, 'the box is unchanged').toBe(boxBefore)
  })

  it('RED (mark-ask-edit): replacing the recovered ask with unrelated text (select all, type) sends under the chat own workspace', async () => {
    const askFrame = await askRefusedIntoTheBox()
    expect(getDraft(SESSION).text, 'instrument').toContain(askFrame.content)
    act(() => setDraftText(SESSION, 'Completely unrelated new question'))
    const out = sendTheBox()
    expect(out.content).toContain('Completely unrelated new question')
    expect(out.metadata?.workspace_id, "unrelated text names the chat's own workspace, no asserted file workspace").toBe(OTHER_WS)
  })

  it('mark-ask-edit: the person edits the question but leaves the File line: Send still asserts the file workspace', async () => {
    const askFrame = await askRefusedIntoTheBox()
    const box = getDraft(SESSION).text
    expect(box, 'instrument: the recovered ask starts with its File line').toMatch(/^File: reports\/q4\/plan\.xlsx$/m)
    expect(box, 'instrument: the request is in the box').toContain('Move the totals row')
    act(() => setDraftText(SESSION, box.replace('Move the totals row', 'Delete the totals row instead')))
    const out = sendTheBox()
    expect(out.content, 'the edited question went out').toContain('Delete the totals row instead')
    expect(out.content).not.toBe(askFrame.content)
    expect(out.metadata?.workspace_id, 'the File line is still in the box: the file workspace is asserted').toBe(FILE_WS)
  })

  it('RED (mark-ask-edit): the person deletes the File line: Send uses the chat own workspace', async () => {
    await askRefusedIntoTheBox()
    const box = getDraft(SESSION).text
    const withoutFileLine = box.split('\n').filter((line) => !line.startsWith('File: ')).join('\n')
    expect(withoutFileLine, 'instrument: the File line is gone, other text stays').not.toMatch(/^File: /m)
    expect(withoutFileLine.trim(), 'instrument').not.toBe('')
    act(() => setDraftText(SESSION, withoutFileLine))
    const out = sendTheBox()
    expect(out.content).not.toMatch(/^File: /m)
    expect(out.metadata?.workspace_id, "no File line left: the chat's own workspace").toBe(OTHER_WS)
  })

  it('mark-ask-edit guard: the recovered ask lightly appended to still sends under the file workspace', async () => {
    await askRefusedIntoTheBox()
    act(() => setDraftText(SESSION, `${getDraft(SESSION).text} (please)`))
    const out = sendTheBox()
    expect(out.content).toContain('(please)')
    expect(out.metadata?.workspace_id, 'the recovered ask, appended to, still asserts the file workspace').toBe(FILE_WS)
  })

  it('RED (mark-ask-newchat): a recovered ask in a new-chat draft keeps its file workspace when the draft moves to the created chat', async () => {
    // Store level: a Mark & ask is never sent from a new-chat key (it needs a
    // saved chat), so this pins only the draft move (drafts.ts aliasNewChat ->
    // restoreMoved), as asked.
    const NEW_KEY = '__new-markask-1'
    act(() => useDraftStore.setState((st) => ({ newChats: { ...st.newChats, [NEW_KEY]: { workspaceId: OTHER_WS, agentId: AGENT } as never } })))
    act(() => restoreIntoDraft(NEW_KEY, { text: 'Recovered ask text', files: [], libraryPicks: [], assertedWorkspaceId: FILE_WS }, null))
    expect(getDraft(NEW_KEY).assertedWorkspaceId, 'instrument: the new-chat draft holds the asserted workspace').toBe(FILE_WS)
    act(() => aliasNewChat(NEW_KEY, 'sess-created'))
    expect(getDraft('sess-created').text, 'instrument: the text moved').toContain('Recovered ask text')
    expect(getDraft('sess-created').assertedWorkspaceId, 'the asserted workspace moved with its text').toBe(FILE_WS)
  })

})

// ── Reader #3: same File line from two workspaces. Rule: N identical
// `File:` lines in the box keep at most N asks (occurrence count, not
// just the line text).

const W1 = 'ws-file'
const W2 = 'ws-file-2'

/** Ask A (W1) and ask B (W2) on the SAME path, both refused into the box. */
async function twoAsksSamePathInTheBox(): Promise<{ a: MessageFrame; b: MessageFrame }> {
  seedChatWorkspace(OTHER_WS)
  const a = await askFor(W1, 'Ask A: move the totals row')
  refuseLastMessage()
  const b = await askFor(W2, 'Ask B: colour the header')
  refuseLastMessage()
  expect(a.metadata?.workspace_id, 'instrument: ask A asserted W1').toBe(W1)
  expect(b.metadata?.workspace_id, 'instrument: ask B asserted W2').toBe(W2)
  const fileLine = a.content.split('\n')[0]
  expect(fileLine, 'instrument: ask A starts with its File line').toMatch(/^File: /)
  expect(b.content.split('\n')[0], 'instrument: both asks name the same File line').toBe(fileLine)
  const box = getDraft(SESSION).text
  expect(box, 'instrument: ask A is in the box').toContain(a.content)
  expect(box, 'instrument: ask B is in the box').toContain(b.content)
  return { a, b }
}

function withoutBlock(box: string, block: string): string {
  const next = box.replace(`${block}\n`, '').replace(`\n${block}`, '').replace(block, '')
  expect(next, 'instrument: the block was removed').not.toContain(block)
  return next
}

function fileLineCount(text: string, fileLine: string): number {
  return text.split('\n').filter((line) => line === fileLine).length
}

describe('submitMarkAsk — same-file-line workspace ownership', () => {
  it('RED (mark-ask-sameline): two asks on the same path from two workspaces; the person deletes ask B: Send asserts W1 only, no local refusal', async () => {
    const { a, b } = await twoAsksSamePathInTheBox()
    const left = withoutBlock(getDraft(SESSION).text, b.content)
    expect(fileLineCount(left, a.content.split('\n')[0]), 'instrument: one File line remains').toBe(1)
    act(() => setDraftText(SESSION, left))
    const before = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'Send is not refused: one ask, one workspace').toBe(before + 1)
    const out = messageFrames()[messageFrames().length - 1]
    expect(out.content).toContain('Ask A: move the totals row')
    expect(out.metadata?.workspace_id, "ask A's workspace").toBe(W1)
  })

  it('RED (mark-ask-sameline): mirror: the person deletes ask A: Send asserts W2 only, no local refusal', async () => {
    const { a, b } = await twoAsksSamePathInTheBox()
    const left = withoutBlock(getDraft(SESSION).text, a.content)
    expect(fileLineCount(left, b.content.split('\n')[0]), 'instrument: one File line remains').toBe(1)
    act(() => setDraftText(SESSION, left))
    const before = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'Send is not refused: one ask, one workspace').toBe(before + 1)
    const out = messageFrames()[messageFrames().length - 1]
    expect(out.content).toContain('Ask B: colour the header')
    expect(out.metadata?.workspace_id, "ask B's workspace").toBe(W2)
  })

  it('mark-ask-sameline guard: both asks kept (two identical File lines, two workspaces): Send is refused locally, no frame, box unchanged', async () => {
    await twoAsksSamePathInTheBox()
    const boxBefore = getDraft(SESSION).text
    const before = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'no frame for a box naming two workspaces').toBe(before)
    expect(getDraft(SESSION).text, 'the box is unchanged').toBe(boxBefore)
  })

  it('RED (mark-ask-sameline): the SAME ask recovered twice into the box is one workspace: Send asserts it, no local refusal', async () => {
    seedChatWorkspace(OTHER_WS)
    const first = await askFor(W1, 'Ask A: move the totals row')
    refuseLastMessage()
    const again = await askFor(W1, 'Ask A: move the totals row')
    refuseLastMessage()
    expect(again.content, 'instrument: the same ask text twice').toBe(first.content)
    const before = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'Send is not refused').toBe(before + 1)
    expect(messageFrames()[messageFrames().length - 1].metadata?.workspace_id, 'the one workspace').toBe(W1)
  })

  // ── Excel round (fix B, Chief Architect ruling 05:44Z): two IDENTICAL asks
  // (same file, same text) from two workspaces in one box. When one is
  // deleted, the box cannot tell which workspace's ask is left, so Send is
  // refused locally: no frame, box unchanged.

  it('RED (mark-ask-identical): two identical asks from two workspaces, recovered into one box (shown once): Send is refused locally, no frame, box unchanged', async () => {
    seedChatWorkspace(OTHER_WS)
    const a = await askFor(W1, 'Ask: move the totals row')
    refuseLastMessage()
    const b = await askFor(W2, 'Ask: move the totals row')
    refuseLastMessage()
    expect(a.metadata?.workspace_id, 'instrument: the first ask asserted W1').toBe(W1)
    expect(b.metadata?.workspace_id, 'instrument: the second ask asserted W2').toBe(W2)
    expect(b.content, 'instrument: the two asks are the same text').toBe(a.content)
    // Recovering the same text again does not repeat it in the box
    // (drafts.ts mergeRestoredText): the box shows the ask ONCE while both
    // workspaces' asks were recovered. That is the state the ruling covers:
    // the box cannot tell which workspace the ask it shows belongs to.
    const left = getDraft(SESSION).text
    expect(left.split(a.content).length - 1, 'instrument: exactly one copy of the identical ask is in the box').toBe(1)
    const before = messageFrames().length
    act(() => { submitDraft() })
    expect(messageFrames().length, 'no frame: which workspace the remaining ask belongs to is not known').toBe(before)
    expect(getDraft(SESSION).text, 'the box is unchanged').toBe(left)
  })

})

// ── Round 6, cr item R5-A (drafts.ts withCountingAsks): ask A (W1) and
// ask B (W2) share one File line but differ in their request text. The
// person EDITS one ask's request and then DELETES the other ask's block.
// One File line is left, no recovered ask is whole any more, and the line
// goes to the FIRST record (A) whichever ask survived; fix B (identical
// text) does not apply because the original texts differ. The chat is W1's,
// so a frame asserting W1 would be accepted by the server. Expected: the
// surviving File line's owner is ambiguous (two asks from two workspaces
// with that line, fewer lines than asks, none whole), so Send is refused
// locally: no frame, box unchanged, the two-workspaces toast.

const REQ_A = 'Ask A: move the totals row'
const REQ_B = 'Ask B: colour the header'

/** Ask A (W1) and ask B (W2), same File line, different request text, both
 *  refused into the box of a chat that belongs to W1. */
async function twoAsksSameLineInAW1Chat(): Promise<{ a: MessageFrame; b: MessageFrame; fileLine: string }> {
  seedChatWorkspace(W1)
  const a = await askFor(W1, REQ_A)
  refuseLastMessage()
  const b = await askFor(W2, REQ_B)
  refuseLastMessage()
  expect(a.metadata?.workspace_id, 'instrument: ask A asserted W1').toBe(W1)
  expect(b.metadata?.workspace_id, 'instrument: ask B asserted W2').toBe(W2)
  const fileLine = a.content.split('\n')[0]
  expect(fileLine, 'instrument: ask A starts with its File line').toMatch(/^File: /)
  expect(b.content.split('\n')[0], 'instrument: both asks name the same File line').toBe(fileLine)
  expect(b.content, 'instrument: the two asks differ in their text').not.toBe(a.content)
  const box = getDraft(SESSION).text
  expect(box, 'instrument: ask A is in the box').toContain(a.content)
  expect(box, 'instrument: ask B is in the box').toContain(b.content)
  useUiStore.setState({ toasts: [] })
  return { a, b, fileLine }
}

/** Send the box; expect a local refusal: no frame, box unchanged, the toast. */
function expectRefusedLocally(boxBefore: string): void {
  const before = messageFrames().length
  act(() => { submitDraft() })
  const sent = messageFrames().slice(before).map((f) => `frame asserting ${f.metadata?.workspace_id ?? '(none)'}: ${f.content.split('\n').filter((line) => line.startsWith('Ask')).join(' / ')}`)
  expect(sent, 'no frame: the remaining File line could belong to either workspace').toEqual([])
  expect(getDraft(SESSION).text, 'the box is unchanged').toBe(boxBefore)
  expect(useUiStore.getState().toasts.map((t) => t.message), 'the two-workspaces toast').toContain(ASKS_IN_TWO_WORKSPACES_TEXT)
}

describe('submitMarkAsk — ambiguous edited same-line asks', () => {
  it('RED (mark-ask-edited-sameline): edit ask B, then delete ask A: the one File line left has two possible owners: Send is refused locally', async () => {
    const { a, fileLine } = await twoAsksSameLineInAW1Chat()
    act(() => setDraftText(SESSION, getDraft(SESSION).text.replace(REQ_B, `${REQ_B} in blue, please`)))
    expect(getDraft(SESSION).text, 'instrument: B was edited').toContain(`${REQ_B} in blue, please`)
    act(() => setDraftText(SESSION, withoutBlock(getDraft(SESSION).text, a.content)))
    const box = getDraft(SESSION).text
    expect(fileLineCount(box, fileLine), 'instrument: one File line left').toBe(1)
    expect(box, 'instrument: only B (edited) is left').not.toContain(REQ_A)
    expectRefusedLocally(box)
  })

  it('RED (mark-ask-edited-sameline): mirror: edit ask A, then delete ask B: the one File line left has two possible owners: Send is refused locally', async () => {
    const { b, fileLine } = await twoAsksSameLineInAW1Chat()
    act(() => setDraftText(SESSION, getDraft(SESSION).text.replace(REQ_A, `${REQ_A} to the top`)))
    expect(getDraft(SESSION).text, 'instrument: A was edited').toContain(`${REQ_A} to the top`)
    act(() => setDraftText(SESSION, withoutBlock(getDraft(SESSION).text, b.content)))
    const box = getDraft(SESSION).text
    expect(fileLineCount(box, fileLine), 'instrument: one File line left').toBe(1)
    expect(box, 'instrument: only A (edited) is left').not.toContain(REQ_B)
    expectRefusedLocally(box)
  })

  it('mark-ask-edited-sameline control (fix B): identical asks from two workspaces, texts untouched, one of two copies deleted: Send is still refused locally', async () => {
    seedChatWorkspace(W1)
    const a = await askFor(W1, REQ_A)
    refuseLastMessage()
    const b = await askFor(W2, REQ_A)
    refuseLastMessage()
    expect(b.content, 'instrument: the two asks are the same text').toBe(a.content)
    // The box shows the identical ask once (mergeRestoredText); the person
    // pastes a second copy, then deletes one copy: the text is untouched.
    act(() => setDraftText(SESSION, `${getDraft(SESSION).text}\n${a.content}`))
    expect(getDraft(SESSION).text.split(a.content).length - 1, 'instrument: two copies in the box').toBe(2)
    // Delete exactly ONE copy (the pasted one at the end); withoutBlock would
    // remove every copy.
    act(() => setDraftText(SESSION, getDraft(SESSION).text.replace(`\n${a.content}`, '')))
    const box = getDraft(SESSION).text
    expect(box.split(a.content).length - 1, 'instrument: one untouched copy left').toBe(1)
    useUiStore.setState({ toasts: [] })
    expectRefusedLocally(box)
  })

  it('mark-ask-edited-sameline green control: ONE ask only (W2, in a W1 chat), its text edited: Send keeps the ask own workspace', async () => {
    seedChatWorkspace(W1)
    const b = await askFor(W2, REQ_B)
    refuseLastMessage()
    expect(b.metadata?.workspace_id, 'instrument: the ask asserted W2').toBe(W2)
    act(() => setDraftText(SESSION, getDraft(SESSION).text.replace(REQ_B, `${REQ_B} in blue, please`)))
    expect(getDraft(SESSION).text, 'instrument: the ask was edited').toContain(`${REQ_B} in blue, please`)
    const out = sendTheBox()
    expect(out.content).toContain(`${REQ_B} in blue, please`)
    expect(out.metadata?.workspace_id, "the edited ask keeps its own workspace (W2), not the chat's").toBe(W2)
  })

})

describe('submitMarkAsk — kept and queued asks keep their workspace', () => {
  // ── Hole c2 (mutation run r4-2054-mut-c2.log): a Mark & ask made while the
  // server cannot take sends yet (send capability 'unsupported') is KEPT in
  // the box (bound-send.ts passGate -> keepInDraft). Sent later with Send, it
  // must still assert the file's workspace.

  it("mark-ask-kept guard: an ask kept in the box while sends are unsupported, sent later with Send, still asserts the FILE workspace", async () => {
    seedChatWorkspace(OTHER_WS)
    const unsupported = Object.create(WsConnection.prototype) as WsConnection
    Object.defineProperty(unsupported, 'sendCapability', { get: () => 'unsupported' })
    Object.defineProperty(unsupported, 'send', { value: sendFrameSpy })
    useConnectionStore.setState({ isConnected: true, connection: unsupported })
    await ask().catch(() => undefined)
    expect(messageFrames(), 'instrument: nothing went on the wire while sends are unsupported').toHaveLength(0)
    const kept = getDraft(SESSION).text
    expect(kept, 'instrument: the ask was kept in the box').toMatch(/^File: reports\/q4\/plan\.xlsx/m)
    expect(kept, 'instrument: the ask text is in the box').toContain('Move the totals row')
    // The server can take sends now (a stand-in transport counts as supported).
    useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
    const out = sendTheBox()
    expect(out.content).toContain('Move the totals row')
    expect(out.metadata?.workspace_id, "the kept ask asserts the FILE's workspace, not the chat's").toBe(FILE_WS)
  })

  // ── Outbound queue: while the send capability is not yet confirmed, passGate
  // (bound-send.ts) stores the WHOLE submission in the outbound queue; the
  // drain (store.ts drainQueuedMessage -> drainSubmission) sends it later.

  it("mark-ask-queued guard: an ask queued while sends are unconfirmed, drained later, asserts the FILE workspace", async () => {
    seedChatWorkspace(OTHER_WS)
    useChatStore.setState({ outboundQueue: [], pendingDrainQueue: [] })
    const unconfirmed = Object.create(WsConnection.prototype) as WsConnection
    Object.defineProperty(unconfirmed, 'sendCapability', { get: () => 'unconfirmed' })
    Object.defineProperty(unconfirmed, 'send', { value: sendFrameSpy })
    useConnectionStore.setState({ isConnected: true, connection: unconfirmed })
    await ask().catch(() => undefined)
    expect(messageFrames(), 'instrument: nothing went on the wire while sends are unconfirmed').toHaveLength(0)
    const queue = useChatStore.getState().outboundQueue
    expect(queue, 'instrument: the ask is in the outbound queue').toHaveLength(1)
    const item = queue[0]
    expect(typeof item !== 'string' && item.submission !== undefined, 'instrument: the queue holds the whole submission').toBe(true)
    // The capability is confirmed: the queue drains (a stand-in transport counts as supported).
    useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
    act(() => useChatStore.getState().drainOutboundQueue())
    await vi.waitFor(() => expect(messageFrames(), 'the drained ask went on the wire').toHaveLength(1))
    const out = messageFrames()[0]
    expect(out.content).toContain('Move the totals row')
    expect(out.session_id, 'to the chat it was written in').toBe(SESSION)
    expect(out.metadata?.workspace_id, "the drained ask asserts the FILE's workspace, not the chat's").toBe(FILE_WS)
  })
})
