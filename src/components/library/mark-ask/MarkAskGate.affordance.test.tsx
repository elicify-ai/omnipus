// MarkAskGate.affordance.test.tsx — the Mark & ask affordance at the
// Office preview surface (epic #2054, part-stage4.md M-1 / M-2 / M-15
// (M-T01, M-T02, M-T15); AS-M4).
//
// Oracle: part-stage4.md M-2 — a single "Mark & ask" control in the Office
// preview's own chrome, rendered only when the entry's extension is exactly
// docx, xlsx or pptx (the `office` kind) AND the M-1 gate passes; M-1 — the
// gate renders on desktop/hosted, on no other edition, and NOT while the
// edition is unknown (fail closed, the inverted `localOnly` posture of
// Sidebar.tsx::ASSET_ITEMS); AS-M4 — on the open-source edition no control
// exists anywhere; M-15/M-T15 — marking adds no edit/save/filter affordance
// (view-only is structural, M-17).
//
// HARNESS (two requirements the first run of this file exposed):
// 1. The control renders through PreviewHeaderPortal, which renders NOTHING
//    without a PreviewHeaderSlotProvider slot (previewHeaderSlot.tsx — by
//    design: hosts that reuse the preview outside the pane show no stray
//    toolbar). The harness mirrors the pane (LibraryPreviewPane.tsx wraps the
//    body in the provider) the same way LibraryPdfPreview.test.tsx does:
//    a SlotHarness holding the slot element in STATE (callback ref) so
//    consumers re-render once it exists.
// 2. The edition gate resolves asynchronously (the ['app-state'] query over
//    fetchAppState). Presence rows await the control; absence rows wait past
//    the point where a gated-in edition would have rendered it (the query has
//    started, then an act() flush), so the absence is a REAL absence, not
//    harness blindness — a synchronous query asserted null under EVERY
//    edition, which made AS-M4's row a false green.
//
// The edition is faked at the one seam the SPA reads it from: the
// ['app-state'] TanStack query over fetchAppState (AppStateIdentity.edition
// is the only edition field the UI reads —
// contracts/components/schemas/AppStateIdentity.yaml).
//
// The stage-1 OfficePreview component this mounts into is LANDED
// (dac145252) and the landed OfficeRenderFrame mounts <MarkAsk> next to the
// render frame. Until that mount commit is on the landing branch, the three
// "shows" rows cannot pass ANYWHERE (nothing in the committed tree mounts
// the control) — so this file stays with its author and is pushed together
// with the mount (landing-trains rule: the failing test goes in with its
// fix, not ahead of it).
//
// Non-Office preview kinds (pdf, html, md, …) never mount OfficePreview at
// all — libraryPreviewKind.ts routes them elsewhere, and that mapping's
// landed coverage is libraryPreviewKind.test.ts. The M-T02 "other kinds show
// nothing" row is therefore that routing plus the rows below (the control
// exists ONLY inside the Office preview chrome).
//
// Assumed names the stage-4 implementer must match (listed in the lane C
// report): the control's accessible name contains "Mark & ask".

import { useState } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, act } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { OfficePreview } from '@/components/library/preview/OfficePreview'
import { PreviewHeaderSlotProvider } from '@/components/library/preview/previewHeaderSlot'
import type { AppState, LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    fetchAppState: vi.fn(),
    // Never-resolving byte fetch: the render frame stays in its loading
    // state, which is all these rows need — no bytes, no worker, no canvas.
    // The control still renders (disabled until the frame draws — the
    // gate, not the frame, decides presence), so presence is assertable.
    downloadLibraryFileVersioned: vi.fn(() => new Promise<never>(() => {})),
  }
})

import { fetchAppState } from '@/lib/api'

const mockFetchAppState = vi.mocked(fetchAppState)

function appState(edition: 'core' | 'desktop' | 'hosted'): AppState {
  // Required fields per the generated AppState/AppStateIdentity schemas.
  return { onboarding_complete: true, identity: { mode: 'local', edition, signed_in: true } }
}

function makeEntry(name: string): LibraryEntry {
  return {
    name,
    path: `reports/q4/${name}`,
    is_dir: false,
    is_hidden: false,
    size: 1000,
    modified_at: '2026-12-03T08:00:00Z',
    is_text_editable: false,
  }
}

