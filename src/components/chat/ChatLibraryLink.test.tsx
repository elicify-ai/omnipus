// RED-era pack for epic #2082 — T-I-20 (BS-17, US-4 AS-4, FR-006's new-tab
// arm): a MODIFIED click (Ctrl/Cmd/Shift/Alt/middle) is the browser's new
// tab, not an in-app switch: the anchor's href is the standalone page
// address (/#/library?workspace=…&path=…) and NOTHING in this tab's stores
// moves. The new tab itself follows US-2 (3) — pinned by the /library route
// tests, not here.
//
// Regression guard: green by design today (ChatLibraryLink already leaves
// modified clicks to the browser); it dies if the switch ever swallows a
// modified click. The plain-click arm is the deliberate positive control —
// without it a link that did nothing at all would pass the whole test
// vacuously.
//
// Unit boundary: REAL ChatLibraryLink → REAL openLibraryAt → REAL ui and
// workspaces stores. Edges: a registered navigate stand-in.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { act } from 'react'
import { ChatLibraryLink } from './ChatLibraryLink'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { useSessionStore } from '@/store/session'
import { registerAppNavigate, type AppNavigate } from '@/lib/appNavigate'
import '@/store/chat'

const TARGET = { workspaceId: 'ws-Y', path: 'notes/plan.md' }
// URLSearchParams escapes the path's slash — the page address is exactly
// this string (src/lib/chatLinks.ts::libraryPageHref, hash history).
const EXPECTED_HREF = '/#/library?workspace=ws-Y&path=notes%2Fplan.md'

let unregisterNavigate: () => void = () => {}
let navigateSpy: ReturnType<typeof vi.fn>

beforeEach(() => {
  vi.clearAllMocks()
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-X' })
    useSessionStore.getState().setActiveSession('chat-x', 'mia')
  })
  navigateSpy = vi.fn()
  unregisterNavigate = registerAppNavigate(navigateSpy as unknown as AppNavigate)
})

afterEach(() => {
  unregisterNavigate()
  unregisterNavigate = () => {}
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [], guardPending: false })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.getState().setActiveSession(null)
  })
})

describe('ChatLibraryLink — a modified click is a new tab, not a switch (BS-17)', () => {
  it('modified click leaves the store untouched and the href is the page address', () => {
    render(<ChatLibraryLink target={TARGET}>the plan</ChatLibraryLink>)

    const link = screen.getByTestId('markdown-link')
    expect(link).toHaveAttribute('href', EXPECTED_HREF)

    // Every modified modifier the component recognises — none of them may
    // open or switch anything in THIS tab.
    for (const init of [
      { ctrlKey: true },
      { metaKey: true },
      { shiftKey: true },
      { altKey: true },
      { button: 1 },
    ]) {
      fireEvent.click(link, init)
    }

    expect(useUiStore.getState().activePanel).toBeNull()
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-X')
    expect(useSessionStore.getState().activeSessionId).toBe('chat-x')
    expect(navigateSpy).not.toHaveBeenCalled()
    expect(useUiStore.getState().toasts).toHaveLength(0)
  })

  // Positive control: a PLAIN click does open the Library here — the same
  // link, the same stores, so the arm above can only pass because the click
  // was modified, not because the link is dead.
  it('plain click still opens the docked Library at the target (positive control)', () => {
    render(<ChatLibraryLink target={TARGET}>the plan</ChatLibraryLink>)

    fireEvent.click(screen.getByTestId('markdown-link'))

    expect(useUiStore.getState().activePanel).toEqual({
      id: 'library',
      context: { workspaceId: 'ws-Y', path: 'notes/plan.md' },
    })
    // A plain click is not a workspace switch by itself (BS-15's territory
    // — openLibraryAt.switch.test.tsx pins the switch); here it must not
    // navigate on its own either.
    expect(navigateSpy).not.toHaveBeenCalled()
  })
})
