// RED test for gate finding D1 (fe report finding 1, docs report F1): the
// Download step of the export wizard saves only the FIRST reviewed agent.
//
// Oracle: the delta spec rows B2A-01 / B2A-07 with the docs promise
// (docs/export-import.md): "Export saves 1 to 50 agents as one bundle"; step
// 5 "several agents are saved as `omnipus-<number>-agents-<date>.omnpkg`".
// The person reviews every agent the review lists (B2A-02: one element per
// agent); the download that ends that review must ask the server for the same
// selection, and the browser saves the file under the name the server hands
// it in the download answer's Content-Disposition (the name carrier B2A-05
// pins on the Go side: packages_b2_plan_test.go). Every expected value below
// is derived from those rows, never read off the running code.
//
// Unit boundary: the whole wizard is real (Choose -> Review -> Download);
// the plan POST and the plan reads are doubled at the api-function boundary
// (data reads, the same boundary ExportReviewStep.test.tsx uses), while the
// export POST runs through the REAL exportPackage over a fetch double, so
// the request body and the Content-Disposition handling — the two things
// this file asserts — are observed, not asserted from a mock's own answer.
//
// The plan fixture is parsed against the generated PackageExportPlan schema
// (B2A-24): a fixture the contract refuses is a harness bug, not a red.
//
//   [RED]    fails on the base for the stated reason (the POST body holds
//            one id — the first element only).
//   [guard]  passes on the base and pins the one-agent rule B2 keeps.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'
import { PackageExportPlan as PackageExportPlanSchema } from '@/lib/api/generated/schemas'
import type { PackageExportPlan } from '@/lib/api/packages'

let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, mockAgents, mockWorkspaces, mockPlanCreate, mockPlanRead, exportFetch } = vi.hoisted(() => ({
  navigateSpy: vi.fn(),
  mockAgents: vi.fn(),
  mockWorkspaces: vi.fn(),
  mockPlanCreate: vi.fn(),
  mockPlanRead: vi.fn(),
  exportFetch: vi.fn(),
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
}))

// The plan POST and the plan reads are doubled; exportPackage stays REAL so
// the export request's body and the saved name are observed on the transport.
vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  createPackageExportPlan: mockPlanCreate,
  getPackageExportPlan: mockPlanRead,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

interface RosterAgent {
  id: string
  name: string
  type: string
  locked: boolean
  description: string
}

// Three own agents. Alphabetical name order equals the tick order below
// (Coder, Helper, Writer), so the review's elements (name order, B2A-05) and
// the chosen order agree and the request order is readable either way.
const roster: RosterAgent[] = [
  { id: 'a-coder', name: 'Coder', type: 'subagent_3p', locked: false, description: 'codes things' },
  { id: 'a-helper', name: 'Helper', type: 'Subagent', locked: false, description: 'helps out' },
  { id: 'a-writer', name: 'Writer', type: 'Main', locked: false, description: 'writes things' },
]

const PLAN_ID = '11111111-1111-4111-8111-0000000000d1'

// The review the server answers for the chosen agents: one element per agent
// in name order (B2A-05). Created one minute ago, valid for exactly the
// spec's 30-minute lifetime from creation (the same clock rule the B1 review
// tests pin: CHECK F07). One Date.now() call, so the interval is exact.
const planCreated = Date.now() - 60_000
const planExpiry = new Date(planCreated + 30 * 60_000).toISOString()

function planOf(ids: string[], names: string[], kinds: PackageExportPlan['elements'][number]['kind'][]): PackageExportPlan {
  const plan: PackageExportPlan = {
    plan_id: PLAN_ID,
    created_at: new Date(planCreated).toISOString(),
    expires_at: planExpiry,
    scope: 'agents',
    elements: ids.map((id, i) => ({
      type: 'agent',
      source_id: id,
      name: names[i],
      kind: kinds[i],
      files: [
        { path: `omnipus/agents/${id}/agent.json`, size: 1200 },
        { path: `omnipus/agents/${id}/SOUL.md`, size: 2000 },
      ],
      bytes: 3200,
    })),
    left_out: [],
    needs_secrets: [],
    disclosures: [],
    file_name: 'omnipus-3-agents-2026-12-02.omnpkg',
  }
  PackageExportPlanSchema.parse(plan) // a fixture the contract refuses is a harness bug
  return plan
}

const THREE_PLAN = planOf(
  ['a-coder', 'a-helper', 'a-writer'],
  ['Coder', 'Helper', 'Writer'],
  ['external_worker', 'worker', 'main'],
)
const ONE_PLAN = planOf(['a-writer'], ['Writer'], ['main'])

/**
 * The download double. It answers POST …/packages/export like the server does:
 * the bundle bytes with a Content-Disposition naming the saved file. Every
 * caller MUST pass a disposition name that differs from the plan fixture's
 * file_name (omnipus-3-agents-2026-12-02.omnpkg), so a pass proves the saved
 * name came from the disposition — the only source the brief and B2A-05 give
 * the browser — and never from the plan. (The three-agent guard once served
 * the plan's own name; CHECK's gate-1 finding: a mutant that saved the plan's
 * file_name for multi-agent downloads passed it.)
 */
