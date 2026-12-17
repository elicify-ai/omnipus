/**
 * Follow-up 3: a workspace image sent with send_file gets Open in Library.
 * Today's card ignores libraryRef on images, so this stays red until that changes.
 *
 * #2082 CHECK strengthening (Grok note, media-card throw): the click must not
 * only open the panel. A card of ANOTHER workspace completes the workspace
 * switch (openLibraryAt.ts switchWorkspaceForLink: setter, then the chat
 * route). The panel opens BEFORE the switch runs, so a click that throws
 * mid-switch ("drafts: the chat store has not bound the draft state yet")
 * satisfied the old panel-only assertion and only vitest's unhandled-error
 * count went red (check-grok-mut-media-throw.log: Tests 1 passed, Errors 1).
 * The switch assertion below is the test's own oracle: the throw lands before
 * setActiveWorkspaceId, so it fails on its own when the click throws. This
 * file deliberately does NOT import '@/store/chat' — the surface under test
 * is one that has not loaded the chat store.
 */
import { act, fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { AssistantMediaItem } from './AssistantMediaItem'
import { fetchWorkspaces } from '@/lib/api'
import type { Workspace } from '@/lib/api'

// Re-aimed per the CA single link rule (Discord 1583016777850290288,
// 17 Dec 07:04Z, Q-a yes): with no full workspace list loaded, a link now
// starts the status=all list request and WAITS before it is judged (the
// sidebar's cached active list is not verification). This file previously
// mocked no api at all — the click ran on an unverified workspace against an
// unmocked network. The mocked fetchWorkspaces response below (W known) is
// the list the new rule waits for; the EXPECTED OUTCOMES ARE UNCHANGED: the
// panel opens on W's file and the switch completes (active workspace W).
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
  }
})

describe('workspace image Open in Library (follow-up 3)', () => {
  it('opens the image path from the card', async () => {
    useUiStore.getState().closePanel()
    // The card's workspace is NOT the active one (the brief's scenario): the
    // click must therefore complete the cross-workspace switch, not only open
    // the panel.
    act(() => {
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-elsewhere' })
    })
    // The full-list response the link's wait needs: W is a known workspace
    // (BS-13's "another existing workspace"), so the same switch follows the
    // wait. The wait-form assertion passes on the clean head (judged now:
    // already switched when polled) and on the patched tree (waits for this
    // list, then switches).
    vi.mocked(fetchWorkspaces).mockResolvedValue([{ id: 'W', name: 'W', is_default: false }] as Workspace[])
    render(
      <AssistantMediaItem
        kind="image"
        url="/api/v1/media/pic.png"
        filename="pic.png"
        libraryRef={{ workspace_id: 'W', path: 'pics/pic.png' }}
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Open pic.png in Library' }))
    // The switch COMPLETED (US-4 AS-1 / FR-006 sidebar pattern: the setter
    // runs). A click that throws mid-switch never reaches the setter, so
    // this is the assertion that fails — the run must not go red only
    // through vitest's unhandled-error count.
    await vi.waitFor(() => expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('W'))
    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'W', path: 'pics/pic.png' },
    })
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('W')
  })
})
