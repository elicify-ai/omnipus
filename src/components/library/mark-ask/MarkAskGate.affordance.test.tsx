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
// The stage-1 OfficePreview component this mounts into is LANDED
// (dac145252): these rows are behaviour-red, not import-red — today the
// component renders and the control simply does not exist. The edition is
// faked at the one seam the SPA reads it from: the ['app-state'] TanStack
// query over fetchAppState (AppStateIdentity.edition is the only edition
// field the UI reads — contracts/components/schemas/AppStateIdentity.yaml).
//
// Non-Office preview kinds (pdf, html, md, …) never mount OfficePreview at
// all — libraryPreviewKind.ts routes them elsewhere, and that mapping's
// landed coverage is libraryPreviewKind.test.ts. The M-T02 "other kinds show
// nothing" row is therefore that routing plus the rows below (the control
// exists ONLY inside the Office preview chrome).
//
// Assumed names the stage-4 implementer must match (listed in the lane C
// report): the control's accessible name contains "Mark & ask".

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { OfficePreview } from '@/components/library/preview/OfficePreview'
import type { AppState, LibraryEntry } from '@/lib/api'

vi.mock('@/lib/api', async () => {
  const actual = await vi.importActual<typeof import('@/lib/api')>('@/lib/api')
  return {
    ...actual,
    fetchAppState: vi.fn(),
    // Never-resolving byte fetch: the render frame stays in its loading
    // state, which is all these rows need — no bytes, no worker, no canvas.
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

function renderPreview(entry: LibraryEntry) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={queryClient}>
      <OfficePreview workspaceId="ws-1" entry={entry} onDownload={vi.fn()} />
    </QueryClientProvider>,
  )
}

function queryMarkAskControl() {
  return screen.queryByRole('button', { name: /mark\s*(&|and)\s*ask/i })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('Mark & ask affordance — M-2 office kinds × M-1 edition gate', () => {
  it('M-T01: shows the control on the desktop edition (docx open)', () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('plan.docx'))
    expect(queryMarkAskControl()).not.toBeNull()
  })

  it('M-T01: shows the control on the hosted edition (pptx open)', () => {
    mockFetchAppState.mockResolvedValue(appState('hosted'))
    renderPreview(makeEntry('deck.pptx'))
    expect(queryMarkAskControl()).not.toBeNull()
  })

  it('M-T02: shows the control for an .xlsx entry too (all three office kinds)', () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('book.xlsx'))
    expect(queryMarkAskControl()).not.toBeNull()
  })

  it('M-T01/AS-M4: the open-source (core) edition shows no Mark & ask control anywhere', () => {
    mockFetchAppState.mockResolvedValue(appState('core'))
    renderPreview(makeEntry('plan.docx'))
    expect(queryMarkAskControl()).toBeNull()
  })

  it('M-T01: while the edition is not yet known the control is hidden (fail closed)', () => {
    // fetchAppState never resolves: the gate must not flash the control on
    // before the state arrives (the Sidebar localOnly posture, inverted).
    mockFetchAppState.mockReturnValue(new Promise<AppState>(() => {}))
    renderPreview(makeEntry('plan.docx'))
    expect(queryMarkAskControl()).toBeNull()
  })

  it('M-17/M-T15: the office preview grows no edit, save, filter or sort affordance (view-only is structural)', () => {
    mockFetchAppState.mockResolvedValue(appState('desktop'))
    renderPreview(makeEntry('plan.docx'))
    expect(screen.queryByRole('button', { name: /^(edit|save|filter|sort)\b/i })).toBeNull()
  })
})
