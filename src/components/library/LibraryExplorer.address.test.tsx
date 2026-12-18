// LibraryExplorer.address.test.tsx — the 2026-09-13 UAT findings on how an
// ADDRESSED explorer follows its URL: D-108 (a same-route change of `folder=`
// updated the address bar and nothing else), D-64 (switching workspace by URL
// kept the previous workspace's folder in the breadcrumb) and D-36 (a `path=`
// naming a folder was announced as "not found" while listed on screen).
//
// Each fails on the old code: `folder` was a one-time seed, the workspace
// change left `browsedDir` untouched, and a folder path fell into the
// missing-file branch.

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useUiStore } from '@/store/ui'
import { useKnowledgeIndexStore } from '@/store/knowledgeIndex'
import type { LibraryEntry, LibraryWorkspaceNode } from '@/lib/api'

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

import { ApiError, fetchLibraryWorkspaces, fetchLibraryEntries, fetchKnowledgeBaseInfo } from '@/lib/api'
import { LibraryExplorer } from './LibraryExplorer'

const mockedFetchWorkspaces = vi.mocked(fetchLibraryWorkspaces)
const mockedFetchEntries = vi.mocked(fetchLibraryEntries)
const mockedKnowledgeInfo = vi.mocked(fetchKnowledgeBaseInfo)

type Address = { workspaceId?: string; path?: string; folder?: string }

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
}

function entry(name: string, path: string, over: Partial<LibraryEntry> = {}): LibraryEntry {
  return {
    name,
    path,
    is_dir: false,
    is_hidden: false,
    size: 10,
    modified_at: '2026-07-28T10:15:00Z',
    is_text_editable: true,
    ...over,
  }
}

function dir(name: string, path: string): LibraryEntry {
  return entry(name, path, { is_dir: true, is_text_editable: false, size: 0 })
}

function node(id: string, name: string): LibraryWorkspaceNode {
  return { id, name, entry_count: 1 }
}

/** Listings per (workspace, folder). */
function serve(map: Record<string, Record<string, LibraryEntry[]>>) {
  mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => map[wsId]?.[folder ?? ''] ?? [])
}

function renderAddressed(address: Address) {
  const client = makeClient()
  const onAddressChange = vi.fn()
  const tree = (a: Address) => (
    <QueryClientProvider client={client}>
      <LibraryExplorer address={a} onAddressChange={onAddressChange} />
    </QueryClientProvider>
  )
  const utils = render(tree(address))
  return {
    onAddressChange,
    navigateTo: (next: Address) => utils.rerender(tree(next)),
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  useUiStore.setState({ toasts: [] })
  useKnowledgeIndexStore.setState({ byCollection: {} })
  mockedKnowledgeInfo.mockResolvedValue({
    workspace_id: 'ws-1',
    root_path: '',
    is_knowledge_base: false,
    marker: 'none',
  })
  mockedFetchWorkspaces.mockResolvedValue([node('ws-1', 'UAT Build'), node('ws-2', 'My Workspace')])
})

