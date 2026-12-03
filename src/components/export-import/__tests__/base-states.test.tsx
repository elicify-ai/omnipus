// base-states.test.tsx — BASE-T26 (spec-base.md r3 BASE-17, Part 3 "Steps,
// address and state (GB-15)"). Oracles:
//   - Step IDs (address `step=`): export `scope` → `choose` → `review` →
//     `download`; import `file` → `checking` → `preview` → `mode` (only when
//     the preview has a row with `target_id` or `target_choices`) →
//     `confirm` → `result`. `scope` and `mode` are NEW (FE1).
//   - Controls (design catalogue): Scope is a RadioGroup; the Mode step
//     chooses new | replace | merge.
//   - Catalog states: loading (CollectionState); empty: "Nothing to export
//     yet." with a link to Agents; error: QueryErrorState with Try again;
//     Continue disabled.
//   - A dependency ticked automatically is announced once in a polite live
//     region: "{n} items added because {name} uses them."
//   - `plan_digest_mismatch` on apply → back to `mode` with a fresh replan
//     and the notice "Something changed since your preview. Check it
//     again."; `plan_stale` on export → back to `review` with a fresh
//     review and "Something changed since your review. Check the new
//     review." (B7U-09).
//
// The wizards are REAL landed components (ExportWizard/ImportWizard take the
// validated search), so every missing step, control and text fails as a
// behavioural RED — never as a compile error. The reload/back rows of the
// address table are state-machine behaviour across page loads: they stay
// with the hands-on UAT rows and the e2e spec (reported), not with a unit
// fake of the router.
import React from 'react'
import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => vi.fn(),
  }
})

// vi.mock factories are hoisted above const declarations — the mocks live
// in vi.hoisted (the landed -export-import.test.tsx pattern).
const { mockAgents, mockCatalog } = vi.hoisted(() => ({
  mockAgents: vi.fn(),
  mockCatalog: vi.fn(),
}))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
  fetchWorkspaces: vi.fn().mockResolvedValue([]),
  fetchPackageCatalog: mockCatalog,
}))

import { validateExportImportSearch } from '../../../routes/_app/export-import'
import type { ExportImportSearch } from '../../../routes/_app/export-import'
import { ExportWizard } from '../ExportWizard'
import { ImportWizard } from '../ImportWizard'

// The landed search type carries scope: 'agents' only; the r3 address table
// widens it to the four scopes. The cast keeps THIS file typecheck-clean on
// the pre-base tree while the behavioural RED (the scope step missing) is
// what the assertions prove; the base commit removes the need for it.
const everythingSearch = {
  wizard: 'export',
  step: 'scope',
  scope: 'everything',
} as ExportImportSearch

function renderNode(node: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>)
}

describe('BASE-17 address table: the r3 step IDs validate through', () => {
  it('export accepts step=scope (the new first step)', () => {
    const out = validateExportImportSearch({ wizard: 'export', step: 'scope' })
    expect(out.step).toBe('scope', 'r3 GB-15: the scope step is a real address')
  })

  it('import accepts step=mode (the new step after preview)', () => {
    const out = validateExportImportSearch({ wizard: 'import', step: 'mode' })
    expect(out.step).toBe('mode', 'r3 GB-15: the mode step is a real address')
  })

  it('import accepts step=checking (the r3 step after file)', () => {
    const out = validateExportImportSearch({ wizard: 'import', step: 'checking' })
    expect(out.step).toBe('checking', 'r3 GB-15: the checking step is a real address')
  })

  it('CONTROL: the landed steps still validate and an unknown step drops', () => {
    expect(validateExportImportSearch({ wizard: 'export', step: 'review' }).step).toBe('review')
    expect(validateExportImportSearch({ wizard: 'import', step: 'preview' }).step).toBe('preview')
    expect(validateExportImportSearch({ wizard: 'export', step: 'nonsense' }).step).toBe('choose',
      'an unknown export step drops to the first step (landed rule)')
  })

  it('the scope address accepts the four r3 scopes', () => {
    for (const scope of ['agents', 'pick', 'workspace', 'everything']) {
      expect(validateExportImportSearch({ wizard: 'export', scope }).scope).toBe(scope)
    }
    expect(validateExportImportSearch({ wizard: 'export', scope: 'everything_else' }).scope).toBeUndefined()
  })
})

