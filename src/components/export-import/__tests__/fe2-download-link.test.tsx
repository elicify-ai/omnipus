/**
 * fe2-download-link.test.tsx — the export Download step as a plain link
 * (#1094 FE2, FE1's plan D1 = A).
 *
 * Oracles:
 * - spec-base Part 3 "Download step" (r-fix5 line 685) and I26/K27/I34: the page
 *   offers a plain link to GET /packages/export/plan/{plan_id}/file that opens in
 *   a new tab: no `download` attribute, no scripted fetch, no copy of the file in
 *   the page. It shows the file name and the size estimate. An unknown, expired
 *   or changed plan is 409 plan_stale.
 * - wireframe v2 screen 3: "Preparing your file…" with "A large file can take a
 *   few minutes before your browser shows the download." (no percentage, no
 *   Cancel), then "Your file is ready", "<file> · about <size>", **Download
 *   file**, **Change choice**, the box "Left out of the file", and "If nothing
 *   appears in your browser's download list after a few minutes, press Download
 *   file again."
 * - FE1's prop shape (lead, D1 = A) with #2257's split: planId; onStale
 *   (plan_stale, plan expired or gone — the parent shows the stale notice on
 *   this path only); onChangeChoice (the Back button = Change choice, on the
 *   ready page and on the read-error page: the way back without the stale
 *   notice); onExportAnother; onDone.
 *
 * The network edge is mocked: getPackageExportPlan (FE1's packages.ts). The
 * file address comes from FE1's real exportPlanFileUrl, so the link is checked
 * against the address the app really builds (#1094 FE2 integrity pass C4).
 */

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import type { PackageExportPlan } from '@/lib/api/generated/openapi-types'

const { mockPlanRead, mockExport } = vi.hoisted(() => ({
  mockPlanRead: vi.fn(),
  mockExport: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageExportPlan: mockPlanRead,
  exportPackage: mockExport,
}))

import { ExportDownloadStep } from '../ExportDownloadStep'

const PLAN_ID = '0b5f7a3e-2c1d-4e8f-9a6b-7c5d4e3f2a1b'
const FILE_HREF = `/api/v1/packages/export/plan/${PLAN_ID}/file`

function plan(over: Partial<PackageExportPlan> = {}): PackageExportPlan {
  return {
    plan_id: PLAN_ID,
    created_at: new Date(Date.now() - 60_000).toISOString(),
    expires_at: new Date(Date.now() + 29 * 60_000).toISOString(),
    scope: 'pick',
    elements: [],
    left_out: [
      {
        type: 'agent_memory',
        reason: 'link',
        message: '1 memory file that is damaged, so it stays here.',
        items: ['notes/2026-11-03.md'],
        source_id: 'a-writer',
      },
      {
        type: 'skill',
        reason: 'builtin_skill',
        message: 'Built-in skills, which are on every install.',
        items: ['web-search'],
      },
    ],
    needs_secrets: [],
    disclosures: [],
    file_name: 'omnipus-export-2026-12-03.omnpkg',
    size_estimate_bytes: Math.round(1.4 * 1024 * 1024 * 1024),
    ...over,
  }
}

function renderStep() {
  const onStale = vi.fn()
  const onChangeChoice = vi.fn()
  const onExportAnother = vi.fn()
  const onDone = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ExportDownloadStep
        planId={PLAN_ID}
        onStale={onStale}
        onChangeChoice={onChangeChoice}
        onExportAnother={onExportAnother}
        onDone={onDone}
      />
    </QueryClientProvider>,
  )
  return { onStale, onChangeChoice, onExportAnother, onDone }
}

let fetchSpy: ReturnType<typeof vi.spyOn>
beforeEach(() => {
  vi.clearAllMocks()
  fetchSpy = vi.spyOn(globalThis, 'fetch')
})
afterEach(() => fetchSpy.mockRestore())

describe('Download step: waiting', () => {
  it('while the plan is read shows only the waiting lines: no link, no percentage, no Cancel', () => {
    mockPlanRead.mockReturnValue(new Promise(() => {}))
    renderStep()
    expect(screen.getByText('Preparing your file…')).toBeInTheDocument()
    expect(screen.getByText('A large file can take a few minutes before your browser shows the download.')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Cancel/ })).not.toBeInTheDocument()
    expect(screen.queryByText(/%/)).not.toBeInTheDocument()
    expect(mockPlanRead).toHaveBeenCalledWith(PLAN_ID)
  })
})

