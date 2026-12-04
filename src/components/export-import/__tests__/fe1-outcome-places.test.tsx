// Outcome unknown with stored places (FE1, epic #1094 landing 1, lead task 3).
//
// Oracles:
// - base Part 3 "Outcome unknown" (GB-14, GBR2-08): when Import is pressed the
//   apply_sent record gets a short list of places built from the preview rows'
//   open_target; the text reads "The result is not known. Do not import the file
//   again yet. Check {places} to see whether the items arrived."; with no stored
//   place, "Check Agents, Skills and Workspaces …". No resend, no cancel.
// - base Part 3: FE1 replaces shared.tsx::UnclearOutcome for the lost apply answer.
// - b1-spec "Import · Outcome unknown": Open Team for the chosen workspace and
//   Start over (kept; the base does not remove it).
//
// packages.ts is mocked at its edge (replan and apply); FE2's password hook is
// a stand-in that confirms at once with token "tok".
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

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

import { ImportConfirmStep } from '../ImportConfirmStep'
import { IMPORT_RECORD_KEY, readImportRecord, writeImportRecord } from '../importRecord'
import type { PackageImportPreview } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

const PLACES_TEXT =
  'The result is not known. Do not import the file again yet. Check the Team of Main workspace and Skills to see whether the items arrived.'
const GENERIC_TEXT =
  'The result is not known. Do not import the file again yet. Check Agents, Skills and Workspaces to see whether the items arrived.'

function row(ref: string, name: string, action: PackageItemRow['action'], extra: Partial<PackageItemRow> = {}): PackageItemRow {
  const [kind, id] = ref.split(':')
  return { ref, kind: kind as string, kind_label: kind === 'skill' ? 'Skills' : 'Agents', source_id: id as string, name, action, ...extra }
}

function plan(mode: 'new' | 'replace', items: PackageItemRow[] | undefined): PackageImportPreview {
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
    will_add: [{ type: 'agent', source_id: 'w', source_name: 'Writer', proposed_name: 'Writer', renamed: false }],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    mode,
    plan_digest: (mode === 'new' ? 'a' : 'b').repeat(64),
    ...(items ? { items } : {}),
  }
}

const ROWS: PackageItemRow[] = [
  row('agent:w', 'Writer', 'replace', { target_name: 'Writer', open_target: 'agent' }),
  row('skill:pdf', 'pdf', 'replace', { target_name: 'pdf', open_target: 'skills' }),
  row('skill:csv', 'csv', 'add', { open_target: 'skills' }),
]
const NEW_PLAN = plan('new', ROWS.map((r) => ({ ...r, action: 'add' as const })))
const REPLACE_PLAN = plan('replace', ROWS)
const LEGACY_PREVIEW = plan('new', undefined)

const EXPECTED_PLACES = [{ place: 'team', workspace: 'Main workspace' }, { place: 'skills' }]

function renderConfirm(preview: PackageImportPreview, initialMode?: 'replace') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ImportConfirmStep stagingId="S1" preview={preview} initialMode={initialMode} onApplied={vi.fn()} onBack={vi.fn()} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  mockReplan.mockReset()
  mockApply.mockReset()
  mockWorkspaces.mockReset().mockResolvedValue([{ id: 'ws-1', name: 'Main workspace', is_default: true, pinned: false }])
  navigateSpy.mockReset()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
})

describe('Import stores the places to check, before the request leaves', () => {
  it('Replace: the apply_sent record holds the places from the plan rows, each once, no item names', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    let placesAtSend: unknown
    mockApply.mockImplementation(() => {
      placesAtSend = readImportRecord()?.places
      return new Promise(() => {})
    })
    renderConfirm(NEW_PLAN, 'replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(placesAtSend).toEqual(EXPECTED_PLACES)
    expect(JSON.stringify(placesAtSend)).not.toMatch(/Writer|pdf|csv/)
  })

  it('an answer without rows (an older build) stores no places', async () => {
    mockApply.mockImplementation(() => new Promise(() => {}))
    renderConfirm(LEGACY_PREVIEW)
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(readImportRecord()?.phase).toBe('apply_sent')
    expect(readImportRecord()?.places).toBeUndefined()
  })
})

describe('A lost apply answer names the stored places', () => {
  it('Replace, network lost: the places text, Open Team and Start over, no Import, never resent', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockRejectedValue(new TypeError('network down'))
    renderConfirm(NEW_PLAN, 'replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    expect(await screen.findByText(PLACES_TEXT)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Open Team' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start over' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Import' })).toBeNull()
    expect(mockApply).toHaveBeenCalledTimes(1)
    expect(readImportRecord()?.phase).toBe('apply_sent')
  })

  it('no stored places: the generic text names Agents, Skills and Workspaces', async () => {
    mockApply.mockRejectedValue(new TypeError('network down'))
    renderConfirm(LEGACY_PREVIEW)
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    expect(await screen.findByText(GENERIC_TEXT)).toBeInTheDocument()
    expect(mockApply).toHaveBeenCalledTimes(1)
  })

  it('Open Team goes to the chosen workspace Team; Start over clears the record and sends nothing', async () => {
    mockReplan.mockResolvedValue(REPLACE_PLAN)
    mockApply.mockRejectedValue(new TypeError('network down'))
    renderConfirm(NEW_PLAN, 'replace')
    await screen.findByText('Will replace Writer')
    fireEvent.click(await screen.findByRole('button', { name: 'Import' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Open Team' }))
    expect(navigateSpy).toHaveBeenCalledWith(
      expect.objectContaining({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: 'ws-1' } }),
    )
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }))
    expect(readImportRecord()).toBeNull()
    expect(mockApply).toHaveBeenCalledTimes(1)
  })
})
