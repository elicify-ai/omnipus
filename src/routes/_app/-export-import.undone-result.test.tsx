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
// Gate round 3 (PM ruling F-1 = A, 2026-12-02 15:17Z; spec line 371
// clarification of the same day): the landing that answers a Result address
// without this tab's finished record ALSO carries the one-time landing
// notice — exact Chief-Architect wording, no claim about any import — for a
// missing record and for a record whose phase is not done; a done record
// keeps the finished view with no notice; the notice is one-shot.
//
// Gate round 3, CHECK finding C5-2: the one-shot rule also holds across
// address changes in ONE mounted page. The SPA is hash-routed with no
// remount deps (src/main.tsx::router uses createHashHistory and sets no
// defaultRemountDeps; this Route declares no remountDeps), so a second
// recordless Result address re-renders the page in place and a following
// plain Export & Import address is a normal landing navigation — it must
// not inherit the notice the Result addresses armed.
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
import { setLandingNotice } from '@/components/export-import/shared'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

const STAGING_ID = 'S1'
// A second, distinct recordless Result address for the same-mount sequence
// rows (CHECK finding C5-2): S1 -> S2 -> the plain address, never unmounting.
const SECOND_STAGING_ID = 'S2'
const WORKSPACE_ID = 'ws-general'
const RECORD_KEY = 'omnipus.exportImport.import'

// The notice the landing shows once for a Result address without this tab's
// finished record — the spec's exact wording, character for character
// (export-import-b1-spec.md line 371, Clarification 2026-12-02, B2 gate
// round 3, Chief Architect and PM). It ends with a full stop and makes no
// claim about any import. Never derived from the implementation: on the
// base this text exists nowhere in production code.
const RESULT_ADDRESS_NOTICE = 'This link shows an import result only in the tab where the import ran.'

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
  setLandingNotice(undefined) // module-level one-shot notice must not leak between rows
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

