import { useEffect } from 'react'
import { act, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import type { PanelContentProps, PanelContext } from '@/components/panel-shell/types'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaces: vi.fn(),
  }
})

import { fetchWorkspaces, type Workspace } from '@/lib/api'

const explorerProps = vi.fn()
vi.mock('./LibraryExplorer', () => ({
  LibraryExplorer: (props: {
    initialWorkspaceId?: string
    address?: Record<string, unknown>
    onAddressChange?: (address: Record<string, unknown>) => void
    onWorkspaceChange?: (workspaceId: string | null) => void
    onSelectionChange?: (selection: { path: string | null; folder: string }) => void
    onClose?: () => void
    onPopOut?: () => void
    layout?: string
  }) => {
    explorerProps(props)
    useEffect(() => {
      props.onWorkspaceChange?.(props.initialWorkspaceId ?? null)
      props.onSelectionChange?.({ path: 'Notes/Current.md', folder: 'Notes' })
    }, [])
    return <div data-testid="mock-library-explorer" />
  },
}))

import { LibraryPanel } from './LibraryPanel'

let currentContext: (() => PanelContext) | null = null

function shellProps(
  presentation: PanelContentProps['presentation'],
  context: PanelContext,
): PanelContentProps {
  return {
    context,
    presentation,
    close: vi.fn(),
    expand: vi.fn(),
    registerExpandContext: (getter) => {
      currentContext = getter
    },
    onWidthSettle: vi.fn(),
  }
}

beforeEach(() => {
  currentContext = null
  explorerProps.mockClear()
  act(() => {
    useUiStore.setState({ activePanel: null, toasts: [] })
    useWorkspacesStore.setState({ activeWorkspaceId: null })
  })
  vi.mocked(fetchWorkspaces).mockResolvedValue([] as never)
})

/** The workspace the LAST explorer mount was given, through whichever field
 *  the panel uses to name it — the spec's observable at this seam is "the
 *  Library opens on that workspace", and the docked panel hands the
 *  explorer its workspace via `initialWorkspaceId` (address is for the
 *  fullscreen presentation). */
function mountedWorkspaceId(): string | null | undefined {
  const props = explorerProps.mock.calls.at(-1)?.[0] as
    | { initialWorkspaceId?: string; address?: { workspaceId?: string } }
    | undefined
  if (!props) return undefined
  return props.initialWorkspaceId ?? props.address?.workspaceId
}

describe('LibraryPanel — which workspace when none is active (#2082 US-6, Q1 A)', () => {
  // BS-24 / US-6 AS-1 / FR-003: with NO active workspace and a default
  // workspace in the list, the Library opens the DEFAULT workspace — and
  // does NOT write it into the store (the Library never changes the active
  // workspace by itself). RED today: the panel hands the explorer no
  // workspace at all (the old virtual-root contract).
  it('Library resolves the default workspace when none is active', async () => {
    vi.mocked(fetchWorkspaces).mockResolvedValue([
      { id: 'ws-1', name: 'Website API', is_default: false },
      { id: 'ws-D', name: 'Default WS', is_default: true },
    ] as never)

    act(() => useUiStore.getState().openPanel('library', {}))
    render(<LibraryPanel />)

    await waitFor(() => expect(mountedWorkspaceId()).toBe('ws-D'))
    // The Library does not choose your chat: the store stays null (FR-003).
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBeNull()
  })

  // BS-25 / US-6 AS-2: no default flagged — the FIRST workspace of the list.
  it('Library resolves the first workspace when none is flagged default', async () => {
    vi.mocked(fetchWorkspaces).mockResolvedValue([
      { id: 'ws-1', name: 'Website API', is_default: false },
      { id: 'ws-2', name: 'Marketing', is_default: false },
    ] as never)

    act(() => useUiStore.getState().openPanel('library', {}))
    render(<LibraryPanel />)

    await waitFor(() => expect(mountedWorkspaceId()).toBe('ws-1'))
    expect(useWorkspacesStore.getState().activeWorkspaceId).toBeNull()
  })
})

describe('LibraryPanel shared presentation', () => {
  it('renders nothing while the Library is closed', () => {
    render(<LibraryPanel />)
    expect(screen.queryByTestId('mock-library-explorer')).not.toBeInTheDocument()
  })

  it('renders the store-owned dock as an aside without panel-specific actions', () => {
    render(<LibraryPanel />)
    act(() => useUiStore.getState().openPanel('library', { workspaceId: 'workspace-a' }))

    expect(screen.getByTestId('library-panel-docked').tagName).toBe('ASIDE')
    const props = explorerProps.mock.calls.at(-1)?.[0]
    expect(props).toEqual(expect.objectContaining({ initialWorkspaceId: 'workspace-a' }))
    expect(props.onClose).toBeUndefined()
    expect(props.onPopOut).toBeUndefined()
  })

  it('reports the docked explorer current selection to the shell', async () => {
    const props = shellProps('docked', { workspaceId: 'workspace-a' })
    act(() => useUiStore.getState().openPanel('library', { workspaceId: 'workspace-a' }))
    render(<LibraryPanel shellProps={props} />)

    await waitFor(() => expect(currentContext?.()).toEqual({
      workspaceId: 'workspace-a',
      path: 'Notes/Current.md',
    }))
  })

  it('renders the same explorer full screen from the decoded selection', () => {
    const context = { workspaceId: 'workspace-a', path: 'Notes/Current.md' }
    render(<LibraryPanel shellProps={shellProps('fullscreen', context)} />)

    expect(screen.getByTestId('library-panel-fullscreen')).toBeInTheDocument()
    expect(explorerProps).toHaveBeenLastCalledWith(expect.objectContaining({
      address: context,
      layout: 'split',
    }))
    expect(currentContext?.()).toEqual(context)
  })
})
