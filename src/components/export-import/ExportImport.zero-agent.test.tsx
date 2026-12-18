// #1094 CA ruling 230 condition: a package with ZERO agents and one skill.
// Oracle: the contract (PackageImportResult.created is agents only, so a
// skill-only import answers created: []; PackageImportPreview.will_add is
// agents only, so its preview answers will_add: []) and the backend test
// pkg/gateway/rest_packages_import_skillonly_test.go (created empty, items
// hold the skill row, history counts {skill: 1}). Each row says what a person
// sees on the screen; no row reads the implementation for its expected value.
import type { ComponentType, ReactNode } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within, act, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  PackageImportPreviewSchema,
  PackageImportResultSchema,
  type PackageImportPreview,
  type PackageImportResult,
} from '@/lib/api/packages'

const RECORD_KEY = 'omnipus.exportImport.import'
let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, fetchAgentSpy } = vi.hoisted(() => ({ navigateSpy: vi.fn(), fetchAgentSpy: vi.fn() }))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => mockSearch }),
    useNavigate: () => navigateSpy,
  }
})

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent: fetchAgentSpy,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { ImportPreviewStep } from './ImportPreviewStep'
import { ImportResultWithUndo } from './ImportResultUndo'

const SKILL_ROW = { ref: 'skill:notes', kind: 'skill', kind_label: 'Skills', source_id: 'notes', name: 'notes', action: 'add' as const }

function skillOnlyResult(): PackageImportResult {
  const result: PackageImportResult = {
    mode: 'new',
    created: [],
    warnings: [],
    needs_secrets: [],
    activation: 'active',
    undo_until: new Date(Date.now() + 7 * 24 * 3600_000).toISOString(),
    items: [SKILL_ROW],
  }
  PackageImportResultSchema.parse(result)
  return result
}

function skillOnlyPreview(): PackageImportPreview {
  const preview: PackageImportPreview = {
    staging_id: 'S',
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg', format_version: 1, scope: 'custom',
      elements: [{ type: 'skill', schema: 1, source_id: 'notes', name: 'notes', files: ['SKILL.md'] }],
      counts: {}, files: {}, source_build: 'v0.1.1', created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false, needs_secrets: [],
    },
    will_add: [],
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
    items: [SKILL_ROW],
  }
  PackageImportPreviewSchema.parse(preview)
  return preview
}

function withClient(node: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(<QueryClientProvider client={client}>{node}</QueryClientProvider>)
}

beforeEach(() => {
  mockSearch = {}
  navigateSpy.mockReset()
  fetchAgentSpy.mockReset()
  rememberIdentityMode('local')
  document.cookie = 'csrf=zero-agent-test; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  sessionStorage.clear()
})

