// The Confirm step with the mode choice (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - base 2.3: POST …/preview {mode} re-plans a staged upload and returns a
//   preview with plan_digest; apply sends mode, workspace_id and plan_digest;
//   no step asks for a password and no X-Reauth-Token is sent (CA ruling 55,
//   founder v2.2 feedback: Replace and Merge apply at once, like Add as new).
// - Q126 B: Restore pre-chooses Replace (the route's mode=replace).
// - GBR2-09 / Part 3: 409 plan_digest_mismatch and the replan codes are
//   refused before any write: re-plan, show the text, never resend.
// - spec-b8 Confirm warning names the number of items Replace or Merge changes.
// - Lead decision (3 Dec): mode cards on RadioGroup; "Checking…" while the
//   preview for the chosen mode has not come back (wireframe v2.1 05d).
//
// packages.ts is mocked at its edge (replan and apply). No password hook is
// mocked: the step must not use one.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'

const { mockReplan, mockApply, mockWorkspaces, navigateSpy } = vi.hoisted(() => ({
  mockReplan: vi.fn(),
  mockApply: vi.fn(),
  mockWorkspaces: vi.fn(),
  navigateSpy: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  replanPackageImport: mockReplan,
  applyPackageImport: mockApply,
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchWorkspaces: mockWorkspaces,
}))

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => navigateSpy,
}))


import { ImportConfirmStep } from '../ImportConfirmStep'
import { MODE_TEXT, overwriteWarningText } from '../ModeChoice'
import { importErrorText } from '../importErrors'
import { IMPORT_RECORD_KEY, readImportRecord, writeImportRecord } from '../importRecord'
import type { PackageImportPreview, PackageImportResult } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

const DIGEST_NEW = 'a'.repeat(64)
const DIGEST_REPLACE = 'b'.repeat(64)
const DIGEST_MERGE = 'c'.repeat(64)

function row(ref: string, name: string, action: PackageItemRow['action'], extra: Partial<PackageItemRow> = {}): PackageItemRow {
  const [kind, id] = ref.split(':')
  return { ref, kind: kind as string, kind_label: kind === 'skill' ? 'Skills' : 'Agents', source_id: id as string, name, action, ...extra }
}

function plan(mode: 'new' | 'replace' | 'merge', items: PackageItemRow[], digest: string): PackageImportPreview {
  return {
    staging_id: 'S1',
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg',
      format_version: 1,
      scope: 'custom',
      elements: [{ type: 'agent', schema: 1, source_id: 'w', name: 'Writer', files: ['agent.json'] }],
      counts: {},
      files: {},
      source_build: 'v0.1.1',
      created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false,
      needs_secrets: [],
    },
    will_add: [],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    mode,
    plan_digest: digest,
    items,
  }
}

const NEW_PLAN = plan('new', [row('agent:w', 'Writer', 'add', { renamed: true, proposed_name: 'Writer (imported)' }), row('skill:pdf', 'pdf', 'add')], DIGEST_NEW)
const REPLACE_PLAN = plan('replace', [row('agent:w', 'Writer', 'replace', { target_name: 'Writer' }), row('skill:pdf', 'pdf', 'replace', { target_name: 'pdf' })], DIGEST_REPLACE)
const MERGE_PLAN = plan('merge', [row('agent:w', 'Writer', 'merge', { target_name: 'Writer' }), row('skill:pdf', 'pdf', 'add')], DIGEST_MERGE)

function okResult(mode: 'new' | 'replace' | 'merge'): PackageImportResult {
  return { mode, created: [], warnings: [], needs_secrets: [], activation: 'active' }
}

const onApplied = vi.fn()

function renderConfirm(initialMode?: 'replace') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ImportConfirmStep stagingId="S1" preview={NEW_PLAN} initialMode={initialMode} onApplied={onApplied} onBack={vi.fn()} />
    </QueryClientProvider>,
  )
}

const importButton = () => screen.findByRole('button', { name: 'Import' })

beforeEach(() => {
  mockReplan.mockReset()
  mockApply.mockReset()
  mockWorkspaces.mockReset().mockResolvedValue([{ id: 'ws-1', name: 'Main workspace', is_default: true, pinned: false }])
  onApplied.mockReset()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
})