describe('LibraryExplorer — addressed navigation (D-108, D-64, D-36)', () => {
  it('D-108: a same-route change of `folder=` (no file selected) moves the listing to that folder', async () => {
    serve({
      'ws-1': {
        'UAT Vault/Assets': [entry('page.html', 'UAT Vault/Assets/page.html')],
        'UAT Vault/Dashboards': [entry('Board.md', 'UAT Vault/Dashboards/Board.md')],
      },
    })
    const { navigateTo } = renderAddressed({ workspaceId: 'ws-1', folder: 'UAT Vault/Assets' })
    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Assets/page.html')).toBeInTheDocument())

    navigateTo({ workspaceId: 'ws-1', folder: 'UAT Vault/Dashboards' })

    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Dashboards/Board.md')).toBeInTheDocument())
    expect(screen.queryByTestId('library-row-UAT Vault/Assets/page.html')).not.toBeInTheDocument()
    expect(mockedFetchEntries).toHaveBeenCalledWith('ws-1', 'UAT Vault/Dashboards', false)
  })

  it('D-64: switching workspace by URL drops the previous workspace’s folder', async () => {
    serve({
      'ws-1': { 'UAT Vault/Projects': [entry('Alpha.md', 'UAT Vault/Projects/Alpha.md')] },
      'ws-2': { '': [entry('readme.md', 'readme.md')] },
    })
    const { navigateTo } = renderAddressed({ workspaceId: 'ws-1', folder: 'UAT Vault/Projects' })
    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Projects/Alpha.md')).toBeInTheDocument())

    navigateTo({ workspaceId: 'ws-2' })

    // The new workspace is listed from ITS root, never from the old folder.
    await waitFor(() => expect(screen.getByTestId('library-row-readme.md')).toBeInTheDocument())
    expect(mockedFetchEntries).toHaveBeenCalledWith('ws-2', '', false)
    expect(mockedFetchEntries).not.toHaveBeenCalledWith('ws-2', 'UAT Vault/Projects', false)
    expect(screen.queryByText('Projects')).not.toBeInTheDocument()
  })

  it('D-36: a `path=` that names a FOLDER opens that folder instead of announcing it was not found', async () => {
    serve({
      'ws-1': {
        '': [dir('UAT Vault', 'UAT Vault'), entry('loose.md', 'loose.md')],
        'UAT Vault': [entry('Home.md', 'UAT Vault/Home.md')],
      },
    })
    const { onAddressChange } = renderAddressed({ workspaceId: 'ws-1', path: 'UAT Vault' })

    await waitFor(() => expect(screen.getByTestId('library-row-UAT Vault/Home.md')).toBeInTheDocument())
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    // The URL is brought in line with the screen: the folder is browsed, no file is selected.
    expect(onAddressChange).toHaveBeenCalledWith({ workspaceId: 'ws-1', path: undefined })
  })

  it('a `path=` that names a genuinely missing file still gets the honest banner (regression guard)', async () => {
    serve({ 'ws-1': { '': [dir('UAT Vault', 'UAT Vault')] } })
    renderAddressed({ workspaceId: 'ws-1', path: 'ghost.md' })
    await waitFor(() => expect(screen.getByTestId('library-deeplink-unresolved')).toHaveTextContent(/"ghost.md" was not found/))
  })

  // T-I-38 (BS-37, #1157 US-11): pins the banner to the EXACT spec sentence
  // (§19.1/BS-37 oracle: `"<path>" was not found. Showing the folder that
  // would contain it.`) and to its place — the `library-deeplink-unresolved`
  // banner ABOVE the listing it is about (§19.2 "same text and same place").
  // Pin only: this behaviour exists today; it must survive US-11 unchanged.
  it('missing file in a loaded folder shows the existing not-found text (T-I-38, BS-37)', async () => {
    serve({ 'ws-1': { '': [entry('plan.md', 'plan.md')] } })
    renderAddressed({ workspaceId: 'ws-1', path: 'nope.md' })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"nope.md" was not found. Showing the folder that would contain it.')
    // BS-37: the root listing stays usable under the message.
    const row = screen.getByTestId('library-row-plan.md')
    expect(row).toBeInTheDocument()
    // "above the listing": the banner precedes the row in the document.
    expect(banner.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

// UAT D-122 (2026-09-13): an `.obsidian` mount never said an import was needed.
describe('LibraryExplorer — D-122 an un-imported Obsidian vault says so', () => {
  it('shows the import notice for marker=obsidian', async () => {
    serve({ 'ws-1': { '': [entry('Home.md', 'Home.md')] } })
    mockedKnowledgeInfo.mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: true,
      marker: 'obsidian',
      collection_id: 'kb_obs',
    })
    renderAddressed({ workspaceId: 'ws-1' })
    const notice = await screen.findByTestId('library-obsidian-not-imported')
    expect(notice).toHaveTextContent(/not been imported/)
    expect(notice).toHaveTextContent(/records import-obsidian/)
  })

  it('shows nothing of the sort for an Omnipus vault (control)', async () => {
    serve({ 'ws-1': { '': [entry('Home.md', 'Home.md')] } })
    mockedKnowledgeInfo.mockResolvedValue({
      workspace_id: 'ws-1',
      root_path: '',
      is_knowledge_base: true,
      marker: 'omnipus_vault',
      collection_id: 'kb_1',
    })
    renderAddressed({ workspaceId: 'ws-1' })
    await waitFor(() => expect(screen.getByTestId('library-row-Home.md')).toBeInTheDocument())
    await waitFor(() => expect(mockedKnowledgeInfo).toHaveBeenCalled())
    expect(screen.queryByTestId('library-obsidian-not-imported')).not.toBeInTheDocument()
  })
})

// ── #1157 US-11 (spec §19): every invalid path gets the honest banner ──────
// Oracles, all spec-derived (docs/internal/specs/2082-library-active-workspace-only.md
// §19): the not-found sentence is `"<path>" was not found. Showing the folder
// that would contain it.` (BS-37) while the path's DIRECT parent exists; when
// the direct parent does not exist, the second sentence `"<path>" was not
// found. Showing the nearest folder that exists.` shows instead and the
// nearest existing folder is listed (FR-025, amended 16 Dec, CA Q-C7); the
// folder error state is
// `library-entries-error` ("Could not load this folder.", BS-40/BS-42); the
// hidden-file wording is `"<path>" is a hidden file. Turn on Show hidden to
// open it.` (§19.1, kept). The D-5 Expected column is the per-row oracle.
describe('LibraryExplorer — addressed invalid paths (#1157 US-11)', () => {
  // T-I-43 (BS-40, AMENDED 16 Dec, CA Q-C7): a path under a MISSING parent
  // folder is as invalid as a missing file (the ask: "every invalid path").
  // The oracle is the AMENDED FR-025 rule: when the direct parent does not
  // exist, the SECOND sentence `"<path>" was not found. Showing the nearest
  // folder that exists.` shows and the nearest existing folder (here the
  // root) is listed. (The pre-amendment version of this test asserted the
  // FIRST sentence for the same address — the oracle re-aim the spec states;
  // old and new assertion are listed in the run-3 report.) The listings of
  // BOTH missing ancestors answer 404 (the amended BS-40 Given), so the
  // walk-up the fix adds may probe them. RED today: the claim needs a loaded
  // listing (§19.1 G-2), so the person gets "Could not load this folder."
  // and NO not-found message.
  it('a path under a missing folder (listing 404) shows the not-found banner, not library-entries-error (T-I-43, BS-40)', async () => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => {
      if (wsId === 'ws-1' && (folder === 'gone/dir' || folder === 'gone')) {
        throw new ApiError(404, 'The requested resource was not found.', {
          body: JSON.stringify({ error: 'not found' }),
        })
      }
      // The root listing itself loads (the always-root mounts query reads it
      // too); only the missing ancestors are refused.
      return !folder ? [dir('notes', 'notes')] : []
    })

    renderAddressed({ workspaceId: 'ws-1', path: 'gone/dir/nope.md' })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent('"gone/dir/nope.md" was not found. Showing the nearest folder that exists.')
    // BS-40 (amended): the nearest existing folder — the workspace root here —
    // is the listing shown under the message.
    expect(screen.getByTestId('library-row-notes')).toBeInTheDocument()
    // BS-40: the generic folder error must NOT be the answer to a path that
    // simply does not exist (FR-021).
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })

})

// The D-5 dataset (T-I-44) moved to module scope, structure-only: the split
// describes below share it. Same declarations, same content.
type D5Case = {
  row: number
  label: string
  path: string
  kind: 'banner' | 'folder-opens' | 'hidden' | 'file-opens'
  text?: string
  also?: 'root-listing' | 'notes-listing' | 'no-entries-error'
  missingParent?: boolean
}
const d5Root = [dir('notes', 'notes')]
const d5Notes = [
  entry('plan.md', 'notes/plan.md'),
  entry('.secret.md', 'notes/.secret.md', { is_hidden: true }),
]
const D5: D5Case[] = [
  {
    row: 1,
    label: 'missing file at the root shows the not-found banner naming nope.md',
    path: 'nope.md',
    kind: 'banner',
    text: '"nope.md" was not found. Showing the folder that would contain it.',
    also: 'root-listing',
  },
  {
    row: 2,
    label: 'missing folder shows the not-found banner naming nope',
    path: 'nope',
    kind: 'banner',
    text: '"nope" was not found. Showing the folder that would contain it.',
  },
  {
    row: 3,
    label: 'missing file inside notes shows the banner and the notes listing',
    path: 'notes/nope.md',
    kind: 'banner',
    text: '"notes/nope.md" was not found. Showing the folder that would contain it.',
    also: 'notes-listing',
  },
  {
    row: 4,
    label: 'path under a missing parent (listing 404) shows the second sentence, root listing, no folder error',
    path: 'gone/dir/nope.md',
    kind: 'banner',
    text: '"gone/dir/nope.md" was not found. Showing the nearest folder that exists.',
    also: 'root-listing',
    missingParent: true,
  },
  {
    row: 5,
    label: 'existing folder notes opens with no banner',
    path: 'notes',
    kind: 'folder-opens',
  },
  {
    row: 6,
    label: 'existing hidden file shows the hidden-file wording',
    path: 'notes/.secret.md',
    kind: 'hidden',
  },
  {
    row: 7,
    label: 'existing file notes/plan.md opens with no banner',
    path: 'notes/plan.md',
    kind: 'file-opens',
  },
]

// SPLIT NOTE (structure only, size budget): this file's US-11 rows were one
// describe whose callback exceeded the listed (arg of describe) budget
// (292 > 126 — Tool-Error-From-Status Lint). They are now several describes
// under the same title with a part suffix; every it(/it.each( block is
// byte-identical, no test was renamed, removed, added or reordered, and the
// shared datasets moved to the nearest common scope (above) unchanged.
describe('LibraryExplorer — addressed invalid paths (#1157 US-11) — part 2 (D-5 per-row oracles, T-I-44)', () => {
  // T-I-44 (BS-41, dataset D-5): each invalid shape keeps its OWN result —
  // row by row the oracle is the D-5 Expected column (§19.4). Row 4 is RED
  // today (same reason as T-I-43); the other rows are pins.
  it.each(D5)('D-5 row $row — $label (T-I-44, BS-41)', async ({ path, kind, text, also, missingParent }) => {
    // D-5-local mock: mirrors the SERVER edge (GET /library/{ws}/entries,
    // `root.List(rel, includeHidden)`) — with Show hidden OFF the listing
    // OMITS hidden entries, exactly as the real endpoint answers. (The
    // shared `serve` helper above ignores the flag; D-5 row 6 needs the
    // faithful shape, and the shared helper stays untouched for the older
    // tests.)
    const serveD5 = () => {
      mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
        if (wsId !== 'ws-1') return []
        const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
        return includeHidden ? all : all.filter((e) => !e.is_hidden)
      })
    }
    if (missingParent) {
      // D-5 row 4 (amended Given): the listings of BOTH missing ancestors,
      // `gone/dir` and `gone`, answer 404; the root listing loads.
      mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string) => {
        if (wsId === 'ws-1' && (folder === 'gone/dir' || folder === 'gone')) {
          throw new ApiError(404, 'The requested resource was not found.', {
            body: JSON.stringify({ error: 'not found' }),
          })
        }
        return !folder ? d5Root.filter((e) => !e.is_hidden) : []
      })
    } else {
      serveD5()
    }

    renderAddressed({ workspaceId: 'ws-1', path })

    if (kind === 'banner') {
      const banner = await screen.findByTestId('library-deeplink-unresolved')
      expect(banner).toHaveTextContent(text!)
      if (also === 'root-listing') {
        expect(screen.getByTestId('library-row-notes')).toBeInTheDocument()
      }
      if (also === 'notes-listing') {
        expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument()
      }
      if (also === 'no-entries-error') {
        expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
      }
      if (missingParent) {
        // D-5 row 4 (amended): the generic folder error is never the answer
        // to a path that simply does not exist (FR-021).
        expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
      }
    } else if (kind === 'folder-opens') {
      await waitFor(() => expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument())
      expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    } else if (kind === 'hidden') {
      const banner = await screen.findByTestId('library-deeplink-unresolved')
      expect(banner).toHaveTextContent('"notes/.secret.md" is a hidden file. Turn on Show hidden to open it.')
      expect(banner).not.toHaveTextContent(/not found/i)
    } else {
      expect(await screen.findByTestId('library-preview-pane')).toBeInTheDocument()
      expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
    }
  })
})

