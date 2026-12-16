// Tests for the composer media-library picker + chips (ADR-051 Rev 4 / Slice H).
//
// Covers: the picker opens the library dialog, selecting an entry calls
// attachWorkspaceMedia (FR-022) + stages the ref in the library-attachment
// store, and LibraryAttachmentChips renders/removes staged attachments.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act } from 'react'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  ComposerMediaLibraryButton,
  LibraryAttachmentChips,
} from './ComposerMediaLibrary'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { clearLibraryAttachments, getLibraryAttachments } from '@/lib/library-attachment'
import type { MediaLibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchWorkspaceMedia: vi.fn(),
    attachWorkspaceMedia: vi.fn(),
  }
})

import { fetchWorkspaceMedia, attachWorkspaceMedia } from '@/lib/api'
// Spec 4.4.3: library picks live on the chat store's draft state. Importing
// the store binds that state; otherwise the picker throws before it can run.
import '@/store/chat'

const mockedFetch = vi.mocked(fetchWorkspaceMedia)
const mockedAttach = vi.mocked(attachWorkspaceMedia)

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function makeEntry(over: Partial<MediaLibraryEntry> = {}): MediaLibraryEntry {
  return {
    id: 'm-1',
    workspace_id: 'ws-1',
    filename: 'diagram.png',
    mime: 'image/png',
    size: 204800,
    sha256: 'a'.repeat(64),
    uploaded_at: '2026-07-22T14:22:00Z',
    source: 'user_upload',
    ...over,
  } as MediaLibraryEntry
}

function setActiveWorkspace(id: string | null) {
  act(() => useWorkspacesStore.setState({ activeWorkspaceId: id }))
}

function renderPicker() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <ComposerMediaLibraryButton />
    </QueryClientProvider>,
  )
}

function renderChips() {
  return render(
    <QueryClientProvider client={makeClient()}>
      <LibraryAttachmentChips />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  clearLibraryAttachments()
  setActiveWorkspace('ws-1')
})

describe('ComposerMediaLibraryButton', () => {
  it('opens the dialog and lists library entries', async () => {
    mockedFetch.mockResolvedValue([makeEntry({ id: 'm-1', filename: 'diagram.png' })])
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => expect(mockedFetch).toHaveBeenCalledWith('ws-1'))
    await waitFor(() => {
      expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument()
    })
    expect(screen.getByText('diagram.png')).toBeInTheDocument()
  })

  it('attaches on select (FR-022): calls attachWorkspaceMedia + stages the ref', async () => {
    mockedFetch.mockResolvedValue([makeEntry({ id: 'm-1', filename: 'diagram.png' })])
    mockedAttach.mockResolvedValue(undefined)
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('library-pick-m-1'))
    await waitFor(() => expect(mockedAttach).toHaveBeenCalledWith('ws-1', 'm-1'))

    // The ref was staged in the library-attachment store.
    expect(getLibraryAttachments()).toHaveLength(1)
    expect(getLibraryAttachments()[0].ref).toBe('media://workspace/ws-1/m-1')
  })

  it('is disabled when there is no active workspace', () => {
    setActiveWorkspace(null)
    renderPicker()
    expect(screen.getByTestId('composer-library-attach')).toBeDisabled()
  })

  it('shows the empty state when the library has no entries', async () => {
    mockedFetch.mockResolvedValue([])
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => {
      expect(screen.getByText(/No files in this workspace yet/i)).toBeInTheDocument()
    })
  })
})

describe('LibraryAttachmentChips', () => {
  it('renders nothing when no attachments are staged', () => {
    renderChips()
    expect(screen.queryByTestId('library-attachment-chips')).not.toBeInTheDocument()
  })

  it('renders + removes a staged attachment chip', async () => {
    // Stage one directly through the public store API.
    const { addLibraryAttachment, buildWorkspaceMediaRef } = await import('@/lib/library-attachment')
    addLibraryAttachment({
      mediaId: 'm-1',
      ref: buildWorkspaceMediaRef('ws-1', 'm-1'),
      filename: 'diagram.png',
      contentType: 'image/png',
    })
    renderChips()
    expect(screen.getByTestId('library-chip-m-1')).toBeInTheDocument()
    expect(screen.getByText('diagram.png')).toBeInTheDocument()

    fireEvent.click(screen.getByLabelText(/Remove diagram.png/i))
    expect(screen.queryByTestId('library-chip-m-1')).not.toBeInTheDocument()
  })
})

