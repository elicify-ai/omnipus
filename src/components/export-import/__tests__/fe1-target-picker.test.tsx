// Per-item decisions: the target picker on the Confirm step (FE1, epic #1094
// landing 1, lead task 3).
//
// Oracles:
// - contract PackageItemRow.target_choices: "Several existing items match; the
//   person picks one (sent back as a decision's target_id)";
//   PackageImportDecision {ref, action: add|replace|merge, target_id?}.
// - base 2.1/2.3: replan = POST …/preview {mode, decisions}; apply sends the
//   same decisions with the plan_digest of exactly that plan.
// - base Part 3 controls: "Target picker: Select, at most 20 choices plus Add as new".
// - spec-b8 screen text "Row, many matches": "{n} items are called {name}.
//   Choose which one to update, or add this one as new."
// - spec-b8 B8R-25 "every change replans"; B8R-25a: Confirm is disabled while
//   the answer for the current choices is missing; "a target no longer valid
//   after replan resets its picker and is announced" (base Part 3).
// - server kinds.go::CheckRowTargetName: a row with several choices and none
//   chosen has no single target, so Import waits for the choice.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import React from 'react'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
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

// The catalogued Select driven through its accessibility contract (the repo's
// Radix-select test precedent, ImportConfirmStep.test.tsx): options are always
// rendered; a click on one chooses it.
vi.mock('@/components/ui/select', () => {
  type SelectProps = { value?: string; onValueChange?: (v: string) => void; children?: React.ReactNode }
  const Ctx = React.createContext<{ value?: string; onValueChange?: (v: string) => void }>({})
  const Select = ({ value, onValueChange, children }: SelectProps) =>
    React.createElement(Ctx.Provider, { value: { value, onValueChange } }, children)
  const SelectTrigger = ({ children, ...rest }: { children?: React.ReactNode } & Record<string, unknown>) =>
    React.createElement('button', { type: 'button', role: 'combobox', ...rest }, children)
  const SelectValue = ({ placeholder }: { placeholder?: string }) => {
    const { value } = React.useContext(Ctx)
    return React.createElement('span', {}, value || placeholder)
  }
  const SelectContent = ({ children }: { children?: React.ReactNode }) => React.createElement('div', { role: 'listbox' }, children)
  const SelectItem = ({ value, children }: { value: string; children?: React.ReactNode }) => {
    const { onValueChange } = React.useContext(Ctx)
    return React.createElement('div', { role: 'option', 'data-value': value, onClick: () => onValueChange?.(value) }, children)
  }
  const Pass = ({ children }: { children?: React.ReactNode }) => React.createElement('div', {}, children)
  return { Select, SelectTrigger, SelectValue, SelectContent, SelectItem, SelectLabel: Pass, SelectGroup: Pass, SelectSeparator: () => null }
})

import { ImportConfirmStep } from '../ImportConfirmStep'
import { TARGET_PICKER_TEXT } from '../TargetPicker'
import { IMPORT_RECORD_KEY, writeImportRecord } from '../importRecord'
import type { PackageImportPreview, PackageImportResult } from '@/lib/api/packages'
import type { components } from '@/lib/api/generated/openapi-types'

type PackageItemRow = components['schemas']['PackageItemRow']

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

const CHOICES = [
  { id: 'pdf-1', name: 'pdf' },
  { id: 'pdf-2', name: 'pdf' },
]
const WRITER = row('agent:w', 'Writer', 'replace', { target_id: 'w', target_name: 'Writer' })
const NEW_PLAN = plan('new', [row('agent:w', 'Writer', 'add'), row('skill:pdf', 'pdf', 'add')], 'a'.repeat(64))
const OPEN_PLAN = (mode: 'replace' | 'merge') =>
  plan(mode, [WRITER, row('skill:pdf', 'pdf', mode, { target_choices: CHOICES })], 'b'.repeat(64))
const CHOSEN_PLAN = plan(
  'replace',
  [WRITER, row('skill:pdf', 'pdf', 'replace', { target_id: 'pdf-2', target_name: 'pdf', target_choices: CHOICES })],
  'c'.repeat(64),
)
const AS_NEW_PLAN = plan('replace', [WRITER, row('skill:pdf', 'pdf', 'add', { target_choices: CHOICES })], 'd'.repeat(64))
const GONE_PLAN = plan(
  'replace',
  [WRITER, row('skill:pdf', 'pdf', 'replace', { target_choices: [{ id: 'pdf-1', name: 'pdf' }, { id: 'pdf-3', name: 'pdf' }] })],
  'e'.repeat(64),
)

const MANY = TARGET_PICKER_TEXT.manyMatches(2, 'pdf')
const picker = () => screen.getByRole('group', { name: TARGET_PICKER_TEXT.groupLabel('pdf') })
const choose = (name: RegExp | string) => fireEvent.click(within(picker()).getByRole('option', { name }))

function renderConfirm(initialMode?: 'replace') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <ImportConfirmStep stagingId="S1" preview={NEW_PLAN} initialMode={initialMode} onApplied={vi.fn()} onBack={vi.fn()} />
    </QueryClientProvider>,
  )
}