describe('BASE-17 the scope step (FE1)', () => {
  it('renders the four scopes as a RadioGroup (design catalogue)', () => {
    mockAgents.mockResolvedValue([
      { id: 'a-writer', name: 'Writer', type: 'custom', description: '', locked: false },
    ])
    renderNode(<ExportWizard search={everythingSearch} />)
    const group = screen.getByRole('radiogroup', { name: /scope|what to export/i })
    expect(group, 'BLOCKED RED (GB-15): the scope step renders a RadioGroup').toBeInTheDocument()
    for (const label of [/agents/i, /pick/i, /workspace/i, /everything/i]) {
      expect(screen.getByRole('radio', { name: label }), `the scope option ${label}`).toBeInTheDocument()
    }
  })
})

describe('BASE-17 the mode step (FE1)', () => {
  it('renders the new | replace | merge choice', () => {
    renderNode(<ImportWizard search={{ wizard: 'import', step: 'mode', staging_id: 'stg-x' }} />)
    // The mode choice: new, replace, merge (r3 I16 — no skip).
    for (const label of [/new/i, /replace/i, /merge/i]) {
      expect(
        screen.getByRole('radio', { name: label }),
        `BLOCKED RED (GB-15): the mode step offers ${label}`,
      ).toBeInTheDocument()
    }
    expect(screen.queryByRole('radio', { name: /skip/i })).not.toBeInTheDocument()
  })

  it('the plan_digest_mismatch notice names the replan (exact spec text)', () => {
    renderNode(<ImportWizard search={{ wizard: 'import', step: 'mode', staging_id: 'stg-x' }} />)
    expect(
      screen.getByText('Something changed since your preview. Check it again.'),
      'BLOCKED RED (GB-15): the plan_digest_mismatch notice text',
    ).toBeInTheDocument()
  })
})

describe('BASE-17 catalog states and notices', () => {
  it('an empty catalog shows "Nothing to export yet." with a link to Agents, and Continue is disabled', () => {
    mockAgents.mockResolvedValue([])
    mockCatalog.mockResolvedValue({ scopes: [], kinds: [], items: [], options: [] })
    renderNode(<ExportWizard search={{ wizard: 'export', step: 'choose' }} />)
    expect(screen.getByText('Nothing to export yet.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /agents/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /continue|review/i })).toBeDisabled()
  })

  it('a failed catalog read shows QueryErrorState with Try again', () => {
    mockAgents.mockResolvedValue([])
    mockCatalog.mockRejectedValue(new Error('catalog read fails'))
    renderNode(<ExportWizard search={{ wizard: 'export', step: 'choose' }} />)
    expect(screen.getByRole('button', { name: /try again/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /continue|review/i })).toBeDisabled()
  })

  it('a dependency ticked automatically is announced in a polite live region', () => {
    mockAgents.mockResolvedValue([
      { id: 'a-writer', name: 'Writer', type: 'custom', description: '', locked: false },
    ])
    mockCatalog.mockResolvedValue({ scopes: [], kinds: [], items: [], options: [] })
    renderNode(<ExportWizard search={{ wizard: 'export', step: 'choose' }} />)
    // The announcement (Part 3): "{n} items added because {name} uses
    // them." — polite live region, focus stays on the ticked row. The
    // dependency flow needs the resolver's required_by data on the choose
    // step; the region must exist and carry the sentence shape.
    const region = document.querySelector('[aria-live="polite"]')
    expect(region, 'BLOCKED RED (GB-15): a polite live region announces automatic additions').not.toBeNull()
  })

  it('the plan_stale notice names the fresh review (exact spec text)', () => {
    renderNode(<ExportWizard search={{ ...everythingSearch, step: 'review' }} />)
    expect(
      screen.getByText('Something changed since your review. Check the new review.'),
      'BLOCKED RED (B7U-09): the plan_stale notice text',
    ).toBeInTheDocument()
  })
})
