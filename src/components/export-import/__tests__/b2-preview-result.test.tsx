// RED tests for the B2 import screens (epic #1094, slice B2), CHECK finding F9:
// B2-S-052 (a one-agent import shows no FR-5a notice), the UI half of
// B2-S-142 (the loss warning before a multi-agent import starts), and the
// UI half of B2-S-050 (the preview of several agents shows the FR-5a notice),
// which is also the positive control that makes the one-agent absence a real
// guard.
//
// Oracle: export-import-b2-spec.md revision 7 only. Rows: B2-S-050, B2-S-052,
// B2-S-142; decision DB2-16 ("the FR-5a notice is shown on Preview, Confirm and
// Result only when more than one agent will be added"); US-3 acceptance 1 and
// 5; the screen tables for Import · Preview and Import · Confirm ("the loss
// warning when > 1 agent (above Import, always visible, not dismissable)"); the
// design-system table ("Notices (FR-5a, ...) -> callout"); and the "user-facing
// texts" table (FR-5a notice, loss warning, both exact). Every expected string
// below is quoted from those rows, never read off the screen.
//
// How the screens are reached: through the wizard's real in-wizard transition
// (landing -> file choice -> upload answer -> Preview -> Continue -> Confirm ->
// Import -> Result), the same way ImportPreviewStep.test.tsx reaches Preview.
// Mocks sit at process edges only: the upload and cancel calls, the workspace
// and agent lookups, and fetch for the apply request, which goes through the
// real transport so the request itself is observed.
//
// The preview and result fixtures carry only the B2 contract's fields: no
// plan_digest on the preview and no import_id or agent_kind on the result
// (B2A-02/B2A-12; both moved out of B2 with B8), and the manifest's scope is
// "agents" (B2A-06). The fixture builders parse every fixture with the
// generated schema, which fails loudly on a fixture the contract refuses.
//
// Test classes in this file (CHECK report "RED must fail for the stated reason"):
//   [RED]        fails on the base for the stated reason (the text is absent).
//   [guard]      passes on the base and fails on an implementation that shows the
//                text where the spec says it must be absent. Its positive control
//                is the [RED] row for more than one agent.
//   [instrument] passes on the base; proves a probe can see what it claims to.
//
// Limits, stated plainly (jsdom has no layout engine and no stylesheet):
//   - "visible" is checked through the DOM state and jest-dom's toBeVisible();
//     hiding by a CSS class cannot be seen here. The hands-on lane covers it.
//   - axe runs in jsdom with color-contrast and the page-landmark rule "region"
//     switched off (jsdom cannot compute colours or page landmarks). The spec's
//     test plan names "Vitest axe" for this (FR-046).
//   - axe-core is imported through the copy that npm installs as a dependency of
//     @axe-core/playwright; it is not a direct devDependency. If it cannot be
//     imported the axe rows fail with "BLOCKED:" (never skip). Declaring it as a
//     devDependency is a request to the implementer (test-disputes D30).
//
// Not in this file: the r7 rows the delta did not keep (B2-S-053, 054, 056,
// 060 ...). B2-S-059 and B2-S-073 are not defined in revision 7 and are not
// invented here.
//
// r10 additions (delta traceability: B2A-11 and B2A-21 name this file):
//   - B2A-11's list half: the preview lists the agents with their final names
//     (guard — the render is data-driven today; the row protects the
//     several-agent list through the rewrite).
//   - B2A-21's page half: the Result step's three forms — added (N agents),
//     undone, undone with work removed; the undone forms name each agent
//     removed with the cascade's five counts. Oracle: delta rows B2A-19/21
//     plus the kept r7 texts (line 787 "<N> agents were added to <workspace>
//     .", one agent: B1 text; line 986 the undone lead; line 988 the
//     work-removed lead; screen table line 788) and r9's wire derivation
//     (`removed_with_work` rows: new_id + the five counters of
//     RunAgentDeleteCascade, no why; 500 carries details.staging_id). The
//     contract is not frozen (B2A-24 is GREEN's first step); a different
//     wording or field name is a test-side reconciliation, reported, never a
//     silent edit.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'
import {
  PackageImportPreviewSchema,
  PackageImportResultSchema,
  type PackageImportPreview,
  type PackageImportResult,
} from '@/lib/api/packages'
import { Agent as AgentSchema } from '@/lib/api/generated/schemas'
import type { Agent } from '@/lib/api/generated/openapi-types'
import { Callout, CalloutDescription } from '@/components/ui/callout'