// ---------------------------------------------------------------------------
// #2082 — the composer picker is the ACTIVE workspace's library only
// (US-8, BS-32/34/35). Oracle: the spec's media-picker rows. These are
// GREEN-by-design regression guards on the pre-change code — the picker
// already keys on the active workspace — documented as such in the RED
// report, never presented as red receipts. They pin the boundary so the
// #2082 work (and any later refactor) cannot quietly widen it.
describe('ComposerMediaLibrary — one workspace only (#2082 US-8)', () => {
  // BS-32: the dialog lists the active workspace's files and offers NO way
  // to reach another workspace's files (no workspace nodes, no selector).
  it('lists only the active workspace media and offers no workspace control (BS-32)', async () => {
    mockedFetch.mockImplementation(async (wsId: string) =>
      wsId === 'ws-1' ? [makeEntry({ id: 'm-1', filename: 'diagram.png' })] : [makeEntry({ id: 'm-2', filename: 'invoice.pdf' })],
    )
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))

    await waitFor(() => expect(mockedFetch).toHaveBeenCalledWith('ws-1'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument())
    // ws-2's media must never be reachable from here.
    expect(screen.queryByTestId('library-pick-m-2')).not.toBeInTheDocument()
    // No workspace-switch control of either existing shape.
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
  })

  // T-I-35: the picker never gains the all-workspaces root. SKIPPED with a
  // named reason per the spec's explicit instruction: the shared explorer
  // switch (`allowWorkspaceRoot`) does not exist until #2082's base work /
  // #2054 is in the base, so there is no mechanism to guard yet — the spec
  // says this row stays skipped (never deleted) until then. When the
  // mechanism lands, unskip: the body then pins that the picker either never
  // mounts LibraryExplorer or mounts it WITHOUT the root.
  it.skip('the picker never mounts an all-workspaces root (BS-33; skipped until the allowWorkspaceRoot mechanism exists — #2054/#2082 base)', async () => {
    const explorer = await import('./ComposerMediaLibrary')
    // If a future change mounts the real explorer inside the picker, this
    // guard records its props through the module's own render path.
    expect(explorer).toBeDefined()
    const { fetchWorkspaceMedia } = await import('@/lib/api')
    vi.mocked(fetchWorkspaceMedia).mockResolvedValue([makeEntry({ id: 'm-1', filename: 'diagram.png' })])
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument())
    expect(screen.queryByTestId(/^library-workspace-node-/)).not.toBeInTheDocument()
  })

  // BS-34: switching the active workspace while the picker is open relists
  // the NEW workspace's media; ws-1's files disappear from the dialog.
  it('switching the active workspace relists the new workspace media (BS-34)', async () => {
    mockedFetch.mockImplementation(async (wsId: string) =>
      wsId === 'ws-1' ? [makeEntry({ id: 'm-1', filename: 'diagram.png' })] : [makeEntry({ id: 'm-2', filename: 'invoice.pdf' })],
    )
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument())

    setActiveWorkspace('ws-2')

    await waitFor(() => expect(mockedFetch).toHaveBeenCalledWith('ws-2'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-2')).toBeInTheDocument())
    expect(screen.queryByTestId('library-pick-m-1')).not.toBeInTheDocument()
  })

  // BS-35 (two-workspace variant of FR-022): picking with ws-1 active while
  // ws-2 exists stages EXACTLY ws-1's ref — never a cross-workspace ref.
  it('a pick references exactly the active workspace while another exists (BS-35)', async () => {
    mockedFetch.mockImplementation(async (wsId: string) =>
      wsId === 'ws-1' ? [makeEntry({ id: 'm-1', filename: 'diagram.png' })] : [makeEntry({ id: 'm-2', filename: 'invoice.pdf' })],
    )
    mockedAttach.mockResolvedValue(undefined)
    renderPicker()
    fireEvent.click(screen.getByTestId('composer-library-attach'))
    await waitFor(() => expect(screen.getByTestId('library-pick-m-1')).toBeInTheDocument())

    fireEvent.click(screen.getByTestId('library-pick-m-1'))

    await waitFor(() => expect(mockedAttach).toHaveBeenCalledTimes(1))
    expect(mockedAttach).toHaveBeenCalledWith('ws-1', 'm-1')
    expect(getLibraryAttachments()).toHaveLength(1)
    expect(getLibraryAttachments()[0].ref).toBe('media://workspace/ws-1/m-1')
  })
})