// The T-I-48 dataset moved to module scope, structure-only: same
// declarations, same content.
type MissingParentCase = {
  row: number
  bdd: string
  label: string
  path: string
  sentence: string
  listedRow: string
  nearestIsNotRoot?: boolean
  secondSentenceForbidden?: boolean
}
const missingParentCases: MissingParentCase[] = [
  {
    row: 4,
    bdd: 'BS-40',
    label: 'path under a missing parent lists the nearest existing folder, here the root',
    path: 'gone/dir/nope.md',
    sentence: '"gone/dir/nope.md" was not found. Showing the nearest folder that exists.',
    listedRow: 'library-row-notes',
  },
  {
    row: 9,
    bdd: 'BS-46',
    label: 'missing folder-like path with a missing parent names the whole path and lists the root',
    path: 'gone/dir',
    sentence: '"gone/dir" was not found. Showing the nearest folder that exists.',
    listedRow: 'library-row-notes',
  },
  {
    row: 10,
    bdd: 'BS-47',
    label: 'the nearest existing ANCESTOR is listed, not always the root',
    path: 'notes/gone/nope.md',
    sentence: '"notes/gone/nope.md" was not found. Showing the nearest folder that exists.',
    listedRow: 'library-row-notes/plan.md',
    nearestIsNotRoot: true,
  },
  {
    // RE-AIMED 16 Dec (CA 09:20Z, OPEN-7 = A — trim first, then FR-025 on
    // the trimmed path): the oracle moved from the SECOND sentence naming
    // `nope/` ("nope/" was not found. Showing the nearest folder that
    // exists.") to the FIRST sentence naming the trimmed path `nope` plus
    // the root listing and the absence of the second sentence (D-5 row 11;
    // BS-48's And-clause). Old and new assertion are listed in the run-5
    // report. Listed row and the no-entries-error clause are unchanged.
    row: 11,
    bdd: 'BS-48',
    label: 'missing path with a trailing slash: trimmed first, reads nope, the first sentence and the root listing',
    path: 'nope/',
    sentence: '"nope" was not found. Showing the folder that would contain it.',
    listedRow: 'library-row-notes',
    secondSentenceForbidden: true,
  },
]

