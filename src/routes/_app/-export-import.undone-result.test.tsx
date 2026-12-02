// RED tests for visual-QA round 1 finding F3 (epic #1094, slice B2 gate):
// after a failed multi-agent import is undone, ImportWizard navigates to
// wizard=import&step=result AFTER the per-tab record was cleared
// (ImportConfirmStep.clearImportRecord before onUndone), and the route shows
// the landing for step=result unless readImportRecord()?.phase === 'done' —
// so the undone Result form is never visible. Verified in the browser
// (visual-QA evidence F3: the screen never appears; the page jumps to the
// Export & Import landing).
//
// Oracles (never the implementation):
//   - B1 spec line 623 / the Confirm table line 265: 500 import_rolled_back
//     shows "The import failed and was undone. Nothing was added."; B2A-21
//     moves that form to the Result step and names each agent removed with
//     its work and the cascade's counts; the work-removed lead is the kept
//     r7 text (quoted in b2-preview-result.test.tsx as WORK_REMOVED_LEAD).
//   - B1 spec URL table line 1120 + FR-025 + scenario 9 (line 371): a Result
//     address without this tab's record claims nothing and shows the
//     landing, with no request to /packages/.
//
// Why a different harness than the sibling files: their createFileRoute stub
// returns a FIXED useSearch and a navigate SPY, so a wizard's go() never
// re-renders the route with the new address — the exact step where the bug
// lives. Here the route is real and the navigation edge is simulated
// faithfully to the router's contract: navigate() runs the REAL
// validateExportImportSearch (the URL table) and publishes the validated
// search to every useSearch subscriber, exactly as TanStack's router
// re-renders the route on an address change. Everything inside the page is
// real: ExportImportPage/ExportImportContent (the fix site), ImportWizard,
// ImportConfirmStep, ImportUndoneResult, the session-storage import record,
// and useAddressView. Doubles sit at process edges only: the router's
// address edge, the API data functions, the upload, and fetch for the apply
// request (the request itself goes through the real transport and is
// observed).
//
//   [RED]   fails on the base for the stated reason: the undone form is
//           replaced by the landing when the address reaches step=result.
//   [guard] passes on the base and must stay true after the fix: a fresh
//           mount of the Result address with no record shows the landing.
//
// Deferred to CHECK (qa-lead RED stops at "red for the right reason"):
// seeing the rows green on the fix, mutating the route/record logic to
// confirm the rows die, and the full-suite execution-integrity checks.
import React, { useSyncExternalStore } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, act, fireEvent, waitFor } from '@testing-library/react'
import { PackageImportPreviewSchema, type PackageImportPreview } from '@/lib/api/packages'

// ── The router's address edge, simulated at its contract level ──────────────
// The validated search is a store; useSearch subscribes to it; navigate runs
// the real validator and publishes. One navigation = one publication, the
// same re-render the real router schedules.
let routerSearch: ExportImportSearch = {}
const searchListeners = new Set<() => void>()

function publishSearch(next: ExportImportSearch): void {
  routerSearch = next
  for (const listener of [...searchListeners]) listener()
}

function subscribeSearch(listener: () => void): () => void {
  searchListeners.add(listener)
  return () => {
    searchListeners.delete(listener)
  }
}

const { navigateDouble, mockAgents, mockWorkspaces, mockFetchAgent, mockInvalidate, mockUpload, mockCancel } =
  vi.hoisted(() => ({
    navigateDouble: vi.fn(),
    mockAgents: vi.fn(),
    mockWorkspaces: vi.fn(),
    mockFetchAgent: vi.fn(),
    mockInvalidate: vi.fn(),
    mockUpload: vi.fn(),
    mockCancel: vi.fn(),
  }))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: Record<string, unknown>) => ({
      ...opts,
      useSearch: () => useSyncExternalStore(subscribeSearch, () => routerSearch, () => routerSearch),
    }),
    useNavigate: () => navigateDouble,
  }
})

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
  fetchWorkspaces: mockWorkspaces,
  fetchAgent: mockFetchAgent,
  invalidateAfterAgentCreate: mockInvalidate,
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  uploadPackageImport: mockUpload,
  cancelPackageImport: mockCancel,
}))

import { Route, validateExportImportSearch, type ExportImportSearch } from './export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

const STAGING_ID = 'S1'
const WORKSPACE_ID = 'ws-general'
const RECORD_KEY = 'omnipus.exportImport.import'

const WORKSPACES = [{ id: WORKSPACE_ID, name: 'General', is_default: true, pinned: false }]

