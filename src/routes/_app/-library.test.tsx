// Unit tests for the /library pop-out route (library-spec.md D-4) — mirrors
// -browser-live.test.tsx's mocking approach: TanStack Router's
// createFileRoute is stubbed with a fixed `useSearch`, and LibraryExplorer
// itself is mocked (its own behaviour lives in LibraryExplorer.test.tsx).
//
// Covers: the `workspace` + `path` search params are threaded through as
// LibraryExplorer's `address` (both undefined → virtual root with nothing
// selected, the same contract as LibraryPanel's docked opener), every address
// change from the explorer is written back to the URL as a PUSH so the back
// button returns to the previously selected file (ADR-067 FR-012 / US-3),
// and unsaved Library edits block a back-button navigation.

import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, within, act, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

let mockSearch: { workspace?: string; path?: string; folder?: string; popout?: string } = {}

vi.mock('@/lib/constants', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/constants')>()),
  generateId: () => 'route-popout-test',
}))

// #2082: the route resolves which workspace the Library shows when the
// address names none (US-2 AS-1/AS-3, US-6) — that resolution reads the
// WORKSPACE list (is_default → first). Mocked at the api module edge so no
// test reaches the network. Default: an empty list, which resolves to "no
// workspace" and leaves every pre-existing test's environment unchanged.
vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
  }
})

import { fetchWorkspaces } from '@/lib/api'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { registerAppNavigate, type AppNavigate } from '@/lib/appNavigate'

const { mockNavigate, mockUseBlocker } = vi.hoisted(() => ({
  mockNavigate: vi.fn(),
  mockUseBlocker: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType; validateSearch?: unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => mockNavigate,
    // The real useBlocker needs a live router; capturing the options is what
    // lets the guard test call shouldBlockFn the way the router would.
    useBlocker: (opts: unknown) => mockUseBlocker(opts),
  }
})

const { mockLibraryExplorerProps } = vi.hoisted(() => ({
  mockLibraryExplorerProps: vi.fn(),
}))

// The real LibraryExplorer hosts the ONE discard-unsaved-edits ConfirmDialog
// that answers confirmDiscardLibraryEdits() for every caller — including
// this route's useBlocker (see unsavedGuard.ts's own doc comment: "Both
// Library entry points ... always keep a LibraryExplorer mounted for the
// whole time a navigation guard could fire"). The pop-out route renders
// LibraryExplorer unconditionally (see ./library.tsx), so a realistic test
// of the guard must mount that same dialog host rather than spy on
// `window.confirm` — the mock below reproduces just that one piece of
// LibraryExplorer's render tree, wired to the real unsavedGuard store.
vi.mock('@/components/library/LibraryExplorer', () => ({
  LibraryExplorer: (props: {
    initialWorkspaceId?: string
    address?: { workspaceId?: string; path?: string }
    onAddressChange?: (next: { workspaceId?: string; path?: string }) => void
    className?: string
    onWorkspaceChange?: (workspaceId: string | null) => void
  }) => {
    mockLibraryExplorerProps(props)
    return <MockLibraryExplorer />
  },
}))

import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import {
  setLibraryEditorDirty,
  getDiscardConfirmDialogOpen,
  resolveDiscardConfirmDialog,
  subscribeDiscardConfirmDialog,
} from '@/components/library/preview/unsavedGuard'
import { Route } from './library'

function MockLibraryExplorer() {
  const discardDialogOpen = React.useSyncExternalStore(subscribeDiscardConfirmDialog, getDiscardConfirmDialogOpen)
  return (
    <div data-testid="mock-library-explorer">
      <ConfirmDialog
        open={discardDialogOpen}
        onOpenChange={(next) => {
          if (!next) resolveDiscardConfirmDialog(false)
        }}
        title="Discard unsaved changes?"
        description="You have unsaved changes in the Library editor. Leaving now will discard them. Continue?"
        confirmLabel="Discard"
        destructive
        onConfirm={() => resolveDiscardConfirmDialog(true)}
      />
    </div>
  )
}

