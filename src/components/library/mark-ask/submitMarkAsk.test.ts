// submitMarkAsk.test.ts — the mark-and-ask submit orchestration (epic #2054,
// part-stage4.md M-7 / M-11 / M-12, M-B4 / M-B5 / M-B7, US-M3; test-plan rows
// M-T10/T11/T13's unit core and the M-T09 through-line) — SECOND PASS,
// text-only.
//
// Rewritten per founder Q136 (3 Dec 10:54Z) and the Chief Architect's ruling
// (3 Dec 10:59Z): NO picture in stage 4. The upload → media://ref → media
// array ride of M-7 as first written is gone; the submit composes the ask
// TEXT (path, place, marked content, request — see composeAskMessage.test.ts)
// and hands it to the EXISTING pinned send pipeline. Every upload/mediaRefs/
// PNG row of pass 1 is replaced by its text-only counterpart; the refusal,
// drift, abort and pinning rows survive reshaped (they were written to hold
// under either outcome — see the lane C first-pass report).
//
// Harness mirrors src/lib/browserAnnotate.test.ts — the precedent M-7 names:
// the network edge is mocked (fetchLibraryEntries — the M-11 drift listing;
// uploadFiles as a LOUD tripwire that rejects, so a leftover upload fails the
// row instead of hitting the network) and the stores are real; the store-level
// sendMessage spy observes what the REAL sendToChat pipeline hands the store
// (browserAnnotate.test.ts asserts on the same boundary). The wire-level half
// of the PM condition — the composed text UNCHANGED on the socket frame, no
// media field, no extra wire field — is chatSendPath.test.ts.
//
// Oracle: M-7's ordered pipeline as amended — freeze-then-refuse BEFORE
// sending (busy, no chat open, not connected; one honest sentence, nothing
// sent; a chat of another workspace is NOT refused on the client since
// founder Q3 A — the ask asserts the file's workspace and the server
// refuses, see markAskWorkspace.test.ts), M-11's send-time drift re-read of the file's directory listing
// (modified_at + size, entry missing = deleted/renamed), M-B4's pinned send
// (captured session, text-only — no media refs), M-12's abort (nothing is
// half-sent: an aborted submit never lands a message).
//
// RECONCILIATION (second pass, same test author; implementation by lane C
// landed as 34af96d18/61e567c84/17e62e114): the pack's assumed content shape
// was string[]; the landed submitMarkAsk takes the marked content as one
// STRING (place.ts::formatExcelContent output) plus an optional context
// line — rows reshaped to the landed signature, no oracle weakened. The
// refusal messages the pack pinned with noun-level regexes are matched by the
// landed MARK_ASK_TEXT constants; one row was ADDED for the landed
// not-connected refusal (US-M3's "cannot be sent … told plainly", the
// annotate flow's own offline refusal).
//
// Module (landed): ./submitMarkAsk.ts
//   submitMarkAsk({ entry, place, request, context?, content?, sessionId,
//                   agentId, workspaceId, signal? }) → Promise<void>
//     content: string — the marked content's text; file/PNG parameter
//     REMOVED (Q136).
//   MarkAskBusyError — thrown for the busy refusal (annotate precedent);
//   MarkAskDriftError — thrown for the drift refusals; other refusals throw
//   Error subclasses whose messages name the cause.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { submitMarkAsk, MarkAskBusyError } from './submitMarkAsk'
import { composeAskMessage } from './composeAskMessage'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import { queryClient } from '@/lib/queryClient'
import type { LibraryEntry } from '@/lib/api'
import type { ClientFrame, MessageFrame } from '@/lib/api/generated/asyncapi-types'

// uploadFiles rides the api barrel (@/lib/api); fetchLibraryEntries lives in
// its own module (@/lib/api/library) — mocked at each one's real home so the
// implementation can import either the way the rest of the SPA does.
// uploadFiles is a TRIPWIRE: stage 4 sends text only (Q136), so it must never
// be called — if it is, its rejection fails the row loudly and no network is
// touched.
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

function makeEntry(overrides: Partial<LibraryEntry> = {}): LibraryEntry {
  // Required fields per contracts/components/schemas/LibraryEntry.yaml.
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

function baseParams(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    entry: makeEntry(),
    place: PLACE,
    content: CONTENT,
    request: REQUEST,
    sessionId: 'sess-1',
    agentId: 'agent-1',
    workspaceId: 'ws-1',
    ...overrides,
  }
}

