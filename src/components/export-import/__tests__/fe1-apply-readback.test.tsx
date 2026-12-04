// A lost Import answer read back (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - spec-b8 B8R-16: a lost apply answer is read back with
//   GET /packages/import/{staging_id} and the page shows what it says; it never
//   resends a mutating call.
// - base 2.3 getPackageImport: 200 {state: staging|applying|committed|undone|
//   expired, result?, undo_until?}, "so a reload or a lost answer can show the
//   result"; 404 staging_not_found.
// - base Part 3 "Outcome unknown": without a definite answer, the stored places.
//
// packages.ts is mocked at its edge (getPackageImport, replan, apply).
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { ApiError } from '@/lib/api-error'

const { mockGet, mockReplan, mockApply, mockWorkspaces, navigateSpy } = vi.hoisted(() => ({
  mockGet: vi.fn(),
  mockReplan: vi.fn(),
  mockApply: vi.fn(),
  mockWorkspaces: vi.fn(),
  navigateSpy: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageImport: mockGet,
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
      void opts.apply('tok').then(opts.onApplied, opts.onFailed)
    },
    prompt: null,
  }),
}))

import { APPLY_READBACK_TEXT, ImportApplyReadback } from '../ImportApplyReadback'
import { ImportConfirmStep } from '../ImportConfirmStep'
import { IMPORT_RECORD_KEY, readImportRecord, writeImportRecord } from '../importRecord'
import type { PackageImportPreview, PackageImportResult, PackageImportState } from '@/lib/api/packages'

const PLACES_TEXT =
  'The result is not known. Do not import the file again yet. Check Skills to see whether the items arrived.'

const RESULT: PackageImportResult = {
  mode: 'replace',
  created: [],
  warnings: [],
  needs_secrets: [],
  activation: 'active',
  undo_until: new Date(Date.now() + 7 * 86_400_000).toISOString(),
}

const state = (s: PackageImportState['state'], extra: Partial<PackageImportState> = {}): PackageImportState => ({ state: s, ...extra })

function wrap(children: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

const onResult = vi.fn()
const onStartOver = vi.fn()

function renderReadback() {
  return render(
    wrap(
      <ImportApplyReadback stagingId="S1" places={[{ place: 'skills' }]} onResult={onResult} onStartOver={onStartOver} />,
    ),
  )
}

beforeEach(() => {
  mockGet.mockReset()
  mockReplan.mockReset()
  mockApply.mockReset()
  mockWorkspaces.mockReset().mockResolvedValue([{ id: 'ws-1', name: 'Main workspace', is_default: true, pinned: false }])
  navigateSpy.mockReset()
  onResult.mockReset()
  onStartOver.mockReset()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
})

describe('ImportApplyReadback reads GET once and shows what it says', () => {
  it('committed with its result: the result is handed on once', async () => {
    mockGet.mockResolvedValue(state('committed', { result: RESULT, undo_until: RESULT.undo_until }))
    renderReadback()
    await waitFor(() => expect(onResult).toHaveBeenCalledTimes(1))
    expect(onResult).toHaveBeenCalledWith(RESULT)
    expect(mockGet).toHaveBeenCalledTimes(1)
    expect(mockGet).toHaveBeenCalledWith('S1')
  })

  it('undone: "This import was undone." and Start over, no places text', async () => {
    mockGet.mockResolvedValue(state('undone'))
    renderReadback()
    expect(await screen.findByText(APPLY_READBACK_TEXT.undone)).toBeInTheDocument()
    expect(screen.queryByText(PLACES_TEXT)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }))
    expect(onStartOver).toHaveBeenCalledTimes(1)
    expect(onResult).not.toHaveBeenCalled()
  })

  it('applying: the places, "still running" and Check again, which reads once more and can then show the result', async () => {
    mockGet.mockResolvedValueOnce(state('applying')).mockResolvedValueOnce(state('committed', { result: RESULT }))
    renderReadback()
    expect(await screen.findByText(APPLY_READBACK_TEXT.running)).toBeInTheDocument()
    expect(screen.getByText(PLACES_TEXT)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: APPLY_READBACK_TEXT.checkAgain }))
    await waitFor(() => expect(onResult).toHaveBeenCalledWith(RESULT))
    expect(mockGet).toHaveBeenCalledTimes(2)
  })

  const unclear: Array<{ label: string; answer: () => Promise<PackageImportState> }> = [
    { label: '404 staging_not_found', answer: () => Promise.reject(new ApiError(404, 'gone', { code: 'staging_not_found' })) },
    { label: 'a failed read', answer: () => Promise.reject(new TypeError('network down')) },
    { label: 'committed without a result', answer: () => Promise.resolve(state('committed')) },
    { label: 'expired', answer: () => Promise.resolve(state('expired')) },
  ]
  for (const row of unclear) {
    it(`${row.label}: the stored places and Check again, nothing handed on`, async () => {
      mockGet.mockImplementation(row.answer)
      renderReadback()
      expect(await screen.findByRole('button', { name: APPLY_READBACK_TEXT.checkAgain })).toBeInTheDocument()
      expect(screen.getByText(PLACES_TEXT)).toBeInTheDocument()
      expect(screen.queryByText(APPLY_READBACK_TEXT.running)).toBeNull()
      expect(onResult).not.toHaveBeenCalled()
    })
  }
})

describe('Confirm: a lost Import answer is read back, never resent', () => {
  const PREVIEW: PackageImportPreview = {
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
    will_add: [{ type: 'agent', source_id: 'w', source_name: 'Writer', proposed_name: 'Writer', renamed: false }],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    mode: 'new',
    plan_digest: 'a'.repeat(64),
  }

  it('network lost, GET says committed: the normal Result through onApplied, one apply', async () => {
    writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
    mockApply.mockRejectedValue(new TypeError('network down'))
    mockGet.mockResolvedValue(state('committed', { result: RESULT }))
    const onApplied = vi.fn()
    render(wrap(<ImportConfirmStep stagingId="S1" preview={PREVIEW} onApplied={onApplied} onBack={vi.fn()} />))
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    await waitFor(() => expect(onApplied).toHaveBeenCalledTimes(1))
    expect(onApplied).toHaveBeenCalledWith(RESULT, 'Main workspace')
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(mockGet).toHaveBeenCalledWith('S1')
  })

  it('network lost, GET says applying: the running text, Import is not offered, the record stays apply_sent', async () => {
    writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
    mockApply.mockRejectedValue(new TypeError('network down'))
    mockGet.mockResolvedValue(state('applying'))
    render(wrap(<ImportConfirmStep stagingId="S1" preview={PREVIEW} onApplied={vi.fn()} onBack={vi.fn()} />))
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    expect(await screen.findByText(APPLY_READBACK_TEXT.running)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
    expect(readImportRecord()?.phase).toBe('apply_sent')
    expect(mockApply).toHaveBeenCalledTimes(1)
  })
})