function serveExport(fileName: string, bytes: Uint8Array) {
  const bodies: string[] = []
  exportFetch.mockImplementation(async (url: unknown, init?: RequestInit) => {
    const u = String(url)
    if (u.endsWith('/packages/export')) {
      bodies.push(String(init?.body))
      // An ArrayBuffer body: a plain Uint8Array is not BodyInit to tsc, and
      // undici's Response brand-checks its bodies, so a jsdom Blob is not one
      // either at runtime.
      return new Response(bytes.buffer as ArrayBuffer, {
        status: 200,
        headers: {
          'Content-Type': 'application/octet-stream',
          'Content-Disposition': `attachment; filename="${fileName}"`,
        },
      })
    }
    throw new Error(`unexpected fetch in test: ${u}`)
  })
  return { bodies }
}

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockAgents.mockReset().mockResolvedValue(roster)
  mockWorkspaces.mockReset().mockResolvedValue([])
  mockPlanCreate.mockReset()
  mockPlanRead.mockReset()
  exportFetch.mockReset()
  // The transport's fetch goes through the double, so the real exportPackage
  // is observed on the wire (the same boundary the import wizard tests use).
  vi.spyOn(globalThis, 'fetch').mockImplementation(((url: RequestInfo | URL, init?: RequestInit) =>
    exportFetch(url, init)) as unknown as typeof fetch)
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
  document.cookie = 'csrf=b2-download-test; path=/'
})

afterEach(() => {
  vi.restoreAllMocks()
  document.cookie = 'csrf=; max-age=0; path=/'
  document.cookie = '__Host-csrf=; max-age=0; path=/'
  sessionStorage.clear()
})

// The wizard mounts under the PRODUCTION mutation defaults, as the other
// wizard tests do.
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

async function tick(name: RegExp) {
  await act(async () => {
    fireEvent.click(screen.getByRole('checkbox', { name }))
  })
}

/** Chooses agents, reviews them, and presses Download on the review. */
async function downloadFromReview(ticks: RegExp[], plan: PackageExportPlan, fileName: string, bytes: Uint8Array) {
  mockPlanCreate.mockResolvedValue({ plan_id: PLAN_ID })
  mockPlanRead.mockResolvedValue(plan)
  const network = serveExport(fileName, bytes)
  renderPage()
  await screen.findByRole('checkbox', { name: /Writer/ })
  for (const t of ticks) await tick(t)
  fireEvent.click(screen.getByRole('button', { name: 'Review' }))
  // The review step has rendered once its own Download action is on screen
  // (the agent names alone are ambiguous: the Choose list behind the
  // transition names the same agents).
  await screen.findByRole('button', { name: 'Download' })
  fireEvent.click(screen.getByRole('button', { name: 'Download' }))
  return network
}

describe('D1: Download saves every reviewed agent (B2A-07, B2A-01; docs omnipus-<N>-agents-<date>)', () => {
  it('[RED] three reviewed agents: the export POST carries all three ids in the chosen order', async () => {
    const { bodies } = await downloadFromReview(
      [/Coder/, /Helper/, /Writer/],
      THREE_PLAN,
      'omnipus-3-agents-2026-12-02.omnpkg',
      new Uint8Array(64),
    )
    await waitFor(() => expect(bodies, 'exactly one export request').toHaveLength(1))
    expect(
      JSON.parse(bodies[0]),
      'B2A-07: the export is the reviewed selection — every chosen id, in the chosen order',
    ).toEqual({ agent_ids: ['a-coder', 'a-helper', 'a-writer'] })
  })

  it('[guard] three reviewed agents: the saved file is named from the server\'s Content-Disposition', async () => {
    // Passes on the base (exportPackage already takes the name from the
    // disposition). The names differ on purpose: the plan's file_name is
    // omnipus-3-agents-2026-12-02.omnpkg while the server answers
    // omnipus-3-agents-SERVER.omnpkg, so only the disposition name can pass —
    // an implementation that saved the plan's file_name for a multi-agent
    // export (CHECK gate-1 finding) goes red right here.
    await downloadFromReview(
      [/Coder/, /Helper/, /Writer/],
      THREE_PLAN,
      'omnipus-3-agents-SERVER.omnpkg',
      new Uint8Array(3200),
    )
    expect(await screen.findByText('Saved omnipus-3-agents-SERVER.omnpkg (3.1 KB).')).toBeInTheDocument()
  })

  it('[guard] one agent keeps the B1 rule: the POST carries that agent and the saved name is the server\'s', async () => {
    await downloadFromReview([/Writer/], ONE_PLAN, 'Writer.omnpkg', new Uint8Array(3200))
    await screen.findByText('Saved Writer.omnpkg (3.1 KB).')
    await waitFor(() => expect(exportFetch).toHaveBeenCalledTimes(1))
    const init = exportFetch.mock.calls[0][1] as RequestInit
    expect(JSON.parse(String(init.body)), 'the one-agent request is unchanged').toEqual({ agent_ids: ['a-writer'] })
  })
})
