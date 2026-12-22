// DEVELOPER SEAM TESTS / DEVELOPER EVIDENCE ONLY — not the official step-4 tests
// and not a red pack. The official failing tests for step 4 come from the
// lead's test author (PM rule, 4 Dec 2026). These check that ExportChosenScreen
// draws the exportChosen.ts rules and sends the plan request.
//
// Reading (FE1's, from wireframe v2.6/v2.7 version B and the mock
// /workspace/wt/a-1094-wire/src/wf/ExportAdd26.tsx; founder 4 Dec Q1 A, Q2 A;
// CA rulings 30, 54, 61, 62, 68). The network edge is mocked.
import type React from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { PackageCatalog } from '@/lib/api/packages'

const { mockCatalog, mockPlanCreate } = vi.hoisted(() => ({
  mockCatalog: vi.fn(),
  mockPlanCreate: vi.fn(),
}))

vi.mock('@/lib/api/packages', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/packages')>()),
  getPackageCatalog: mockCatalog,
  createPackageExportPlan: mockPlanCreate,
}))

import { ExportChosenScreen, EXPORT_CHOSEN_TEXT } from '../ExportChosenScreen'
import { MAX_CHOSEN } from '../exportChosen'
import type { ExportSelection } from '../exportSelection'

type Item = PackageCatalog['items'][number]

function item(ref: string, name: string, extra: Partial<Item> = {}): Item {
  const at = ref.indexOf(':')
  return { ref, kind: ref.slice(0, at), id: ref.slice(at + 1), name, exportable: true, requires: [], ...extra }
}

function catalogWith(extra: Item[] = []): PackageCatalog {
  return {
    scopes: [
      { scope: 'pick', label: 'Pick items', available: true },
      { scope: 'everything', label: 'Everything', available: true, default_types: ['memory', 'knowledge', 'files'] },
    ],
    kinds: [
      { kind: 'agent', label_one: 'agent', label_many: 'Agents', available: true, root_eligible: true },
      { kind: 'skill', label_one: 'skill', label_many: 'Skills', available: true, root_eligible: true },
      { kind: 'connector', label_one: 'MCP server', label_many: 'MCP servers', available: true, root_eligible: true },
      { kind: 'workspace', label_one: 'workspace', label_many: 'Workspaces', available: true, root_eligible: true },
      { kind: 'agent_memory', label_one: 'memory', label_many: 'Memory', available: true, include_option: 'memory' },
      { kind: 'knowledge', label_one: 'knowledge base', label_many: 'Knowledge', available: true, include_option: 'knowledge' },
      { kind: 'work_files', label_one: 'work files', label_many: 'Work files', available: true, include_option: 'files' },
    ],
    options: [
      { type: 'memory', label: 'Memory', available: true, owner_kinds: ['agent', 'workspace'] },
      { type: 'knowledge', label: 'Knowledge', available: true, owner_kinds: ['workspace'] },
      { type: 'files', label: 'Work files', available: true, owner_kinds: ['workspace'] },
    ],
    items: [
      item('workspace:research', 'Research', { requires: ['agent:planner'] }),
      item('agent:researcher', 'Researcher', { agent_kind: 'main', requires: ['skill:pdf', 'connector:github'] }),
      item('agent:planner', 'Planner', { agent_kind: 'main', requires: ['skill:scraper'] }),
      // CA 194: built-ins are absent; a listed own agent can carry its own refusal reason.
      item('agent:unavailable', 'Unavailable writer', { agent_kind: 'main', exportable: false, reason: 'This agent has no prompt, so it cannot be exported.' }),
      item('skill:pdf', 'summarise-pdf'),
      item('skill:scraper', 'old-scraper'),
      item('connector:github', 'github-tools'),
      item('knowledge:research/kb', 'Knowledge', { owner: 'workspace:research' }),
      item('work_files:research/root', 'Work files', { owner: 'workspace:research' }),
      ...extra,
    ],
  } as unknown as PackageCatalog
}

const PLAN = { plan_id: 'plan-1' }

function renderScreen(props: Partial<React.ComponentProps<typeof ExportChosenScreen>> = {}) {
  const onPlan = vi.fn()
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <ExportChosenScreen onPlan={onPlan} {...props} />
    </QueryClientProvider>,
  )
  return { onPlan }
}

const chosenList = () => screen.getByRole('list', { name: EXPORT_CHOSEN_TEXT.listLabel })

beforeEach(() => {
  mockCatalog.mockReset().mockResolvedValue(catalogWith())
  mockPlanCreate.mockReset().mockResolvedValue(PLAN)
})