function composedText(): string {
  return composeAskMessage({ path: PATH, place: PLACE, content: CONTENT, request: REQUEST })
}

// The store's real sendMessage, kept before beforeEach swaps in the spy:
// the workspace row needs the frame the real pipeline builds.
const realSendMessage = useChatStore.getState().sendMessage

describe('submitMarkAsk', () => {
  const sendMessageSpy = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()
    useSessionStore.setState({ activeSessionId: 'sess-1', activeAgentId: 'agent-1' })
    useChatStore.setState({ sendMessage: sendMessageSpy, isStreaming: false, sessionsById: {} })
    useConnectionStore.setState({ isConnected: true, connection: { send: () => true } as never })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    mockFetchLibraryEntries.mockResolvedValue([makeEntry()]) // unchanged listing by default
  })

  afterEach(() => {
    // The workspace row seeds the session cache; nothing else may inherit it.
    queryClient.removeQueries({ queryKey: ['sessions'] })
    queryClient.removeQueries({ queryKey: ['session-detail'] })
  })

  describe('refusals happen before anything is sent (M-B5, M-7)', () => {
    it('refuses when no chat is open (empty session) and never uploads or sends', async () => {
      await expect(submitMarkAsk(baseParams({ sessionId: '' }) as never)).rejects.toThrow(/no (active )?chat/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('refuses with MarkAskBusyError when the target session already has a turn streaming, before sending', async () => {
      // The session-bucket branch of the annotate flow's busy guard
      // (browserAnnotate.ts::panelSessionBusy): the target chat is mid-turn
      // while another chat is in the foreground.
      useChatStore.setState({ sessionsById: { 'sess-1': { id: 'sess-1', isStreaming: true } as never } })

      await expect(submitMarkAsk(baseParams() as never)).rejects.toBeInstanceOf(MarkAskBusyError)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('refuses with MarkAskBusyError on the foreground branch too (target chat is the streaming foreground)', async () => {
      useChatStore.setState({ isStreaming: true })

      await expect(submitMarkAsk(baseParams() as never)).rejects.toBeInstanceOf(MarkAskBusyError)
      expect(mockUploadFiles).not.toHaveBeenCalled()
    })

    it('does not refuse when the open chat belongs to a different workspace than the file: the ask goes to that chat carrying the FILE workspace, so the server refuses (founder Q3 A)', async () => {
      // Replaces the client-side refusal row (founder Q3 A, 4 Dec): the old
      // "nothing goes to the wrong chat" protection is now the server's. The
      // ask is sent to the captured chat with the file's workspace as
      // metadata.workspace_id, and the server's ValidateWorkspaceReuse
      // refuses the mismatch (shown to the person: markAskWorkspace.test.ts).
      // The chat's own workspace is seeded the way the app loads it (the
      // query cache, outbound-lifecycle.ts::loadedSessionWorkspaceId).
      queryClient.setQueryData(['sessions'], [{ id: 'sess-1', agent_id: 'agent-1', workspace_id: 'ws-9', title: 'Another workspace' }])
      // This row needs the real frame: the store's real sendMessage and a
      // socket spy instead of the store-level spy.
      const socketSend = vi.fn((frame: ClientFrame) => {
        void frame
        return true
      })
      useChatStore.setState({ sendMessage: realSendMessage })
      useConnectionStore.setState({ isConnected: true, connection: { send: socketSend } as never })

      await expect(submitMarkAsk(baseParams() as never), 'no client refusal').resolves.toBeUndefined()
      expect(mockUploadFiles).not.toHaveBeenCalled()
      const frames = socketSend.mock.calls.map((call) => call[0]).filter((f): f is MessageFrame => f.type === 'message')
      expect(frames, 'exactly one ask on the wire').toHaveLength(1)
      expect(frames[0].session_id, 'to the captured chat, not rerouted').toBe('sess-1')
      expect(frames[0].metadata?.workspace_id, "the FILE's workspace, not the chat's ws-9: the server refuses the mismatch").toBe('ws-1')
    })

    it('refuses when the connection is down, before sending (US-M3: told plainly, nothing half-sent)', async () => {
      useConnectionStore.setState({ isConnected: false, connection: null as never })

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/not connected|reconnect|connection/i)
      expect(mockFetchLibraryEntries).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })

  describe('drift guard at send time (M-B7, M-11)', () => {
    it('re-reads the file directory listing before sending (the light listing check, not the bytes)', async () => {
      await submitMarkAsk(baseParams() as never)
      expect(mockFetchLibraryEntries).toHaveBeenCalledWith('ws-1', 'reports/q4')
    })

    it('blocks when the file size changed since the preview opened, naming what happened, with no send', async () => {
      mockFetchLibraryEntries.mockResolvedValue([makeEntry({ size: 99999 })])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/changed since/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('blocks when modified_at drifted, even with the size unchanged', async () => {
      mockFetchLibraryEntries.mockResolvedValue([makeEntry({ modified_at: '2026-12-03T09:30:00Z' })])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/changed since/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('blocks when the entry is gone (deleted or renamed away), and never sends', async () => {
      mockFetchLibraryEntries.mockResolvedValue([])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/no longer|deleted|renamed/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })

  describe('text-only pinned send (M-B4 / M-T09 through-line; PM condition, store half)', () => {
    it('sends exactly the composed ask text to the captured session, with no media refs anywhere', async () => {
      await submitMarkAsk(baseParams() as never)

      expect(sendMessageSpy).toHaveBeenCalledTimes(1)
      const [text, opts] = sendMessageSpy.mock.calls[0] as [
        string,
        { submission: { target: string; files: unknown[]; origin: { kind: string; session_id: string } }; mediaRefs?: string[]; attachments?: unknown[] },
      ]
      // UNCHANGED: what reaches sendMessage is byte-for-byte the composed ask
      // text (file line, place line, quoted content lines, request — M-9).
      expect(text, 'the composed ask text must reach the send path unmodified').toBe(composedText())
      // Legibility of the same claim (distinct failures): every block present.
      expect(text).toContain(PATH)
      expect(text).toContain(PLACE)
      expect(text).toContain(`> ${CONTENT[0]}`)
      expect(text).toContain(REQUEST)
      // Pinned to the session captured before the send (M-B4):
      expect(opts.submission.target).toBe('sess-1')
      expect(opts.submission.origin).toEqual({ kind: 'chat', session_id: 'sess-1' })
      // Text-only (Q136): no media refs ride the send — the submission's file
      // list is empty and the store opts carry no mediaRefs/attachments key.
      expect(opts.submission.files).toEqual([])
      expect(opts.mediaRefs, 'no media refs may ride a stage-4 ask').toBeUndefined()
      expect(opts.attachments).toBeUndefined()
    })

    it('a chat switch during the drift re-read never retargets the send (M-B4 pinning), nor pulls the screen over', async () => {
      mockFetchLibraryEntries.mockImplementation(async () => {
        useSessionStore.setState({ activeSessionId: 'sess-OTHER' })
        return [makeEntry()]
      })

      await submitMarkAsk(baseParams() as never)

      expect(sendMessageSpy).toHaveBeenCalledTimes(1)
      const [, opts] = sendMessageSpy.mock.calls[0] as [string, { submission: { target: string } }]
      expect(opts.submission.target, 'M-B4: the captured session, not the chat open now').toBe('sess-1')
      expect(useSessionStore.getState().activeSessionId).toBe('sess-OTHER')
    })
  })

  describe('abort — nothing is half-sent (M-12, US-M3)', () => {
    it('an already-aborted signal produces a rejection and never a send', async () => {
      const controller = new AbortController()
      controller.abort()

      await expect(submitMarkAsk(baseParams({ signal: controller.signal }) as never)).rejects.toThrow()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('aborting while the drift re-read is in flight rejects and leaves no message behind', async () => {
      const controller = new AbortController()
      let resolveListing!: (entries: LibraryEntry[]) => void
      mockFetchLibraryEntries.mockImplementation(
        () =>
          new Promise<LibraryEntry[]>((resolve) => {
            resolveListing = resolve
          }),
      )

      const pending = submitMarkAsk(baseParams({ signal: controller.signal }) as never)
      controller.abort()
      resolveListing([makeEntry()])

      await expect(pending).rejects.toThrow()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })
})
