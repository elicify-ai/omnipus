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
import { describe, expect, it } from 'vitest'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { AssistantMediaItem } from './AssistantMediaItem'

describe('workspace image Open in Library (follow-up 3)', () => {
  it('opens the image path from the card', () => {
    useUiStore.getState().closePanel()
    // The card's workspace is NOT the active one (the brief's scenario): the
    // click must therefore complete the cross-workspace switch, not only open
    // the panel.
    act(() => {
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-elsewhere' })
    })
    render(
      <AssistantMediaItem
        kind="image"
        url="/api/v1/media/pic.png"
        filename="pic.png"
        libraryRef={{ workspace_id: 'W', path: 'pics/pic.png' }}
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: 'Open pic.png in Library' }))
    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'W', path: 'pics/pic.png' },
    })
    // The switch COMPLETED (US-4 AS-1 / FR-006 sidebar pattern: the setter
    // runs). A click that throws mid-switch never reaches the setter, so
    // this is the assertion that fails — the run must not go red only
    // through vitest's unhandled-error count.
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('W')
  })
})
