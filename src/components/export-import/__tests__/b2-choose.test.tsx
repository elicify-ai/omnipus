// CA ruling 177: B2A-01/03/23 on the real Chosen screen (wireframe B).
// Same intents: several own agents, exact count and request, Quick Export,
// cap, named refusal, labelled collection and axe. Ruling 83 C-6 makes the
// cap 500 chosen items; the old 50-agent cap and permanent note are superseded.
// Real route/wizard/controls; only catalog and plan network calls are mocked.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor, within } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'
import { exportCatalog, exportItem } from '../../../../tests/helpers/export-chosen-fixture'

let mockSearch: Record<string, string | undefined> = {}
const { navigateSpy, mockCatalog, mockPlanCreate } = vi.hoisted(() => ({
  navigateSpy: vi.fn(), mockCatalog: vi.fn(), mockPlanCreate: vi.fn(),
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
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

const NO_PROMPT_TEXT = 'This agent has no prompt, so it cannot be exported.'
// Independent oracle: ruling 83 line 284/286; roots/exclude maxItems 500.
const CAP = 500
// Kept from the original row, not widened by this rewrite.
const CAP_TEST_TIMEOUT_MS = 180_000
const CAP_NOTE = '500 chosen, the most one export can hold. Remove some to add others, or use Back up everything to export it all.'

function capRoster(n = CAP + 2) {
  return Array.from({ length: n }, (_, i) => exportItem(`agent:a-cap-${String(i).padStart(3, '0')}`, `Cap agent ${String(i).padStart(3, '0')}`, { agent_kind: 'worker' }))
}

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockCatalog.mockReset().mockResolvedValue(exportCatalog())
  mockPlanCreate.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})
afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear() })

