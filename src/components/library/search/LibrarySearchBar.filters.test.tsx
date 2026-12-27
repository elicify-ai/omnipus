// LibrarySearchBar.filters.test.tsx — #2205 Library search filters, RED.
// Spec: docs/internal/specs/library-search-2205-spec.md — test-plan rows
// T-I-14..T-I-22; state matrix 10.1/10.2; keyboard contract section 11;
// wording 15.6; decisions D-5, D-12, D-13, D-17, D-18, D-20.
//
// RED: LibrarySearchBar has no filter row today — spec 15.5 adds
// LibrarySearchFilters.tsx, the snapshot-carrying useFileSearch and the hit
// metadata row. Every test marked NEW below therefore fails at its first
// filter query against today's DOM, and the saved vitest log is the RED
// evidence. This file compiles against today's component ON PURPOSE: the
// failure must be the missing behaviour, never a missing import. Rows marked
// BASE pin behaviour that exists today and must survive the change.
//
// Oracles — every expected string below comes from the spec, never from code:
// accessible trigger names and menu clear items (section 11), the collapsed
// type label (BS-4), summary/left-out/skip/empty sentences (15.6, 10.1,
// BS-5's exact example), the range-dialog hint and error (10.2), the
// previous-results note (10.1 BS-45), hit metadata examples (T-I-17 row),
// and the two new stats-footer counts (D-7, 15.6 skip-line parts). Fixtures
// go through the generated zod schemas — the committed contract already
// carries the new fields, so a fixture here is always a payload the server
// could really send; today's bar just ignores it.
//
// Deliberate gap (recorded in the RED report, not hidden): the "Escape inside
// an open calendar closes only the calendar" leg of T-I-21 is the kit
// DatePicker's own keyboard contract (section 11 assigns it to the calendar
// itself), covered by the calendar component's own manifest checks — not
// duplicated here.

import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent, waitFor, within, cleanup } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  VaultSearchResponse as VaultSearchResponseSchema,
  KnowledgeBaseInfo as KnowledgeBaseInfoSchema,
  FileSearchResponse as FileSearchResponseSchema,
} from '@/lib/api/generated/schemas'
import { ApiError } from '@/lib/api-error'
import { LibrarySearchBar } from './LibrarySearchBar'
import type { KnowledgeGraphLoader } from '../knowledge/KnowledgeBacklinks'
import type {
  KnowledgeBaseInfo,
  VaultSearchResponse,
  VaultSearchFn,
  LoadCollectionInfoFn,
} from './useVaultSearch'
import type { FileSearchResponse, FileSearchFn, FileSearchRequest } from './useFileSearch'
import type { LoadViewResultFn } from './LibrarySearchBar'

function vaultInfo(over: Partial<KnowledgeBaseInfo> = {}): KnowledgeBaseInfo {
  const base: KnowledgeBaseInfo = {
    workspace_id: 'ws-1',
    root_path: 'vault',
    is_knowledge_base: true,
    marker: 'omnipus_vault',
    collection_id: 'kb_1',
    ...over,
  }
  return KnowledgeBaseInfoSchema.parse(base) as KnowledgeBaseInfo
}

/** A folder OUTSIDE any vault — collection detection answers
 *  is_knowledge_base:false, which is what puts the bar in files mode. */
function plainFolderInfo(over: Partial<KnowledgeBaseInfo> = {}): KnowledgeBaseInfo {
  const base: KnowledgeBaseInfo = {
    workspace_id: 'ws-1',
    root_path: '01-Areas',
    is_knowledge_base: false,
    marker: 'none',
    ...over,
  }
  return KnowledgeBaseInfoSchema.parse(base) as KnowledgeBaseInfo
}

function vaultResponse(over: Partial<VaultSearchResponse> = {}): VaultSearchResponse {
  const base: VaultSearchResponse = {
    collection_id: 'kb_1',
    complete: true,
    notes: [],
    records: [],
    views: [],
    ...over,
  }
  return VaultSearchResponseSchema.parse(base) as VaultSearchResponse
}

function filesResponse(over: Partial<FileSearchResponse> = {}): FileSearchResponse {
  const base: FileSearchResponse = {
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
    ...over,
  }
  return FileSearchResponseSchema.parse(base) as FileSearchResponse
}

function deferred<T>(): { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void } {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const WAIT = { timeout: 3000 }

interface BarHarness {
  workspaceId: string | null
  folderPath: string
  info: LoadCollectionInfoFn
}

/** Renders the real bar; `rerenderWith` moves folder/workspace/collection
 *  detection without losing the query client, so folder and vault
 *  transitions (T-I-14/T-I-19) happen inside one mounted tree. */
function renderBar(opts: {
  workspaceId?: string | null
  folderPath?: string
  info?: KnowledgeBaseInfo | LoadCollectionInfoFn
  res?: VaultSearchResponse | VaultSearchFn
  filesRes?: FileSearchResponse | FileSearchFn
  onOpenNote?: (p: string) => void
  loadViewResult?: LoadViewResultFn
  loadGraph?: KnowledgeGraphLoader
  debounceMs?: number
} = {}) {
  const searchFn: VaultSearchFn =
    typeof opts.res === 'function' ? opts.res : vi.fn().mockResolvedValue(opts.res ?? vaultResponse())
  const loadCollectionInfo: LoadCollectionInfoFn =
    typeof opts.info === 'function' ? opts.info : vi.fn().mockResolvedValue(opts.info ?? plainFolderInfo())
  const searchFilesFn: FileSearchFn =
    typeof opts.filesRes === 'function' ? opts.filesRes : vi.fn().mockResolvedValue(opts.filesRes ?? filesResponse())
  const onOpenNote = opts.onOpenNote ?? vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })

  const harness: BarHarness = {
    workspaceId: opts.workspaceId === undefined ? 'ws-1' : opts.workspaceId,
    folderPath: opts.folderPath ?? '01-Areas',
    info: loadCollectionInfo,
  }

  const ui = () => (
    <QueryClientProvider client={client}>
      <LibrarySearchBar
        workspaceId={harness.workspaceId}
        folderPath={harness.folderPath}
        onOpenNote={onOpenNote}
        debounceMs={opts.debounceMs ?? 5}
        searchFn={searchFn}
        searchFilesFn={searchFilesFn}
        loadCollectionInfo={harness.info}
        {...(opts.loadViewResult ? { loadViewResult: opts.loadViewResult } : {})}
        {...(opts.loadGraph ? { loadGraph: opts.loadGraph } : {})}
      >
        <div data-testid="file-tree">The file tree</div>
      </LibrarySearchBar>
    </QueryClientProvider>
  )

  const utils = render(ui())
  return {
    ...utils,
    searchFn,
    loadCollectionInfo,
    searchFilesFn,
    onOpenNote,
    rerenderWith(changes: Partial<BarHarness>) {
      Object.assign(harness, changes)
      utils.rerender(ui())
    },
  }
}