// The pane's harness posture (see LibraryPdfPreview.test.tsx): the slot
// element is held in state so the portal's consumers re-render once it
// exists. This file does not resetModules, so the provider import is stable.
function SlotHarness({ children }: { children: React.ReactNode }) {
  const [slot, setSlot] = useState<HTMLElement | null>(null)
  return (
    <div>
      <div ref={setSlot} data-testid="lane-c-header-slot" />
      <PreviewHeaderSlotProvider slot={slot}>{children}</PreviewHeaderSlotProvider>
    </div>
  )
}

function renderPreview(entry: LibraryEntry) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={queryClient}>
      <SlotHarness>
        <OfficePreview workspaceId="ws-1" entry={entry} onDownload={vi.fn()} />
      </SlotHarness>
    </QueryClientProvider>,
  )
}

function queryMarkAskControl() {
  return screen.queryByRole('button', { name: /mark\s*(&|and)\s*ask/i })
}

// Wait past the point where a gated-in edition would have rendered the
// control: the app-state query has started, then an act() flush lets the
// resolved edition re-render. The sibling presence rows prove this wait is
// the same one under which the control DOES appear — so an absence asserted
// after it is a real absence.
async function flushGateQuery(): Promise<void> {
  await waitFor(() => expect(mockFetchAppState).toHaveBeenCalledTimes(1))
  await act(async () => {})
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('Mark & ask affordance — M-2 office kinds × M-1 edition gate', () => {
  it('M-T01: shows the control on the desktop edition (docx open)', async () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('plan.docx'))
    // findByRole also enforces the M-2 "a SINGLE control" property: RTL
    // throws if more than one element matched.
    expect(await screen.findByRole('button', { name: /mark\s*(&|and)\s*ask/i })).not.toBeNull()
  })

  it('M-T01: shows the control on the hosted edition (pptx open)', async () => {
    mockFetchAppState.mockResolvedValue(appState('hosted'))
    renderPreview(makeEntry('deck.pptx'))
    expect(await screen.findByRole('button', { name: /mark\s*(&|and)\s*ask/i })).not.toBeNull()
  })

  it('M-T02: shows the control for an .xlsx entry too (all three office kinds)', async () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('book.xlsx'))
    // DELIBERATELY RED (lane A2 driver): OfficePreview routes .xlsx to the
    // in-page XlsxPreview (a0d3121e1, WIP), which mounts no MarkAsk yet —
    // nothing reports the viewer's cell selection to mark with, so the gate
    // query never even starts and M-2's "all three kinds" is unmet. The
    // assertion is the same findByRole as the passing sibling rows, so the
    // failure names the missing control (not a harness wait), and the row
    // goes green by itself when A2 mounts MarkAsk with the excelSelection
    // seam. Spec M-2 pins all three kinds; the row stays. The longer
    // timeout absorbs XlsxPreview's lazy() chunk import.
    await screen.findByRole('button', { name: /mark\s*(&|and)\s*ask/i }, { timeout: 5000 })
  })

  it('M-T01/AS-M4: the open-source (core) edition shows no Mark & ask control anywhere', async () => {
    mockFetchAppState.mockResolvedValue(appState('core'))
    renderPreview(makeEntry('plan.docx'))
    await flushGateQuery()
    expect(queryMarkAskControl()).toBeNull()
  })

  it('M-T01: while the edition is not yet known the control is hidden (fail closed)', async () => {
    // fetchAppState never resolves: the gate must not flash the control on
    // before the state arrives (the Sidebar localOnly posture, inverted).
    mockFetchAppState.mockReturnValue(new Promise<AppState>(() => {}))
    renderPreview(makeEntry('plan.docx'))
    await flushGateQuery()
    expect(queryMarkAskControl()).toBeNull()
  })

  it('M-17/M-T15: the office preview grows no edit, save, filter or sort affordance (view-only is structural)', async () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('plan.docx'))
    // Contrast first: the gated-in control IS present (the sibling row
    // awaits the same way), so the absence below is measured where an
    // affordance could actually render — not in a harness where nothing
    // renders at all.
    await screen.findByRole('button', { name: /mark\s*(&|and)\s*ask/i })
    expect(screen.queryByRole('button', { name: /^(edit|save|filter|sort)\b/i })).toBeNull()
  })
})
