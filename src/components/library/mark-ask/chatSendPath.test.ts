// chatSendPath.test.ts — THE PM CONDITION (lane C stage 4, second pass).
//
// One test proving the EXISTING chat-send path carries the composed ask —
// place + marked content + request — UNCHANGED, with no media refs and no
// extra wire field (team-lead brief, 3 Dec 2026; founder Q136 removed the
// picture, so the ask must ride as a plain text message).
//
// What is REAL here (the point of the row): the real submitMarkAsk pipeline
// hand-off, the real sendToChat (src/lib/bound-send.ts::sendToChat), the real
// chat-store sendMessage with its real frame building
// (src/store/chat/slices/outbound-lifecycle.ts), and the real
// MessageFrame shape (src/lib/api/generated/asyncapi-types.ts). Mocked at the
// process edges only: the socket (connection.send captures the wire frame —
// the ordinary harness posture of browserAnnotate.test.ts) and the drift
// listing (fetchLibraryEntries). uploadFiles is the same loud tripwire as in
// submitMarkAsk.test.ts: a leftover upload must fail this row, not the network.
//
// Oracle sources (no implementation output — the modules do not exist):
// - "carries the composed place+content+request text unchanged": the frame's
//   `content` must EQUAL composeAskMessage's output for the same parts.
// - "no media refs": the wire `media` field (attached only when mediaRefs is
//   non-empty — outbound-lifecycle.ts buildMessageFrame sites) must be absent.
// - "no extra wire field": the ask frame's field set must equal the field set
//   of a CONTROL plain-text message sent through the same real path — an
//   ordinary typed message is the shape the ask is allowed to have.
// The store's isStreaming state is reset between the control send and the ask
// so both take the same ordinary session-carrying branch of sendMessage.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { submitMarkAsk } from './submitMarkAsk'
import { composeAskMessage } from './composeAskMessage'
import { sendToChat } from '@/lib/bound-send'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import { queryClient } from '@/lib/queryClient'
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
  return {
    ...actual,
    fetchLibraryEntries: vi.fn(),
  }
})

import { uploadFiles } from '@/lib/api'
import { fetchLibraryEntries } from '@/lib/api/library'

const mockUploadFiles = vi.mocked(uploadFiles)
const mockFetchLibraryEntries = vi.mocked(fetchLibraryEntries)

// The socket edge: every wire frame both sends put out is captured here.
const sendFrameSpy = vi.fn((frame: ClientFrame) => {
  void frame
  return true
})

function makeEntry(overrides: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name: 'plan.xlsx',
    path: 'reports/q4/plan.xlsx',
    is_dir: false,
    is_hidden: false,
    size: 12345,
    modified_at: '2026-12-03T08:00:00Z',
    is_text_editable: false,
    ...overrides,
  }
}

const PATH = 'reports/q4/plan.xlsx'
const PLACE = 'Sheet "Sales", cells B2:F11'
// The marked content as the wrapper hands it over: one line per row, cells
// separated by " | " (place.ts::formatExcelContent).
const CONTENT = 'Q1 | Q2 | Q3\n12 | 47 | 83'
const REQUEST = 'Move the totals row under the December column'
const CONTROL_TEXT = 'An ordinary typed message.'

function resetStreamingBucket(): void {
  // The ordinary send flips the target bucket's isStreaming (its own turn
  // starts); the next send would then take the mid-turn steering branch.
  // REUSE the bucket the control send itself created — every field the
  // store's real code reads (history state, message arrays) is then the
  // store's own shape, not a hand-made stub (a stub broke the first run in
  // history-live.ts) — and flip only the streaming flag.
  const bucket = useChatStore.getState().sessionsById['sess-1']
  if (!bucket) return
  useChatStore.setState({
    isStreaming: false,
    sessionsById: { 'sess-1': { ...bucket, isStreaming: false } } as never,
  })
}

describe('the PM condition — the ask rides the existing chat-send path unchanged', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // The same minimal store posture the annotate precedent uses; the chat
    // store's sendMessage stays REAL — the frame building is under test.
    useSessionStore.setState({ activeSessionId: 'sess-1', activeAgentId: 'agent-1' })
    useChatStore.setState({ isStreaming: false, sessionsById: {} })
    useConnectionStore.setState({ isConnected: true, connection: { send: sendFrameSpy } as never })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    mockFetchLibraryEntries.mockResolvedValue([makeEntry()]) // unchanged listing
    // The chat is loaded in the SAME workspace as the file ('ws-1'), so both
    // the control message and the ask carry metadata.workspace_id 'ws-1'
    // (whether the client sends the chat's workspace or the file's; #2054
    // Q3). With both frames on the same workspace the field-set equality
    // below stays exactly as strict; no key is allow-listed.
    queryClient.removeQueries({ queryKey: ['session-detail'] })
    queryClient.setQueryData(['sessions'], [{ id: 'sess-1', agent_id: 'agent-1', title: 'A chat', workspace_id: 'ws-1' }])
  })

  afterEach(() => {
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
  })

  it('the composed place+content+request text reaches the wire unmodified, with no media field and no extra wire field', async () => {
    // 1. CONTROL: an ordinary plain-text message through the same real path.
    await sendToChat('Control plain text', {
      text: CONTROL_TEXT,
      sessionId: 'sess-1',
      agentId: 'agent-1',
      workspaceId: 'ws-1',
      files: [],
    })
    resetStreamingBucket()

    // 2. THE ASK: the full real submit pipeline, socket captured.
    await submitMarkAsk({
      entry: makeEntry(),
      place: PLACE,
      content: CONTENT,
      request: REQUEST,
      sessionId: 'sess-1',
      agentId: 'agent-1',
      workspaceId: 'ws-1',
    })

    expect(mockUploadFiles, 'Q136: a stage-4 ask uploads nothing').not.toHaveBeenCalled()
    expect(mockFetchLibraryEntries, 'the M-11 drift re-read ran before the send').toHaveBeenCalledTimes(1)

    expect(sendFrameSpy).toHaveBeenCalledTimes(2)
    const control = sendFrameSpy.mock.calls[0][0] as MessageFrame
    const ask = sendFrameSpy.mock.calls[1][0] as MessageFrame

    // Both frames carry the same workspace (the file's, which is the chat's).
    expect(control.metadata?.workspace_id, 'instrument: the control frame names the chat workspace').toBe('ws-1')
    expect(ask.metadata?.workspace_id, 'the ask names the file workspace').toBe('ws-1')

    // The ask is an ordinary message frame, pinned to the captured chat.
    expect(ask.type).toBe('message')
    expect(ask.session_id, 'pinned to the chat the ask was composed against').toBe('sess-1')

    // UNCHANGED: the wire text is exactly the composed ask text.
    expect(ask.content, 'the composed place+content+request text must reach the wire unchanged').toBe(
      composeAskMessage({ path: PATH, place: PLACE, content: CONTENT, request: REQUEST }),
    )
    // Legibility of the same claim (distinct failure messages per block):
    expect(ask.content).toContain(PATH)
    expect(ask.content).toContain(PLACE)
    expect(ask.content).toContain(`> ${CONTENT.split('\n')[0]}`)
    expect(ask.content).toContain(REQUEST)

    // NO media refs: the wire `media` field must be absent (Q136 — no picture).
    expect('media' in ask, 'a stage-4 ask must carry no media field on the wire').toBe(false)

    // NO extra wire field: the ask frame's field set equals an ordinary
    // text message's field set, key for key.
    expect(Object.keys(ask).sort(), 'the ask adds no wire field beyond an ordinary text message').toEqual(
      Object.keys(control).sort(),
    )
  })
})