// Route.component is the React component created by createFileRoute — cast
// through `unknown` first (mirrors -browser-live.test.tsx's identical
// extraction) since the REAL createFileRoute's generated Route type doesn't
// publicly expose `.component`, but the mocked factory above always attaches
// it (`{ ...opts, useSearch: ... }`, where `opts.component` is the real
// `LibraryRoute` function passed to `createFileRoute(...)(...)`).
const LibraryRoute = (Route as unknown as { component: React.ComponentType }).component

/** Renders the route the way the app would (a live query client above it —
 *  the workspace resolution queries the workspace list). */
function renderRoute() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <LibraryRoute />
    </QueryClientProvider>,
  )
}

function setStoreActiveWorkspace(id: string | null) {
  act(() => useWorkspacesStore.setState({ activeWorkspaceId: id }))
}

/** A workspace list row (src/lib/api Workspace — the resolution source). */
const wsOf = (id: string, over: { is_default?: boolean; name?: string } = {}) => ({
  id,
  name: over.name ?? `WS ${id}`,
  is_default: over.is_default ?? false,
})

beforeEach(() => {
  mockLibraryExplorerProps.mockClear()
  mockNavigate.mockClear()
  mockUseBlocker.mockClear()
  mockSearch = {}
  setStoreActiveWorkspace(null)
  // Default: an empty workspace list — resolution then finds no workspace,
  // which leaves every pre-existing test's environment unchanged.
  vi.mocked(fetchWorkspaces).mockResolvedValue([] as never)
  setLibraryEditorDirty(false)
})

/** The props the route most recently handed LibraryExplorer. */
function explorerProps() {
  const calls = mockLibraryExplorerProps.mock.calls
  return calls[calls.length - 1][0] as {
    address?: { workspaceId?: string; path?: string }
    onAddressChange?: (next: { workspaceId?: string; path?: string }) => void
    onWorkspaceChange?: (workspaceId: string | null) => void
  }
}

