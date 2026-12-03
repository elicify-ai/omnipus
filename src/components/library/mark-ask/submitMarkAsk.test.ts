// submitMarkAsk.test.ts — the mark-and-ask submit orchestration (epic #2054,
// part-stage4.md M-7 / M-11 / M-12, M-B5 / M-B7, US-M3; test-plan rows
// M-T10/T11/T13's unit core and the M-T09 through-line).
//
// Harness mirrors src/lib/browserAnnotate.test.ts — the precedent M-7 names:
// api.ts (uploadFiles, fetchLibraryEntries) is mocked at the network edge and
// the stores are real; the captured PNG File is supplied directly (jsdom
// cannot rasterise, and per the Chief Architect's ruling the picture itself
// is OUT until the founder answers — so NO row asserts capture, crop maths or
// picture shape; the file parameter only exists because M-7 as currently
// specced uploads the PNG. If the founder rules the picture out, the happy-
// path rows' upload/ref assertions are the ones to reshape; every refusal,
// drift and abort row below survives either outcome — see the lane C report).
//
// Oracle: M-7's ordered pipeline — freeze-then-refuse BEFORE uploading (busy,
// no chat open, foreign workspace; "Each refusal is one honest sentence; nothing
// is uploaded"), M-11's send-time drift re-read of the file's directory listing
// (modified_at + size, entry missing = deleted/renamed), M-B4's pinned send
// (captured session, one upload, one media ref), M-12's abort ("its message
// never lands without its picture: abort the upload too").
//
// Assumed module: ./submitMarkAsk.ts (RED — does not exist yet; assumption
// listed in the lane C report):
//   submitMarkAsk({ entry, place, request, file, sessionId, agentId,
//                   workspaceId, signal? }) → Promise<void>
//   MarkAskBusyError — thrown for the busy refusal (annotate precedent);
//   other refusals throw Error subclasses whose messages name the cause.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { submitMarkAsk, MarkAskBusyError } from './submitMarkAsk'
import { useSessionStore } from '@/store/session'
import { useChatStore } from '@/store/chat'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useConnectionStore } from '@/store/connection'
import type { LibraryEntry } from '@/lib/api'

// uploadFiles rides the api barrel (@/lib/api); fetchLibraryEntries lives in
// its own module (@/lib/api/library) — mocked at each one's real home so the
// implementation can import either the way the rest of the SPA does.
vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    uploadFiles: vi.fn(),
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

function makeFile(): File {
  return new File([new Uint8Array([1, 2, 3])], 'markask.png', { type: 'image/png' })
}

function baseParams(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    entry: makeEntry(),
    place: 'Sheet "Sales", cells B2:F11',
    request: 'Move the totals row under the December column',
    file: makeFile(),
    sessionId: 'sess-1',
    agentId: 'agent-1',
    workspaceId: 'ws-1',
    ...overrides,
  }
}