let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, mockAgents, mockWorkspaces, mockFetchAgent, mockInvalidate, mockUpload, mockCancel } =
  vi.hoisted(() => ({
    navigateSpy: vi.fn(),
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
    createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => mockSearch }),
    useNavigate: () => navigateSpy,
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

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

// The two texts, character for character, from the spec's "user-facing texts"
// table (the apostrophe is the ASCII one).
const FR5A_NOTICE =
  'Items are added one after another. While the import runs you may briefly see some of them. If something fails, everything added is removed again automatically.'
const LOSS_WARNING =
  "If this import fails partway, Omnipus removes every agent it already added, together with chats, task assignments and delegation lines made with them in the meantime. Files you put in an agent's folder are kept."

const STAGING_ID = 'S1'
const WORKSPACE_ID = 'ws-general'

const WORKSPACES = [
  { id: WORKSPACE_ID, name: 'General', is_default: true, pinned: false },
  { id: 'ws-marketing', name: 'Marketing', is_default: false, pinned: false },
]

type WillAddRow = PackageImportPreview['will_add'][number]
type B2Preview = PackageImportPreview
type B2Created = PackageImportResult['created'][number]
type B2Result = PackageImportResult

interface Member {
  sourceId: string
  source: string
  final: string
}

type Agents = 1 | 2 | 3

// One agent, two agents (the smallest import with the loss warning), and
// B2-S-050's bundle (D3 row 2): one name equals an existing agent (X), two
// names equal each other (Y).
const BUNDLES: Record<Agents, Member[]> = {
  1: [{ sourceId: 'a-writer', source: 'Writer', final: 'Writer' }],
  2: [
    { sourceId: 'a-writer', source: 'Writer', final: 'Writer' },
    { sourceId: 'a-editor', source: 'Editor', final: 'Editor' },
  ],
  3: [
    { sourceId: 'a-x', source: 'X', final: 'X (imported)' },
    { sourceId: 'a-y1', source: 'Y', final: 'Y' },
    { sourceId: 'a-y2', source: 'Y', final: 'Y (imported)' },
  ],
}

function previewOf(members: Member[]): B2Preview {
  const preview: B2Preview = {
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
    will_add: members.map(
      (m): WillAddRow => ({
        type: 'agent',
        source_id: m.sourceId,
        source_name: m.source,
        proposed_name: m.final,
        renamed: m.final !== m.source,
      }),
    ),
    skipped_elements: [],
    warnings: [],
    needs_secrets: [],
  }
  PackageImportPreviewSchema.parse(preview)
  return preview
}

function resultOf(members: Member[]): B2Result {
  const result: B2Result = {
    mode: 'new',
    created: members.map(
      (m, i): B2Created => ({
        type: 'agent',
        source_id: m.sourceId,
        new_id: `a-new-${i + 1}`,
        name: m.final,
        workspace_id: WORKSPACE_ID,
      }),
    ),
    warnings: [],
    needs_secrets: [],
    activation: 'active',
  }
  PackageImportResultSchema.parse(result)
  return result
}

function agentFixture(): Agent {
  const agent: Agent = {
    revision: 'a'.repeat(64),
    id: 'a-new-1',
    name: 'Writer',
    type: 'Main',
    locked: false,
    figure: 'Robot',
    role: 'writer',
    status: 'active',
    soul: 'You are Writer.',
    max_tool_iterations: 30,
    max_tool_iterations_source: 'global',
    max_tool_iterations_override_ignored: false,
    needs_model: false,
    memory_enabled: true,
  }
  AgentSchema.parse(agent) // a lookup answer that fails its own schema is a harness bug
  return agent
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

beforeEach(() => {
  mockSearch = { wizard: 'import' }
  navigateSpy.mockReset()
  mockAgents.mockReset().mockResolvedValue([])
  mockWorkspaces.mockReset().mockResolvedValue(WORKSPACES)
  mockFetchAgent.mockReset().mockRejectedValue(new Error('lookup not seeded for this row'))
  mockInvalidate.mockReset()
  mockUpload.mockReset()
  mockCancel.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
  document.cookie = 'csrf=b2-preview-result-test; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  document.cookie = '__Host-csrf=; max-age=0; path=/'
  sessionStorage.clear()
})

// The wizard mounts under the PRODUCTION mutation defaults, as the other import
// step tests do.
function renderPage() {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: shouldRetryMutation, retryDelay: mutationRetryDelay } },
  })
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(
    <QueryClientProvider client={client}>
      <Component />
    </QueryClientProvider>,
  )
}