describe('F-1 (gate round 3): the landing that answers a Result address without this tab\'s finished record carries the one-time notice', () => {
  it('[RED] a recordless Result address shows the landing WITH the one-time notice (exact spec wording), still claiming nothing and sending no package request', async () => {
    // Spec line 371, Clarification 2026-12-02: the landing then shows the
    // one-time notice with the exact wording; it makes no claim about any
    // import and sends no request. The claim rule itself is unchanged and
    // stays asserted here (the [guard] sibling keeps passing on its own).
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      throw new Error(`unexpected fetch in test: ${String(url)}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    renderPage()

    expect(screen.getByRole('heading', { name: 'Export & Import' }), 'the landing is shown').toBeInTheDocument()
    expect(screen.queryByText('Import finished'), 'no completion claim').toBeNull()
    expect(screen.getByText(RESULT_ADDRESS_NOTICE), 'the one-time landing notice shows with the exact spec wording').toBeInTheDocument()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'the recordless Result address sends no package request even with its notice').toEqual([])
  })

  it('[RED] a Result address with this tab\'s record still previewed (not done) shows the same landing WITH the same notice', async () => {
    // The PM ruling (F-1 = A): "a record whose phase is not done" lands the
    // same way as a missing record. 'previewed' is the not-done phase that
    // cannot collide with scenario 10 (whose subject is an Import already
    // sent): this upload was never sent. An apply_sent record at a result
    // address is deliberately NOT asserted here — scenario 10 and the
    // ruling can be read two ways for it (flagged to team-lead, not
    // guessed by a test).
    sessionStorage.setItem(
      RECORD_KEY,
      JSON.stringify({ staging_id: STAGING_ID, phase: 'previewed', written_at: new Date().toISOString() }),
    )
    // A live previewed record makes the wizard schedule one silent
    // leave-cancel after unmount (US-7). The double answers it so the row
    // ends quietly; its answer is read by nothing asserted in this row.
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url, init) => {
      const u = String(url)
      const method = String((init as RequestInit | undefined)?.method ?? 'GET').toUpperCase()
      if (u.includes(`/packages/import/${STAGING_ID}`) && method === 'DELETE') {
        return new Response(null, { status: 204 })
      }
      throw new Error(`unexpected fetch in test: ${u}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    const view = renderPage()

    expect(screen.getByRole('heading', { name: 'Export & Import' }), 'the landing is shown for the not-done record').toBeInTheDocument()
    expect(screen.getByText(RESULT_ADDRESS_NOTICE), 'the same notice shows for the not-done record').toBeInTheDocument()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'the not-done record sends no package request while the landing shows').toEqual([])

    // Leave while the double is still installed: the leave-cleanup's one
    // silent cancel is answered here and nothing dangles into the next row.
    await act(async () => {
      view.unmount()
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
  })

  it('[guard] a Result address with this tab\'s done record shows the finished view and NO notice (finished view unchanged)', async () => {
    // The ruling leaves the finished view untouched: phase done with a
    // result shows the same result summary again (spec line 371, first
    // half of scenario 9) and no landing notice.
    sessionStorage.setItem(
      RECORD_KEY,
      JSON.stringify({
        staging_id: STAGING_ID,
        phase: 'done',
        workspace_id: WORKSPACE_ID,
        workspace_name: 'General',
        result: { name: 'Writer', new_id: 'a-new-1', workspace_name: 'General', activation: 'instant', count: 1 },
        written_at: new Date().toISOString(),
      }),
    )
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url, init) => {
      const u = String(url)
      const method = (init as RequestInit | undefined)?.method
      const write = method !== undefined && String(method).toUpperCase() !== 'GET'
      if (u.includes(`/packages/import/${STAGING_ID}`) && !write) {
        return new Response(JSON.stringify({ state: 'applying' }), {
          status: 200,
          headers: { 'content-type': 'application/json' },
        })
      }
      throw new Error(`unexpected fetch in test: ${String(method ?? 'GET')} ${u}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    renderPage()

    expect(screen.getByText('Import finished'), 'the finished view is on screen').toBeInTheDocument()
    expect(screen.getByText('Writer was added to General.'), 'the finished summary is unchanged').toBeInTheDocument()
    expect(screen.queryByText(RESULT_ADDRESS_NOTICE), 'a done record shows no landing notice').toBeNull()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'the reloaded done record makes exactly one package read').toHaveLength(1)
    const [packageUrl, packageInit] = packageCalls[0]
    expect(
      new URL(String(packageUrl), 'http://localhost').pathname,
      'the one read is the import state address',
    ).toBe(`/api/v1/packages/import/${STAGING_ID}`)
    const packageMethod = (packageInit as RequestInit | undefined)?.method
    expect(
      packageMethod === undefined || String(packageMethod).toUpperCase() === 'GET',
      'the one package call is a plain read (no method or GET)',
    ).toBe(true)
    expect((packageInit as RequestInit | undefined)?.body, 'a read carries no body').toBeUndefined()
    const writes = fetchSpy.mock.calls.filter(([, init]) => {
      const m = (init as RequestInit | undefined)?.method
      return m !== undefined && String(m).toUpperCase() !== 'GET'
    })
    expect(writes, 'the reloaded done record sends nothing that writes').toEqual([])
  })

  it('[RED] the notice is one-shot: after the landing has shown it once, a normal landing navigation shows no notice', async () => {
    // The ruling's "one-time notice"; the landing consumes it once (shown,
    // then cleared). Proven through a remount, which this harness allows:
    // first open the recordless Result address, then re-mount the page on a
    // plain landing address — the way a normal navigation arrives there.
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      throw new Error(`unexpected fetch in test: ${String(url)}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    const first = renderPage()
    expect(screen.getByText(RESULT_ADDRESS_NOTICE), 'the notice shows on the first landing').toBeInTheDocument()
    await act(async () => {
      first.unmount()
    })

    publishSearch(validateExportImportSearch({}))
    renderPage()
    expect(screen.getByRole('heading', { name: 'Export & Import' }), 'the landing is still the landing').toBeInTheDocument()
    expect(screen.queryByText(RESULT_ADDRESS_NOTICE), 'the notice does not come back on the next landing').toBeNull()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'no package request across either landing').toEqual([])
  })

  it('[guard] a second recordless Result address in the same mounted page still shows exactly one notice', async () => {
    // One mount, two recordless Result addresses: the SPA is hash-routed with
    // no remount deps (src/main.tsx::router, createHashHistory; this Route
    // declares no remountDeps), so opening the second address re-renders the
    // page in place — the way a real address change arrives. While the
    // address is still a recordless Result address, the landing keeps
    // explaining itself with exactly one notice (spec line 371, scenario 9).
    // Whether the notice then LEAKS onto a normal landing is the next row.
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      throw new Error(`unexpected fetch in test: ${String(url)}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    renderPage()
    expect(screen.getAllByText(RESULT_ADDRESS_NOTICE), 'the first recordless Result address shows exactly one notice').toHaveLength(1)
    await act(async () => {
      publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: SECOND_STAGING_ID }))
    })
    expect(screen.getAllByText(RESULT_ADDRESS_NOTICE), 'the second recordless Result address still shows exactly one notice').toHaveLength(1)

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'neither recordless Result address sends a package request').toEqual([])
  })

  it('[RED] after two recordless Result addresses in the same mounted page, a normal landing navigation shows no notice', async () => {
    // The one-shot rule across address changes in one mounted page (CHECK
    // finding C5-2): S1, then S2 — both recordless Result addresses, the page
    // never unmounts — then the plain Export & Import address. That plain
    // landing is a normal landing navigation: it must show NO notice, because
    // the notice belongs to a Result address without this tab's finished
    // record, not to the page (spec line 371). The remount sibling above
    // proves the unmount path; this row proves the same-mount address path.
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (url) => {
      throw new Error(`unexpected fetch in test: ${String(url)}`)
    })
    publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: STAGING_ID }))
    renderPage()
    expect(screen.getAllByText(RESULT_ADDRESS_NOTICE), 'the first recordless Result address shows exactly one notice').toHaveLength(1)
    await act(async () => {
      publishSearch(validateExportImportSearch({ wizard: 'import', step: 'result', staging_id: SECOND_STAGING_ID }))
    })
    expect(screen.getAllByText(RESULT_ADDRESS_NOTICE), 'the second recordless Result address still shows exactly one notice').toHaveLength(1)
    await act(async () => {
      publishSearch(validateExportImportSearch({}))
    })
    expect(screen.getByRole('heading', { name: 'Export & Import' }), 'the plain Export & Import landing is shown').toBeInTheDocument()
    expect(screen.queryByText(RESULT_ADDRESS_NOTICE), 'a normal landing visit must not inherit the Result-address notice').toBeNull()

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0))
    })
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/packages/'))
    expect(packageCalls, 'no package request across all three addresses').toEqual([])
  })
})