describe('Mode on the Confirm step', () => {
  it('opens on Add as new with the upload preview rows; nothing is re-planned and no overwrite warning', async () => {
    renderConfirm()
    expect(await screen.findByRole('radiogroup', { name: MODE_TEXT.groupLabel })).toBeInTheDocument()
    expect(screen.getByRole('radio', { name: /Add as new/ })).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByText('Will be added as Writer (imported)')).toBeInTheDocument()
    expect(mockReplan).not.toHaveBeenCalled()
    expect(screen.queryByText(/This overwrites the settings/)).toBeNull()
  })

  it('Restore pre-chooses Replace (Q126 B): one re-plan for replace, Checking… until it answers, then its rows and the warning', async () => {
    let answer: (p: PackageImportPreview) => void = () => {}
    mockReplan.mockReturnValue(new Promise<PackageImportPreview>((resolve) => (answer = resolve)))
    renderConfirm('replace')
    expect(screen.getByRole('radio', { name: /Replace/ })).toHaveAttribute('aria-checked', 'true')
    const checking = await screen.findByRole('button', { name: 'Checking…' })
    expect(checking).toBeDisabled()
    expect(mockReplan).toHaveBeenCalledTimes(1)
    expect(mockReplan).toHaveBeenCalledWith('S1', { mode: 'replace' })
    answer(REPLACE_PLAN)
    expect(await screen.findByText('Will replace Writer')).toBeInTheDocument()
    expect(screen.getByText(overwriteWarningText(2))).toBeInTheDocument()
    expect(await screen.findByRole('button', { name: 'Replace 2' })).toBeEnabled()
  })

  it('choosing Merge re-plans once for merge; the warning counts only the rows it changes', async () => {
    mockReplan.mockResolvedValue(MERGE_PLAN)
    renderConfirm()
    fireEvent.click(await screen.findByRole('radio', { name: /Merge/ }))
    expect(await screen.findByText('Will be merged into Writer')).toBeInTheDocument()
    expect(mockReplan).toHaveBeenCalledWith('S1', { mode: 'merge' })
    expect(mockReplan).toHaveBeenCalledTimes(1)
    expect(screen.getByText(overwriteWarningText(1))).toBeInTheDocument()
  })

  it('a failed re-plan shows the error with Retry and Import stays off', async () => {
    mockReplan.mockRejectedValueOnce(new ApiError(500, 'boom', {})).mockResolvedValueOnce(REPLACE_PLAN)
    renderConfirm('replace')
    expect(await screen.findByRole('button', { name: /Retry|Try again/ })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Retry|Try again/ }))
    expect(await screen.findByText('Will replace Writer')).toBeInTheDocument()
    expect(mockReplan).toHaveBeenCalledTimes(2)
  })
})

describe('Import sends the mode and the plan digest; no password step for any mode (CA ruling 55)', () => {
  it('Add as new: mode new, the workspace and the digest; no token', async () => {
    mockApply.mockResolvedValue(okResult('new'))
    renderConfirm()
    fireEvent.click(await importButton())
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(mockApply.mock.calls[0]).toEqual(['S1', { mode: 'new', workspace_id: 'ws-1', plan_digest: DIGEST_NEW }])
  })

  it('Replace: no password dialog; mode replace with its digest and no token', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockResolvedValue(okResult('replace'))
    renderConfirm('replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Replace 2' }))
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(mockApply.mock.calls[0]).toEqual(['S1', { mode: 'replace', workspace_id: 'ws-1', plan_digest: DIGEST_REPLACE }])
  })

  it('Merge: no password dialog; mode merge with its digest and no token', async () => {
    mockReplan.mockResolvedValue(MERGE_PLAN)
    mockApply.mockResolvedValue(okResult('merge'))
    renderConfirm()
    fireEvent.click(await screen.findByRole('radio', { name: /Merge/ }))
    await screen.findByText('Will be merged into Writer')
    fireEvent.click(await importButton())
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(mockApply.mock.calls[0]).toEqual(['S1', { mode: 'merge', workspace_id: 'ws-1', plan_digest: DIGEST_MERGE }])
  })

  it('the record is apply_sent before the request leaves', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    let phaseAtSend: string | undefined
    mockApply.mockImplementation(() => {
      phaseAtSend = readImportRecord()?.phase
      return Promise.resolve(okResult('replace'))
    })
    renderConfirm('replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Replace 2' }))
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(phaseAtSend).toBe('apply_sent')
  })

  it('409 plan_digest_mismatch: the text, a fresh re-plan, the record back to previewed, never resent', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockRejectedValue(new ApiError(409, 'changed', { code: 'plan_digest_mismatch' }))
    renderConfirm('replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Replace 2' }))
    expect(await screen.findByText(importErrorText.plan_digest_mismatch)).toBeInTheDocument()
    await waitFor(() => expect(mockReplan).toHaveBeenCalledTimes(2))
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(readImportRecord()?.phase).toBe('previewed')
    expect(onApplied).not.toHaveBeenCalled()
  })
})