function type(text: string) {
  fireEvent.change(screen.getByTestId('library-search-input'), { target: { value: text } })
}

/** Sets a kit DatePicker (section 12: the range dialog hosts the kit calendar,
 *  the same control CreateTaskSlideOver.test.tsx drives): open the field,
 *  step the calendar to the date's month, click the day cell. */
async function pickDay(user: ReturnType<typeof userEvent.setup>, label: string, isoDate: string) {
  await user.click(screen.getByLabelText(label))
  const [y, m] = isoDate.split('-').map(Number)
  const now = new Date()
  const diff = (y - now.getFullYear()) * 12 + (m - 1 - now.getMonth())
  const nav = diff >= 0 ? /go to the next month/i : /go to the previous month/i
  for (let i = 0; i < Math.abs(diff); i++) fireEvent.click(screen.getByRole('button', { name: nav }))
  const btn = document.querySelector(`[data-day="${isoDate}"] button`)
  if (!btn) throw new Error(`no day button for ${isoDate}`)
  fireEvent.click(btn)
}

/** The triggers render only once folder detection settles in files mode
 *  (D-12: the row exists only in files mode; the mode is unknown while the
 *  detection request is pending), so every trigger lookup waits. */
async function setFilters(user: ReturnType<typeof userEvent.setup>, selections: {
  types?: string[]
  modified?: string
  created?: string
  size?: string
}) {
  if (selections.types) {
    await user.click(await screen.findByRole('button', { name: /^Type filter:/ }, WAIT))
    for (const name of selections.types) {
      await user.click(screen.getByRole('menuitemcheckbox', { name }))
    }
    await user.keyboard('{Escape}')
  }
  if (selections.modified) {
    await user.click(await screen.findByRole('button', { name: /^Modified filter:/ }, WAIT))
    // Section 12: the kit FilterMenu renders single-choice items as menuitem.
    await user.click(screen.getByRole('menuitem', { name: selections.modified }))
  }
  if (selections.created) {
    await user.click(await screen.findByRole('button', { name: /^Created filter:/ }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: selections.created }))
  }
  if (selections.size) {
    await user.click(await screen.findByRole('button', { name: /^Size filter:/ }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: selections.size }))
  }
}

/** The last FileSearchRequest the (vitest-mock) fetcher received. The seam's
 *  static type is a plain function; the mocks this harness injects are
 *  vi.fn()s, so the mock shape is reached through one narrow cast here. */
function lastBody(fn: unknown): FileSearchRequest {
  const calls = (fn as { mock: { calls: unknown[][] } }).mock.calls as unknown as [
    string,
    FileSearchRequest,
    AbortSignal?,
  ][]
  return calls[calls.length - 1][1]
}

// ─────────────────────────────────────────────────────────────────────────────
// T-I-14 — the filter row lives only in files mode (BS-41, D-12)
// ─────────────────────────────────────────────────────────────────────────────

