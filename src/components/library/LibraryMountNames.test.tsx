import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { mountNameFromPath } from './libraryMountName'
import type { Workspace, LibraryWorkspaceNode } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import { useWorkspacesStore } from '@/store/workspacesStore'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchLibraryWorkspaces: vi.fn(),
    fetchLibraryEntries: vi.fn(),
    fetchLibraryContent: vi.fn(),
    deleteLibraryEntry: vi.fn(),
    renameLibraryEntry: vi.fn(),
    moveLibraryEntry: vi.fn(),
    copyLibraryEntry: vi.fn(),
    uploadLibraryFiles: vi.fn(),
    mkdirLibraryEntry: vi.fn(),
    fetchWorkspaces: vi.fn(),
    fetchKnowledgeBaseInfo: vi.fn(),
    fetchKnowledgeOutline: vi.fn(),
    fetchKnowledgeGraph: vi.fn(),
    searchVault: vi.fn(),
    searchFiles: vi.fn(),
    fetchHostFolders: vi.fn(),
    createWorkspaceMount: vi.fn(),
    deleteWorkspaceMount: vi.fn(),
    libraryDownloadUrl: vi.fn((wsId: string, path: string) => `/api/v1/library/${wsId}/download?path=${path}`),
    mintLibraryPreviewToken: vi.fn(),
  }
})

import {
  fetchLibraryWorkspaces,
  fetchLibraryEntries,
  fetchLibraryContent,
  fetchKnowledgeBaseInfo,
  fetchKnowledgeOutline,
  fetchKnowledgeGraph,
  searchVault,
  searchFiles,
  fetchHostFolders,
  createWorkspaceMount,
  fetchWorkspaces,
} from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'

const mockedFetchLibraryWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)
const mockedFetchContent = vi.mocked(fetchLibraryContent)
const mockedKnowledgeInfo = vi.mocked(fetchKnowledgeBaseInfo)
const mockedKnowledgeOutline = vi.mocked(fetchKnowledgeOutline)
const mockedKnowledgeGraph = vi.mocked(fetchKnowledgeGraph)
const mockedSearchVault = vi.mocked(searchVault)
const mockedSearchFiles = vi.mocked(searchFiles)
const mockedHostFolders = vi.mocked(fetchHostFolders)
const mockedCreateMount = vi.mocked(createWorkspaceMount)
const mockedFetchWsList = vi.mocked(fetchWorkspaces)

type FolderMountNameRow = { path: string; name: string }

function folderMountNameTable(): FolderMountNameRow[] {
  const tablePath = resolve(__dirname, 'testdata/mount-names.json')
  return JSON.parse(readFileSync(tablePath, 'utf8')) as FolderMountNameRow[]
}

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function renderExplorer(initialWorkspaceId: string) {
  return render(
    <QueryClientProvider client={makeClient()}>
      <LibraryExplorer initialWorkspaceId={initialWorkspaceId} onClose={vi.fn()} onPopOut={vi.fn()} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  useUiStore.setState({ toasts: [] })
  useWorkspacesStore.setState({ activeWorkspaceId: null })
  useKnowledgeIndexStore.setState({ byCollection: {} })
  mockedFetchLibraryWorkspaces.mockResolvedValue([
    { id: 'ws-1', name: 'Website API', entry_count: 0 } as LibraryWorkspaceNode,
  ])
  mockedFetchWsList.mockResolvedValue([
    { id: 'ws-1', name: 'Website API', is_default: false } as Workspace,
  ])
  mockedFetchEntries.mockResolvedValue([])
  mockedFetchContent.mockResolvedValue({
    path: '',
    content: '',
    size: 0,
    is_text: true,
    too_large: false,
  })
  mockedKnowledgeInfo.mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: 'notes',
    is_knowledge_base: false,
    marker: 'none',
    collection_id: 'kb_1',
  } as Awaited<ReturnType<typeof fetchKnowledgeBaseInfo>>)
  mockedKnowledgeOutline.mockResolvedValue({
    path: 'report.md',
    is_knowledge_base: false,
    headings: [],
  })
  mockedKnowledgeGraph.mockResolvedValue({
    collection_id: 'kb_1',
    kind: 'backlinks',
    nodes: [],
    edges: [],
    skipped: [],
    truncated: false,
  })
  mockedSearchVault.mockResolvedValue({
    collection_id: 'kb_1',
    complete: true,
    notes: [],
    records: [],
    views: [],
  })
  mockedSearchFiles.mockResolvedValue({
    hits: [],
    truncated: false,
    limits_applied: {
      files: 50000,
      bytes: 268435456,
      matches: 1000,
      matches_per_file: 50,
      depth: 32,
      deadline_ms: 3000,
      output_bytes: 1048576,
    },
    stats: {
      files_visited: 0,
      bytes_scanned: 0,
      files_skipped_problems: 0,
      files_pruned_ignored: 0,
      files_skipped_per_file_cap: 0,
      hits_capped_per_file: 0,
    },
  })
})