async function chooseBundle() {
  const input = document.querySelector('input[type="file"]') as HTMLInputElement | null
  expect(input, 'the File step renders a bundle-file input before the change event').not.toBeNull()
  const file = new File([new Uint8Array(64)], 'bundle.omnpkg', { type: 'application/octet-stream' })
  await act(async () => {
    fireEvent.change(input!, { target: { files: [file] } })
  })
}

// What the apply request saw. The fetch double throws on every URL it does not
// know, so a request nobody expected cannot pass unseen.
interface Network {
  applyBodies: string[]
  /** For each apply request: was the loss warning text on screen when it arrived. */
  lossWarningOnScreenAtApply: boolean[]
  /** Lets a held apply request answer. */
  release: () => void
}

function installNetwork(result: B2Result, hold: boolean, failWith?: { status: number; body: Record<string, unknown> }): Network {
  const applyBodies: string[] = []
  const lossWarningOnScreenAtApply: boolean[] = []
  let release: () => void = () => {}
  const gate = hold
    ? new Promise<void>((resolve) => {
        release = resolve
      })
    : Promise.resolve()
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (url, init) => {
    const u = String(url)
    if (u.includes(`/packages/import/${STAGING_ID}/apply`)) {
      applyBodies.push(String((init as RequestInit | undefined)?.body))
      lossWarningOnScreenAtApply.push((document.body.textContent ?? '').includes(LOSS_WARNING))
      await gate
      if (failWith) return jsonResponse(failWith.status, failWith.body)
      return jsonResponse(200, result)
    }
    throw new Error(`unexpected fetch in test: ${u}`)
  })
  return { applyBodies, lossWarningOnScreenAtApply, release: () => release() }
}

type Step = 'preview' | 'confirm' | 'result'

// The real transition up to the requested step. Each step is reached only
// after its own marker is on screen, so a row never asserts on the wrong screen.
async function openStep(step: Step, agents: Agents, options: { hold?: boolean } = {}) {
  if (options.hold && step !== 'confirm') throw new Error('test harness: a held apply applies to the Confirm step only')
  const members = BUNDLES[agents]
  mockUpload.mockResolvedValue(previewOf(members))
  mockFetchAgent.mockResolvedValue(agentFixture())
  const network = installNetwork(resultOf(members), options.hold ?? false)
  const view = renderPage()
  await chooseBundle()
  await screen.findByText('Will be added')
  if (step !== 'preview') {
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await screen.findByText('Added as new. Existing agents are never changed.')
    await screen.findByRole('combobox')
  }
  if (step === 'result') {
    const importButton = screen.getByRole('button', { name: 'Import' })
    await waitFor(() => expect(importButton).toBeEnabled())
    await act(async () => {
      fireEvent.click(importButton)
    })
    await screen.findByRole('button', { name: 'Import another' })
  }
  return { container: view.container, network }
}

const STEPS: Step[] = ['preview', 'confirm', 'result']
const SEVERAL: Array<2 | 3> = [2, 3]
const SEVERAL_BY_STEP: Array<[2 | 3, Step]> = SEVERAL.flatMap((n) => STEPS.map((step): [2 | 3, Step] => [n, step]))

// The exact notice, and any copy of it in other words ("added one after another").
const fr5aNotices = () => screen.queryAllByText(FR5A_NOTICE)
const fr5aTraces = () => screen.queryAllByText(/added one after another/i)

function isBefore(first: Element, second: Element): boolean {
  return (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0
}

// Anything a person could use to dismiss, collapse or follow something.
const INTERACTIVE = 'button, a[href], input, select, textarea, [role="button"], [tabindex]'

type AxeApi = typeof import('axe-core')

// axe in jsdom: WCAG A and AA rules, colour contrast and the page-landmark
// rule off (see the limits in the header). Returns one line per violation.
async function axeViolations(root: Element): Promise<string[]> {
  let axe: AxeApi
  try {
    const loaded: unknown = await import('axe-core')
    axe = ((loaded as { default?: AxeApi }).default ?? loaded) as AxeApi
  } catch (err) {
    throw new Error(
      `BLOCKED: axe-core cannot be imported (${String(err)}) - required by spec B2-S-142 and FR-046 ("Vitest axe"); declare axe-core as a devDependency`,
      { cause: err },
    )
  }
  const results = await axe.run(root, {
    runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] },
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  })
  return results.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

