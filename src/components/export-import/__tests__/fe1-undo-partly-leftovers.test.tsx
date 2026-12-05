// DEVELOPER TESTS / DEVELOPER EVIDENCE ONLY (FE1, #1094; lead 4 Dec 2026: FE1's
// tests stay developer evidence). RED first for the Undo screens under CA
// rulings 77, 78 and 80 on contract 2d500c2fb.
//
// Oracles:
// - Ruling 77 and B8R-27 (spec-b8:245, "never hides an incomplete outcome"):
//   GET state partly_undone is shown as partly undone, with no Undo and no
//   Check again (B8R-22: Undo only while committed).
// - Ruling 78: leftovers on the Undo answer and on import_rolled_back hold
//   unverified_addition:<ref>/<path> and unverified_item:<ref>; each file is
//   shown by name (CA 15 L-O).
// - Ruling 80: at most 50 entries plus leftover_count ("and N more"); the
//   entry splits at the first "/" after the code prefix; the person sees the
//   path and the item's name looked up by ref in the same answer's rows, the
//   ref only when no row names it; the Undo warnings (ruling 70) are shown.
// - Words: FE1 DRAFT texts in undoLeftovers.ts::UNDO_PARTLY_TEXT, awaiting the
//   voice check (lead 4 Dec 22:5xZ); the tests read the constants, so a wording
//   change touches the constants only.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'

const { mockUndo, mockGet, mockFetchAgent } = vi.hoisted(() => ({
  mockUndo: vi.fn(),
  mockGet: vi.fn(),
  mockFetchAgent: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  undoPackageImport: mockUndo,
  getPackageImport: mockGet,
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent: mockFetchAgent,
  invalidateAfterAgentCreate: vi.fn(),
}))

import { ImportResultWithUndo, UNDO_READBACK_TEXT } from '../ImportResultUndo'
import { ImportApplyReadback, APPLY_READBACK_TEXT } from '../ImportApplyReadback'
import { ImportUndoneResult, ImportUndoOutcome } from '../ImportResultStep'
import { UNDO_PARTLY_TEXT as T, leftoverSentences, parseLeftover } from '../undoLeftovers'
import type { PackageImportResult, PackageImportUndoResult } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

const UNTIL = new Date(Date.now() + 7 * 24 * 3600_000).toISOString()

function row(ref: string, name: string, action: PackageItemRow['action']): PackageItemRow {
  const [kind, id] = ref.split(':')
  return { ref, kind: kind as string, kind_label: kind as string, source_id: id as string, name, action }
}

function wrap(c: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return <QueryClientProvider client={client}>{c}</QueryClientProvider>
}

beforeEach(() => {
  mockUndo.mockReset()
  mockGet.mockReset()
  mockFetchAgent.mockReset()
  mockFetchAgent.mockReturnValue(new Promise(() => {}))
})

describe('parseLeftover splits at the first "/" after the code prefix (ruling 80)', () => {
  it('unverified_addition: ref, then the relative path with its own "/"', () => {
    expect(parseLeftover('unverified_addition:workspace:research/notes/2026/a.md')).toEqual({
      code: 'unverified_addition',
      ref: 'workspace:research',
      path: 'notes/2026/a.md',
    })
  })
  it('unverified_item: the ref only', () => {
    expect(parseLeftover('unverified_item:agent:w')).toEqual({ code: 'unverified_item', ref: 'agent:w' })
  })
  it('any other entry is kept whole as other', () => {
    expect(parseLeftover('team_entry')).toEqual({ code: 'other', entry: 'team_entry' })
    expect(parseLeftover('connector_key:github/TOKEN')).toEqual({ code: 'other', entry: 'connector_key:github/TOKEN' })
  })
})

describe('leftoverSentences names files and items, never the raw ref when a row names it', () => {
  const rows = [
    { ref: 'workspace:research', name: 'Research' },
    { ref: 'agent:w', name: 'Writer' },
  ]
  it('one file: the singular sentence with "<path> in <item name>"', () => {
    expect(leftoverSentences(['unverified_addition:workspace:research/a.md'], 1, rows)).toEqual([
      T.filesOne(T.fileIn('a.md', 'Research')),
    ])
  })
  it('two files and one item: files first, then items, in the answer order', () => {
    const got = leftoverSentences(
      ['unverified_addition:workspace:research/a.md', 'unverified_item:agent:w', 'unverified_addition:workspace:research/b/c.md'],
      3,
      rows,
    )
    expect(got).toEqual([T.filesMany(`${T.fileIn('a.md', 'Research')}, ${T.fileIn('b/c.md', 'Research')}`), T.itemsOne('Writer')])
  })
  it('two items: the plural sentence', () => {
    expect(leftoverSentences(['unverified_item:agent:w', 'unverified_item:workspace:research'], 2, rows)).toEqual([
      T.itemsMany('Writer, Research'),
    ])
  })
  it('no row names the ref: the ref is shown (fallback only)', () => {
    expect(leftoverSentences(['unverified_item:skill:pdf'], 1, rows)).toEqual([T.itemsOne('skill:pdf')])
  })
  it('leftover_count above the list: the "more" line with the difference', () => {
    const fifty = Array.from({ length: 50 }, (_, i) => `unverified_addition:workspace:research/f${i}.md`)
    const got = leftoverSentences(fifty, 53, rows)
    expect(got).toHaveLength(2)
    expect(got[1]).toBe(T.more(3))
    expect(T.more(1)).toBe('1 more was kept and is not listed here.')
  })
  it('nothing, or only other entries: no sentence', () => {
    expect(leftoverSentences(undefined, undefined, rows)).toEqual([])
    expect(leftoverSentences(['team_entry'], 1, rows)).toEqual([])
  })
})

