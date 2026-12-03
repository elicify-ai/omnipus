// Preview and Result item rows, and the Undo result (FE1, epic #1094 landing 1,
// lead task 3).
//
// Oracles (final snapshots r-fix5):
// - base Part 3 and 2.2: every kind is in `items` (preview and result); the
//   screens show them with ItemRows, grouped by kind_label, with the Part 3
//   action words; a warning with a ref goes under its row, one without a ref is
//   bundle-wide (GB-12). An answer without `items` (an older build) keeps the
//   landed agents-only form.
// - spec-b8 screen text: "Undo this import" · "You can undo this import until
//   {date}." · "This takes back the {n} items this import added or changed.
//   Items you changed since are kept." · "{k} items were put back. {j} items were
//   kept because they changed after the import or hold something that did:
//   {items}."
// - B8R-27: Undo is shown only while it is offered (undo_until not passed);
//   the outcome is shown with the kept items listed and is never hidden; focus
//   goes to the outcome heading.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'

const { mockFetchAgent, mockInvalidate } = vi.hoisted(() => ({
  mockFetchAgent: vi.fn(),
  mockInvalidate: vi.fn(),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent: mockFetchAgent,
  invalidateAfterAgentCreate: mockInvalidate,
}))

import { ImportPreviewStep } from '../ImportPreviewStep'
import { ImportResultStep, ImportUndoOutcome } from '../ImportResultStep'
import { undoConfirmText, undoOutcomeText, undoUntilText, ITEM_ROWS_TEXT } from '../itemRowsText'
import {
  PackageImportPreviewSchema,
  PackageImportResultSchema,
  type PackageImportPreview,
  type PackageImportResult,
  type PackageImportUndoResult,
} from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