describe('library folder names', () => {
  it('mountNameFromPath follows every row of the shared Go and page table', () => {
    const rows = folderMountNameTable()
    expect(rows.length).toBeGreaterThan(0)
    for (const row of rows) {
      const got = mountNameFromPath(row.path)
      expect(got, `path ${JSON.stringify(row.path)}`).toBe(row.name)
      if (row.name === '') continue
      expect([...got].length, `character count of ${JSON.stringify(got)}`).toBeLessThanOrEqual(64)
      expect(Buffer.byteLength(got, 'utf8'), `byte count of ${JSON.stringify(got)}`).toBeLessThanOrEqual(255)
      expect(got.startsWith('.'), `leading dot in ${JSON.stringify(got)}`).toBe(false)
      expect(got.startsWith('-'), `leading dash in ${JSON.stringify(got)}`).toBe(false)
      expect(got.trim(), `edge spaces in ${JSON.stringify(got)}`).toBe(got)
      expect(got.includes('/'), `slash in ${JSON.stringify(got)}`).toBe(false)
      expect(got.includes('\\'), `backslash in ${JSON.stringify(got)}`).toBe(false)
      expect(got.includes('..'), `dot-dot in ${JSON.stringify(got)}`).toBe(false)
      expect(/[\p{Cf}\p{Zl}\p{Zp}]/u.test(got), `invisible or direction character in ${JSON.stringify(got)}`).toBe(false)
      for (const ch of got) {
        const code = ch.codePointAt(0) ?? 0
        expect(code < 0x20 || code === 0x7f, `control character in ${JSON.stringify(got)}`).toBe(false)
      }
    }
  })

  it('shortens 64 four-byte characters to the most whole characters within 255 bytes', () => {
    const rocket = String.fromCodePoint(0x1f680)
    const got = mountNameFromPath(`/tmp/${rocket.repeat(64)}`)
    expect(got).toBe(rocket.repeat(63))
    expect([...got].length).toBeLessThanOrEqual(64)
    expect(Buffer.byteLength(got, 'utf8')).toBeLessThanOrEqual(255)
  })

  it('the add-folder request carries the connected folder real name', async () => {
    const row = folderMountNameTable().find((r) => r.path.endsWith('/Fotos f\u00fcr Oma'))
    if (!row) throw new Error('shared table has no NFC Fotos f\u00fcr Oma row')
    const hostPath = row.path
    const realName = row.name
    mockedHostFolders.mockResolvedValue({ path: '/', entries: [] })
    mockedCreateMount.mockResolvedValue({
      name: realName,
      host_path: hostPath,
      status: 'ok',
    } as Awaited<ReturnType<typeof createWorkspaceMount>>)

    renderExplorer('ws-1')
    fireEvent.pointerDown(await screen.findByTestId('library-create-menu-trigger'), { ctrlKey: false, button: 0 })
    fireEvent.click(await screen.findByRole('menuitem', { name: /Add a folder from your Mac/ }))
    fireEvent.change(await screen.findByTestId('library-add-mount-path'), { target: { value: hostPath } })
    fireEvent.click(screen.getByTestId('library-add-mount-confirm'))

    await waitFor(() => expect(mockedCreateMount).toHaveBeenCalledTimes(1))
    expect(mockedCreateMount).toHaveBeenCalledWith('ws-1', {
      host_path: hostPath,
      name: realName,
    })
  })
})