// The undone lead texts, character for character: the mapped import_rolled_back
// text (spec line 623) and the kept r7 work-removed lead (B2A-21's undone-with-
// work form; quoted in b2-preview-result.test.tsx from the same source row).
const WORK_REMOVED_LEAD =
  'The import failed and was undone. Nothing was added. Some agents had already been used or changed, and were removed together with their work:'

// The two-agents preview (the smallest import with the loss warning), in the
// exact shape the generated PackageImportPreviewSchema accepts (same builders
// as b2-preview-result.test.tsx, proven against the B2 contract).
interface Member {
  sourceId: string
  source: string
  final: string
}

const BUNDLE: Member[] = [
  { sourceId: 'a-writer', source: 'Writer', final: 'Writer' },
  { sourceId: 'a-editor', source: 'Editor', final: 'Editor' },
]

function previewOf(members: Member[]): PackageImportPreview {
  const preview: PackageImportPreview = {
    staging_id: STAGING_ID,
    expires_at: new Date(Date.now() + 30 * 60_000).toISOString(),
    manifest: {
      format: 'omnpkg',
      format_version: 2,
      scope: 'agents',
      elements: members.map((m) => ({
        type: 'agent',
        schema: 1,
        source_id: m.sourceId,
        name: m.source,
        files: ['agent.json'],
      })),
      counts: {},
      files: {},
      source_build: 'v0.1.1',
      created_at: new Date(Date.now() - 60_000).toISOString(),
      includes_sessions: false,
      needs_secrets: [],
    },
    will_add: members.map((m) => ({
      type: 'agent',
      source_id: m.sourceId,
      source_name: m.source,
      proposed_name: m.final,
      renamed: m.final !== m.source,
    })),
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
  }
  PackageImportPreviewSchema.parse(preview) // a fixture the contract refuses is a harness bug
  return preview
}

// The documented 500 import_rolled_back body (B2A-19: details.staging_id;
// B2A-21/r9: removed_with_work rows with the cascade's five counters). The
// server's own error string is deliberately never shown verbatim, so a pass
// proves the page mapped the code, not the server sentence. Multi-digit
// counts are distinct per agent so no merged list can pass for attribution.
interface RemovedRow {
  new_id: string
  name: string
  sessions_deleted: number
  sessions_kept_shared: number
  tasks_unassigned: number
  workspaces_updated: number
  delegation_lines_removed: number
}

const REMOVED_WRITER: RemovedRow = {
  new_id: 'a-new-1',
  name: 'Writer',
  sessions_deleted: 12,
  sessions_kept_shared: 13,
  tasks_unassigned: 14,
  workspaces_updated: 15,
  delegation_lines_removed: 16,
}
const REMOVED_EDITOR: RemovedRow = {
  new_id: 'a-new-2',
  name: 'Editor',
  sessions_deleted: 21,
  sessions_kept_shared: 22,
  tasks_unassigned: 23,
  workspaces_updated: 24,
  delegation_lines_removed: 25,
}

function undoneBody(rows: RemovedRow[]): Record<string, unknown> {
  return {
    code: 'import_rolled_back',
    error: 'import undone after a step failure (server text, never shown verbatim)',
    details: { staging_id: STAGING_ID, removed_with_work: rows },
  }
}

// The apply double: answers the one expected apply with `body`, records the
// request bodies, and throws on every URL it does not know — so a request
// nobody expected cannot pass unseen.
function installApplyDouble(status: number, body: Record<string, unknown>): string[] {
  const applyBodies: string[] = []
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (url, init) => {
    const u = String(url)
    if (u.includes(`/packages/import/${STAGING_ID}/apply`)) {
      applyBodies.push(String((init as RequestInit | undefined)?.body))
      return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
    }
    throw new Error(`unexpected fetch in test: ${u}`)
  })
  return applyBodies
}

beforeEach(() => {
  routerSearch = validateExportImportSearch({ wizard: 'import' })
  searchListeners.clear()
  navigateDouble.mockReset()
  // The navigate double honours the router's contract: validate the search
  // with the REAL URL table, publish it, and let subscribed components
  // re-render — the step the sibling files' spy skips.
  navigateDouble.mockImplementation(async (opts: { to?: string; search?: unknown }) => {
    if (opts?.to === '/export-import' && opts.search && typeof opts.search === 'object') {
      publishSearch(validateExportImportSearch(opts.search as Record<string, unknown>))
    }
  })
  mockAgents.mockReset().mockResolvedValue([])
  mockWorkspaces.mockReset().mockResolvedValue(WORKSPACES)
  mockFetchAgent.mockReset().mockRejectedValue(new Error('lookup not seeded for this row'))
  mockInvalidate.mockReset()
  mockUpload.mockReset()
  mockCancel.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
  sessionStorage.clear()
  document.cookie = 'csrf=b2-undone-result-test; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  document.cookie = '__Host-csrf=; max-age=0; path=/'
  sessionStorage.clear()
})

