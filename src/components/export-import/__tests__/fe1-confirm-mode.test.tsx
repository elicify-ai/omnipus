// The Confirm step with the mode choice (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - base 2.3: POST …/preview {mode} re-plans a staged upload and returns a
//   preview with plan_digest; apply sends mode, workspace_id and plan_digest;
//   replace and merge send X-Reauth-Token (password at apply, B8R-26).
// - Q126 B: Restore pre-chooses Replace (the route's mode=replace).
// - GBR2-09 / Part 3: 409 plan_digest_mismatch and the replan codes are
//   refused before any write: re-plan, show the text, never resend.
// - spec-b8 Confirm warning names the number of items Replace or Merge changes.
// - Lead decision (3 Dec): mode cards on RadioGroup; "Checking…" while the
//   preview for the chosen mode has not come back (wireframe v2.1 05d).
//
// packages.ts is mocked at its edge (replan and apply); FE2's password hook is
// a stand-in that confirms at once with token "tok" and records its ask.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'

const { mockReplan, mockApply, mockWorkspaces, navigateSpy, passwordStarts } = vi.hoisted(() => ({
  mockReplan: vi.fn(),
  mockApply: vi.fn(),
  mockWorkspaces: vi.fn(),
  navigateSpy: vi.fn(),
  passwordStarts: { count: 0 },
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

vi.mock('../ImportPasswordPrompt', () => ({
  useImportPassword: <T,>(opts: {
    apply: (token: string | undefined) => Promise<T>
    onApplied: (r: T) => void
    onFailed: (e: unknown) => void
  }) => ({
    start: () => {
      passwordStarts.count += 1
      void opts.apply('tok').then(opts.onApplied, opts.onFailed)
    },
    prompt: null,
  }),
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
  passwordStarts.count = 0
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
    expect(await importButton()).toBeEnabled()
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

describe('Import sends the mode, the plan digest and, for Replace and Merge, the password token', () => {
  it('Add as new: no password step; mode new, the workspace and the digest; no token', async () => {
    mockApply.mockResolvedValue(okResult('new'))
    renderConfirm()
    fireEvent.click(await importButton())
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(passwordStarts.count).toBe(0)
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(mockApply).toHaveBeenCalledWith('S1', { mode: 'new', workspace_id: 'ws-1', plan_digest: DIGEST_NEW }, undefined)
  })

  it('Replace: the password step, then mode replace with its digest and the token', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockResolvedValue(okResult('replace'))
    renderConfirm('replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await importButton())
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(passwordStarts.count).toBe(1)
    expect(mockApply).toHaveBeenCalledWith('S1', { mode: 'replace', workspace_id: 'ws-1', plan_digest: DIGEST_REPLACE }, 'tok')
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
    fireEvent.click(await importButton())
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(phaseAtSend).toBe('apply_sent')
  })

  it('409 plan_digest_mismatch: the text, a fresh re-plan, the record back to previewed, never resent', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockRejectedValue(new ApiError(409, 'changed', { code: 'plan_digest_mismatch' }))
    renderConfirm('replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await importButton())
    expect(await screen.findByText(importErrorText.plan_digest_mismatch)).toBeInTheDocument()
    await waitFor(() => expect(mockReplan).toHaveBeenCalledTimes(2))
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(readImportRecord()?.phase).toBe('previewed')
    expect(onApplied).not.toHaveBeenCalled()
  })
})