/** Answers the replan by the decisions it carries. */
function replanBy(answers: (body: { mode: string; decisions?: unknown[] }) => PackageImportPreview) {
  mockReplan.mockImplementation((_s: string, body: { mode: string; decisions?: unknown[] }) => Promise.resolve(answers(body)))
}

beforeEach(() => {
  mockReplan.mockReset()
  mockApply.mockReset()
  mockWorkspaces.mockReset().mockResolvedValue([{ id: 'ws-1', name: 'Main workspace', is_default: true, pinned: false }])
  navigateSpy.mockReset()
  sessionStorage.removeItem(IMPORT_RECORD_KEY)
  writeImportRecord({ staging_id: 'S1', phase: 'previewed' })
})

describe('A row with several matches asks which one to update', () => {
  it('shows the many-matches line and one picker with every choice plus Add as new; Import waits for the choice', async () => {
    replanBy(() => OPEN_PLAN('replace'))
    renderConfirm('replace')
    expect(await screen.findByText(MANY)).toBeInTheDocument()
    const options = within(picker()).getAllByRole('option')
    expect(options.map((o) => o.getAttribute('data-value'))).toEqual(['pdf-1', 'pdf-2', expect.any(String)])
    expect(within(picker()).getByRole('option', { name: TARGET_PICKER_TEXT.addAsNew })).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: TARGET_PICKER_TEXT.groupLabel('Writer') })).toBeNull()
    expect(await screen.findByRole('button', { name: 'Import' })).toBeDisabled()
  })

  it('choosing one replans with the decision; Import then sends the same decision with that plan digest', async () => {
    replanBy((body) => (body.decisions?.length ? CHOSEN_PLAN : OPEN_PLAN('replace')))
    mockApply.mockResolvedValue({ mode: 'replace', created: [], warnings: [], needs_secrets: [], activation: 'active' } satisfies PackageImportResult)
    renderConfirm('replace')
    await screen.findByText(MANY)
    choose(/pdf-2/)
    const decision = { ref: 'skill:pdf', action: 'replace', target_id: 'pdf-2' }
    await waitFor(() => expect(mockReplan).toHaveBeenLastCalledWith('S1', { mode: 'replace', decisions: [decision] }))
    const importButton = await screen.findByRole('button', { name: 'Import' })
    await waitFor(() => expect(importButton).toBeEnabled())
    fireEvent.click(importButton)
    await waitFor(() => expect(mockApply).toHaveBeenCalledTimes(1))
    expect(mockApply).toHaveBeenCalledWith(
      'S1',
      { mode: 'replace', workspace_id: 'ws-1', plan_digest: 'c'.repeat(64), decisions: [decision] },
      'tok',
    )
  })

  it('Add as new sends the decision {ref, action: add} with no target', async () => {
    replanBy((body) => (body.decisions?.length ? AS_NEW_PLAN : OPEN_PLAN('replace')))
    renderConfirm('replace')
    await screen.findByText(MANY)
    choose(TARGET_PICKER_TEXT.addAsNew)
    await waitFor(() =>
      expect(mockReplan).toHaveBeenLastCalledWith('S1', { mode: 'replace', decisions: [{ ref: 'skill:pdf', action: 'add' }] }),
    )
    await waitFor(async () => expect(await screen.findByRole('button', { name: 'Import' })).toBeEnabled())
  })

  it('in Merge the chosen target is sent with action merge', async () => {
    replanBy(() => OPEN_PLAN('merge'))
    renderConfirm()
    fireEvent.click(await screen.findByRole('radio', { name: /Merge/ }))
    await screen.findByText(MANY)
    choose(/pdf-1/)
    await waitFor(() =>
      expect(mockReplan).toHaveBeenLastCalledWith('S1', {
        mode: 'merge',
        decisions: [{ ref: 'skill:pdf', action: 'merge', target_id: 'pdf-1' }],
      }),
    )
  })

  it('a chosen target gone after the replan: the choice is reset and announced, Import waits again', async () => {
    replanBy((body) => (body.decisions?.length ? GONE_PLAN : OPEN_PLAN('replace')))
    renderConfirm('replace')
    await screen.findByText(MANY)
    choose(/pdf-2/)
    expect(await screen.findByText(TARGET_PICKER_TEXT.reset('pdf'))).toBeInTheDocument()
    await waitFor(() => expect(mockReplan).toHaveBeenLastCalledWith('S1', { mode: 'replace' }))
    expect(await screen.findByRole('button', { name: 'Import' })).toBeDisabled()
  })

  it('a new mode drops the choices: the replan for the new mode carries no decision', async () => {
    replanBy((body) => (body.decisions?.length ? CHOSEN_PLAN : OPEN_PLAN(body.mode as 'replace' | 'merge')))
    renderConfirm('replace')
    await screen.findByText(MANY)
    choose(/pdf-2/)
    await waitFor(() => expect(mockReplan).toHaveBeenCalledWith('S1', expect.objectContaining({ decisions: expect.any(Array) })))
    fireEvent.click(screen.getByRole('radio', { name: /Merge/ }))
    await waitFor(() => expect(mockReplan).toHaveBeenLastCalledWith('S1', { mode: 'merge' }))
  })
})