describe('B2-S-050 and DB2-16: the FR-5a notice is shown when more than one agent will be added', () => {
  it.each(SEVERAL_BY_STEP)(
    '[RED] %i agents, %s step: the exact notice is on screen once, as a callout',
    async (agents, step) => {
      await openStep(step, agents)
      const notices = fr5aNotices()
      expect(notices, `the FR-5a notice is shown once on the ${step} step for ${agents} agents`).toHaveLength(1)
      expect(
        notices[0].closest('[data-slot="callout"]'),
        'the notice is a callout (spec design-system table: Notices -> callout)',
      ).not.toBeNull()
    },
  )
})

describe('B2-S-052: a one-agent import shows no FR-5a notice (DB2-16, US-3 acceptance 5)', () => {
  it.each(STEPS)('[guard] 1 agent, %s step: the notice is absent', async (step) => {
    await openStep(step, 1)
    if (step === 'result') {
      // One agent keeps the B1 result text (spec: "one agent: B1 text"): the row
      // reached the one-agent Result, not some other screen.
      expect(screen.getByText('Writer was added to General.')).toBeInTheDocument()
    }
    expect(fr5aNotices(), `no FR-5a notice on the ${step} step for one agent`).toHaveLength(0)
    expect(fr5aTraces(), `no copy of the FR-5a notice in other words on the ${step} step`).toHaveLength(0)
  })
})

describe('B2-S-142 (UI half): the loss warning is shown before a multi-agent import starts', () => {
  it.each(SEVERAL)('[RED] %i agents: the Confirm step shows the loss warning text exactly, once, as a callout', async (agents) => {
    await openStep('confirm', agents)
    const warnings = screen.queryAllByText(LOSS_WARNING)
    expect(warnings, `the loss warning is shown once on the Confirm step for ${agents} agents`).toHaveLength(1)
    expect(
      warnings[0].closest('[data-slot="callout"]'),
      'the warning is a callout (spec design-system table: Notices -> callout)',
    ).not.toBeNull()
  })

  it.each(SEVERAL)('[RED] %i agents: the warning sits above Import, is visible and cannot be dismissed', async (agents) => {
    await openStep('confirm', agents)
    const warning = screen.getByText(LOSS_WARNING)
    const importButton = screen.getByRole('button', { name: 'Import' })
    expect(isBefore(warning, importButton), 'the warning comes before the Import button in the document').toBe(true)
    expect(warning).toBeVisible()
    expect(warning.closest('[aria-hidden="true"]'), 'the warning is not inside an aria-hidden region').toBeNull()
    const notice = warning.closest('[data-slot="callout"]') ?? warning
    expect(notice.querySelectorAll(INTERACTIVE), 'nothing inside the warning can dismiss, collapse or hide it').toHaveLength(0)
  })

  it.each(SEVERAL)(
    '[RED] %i agents: no apply request is sent while the warning is shown, and it was on screen when Import sent the request',
    async (agents) => {
      const { network } = await openStep('confirm', agents, { hold: true })
      expect(screen.getByText(LOSS_WARNING), 'the warning is on screen before any apply request').toBeInTheDocument()
      expect(network.applyBodies, 'showing the Confirm step sends no apply request').toHaveLength(0)

      const importButton = screen.getByRole('button', { name: 'Import' })
      await waitFor(() => expect(importButton).toBeEnabled())
      await act(async () => {
        fireEvent.click(importButton)
      })
      // Instrument: the double sees the apply request, so "none before the click" meant something.
      await waitFor(() => expect(network.applyBodies).toHaveLength(1))
      expect(network.lossWarningOnScreenAtApply, 'the warning was on screen when the apply request arrived').toEqual([true])
      expect(screen.getByText(LOSS_WARNING), 'the warning stays on screen while the apply request is in flight').toBeVisible()

      network.release()
      await screen.findByRole('button', { name: 'Import another' })
    },
  )

  it('[guard] 1 agent: the Confirm step shows no loss warning', async () => {
    await openStep('confirm', 1)
    expect(screen.queryAllByText(LOSS_WARNING), 'no loss warning on the Confirm step for one agent').toHaveLength(0)
    expect(screen.queryAllByText(/If this import fails partway/), 'no shortened copy of the warning either').toHaveLength(0)
  })

  it('[RED] 2 agents: axe finds no violation on the Confirm step with the loss warning', async () => {
    const { container } = await openStep('confirm', 2)
    // The surface axe checks must carry the warning, or the row would pass on a screen without it.
    expect(screen.getByText(LOSS_WARNING), 'the warning is on the surface axe checks').toBeInTheDocument()
    expect(await axeViolations(container), 'axe violations on the two-agent Confirm step').toEqual([])
  }, 30_000)

  it('[guard] 1 agent: axe finds no violation on the Confirm step (the same harness on the surface that exists today)', async () => {
    const { container } = await openStep('confirm', 1)
    expect(await axeViolations(container), 'axe violations on the one-agent Confirm step').toEqual([])
  }, 30_000)
})