beforeEach(() => {
  mockFetchAgent.mockReset()
  mockFetchAgent.mockReturnValue(new Promise(() => {}))
  mockInvalidate.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

function wrap(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

function row(overrides: Partial<PackageItemRow> & Pick<PackageItemRow, 'ref' | 'name' | 'action'>): PackageItemRow {
  const [kind, id] = overrides.ref.split(':')
  return {
    kind: kind ?? 'agent',
    kind_label: kind === 'skill' ? 'Skills' : kind === 'connector' ? 'MCP servers' : 'Agents',
    source_id: id ?? overrides.ref,
    ...overrides,
  }
}

function preview(overrides: Partial<PackageImportPreview> = {}): PackageImportPreview {
  const p: PackageImportPreview = {
    staging_id: 'S1',
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg',
      format_version: 1,
      scope: 'custom',
      elements: [{ type: 'agent', schema: 1, source_id: 'a-writer', name: 'Writer', files: ['agent.json'] }],
      counts: {},
      files: {},
      source_build: 'v0.1.1',
      created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false,
      needs_secrets: [],
    },
    will_add: [{ type: 'agent', source_id: 'a-writer', source_name: 'Writer', proposed_name: 'Writer', renamed: false }],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    ...overrides,
  } as PackageImportPreview
  PackageImportPreviewSchema.parse(p)
  return p
}

function result(overrides: Partial<PackageImportResult> = {}): PackageImportResult {
  const r: PackageImportResult = {
    mode: 'replace',
    created: [],
    warnings: [],
    needs_secrets: [],
    activation: 'active',
    ...overrides,
  } as PackageImportResult
  PackageImportResultSchema.parse(r)
  return r
}

const ITEMS: PackageItemRow[] = [
  row({ ref: 'agent:a-writer', name: 'Writer', action: 'replace', target_name: 'Writer', agent_kind: 'main' }),
  row({ ref: 'skill:pdf', name: 'summarise-pdf', action: 'add', renamed: true, proposed_name: 'summarise-pdf (imported)' }),
  row({ ref: 'connector:gh', name: 'github-tools', action: 'replace', target_name: 'github-tools', secret_names: ['GITHUB_TOKEN'] }),
]

describe('Preview with items (base Part 3, 2.2)', () => {
  it('shows every kind grouped by kind_label with the planned action words', () => {
    render(wrap(<ImportPreviewStep preview={preview({ items: ITEMS })} onCancel={vi.fn()} onContinue={vi.fn()} />))
    for (const label of ['Agents', 'Skills', 'MCP servers']) {
      expect(screen.getByRole('heading', { name: label })).toBeInTheDocument()
    }
    expect(screen.getByText('Will replace Writer')).toBeInTheDocument()
    expect(screen.getByText('Will be added as summarise-pdf (imported)')).toBeInTheDocument()
    expect(screen.getByText('Will replace github-tools')).toBeInTheDocument()
    expect(screen.getByText('Enter again after import: GITHUB_TOKEN')).toBeInTheDocument()
    // The agents-only list is not shown twice next to the item rows.
    expect(screen.queryByRole('heading', { name: 'Will be added' })).toBeNull()
  })

  it('puts a warning with a ref under its row and one without a ref in the bundle-wide group', () => {
    const warnings = [
      { code: 'skill_dropped', ref: 'agent:a-writer', message: 'A skill of Writer is left out.' },
      { code: 'field_not_carried', message: 'Some settings do not travel.' },
    ]
    render(wrap(<ImportPreviewStep preview={preview({ items: ITEMS, warnings })} onCancel={vi.fn()} onContinue={vi.fn()} />))
    const writerRow = screen.getByText('Will replace Writer').closest('li') as HTMLElement
    expect(within(writerRow).getByText('A skill of Writer is left out.')).toBeInTheDocument()
    const bundle = screen.getByRole('heading', { name: ITEM_ROWS_TEXT.bundleWide }).parentElement as HTMLElement
    expect(within(bundle).getByText('Some settings do not travel.')).toBeInTheDocument()
    expect(within(bundle).queryByText('A skill of Writer is left out.')).toBeNull()
  })

  it('lists skipped elements in Skipped', () => {
    const skipped_elements = [{ type: 'gizmo', source_id: 'g1', name: 'Gizmo', ref: 'gizmo:g1' }]
    render(wrap(<ImportPreviewStep preview={preview({ items: ITEMS, skipped_elements })} onCancel={vi.fn()} onContinue={vi.fn()} />))
    const group = screen.getByRole('heading', { name: ITEM_ROWS_TEXT.skipped }).parentElement as HTMLElement
    expect(within(group).getByText('Gizmo')).toBeInTheDocument()
  })

  it('an answer without items keeps the landed agents-only form', () => {
    render(wrap(<ImportPreviewStep preview={preview()} onCancel={vi.fn()} onContinue={vi.fn()} />))
    expect(screen.getByRole('heading', { name: 'Will be added' })).toBeInTheDocument()
    expect(screen.getByText('Writer')).toBeInTheDocument()
  })

  it('Continue and Cancel still answer with items shown', () => {
    const onContinue = vi.fn()
    const onCancel = vi.fn()
    render(wrap(<ImportPreviewStep preview={preview({ items: ITEMS })} onCancel={onCancel} onContinue={onContinue} />))
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(onContinue).toHaveBeenCalledTimes(1)
    expect(onCancel).toHaveBeenCalledTimes(1)
  })
})

const DONE_ITEMS: PackageItemRow[] = [
  row({ ref: 'agent:a-writer', name: 'Writer', action: 'replace', target_name: 'Writer' }),
  row({ ref: 'skill:pdf', name: 'summarise-pdf', action: 'add', renamed: true, proposed_name: 'summarise-pdf (imported)', final_name: 'summarise-pdf (imported 2)' }),
]

function renderResult(r: PackageImportResult, onUndo?: () => void) {
  return render(
    wrap(
      <ImportResultStep
        result={r}
        workspaceName="Main workspace"
        onOpenTeam={vi.fn()}
        onImportAnother={vi.fn()}
        onOpenChat={vi.fn()}
        onUndo={onUndo}
      />,
    ),
  )
}

describe('Result with items (base Part 3)', () => {
  it('shows the done action words and the final name of a renamed row', () => {
    renderResult(result({ items: DONE_ITEMS }))
    expect(screen.getByText('Replaced Writer')).toBeInTheDocument()
    expect(screen.getByText('Added as summarise-pdf (imported 2)')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Skills' })).toBeInTheDocument()
  })

  it('a result warning about an element is not lost (bundle-wide, it has no ref)', () => {
    const warnings = [{ code: 'memory_kept_yours', element_source_id: 'a-writer', message: 'Kept your copy of: notes.md' }]
    renderResult(result({ items: DONE_ITEMS, warnings }))
    expect(screen.getAllByText('Kept your copy of: notes.md')).toHaveLength(1)
  })
})

describe('Undo this import on the Result (B8R-22, B8R-27, Q139)', () => {
  it('is offered while undo_until has not passed, with its date line, and calls onUndo once', () => {
    const until = new Date(Date.now() + 7 * 24 * 3600_000).toISOString()
    const onUndo = vi.fn()
    renderResult(result({ items: DONE_ITEMS, undo_until: until }), onUndo)
    expect(screen.getByText(undoUntilText(until))).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Undo this import' }))
    expect(onUndo).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['undo_until has passed', new Date(Date.now() - 60_000).toISOString()],
    ['there is no undo_until', undefined],
  ])('is not offered when %s', (_name, until) => {
    renderResult(result({ items: DONE_ITEMS, ...(until ? { undo_until: until } : {}) }), vi.fn())
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
  })

  it('is not offered without an onUndo handler', () => {
    renderResult(result({ items: DONE_ITEMS, undo_until: new Date(Date.now() + 3600_000).toISOString() }))
    expect(screen.queryByRole('button', { name: 'Undo this import' })).toBeNull()
  })
})

describe('Undo texts (spec-b8 screen text)', () => {
  it('the date line and the confirm text', () => {
    const until = '2026-12-10T10:00:00Z'
    expect(undoUntilText(until)).toBe(`You can undo this import until ${new Date(until).toLocaleDateString()}.`)
    expect(undoConfirmText(14)).toBe(
      'This takes back the 14 items this import added or changed. Items you changed since are kept.',
    )
    expect(undoConfirmText(1)).toBe('This takes back the 1 item this import added or changed. Items you changed since are kept.')
  })

  it.each([
    [11, [], '11 items were put back.'],
    [1, [], '1 item was put back.'],
    [
      11,
      ['Researcher', 'db-bridge', 'notes'],
      '11 items were put back. 3 items were kept because they changed after the import or hold something that did: Researcher, db-bridge, notes.',
    ],
    [0, ['Writer'], '0 items were put back. 1 item was kept because it changed after the import or holds something that did: Writer.'],
  ])('outcome for %i put back and kept %j', (k, kept, text) => {
    expect(undoOutcomeText(k, kept as string[])).toBe(text)
  })
})

function undoResult(overrides: Partial<PackageImportUndoResult> = {}): PackageImportUndoResult {
  return {
    staging_id: 'S1',
    removed_items: [
      row({ ref: 'skill:pdf', name: 'summarise-pdf (imported)', action: 'removed' }),
      row({ ref: 'agent:a-writer', name: 'Writer', action: 'restore' }),
    ],
    kept_items: [],
    ...overrides,
  }
}

describe('The Undo result (B8R-27)', () => {
  it('a complete undo: heading focused, the put-back line and the rows with their words', () => {
    render(wrap(<ImportUndoOutcome result={undoResult()} onStartOver={vi.fn()} />))
    const heading = screen.getByRole('heading', { name: 'Import undone' })
    expect(document.activeElement).toBe(heading)
    expect(screen.getByText('2 items were put back.')).toBeInTheDocument()
    expect(screen.getByText('Removed again')).toBeInTheDocument()
    expect(screen.getByText('Put back as it was')).toBeInTheDocument()
  })

  it('a partial undo names every kept item and is shown as a warning, never hidden', () => {
    const kept_items = [
      { ref: 'agent:a-res', kind: 'agent', name: 'Researcher', reason: 'changed_since_import' as const },
      { ref: 'connector:db', kind: 'connector', name: 'db-bridge', reason: 'unverified_item' as const },
    ]
    render(wrap(<ImportUndoOutcome result={undoResult({ kept_items })} onStartOver={vi.fn()} />))
    const text = undoOutcomeText(2, ['Researcher', 'db-bridge'])
    const callout = screen.getByText(text).closest('[data-variant]') as HTMLElement | null
    expect(callout?.getAttribute('data-variant')).toBe('warning')
    expect(callout?.getAttribute('role')).toBe('alert')
  })

  it('a complete undo is an info notice, not a warning', () => {
    render(wrap(<ImportUndoOutcome result={undoResult()} onStartOver={vi.fn()} />))
    const callout = screen.getByText('2 items were put back.').closest('[data-variant]') as HTMLElement | null
    expect(callout?.getAttribute('data-variant')).toBe('info')
  })

  it('Start over answers once', () => {
    const onStartOver = vi.fn()
    render(wrap(<ImportUndoOutcome result={undoResult()} onStartOver={onStartOver} />))
    fireEvent.click(screen.getByRole('button', { name: ITEM_ROWS_TEXT.startOver }))
    expect(onStartOver).toHaveBeenCalledTimes(1)
  })
})
