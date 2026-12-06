// LibraryExplorer.phoneWidth.test.tsx — the Library at phone width (375 px).
//
// Founder-visible defect (#2054 office-preview redesign): at a 375 px viewport
// the standalone Library page put the file list and the preview side by side,
// leaving the preview about 210 px — unusable. At phone width the Library now
// shows ONE pane at a time: the list, or the open file's preview with a Back
// control that returns to the list. Tablet and desktop keep both panes.
//
// The phone breakpoint is the shell's panel-takeover threshold
// (panelWidth.ts::PANEL_TAKEOVER_PX, 680 px): below it the docked panel already
// covers the whole screen, so the Library is the whole screen in every entry
// point.

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUiStore } from '@/store/ui'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import type { LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
    libraryDownloadUrl: vi.fn((wsId: string, path: string) => `/api/v1/library/${wsId}/download?path=${path}`),
    mintLibraryPreviewToken: vi.fn(),
  }
})

import {
  fetchLibraryWorkspaces,
  fetchLibraryEntries,
  fetchLibraryContent,
  fetchKnowledgeBaseInfo,
  searchFiles,
} from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'

const mockedFetchWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)
const mockedFetchContent = vi.mocked(fetchLibraryContent)
const mockedKnowledgeInfo = vi.mocked(fetchKnowledgeBaseInfo)
const mockedSearchFiles = vi.mocked(searchFiles)

// ── Viewport stand-in ────────────────────────────────────────────────────────
// jsdom has no layout and no matchMedia. This one answers `max-width` /
// `min-width` queries against a settable viewport width and notifies
// listeners when the width changes, like a real browser resize.
type Listener = (event: MediaQueryListEvent) => void
let viewportWidth = 1280
const queries = new Map<string, Set<Listener>>()
const originalMatchMedia = window.matchMedia

function evaluate(query: string): boolean {
  const max = /max-width:\s*(\d+)px/.exec(query)
  const min = /min-width:\s*(\d+)px/.exec(query)
  if (!max && !min) return false
  if (max && viewportWidth > Number(max[1])) return false
  if (min && viewportWidth < Number(min[1])) return false
  return true
}

function installMatchMedia() {
  Object.defineProperty(window, 'matchMedia', {
    configurable: true,
    writable: true,
    value: (query: string) => {
      const listeners = queries.get(query) ?? new Set<Listener>()
      queries.set(query, listeners)
      return {
        get matches() {
          return evaluate(query)
        },
        media: query,
        onchange: null,
        addEventListener: (_type: string, listener: Listener) => listeners.add(listener),
        removeEventListener: (_type: string, listener: Listener) => listeners.delete(listener),
        addListener: (listener: Listener) => listeners.add(listener),
        removeListener: (listener: Listener) => listeners.delete(listener),
        dispatchEvent: () => true,
      }
    },
  })
}

function resizeTo(width: number) {
  viewportWidth = width
  act(() => {
    for (const [query, listeners] of queries) {
      for (const listener of listeners) {
        listener({ matches: evaluate(query), media: query } as MediaQueryListEvent)
      }
    }
  })
}

// ── Fixtures ─────────────────────────────────────────────────────────────────
function entry(name: string, path: string): LibraryEntry {
  return {
    name,
    path,
    is_dir: false,
    is_hidden: false,
    size: 10,
    modified_at: '2026-07-28T10:15:00Z',
    mime: 'text/plain',
    is_text_editable: true,
  }
}

function renderExplorer(layout: 'stacked' | 'split') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <LibraryExplorer initialWorkspaceId="ws-1" layout={layout} />
    </QueryClientProvider>,
  )
}

async function openFile(name: string) {
  await waitFor(() => expect(screen.getByTestId(`library-row-${name}`)).toBeInTheDocument())
  fireEvent.click(screen.getByTestId(`library-row-${name}`))
  await waitFor(() => expect(screen.getByTestId('library-preview-pane')).toBeInTheDocument())
}

beforeEach(() => {
  vi.clearAllMocks()
  queries.clear()
  viewportWidth = 1280
  installMatchMedia()
  useUiStore.setState({ toasts: [] })
  useKnowledgeIndexStore.setState({ byCollection: {} })
  mockedFetchWorkspaces.mockResolvedValue([{ id: 'ws-1', name: 'UAT Build', entry_count: 2 }])
  mockedFetchEntries.mockResolvedValue([entry('notes.txt', 'notes.txt'), entry('todo.txt', 'todo.txt')])
  mockedFetchContent.mockResolvedValue({
    path: 'notes.txt',
    content: 'hello',
    size: 5,
    is_text: true,
    too_large: false,
  })
  mockedKnowledgeInfo.mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: '',
    is_knowledge_base: false,
    marker: 'none',
  })
})