// The kept r7 texts for the result forms the delta carries forward (quoted,
// never read off a screen): line 787 for the added form (one agent keeps the
// B1 text — guarded by the B2-S-052 row above), lines 986 and 988 for the two
// undone leads, and the screen table's line 788 for the undone form's
// Start over action.
const ADDED_N_LEAD = (n: number, workspace: string) => `${n} agents were added to ${workspace}.`
const UNDONE_LEAD = 'The import failed and was undone. Nothing was added.'
const WORK_REMOVED_LEAD =
  'The import failed and was undone. Nothing was added. Some agents had already been used or changed, and were removed together with their work:'

// One removed_with_work row: the agent identity plus the cascade's five
// counts (r9 derivation; RunAgentDeleteCascade's own counters — no why).
interface RemovedRow {
  new_id: string
  name: string
  sessions_deleted: number
  sessions_kept_shared: number
  tasks_unassigned: number
  workspaces_updated: number
  delegation_lines_removed: number
}

function removedRow(new_id: string, name: string, counts: [number, number, number, number, number]): RemovedRow {
  return {
    new_id,
    name,
    sessions_deleted: counts[0],
    sessions_kept_shared: counts[1],
    tasks_unassigned: counts[2],
    workspaces_updated: counts[3],
    delegation_lines_removed: counts[4],
  }
}

// The 500 answer's details (B2A-19: details.staging_id; B2A-21: the removed
// agents with the cascade's counts). The server's own error string is
// deliberately NOT the page's mapped text, so a pass proves the page read the
// code, not the server sentence.
function undoneBody(rows: RemovedRow[]): Record<string, unknown> {
  return {
    code: 'import_rolled_back',
    error: 'import undone after a step failure (server text, never shown verbatim)',
    details: { staging_id: STAGING_ID, removed_with_work: rows },
  }
}

describe('B2A-11 (list half): the import preview lists the agents with their final names', () => {
  it('[guard] a three-agent preview lists every agent, its final name and the renamed markers', async () => {
    await openStep('preview', 3)
    // BUNDLES[3]: X renamed to "X (imported)"; Y kept; a second Y renamed to
    // "Y (imported)". The rows carry source name, the arrow, the final name,
    // and the renamed marker exactly on the renamed rows.
    expect(screen.getByText('X (imported)'), 'X\'s final name is listed').toBeInTheDocument()
    expect(screen.getAllByText('Y'), 'both Y rows name Y (kept row and source of the renamed row)').toHaveLength(2)
    expect(screen.getByText('Y (imported)'), 'the second Y\'s final name is listed').toBeInTheDocument()
    const marker = 'renamed: an agent with this name exists; it is not changed'
    expect(screen.getAllByText(marker), 'the renamed marker sits on exactly the renamed rows').toHaveLength(2)
  })
})

