// RED test for gate finding D2 (fe report finding 3): going Back from a
// Review whose plan read failed drops every tick.
//
// Oracle: the B1 back-navigation rule the delta carries forward with the
// changed screens (B2A-23, "the changed screens … meet the B1 Accessibility
// and Keyboard rules"; fe report: "B1's rule is 'Review → Choose keeps the
// chosen agent'. The success-path Back was updated to pass plan.elements ids;
// this branch was not."). ExportChooseStep hands the chosen ids to the
// wizard when the review POST answers; the wizard must keep them so that a
// Back from a review that failed to READ (the review POST succeeded, the
// plan GET failed with anything but a 404 — a 404 is the expired-review
// path, a different branch the B1 tests own) lands on Choose with the same
// ticks. Every expected value below derives from that rule, never from the
// running code.
//
// Unit boundary: the whole wizard is real (Choose -> Review -> Back ->
// Choose); the plan POST and the plan read are doubled at the api-function
// boundary (data reads, the same boundary ExportReviewStep.test.tsx uses).
// The refusal answer is a coded-free 503, the same non-404 failure shape the
// B1 download tests use for "the review is fine, the connection is not".
//
//   [RED]   fails on the base for the stated reason: Choose remounts with
//           no ticks (the error branch calls onBack() with no ids and the
//           wizard drops the ids the Choose step passed).
//   [guard] the 404 branch still sends Choose to the expired-review notice
//           path is already pinned by ExportDownloadStep.test.tsx and is not
//           repeated here.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'

let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, mockAgents, mockWorkspaces, mockPlanCreate, mockPlanRead } = vi.hoisted(() => ({
  navigateSpy: vi.fn(),
  mockAgents: vi.fn(),
  mockWorkspaces: vi.fn(),
  mockPlanCreate: vi.fn(),
  mockPlanRead: vi.fn(),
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

const roster: RosterAgent[] = [
  { id: 'a-coder', name: 'Coder', type: 'subagent_3p', locked: false, description: 'codes things' },
  { id: 'a-helper', name: 'Helper', type: 'Subagent', locked: false, description: 'helps out' },
  { id: 'a-writer', name: 'Writer', type: 'Main', locked: false, description: 'writes things' },
]

const PLAN_ID = '11111111-1111-4111-8111-0000000000b2'
// "Omnipus could not be reached." — the read-failed branch's text. Quoted
// from the wizard's own text table (packages.ts PACKAGE_TEXT.readFailed),
// which the r7 rows carry forward; the row uses it only to prove the Back
// pressed is the one the read-failed branch offers.
const READ_FAILED_TEXT = 'Omnipus could not be reached. Check the connection and try again.'

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockAgents.mockReset().mockResolvedValue(roster)
  mockWorkspaces.mockReset().mockResolvedValue([])
  mockPlanCreate.mockReset()
  mockPlanRead.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})

afterEach(() => {
  vi.restoreAllMocks()
  sessionStorage.clear()
})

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

describe('D2: Back from a Review whose plan read failed keeps the chosen ticks', () => {
  it('[RED] three chosen agents, the review POST answers, the plan GET fails, Back: the same three are ticked on Choose', async () => {
    mockPlanCreate.mockResolvedValue({ plan_id: PLAN_ID })
    // The review read fails with a server failure that is not a 404: the
    // review still exists, the connection to it does not. Never retried
    // (the review query pins retry:false), so the error branch shows.
    mockPlanRead.mockRejectedValue(new ApiError(503, 'service unavailable'))
    renderPage()
    await screen.findByRole('checkbox', { name: /Writer/ })
    for (const name of [/Coder/, /Helper/, /Writer/]) await tick(name)
    expect(screen.getByText('3 chosen'), 'fixture: three are ticked before the review').toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    // The read-failed branch is on screen: its Back is the button this row presses.
    expect(await screen.findByText(READ_FAILED_TEXT)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Back' }))

    // Choose again — the same step, reseeded from what the wizard kept.
    await screen.findByRole('button', { name: 'Review' })
    expect(screen.getByRole('checkbox', { name: /Coder/ }), 'Coder is still ticked').toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Helper/ }), 'Helper is still ticked').toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Writer/ }), 'Writer is still ticked').toBeChecked()
    expect(screen.getByText('3 chosen'), 'the count matches the kept ticks').toBeInTheDocument()
  })
})