// The page self-provides its QueryClient when mounted outside the app's
// provider (ExportImportPage) — the real component, no harness client.
function renderPage() {
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<Component />)
}

async function chooseBundle() {
  const input = document.querySelector('input[type="file"]') as HTMLInputElement | null
  expect(input, 'the File step renders a bundle-file input before the change event').not.toBeNull()
  const file = new File([new Uint8Array(64)], 'bundle.omnpkg', { type: 'application/octet-stream' })
  await act(async () => {
    fireEvent.change(input!, { target: { files: [file] } })
  })
}

// The real in-wizard transition up to the failed Import: upload answer ->
// Preview -> Continue -> Confirm (workspace list resolved) -> Import clicked.
async function openFailingConfirm(body: Record<string, unknown>) {
  mockUpload.mockResolvedValue(previewOf(BUNDLE))
  const applyBodies = installApplyDouble(500, body)
  renderPage()
  await chooseBundle()
  await screen.findByText('Will be added')
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
  await screen.findByText('Added as new. Existing agents are never changed.')
  await screen.findByRole('combobox')
  const importButton = screen.getByRole('button', { name: 'Import' })
  await waitFor(() => expect(importButton).toBeEnabled())
  await act(async () => {
    fireEvent.click(importButton)
  })
  return { applyBodies }
}

describe('F3: a rolled-back import shows its undone Result at the step=result address it navigated to', () => {
  it('[RED] the undone-with-work form is on screen after the address changes, and stays there', async () => {
    const { applyBodies } = await openFailingConfirm(undoneBody([REMOVED_WRITER, REMOVED_EDITOR]))

    // Instruments — the state that makes the route's record gate bite:
    // exactly one apply request; the record already cleared; the wizard
    // really navigated to the undone form's address (step=result).
    expect(applyBodies, 'exactly one apply request was sent').toHaveLength(1)
    expect(sessionStorage.getItem(RECORD_KEY), 'the import record was cleared before the undone address (the route gate reads it)').toBeNull()
    expect(navigateDouble).toHaveBeenCalledWith(
      expect.objectContaining({
        to: '/export-import',
        search: { wizard: 'import', step: 'result', staging_id: STAGING_ID },
      }),
    )

    // The contract (B2A-21 undone-with-work form; spec line 623 mapped text):
    // the lead, every removed agent with its own cascade counts, and the
    // form's Start over — on screen at the step=result address.
    expect(screen.getByText(WORK_REMOVED_LEAD), 'the undone-with-work lead is on screen').toBeInTheDocument()
    expect(screen.getByText('Writer'), 'the first removed agent is named').toBeInTheDocument()
    expect(screen.getByText('Editor'), 'the second removed agent is named').toBeInTheDocument()
    expect(screen.getByText(/12 chats/), "Writer's removed-work line names its chats").toBeInTheDocument()
    expect(screen.getByText(/13 chats shared/), "Writer's line names the chats kept because shared").toBeInTheDocument()
    expect(screen.getByText(/21 chats/), "Editor's removed-work line names its chats").toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start over' }), 'the undone form offers Start over').toBeInTheDocument()

    // And it STAYS: the address is step=result with no record, and the route
    // must not answer that with the landing. One settle tick gives any late
    // re-render its chance; the undone form must survive it, and the landing
    // must never appear (visual-QA F3: the landing replaced this screen).
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    expect(screen.getByText(WORK_REMOVED_LEAD), 'the undone lead is still on screen after the address settles').toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Start over' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Export & Import' }), 'the landing never replaces the undone result').toBeNull()
    expect(screen.queryByText('Save one or more of your agents as a bundle file.'), 'no landing card text either').toBeNull()
  })
})

describe('F3 companion: a fresh mount of the Result address without a record claims nothing (must stay)', () => {
  it('[guard] wizard=import&step=result with no tab record shows the landing, no completion claim, no package request', async () => {
    // A fresh mount: no wizard ran in this session, the record is absent,
    // the address alone claims a result. The URL table (line 1120) and
    // FR-025 answer: landing; no completion claim; no request to /packages/.
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      throw new Error(`unexpected fetch in test: ${String(url)}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    renderPage()

    expect(screen.getByRole('heading', { name: 'Export & Import' }), 'the landing is shown').toBeInTheDocument()
    expect(screen.queryByText(WORK_REMOVED_LEAD), 'no undone claim').toBeNull()
    expect(screen.queryByText('The import failed and was undone. Nothing was added.'), 'no plain undone claim either').toBeNull()
    expect(screen.queryByText('Import finished'), 'no completion claim').toBeNull()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'a recordless Result address sends no package request').toEqual([])
  })
})