describe('LibraryExplorer — addressed invalid paths (#1157 US-11) — part 3 (missing-parent nearest-folder rows, T-I-48)', () => {
  // T-I-48 (BS-40, BS-46, BS-47, BS-48; D-5 rows 4, 9, 10, 11; FR-025; NEW in
  // the amendment of 16 Dec, CA Q-C7): when the DIRECT parent of the missing
  // path does not exist, the SECOND sentence shows and the NEAREST EXISTING
  // ancestor's listing shows — the workspace root at the least, a nearer
  // existing ancestor (`notes`) where one exists — never the generic folder
  // error. Rows 4, 9 and 10 carry that second-sentence oracle. ROW 11 IS
  // RE-AIMED (16 Dec, CA 09:20Z, OPEN-7 = A: "TRIM FIRST, then apply FR-025
  // to the trimmed path"): `nope/` is trimmed once and READ as `nope`, whose
  // direct parent — the root — EXISTS, so it expects the FIRST sentence
  // naming the trimmed path, with the root listing, and NOT the second
  // sentence (BS-48's And-clause; D-5 row 11). Mock per the amendment: 404
  // for EVERY missing ancestor (`gone/dir`, `gone`, `notes/gone`, `nope`),
  // 200 for the existing ones (root, notes) — the same mock serves both
  // readings, because today's untrimmed read browses `nope` (404) while the
  // fixed read browses the root (200).
  // RED today (all four rows, §19.1 G-2): the claim needs a loaded listing.
  // Rows 4/9/10 browse a missing ancestor directly; row 11 browses
  // `parentDirOf('nope/')` = `nope` (nothing trims yet) — every address here
  // gets "Could not load this folder." and no message.
  it.each(missingParentCases)('T-I-48 row $row — $label (T-I-48, $bdd)', async ({ path, sentence, listedRow, nearestIsNotRoot, secondSentenceForbidden }) => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
      if (wsId !== 'ws-1') return []
      const f = folder ?? ''
      // Every MISSING ancestor is refused exactly as the server refuses a
      // missing directory (mapLibraryErr → 404); existing ones answer 200.
      if (f === 'gone/dir' || f === 'gone' || f === 'notes/gone' || f === 'nope') {
        throw new ApiError(404, 'The requested resource was not found.', {
          body: JSON.stringify({ error: 'not found' }),
        })
      }
      const all = f === '' ? d5Root : f === 'notes' ? d5Notes : []
      return includeHidden ? all : all.filter((e) => !e.is_hidden)
    })

    renderAddressed({ workspaceId: 'ws-1', path })

    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent(sentence)
    // FR-025: the nearest existing ancestor's listing is the one shown.
    expect(screen.getByTestId(listedRow)).toBeInTheDocument()
    if (nearestIsNotRoot) {
      // BS-47: the ROOT listing must not be the answer when a nearer
      // existing ancestor (`notes`) exists.
      expect(screen.queryByTestId('library-row-notes')).not.toBeInTheDocument()
    }
    if (secondSentenceForbidden) {
      // BS-48 / D-5 row 11 (CA 09:20Z, OPEN-7 = A): the trimmed path's
      // direct parent — the root — EXISTS, so FR-025 keeps the first
      // sentence and the second sentence must NOT appear.
      expect(banner).not.toHaveTextContent('Showing the nearest folder that exists.')
    }
    // FR-021: the generic folder error is never the answer to a path that
    // simply does not exist.
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })
})