describe('B2A-21 (page half): the Result step has the three forms', () => {
  // Reaches the answer to Import being a 500 whose body is `body`, the same
  // in-wizard transition the other rows use.
  async function openUndone(members: Member[], body: Record<string, unknown>) {
    mockUpload.mockResolvedValue(previewOf(members))
    mockFetchAgent.mockResolvedValue(agentFixture())
    installNetwork(resultOf(members), false, { status: 500, body })
    renderPage()
    await chooseBundle()
    await screen.findByText('Will be added')
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await screen.findByText('Added as new. Existing agents are never changed.')
    // The workspace list must have resolved before the Import button renders
    // (the Confirm step shows it only with workspaces) — the same wait
    // openStep makes.
    await screen.findByRole('combobox')
    const importButton = screen.getByRole('button', { name: 'Import' })
    await waitFor(() => expect(importButton).toBeEnabled())
    await act(async () => {
      fireEvent.click(importButton)
    })
  }

  // The smallest block around one of the agent's names that carries all of
  // that agent's counter values — and none of the other agent's, so a merged
  // list of numbers cannot pass for per-agent attribution.
  function blockOf(name: string, values: string[], otherValues: string[]): HTMLElement {
    const nameEls = screen.getAllByText(name)
    expect(nameEls.length, `${name} is named on the undone result`).toBeGreaterThan(0)
    for (const start of nameEls) {
      let node: HTMLElement | null = start as HTMLElement
      while (node) {
        const text = node.textContent ?? ''
        if (values.every((v) => text.includes(v))) {
          for (const other of otherValues) {
            expect(text.includes(other), `${name}'s block carries only its own counts (found the other agent's ${other})`).toBe(false)
          }
          return node
        }
        node = node.parentElement
      }
    }
    throw new Error(`${name}: no block carries its five cascade counts (${values.join(', ')})`)
  }

  it('[RED] added (N agents): every added agent is listed with the N-agents lead', async () => {
    await openStep('result', 3)
    expect(screen.getByText(ADDED_N_LEAD(3, 'General'))).toBeInTheDocument()
    expect(screen.getAllByText('X (imported)').length, 'X\'s final name is listed').toBeGreaterThan(0)
    expect(screen.getAllByText('Y').length, 'Y\'s final name is listed').toBeGreaterThan(0)
    expect(screen.getAllByText('Y (imported)').length, 'the second Y\'s final name is listed').toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Import another' })).toBeInTheDocument()
  })

  it('[RED] undone: the lead text names the undo and no agent is listed (nothing was published)', async () => {
    // The scenario: a step failure in the pending phase — a later agent's
    // create is refused (B2A-13), so the import undoes (B2A-18) and answers
    // 500 import_rolled_back (B2A-19). Every agent was a pending that the
    // undo discarded; none was ever published, so removed_with_work names no
    // agent (B2A-21: it lists the published agents the cascade removed — a
    // discarded pending is not one). The page shows the plain undone lead,
    // no agent names, and the undone form's actions.
    await openUndone(BUNDLES[3], undoneBody([]))
    expect(screen.getByText(UNDONE_LEAD)).toBeInTheDocument()
    expect(screen.queryByText('X (imported)'), 'no removed agent is listed').toBeNull()
    expect(screen.queryByText('Y'), 'no removed agent is listed').toBeNull()
    expect(screen.queryByText('Y (imported)'), 'no removed agent is listed').toBeNull()
    expect(screen.getByRole('button', { name: 'Start over' }), 'the undone form offers Start over').toBeInTheDocument()
    // The form is the Result step's (B2A-21): the stepper's current step is
    // Result (B1 rule: aria-current="step" marks the current step).
    expect(document.querySelector('[aria-current="step"]')?.textContent, 'the undone form is the Result step\'s form (B2A-21)').toBe('Result')
  })

  it('[RED] undone: the lead text names the undo and every removed agent is named', async () => {
    // A removed published agent whose every cascade count is 0 is a valid
    // removed_with_work row: the agent was already gone before the undo ran —
    // a person deleted the imported agent, or its workspace was deleted
    // during publish (TestPackagesB2AgentDeletedBeforeUndo,
    // TestPackagesB2WorkspaceDeletedDuringPublish, both in pkg/gateway) — so
    // the cascade had nothing left to remove. The removed-row contract puts
    // minimum 0 on all five counters with no "at least one positive" rule,
    // and B2A-21 names every published agent the undo removed, so the plain
    // undone lead (no row carries work) is shown and both agents are still
    // named. (The rows are published agents that were already gone, not
    // discarded pendings: a pending is never published, so removed_with_work
    // never names one.)
    const rows = [
      removedRow('a-new-1', 'X (imported)', [0, 0, 0, 0, 0]),
      removedRow('a-new-2', 'Y', [0, 0, 0, 0, 0]),
    ]
    await openUndone(BUNDLES[3], undoneBody(rows))
    expect(screen.getByText(UNDONE_LEAD)).toBeInTheDocument()
    expect(screen.getAllByText('X (imported)').length, 'every removed agent is named').toBeGreaterThan(0)
    expect(screen.getAllByText('Y').length, 'every removed agent is named').toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Start over' }), 'the undone form offers Start over').toBeInTheDocument()
    // The form is the Result step's (B2A-21): the stepper's current step is
    // Result (B1 rule: aria-current="step" marks the current step).
    expect(document.querySelector('[aria-current="step"]')?.textContent, 'the undone form is the Result step\'s form (B2A-21)').toBe('Result')
  })

  it('[RED] undone with work removed: the work lead and, per agent, its own five cascade counts', async () => {
    // Two published agents, each with distinct multi-digit counts, so the
    // numbers cannot collide with each other, the staging id or the ids.
    const writer = removedRow('a-new-1', 'Writer', [12, 13, 14, 15, 16])
    const editor = removedRow('a-new-2', 'Editor', [21, 22, 23, 24, 25])
    await openUndone(BUNDLES[2], undoneBody([writer, editor]))
    expect(screen.getByText(WORK_REMOVED_LEAD), 'the undone-with-work lead is shown').toBeInTheDocument()
    const writerBlock = blockOf('Writer', ['12', '13', '14', '15', '16'], ['21', '22', '23', '24', '25'])
    const editorBlock = blockOf('Editor', ['21', '22', '23', '24', '25'], ['12', '13', '14', '15', '16'])
    expect(writerBlock, 'each agent carries its own counts, not one merged list').not.toBe(editorBlock)
    expect(screen.getByRole('button', { name: 'Start over' })).toBeInTheDocument()
    expect(document.querySelector('[aria-current="step"]')?.textContent, 'the work-removed form is the Result step\'s form (B2A-21)').toBe('Result')
  })
})

