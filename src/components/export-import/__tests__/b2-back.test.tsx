// D2's same intent, re-aimed by CA ruling 177: a successful plan POST, a
// failed plan read, then the way back must keep EVERY chosen item. Wireframe
// B/ruling 172 cuts Review from the click path: Chosen -> Download ->
// Change choice -> Chosen. No typed step=review setup and no screen mock.
// Real route, wizard, controls and selection; only the network edge is doubled.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { shouldRetryMutation, mutationRetryDelay } from '@/lib/queryClient'
import { ApiError } from '@/lib/api-error'
import { exportCatalog } from '../../../../tests/helpers/export-chosen-fixture'

let mockSearch: Record<string, string | undefined> = {}
const { navigateSpy, mockCatalog, mockPlanCreate, mockPlanRead } = vi.hoisted(() => ({
  navigateSpy: vi.fn(), mockCatalog: vi.fn(), mockPlanCreate: vi.fn(), mockPlanRead: vi.fn(),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  createFileRoute: () => (opts: Record<string, unknown>) => ({ ...opts, useSearch: () => mockSearch }),
  useNavigate: () => navigateSpy,
}))
vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageCatalog: mockCatalog,
  createPackageExportPlan: mockPlanCreate,
  getPackageExportPlan: mockPlanRead,
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

const PLAN_ID = '11111111-1111-4111-8111-0000000000b2'
// Original D2 error oracle (B1 code-text table); no package code on this 503.
const READ_FAILED_TEXT = 'Omnipus could not be reached. Check the connection and try again.'

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockCatalog.mockReset().mockResolvedValue(exportCatalog())
  mockPlanCreate.mockReset()
  mockPlanRead.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})
afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear() })

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: shouldRetryMutation, retryDelay: mutationRetryDelay } },
  })
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<QueryClientProvider client={client}><Component /></QueryClientProvider>)
}
async function tick(dialog: HTMLElement, name: RegExp) {
  await act(async () => { fireEvent.click(within(dialog).getByRole('checkbox', { name })) })
}

describe('D2: Back from a plan read failure keeps the chosen items (Chosen / Change choice)', () => {
  it('[RED] three chosen agents, the review POST answers, the plan GET fails, Change choice: the same three are chosen', async () => {
    mockPlanCreate.mockResolvedValue({ plan_id: PLAN_ID })
    mockPlanRead.mockRejectedValue(new ApiError(503, 'service unavailable'))
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add to export' })
    for (const name of [/Coder/, /Helper/, /Writer/]) await tick(dialog, name)
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add 3 items' }))
    expect(screen.getByRole('heading', { name: 'Chosen (3)' }), 'fixture: three chosen before the plan').toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    expect(await screen.findByText(READ_FAILED_TEXT)).toBeInTheDocument()
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
    expect(mockPlanCreate).toHaveBeenCalledWith({ scope: 'pick', agent_ids: ['a-coder', 'a-helper', 'a-writer'], roots: [], exclude: [], types: [] })
    expect(mockPlanRead).toHaveBeenCalledTimes(1)
    expect(mockPlanRead).toHaveBeenCalledWith(PLAN_ID)

    fireEvent.click(screen.getByRole('button', { name: 'Change choice' }))
    const chosen = await screen.findByRole('list', { name: 'Chosen items' })
    expect(within(chosen).getAllByRole('listitem').map((r) => within(r).getByText(/^(Coder|Helper|Writer)$/).textContent)).toEqual(['Coder', 'Helper', 'Writer'])
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled())
    expect(mockPlanCreate, 'returning never resends the plan').toHaveBeenCalledTimes(1)
  })
})
