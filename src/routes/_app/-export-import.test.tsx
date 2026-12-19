// The /export-import route — spec order 17 (issue #1967 B1).
// Oracles: spec "Address (URL) state" table + Dataset D3 (search validation),
// US-1.4 (platform edition notice), the UI-states landing row, and the
// Machine-Verifiable row "platform mode → unavailable notice and zero
// /api/v1/packages/ requests".
//
// Mirrors -library.test.tsx's mocking approach: createFileRoute is stubbed
// with a fixed useSearch, and Route.options.validateSearch stays REAL so the
// URL table is exercised against the actual validator.
import React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { exportCatalog } from '../../../tests/helpers/export-chosen-fixture'

let mockSearch: Record<string, string | undefined> = {}

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    createFileRoute: () => (opts: { component: React.ComponentType; validateSearch?: (s: Record<string, unknown>) => unknown }) => ({
      ...opts,
      useSearch: () => mockSearch,
    }),
    useNavigate: () => vi.fn(),
  }
})

const { mockAgents, mockWorkspaces, mockCatalog } = vi.hoisted(() => ({ mockAgents: vi.fn(), mockWorkspaces: vi.fn(), mockCatalog: vi.fn() }))
vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageCatalog: mockCatalog,
}))
// The REAL '@/lib/api' module stays loaded under the spread: workspaceQueries
// (the shared activeWorkspacesQueryOptions the Confirm step now uses) reads
// workspacesQueryKeys from this module at import time, so a replacement
// factory here breaks the import before any test runs (CI PR #1971,
// Vitest - lib-store, head d5c7a0427).
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgents: mockAgents,
  fetchWorkspaces: mockWorkspaces,
}))

import { Route } from './export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'

// The passthrough createFileRoute mock spreads the route opts, so the REAL
// validateSearch and component sit on the mocked Route object itself.
function realValidateSearch(): (s: Record<string, unknown>) => Record<string, unknown> {
  const validate = (Route as unknown as {
    validateSearch?: (s: Record<string, unknown>) => Record<string, unknown>
  }).validateSearch
  expect(validate, 'the route must define validateSearch (the URL table)').toBeDefined()
  return validate as (s: Record<string, unknown>) => Record<string, unknown>
}

const ownAgents = [
  { id: 'a-coder', name: 'Coder', type: 'worker', description: 'codes', locked: false },
  { id: 'a-helper', name: 'Helper', type: 'worker', description: 'helps', locked: false },
  { id: 'a-writer', name: 'Writer', type: 'custom', description: 'writes', locked: false },
  { id: 'mia', name: 'Mia', type: 'core', description: '', locked: false },
]

beforeEach(() => {
  mockSearch = {}
  mockAgents.mockResolvedValue(ownAgents)
  mockWorkspaces.mockReset().mockResolvedValue([])
  mockCatalog.mockReset().mockResolvedValue(exportCatalog())
  rememberIdentityMode('local')
})

function renderPage() {
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<Component />)
}