// The T-I-49 dataset moved to module scope, structure-only: same
// declarations, same content.
type FolderLikeCase = {
  row: number
  label: string
  path: string
  sentence: string
  parentListedRow: string
}
const folderLikeCases: FolderLikeCase[] = [
  {
    row: 2,
    label: 'missing folder-like path at the root (parent root exists) shows the first sentence and the root listing',
    path: 'nope',
    sentence: '"nope" was not found. Showing the folder that would contain it.',
    parentListedRow: 'library-row-notes',
  },
  {
    row: 8,
    label: 'missing folder-like path under notes (parent notes exists) shows the first sentence and the notes listing',
    path: 'notes/nope',
    sentence: '"notes/nope" was not found. Showing the folder that would contain it.',
    parentListedRow: 'library-row-notes/plan.md',
  },
]

describe('LibraryExplorer — addressed invalid paths (#1157 US-11) — part 4 (folder-like missing paths, T-I-49)', () => {
  // T-I-49 (BS-45; D-5 rows 2 and 8; FR-024; NEW in the amendment of 16 Dec):
  // a missing FOLDER-LIKE path (a last segment with no extension — the code
  // has no extension test, §19.8) with an EXISTING direct parent must be
  // claimed exactly like a missing file: the FIRST sentence, the parent's
  // listing, never a silent listing, and never the second sentence (FR-025
  // keeps the two variants apart). GUARD, not RED: the amendment checked the
  // code and found `deepLinkIsFolder` true only when the listing CONTAINS the
  // path as a directory — i.e. the folder EXISTS — so both rows are predicted
  // green on today's product code (§19.8; the amendment's own finding,
  // Inferred there). This run observes them; they pin FR-024 so a later
  // regression cannot reintroduce a silent listing or a swapped sentence.
  it.each(folderLikeCases)('T-I-49 row $row — $label (T-I-49, BS-45)', async ({ path, sentence, parentListedRow }) => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
      if (wsId !== 'ws-1') return []
      const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
      return includeHidden ? all : all.filter((e) => !e.is_hidden)
    })

    renderAddressed({ workspaceId: 'ws-1', path })

    // Never silent (FR-024): the banner is there, with the FIRST sentence…
    const banner = await screen.findByTestId('library-deeplink-unresolved')
    expect(banner).toHaveTextContent(sentence)
    // …and NOT the second one (FR-025: the direct parent exists, so the
    // wording stays "the folder that would contain it").
    expect(banner).not.toHaveTextContent('Showing the nearest folder that exists.')
    // BS-45: the parent's listing shows under the message.
    expect(screen.getByTestId(parentListedRow)).toBeInTheDocument()
    expect(screen.queryByTestId('library-entries-error')).not.toBeInTheDocument()
  })
})