// Gate round 1, finding D3 (fe report finding 2): the "undone with work
// removed" lead says the agents "had already been used or changed" whenever
// ANY of the five counts is above zero — including the two counts a fresh
// import can carry without anyone touching the agents (its own team place,
// chats kept because shared). Team-lead decision for this round (binding for
// the test, not argued here): the work-removed lead shows ONLY when at least
// one of the three use counts — chats deleted, task assignments removed,
// delegation lines removed — is greater than 0 across the removed agents; a
// result whose only non-zero counts are "its place in N workspace teams"
// and/or "chats kept because shared" uses the plain undone lead. The counts
// line under the name is not constrained either way (the decision leaves it
// in place). Oracle for the two lead texts: the kept r7 rows (line 986 plain,
// line 988 work-removed), quoted in UNDONE_LEAD / WORK_REMOVED_LEAD above.
// The rows use the generated PackageImportRemovedAgent field names via
// removedRow (the answer's details are parsed with the generated
// PackageImportUndoneDetails schema by the page, so a fixture the contract
// refuses would show as an undone result with no rows — never as a pass).
describe('D3: the work-removed lead shows only when work was actually removed', () => {
  // The same in-wizard transition the B2A-21 rows use, with a 500 whose
  // details carry the rows under test.
  async function openUndoneWith(rows: RemovedRow[]) {
    mockUpload.mockResolvedValue(previewOf(BUNDLES[2]))
    mockFetchAgent.mockResolvedValue(agentFixture())
    installNetwork(resultOf(BUNDLES[2]), false, { status: 500, body: undoneBodyFor(rows) })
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
  }

  // undoneBody is scoped to the B2A-21 describe; this file-local twin keeps
  // this describe self-contained (same shape, its own server sentence).
  function undoneBodyFor(rows: RemovedRow[]): Record<string, unknown> {
    return {
      code: 'import_rolled_back',
      error: 'import undone after a step failure (server text, never shown verbatim)',
      details: { staging_id: STAGING_ID, removed_with_work: rows },
    }
  }

  it('[RED] row A — the only count is the import\'s own team place: the plain undone lead, not "used or changed"', async () => {
    await openUndoneWith([removedRow('a-new-1', 'Writer', [0, 0, 0, 1, 0])])
    expect(await screen.findByText(UNDONE_LEAD), 'the plain undone lead is shown').toBeInTheDocument()
    expect(screen.queryByText(WORK_REMOVED_LEAD), 'the work-removed lead is absent').toBeNull()
    expect(screen.queryByText(/had already been used or changed/), 'no copy of the work claim in other words').toBeNull()
  })

  it('[RED] row B — the only count is chats kept because shared: the plain undone lead', async () => {
    await openUndoneWith([removedRow('a-new-1', 'Writer', [0, 2, 0, 0, 0])])
    expect(await screen.findByText(UNDONE_LEAD), 'the plain undone lead is shown').toBeInTheDocument()
    expect(screen.queryByText(WORK_REMOVED_LEAD), 'the work-removed lead is absent').toBeNull()
    expect(screen.queryByText(/had already been used or changed/), 'no copy of the work claim in other words').toBeNull()
  })

  it('[guard] row C — a chat was deleted: the work-removed lead (the positive control for rows A and B)', async () => {
    await openUndoneWith([removedRow('a-new-1', 'Writer', [1, 0, 0, 0, 0])])
    expect(await screen.findByText(WORK_REMOVED_LEAD), 'the work-removed lead is shown').toBeInTheDocument()
    expect(screen.queryByText(UNDONE_LEAD), 'the plain lead is absent').toBeNull()
  })

  it('[guard] row D — every count zero: the plain undone lead (already true; the switch must stay)', async () => {
    await openUndoneWith([removedRow('a-new-1', 'Writer', [0, 0, 0, 0, 0])])
    expect(await screen.findByText(UNDONE_LEAD), 'the plain undone lead is shown').toBeInTheDocument()
    expect(screen.queryByText(WORK_REMOVED_LEAD), 'the work-removed lead is absent').toBeNull()
  })
})