describe('LibrarySearchFilters: files mode only (T-I-14, BS-41)', () => {
  it('NEW: shows the four filter triggers in a plain folder, with the unselected accessible names of section 11', async () => {
    renderBar({ info: plainFolderInfo() })
    // D-12: the row exists only in files mode, which is known once folder
    // detection answers — wait for it, then the whole row is there.
    expect(await screen.findByRole('button', { name: 'Type filter: any type' }, WAIT)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Modified filter: any time' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Created filter: any time' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Size filter: any size' })).toBeInTheDocument()
  })

  // BASE (guard): holds vacuously today — no filter row exists anywhere — and
  // becomes binding the moment the files-mode row lands: the triggers must
  // appear ONLY in files mode (BS-41, D-12).
  it('BASE (guard): shows no filter row inside a knowledge-base folder (BS-41)', () => {
    renderBar({ info: vaultInfo() })
    expect(screen.queryByRole('button', { name: /^Type filter:/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /^Modified filter:/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /^Created filter:/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /^Size filter:/ })).toBeNull()
  })

  // BASE: the no-workspace guards already hold and must survive the change.
  it('BASE: with no workspace open the bar stays disabled, shows no filter row and sends zero requests', () => {
    const { searchFilesFn } = renderBar({ workspaceId: null, info: plainFolderInfo() })
    expect(screen.getByTestId('library-search-input')).toBeDisabled()
    expect(screen.queryByRole('button', { name: /^Type filter:/ })).toBeNull()
    expect(searchFilesFn).not.toHaveBeenCalled()
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-16 — left-out, skip and empty states (BS-12, BS-25, BS-46, BS-47, D-7)
// ─────────────────────────────────────────────────────────────────────────────

describe('LibrarySearchBar: left-out, skip and empty states (T-I-16)', () => {
  it('NEW: words + filters with no hits shows the exact BS-46 sentence and a Clear filters button (10.1)', async () => {
    const user = userEvent.setup()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({ hits: [] }),
    })
    await setFilters(user, { types: ['PDFs'] })
    type('annual report')

    await waitFor(
      () => expect(screen.getByText('No results for “annual report” with these filters.')).toBeInTheDocument(),
      WAIT,
    )
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument()
  })

  it('NEW: filters alone with no hits shows the exact BS-47 sentence and a Clear filters button (10.1)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await setFilters(user, { size: 'Under 100 KB' })

    await waitFor(
      () => expect(screen.getByText('No files under “01-Areas” match these filters.')).toBeInTheDocument(),
      WAIT,
    )
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeInTheDocument()
  })

  it('NEW: Clear filters clears all four filters — with words it returns to a words-only search (10.3)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [{ path: 'a.pdf', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    })
    await setFilters(user, { types: ['PDFs'], size: 'Under 100 KB' })
    type('annual report')
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalled(), WAIT)

    await user.click(screen.getByRole('button', { name: 'Clear filters' }))

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Clear filters' })).toBeNull(), WAIT)
    expect(screen.getByRole('button', { name: 'Type filter: any type' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Size filter: any size' })).toBeInTheDocument()
    // The words-only search re-runs without any filter in the request body.
    await waitFor(() => {
      const body = lastBody(searchFilesFn)
      expect(body.file_types).toBeUndefined()
      expect(body.min_size_bytes).toBeUndefined()
      expect(body.max_size_bytes).toBeUndefined()
    }, WAIT)
  })

  it('NEW: the left-out count renders with its own test id and the exact 15.6 sentence (BS-12, D-15)', async () => {
    const user = userEvent.setup()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [{ path: 'note.md', match_kind: 'name' }],
        stats: {
          files_visited: 3,
          bytes_scanned: 30,
          files_skipped_problems: 0,
          files_pruned_ignored: 0,
          files_skipped_per_file_cap: 0,
          hits_capped_per_file: 0,
          files_without_created_date: 2,
        },
      }),
    })
    await setFilters(user, { created: 'Today' })
    type('note')

    const leftOut = await screen.findByTestId('library-search-files-no-created-date', undefined, WAIT)
    expect(leftOut).toHaveTextContent('2 files have no creation date and were left out.')
  })

  it('NEW: the stats footer names type and date-or-size rejections separately (BS-25, D-7, 15.6)', async () => {
    const user = userEvent.setup()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [{ path: 'a.md', match_kind: 'name' }],
        stats: {
          files_visited: 9,
          bytes_scanned: 90,
          files_skipped_problems: 0,
          files_pruned_ignored: 0,
          files_skipped_per_file_cap: 0,
          hits_capped_per_file: 0,
          files_filtered_type: 3,
          files_filtered_metadata: 5,
        },
      }),
    })
    await setFilters(user, { types: ['PDFs'] })
    type('a')

    const footer = await screen.findByTestId('library-search-files-stats', undefined, WAIT)
    expect(footer).toHaveTextContent('3 outside the type filter')
    expect(footer).toHaveTextContent('5 outside the date or size filters')
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-17 — FileHitRow shows size, modified and created (BS-17, BS-24, D-6)
// ─────────────────────────────────────────────────────────────────────────────

describe('FileHitRow: size, modified, created (T-I-17)', () => {
  it('NEW: a file hit shows "18 KB", a relative modified time whose title is the exact time, and "Created <date>" (BS-17, BS-24)', async () => {
    const user = userEvent.setup()
    // formatLibrarySize(18432) = "18 KB" (binary units, spec T-I-17 example);
    // 4.5 days ago renders "4d ago" for the whole day, whatever time the run
    // happens to start; the created example date is fixed and always ≥ 7 days
    // in the past, so it renders as the short absolute date ("Dec 13").
    const modifiedAt = new Date(Date.now() - 4.5 * 24 * 60 * 60 * 1000).toISOString()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [
          {
            path: 'annual-report.pdf',
            match_kind: 'name',
            size_bytes: 18432,
            modified_at: modifiedAt,
            created_at: '2026-12-13T09:00:00Z',
          },
        ],
        stats: {
          files_visited: 1,
          bytes_scanned: 18432,
          files_skipped_problems: 0,
          files_pruned_ignored: 0,
          files_skipped_per_file_cap: 0,
          hits_capped_per_file: 0,
        },
      }),
    })
    await setFilters(user, { types: ['PDFs'] })

    const row = await screen.findByTestId('file-search-name-hit', undefined, WAIT)
    expect(row).toHaveTextContent('18 KB')
    const relTime = within(row).getByText('4d ago')
    expect(relTime).toHaveAttribute('title', modifiedAt)
    const createdShortDate = new Date('2026-12-13T09:00:00Z').toLocaleDateString(undefined, {
      month: 'short',
      day: 'numeric',
    })
    expect(within(row).getByText(`Created ${createdShortDate}`)).toBeInTheDocument()
  })

  it('NEW: a directory hit under filters carries no size, no dates (D-5, D-6)', async () => {
    const user = userEvent.setup()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [{ path: 'archive', match_kind: 'name', is_dir: true }],
        stats: {
          files_visited: 1,
          bytes_scanned: 0,
          files_skipped_problems: 0,
          files_pruned_ignored: 0,
          files_skipped_per_file_cap: 0,
          hits_capped_per_file: 0,
        },
      }),
    })
    await setFilters(user, { types: ['Other'] })

    const row = await screen.findByTestId('file-search-name-hit', undefined, WAIT)
    expect(within(row).queryByText(/KB/)).toBeNull()
    expect(within(row).queryByText(/ago/)).toBeNull()
    expect(within(row).queryByText(/^Created/)).toBeNull()
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-15 — snapshot, previous results, 429 retry, folder change, vault
// transition (BS-45, D-18)
// ─────────────────────────────────────────────────────────────────────────────