describe('#1094 CA230: a skill-only (zero-agent) import on the wizard screens', () => {
  it('Preview lists the skill and shows no several-agents notice and no empty agent list', () => {
    withClient(<ImportPreviewStep preview={skillOnlyPreview()} onCancel={vi.fn()} onContinue={vi.fn()} />)
    expect(screen.getByText('notes')).toBeInTheDocument()
    expect(screen.getByText('Skills')).toBeInTheDocument()
    // ItemRows writes "Will be added" as the skill row's action word; the agents-only
    // fallback would add an h3 heading of the same text over an empty list.
    expect(screen.getByText('Will be added', { selector: 'span' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Will be added' }), 'the agents-only fallback list must not render').toBeNull()
    expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
  })

  it('Result shows the skill row, no agent sentence, no chat lookup, and Undo counts the one skill', async () => {
    withClient(
      <ImportResultWithUndo
        result={skillOnlyResult()}
        stagingId="S"
        workspaceName="General"
        onOpenTeam={vi.fn()}
        onImportAnother={vi.fn()}
        onOpenChat={vi.fn()}
        onStartOver={vi.fn()}
        onUndone={vi.fn()}
      />,
    )
    expect(screen.getByRole('heading', { name: 'Result' })).toBeInTheDocument()
    expect(screen.getByText('notes')).toBeInTheDocument()
    expect(screen.queryByText(/was added to|agents were added/)).toBeNull()
    expect(screen.queryByText('Checking the new agent')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Open chat' })).toBeNull()
    expect(fetchAgentSpy, 'no agent was created, so no agent is looked up').not.toHaveBeenCalled()
    await act(async () => {
      screen.getByRole('button', { name: 'Undo this import' }).click()
    })
    const dialog = await screen.findByRole('alertdialog', { name: 'Undo this import?' })
    expect(within(dialog).getByRole('button', { name: 'Undo 1 item' })).toBeInTheDocument()
  })

  it('a reload of the Result after a skill-only import shows no sentence with an empty name', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      const u = String(url)
      if (u.endsWith('/api/v1/state')) {
        return new Response(JSON.stringify({ onboarding_complete: true, dev_mode_bypass: false }), {
          status: 200, headers: { 'content-type': 'application/json' },
        })
      }
      throw new Error(`unexpected fetch in test: ${u}`)
    })
    // What finishImport stores for created: [] (name and new_id empty, count 0).
    sessionStorage.setItem(RECORD_KEY, JSON.stringify({
      staging_id: 'S', phase: 'done', workspace_id: 'ws-general', workspace_name: 'General',
      written_at: new Date().toISOString(),
      result: { name: '', new_id: '', workspace_name: 'General', activation: 'active', count: 0 },
    }))
    mockSearch = { wizard: 'import', step: 'result', staging_id: 'S' }
    const Component = (Route as unknown as { component: ComponentType }).component
    withClient(<Component />)
    const heading = await screen.findByText('Import finished')
    const section = heading.closest('section') as HTMLElement
    expect(within(section).queryByText(/was added to/), 'no " was added to General." with an empty name').toBeNull()
    expect(within(section).getByRole('button', { name: 'Import another' })).toBeInTheDocument()
  })
})

// Open Team (lead and CA decision, 9 Dec 16:40Z and 16:45Z): the wizard opens
// the workspace of created[0]. The contract makes created agents only, and the
// apply builder lists only ADDED agents there: an agent the import replaced or
// merged into keeps its preview row (kind agent, target_id, no workspace_id,
// no new_id). So the button is hidden exactly when no created row exists, and
// stays for an import that added an agent.
describe('#1094 CA230: Open Team on the Result', () => {
  const undoUntil = () => new Date(Date.now() + 7 * 24 * 3600_000).toISOString()

  function resultWithUndo(result: PackageImportResult, onOpenTeam = vi.fn()) {
    withClient(
      <ImportResultWithUndo result={result} stagingId="S" workspaceName="General" onOpenTeam={onOpenTeam}
        onImportAnother={vi.fn()} onOpenChat={vi.fn()} onStartOver={vi.fn()} onUndone={vi.fn()} />,
    )
    return onOpenTeam
  }

  it('skill-only import: no Open Team button, Import another stays', () => {
    resultWithUndo(skillOnlyResult())
    expect(screen.queryByRole('button', { name: 'Open Team' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Import another' })).toBeInTheDocument()
  })

  it('replace-only import: no created row, so no Open Team button (it had no workspace to open)', () => {
    const result: PackageImportResult = {
      mode: 'replace', created: [], warnings: [], needs_secrets: [], activation: 'active', undo_until: undoUntil(),
      items: [{
        ref: 'agent:writer', kind: 'agent', kind_label: 'Agents', source_id: 'writer', name: 'Writer',
        action: 'replace', agent_kind: 'main', target_id: 'existing-writer', target_name: 'Writer',
      }],
    }
    PackageImportResultSchema.parse(result)
    resultWithUndo(result)
    expect(screen.getByText('Agents'), 'instrument: the replaced agent row renders').toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Open Team' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Import another' })).toBeInTheDocument()
  })

  it('new agent: Open Team shows and opens the Team, as before', () => {
    fetchAgentSpy.mockReturnValue(new Promise(() => {}))
    const result: PackageImportResult = {
      mode: 'new',
      created: [{ type: 'agent', source_id: 'writer', new_id: 'new-writer', name: 'Writer (imported)', workspace_id: 'ws-general' }],
      warnings: [], needs_secrets: [], activation: 'active', undo_until: undoUntil(),
      items: [{
        ref: 'agent:writer', kind: 'agent', kind_label: 'Agents', source_id: 'writer', name: 'Writer', action: 'add',
        agent_kind: 'main', new_id: 'new-writer', workspace_id: 'ws-general', final_name: 'Writer (imported)',
      }],
    }
    PackageImportResultSchema.parse(result)
    const onOpenTeam = resultWithUndo(result)
    fireEvent.click(screen.getByRole('button', { name: 'Open Team' }))
    expect(onOpenTeam).toHaveBeenCalledTimes(1)
  })
})