describe('empty state', () => {
  it('shows Nothing chosen yet, Chosen (0) and an Export button that is off', async () => {
    renderScreen()
    expect(await screen.findByText(EXPORT_CHOSEN_TEXT.emptyTitle)).toBeTruthy()
    expect(screen.getByText('Chosen (0)')).toBeTruthy()
    expect(screen.getByText(EXPORT_CHOSEN_TEXT.pickOne)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Export' }) as HTMLButtonElement).disabled).toBe(true)
  })
})

describe('Add to export dialog', () => {
  it('search and add one agent: it is chosen with what comes with it', async () => {
    // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 278-282, 287 (CA ruling 83).
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Search'), { target: { value: 'research' } })
    // Researcher (agent) and Research (workspace) match.
    fireEvent.click(within(dialog).getByRole('checkbox', { name: /Researcher/ }))
    expect(within(dialog).getByText('1 selected')).toBeTruthy()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Add 1 item' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    const list = chosenList()
    expect(within(list).getByText('Researcher')).toBeTruthy()
    // CA ruling 83 C-4, line 282: no memory row was supplied by this catalog; the page must not invent one.
    expect(within(list).queryAllByText(/memory/i)).toEqual([])
    expect(within(list).getByText('summarise-pdf')).toBeTruthy()
    expect(within(list).getByText('github-tools')).toBeTruthy()
    // CA ruling 83 C-1/C-2, lines 278-280: no file-total claim before PackageExportPlan.items answers.
    expect(screen.queryByText(/^\d+ chosen, and \d+ that come with them: \d+ items go into the file\.$/)).toBeNull()
    // CA ruling 83 C-3 addendum, line 287: only pdf and github are in this row's "Comes with it" list.
    expect(within(list).getByText('2 come with it').textContent).toBe('2 come with it')
    // CA ruling 83 C-1/C-2, lines 279-280: before the plan, the action is exactly "Export", with no file count.
    expect((screen.getByRole('button', { name: 'Export' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('the Kind filter limits matches; chosen and comes-with rows are marked, not ticked', async () => {
    renderScreen({ initialSelection: { scope: 'pick', roots: ['agent:researcher'], exclude: [], owned: {} } })
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: /Skills/ }))
    const matches = within(dialog).getByRole('list', { name: 'Matches' })
    expect(within(matches).queryByText('Researcher')).toBeNull()
    expect(within(matches).getByText('Comes with Researcher')).toBeTruthy()
    expect(within(matches).getByRole('checkbox', { name: /old-scraper/ })).toBeTruthy()
    fireEvent.click(within(dialog).getByRole('button', { name: /Agents/ }))
    expect(within(dialog).getByText('Already chosen')).toBeTruthy()
  })

  it('no match shows the hint and Clear search', async () => {
    renderScreen()
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.change(within(dialog).getByLabelText('Search'), { target: { value: 'zzz' } })
    expect(within(dialog).getByText('Nothing matches “zzz”')).toBeTruthy()
    // The search field has its own icon button with the same name; this is the text button.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Clear search' }))
    expect(within(dialog).getByRole('checkbox', { name: /Planner/ })).toBeTruthy()
  })
})

describe('Remove, Left out, Add back and Undo', () => {
  const start: ExportSelection = { scope: 'pick', roots: ['agent:researcher'], exclude: [], owned: {} }

  it('removing a part lists it under Left out; Add back brings it back', async () => {
    // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 278-280, 287 (CA ruling 83).
    renderScreen({ initialSelection: start })
    fireEvent.click(await screen.findByRole('button', { name: 'Remove github-tools of Researcher from export' }))
    expect(screen.getByText('Left out: github-tools of Researcher')).toBeTruthy()
    expect(screen.getByText(EXPORT_CHOSEN_TEXT.removed('github-tools of Researcher'))).toBeTruthy()
    // CA ruling 83 C-1/C-2, lines 279-280: removing a part does not authorize a client-derived file count.
    expect((screen.getByRole('button', { name: 'Export' }) as HTMLButtonElement).disabled).toBe(false)
    // CA ruling 83 C-3 addendum, line 287: only pdf remains in the kept "Comes with it" list.
    expect(within(chosenList()).getByText('1 comes with it').textContent).toBe('1 comes with it')
    fireEvent.click(screen.getByRole('button', { name: 'Add back github-tools of Researcher' }))
    expect(screen.queryByText(/Left out:/)).toBeNull()
    // CA ruling 83 C-1/C-2, lines 279-280: adding a part back still leaves the action exactly "Export".
    expect((screen.getByRole('button', { name: 'Export' }) as HTMLButtonElement).disabled).toBe(false)
    // CA ruling 83 C-3 addendum, line 287: the restored catalog row must actually appear in the list again.
    expect(within(chosenList()).getByText('github-tools').textContent).toBe('github-tools')
    // CA ruling 83 C-3 addendum, line 287: the kept list now contains pdf and github, not a file-total estimate.
    expect(within(chosenList()).getByText('2 come with it').textContent).toBe('2 come with it')
  })

  it('removing a chosen item can be undone', async () => {
    // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 278-280, 287 (CA ruling 83).
    renderScreen({ initialSelection: start })
    fireEvent.click(await screen.findByRole('button', { name: 'Remove Researcher from export' }))
    expect(screen.getByText(EXPORT_CHOSEN_TEXT.emptyTitle)).toBeTruthy()
    expect(screen.getByText('Removed Researcher from export.')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Undo' }))
    expect(within(chosenList()).getByText('Researcher')).toBeTruthy()
    // CA ruling 83 C-1/C-2, lines 279-280: Undo restores an enabled "Export" action, not a catalog file count.
    expect((screen.getByRole('button', { name: 'Export' }) as HTMLButtonElement).disabled).toBe(false)
    // CA ruling 83 C-3 addendum, line 287: Undo must restore both rows of Researcher's own comes-with list.
    expect(within(chosenList()).getByText('2 come with it').textContent).toBe('2 come with it')
  })

  it('a workspace shows its agent one level deeper without inventing memory rows', async () => {
    // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md line 282 (CA ruling 83 C-4).
    renderScreen({ initialSelection: { scope: 'pick', roots: ['workspace:research'], exclude: [], owned: {} } })
    const list = await screen.findByRole('list', { name: EXPORT_CHOSEN_TEXT.listLabel })
    expect(within(list).getByText('Planner')).toBeTruthy()
    expect(within(list).getByText('old-scraper')).toBeTruthy()
    // CA ruling 83 C-4, line 282: neither the workspace nor its agent has a memory row in this catalog.
    expect(within(list).queryAllByText(/memory/i)).toEqual([])
  })
})

describe('Export sends the plan request', () => {
  it('posts the pick selection once and hands the plan up', async () => {
    // Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md lines 278-280 (CA ruling 83 C-1/C-2).
    const sel: ExportSelection = { scope: 'pick', roots: ['agent:researcher'], exclude: [], owned: {} }
    const { onPlan } = renderScreen({ initialSelection: sel })
    fireEvent.click(await screen.findByRole('button', { name: 'Remove github-tools of Researcher from export' }))
    // CA ruling 83 C-1/C-2, lines 279-280: request the plan with "Export"; no plan exists to supply a file count yet.
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitFor(() => expect(onPlan).toHaveBeenCalledTimes(1))
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
    const req = mockPlanCreate.mock.calls[0][0]
    expect(req.scope).toBe('pick')
    expect(req.agent_ids).toEqual(['researcher'])
    expect(req.roots).toEqual([])
    expect(req.exclude).toEqual([{ type: 'connector', id: 'github' }])
    expect(onPlan.mock.calls[0][0]).toBe('plan-1')
  })
})

describe('the 500 limit (CA ruling 68 (1))', () => {
  it('at 500 chosen the Add button is off and the full line shows', async () => {
    const many = Array.from({ length: MAX_CHOSEN }, (_, i) => item(`skill:s${i}`, `s${i}`))
    mockCatalog.mockResolvedValue(catalogWith(many))
    renderScreen({ initialSelection: { scope: 'pick', roots: many.map((m) => m.ref), exclude: [], owned: {} } })
    expect(await screen.findByText(EXPORT_CHOSEN_TEXT.full)).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Add to export' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('selecting more than the room left warns and turns Add off', async () => {
    const many = Array.from({ length: MAX_CHOSEN - 1 }, (_, i) => item(`skill:s${i}`, `s${i}`))
    mockCatalog.mockResolvedValue(catalogWith(many))
    renderScreen({ initialSelection: { scope: 'pick', roots: many.map((m) => m.ref), exclude: [], owned: {} } })
    fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: /Agents/ }))
    fireEvent.click(within(dialog).getByRole('button', { name: 'Select all 2 matches' }))
    expect(within(dialog).getByText(EXPORT_CHOSEN_TEXT.tooMany(MAX_CHOSEN - 1, 1))).toBeTruthy()
    expect((within(dialog).getByRole('button', { name: 'Add 2 items' }) as HTMLButtonElement).disabled).toBe(true)
  })
})