describe('useFileSearch: snapshot and previous results (T-I-15, BS-45, D-18)', () => {
  it('NEW: while a newer request runs, kept results are marked "Showing previous results while searching…" and the summary still describes them (BS-45, D-18)', async () => {
    const pending = deferred<FileSearchResponse>()
    const { searchFilesFn } = renderBar({
      info: plainFolderInfo(),
      filesRes: vi.fn()
        .mockResolvedValueOnce(
          filesResponse({
            hits: [{ path: 'q3-summary.md', match_kind: 'name' }],
            stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
          }),
        )
        .mockReturnValueOnce(pending.promise),
    })

    type('q3')
    await waitFor(() => expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('q3-summary.md'), WAIT)

    type('q3 summary')
    const note = await screen.findByText('Showing previous results while searching…', undefined, WAIT)
    expect(note).toBeInTheDocument()
    // The kept results are still on screen while the newer request runs.
    expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('q3-summary.md')
    // D-18: the summary line describes the DISPLAYED response's request.
    expect(screen.getByTestId('library-search-mode')).toBeInTheDocument()

    pending.resolve(
      filesResponse({
        hits: [{ path: 'q3 summary file.md', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    )
    await waitFor(() => expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('q3 summary file.md'), WAIT)
    expect(screen.queryByText('Showing previous results while searching…')).toBeNull()
    void searchFilesFn
  })

  it('NEW: changing the FILTER while a request runs keeps the old results described by their own request until the new one lands (D-18, BS-45)', async () => {
    const user = userEvent.setup()
    const pending = deferred<FileSearchResponse>()
    const bodies: FileSearchRequest[] = []
    const searchFilesFn = vi.fn((_ws: string, body: FileSearchRequest) => {
      bodies.push(body)
      // Call 1: the filters-only request (US-6). Call 2: the typed search.
      // Call 3 — the size change to "100 MB and up" — is HELD. The size menu
      // is single-choice: one pick fires exactly one new request, so there is
      // no intermediate request between the displayed one and the held one.
      // (The seam is a promise-returning function — every branch returns one.)
      if (bodies.length >= 3) {
        return pending.promise
      }
      if (bodies.length === 1) {
        return Promise.resolve(filesResponse({ hits: [] }))
      }
      return Promise.resolve(
        filesResponse({
          hits: [{ path: 'small-report.txt', match_kind: 'name' }],
          stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
        }),
      )
    }) as unknown as FileSearchFn
    renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })

    await setFilters(user, { size: 'Under 100 KB' })
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
    type('report')
    const row = await screen.findByTestId('file-search-name-hit', undefined, WAIT)
    expect(row).toHaveTextContent('small-report.txt')
    // The summary rendered WITH these results is the display's own description
    // of their request; the assertion below holds that text EXACTLY.
    const heldSummary = screen.getByTestId('library-search-mode').textContent

    // Change the size preset while the new request is held. (The trigger's
    // accessible phrase is lowercase; the menu item's label is title-case.)
    await user.click(await screen.findByRole('button', { name: 'Size filter: under 100 KB' }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: '100 MB and up' }))
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(3), WAIT)

    // Until the replacement lands, the display still shows the old results
    // and the summary still describes THEIR request — not the pending one.
    expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('small-report.txt')
    expect(screen.getByTestId('library-search-mode').textContent).toBe(heldSummary)

    pending.resolve(
      filesResponse({
        hits: [{ path: 'big-report.bin', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    )
    await waitFor(() => expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('big-report.bin'), WAIT)
    expect(screen.getByTestId('library-search-mode').textContent).not.toBe(heldSummary)
  })

  it('NEW: a 429 retry across midnight reuses the resolved date bounds — it does not recompute them (BS-45, D-4)', async () => {
    const user = userEvent.setup()
    const searchFilesFn = vi.fn()
      .mockResolvedValueOnce(filesResponse({ hits: [] })) // call 1: filters-only Today
      .mockRejectedValueOnce(new ApiError(429, 'Too many requests')) // call 2: typed, 429
      .mockResolvedValueOnce(
        filesResponse({
          hits: [{ path: 'today.txt', match_kind: 'name' }],
          stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
        }),
      ) // call 3: the retry
    renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })

    // Freeze the clock late on day D (Date only — timers stay real, so the
    // 500 ms retry still runs on the clock).
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      const dayD = new Date()
      dayD.setHours(23, 59, 0, 0)
      vi.setSystemTime(dayD)
      const y = dayD.getFullYear()
      const m = dayD.getMonth()
      const d = dayD.getDate()

      await setFilters(user, { modified: 'Today' })
      await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
      const calls = searchFilesFn.mock.calls as unknown as [string, FileSearchRequest][]
      // Independently expected from D-4: the Today preset resolves its START
      // instant (00:00 day D) and is open-ended — it carries no upper bound.
      expect(calls[0][1].modified_after).toBe(new Date(y, m, d, 0, 0, 0, 0).toISOString())
      expect(calls[0][1].modified_before).toBeUndefined()

      type('today')
      await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(2), WAIT)

      // Cross midnight while the 500 ms retry waits, then read the retry.
      vi.setSystemTime(new Date(y, m, d + 1, 0, 0, 5, 0))
      await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(3), WAIT)
      expect(calls[2][1]).toEqual(calls[1][1])
      // Both bodies carry day D's resolved instant — not the day they were
      // SENT. A re-resolution after midnight would shift the bound to day D+1.
      expect(calls[2][1].modified_after).toBe(new Date(y, m, d, 0, 0, 0, 0).toISOString())
      expect(calls[2][1].modified_before).toBeUndefined()
    } finally {
      vi.useRealTimers()
    }
  })

  it('NEW: invalid text entered while a 429 retry is PENDING cancels the retry — no request fires, no stale results, filters kept (BS-51, D-20)', async () => {
    const user = userEvent.setup()
    const signals: (AbortSignal | undefined)[] = []
    const searchFilesFn = vi.fn((_ws: string, _body: FileSearchRequest, signal?: AbortSignal) => {
      signals.push(signal)
      if (signals.length === 2) {
        return Promise.reject(new ApiError(429, 'Too many requests'))
      }
      return Promise.resolve(filesResponse({ hits: [] }))
    }) as unknown as FileSearchFn
    renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })

    await setFilters(user, { types: ['PDFs'] })
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
    type('report')
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(2), WAIT)

    // The 429 scheduled a retry; entering invalid text must cancel it.
    type(`${'x'.repeat(1025)}`)
    expect(screen.getByTestId('library-search-query-too-long')).toHaveTextContent('Shorten it to search.')
    await new Promise((r) => setTimeout(r, 700)) // well past the 500 ms retry delay
    expect(searchFilesFn).toHaveBeenCalledTimes(2)
    expect(screen.queryByTestId('file-search-name-hit')).toBeNull()
    // The filter survives the invalid text (D-20 keeps the filters).
    expect(screen.getByRole('button', { name: 'Type filter: PDFs' })).toBeInTheDocument()
  })

  it('NEW: the 429 retry re-runs the SAME request — same words and same filters (BS-45, D-4 snapshot reuse)', async () => {
    const user = userEvent.setup()
    // US-6: a filter alone already lists files, so the filters-only request
    // is call 1 (empty hits); the typed search is call 2 and 429s; the retry
    // is call 3.
    const searchFilesFn = vi.fn().mockResolvedValueOnce(filesResponse({ hits: [] }))
    searchFilesFn.mockRejectedValueOnce(new ApiError(429, 'Too many requests'))
    searchFilesFn.mockResolvedValueOnce(
      filesResponse({
        hits: [{ path: 'report.pdf', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    )
    renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })

    await setFilters(user, { types: ['PDFs'] })
    type('report')

    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(2), WAIT)
    // The 429 keeps the bar silent (existing grace behaviour — BASE).
    expect(screen.queryByTestId('library-search-error')).toBeNull()

    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(3), WAIT)
    const first = (searchFilesFn.mock.calls as unknown as [string, FileSearchRequest][])[1][1]
    const retry = (searchFilesFn.mock.calls as unknown as [string, FileSearchRequest][])[2][1]
    expect(first.query).toBe('report')
    expect(retry).toEqual(first)
    expect(retry.query).toBe(first.query)
    expect(retry.file_types).toEqual(first.file_types)
    await waitFor(() => expect(screen.getByTestId('file-search-name-hit')).toHaveTextContent('report.pdf'), WAIT)
    expect(screen.queryByTestId('library-search-error')).toBeNull()
  })

  it('NEW: a folder change starts a new request scoped to the new folder and keeps the filters (BS-22, BS-45)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn, rerenderWith } = renderBar({
      info: plainFolderInfo(),
      folderPath: '01-Areas',
      filesRes: filesResponse({
        hits: [{ path: '01-Areas/a.pdf', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    })
    await setFilters(user, { types: ['PDFs'] })
    type('a')
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalled(), WAIT)

    rerenderWith({ folderPath: '01-Areas/Finance' })
    type('b')

    await waitFor(() => {
      const body = lastBody(searchFilesFn)
      expect(body.path).toBe('01-Areas/Finance')
      expect(body.file_types).toEqual(['pdfs'])
    }, WAIT)
  })

  it('NEW: moving into a vault folder hides the filter row and moving back out keeps the chosen filters (BS-41, D-13)', async () => {
    const user = userEvent.setup()
    const { rerenderWith } = renderBar({ info: plainFolderInfo(), folderPath: '01-Areas' })
    await setFilters(user, { types: ['PDFs'] })
    expect(screen.getByRole('button', { name: 'Type filter: PDFs' })).toBeInTheDocument()

    rerenderWith({ folderPath: 'vault', info: vi.fn().mockResolvedValue(vaultInfo()) })
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Type filter:/ })).toBeNull(), WAIT)

    rerenderWith({ folderPath: '01-Areas', info: vi.fn().mockResolvedValue(plainFolderInfo()) })
    await waitFor(
      () => expect(screen.getByRole('button', { name: 'Type filter: PDFs' })).toBeInTheDocument(),
      WAIT,
    )
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-18 — custom range dialog: draft, blank, inverted, cancel (BS-9, 10.2)
// ─────────────────────────────────────────────────────────────────────────────