describe('the Undo answer shows leftovers and warnings (ImportUndoOutcome)', () => {
  function outcome(extra: Partial<PackageImportUndoResult>): PackageImportUndoResult {
    return {
      staging_id: 'S1',
      removed_items: [row('workspace:research', 'Research', 'removed')],
      kept_items: [],
      ...extra,
    }
  }
  it('names each kept file by path and item name, from the same answer', () => {
    render(
      <ImportUndoOutcome
        result={outcome({ leftovers: ['unverified_addition:workspace:research/notes/a.md'], leftover_count: 1 })}
        onStartOver={vi.fn()}
      />,
    )
    expect(screen.getByText(T.filesOne(T.fileIn('notes/a.md', 'Research')))).toBeInTheDocument()
  })
  it('shows "N more" when leftover_count is larger than the list', () => {
    const fifty = Array.from({ length: 50 }, (_, i) => `unverified_addition:workspace:research/f${i}.md`)
    render(<ImportUndoOutcome result={outcome({ leftovers: fifty, leftover_count: 60 })} onStartOver={vi.fn()} />)
    expect(screen.getByText(T.more(10))).toBeInTheDocument()
  })
  it('shows the Undo warnings with the server text (ruling 70, audit_off)', () => {
    render(
      <ImportUndoOutcome
        result={outcome({ warnings: [{ code: 'audit_off', message: 'Audit logging is off, so this undo was not written to the audit log.' }] })}
        onStartOver={vi.fn()}
      />,
    )
    expect(screen.getByText('Audit logging is off, so this undo was not written to the audit log.')).toBeInTheDocument()
  })
})

describe('import_rolled_back on apply shows its leftovers (ImportUndoneResult)', () => {
  it('names the kept item; the ref is the fallback (no item rows in the details)', () => {
    render(<ImportUndoneResult removed={[]} leftovers={['unverified_item:agent:w']} leftoverCount={1} onStartOver={vi.fn()} />)
    expect(screen.getByText(T.itemsOne('agent:w'))).toBeInTheDocument()
  })
})

describe('GET partly_undone is shown, never hidden (ruling 77, B8R-27, B8R-22)', () => {
  function result(): PackageImportResult {
    return {
      mode: 'replace',
      created: [],
      warnings: [],
      needs_secrets: [],
      activation: 'active',
      undo_until: UNTIL,
      items: [row('agent:w', 'Writer', 'replace')],
    }
  }

  it('after a lost Undo answer: the partly-undone notice, no Undo, no Check again; the tab record is cleared once', async () => {
    const onUndone = vi.fn()
    mockUndo.mockRejectedValue(new TypeError('Failed to fetch'))
    mockGet.mockResolvedValue({ state: 'partly_undone' })
    render(
      wrap(
        <ImportResultWithUndo
          result={result()}
          stagingId="S1"
          workspaceName="Main workspace"
          onOpenTeam={vi.fn()}
          onImportAnother={vi.fn()}
          onOpenChat={vi.fn()}
          onStartOver={vi.fn()}
          onUndone={onUndone}
        />,
      ),
    )
    fireEvent.click(screen.getByRole('button', { name: 'Undo this import' }))
    fireEvent.click(screen.getByRole('button', { name: 'Undo 1 item' }))
    expect(await screen.findByText(T.partlyUndone)).toBeInTheDocument()
    expect(mockUndo).toHaveBeenCalledTimes(1)
    expect(screen.queryByText(UNDO_READBACK_TEXT.lost)).toBeNull()
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
    expect(screen.queryByRole('button', { name: UNDO_READBACK_TEXT.checkAgain })).toBeNull()
    expect(onUndone).toHaveBeenCalledTimes(1)
  })

  it('after a lost Import answer: the partly-undone notice with Start over, no Check again', async () => {
    mockGet.mockResolvedValue({ state: 'partly_undone' })
    render(wrap(<ImportApplyReadback stagingId="S1" places={[]} onResult={vi.fn()} onStartOver={vi.fn()} />))
    expect(await screen.findByText(T.partlyUndone)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start over' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('button', { name: APPLY_READBACK_TEXT.checkAgain })).toBeNull())
  })
})
