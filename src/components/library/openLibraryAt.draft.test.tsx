// RED pack for epic #2082 — US-5, the unsent draft survives a link switch
// (BS-19..BS-23, FR-009..FR-011, trap 1; dataset D-2).
//
// The draft of each chat (text, files, staged library picks) is held per
// chat key for the page lifetime and never persisted (src/store/chat/drafts.ts).
// A cross-workspace link switch moves the person to another workspace's
// chat; what must never happen is that chat X's draft is deleted, cleared or
// moved, and the person must be TOLD ONCE where their unsent message is.
//
// Unit boundary: REAL openLibraryAt switch → REAL draft store (bound by the
// chat store import) → REAL ui store toasts. Edges: the router stand-in and
// the mocked api. The store IS the composer's source of truth (drafts.ts:
// "the session composer mirrors the open draft into the assistant-ui
// runtime; it never reads the runtime back"), so getDraft assertions are the
// unit-level form of the spec's "the composer holds exactly the text".
//
// RED today: no switch exists — each test anchors on the workspace having
// moved (BS-19..23's "the link switches to ws-Y"), which today's code never
// does, then pins the draft property that must hold once it does.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act } from 'react'
import type { Workspace } from '@/lib/api'
import { openLibraryAt } from './openLibraryAt'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useSessionStore } from '@/store/session'
import { getDraft, setDraftText, addDraftFiles, addLibraryPick, openDraftKey } from '@/store/chat/drafts'
import { initialDraftState } from '@/store/chat/draft-state'
import { useChatStore } from '@/store/chat'
import { registerAppNavigate, type AppNavigate } from '@/lib/appNavigate'
import '@/store/chat'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
    fetchSessions: vi.fn().mockResolvedValue([]),
    fetchSessionPage: vi.fn().mockResolvedValue({ sessions: [] }),
  }
})

import { fetchWorkspaces, workspacesQueryKeys } from '@/lib/api'
import { queryClient as appQueryClient } from '@/lib/queryClient'

const Y = { id: 'ws-Y', name: 'Beta' }
const LINK_TARGET = { workspaceId: 'ws-Y', path: 'notes/plan.md' }
const X_KEY = 'chat-x'
const Y_CHAT_KEY = 'chat-y'

let unregisterNavigate: () => void = () => {}

function wsRow(w: { id: string; name: string }): Workspace {
  return { id: w.id, name: w.name, is_default: false } as Workspace
}

function switchToWorldY() {
  openLibraryAt(LINK_TARGET)
  expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-Y')
}

beforeEach(async () => {
  vi.clearAllMocks()
  vi.mocked(fetchWorkspaces).mockResolvedValue([
    wsRow({ id: 'ws-X', name: 'Alpha' }),
    wsRow(Y),
  ])
  // The notice names the workspace by the name the page already knows (the
  // app's workspace list, the same cache the sidebar fills). A real page
  // has loaded that list long before a link is clicked, so the test loads
  // it too — from the mocked fetchWorkspaces — instead of leaving the name
  // source empty (an empty source is the "unverified, name = id" edge).
  appQueryClient.clear()
  await appQueryClient.fetchQuery({
    queryKey: workspacesQueryKeys.list({ status: 'all' }),
    queryFn: () => fetchWorkspaces({ status: 'all' }),
  })
  // Drafts are page-lifetime state; a fresh page (each test) starts with
  // none — without this reset one test's draft would leak into the next and
  // hollow out the empty-draft anchor.
  act(() => {
    useChatStore.setState({ draftState: initialDraftState() })
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-X' })
    useSessionStore.getState().setActiveSession(X_KEY, 'mia')
    useSessionStore.getState().setAttachedContext('chat', 'Mia chat')
  })
  unregisterNavigate = registerAppNavigate(vi.fn() as unknown as AppNavigate)
})

afterEach(() => {
  appQueryClient.clear()
  unregisterNavigate()
  unregisterNavigate = () => {}
  act(() => {
    useChatStore.setState({ draftState: initialDraftState() })
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.getState().setActiveSession(null)
  })
})