describe('LibraryExplorer — addressed invalid paths (#1157 US-11) — part 5 (trailing-slash reads, T-I-51/T-I-52)', () => {
  // T-I-51 (BS-49; D-5 row 12; FR-026; AS-12; NEW in the amendment of 16 Dec,
  // CA Q-C8 YES): an EXISTING folder typed with ONE trailing slash (`notes/`)
  // opens the existing folder `notes` exactly like `notes` — the notes
  // listing shows and NO not-found banner shows (BS-49; "same result as
  // path=notes, D-5 row 5"). FR-026: one trailing slash is trimmed, once, at
  // the single place where the path is read, so the entry match, the browsed
  // folder and the banner all see the same value `notes`.
  // RED today (D-5 row 12's Expected, "inferred, not run" there): nothing
  // trims, so `parentDirOf('notes/')` is `notes` — the browsed folder is
  // right — but `selectedPath` stays `notes/`, no entry has that exact path,
  // and the banner `"notes/" was not found…` shows for a folder that EXISTS.
  // The listing rows and the banner derive from the same settled listing
  // state, so they render in the same commit and the row wait below cannot
  // miss the banner.
  it('an existing folder with one trailing slash opens that folder, no banner (T-I-51, BS-49)', async () => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
      if (wsId !== 'ws-1') return []
      const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
      return includeHidden ? all : all.filter((e) => !e.is_hidden)
    })

    renderAddressed({ workspaceId: 'ws-1', path: 'notes/' })

    // BS-49: the listing OF `notes` shows — `plan.md` is on screen.
    await waitFor(() => expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument())
    // D-5 row 12: the FOLDER `notes` opened — the root listing (whose row for
    // the notes dir entry is `library-row-notes`) is not the answer.
    expect(screen.queryByTestId('library-row-notes')).not.toBeInTheDocument()
    // BS-49 And-clause / FR-026: NO not-found banner — `notes/` must be read
    // as the existing folder `notes`, never claimed missing.
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
  })

  // T-I-52 (BS-50; D-5 row 13; FR-026; AS-12; NEW in the CA answers of
  // 09:20Z 16 Dec, OPEN-8): only ONE trailing slash is trimmed. `notes//`
  // loses one slash and reads as `notes/` — not a valid folder name, it
  // matches no entry — so a NOT-FOUND banner shows and the folder `notes` is
  // NOT opened as if `notes//` were `notes`. DECIDED (CA 09:20Z, OPEN-8): no
  // banner wording is pinned. The brief rules this run's assertions to
  // EXACTLY the two the ruling allows:
  //   (1) the banner `library-deeplink-unresolved` shows — an over-trim
  //       (reading `notes//` as `notes`) would OPEN the folder per the kept
  //       D-36 rule and show NO banner, so this assertion alone kills the
  //       trim-twice mutant;
  //   (2) `notes` is NOT opened — in the kept D-36 contract "the folder
  //       opened" is observable as the address being rewritten with the path
  //       dropped, `onAddressChange({ workspaceId, path: undefined })` (the
  //       green D-36 test of this file). It must never fire for an address
  //       that matches no entry.
  // Deliberately NOT asserted, per the ruling: the banner wording (pinned by
  // nothing), and the presence/absence of the notes rows — after the fix the
  // trimmed `notes/` implies its parent folder `notes` ("the folder that
  // would contain it"), so the notes rows can legitimately sit under the
  // banner; pinning their absence would contradict D-5 row 13's own fix.
  // GUARD, predicted green today (spec, D-5 row 13: "Likely green today"):
  // nothing trims today, `parentDirOf('notes//')` is `notes/`, the empty
  // listing for it loads, so the banner already shows and nothing opens
  // `notes`. Observed result goes in the run-5 report as observed.
  it('only one trailing slash is trimmed — notes// shows the banner and never opens notes (T-I-52, BS-50)', async () => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
      if (wsId !== 'ws-1') return []
      const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
      return includeHidden ? all : all.filter((e) => !e.is_hidden)
    })

    const { onAddressChange } = renderAddressed({ workspaceId: 'ws-1', path: 'notes//' })

    // D-5 row 13 / BS-50: the banner shows — `notes//` is never silently
    // resolved to the existing folder `notes`.
    expect(await screen.findByTestId('library-deeplink-unresolved')).toBeInTheDocument()
    // D-5 row 13: `notes` is NOT opened — the kept D-36 open contract (the
    // address rewrite with the path dropped, pinned by the green D-36 test
    // of this file) never fires for an address that matches no entry.
    expect(onAddressChange).not.toHaveBeenCalled()
  })
})