describe('range dialog: draft, blank, inverted, cancel (T-I-18, BS-9, D-17)', () => {
  async function openModifiedDialog(user: ReturnType<typeof userEvent.setup>) {
    await user.click(await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))
  }

  it('NEW: both dates blank — Apply disabled with the exact hint, and no request (10.2)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await openModifiedDialog(user)

    const dialog = screen.getByRole('dialog')
    expect(screen.getByLabelText('Modified from')).toBeInTheDocument()
    expect(screen.getByLabelText('Modified to')).toBeInTheDocument()
    expect(screen.getByText('Pick a start date, an end date, or both.')).toBeInTheDocument()
    const apply = within(dialog).getByRole('button', { name: 'Apply' })
    expect(apply).toBeDisabled()
    expect(searchFilesFn).not.toHaveBeenCalled()
  })

  it('NEW: an inverted range is refused with the exact 10.2 error on the To field, and sends no request (10.2)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await openModifiedDialog(user)

    await pickDay(user, 'Modified from', '2027-12-10')
    await pickDay(user, 'Modified to', '2027-12-05')
    await user.click(screen.getByRole('button', { name: 'Apply' }))

    const error = screen.getByText('The start date must be on or before the end date.')
    const toField = screen.getByLabelText('Modified to')
    expect(toField).toHaveAttribute('aria-invalid', 'true')
    expect(toField.getAttribute('aria-describedby')).not.toBeNull()
    expect(error).toBeInTheDocument()
    expect(searchFilesFn).not.toHaveBeenCalled()
  })

  it('NEW: Cancel, Close and Escape each discard the draft, keep the applied range and send no request (10.2, D-17)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await openModifiedDialog(user)

    // A valid draft is typed but never applied.
    await pickDay(user, 'Modified from', '2027-12-01')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))

    // Reopened: the draft is gone; the applied range is still "any time".
    await openModifiedDialog(user)
    expect(screen.getByLabelText('Modified from')).toHaveTextContent('Pick a date')
    // The modal Dialog hides the background from the accessibility tree, so
    // the trigger is only reachable with hidden.
    expect(screen.getByRole('button', { name: 'Modified filter: any time', hidden: true })).toBeInTheDocument()

    // Close (X) discards the same way.
    await user.click(screen.getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).toBeNull()

    // Escape closes without a request too.
    await openModifiedDialog(user)
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT)
    expect(screen.getByRole('button', { name: 'Modified filter: any time' })).toBeInTheDocument()
    expect(searchFilesFn).not.toHaveBeenCalled()
  })

  it('NEW: Apply applies the draft — the trigger names the applied range and the request carries its instants (10.2, D-1)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await openModifiedDialog(user)

    await pickDay(user, 'Modified from', '2027-12-01')
    await pickDay(user, 'Modified to', '2027-12-05')
    await user.click(screen.getByRole('button', { name: 'Apply' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT)
    const fromMedium = new Date(2027, 11, 1).toLocaleDateString(undefined, { dateStyle: 'medium' })
    const toMedium = new Date(2027, 11, 5).toLocaleDateString(undefined, { dateStyle: 'medium' })
    expect(
      screen.getByRole('button', { name: `Modified filter: modified from ${fromMedium} to ${toMedium}` }),
    ).toBeInTheDocument()
    await waitFor(() => {
      const body = lastBody(searchFilesFn)
      expect(body.modified_after).toBeDefined()
      expect(body.modified_before).toBeDefined()
    }, WAIT)
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-19 — filters persist and reset (BS-22, BS-23, D-13)
// ─────────────────────────────────────────────────────────────────────────────

describe('filters persist and reset (T-I-19, BS-22, BS-23, D-13)', () => {
  it('NEW: filters survive typing more words, clearing words, a folder move and opening a hit preview (BS-22)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn, rerenderWith, onOpenNote } = renderBar({
      info: plainFolderInfo(),
      folderPath: '01-Areas',
      filesRes: filesResponse({
        hits: [{ path: '01-Areas/book.xlsx', match_kind: 'name' }],
        stats: { files_visited: 1, bytes_scanned: 10, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    })
    await setFilters(user, { types: ['Spreadsheets'] })

    type('book')
    await waitFor(() => expect(screen.getByTestId('file-search-name-hit')).toBeInTheDocument(), WAIT)
    type('book 2027 numbers')
    fireEvent.change(screen.getByTestId('library-search-input'), { target: { value: '' } })
    rerenderWith({ folderPath: '01-Areas/Finance' })

    await waitFor(
      () => expect(screen.getByRole('button', { name: 'Type filter: Spreadsheets' })).toBeInTheDocument(),
      WAIT,
    )
    // Opening a hit's preview must not disturb the filter either.
    await user.click(screen.getByTestId('file-search-name-hit'))
    expect(onOpenNote).toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Type filter: Spreadsheets' })).toBeInTheDocument()
    void searchFilesFn
  })

  it('NEW: closing and reopening the Library panel resets every filter to its "any" state (BS-23, D-13)', async () => {
    const user = userEvent.setup()
    const first = renderBar({ info: plainFolderInfo() })
    await setFilters(user, { types: ['PDFs'], modified: 'Last 7 days', size: 'Under 100 KB' })

    first.unmount()
    renderBar({ info: plainFolderInfo() })

    expect(await screen.findByRole('button', { name: 'Type filter: any type' }, WAIT)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Modified filter: any time' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Size filter: any size' })).toBeInTheDocument()
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-20 — a 400 keeps the filters; the collapsed type label (BS-26, BS-4)
// ─────────────────────────────────────────────────────────────────────────────

describe('400 keeps filters; collapsed type label (T-I-20, BS-26, BS-4)', () => {
  it('NEW: choosing two types reads "PDFs +1" closed, with both checked in the menu (BS-4)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await setFilters(user, { types: ['PDFs', 'Images'] })

    expect(screen.getByRole('button', { name: 'Type filter: PDFs, Images' })).toHaveTextContent('PDFs +1')
    await user.click(screen.getByRole('button', { name: 'Type filter: PDFs, Images' }))
    expect(screen.getByRole('menuitemcheckbox', { name: 'PDFs' })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByRole('menuitemcheckbox', { name: 'Images' })).toHaveAttribute('aria-checked', 'true')
  })

  it('NEW: a 400 second failure shows the server message in the error banner and keeps the filters (BS-26, 10.1)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({
      info: plainFolderInfo(),
      filesRes: vi.fn().mockRejectedValue(new ApiError(400, 'file_types must not repeat a type: pdfs')),
    })
    await setFilters(user, { types: ['PDFs'] })
    type('report')

    const banner = await screen.findByTestId('library-search-error', undefined, WAIT)
    expect(banner).toHaveTextContent('file_types must not repeat a type: pdfs')
    // The filters are unchanged — the person fixes the cause, not the choice.
    expect(screen.getByRole('button', { name: 'Type filter: PDFs' })).toBeInTheDocument()
    void searchFilesFn
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-21 — keyboard-only journey (section 11, D-17)
// ─────────────────────────────────────────────────────────────────────────────

describe('keyboard-only journey (T-I-21, section 11)', () => {
  it('NEW: opening the Modified menu by keyboard, choosing Custom range… lands focus on the "Modified from" field (section 11)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })

    const trigger = await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT)
    await user.tab()
    expect(document.activeElement).not.toBe(null)
    trigger.focus()
    await user.keyboard('{Enter}')
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{ArrowDown}')
    await user.keyboard('{Enter}')

    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument(), WAIT)
    expect(document.activeElement).toBe(screen.getByLabelText('Modified from'))
  })

  it('NEW: the Tab loop runs from → to → Cancel → (disabled Apply skipped) → Close → from; Escape returns focus to the trigger (section 11, D-17)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    const trigger = await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT)
    await user.click(trigger)
    await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))
    await waitFor(() => expect(screen.getByRole('dialog')).toBeInTheDocument(), WAIT)

    const from = screen.getByLabelText('Modified from')
    expect(document.activeElement).toBe(from)
    await user.tab()
    expect(document.activeElement).toBe(screen.getByLabelText('Modified to'))
    await user.tab()
    expect(document.activeElement).toBe(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }))
    await user.tab()
    // Apply is disabled (blank draft) — the loop skips it.
    expect(document.activeElement).toBe(within(screen.getByRole('dialog')).getByRole('button', { name: 'Close' }))
    await user.tab()
    expect(document.activeElement).toBe(from)

    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull(), WAIT)
    expect(document.activeElement).toBe(trigger)
  })

  it('NEW: Escape inside the open calendar closes only the calendar — the dialog survives; a second Escape closes the dialog and refocuses the trigger (section 11, D-17)', async () => {
    const user = userEvent.setup()
    // Run the nested contract twice: once over an INVALID draft (calendar
    // opened with nothing picked) and once over a VALID one (both days
    // picked, Apply enabled) — the layering must not depend on draft state.
    // (The kit calendar popover is itself role="dialog" — "…options" — so the
    // two layers are queried apart: popover by accessible name, the range
    // dialog by its test id.)
    for (const withDraft of [false, true]) {
      renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
      const trigger = await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT)
      await user.click(trigger)
      await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))
      await waitFor(() => expect(screen.getByTestId('library-search-range-dialog')).toBeInTheDocument(), WAIT)

      if (withDraft) {
        await pickDay(user, 'Modified from', '2027-03-05')
        await pickDay(user, 'Modified to', '2027-03-09')
        expect(within(screen.getByTestId('library-search-range-dialog')).getByRole('button', { name: 'Apply' })).toBeEnabled()
        // Drain: a just-closed calendar popover dismisses asynchronously and
        // its close refocuses its own trigger — pressing Enter before the
        // layer is gone would land on the WRONG trigger. Wait until no
        // calendar popover is in the DOM, then drive the keyboard step.
        await waitFor(() => expect(document.querySelector('[aria-label$=" options"]')).toBeNull(), WAIT)
      }

      // Open the "Modified from" calendar by keyboard (section 11: the
      // focused field trigger opens its calendar).
      screen.getByLabelText('Modified from').focus()
      expect(document.activeElement).toHaveAttribute('aria-label', 'Modified from')
      await user.keyboard('{Enter}')
      expect(screen.getByRole('dialog', { name: 'Modified from options' })).toBeInTheDocument()

      await user.keyboard('{Escape}')
      // The calendar closed; the range dialog stays open (D-17: one Escape
      // closes one layer).
      expect(screen.queryByRole('dialog', { name: 'Modified from options' })).toBeNull()
      expect(screen.getByTestId('library-search-range-dialog')).toBeInTheDocument()
      if (withDraft) {
        expect(within(screen.getByTestId('library-search-range-dialog')).getByRole('button', { name: 'Apply' })).toBeEnabled()
      }

      await user.keyboard('{Escape}')
      await waitFor(() => expect(screen.queryByTestId('library-search-range-dialog')).toBeNull(), WAIT)
      // Focus returned to the Modified filter trigger itself (queried fresh —
      // the trigger node may have been replaced by the close re-render).
      const modifiedTrigger = within(screen.getByTestId('library-search-filter-modified')).getByRole('button')
      expect(document.activeElement).toBe(modifiedTrigger)
      cleanup()
    }
  })

  it('NEW: with a valid draft the Tab loop includes the ENABLED Apply — from → to → Cancel → Apply → Close → from (section 11, D-17)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await user.click(await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))
    await waitFor(() => expect(screen.getByTestId('library-search-range-dialog')).toBeInTheDocument(), WAIT)

    await pickDay(user, 'Modified from', '2027-03-05')
    await pickDay(user, 'Modified to', '2027-03-09')
    // Drain the just-closed calendar popover before the focus walk — a
    // dismissing popover layer steals focus back to its own trigger.
    await waitFor(() => expect(document.querySelector('[aria-label$=" options"]')).toBeNull(), WAIT)
    const dialog = screen.getByTestId('library-search-range-dialog')
    expect(within(dialog).getByRole('button', { name: 'Apply' })).toBeEnabled()

    // Focus assertions are semantic (the focused element's own attribute or
    // text): picking days re-renders the dialog and replaces trigger nodes,
    // so a node-identity comparison would compare a stale node.
    screen.getByLabelText('Modified from').focus()
    expect(document.activeElement).toHaveAttribute('aria-label', 'Modified from')
    await user.tab()
    expect(document.activeElement).toHaveAttribute('aria-label', 'Modified to')
    await user.tab()
    expect(document.activeElement).toHaveTextContent('Cancel')
    await user.tab()
    expect(document.activeElement).toHaveTextContent('Apply')
    expect(document.activeElement).toBeEnabled()
    await user.tab()
    expect(document.activeElement).toHaveTextContent('Close')
    await user.tab()
    expect(document.activeElement).toHaveAttribute('aria-label', 'Modified from')
  })

  it('NEW: Apply, Cancel and Close each return focus to the invoking trigger (section 11, D-17)', async () => {
    const user = userEvent.setup()
    const exits: { button: string; validDraft: boolean }[] = [
      { button: 'Apply', validDraft: true },
      { button: 'Cancel', validDraft: false },
      { button: 'Close', validDraft: false },
    ]
    for (const exit of exits) {
      renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
      const trigger = await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT)
      await user.click(trigger)
      await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))
      await waitFor(() => expect(screen.getByTestId('library-search-range-dialog')).toBeInTheDocument(), WAIT)

      if (exit.validDraft) {
        await pickDay(user, 'Modified from', '2027-06-01')
        await pickDay(user, 'Modified to', '2027-06-30')
      }
      await user.click(within(screen.getByTestId('library-search-range-dialog')).getByRole('button', { name: exit.button }))
      await waitFor(() => expect(screen.queryByTestId('library-search-range-dialog')).toBeNull(), WAIT)
      // Focus returned to the Modified filter trigger itself. Asserted on the
      // stable filter wrapper — Apply legitimately renames the trigger
      // ("…: custom range"), so the volatile accessible label is not the
      // anchor here.
      const modifiedTrigger = within(screen.getByTestId('library-search-filter-modified')).getByRole('button')
      expect(document.activeElement).toBe(modifiedTrigger)
      cleanup()
    }
  })

  it('NEW: an inverted draft marks the To field through the kit Field contract (aria-invalid + described-by alert) (section 11)', async () => {
    const user = userEvent.setup()
    renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await user.click(await screen.findByRole('button', { name: 'Modified filter: any time' }, WAIT))
    await user.click(screen.getByRole('menuitem', { name: /Custom range/ }))

    await pickDay(user, 'Modified from', '2027-12-10')
    await pickDay(user, 'Modified to', '2027-12-05')
    await user.click(screen.getByRole('button', { name: 'Apply' }))

    const toField = screen.getByLabelText('Modified to')
    expect(toField).toHaveAttribute('aria-invalid', 'true')
    const describedBy = toField.getAttribute('aria-describedby')
    expect(describedBy).not.toBeNull()
    expect(document.getElementById(describedBy as string)).toHaveTextContent(
      'The start date must be on or before the end date.',
    )
  })

  it('NEW: a completed filtered search announces once, politely (section 11 announcements)', async () => {
    const user = userEvent.setup()
    renderBar({
      info: plainFolderInfo(),
      filesRes: filesResponse({
        hits: [
          { path: 'a.pdf', match_kind: 'name' },
          { path: 'b.pdf', match_kind: 'name' },
        ],
        stats: { files_visited: 2, bytes_scanned: 20, files_skipped_problems: 0, files_pruned_ignored: 0, files_skipped_per_file_cap: 0, hits_capped_per_file: 0 },
      }),
    })
    await setFilters(user, { types: ['PDFs'] })
    type('report')

    await waitFor(() => {
      const statuses = screen.getAllByRole('status').filter((el) => /2 results/.test(el.textContent ?? ''))
      // Announced ONCE — a duplicate status element would double-speak (section 11).
      expect(statuses).toHaveLength(1)
      // role="status" is the implicitly polite live region.
      expect(statuses[0]).toHaveAttribute('role', 'status')
    }, WAIT)
  })
})