describe('openLibraryAt — the unsent draft survives a link switch (US-5, trap 1)', () => {
  // BS-19 / US-5 AS-1 / FR-009 (D-2 rows 2-3): X's draft text and files
  // remain stored under X's chat key, unchanged.
  it('link switch keeps the draft text and files of the chat left behind', () => {
    setDraftText(X_KEY, 'draft')
    addDraftFiles(X_KEY, [new File(['bytes'], 'shot.png', { type: 'image/png' })])

    switchToWorldY()

    const draft = getDraft(X_KEY)
    expect(draft.text).toBe('draft')
    expect(draft.files).toHaveLength(1)
    // The staged file stays a LOCAL file (not re-shaped into an upload).
    const staged = draft.files[0]
    expect(staged.kind).toBe('local')
    if (staged.kind !== 'local') throw new Error('the draft file was no longer a local file')
    expect(staged.file.name).toBe('shot.png')
  })

  // SC-003's byte-identity at the boundary (D-2 row 5): a large draft with
  // several files and picks comes back whole — nothing truncated, nothing
  // reordered by the switch.
  // D-2 row 5 (CA ruling 16 Dec 11:33Z): the text and the files survive
  // whole; the 2 staged Library picks are DROPPED, with the notice (FR-011,
  // BS-22, same rule as T-I-25).
  it('a 10,000-character draft with 3 files survives whole and its 2 picks are dropped with the notice (D-2 row 5)', () => {
    const big = 'x'.repeat(10_000)
    setDraftText(X_KEY, big)
    addDraftFiles(X_KEY, [
      new File(['1'], 'one.txt', { type: 'text/plain' }),
      new File(['2'], 'two.txt', { type: 'text/plain' }),
      new File(['3'], 'three.txt', { type: 'text/plain' }),
    ])
    addLibraryPick(X_KEY, { mediaId: 'm1', ref: 'media://workspace/ws-X/m1', filename: 'one.png', contentType: 'image/png' })
    addLibraryPick(X_KEY, { mediaId: 'm2', ref: 'media://workspace/ws-X/m2', filename: 'two.png', contentType: 'image/png' })

    switchToWorldY()

    const draft = getDraft(X_KEY)
    expect(draft.text).toBe(big)
    expect(draft.files).toHaveLength(3)
    expect(draft.libraryPicks).toHaveLength(0)
    const toasts = useUiStore.getState().toasts
    expect(toasts).toHaveLength(1)
    expect(toasts[0].message).toMatch(/removed/i)
  })

  // BS-20 / US-5 AS-2 / FR-010 (Q2 A, in force): exactly ONE notice,
  // variant default, naming the new workspace and where the draft is kept —
  // the spec's exact template. The chat title comes from the existing
  // session title ("Untitled chat" when missing — spec assumption).
  it('link switch with a non-empty draft shows one notice naming the workspace and the chat', () => {
    setDraftText(X_KEY, 'draft')

    switchToWorldY()

    const toasts = useUiStore.getState().toasts
    expect(toasts).toHaveLength(1)
    expect(toasts[0].variant).toBe('default')
    expect(toasts[0].message).toBe('Switched to Beta. Your unsent message in Mia chat is kept there.')
  })

  // BS-20's missing-title arm (spec assumption): no title known for the left
  // chat — the notice says "Untitled chat" rather than "undefined".
  it('the notice names "Untitled chat" when the left chat has no title', () => {
    setDraftText(X_KEY, 'draft')
    act(() => useSessionStore.getState().setAttachedContext('chat', null))

    switchToWorldY()

    const toasts = useUiStore.getState().toasts
    expect(toasts).toHaveLength(1)
    expect(toasts[0].message).toBe('Switched to Beta. Your unsent message in Untitled chat is kept there.')
  })

  // BS-21 / US-5 AS-3 / FR-009: going back to X brings the text back —
  // exactly what was typed before (SC-003).
  it('returning to the left chat restores the typed text', () => {
    setDraftText(X_KEY, 'draft')

    switchToWorldY()
    act(() => {
      useSessionStore.getState().setActiveSession(X_KEY, 'mia')
    })

    expect(getDraft(X_KEY).text).toBe('draft')
    expect(openDraftKey()).toBe(X_KEY)
  })

  // BS-22 / US-5 AS-4 / FR-011 (D-2 row 4): the LEFT chat's staged
  // Attach-from-Library picks are dropped on the workspace change (the
  // existing header rule — a media://workspace/ws-X/... ref must not leak
  // into Y), the SAME notice says so, and NO draft anywhere ends up holding
  // a pick (nothing leaks into Y's chat).
  it('link switch drops the old chat\'s staged library picks and says so; the new chat gets none', () => {
    setDraftText(X_KEY, 'draft')
    addLibraryPick(X_KEY, {
      mediaId: 'm1',
      ref: 'media://workspace/ws-X/m1',
      filename: 'shot.png',
      contentType: 'image/png',
    })

    switchToWorldY()

    const toasts = useUiStore.getState().toasts
    expect(toasts).toHaveLength(1)
    expect(toasts[0].variant).toBe('default')
    expect(toasts[0].message).toContain('Switched to Beta')
    expect(toasts[0].message).toContain('Your unsent message in Mia chat is kept there')
    // The notice adds that the attached library files were removed.
    expect(toasts[0].message).toMatch(/removed/i)
    // X's picks are cleared…
    expect(getDraft(X_KEY).libraryPicks).toHaveLength(0)
    expect(getDraft(X_KEY).text).toBe('draft')
    // …and NO draft — X's or the Y chat's — holds a pick any more.
    for (const draft of [getDraft(X_KEY), getDraft(Y_CHAT_KEY), getDraft(openDraftKey())]) {
      expect(draft.libraryPicks, 'no staged pick survives the workspace change anywhere').toHaveLength(0)
    }
  })

  // BS-23 / US-5 AS-5 (D-2 row 1): an empty draft gives NO notice — the
  // switch itself is still asserted (the anchor), so the "no toast" cannot
  // pass vacuously.
  it('link switch with an empty draft shows no notice', () => {
    expect(getDraft(X_KEY).text).toBe('')

    switchToWorldY()

    expect(useUiStore.getState().toasts).toHaveLength(0)
  })
})