describe('/library pop-out route', () => {
  it('renders LibraryExplorer scoped to the workspace search param when present', () => {
    mockSearch = { workspace: 'ws-1' }
    render(<LibraryRoute />)

    expect(screen.getByTestId('mock-library-explorer')).toBeInTheDocument()
    expect(mockLibraryExplorerProps).toHaveBeenCalledWith(
      expect.objectContaining({
        address: { workspaceId: 'ws-1', path: undefined },
        className: 'absolute inset-0',
      }),
    )
  })

  // Re-aimed per decisions/2026-12-04-ca-library-workspace-bound.md ruling 1 (founder #delivery 4 Dec 02:14Z) and the R2 allowance of the CA, 10 Dec 19:19Z: the all-workspaces root is disabled, not deleted.
  // Was: "renders LibraryExplorer at the virtual root when the workspace
  // param is absent — same contract as the docked panel" (asserted
  // `address: { workspaceId: undefined, path: undefined }`). Now: an absent
  // `workspace` param resolves to the ACTIVE workspace (default workspace if
  // none is active — Q1 A, in force) and the address names it (US-2 AS-1 /
  // BS-4 / FR-002). Bookmarks and old `/#/library` links can no longer land
  // on the disabled all-workspaces root by omitting the param.
  it('/library without workspace resolves to the active workspace', async () => {
    mockSearch = {}
    setStoreActiveWorkspace('ws-1')
    vi.mocked(fetchWorkspaces).mockResolvedValue([wsOf('ws-1'), wsOf('ws-2')] as never)
    renderRoute()

    await waitFor(() =>
      expect(mockLibraryExplorerProps).toHaveBeenCalledWith(
        expect.objectContaining({ address: { workspaceId: 'ws-1', path: undefined } }),
      ),
    )
  })

  // C4 (library-b-c-design-2026-09-07.md "fullscreen carries the
  // selection"): the pop-out's initial URL can name a browsed FOLDER with
  // nothing selected (LibraryPanel's handlePopOut sends this when the docked
  // panel has no file open) — the route must forward it as
  // LibraryExplorer's `address.folder`, not drop it.
  it('forwards the folder search param as address.folder, alongside workspace and no path', () => {
    mockSearch = { workspace: 'ws-1', folder: '01-Areas/CRM' }
    render(<LibraryRoute />)

    expect(mockLibraryExplorerProps).toHaveBeenCalledWith(
      expect.objectContaining({
        address: { workspaceId: 'ws-1', path: undefined, folder: '01-Areas/CRM' },
      }),
    )
  })

  // ── Deep-linking (ADR-067 FR-012 / US-3) ────────────────────────────────
  // The route is the only place that knows about URLs, so it is the only
  // place these can be asserted. LibraryExplorer's half — what it does with
  // an address it is handed — lives in LibraryExplorer.test.tsx.
  describe('deep-linking: the selected file is in the URL', () => {
    it('threads BOTH search params through as the explorer address, so a fresh load opens that file', () => {
      mockSearch = { workspace: 'ws-1', path: 'notes/plan.md' }
      render(<LibraryRoute />)

      expect(explorerProps().address).toEqual({ workspaceId: 'ws-1', path: 'notes/plan.md' })
    })

    it('writes a selected file back to the URL, keeping the workspace alongside it', () => {
      mockSearch = { workspace: 'ws-1' }
      render(<LibraryRoute />)

      explorerProps().onAddressChange?.({ workspaceId: 'ws-1', path: 'notes/plan.md' })

      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/library',
        search: { workspace: 'ws-1', path: 'notes/plan.md', popout: 'route-popout-test' },
      })
    })

    it('drops the path param when the selection is cleared, rather than leaving a URL pointing at a closed file', () => {
      mockSearch = { workspace: 'ws-1', path: 'notes/plan.md' }
      render(<LibraryRoute />)

      explorerProps().onAddressChange?.({ workspaceId: 'ws-1', path: undefined })

      expect(mockNavigate).toHaveBeenCalledWith({
        to: '/library',
        search: { workspace: 'ws-1', path: undefined, popout: 'route-popout-test' },
      })
    })

    it('does NOT pass replace, so each selected file is a back-button stop (US-3 AS-4)', () => {
      mockSearch = { workspace: 'ws-1' }
      render(<LibraryRoute />)

      explorerProps().onAddressChange?.({ workspaceId: 'ws-1', path: 'a.md' })

      const [[arg]] = mockNavigate.mock.calls as [[Record<string, unknown>]]
      // `replace: true` here would overwrite the current history entry, and
      // pressing back would skip past the previous file to whatever came
      // before the Library.
      expect(arg.replace).toBeUndefined()
    })

    it('stops passing initialWorkspaceId — two answers to "which workspace" is how the URL and the pane drift apart', () => {
      mockSearch = { workspace: 'ws-1' }
      render(<LibraryRoute />)

      expect(mockLibraryExplorerProps).not.toHaveBeenCalledWith(
        expect.objectContaining({ initialWorkspaceId: expect.anything() }),
      )
    })
  })
})