// ─────────────────────────────────────────────────────────────────────────────
// T-I-22 — search activation (BS-27, BS-28, BS-51, D-20)
// ─────────────────────────────────────────────────────────────────────────────

describe('search activation (T-I-22, BS-27, BS-28, BS-51, D-20)', () => {
  it('BASE: an empty box with no filter sends no request and shows the folder listing (BS-28)', () => {
    const { searchFilesFn } = renderBar({ info: plainFolderInfo() })
    expect(screen.getByTestId('file-tree')).toBeInTheDocument()
    expect(searchFilesFn).not.toHaveBeenCalled()
  })

  it('BASE: a query in flight shows the existing polite "Searching…" status (10.1)', async () => {
    // Pin the spec's moment — the request IS in flight — by waiting until the
    // fetcher has been invoked with a never-settling response. (Asserting on
    // the bare busy element races the bar's own collection re-detection,
    // which briefly suppresses files mode between typing and the fetch
    // starting; the spec row is about the in-flight request, not that gap.)
    const pending = deferred<FileSearchResponse>()
    const searchFilesFn = vi.fn().mockReturnValueOnce(pending.promise) as unknown as FileSearchFn
    renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })
    type('report')
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
    expect(screen.getByTestId('library-search-busy')).toHaveTextContent('Searching…')
  })

  it('NEW: an empty box WITH a filter searches — the request carries empty words and the filter (BS-27, US-6)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await setFilters(user, { types: ['PDFs'] })

    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
    const body = lastBody(searchFilesFn)
    expect(body.query).toBe('')
    expect(body.file_types).toEqual(['pdfs'])
  })

  it('NEW: 1,024 characters with a filter is valid and searches (BS-51, D-20 boundary)', async () => {
    const user = userEvent.setup()
    const { searchFilesFn } = renderBar({ info: plainFolderInfo(), filesRes: filesResponse({ hits: [] }) })
    await setFilters(user, { types: ['PDFs'] })
    type('a'.repeat(1024))

    // US-6: the filters-only request is call 1; the typed search is call 2.
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(2), WAIT)
    expect(lastBody(searchFilesFn).query).toHaveLength(1024)
    expect(screen.queryByTestId('library-search-query-too-long')).toBeNull()
  })

  it('NEW: 1,025 characters sends nothing even with a filter, cancels a pending request and its retry, and keeps the filters (BS-51, D-20)', async () => {
    const user = userEvent.setup()
    const pending = deferred<FileSearchResponse>()
    const signals: (AbortSignal | undefined)[] = []
    const searchFilesFn = vi.fn((_ws: string, _body: FileSearchRequest, signal?: AbortSignal) => {
      signals.push(signal)
      return pending.promise
    }) as unknown as FileSearchFn
    const { rerender } = renderBar({ info: plainFolderInfo(), filesRes: searchFilesFn })

    await setFilters(user, { types: ['PDFs'] })
    // US-6: the filters-only request is call 1 (signals[0]); the typed search
    // is call 2 (signals[1]).
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(1), WAIT)
    type('report')
    await waitFor(() => expect(searchFilesFn).toHaveBeenCalledTimes(2), WAIT)
    expect(lastBody(searchFilesFn).query).toBe('report')
    expect(signals[1]).toBeDefined()

    type(`${'a'.repeat(1025)}`)
    expect(screen.getByTestId('library-search-query-too-long')).toHaveTextContent('Shorten it to search.')
    await waitFor(() => expect(signals[1]?.aborted).toBe(true), WAIT)
    // Nothing new goes out while the text stays invalid.
    await new Promise((r) => setTimeout(r, 50))
    expect(searchFilesFn).toHaveBeenCalledTimes(2)
    // The filter survives the invalid text (D-20 keeps the filters).
    expect(screen.getByRole('button', { name: 'Type filter: PDFs' })).toBeInTheDocument()
    void rerender
  })
})