describe('submitMarkAsk', () => {
  const sendMessageSpy = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()
    useSessionStore.setState({ activeSessionId: 'sess-1', activeAgentId: 'agent-1' })
    useChatStore.setState({ sendMessage: sendMessageSpy, isStreaming: false, sessionsById: {} })
    useConnectionStore.setState({ isConnected: true, connection: { send: () => true } as never })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    mockFetchLibraryEntries.mockResolvedValue([makeEntry()]) // unchanged listing by default
    mockUploadFiles.mockResolvedValue({
      files: [
        { name: 'markask_abc.png', path: 'uploads/sess-1/markask_abc.png', size: 3, content_type: 'image/png', ref: 'media://ref-1' },
      ],
    })
  })

  describe('refusals happen before the upload (M-B5, M-7)', () => {
    it('refuses when no chat is open (empty session) and never uploads or sends', async () => {
      await expect(submitMarkAsk(baseParams({ sessionId: '' }) as never)).rejects.toThrow(/no (active )?chat/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('refuses with MarkAskBusyError when the target session already has a turn streaming, before uploading', async () => {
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

    it('refuses when the open chat belongs to a different workspace than the file, before uploading', async () => {
      useChatStore.setState({ sessionsById: { 'sess-1': { id: 'sess-1', workspace_id: 'ws-9' } as never } })

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/different workspace|another workspace/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })

  describe('drift guard at send time (M-B7, M-11)', () => {
    it('re-reads the file directory listing before uploading (the light listing check, not the bytes)', async () => {
      await submitMarkAsk(baseParams() as never)
      expect(mockFetchLibraryEntries).toHaveBeenCalledWith('ws-1', 'reports/q4')
    })

    it('blocks when the file size changed since the preview opened, naming what happened, with no upload', async () => {
      mockFetchLibraryEntries.mockResolvedValue([makeEntry({ size: 99999 })])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/changed since/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })

    it('blocks when modified_at drifted, even with the size unchanged', async () => {
      mockFetchLibraryEntries.mockResolvedValue([makeEntry({ modified_at: '2026-12-03T09:30:00Z' })])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/changed since/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
    })

    it('blocks when the entry is gone (deleted or renamed away), and never uploads', async () => {
      mockFetchLibraryEntries.mockResolvedValue([])

      await expect(submitMarkAsk(baseParams() as never)).rejects.toThrow(/no longer|deleted|renamed/i)
      expect(mockUploadFiles).not.toHaveBeenCalled()
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })

  describe('one upload, one media ref, pinned target (M-B4 — picture-coupled rows, see header)', () => {
    it('uploads exactly once to the frozen workspace and sends the composed ask pinned to the captured session', async () => {
      await submitMarkAsk(baseParams() as never)

      expect(mockUploadFiles).toHaveBeenCalledTimes(1)
      expect(mockUploadFiles).toHaveBeenCalledWith('sess-1', [expect.any(File)], 'ws-1')
      expect(sendMessageSpy).toHaveBeenCalledTimes(1)
      const [text, opts] = sendMessageSpy.mock.calls[0] as [string, { submission: { target: string; origin: { kind: string; session_id: string } }; mediaRefs: string[] }]
      // The message text carries file, place, request (M-9 through-line):
      expect(text).toContain('reports/q4/plan.xlsx')
      expect(text).toContain('Sheet "Sales", cells B2:F11')
      expect(text).toContain('Move the totals row under the December column')
      // Pinned to the session captured before the upload (M-B4):
      expect(opts.submission.target).toBe('sess-1')
      expect(opts.submission.origin).toEqual({ kind: 'chat', session_id: 'sess-1' })
      // Exactly one uploaded ref rides the send (M-B4 "exactly that one"):
      expect(opts.mediaRefs).toEqual(['media://ref-1'])
    })

    it('a chat switch mid-upload never retargets the send (M-B4 pinning), nor pulls the screen over', async () => {
      mockUploadFiles.mockImplementation(async () => {
        useSessionStore.setState({ activeSessionId: 'sess-OTHER' })
        return {
          files: [
            { name: 'markask_abc.png', path: 'uploads/sess-1/markask_abc.png', size: 3, content_type: 'image/png', ref: 'media://ref-1' },
          ],
        }
      })

      await submitMarkAsk(baseParams() as never)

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

    it('aborting mid-upload rejects the send and leaves no message behind', async () => {
      const controller = new AbortController()
      mockUploadFiles.mockImplementation(
        (_sessionId, _files, _workspaceId, signal?: AbortSignal) =>
          new Promise((_resolve, reject) => {
            signal?.addEventListener('abort', () => reject(new DOMException('The upload was aborted.', 'AbortError')))
          }),
      )

      const pending = submitMarkAsk(baseParams({ signal: controller.signal }) as never)
      controller.abort()

      await expect(pending).rejects.toMatchObject({ name: 'AbortError' })
      expect(sendMessageSpy).not.toHaveBeenCalled()
    })
  })
})