// A function-size budget split (scripts/check-function-budget.sh) from the
// describe block above — same route, same mocks; no behavioural boundary
// between the two blocks.
// The explorer's own handlers guard in-app clicks; they cannot see the
// browser's back button, which is a new way to lose an unsaved edit that
// deep-linking itself introduces. The route blocks it.
describe('unsaved-edit guard on browser navigation', () => {
  // shouldBlockFn is now async — it awaits confirmDiscardLibraryEdits(),
  // which opens the catalogued ConfirmDialog in place of window.confirm
  // (see unsavedGuard.ts). Driving it means resolving the SAME real
  // dialog MockLibraryExplorer hosts above, not spying on window.confirm.
  function shouldBlock(): Promise<boolean> {
    const [[opts]] = mockUseBlocker.mock.calls as [[{ shouldBlockFn: () => Promise<boolean> }]]
    return opts.shouldBlockFn()
  }

  it('does not block, and does not prompt, when nothing is unsaved', async () => {
    render(<LibraryRoute />)

    await expect(shouldBlock()).resolves.toBe(false)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('blocks the navigation when the Library editor has unsaved edits and the operator chooses to stay', async () => {
    render(<LibraryRoute />)
    setLibraryEditorDirty(true)

    const blockPromise = shouldBlock()
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('Discard unsaved changes?')
    fireEvent.click(within(dialog).getByText('Cancel'))

    await expect(blockPromise).resolves.toBe(true)
  })

  it('lets the navigation through once the operator agrees to discard', async () => {
    render(<LibraryRoute />)
    setLibraryEditorDirty(true)

    const blockPromise = shouldBlock()
    const dialog = await screen.findByRole('alertdialog')
    fireEvent.click(within(dialog).getByText('Discard'))

    await expect(blockPromise).resolves.toBe(false)
  })

  it('leaves beforeunload to unsavedGuard.ts, so a reload prompts once and not twice', () => {
    render(<LibraryRoute />)

    const [[opts]] = mockUseBlocker.mock.calls as [[{ enableBeforeUnload?: boolean }]]
    expect(opts.enableBeforeUnload).toBe(false)
  })
})

// ── #2082: the route obeys the one-workspace rule (US-2, BS-4..BS-7) ──────
// The address the route hands the explorer is the spec's observable for
// "which workspace the page shows"; the workspaces store is the observable
// for "what is now active". A link's own workspace is adopted ONLY when no
// workspace is active yet (US-2 AS-3) — the Library never re-points an
// already-chosen workspace, and never navigates to a chat from this page
// (there is no chat on it).
describe('/library pop-out route — one workspace (#2082 US-2)', () => {
  // BS-5 / US-2 AS-2 / FR-007: a param equal to the active workspace opens
  // the file and switches NOTHING. Regression guard — green by design today
  // (the route never touches the store), and it must stay green after the
  // resolution lands.
  it('/library with workspace equal to active does not switch', async () => {
    mockSearch = { workspace: 'ws-1', path: 'a.md' }
    setStoreActiveWorkspace('ws-1')
    const originalSetter = useWorkspacesStore.getState().setActiveWorkspaceId
    const setSpy = vi.fn()
    act(() => useWorkspacesStore.setState({ setActiveWorkspaceId: setSpy }))
    const unregister = registerAppNavigate(vi.fn() as unknown as AppNavigate)
    try {
      renderRoute()

      await waitFor(() =>
        expect(explorerProps().address).toEqual({ workspaceId: 'ws-1', path: 'a.md' }),
      )
      expect(setSpy).not.toHaveBeenCalled()
      expect(mockNavigate).not.toHaveBeenCalledWith(expect.objectContaining({ to: expect.stringContaining('/workspaces/') }))
    } finally {
      unregister()
      act(() => useWorkspacesStore.setState({ setActiveWorkspaceId: originalSetter }))
    }
  })

  // BS-6 / US-2 AS-3: a fresh tab with NO active workspace adopts the
  // link's workspace through the same setter a sidebar pick uses, and — no
  // chat living on this page — navigates to no chat route. RED today: the
  // store stays null.
  it('/library with workspace and no active workspace adopts it, no chat navigation', async () => {
    mockSearch = { workspace: 'ws-2', path: 'a.md' }
    const nav = vi.fn()
    const unregister = registerAppNavigate(nav as unknown as AppNavigate)
    renderRoute()

    await waitFor(() => expect(useWorkspacesStore.getState().activeWorkspaceId).toBe('ws-2'))
    expect(explorerProps().address).toEqual({ workspaceId: 'ws-2', path: 'a.md' })
    // No chat navigation happens: no chat is on this page.
    expect(nav).not.toHaveBeenCalled()
    expect(mockNavigate).not.toHaveBeenCalledWith(expect.objectContaining({ to: expect.stringContaining('/workspaces/') }))
    unregister()
  })

  // BS-7 / US-6 AS-1 (Q1 A, in force): no param, nothing active, a default
  // workspace exists — the page shows the DEFAULT workspace's Library and
  // the store stays null (the Library does not choose your chat for you,
  // FR-003). RED today: the address resolves to nothing.
  it('/library with no param and null active uses the default and leaves the store null', async () => {
    mockSearch = {}
    vi.mocked(fetchWorkspaces).mockResolvedValue([wsOf('ws-1'), wsOf('ws-D', { is_default: true })] as never)
    renderRoute()

    await waitFor(() =>
      expect(mockLibraryExplorerProps).toHaveBeenCalledWith(
        expect.objectContaining({ address: { workspaceId: 'ws-D', path: undefined } }),
      ),
    )
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBeNull()
  })
})