function renderPage() {
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<Component />)
}
async function openList() {
  fireEvent.click(await screen.findByRole('button', { name: 'Add to export' }))
  return screen.findByRole('dialog', { name: 'Add to export' })
}
async function tick(dialog: HTMLElement, name: RegExp) {
  const box = within(dialog).getByRole('checkbox', { name })
  await act(async () => { fireEvent.click(box) })
  return box
}
async function addPicked(dialog: HTMLElement, n: number) {
  fireEvent.click(within(dialog).getByRole('button', { name: n === 1 ? 'Add 1 item' : `Add ${n} items` }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
}
const chosen = () => screen.getByRole('list', { name: 'Chosen items' })
const chosenAgentNames = () => within(chosen()).getAllByRole('listitem').map((r) => within(r).getByText(/^(Coder|Helper|Writer|Cap agent \d{3})$/).textContent)

type AxeApi = typeof import('axe-core')
async function axeViolations(root: Element): Promise<string[]> {
  let axe: AxeApi
  try {
    const loaded: unknown = await import('axe-core')
    axe = ((loaded as { default?: AxeApi }).default ?? loaded) as AxeApi
  } catch (err) {
    throw new Error(`BLOCKED: axe-core cannot be imported (${String(err)}) - required by spec B2A-23 and FR-046 ("Vitest axe"); declare axe-core as a devDependency`, { cause: err })
  }
  const results = await axe.run(root, {
    runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] },
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  })
  return results.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

describe('B2A-01: the Choose step adds own items to Chosen, up to 500 (ruling 83)', () => {
  it('[RED] every own agent is offered as a checkbox and several ticks coexist', async () => {
    renderPage()
    const dialog = await openList()
    const boxes = within(dialog).getAllByRole('checkbox')
    expect(boxes).toHaveLength(4)
    const unavailable = within(dialog).getByRole('checkbox', { name: /^Unavailable writer\b/ })
    expect(boxes[3]).toBe(unavailable)
    expect(unavailable).toBeDisabled()
    expect(unavailable).not.toBeChecked()
    for (const box of boxes.slice(0, 3)) expect(box).toBeEnabled()
    for (const name of ['Mia', 'Planner', 'Judge']) expect(within(dialog).queryByText(name)).toBeNull()
    for (const own of ['Coder', 'Helper', 'Writer']) expect(within(dialog).getAllByRole('checkbox', { name: new RegExp(own) })).toHaveLength(1)
    await tick(dialog, /Coder/)
    expect(within(dialog).getByRole('checkbox', { name: /Coder/ })).toBeChecked()
    await tick(dialog, /Writer/)
    expect(within(dialog).getByRole('checkbox', { name: /Writer/ })).toBeChecked()
    expect(within(dialog).getByRole('checkbox', { name: /Coder/ })).toBeChecked()
    await addPicked(dialog, 2)
    expect(chosenAgentNames()).toEqual(['Coder', 'Writer'])
  })

  it('[RED] the step permits 50 agents instead of imposing the old one-agent or 50-agent cap', async () => {
    mockCatalog.mockResolvedValue(exportCatalog(capRoster(50)))
    renderPage()
    const dialog = await openList()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Select all 50 matches' }))
    expect(within(dialog).getByRole('button', { name: 'Add 50 items' })).toBeEnabled()
    await addPicked(dialog, 50)
    expect(screen.getByRole('heading', { name: 'Chosen (50)' })).toBeInTheDocument()
    expect(chosenAgentNames()).toEqual(capRoster(50).map((i) => i.name))
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeEnabled()
    expect(screen.queryByText('A bundle holds one agent in this version.')).toBeNull()
  })

  it('[RED] the step shows how many agents are chosen (Chosen (n))', async () => {
    renderPage()
    let dialog = await openList()
    await tick(dialog, /Coder/)
    expect(within(dialog).getByText('1 selected')).toBeInTheDocument()
    await addPicked(dialog, 1)
    expect(screen.getByRole('heading', { name: 'Chosen (1)' })).toBeInTheDocument()
    dialog = await openList()
    await tick(dialog, /Helper/)
    await tick(dialog, /Writer/)
    await addPicked(dialog, 2)
    expect(screen.getByRole('heading', { name: 'Chosen (3)' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Chosen (1)' })).toBeNull()
    expect(chosenAgentNames()).toEqual(['Coder', 'Helper', 'Writer'])
  })

  it('[RED] with nothing ticked, Export is unavailable with the hint "Add at least one item."', async () => {
    renderPage()
    await screen.findByText('Nothing chosen yet')
    expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
    expect(screen.getByText('Add at least one item.')).toBeInTheDocument()
    expect(screen.queryByText('Choose an agent to continue.')).toBeNull()
    const dialog = await openList()
    expect(within(dialog).getByRole('button', { name: 'Add 0 items' })).toBeDisabled()
  })

  it('[RED] at CAP chosen items adding is unavailable; removal restores room (B2-S-002)', async () => {
    mockCatalog.mockResolvedValue(exportCatalog(capRoster()))
    renderPage()
    let dialog = await openList()
    // CAP+2 cannot be added: the limit applies to all matches, not just the
    // first 25 visible rows. This is the new twin of disabling unticked boxes.
    fireEvent.click(within(dialog).getByRole('button', { name: 'Select all 502 matches' }))
    expect(within(dialog).getByText('502 selected, including matches not shown yet')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Add 502 items' })).toBeDisabled()
    expect(within(dialog).getByText('One export holds at most 500 chosen items. 0 are chosen, so you can add 500 more. Select fewer, or use Back up everything to export it all.')).toBeInTheDocument()
    await tick(dialog, /Cap agent 000/)
    expect(within(dialog).getByRole('button', { name: 'Add 501 items' })).toBeDisabled()
    await tick(dialog, /Cap agent 001/)
    expect(within(dialog).getByRole('button', { name: 'Add 500 items' })).toBeEnabled()
    await addPicked(dialog, CAP)
    expect(chosenAgentNames()).toEqual(capRoster().slice(2).map((i) => i.name))
    expect(screen.getByRole('heading', { name: 'Chosen (500)' })).toBeInTheDocument()
    expect(screen.getByText(CAP_NOTE)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
    expect(within(chosen()).getAllByRole('button', { name: /^Remove / }).every((b) => !(b as HTMLButtonElement).disabled)).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: 'Remove Cap agent 002 from export' }))
    expect(screen.getByRole('heading', { name: 'Chosen (499)' })).toBeInTheDocument()
    expect(screen.queryByText(CAP_NOTE)).toBeNull()
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeEnabled()
    dialog = await openList()
    await tick(dialog, /Cap agent 002/)
    await addPicked(dialog, 1)
    expect(chosenAgentNames()).toEqual([...capRoster().slice(3).map((i) => i.name), 'Cap agent 002'])
    expect(screen.getByRole('button', { name: 'Add to export' })).toBeDisabled()
  }, CAP_TEST_TIMEOUT_MS)

  it('[RED] Export asks the plan for every ticked agent (scope pick, both ids in chosen order)', async () => {
    mockPlanCreate.mockRejectedValue(new ApiError(422, 'refused', { code: 'agent_prompt_missing' }))
    renderPage()
    const dialog = await openList()
    await tick(dialog, /Writer/)
    await tick(dialog, /Coder/)
    await addPicked(dialog, 2)
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitForPlanCall()
    expect(mockPlanCreate).toHaveBeenCalledTimes(1)
    expect(mockPlanCreate).toHaveBeenCalledWith({ scope: 'pick', agent_ids: ['a-writer', 'a-coder'], roots: [], exclude: [], types: [] })
  })

  it('[RED] Quick Export preselects its agent and more agents may be ticked (B2-S-009)', async () => {
    mockSearch = { wizard: 'export', preselect: 'agent:a-writer' }
    renderPage()
    await screen.findByRole('button', { name: 'Remove Writer from export' })
    expect(chosenAgentNames()).toEqual(['Writer'])
    const dialog = await openList()
    expect(within(dialog).getByText('Already chosen')).toBeInTheDocument()
    expect(within(dialog).queryByRole('checkbox', { name: /Writer/ })).toBeNull()
    await tick(dialog, /Coder/)
    await addPicked(dialog, 1)
    expect(chosenAgentNames()).toEqual(['Writer', 'Coder'])
  })
})

describe('B2A-03 (page half): an agent-specific refusal is prefixed with that agent\'s name', () => {
  async function reviewWriterAndHelper(rejectWith: () => ApiError) {
    mockPlanCreate.mockRejectedValue(rejectWith())
    renderPage()
    const dialog = await openList()
    await tick(dialog, /Helper/)
    await tick(dialog, /Writer/)
    await addPicked(dialog, 2)
    fireEvent.click(screen.getByRole('button', { name: 'Export' }))
    await waitForPlanCall()
  }

  it('[RED] the refusal text is prefixed with the named agent\'s name and the chosen items are kept', async () => {
    await reviewWriterAndHelper(() => refusal('a-helper'))
    expect(await screen.findByText(`Helper: ${NO_PROMPT_TEXT}`), 'B2A-03: identify which of several agents was refused').toBeInTheDocument()
    expect(chosenAgentNames()).toEqual(['Helper', 'Writer'])
    expect(screen.getByRole('button', { name: 'Export' })).toBeEnabled()
    expect(navigateSpy).not.toHaveBeenCalled()
  })

  it('[guard*] a refusal without details.agent_id shows the plain text, not a prefix', async () => {
    await reviewWriterAndHelper(() => refusal(''))
    expect(await screen.findByText(NO_PROMPT_TEXT)).toBeInTheDocument()
    expect(screen.queryByText(`Helper: ${NO_PROMPT_TEXT}`)).toBeNull()
    expect(screen.queryByText(`Writer: ${NO_PROMPT_TEXT}`)).toBeNull()
    expect(chosenAgentNames()).toEqual(['Helper', 'Writer'])
  })
})

describe('B2A-23 (Choose list): the changed screen meets the accessibility rules', () => {
  it('[RED] the agent list is labelled Matches in Add to export, and the added list is labelled Chosen items', async () => {
    renderPage()
    const dialog = await openList()
    const list = within(dialog).getByRole('list', { name: 'Matches' })
    const boxes = within(dialog).getAllByRole('checkbox')
    expect(boxes).toHaveLength(4)
    for (const box of boxes) expect(list).toContainElement(box)
    await tick(dialog, /Writer/)
    await addPicked(dialog, 1)
    expect(chosenAgentNames()).toEqual(['Writer'])
  })

  it('[guard] axe finds no violation on the Choose step with the list rendered (including the Add dialog)', async () => {
    renderPage()
    const dialog = await openList()
    expect(within(dialog).getAllByRole('checkbox')).toHaveLength(4)
    const unavailable = within(dialog).getByRole('checkbox', { name: /^Unavailable writer\b.*\bno prompt\b/ })
    expect(unavailable).toBeVisible()
    expect(unavailable).toBeDisabled()
    expect(unavailable).not.toBeChecked()
    expect(within(dialog).getByText(/This agent has no prompt, so it cannot be exported\./)).toBeVisible()
    // The portal is outside RTL's container; body includes the real dialog.
    expect(await axeViolations(document.body), 'axe violations on Add to export').toEqual([])
    await tick(dialog, /Writer/)
    await addPicked(dialog, 1)
    expect(await axeViolations(document.body), 'axe violations on Chosen').toEqual([])
  }, 30_000)

  it('[instrument] axe reports image-alt for an image without alternative text', async () => {
    const { container } = render(<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" />)
    const violations = await axeViolations(container)
    expect(violations.filter((line) => line.startsWith('image-alt')), 'axe detects a missing alt text').toHaveLength(1)
  }, 30_000)
})

async function waitForPlanCall() { await waitFor(() => expect(mockPlanCreate).toHaveBeenCalledTimes(1)) }
function refusal(agentID: string): ApiError {
  return new ApiError(422, 'refused', {
    code: 'agent_prompt_missing',
    body: JSON.stringify({ code: 'agent_prompt_missing', error: 'agent refused', details: agentID ? { agent_id: agentID } : {} }),
  })
}