describe('instrument controls', () => {
  it('[instrument] axe reports image-alt for an image without alternative text', async () => {
    const { container } = render(<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" />)
    const violations = await axeViolations(container)
    expect(violations.filter((line) => line.startsWith('image-alt')), 'axe sees a missing alt text in this jsdom setup').toHaveLength(1)
  }, 30_000)

  it('[instrument] the order and interactive-element probes see the real Back and Import buttons', async () => {
    await openStep('confirm', 1)
    const back = screen.getByRole('button', { name: 'Back' })
    const importButton = screen.getByRole('button', { name: 'Import' })
    expect(isBefore(back, importButton), 'Back comes before Import').toBe(true)
    expect(isBefore(importButton, back), 'Import does not come before Back').toBe(false)
    expect(
      importButton.parentElement!.querySelectorAll(INTERACTIVE),
      'the interactive-element selector finds the buttons of the real Confirm step',
    ).not.toHaveLength(0)
  })

  it('[instrument] the callout, hidden and aria-hidden probes see their markup', () => {
    render(
      <Callout>
        <CalloutDescription>probe notice</CalloutDescription>
      </Callout>,
    )
    expect(
      screen.getByText('probe notice').closest('[data-slot="callout"]'),
      'the callout probe matches the markup of the real Callout component',
    ).not.toBeNull()
    render(
      <div aria-hidden="true">
        <p hidden>probe hidden</p>
      </div>,
    )
    const hidden = screen.getByText('probe hidden')
    expect(hidden, 'toBeVisible rejects a hidden element').not.toBeVisible()
    expect(hidden.closest('[aria-hidden="true"]'), 'the aria-hidden probe finds the hidden region').not.toBeNull()
  })

  // The apply double reads the screen at the moment the request arrives. One
  // agent has no loss warning, so the two rows put the text on screen
  // themselves, or leave it out, to show the probe can answer both ways.
  async function warningSeenAtApply(textOnScreen: boolean): Promise<boolean[]> {
    const { network } = await openStep('confirm', 1, { hold: true })
    expect(network.applyBodies, 'showing the Confirm step sends no apply request').toHaveLength(0)
    if (textOnScreen) render(<p>{LOSS_WARNING}</p>)
    const importButton = screen.getByRole('button', { name: 'Import' })
    await waitFor(() => expect(importButton).toBeEnabled())
    await act(async () => {
      fireEvent.click(importButton)
    })
    await waitFor(() => expect(network.applyBodies).toHaveLength(1))
    const seen = [...network.lossWarningOnScreenAtApply]
    network.release()
    await screen.findByText('Writer was added to General.')
    return seen
  }

  it('[instrument] the apply double reports false when the loss warning text is not on screen at the request', async () => {
    expect(await warningSeenAtApply(false)).toEqual([false])
  })

  it('[instrument] the apply double reports true when the loss warning text is on screen at the request', async () => {
    expect(await warningSeenAtApply(true)).toEqual([true])
  })
})