describe('Download step: ready', () => {
  it('shows the file name, the size estimate and a plain new-tab link to the file route', async () => {
    mockPlanRead.mockResolvedValue(plan())
    renderStep()
    expect(await screen.findByRole('heading', { name: 'Your file is ready' })).toBeInTheDocument()
    expect(screen.getByText('omnipus-export-2026-12-03.omnpkg · about 1.4 GB')).toBeInTheDocument()

    const link = screen.getByRole('link', { name: 'Download file' })
    expect(link).toHaveAttribute('href', FILE_HREF)
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(link).not.toHaveAttribute('download')
    expect(screen.getByText("If nothing appears in your browser's download list after a few minutes, press Download file again.")).toBeInTheDocument()
  })

  it('pressing Download file sends nothing from the page (no export POST, no fetch of the file)', async () => {
    mockPlanRead.mockResolvedValue(plan())
    renderStep()
    const link = await screen.findByRole('link', { name: 'Download file' })
    fireEvent.click(link)
    expect(mockExport).not.toHaveBeenCalled()
    expect(fetchSpy).not.toHaveBeenCalled()
    expect(mockPlanRead).toHaveBeenCalledTimes(1)
  })

  it('lists what was left out, with the names concerned, in the server order', async () => {
    mockPlanRead.mockResolvedValue(plan())
    renderStep()
    const box = await screen.findByRole('region', { name: 'Left out of the file' })
    const rows = within(box).getAllByTestId('left-out-row')
    expect(rows).toHaveLength(2)
    expect(within(rows[0]).getByText('1 memory file that is damaged, so it stays here.')).toBeInTheDocument()
    expect(within(rows[0]).getByText('notes/2026-11-03.md')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Built-in skills, which are on every install.')).toBeInTheDocument()
    expect(within(rows[1]).getByText('web-search')).toBeInTheDocument()
  })

  it('with nothing left out shows no left-out box, and without a size estimate only the file name', async () => {
    mockPlanRead.mockResolvedValue(plan({ left_out: [], size_estimate_bytes: undefined }))
    renderStep()
    expect(await screen.findByText('omnipus-export-2026-12-03.omnpkg')).toBeInTheDocument()
    expect(screen.queryByText(/about/)).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Left out of the file' })).not.toBeInTheDocument()
  })

  it('Change choice goes back to the pick screen without the stale path; Export another and Done reach the page', async () => {
    mockPlanRead.mockResolvedValue(plan())
    const { onStale, onChangeChoice, onExportAnother, onDone } = renderStep()
    fireEvent.click(await screen.findByRole('button', { name: 'Change choice' }))
    // #2257: a Change choice press is the person's own way back, never a stale
    // detection — the wizard shows EXPORT_STALE_NOTICE only from onStale.
    expect(onChangeChoice).toHaveBeenCalledTimes(1)
    expect(onStale).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Export another' }))
    expect(onExportAnother).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(onDone).toHaveBeenCalledTimes(1)
  })
})

describe('Download step: the plan is no longer good', () => {
  it('a plan read answering 409 plan_stale goes back to the pick screen and shows no link', async () => {
    mockPlanRead.mockRejectedValue(new ApiError(409, 'stale', { code: 'plan_stale' }))
    const { onStale } = renderStep()
    await waitFor(() => expect(onStale).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  })

  it('a plan read answering 404 (the plan is gone) goes back to the pick screen', async () => {
    mockPlanRead.mockRejectedValue(new ApiError(404, 'gone'))
    const { onStale } = renderStep()
    await waitFor(() => expect(onStale).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  })

  it('a plan whose expiry time has passed goes back to the pick screen and shows no link', async () => {
    mockPlanRead.mockResolvedValue(plan({ expires_at: new Date(Date.now() - 1000).toISOString() }))
    const { onStale } = renderStep()
    await waitFor(() => expect(onStale).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('link', { name: 'Download file' })).not.toBeInTheDocument()
  })

  // #1094 FE2 integrity pass C3: the page goes back once per plan, even when
  // the parent renders the step again with a new onStale function.
  it.each([
    ['409 plan_stale', () => mockPlanRead.mockRejectedValue(new ApiError(409, 'stale', { code: 'plan_stale' }))],
    ['404', () => mockPlanRead.mockRejectedValue(new ApiError(404, 'gone'))],
    ['an expired plan', () => mockPlanRead.mockResolvedValue(plan({ expires_at: new Date(Date.now() - 1000).toISOString() }))],
  ] as const)('after %s it goes back once, not again when the parent renders the step again', async (_case, arrange) => {
    arrange()
    const first = vi.fn()
    const second = vi.fn()
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const step = (onStale: () => void) => (
      <QueryClientProvider client={client}>
        <ExportDownloadStep
          planId={PLAN_ID}
          onStale={onStale}
          onChangeChoice={vi.fn()}
          onExportAnother={vi.fn()}
          onDone={vi.fn()}
        />
      </QueryClientProvider>
    )
    const { rerender } = render(step(first))
    await waitFor(() => expect(first).toHaveBeenCalledTimes(1))
    rerender(step(second))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(first).toHaveBeenCalledTimes(1)
    expect(second).not.toHaveBeenCalled()
  })

  it('any other failed read says so, keeps Change choice, and Retry reads once more', async () => {
    mockPlanRead.mockRejectedValueOnce(new ApiError(500, 'boom')).mockResolvedValueOnce(plan())
    const { onStale, onChangeChoice } = renderStep()
    const alert = await screen.findByRole('alert')
    expect(screen.getByRole('button', { name: 'Change choice' })).toBeInTheDocument()
    expect(onStale).not.toHaveBeenCalled()
    // #2257: the read-error page's Change choice is the same way back — a 500
    // proves nothing about the plan, so it must not fire onStale either. The
    // button stands outside the alert (next to QueryErrorState), so it is
    // queried on the screen, not within the alert.
    fireEvent.click(screen.getByRole('button', { name: 'Change choice' }))
    expect(onChangeChoice).toHaveBeenCalledTimes(1)
    expect(onStale).not.toHaveBeenCalled()
    fireEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    expect(await screen.findByRole('link', { name: 'Download file' })).toHaveAttribute('href', FILE_HREF)
    expect(mockPlanRead).toHaveBeenCalledTimes(2)
  })
})