afterEach(() => {
  Object.defineProperty(window, 'matchMedia', { configurable: true, writable: true, value: originalMatchMedia })
})

describe('LibraryExplorer at phone width (375 px) — one pane at a time', () => {
  it.each(['split', 'stacked'] as const)(
    'layout=%s: opening a file shows ONLY the preview, with a Back control and no second Close',
    async (layout) => {
      viewportWidth = 375
      renderExplorer(layout)

      // Before anything is opened, the list is the one pane on screen.
      await waitFor(() => expect(screen.getByTestId('library-row-notes.txt')).toBeVisible())

      await openFile('notes.txt')

      expect(screen.getByTestId('library-preview-pane')).toBeVisible()
      expect(screen.getByTestId('library-row-notes.txt')).not.toBeVisible()
      expect(screen.getByTestId('library-row-todo.txt')).not.toBeVisible()
      const back = screen.getByTestId('library-preview-back')
      expect(back).toBeVisible()
      expect(back).toHaveAccessibleName('Back to files')
      // Back and Close would do the same thing here; one control, not two.
      expect(screen.queryByTestId('library-preview-close')).not.toBeInTheDocument()
    },
  )

  it('Back returns to the list, closes the preview, and keeps the list as it was', async () => {
    viewportWidth = 375
    renderExplorer('split')
    await openFile('notes.txt')

    fireEvent.click(screen.getByTestId('library-preview-back'))

    await waitFor(() => expect(screen.queryByTestId('library-preview-pane')).not.toBeInTheDocument())
    expect(screen.getByTestId('library-row-notes.txt')).toBeVisible()
    expect(screen.getByTestId('library-row-todo.txt')).toBeVisible()
    // The list was hidden, not torn down: going back does not reload it.
    expect(mockedFetchEntries).toHaveBeenCalledTimes(1)
  })

  it('a search typed in the list is still there after opening a file and coming Back', async () => {
    viewportWidth = 375
    // The search request itself is not under test; keep it pending.
    mockedSearchFiles.mockImplementation(() => new Promise(() => {}))
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    const onAddressChange = vi.fn()
    const tree = (address: { workspaceId?: string; path?: string }) => (
      <QueryClientProvider client={client}>
        <LibraryExplorer address={address} onAddressChange={onAddressChange} layout="split" />
      </QueryClientProvider>
    )
    const { rerender } = render(tree({ workspaceId: 'ws-1' }))
    const input = await screen.findByTestId('library-search-input')
    fireEvent.change(input, { target: { value: 'quarterly' } })

    // The address now names a file (a link, the back button's forward twin).
    rerender(tree({ workspaceId: 'ws-1', path: 'notes.txt' }))
    await waitFor(() => expect(screen.getByTestId('library-preview-pane')).toBeVisible())
    expect(screen.getByTestId('library-search-input')).not.toBeVisible()

    fireEvent.click(screen.getByTestId('library-preview-back'))
    await waitFor(() => expect(onAddressChange).toHaveBeenLastCalledWith({ workspaceId: 'ws-1', path: undefined }))
    rerender(tree({ workspaceId: 'ws-1' }))

    expect(screen.queryByTestId('library-preview-pane')).not.toBeInTheDocument()
    expect(screen.getByTestId('library-search-input')).toBeVisible()
    expect(screen.getByTestId('library-search-input')).toHaveValue('quarterly')
  })

  it('narrowing a desktop window to phone width while a file is open switches to the preview alone', async () => {
    renderExplorer('split')
    await openFile('notes.txt')
    expect(screen.getByTestId('library-row-notes.txt')).toBeVisible()

    resizeTo(375)

    expect(screen.getByTestId('library-row-notes.txt')).not.toBeVisible()
    expect(screen.getByTestId('library-preview-back')).toBeVisible()
  })
})

describe('LibraryExplorer at tablet and desktop width — both panes, unchanged', () => {
  it.each([
    [1280, 'split'],
    [1280, 'stacked'],
    [768, 'split'],
    [680, 'split'],
  ] as const)('%i px, layout=%s: list and preview side by side with Close, no Back', async (width, layout) => {
    viewportWidth = width
    renderExplorer(layout)
    await openFile('notes.txt')

    expect(screen.getByTestId('library-row-notes.txt')).toBeVisible()
    expect(screen.getByTestId('library-preview-pane')).toBeVisible()
    expect(screen.getByTestId('library-preview-close')).toBeVisible()
    expect(screen.queryByTestId('library-preview-back')).not.toBeInTheDocument()
  })
})