// Founder Q3 B "overwrite, but warn" (#2091) and wireframe v2.6: the Replace
// review names the files it overwrites, between the rows and Import; the
// count warning above stays as it is (docs/export-import.md quotes it).
describe('Replace names the files it overwrites (founder Q3 B, CA rulings 66 and 68)', () => {
  const FILES = ['notes/plan.md', 'data/leads.csv', 'reports/q3-summary.pdf', 'notes/a.md']
  const REPLACE_OVERWRITES = plan(
    'replace',
    [row('workspace:r', 'Research', 'replace', { target_name: 'Research', overwrites: FILES, overwrite_count: 4 }), row('skill:pdf', 'pdf', 'replace', { target_name: 'pdf' })],
    DIGEST_REPLACE,
  )
  const MERGE_OVERWRITES = plan(
    'merge',
    [row('workspace:r', 'Research', 'merge', { target_name: 'Research', overwrites: FILES, overwrite_count: 4 })],
    DIGEST_MERGE,
  )

  it('Replace: the warning with the title, the names and Show all 4 files, next to the unchanged count warning', async () => {
    mockReplan.mockResolvedValue(REPLACE_OVERWRITES)
    renderConfirm('replace')
    expect(await screen.findByText('4 work files will be overwritten')).toBeInTheDocument()
    expect(
      screen.getByText(
        "Replace puts the file's copies in place of these files in Research's work files: notes/plan.md, data/leads.csv, reports/q3-summary.pdf and 1 more. Undo this import brings your old copies back for 7 days.",
      ),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show all 4 files' })).toBeInTheDocument()
    expect(screen.getByText(overwriteWarningText(2))).toBeInTheDocument()
  })

  it('Merge: no file warning, even if a row carried names (Merge never overwrites)', async () => {
    mockReplan.mockResolvedValue(MERGE_OVERWRITES)
    renderConfirm()
    fireEvent.click(await screen.findByRole('radio', { name: /Merge/ }))
    expect(await screen.findByText('Will be merged into Research')).toBeInTheDocument()
    expect(screen.queryByText(/work files? will be overwritten/)).toBeNull()
  })

  it('Add as new: no file warning', async () => {
    renderConfirm()
    expect(await screen.findByRole('radio', { name: /Add as new/ })).toBeInTheDocument()
    expect(screen.queryByText(/work files? will be overwritten/)).toBeNull()
  })
})

// Wireframe v2.6 "Confirmation" and security review condition 3: in Replace,
// one sentence and the button name the mode, the items and the overwrites.
describe('Replace confirmation names mode, items and overwrites (wireframe v2.6)', () => {
  const PLAN_3_1_14 = plan(
    'replace',
    [
      row('workspace:r', 'Research', 'replace', { target_name: 'Research', overwrites: ['a.md', 'b.md'], overwrite_count: 14 }),
      row('agent:w', 'Writer', 'replace', { target_name: 'Writer' }),
      row('skill:pdf', 'pdf', 'replace', { target_name: 'pdf' }),
      row('skill:new', 'new-skill', 'add'),
    ],
    DIGEST_REPLACE,
  )

  it('the v2.6 sentence and button; the button sends the Replace import once', async () => {
    mockReplan.mockResolvedValue(PLAN_3_1_14)
    mockApply.mockResolvedValue(okResult('replace'))
    renderConfirm('replace')
    expect(
      await screen.findByText('Replace changes 3 items you have to match the file, adds 1, and overwrites 14 work files.'),
    ).toBeInTheDocument()
    const button = await screen.findByRole('button', { name: 'Replace 3, add 1 and overwrite 14 files' })
    expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
    fireEvent.click(button)
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(mockApply.mock.calls[0]).toEqual(['S1', { mode: 'replace', workspace_id: 'ws-1', plan_digest: DIGEST_REPLACE }])
  })

  it('Merge and Add as new keep the "Import" button and show no Replace sentence', async () => {
    mockReplan.mockResolvedValue(MERGE_PLAN)
    renderConfirm()
    expect(await importButton()).toBeInTheDocument()
    expect(screen.queryByText(/^Replace changes/)).toBeNull()
    fireEvent.click(await screen.findByRole('radio', { name: /Merge/ }))
    expect(await screen.findByText('Will be merged into Writer')).toBeInTheDocument()
    expect(await importButton()).toBeInTheDocument()
    expect(screen.queryByText(/^Replace changes/)).toBeNull()
  })
})