describe('/export-import — URL validation (Dataset D3)', () => {
  it('D3-1 no parameters validates to the landing (no wizard)', () => {
    const search = realValidateSearch()({})
    expect(search.wizard).toBeUndefined()
  })

  it('D3-2 wizard=export validates through and lands on Choose', () => {
    const search = realValidateSearch()({ wizard: 'export' })
    expect(search.wizard).toBe('export')
    expect(search.step).toBeUndefined()
  })

  it('D3-3 an invalid step drops to the first step of the wizard', () => {
    const search = realValidateSearch()({ wizard: 'export', step: 'bogus' })
    expect(search.wizard).toBe('export')
    expect(search.step).toBe('choose')
  })

  it('D3-4 an unknown wizard drops to the landing', () => {
    const search = realValidateSearch()({ wizard: 'nope' })
    expect(search.wizard).toBeUndefined()
  })

  // D3-11 was "scope=everything is treated as agents" (B1 knew one scope).
  // Superseded by base r7 S12 and B7U-11: the route accepts the four
  // contract scopes; only an unknown value still falls back to agents.
  it.each([
    ['agents', 'agents'],
    ['pick', 'pick'],
    ['workspace', 'workspace'],
    ['everything', 'everything'],
    ['bogus', 'agents'],
    ['', 'agents'],
  ])('D3-11 (r7 S12, B7U-11) scope=%j is read as %j', (given, expected) => {
    const search = realValidateSearch()({ scope: given })
    expect(search.scope).toBe(expected)
  })

  it.each([
    [{ wizard: 'import', mode: 'replace' }, 'replace'],
    [{ wizard: 'import', mode: 'new' }, undefined],
    [{ wizard: 'import', mode: 'merge' }, undefined],
    [{ wizard: 'import', mode: '' }, undefined],
    [{ wizard: 'export', mode: 'replace' }, undefined],
    [{ mode: 'replace' }, undefined],
  ])('B7U-11 / R-B7-13: %j keeps mode %j (only import, only replace)', (given, expected) => {
    const search = realValidateSearch()(given)
    expect(search.mode).toBe(expected)
  })

  it('B7S-01 the two Settings addresses validate to themselves', () => {
    expect(realValidateSearch()({ wizard: 'export', step: 'choose', scope: 'everything' }))
      .toEqual({ wizard: 'export', step: 'choose', scope: 'everything' })
    expect(realValidateSearch()({ wizard: 'import', mode: 'replace' }))
      .toEqual({ wizard: 'import', mode: 'replace' })
  })

  it('B6W-21 / B3S-27 quick-export addresses keep scope and preselect', () => {
    expect(realValidateSearch()({ wizard: 'export', step: 'choose', scope: 'workspace', preselect: 'workspace:w1' }))
      .toEqual({ wizard: 'export', step: 'choose', scope: 'workspace', preselect: 'workspace:w1' })
    expect(realValidateSearch()({ wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:pdf' }))
      .toEqual({ wizard: 'export', step: 'choose', scope: 'pick', preselect: 'skill:pdf' })
  })

  it('D3-8 plan_id=expired survives validation; the page decides with the server', () => {
    const search = realValidateSearch()({ wizard: 'export', step: 'review', plan_id: 'expired' })
    expect(search.plan_id).toBe('expired')
  })
})

describe('/export-import — the page (US-1, landing)', () => {
  it('the landing shows the heading, Start export and Start import with their texts', () => {
    renderPage()
    expect(screen.getByRole('heading', { name: 'Export & Import' })).toBeInTheDocument()
    expect(screen.getByText('Save one or more of your agents as a bundle file.')).toBeInTheDocument()
    expect(screen.getByText('Add one or more agents from a bundle file.')).toBeInTheDocument()
  })

  it('an export wizard address opens the export Choose step (Chosen screen)', async () => {
    mockSearch = { wizard: 'export' }
    renderPage()
    // Ruling 177; wireframe B 171/191-193: the picker opens empty, not
    // with the obsolete always-visible agent-cap sentence.
    expect(await screen.findByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.getByText('Nothing chosen yet')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
  })

  it('a forged ?wizard=import&step=result with no tab record claims nothing (D3-9a)', () => {
    mockSearch = { wizard: 'import', step: 'result' }
    renderPage()
    // Landing, no completion claim: the result summary is absent.
    expect(screen.queryByText('Import finished')).toBeNull()
    expect(screen.getByRole('heading', { name: 'Export & Import' })).toBeInTheDocument()
  })
})

describe('/export-import — preselect (Dataset D3 rows 5–7, US-3.3)', () => {
  it('D3-5 preselect=agent:a-writer opens the choose step with Writer chosen', async () => {
    mockSearch = { wizard: 'export', preselect: 'agent:a-writer' }
    renderPage()
    const chosen = await screen.findByRole('list', { name: 'Chosen items' })
    expect(within(chosen).getAllByRole('listitem')).toHaveLength(1)
    expect(within(chosen).getByText('Writer')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
  })

  it('D3-6 a malformed preselect chooses nothing and explains why', async () => {
    mockSearch = { wizard: 'export', preselect: 'agent:' }
    renderPage()
    // B7U-12: the unusable-item notice now applies to every catalog kind.
    expect(await screen.findByText('That item is no longer on this install.')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Chosen items' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
  })

  it('D3-7 a non-agent preselect absent from the catalog chooses nothing and explains why', async () => {
    mockSearch = { wizard: 'export', preselect: 'skill:x' }
    renderPage()
    // The original x is absent; skills themselves are supported by wireframe
    // B's Skills filter. An existing skill is covered in ExportChooseStep.
    expect(await screen.findByText('That item is no longer on this install.')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Chosen (0)' })).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Chosen items' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
  })
})

// Visual-QA round 1 finding F1 (epic #1094 slice B2 gate), measured and
// wheel-tested in the browser: the Choose list with 51 agents (2277 px) and
// the Review with 5 agents (1453 px, Download at y=1397) cannot be scrolled
// in a 900 px window — mouse wheel does nothing, the action buttons are
// unreachable. The finding names the likely cause: the route wraps the page
// in a plain div with no scroll area. The contract those measurements
// define, as a jsdom-visible structure (jsdom has no layout engine): the
// page's own content must sit inside a vertical scroll container. Written
// against roles the page already renders — no data-testid is invented; if
// the fix instead scrolls an outer shell element outside this route's tree,
// the lead must expose a hook for it (reported, not silently assumed).
// The Playwright row (tests/e2e/export-import-b2-visual.spec.ts) covers the
// real-layout behaviour this structural proxy stands in for.
const VERTICAL_SCROLL_STYLE =
  /\boverflow-y-\[?(?:auto|scroll)\]?|\boverflow-\[?(?:auto|scroll)\]?/

// The safe-area bottom pad the other full-screen scroll containers carry
// (ProfileScreen.tsx::ProfileScreen, SkillsScreen.tsx): the exact literal
// the convention uses, asserted as one class token so a different inset
// fallback cannot pass for it.
const SAFE_AREA_BOTTOM_PAD = 'pb-[env(safe-area-inset-bottom,var(--space-0))]'

function carriesVerticalScroll(element: Element): boolean {
  const classes = typeof element.className === 'string' ? element.className : ''
  if (VERTICAL_SCROLL_STYLE.test(classes)) return true
  const inline = (element as HTMLElement).style
  return ['auto', 'scroll', 'overlay'].includes(inline.overflowY) || ['auto', 'scroll'].includes(inline.overflow)
}

/** The route's own tree (between the content and RTL's mount container) that can scroll vertically, or null. */
function verticalScrollContainer(content: HTMLElement, container: HTMLElement): Element | null {
  let node: Element | null = content
  while (node && node !== container) {
    if (carriesVerticalScroll(node)) return node
    node = node.parentElement
  }
  return null
}

describe('/export-import — the page scrolls (visual-QA finding F1)', () => {
  it('[RED] the landing content sits inside a vertical scroll container', () => {
    const view = renderPage()
    const content = screen.getByRole('heading', { name: 'Export & Import' })
    const scroller = verticalScrollContainer(content, view.container)
    expect(
      scroller,
      'no element between the landing content and the route root carries a vertical scroll style (overflow-y-auto or equivalent) — with content taller than the window the page cannot be scrolled (visual-QA finding F1)',
    ).not.toBeNull()
  })

  it('[RED] the export wizard content sits inside a vertical scroll container', async () => {
    mockSearch = { wizard: 'export' }
    const view = renderPage()
    // Ruling 177: the Chosen heading replaces the retired main-page checkbox
    // marker. The scroll-container assertion and safe-area oracle stay.
    const content = await screen.findByRole('heading', { name: 'Chosen (0)' })
    const scroller = verticalScrollContainer(content, view.container)
    expect(
      scroller,
      'no element between the Choose step and the route root carries a vertical scroll style (overflow-y-auto or equivalent) — with more agents than fit the window the list and the Review button cannot be scrolled to (visual-QA finding F1)',
    ).not.toBeNull()
  })

  // Gate round 3 (frontend review F-R2-1): the same scroll container also
  // carries the safe-area bottom pad the other full screens put on their
  // scroll area (ProfileScreen.tsx::ProfileScreen, SkillsScreen.tsx line
  // ~174): without it the page's bottom content can sit under a device home
  // indicator on notched screens. The class value is the shared convention's
  // exact literal. jsdom proves the CLASS only, never the device rendering —
  // the real inset behaviour stays the visual/Playwright surface.
  it('[RED] the page scroll container also carries the safe-area bottom pad class', () => {
    const view = renderPage()
    const content = screen.getByRole('heading', { name: 'Export & Import' })
    const scroller = verticalScrollContainer(content, view.container)
    expect(scroller, 'the F1 scroll container is present to receive the pad class').not.toBeNull()
    const classes = typeof scroller!.className === 'string' ? scroller!.className.split(/\s+/) : []
    expect(
      classes,
      'the scroll container carries the safe-area bottom pad exactly as ProfileScreen and SkillsScreen do (frontend review F-R2-1)',
    ).toContain(SAFE_AREA_BOTTOM_PAD)
  })
})

describe('/export-import — edition gating (US-1.4, fail closed)', () => {
  it('platform edition: the unavailable notice and no wizard', () => {
    rememberIdentityMode('platform')
    renderPage()
    expect(screen.getByText('Export & Import is not available in this edition.')).toBeInTheDocument()
    expect(screen.queryByText('Save one or more of your agents as a bundle file.')).toBeNull()
  })

  it('edition unknown (null): the same unavailable notice — fail closed', () => {
    rememberIdentityMode(undefined)
    renderPage()
    expect(screen.getByText('Export & Import is not available in this edition.')).toBeInTheDocument()
  })

  it('platform edition: zero /api/v1/packages/ requests', async () => {
    rememberIdentityMode('platform')
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    renderPage()
    await new Promise((r) => setTimeout(r, 20))
    const packageCalls = fetchSpy.mock.calls.filter(([url]) => String(url).includes('/api/v1/packages/'))
    expect(packageCalls, 'the unavailable page sends no package request').toEqual([])
  })
})

// Visual-QA round finding F2 (epic #1094 slice B2 gate, PM ruling corrected by
// the Chief Architect): the Export & Import pages show no app header menu
// button, so on a phone the page is a dead end — the sidebar (and with it
// every other destination) is unreachable from here. The ruling's fix: the
// page already uses the kit PageHeader (landing.tsx, landing and unavailable
// states); pass the existing SidebarShowButton as its `leading` slot; the
// wizard steps have no PageHeader, so they carry the menu button in the same
// spot. ScreenHeader is being retired and is neither used nor asserted here.
//
// Oracles: the ruling above; the button is located the way its own tests
// locate it (ScreenHeader.test.tsx "renders Show sidebar while the sidebar is
// hidden" — getByRole('button', { name: 'Show sidebar' }); the component's
// aria-label is its only accessible name, no testId is invented). The real
// zustand sidebar store decides visibility: a fresh store is closed and
// unpinned, so the button must render — nothing in this file mocks the
// store. The leading slot is proven as the kit contract makes it visible in
// jsdom: the button sits inside the PageHeader's own container
// ([data-slot="page-header"], page-header.tsx) before the page title, and the
// ORDER comparator is the button itself — the title must FOLLOW the button
// (gate round 3, CHECK finding C5-1: comparing the header against the title
// was tautological and passed with the button moved to a trailing actions
// slot). The
// title itself is the pre-existing heading — no second title is asserted
// anywhere; the wizard-step row asserts the button alone, because the ruling
// gives the wizard steps no PageHeader.
describe('/export-import — the header menu button (visual-QA finding F2)', () => {
  it('[RED] the landing carries the sidebar menu button in the page header row', () => {
    const view = renderPage()
    const button = screen.getByRole('button', { name: 'Show sidebar' })
    expect(screen.getAllByRole('button', { name: 'Show sidebar' })).toHaveLength(1)
    const header = button.closest('[data-slot="page-header"]')
    expect(
      header,
      'the menu button is not inside the PageHeader container — the ruling puts SidebarShowButton in the kit leading slot on the landing (visual-QA finding F2)',
    ).not.toBeNull()
    const title = screen.getByRole('heading', { name: 'Export & Import' })
    expect(
      button.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the page title must follow the menu button itself (the leading slot renders before the title) — a header-vs-title comparison would also pass with the button moved to a trailing actions slot',
    ).toBeTruthy()
    expect(view.container).toContainElement(button)
  })

  it('[RED] the unavailable state carries the sidebar menu button in the page header row', () => {
    rememberIdentityMode('platform')
    const view = renderPage()
    const button = screen.getByRole('button', { name: 'Show sidebar' })
    expect(screen.getAllByRole('button', { name: 'Show sidebar' })).toHaveLength(1)
    const header = button.closest('[data-slot="page-header"]')
    expect(
      header,
      'the menu button is not inside the PageHeader container on the unavailable state — the ruling puts SidebarShowButton in the kit leading slot there too (visual-QA finding F2)',
    ).not.toBeNull()
    const title = screen.getByRole('heading', { name: 'Export & Import' })
    expect(
      button.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the page title must follow the menu button itself (the leading slot renders before the title) — a header-vs-title comparison would also pass with the button moved to a trailing actions slot',
    ).toBeTruthy()
    expect(view.container).toContainElement(button)
  })

  it('[RED] the export Choose step carries the sidebar menu button above its content', () => {
    mockSearch = { wizard: 'export' }
    const view = renderPage()
    const button = screen.getByRole('button', { name: 'Show sidebar' })
    expect(screen.getAllByRole('button', { name: 'Show sidebar' })).toHaveLength(1)
    // The wizard steps have no PageHeader (the ruling), so no title and no
    // page-header container is asserted here — the button's spot is proven
    // against the step's first content marker instead.
    const note = screen.getByRole('heading', { name: 'Export' })
    expect(
      button.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING,
      'the menu button must sit above the Choose step content (the same spot the PageHeader states carry it)',
    ).toBeTruthy()
    expect(view.container).toContainElement(button)
  })
})