// The T-I-53 dataset moved to module scope, structure-only: same
// declarations, same content.
type FolderAddressCase = { row: number; label: string; address: string }
const folderAddressCases: FolderAddressCase[] = [
  {
    row: 5,
    label: 'the plain path notes still opens the folder — same listing, no banner',
    address: 'notes',
  },
  {
    row: 12,
    label: 'notes/ opens the same folder as notes — same listing, no banner',
    address: 'notes/',
  },
]

describe('LibraryExplorer — addressed invalid paths (#1157 US-11) — part 6 (the plain-path guard and the 500, T-I-53/T-I-45)', () => {
  // T-I-53 (BS-41, BS-49; D-5 rows 5 and 12; FR-026; NEW in the CA answers
  // of 09:20Z 16 Dec, OPEN-9): the GUARD for the plain path. `notes` — an
  // existing folder typed WITHOUT a slash — must keep opening the folder
  // exactly as before any trim exists (D-5 row 5, BS-41), asserted TOGETHER
  // WITH row 12 in one it.each so that `notes` and `notes/` are pinned to
  // the SAME result: the same listing (the notes rows show) and no banner
  // (BS-49). If the FR-026 trim ever breaks the plain path — a trim applied
  // where the slash-less path is read too — the row-5 member dies.
  // Row 5 is predicted GREEN today (the kept D-36 rule opens the folder;
  // T-I-44 row 5 already pins it). The row-12 member shares row 12's oracle
  // with the standalone T-I-51 above and is RED today for the same reason —
  // both are kept: nothing is deleted in a RED run; the duplication is the
  // spec's own final shape (its test table holds T-I-51 AND T-I-53 with row
  // 12 in the pair). Observed result goes in the run-5 report as observed.
  it.each(folderAddressCases)('T-I-53 guard, D-5 row $row — $label (T-I-53, BS-41/BS-49)', async ({ address }) => {
    mockedFetchEntries.mockImplementation(async (wsId: string, folder?: string, includeHidden?: boolean) => {
      if (wsId !== 'ws-1') return []
      const all = !folder ? d5Root : folder === 'notes' ? d5Notes : []
      return includeHidden ? all : all.filter((e) => !e.is_hidden)
    })

    renderAddressed({ workspaceId: 'ws-1', path: address })

    // THE SAME LISTING for both addresses: the notes rows show — the folder
    // `notes` opened (D-5 row 5 / row 12; BS-49 "the listing of notes
    // shows (`plan.md`)").
    await waitFor(() => expect(screen.getByTestId('library-row-notes/plan.md')).toBeInTheDocument())
    // The folder opened — the root listing (whose row for the notes dir
    // entry is `library-row-notes`) is not the answer (D-5 row 12's
    // contrast, the same assertion the standalone T-I-51 makes).
    expect(screen.queryByTestId('library-row-notes')).not.toBeInTheDocument()
    // NO banner for either address (BS-49 And-clause; BS-41 row 5): an
    // existing folder is never claimed missing, with or without the slash.
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
  })

  // T-I-45 (BS-42): a 500 on the listing is NOT a verdict about the path.
  // The existing folder-failure rule is kept — `library-entries-error` with
  // Retry shows, and no not-found claim is made. (The in-flight half of
  // BS-42 is already pinned by 'says nothing at all while the folder listing
  // is still in flight' in LibraryExplorer.test.tsx — re-run, not re-written.)
  it('after a 500 listing the folder error shows with Retry and no not-found claim is made (T-I-45, BS-42)', async () => {
    mockedFetchEntries.mockRejectedValue(
      new ApiError(500, 'Library listing failed', { body: JSON.stringify({ error: 'internal server error' }) }),
    )

    renderAddressed({ workspaceId: 'ws-1', path: 'nope.md' })

    await waitFor(() => expect(screen.getByTestId('library-entries-error')).toBeInTheDocument())
    expect(screen.getByTestId('library-entries-error')).toHaveTextContent('Could not load this folder.')
    expect(screen.getByRole('button', { name: /retry/i })).toBeInTheDocument()
    expect(screen.queryByTestId('library-deeplink-unresolved')).not.toBeInTheDocument()
  })
})
