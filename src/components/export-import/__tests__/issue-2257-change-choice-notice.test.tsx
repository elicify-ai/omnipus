// #2257 repair: the Download step's healthy Change choice button must go back
// to the Export (choose) step WITHOUT the stale notice. The notice's contract
// (ExportPickScreen EXPORT_STALE_NOTICE: "Your items changed since you pressed
// Export. Check your choice and press Export again.") is that the items changed
// since Export — so only a genuinely unusable plan may show it. The report that
// found #2257 shows the healthy path with one plan POST 201 and one plan GET
// 200, yet the warning appeared. Expected values here come from that contract,
// not from observed output.
//
// The genuine stale half (409 plan_stale -> the exact notice) is asserted in
// the same file as the control case: it must keep its notice, and its pass in
// the same RED run shows the instrument can see the notice when it is present.
//
// Real: route component, ExportWizard, ExportChosenScreen, ExportDownloadStep,
// the chosen/selection flow, navigation state. Doubles: the router's
// useSearch/useNavigate seams and the packages API module (getPackageCatalog,
// createPackageExportPlan, getPackageExportPlan) — the same seams
// b2-back.test.tsx uses.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, within, cleanup } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import { exportCatalog } from '../../../../tests/helpers/export-chosen-fixture'
import { EXPORT_STALE_NOTICE } from '../ExportPickScreen'
import type { PackageExportPlan } from '@/lib/api/generated/openapi-types'

let mockSearch: Record<string, string | undefined> = {}
const { navigateSpy, mockCatalog, mockPlanCreate, mockPlanRead } = vi.hoisted(() => ({
  navigateSpy: vi.fn(),
  mockCatalog: vi.fn(),
  mockPlanCreate: vi.fn(),
  mockPlanRead: vi.fn(),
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

const PLAN_ID = '11111111-1111-4111-8111-000000022257'

// A plan the server still holds, within its lifetime, with nothing left out:
// the healthy state the repro pressed Change choice in.
function healthyPlan(): PackageExportPlan {
  return {
    plan_id: PLAN_ID,
    created_at: new Date(Date.now() - 60_000).toISOString(),
    expires_at: new Date(Date.now() + 29 * 60_000).toISOString(),
    scope: 'pick',
    elements: [],
    left_out: [],
    needs_secrets: [],
    disclosures: [],
    file_name: 'omnipus-3-agents-2026-12-31.omnpkg',
    size_estimate_bytes: 2048,
  }
}

function renderPage() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(
    <QueryClientProvider client={client}>
      <Component />
    </QueryClientProvider>,
  )
}

async function tickDialogAgent(dialog: HTMLElement, name: RegExp) {
  await act(async () => {
    fireEvent.click(within(dialog).getByRole('checkbox', { name }))
  })
}

async function chooseThreeAndExport() {
  fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
  const dialog = await screen.findByRole('dialog', { name: 'Add to export' })
  for (const name of [/Coder/, /Helper/, /Writer/]) await tickDialogAgent(dialog, name)
  fireEvent.click(within(dialog).getByRole('button', { name: 'Add 3 items' }))
  expect(screen.getByRole('heading', { name: 'Chosen (3)' }), 'setup: three chosen before Export').toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Export' }))
}

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockCatalog.mockReset().mockResolvedValue(exportCatalog())
  mockPlanCreate.mockReset()
  mockPlanRead.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  sessionStorage.clear()
})

describe('#2257: Change choice on a good plan must not show the stale notice', () => {
  it('healthy plan: choose -> Export -> Download -> Change choice returns to Choose with the items kept and WITHOUT the stale notice', async () => {
    mockPlanCreate.mockResolvedValue({ plan_id: PLAN_ID })
    mockPlanRead.mockResolvedValue(healthyPlan())
    renderPage()
    await chooseThreeAndExport()

    // The Download step read the plan fine: "Your file is ready" and the
    // healthy Change choice button (#1094 FE2 screen).
    expect(await screen.findByRole('heading', { name: 'Your file is ready' })).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: 'Change choice' }))

    // Back on the choose step with the three items still chosen. The list and
    // heading settle first: on the unfixed code the notice renders in the same
    // commit as this list, so the absence check below cannot pass vacuously.
    expect(await screen.findByRole('list', { name: 'Chosen items' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    expect(screen.queryByText(EXPORT_STALE_NOTICE)).not.toBeInTheDocument()
    expect(mockPlanRead, 'the way back reads no plan again').toHaveBeenCalledTimes(1)
  })

  it('genuine stale: a 409 plan_stale plan read still returns to Choose WITH the exact stale notice', async () => {
    mockSearch = { wizard: 'export', step: 'download', plan_id: PLAN_ID }
    mockPlanRead.mockRejectedValue(new ApiError(409, 'stale', { code: 'plan_stale' }))
    renderPage()

    expect(await screen.findByText(EXPORT_STALE_NOTICE, { exact: true })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: /^Export$/ })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  })
})
