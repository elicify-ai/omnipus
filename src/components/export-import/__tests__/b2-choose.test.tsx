// RED tests for the B2 export Choose step (epic #1094, slice B2). The
// traceability table names this file for B2A-01, the Choose-list half of
// B2A-23, and the page half of B2A-03 ("the page prefixes that agent's name").
//
// Oracle: the delta spec addition (export-import-b1-spec.md lines 1745-1855),
// rows B2A-01 / B2A-03 / B2A-23, plus the kept r7 rows those rows cite:
//   - B2A-01: "The Choose step is a checkbox list of the person's own agents
//     (the B1 list); it allows 1 to 50, shows the count and the 50-agent note;
//     Quick Export preselects one agent."
//   - B2A-03: "an agent-specific refusal carries details.agent_id and the page
//     prefixes that agent's name."
//   - B2A-23: "The changed screens (Choose list, ...) meet the B1
//     Accessibility and Keyboard rules."
//   - r7 user-facing texts (lines 1033-1037): Choose note "A bundle can hold
//     up to 50 agents.", hint "Choose at least one agent to continue.", count
//     "<n> chosen"; r7 scenario B2-S-002 (lines 1114-1117): at 50 every
//     unticked checkbox is disabled; r7 line 1137: the refusal shows
//     "<B's name>: " + the code's text with the ticks kept; r7 accessibility
//     row (line 817): the agent list is a group of checkboxes with the group
//     label "Agents to export".
// Every expected string below is quoted from those rows, never read off the
// screen. The delta keeps the behaviours but carries no texts table, so the
// exact strings are r7-derived; GREEN's contract step (B2A-24) confirms or
// amends them — a different wording is a test-side reconciliation, not a
// silent edit.
//
// The B1 list itself (own agents only, sorted by name, filter field, built-in
// and unusable preselect refusals) is already tested by ExportChooseStep.test.tsx
// and is not repeated here; those rows stay the guards for what B2 keeps.
//
// Test classes (same convention as b2-preview-result.test.tsx):
//   [RED]        fails on the base for the stated reason (B2 has no code yet).
//   [guard]      passes on the base and fails on an implementation that loses
//                what B1 already does or shows text where the spec says none.
//   [guard*]     a guard from GREEN on; today it shares the [RED] first-red,
//                because it must act through the checkboxes that do not exist
//                yet (the refusal-without-agent_id row).
//   [instrument] passes on the base; proves a probe can see what it claims to.
//
// Limits (jsdom has no layout engine): axe keeps the existing file's rule set
// (WCAG A/AA, colour contrast and the page-landmark rule off). axe-core is
// imported through the copy npm installs as a dependency of
// @axe-core/playwright; if it cannot be imported the axe rows fail with
// "BLOCKED:" — never skip.
import React from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor } from '@testing-library/react'
import { ApiError } from '@/lib/api-error'

let mockSearch: Record<string, string | undefined> = {}

const { navigateSpy, mockAgents, mockWorkspaces, mockPlanCreate } = vi.hoisted(() => ({
  navigateSpy: vi.fn(),
  mockAgents: vi.fn(),
  mockWorkspaces: vi.fn(),
  mockPlanCreate: vi.fn(),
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
}))

import { Route } from '@/routes/_app/export-import'
import { rememberIdentityMode } from '@/lib/api/identityMode'
import { useUiStore } from '@/store/ui'

// The B1 list's texts, kept by B2 verbatim where B2 does not change them.
const NO_PROMPT_TEXT = 'This agent has no prompt, so it cannot be exported.'

// The r7 texts B2 changes or adds on this step (quoted, lines 1033-1037).
// Founder Q125 (3 Dec, base r7 I28): the agent cap is 500, not r7's 50.
const CAP = 500
// The cap row renders CAP + 2 boxes and reads every box's state and name; at
// 500 that exceeds the default 30 s test timeout in jsdom (measured: timed out
// at 30 s on runner-b). Only this row gets the longer limit; no assertion changes.
const CAP_TEST_TIMEOUT_MS = 180_000
const CAP_NOTE = 'A bundle can hold up to 500 agents.'
const NONE_HINT = 'Choose at least one agent to continue.'

interface RosterAgent {
  id: string
  name: string
  type: string
  locked: boolean
  description: string
}

// The default roster: three own agents and two built-ins that must never be
// offered. Sorted by name the own agents are Coder, Helper, Writer.
const roster: RosterAgent[] = [
  { id: 'a-coder', name: 'Coder', type: 'subagent_3p', locked: false, description: 'codes things' },
  { id: 'a-helper', name: 'Helper', type: 'Subagent', locked: false, description: 'helps out' },
  { id: 'a-judge', name: 'Judge', type: 'system', locked: false, description: 'judges' },
  { id: 'a-planner', name: 'Planner', type: 'Subagent', locked: true, description: 'plans' },
  { id: 'mia', name: 'Mia', type: 'core', locked: true, description: '' },
  { id: 'a-writer', name: 'Writer', type: 'Main', locked: false, description: 'writes things' },
]

// r7 scenario B2-S-002's roster size: more than CAP own agents, so the cap can
// be reached with boxes left over to check the disabling against.
function capRoster(): RosterAgent[] {
  const out: RosterAgent[] = []
  for (let i = 0; i < CAP + 2; i++) {
    out.push({
      id: `a-cap-${String(i).padStart(3, '0')}`,
      name: `Cap agent ${String(i).padStart(3, '0')}`,
      type: 'Subagent',
      locked: false,
      description: `cap roster ${i}`,
    })
  }
  return out
}

beforeEach(() => {
  mockSearch = { wizard: 'export' }
  navigateSpy.mockReset()
  mockAgents.mockReset().mockResolvedValue(roster)
  mockWorkspaces.mockReset().mockResolvedValue([])
  mockPlanCreate.mockReset()
  rememberIdentityMode('local')
  useUiStore.setState({ addToast: vi.fn() as unknown as () => void })
})

afterEach(() => {
  vi.restoreAllMocks()
  sessionStorage.clear()
})

function renderPage() {
  const Component = (Route as unknown as { component: React.ComponentType }).component
  return render(<Component />)
}

// The control's accessible name (aria-label or wrapping label), so the rows
// survive markup changes the same way ExportChooseStep.test.tsx's do.
function accessibleName(el: Element): string {
  const labelled = el.getAttribute('aria-label')
  if (labelled) return labelled
  const label = el.closest('label')
  return (label?.textContent ?? '').replace(/\s+/g, ' ').trim()
}

async function openList(from: RosterAgent[] = roster) {
  mockAgents.mockResolvedValue(from)
  renderPage()
  // The list has loaded once any agent row is on screen.
  return screen.findAllByRole('checkbox')
}

async function tick(name: RegExp) {
  const box = screen.getByRole('checkbox', { name })
  await act(async () => {
    fireEvent.click(box)
  })
  return box
}

type AxeApi = typeof import('axe-core')

// axe in jsdom: WCAG A and AA rules, colour contrast and the page-landmark
// rule off (see the limits in the header). Returns one line per violation.
async function axeViolations(root: Element): Promise<string[]> {
  let axe: AxeApi
  try {
    const loaded: unknown = await import('axe-core')
    axe = ((loaded as { default?: AxeApi }).default ?? loaded) as AxeApi
  } catch (err) {
    throw new Error(
      `BLOCKED: axe-core cannot be imported (${String(err)}) - required by spec B2A-23 and FR-046 ("Vitest axe"); declare axe-core as a devDependency`,
      { cause: err },
    )
  }
  const results = await axe.run(root, {
    runOnly: { type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] },
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  })
  return results.violations.map((v) => `${v.id} (${v.impact}): ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

describe('B2A-01: the Choose step is a checkbox list of the own agents, 1 to 50', () => {
  it('[RED] every own agent is offered as a checkbox and several ticks coexist', async () => {
    await openList()
    const boxes = screen.getAllByRole('checkbox')
    const names = boxes.map(accessibleName)
    // The B1 list's membership rule (B2A-01: "the person's own agents (the
    // B1 list)"): the built-ins are absent, each own agent exactly once.
    expect(names.some((l) => l.includes('Mia')), 'built-in Mia is not listed').toBe(false)
    expect(names.some((l) => l.includes('Planner')), 'locked Planner is not listed').toBe(false)
    expect(names.some((l) => l.includes('Judge')), 'system Judge is not listed').toBe(false)
    for (const own of ['Coder', 'Helper', 'Writer']) {
      expect(names.filter((l) => l.includes(own)), `${own} is listed exactly once`).toHaveLength(1)
    }
    // 1 to 50 means several: ticking a second agent keeps the first.
    await tick(/Coder/)
    expect(screen.getByRole('checkbox', { name: /Coder/ })).toBeChecked()
    await tick(/Writer/)
    expect(screen.getByRole('checkbox', { name: /Writer/ })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Coder/ })).toBeChecked()
  })

  it('[RED] the step shows the 50-agent note in place of the one-agent note', async () => {
    await openList()
    expect(screen.getByText(CAP_NOTE)).toBeInTheDocument()
    expect(screen.queryByText('A bundle holds one agent in this version.'), 'the B1 one-agent note is gone').toBeNull()
  })

  it('[RED] the step shows how many agents are chosen ("<n> chosen")', async () => {
    await openList()
    await tick(/Coder/)
    expect(screen.getByText('1 chosen')).toBeInTheDocument()
    await tick(/Helper/)
    await tick(/Writer/)
    expect(screen.getByText('3 chosen')).toBeInTheDocument()
    expect(screen.queryByText('1 chosen'), 'the count tracks the ticks').toBeNull()
  })

  it('[RED] with nothing ticked, Review is unavailable with the hint "Choose at least one agent to continue."', async () => {
    await openList()
    expect(screen.getByRole('button', { name: 'Review' })).toBeDisabled()
    expect(screen.getByText(NONE_HINT)).toBeInTheDocument()
    expect(screen.queryByText('Choose an agent to continue.'), 'the B1 singular hint is gone').toBeNull()
  })

  it('[RED] at CAP ticked agents every unticked checkbox is unavailable (B2-S-002)', async () => {
    const boxes = await openList(capRoster())
    expect(boxes).toHaveLength(CAP + 2)
    // Tick the first CAP (roster and DOM order agree: cap-000 … cap-499).
    await act(async () => {
      for (const box of boxes.slice(0, CAP)) fireEvent.click(box)
    })
    const state = boxes.map((b) => ({ checked: (b as HTMLInputElement).checked, disabled: (b as HTMLInputElement).disabled }))
    expect(state.filter((s) => s.checked), `exactly ${CAP} are ticked`).toHaveLength(CAP)
    for (const [i, s] of state.entries()) {
      if (!s.checked) {
        expect(s.disabled, `the unticked box ${accessibleName(boxes[i])} is unavailable at the cap`).toBe(true)
      } else {
        expect(s.disabled, `the ticked box ${accessibleName(boxes[i])} stays available`).toBe(false)
      }
    }
    expect(screen.getByText(`${CAP} chosen`)).toBeInTheDocument()
    expect(screen.getByText(CAP_NOTE), 'the cap note is on screen at the cap').toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Review' })).toBeEnabled()
  }, CAP_TEST_TIMEOUT_MS)

  it('[RED] Review asks the plan for every ticked agent (scope agents, both ids)', async () => {
    await openList()
    await tick(/Coder/)
    await tick(/Writer/)
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await waitForPlanCall()
    const call = mockPlanCreate.mock.calls[0][0] as { scope: string; agent_ids: string[] }
    expect(call.scope).toBe('agents')
    expect(call.agent_ids, 'both ticked ids travel (order-free)').toEqual(expect.arrayContaining(['a-coder', 'a-writer']))
    expect(call.agent_ids, 'the request carries exactly the ticked agents').toHaveLength(2)
  })

  it('[RED] Quick Export preselects its agent and more agents may be ticked (B2-S-009)', async () => {
    mockSearch = { wizard: 'export', preselect: 'agent:a-writer' }
    renderPage()
    const writer = await screen.findByRole('checkbox', { name: /Writer/ })
    expect(writer).toBeChecked()
    await tick(/Coder/)
    expect(screen.getByRole('checkbox', { name: /Writer/ })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Coder/ })).toBeChecked()
  })
})

describe('B2A-03 (page half): an agent-specific refusal is prefixed with that agent\'s name', () => {
  async function reviewWriterAndHelper(rejectWith: () => ApiError) {
    await openList()
    await tick(/Helper/)
    await tick(/Writer/)
    mockPlanCreate.mockRejectedValue(rejectWith())
    fireEvent.click(screen.getByRole('button', { name: 'Review' }))
    await waitForPlanCall()
  }

  it('[RED] the refusal text is prefixed with the named agent\'s name and the ticks are kept', async () => {
    await reviewWriterAndHelper(() => refusal('a-helper'))
    expect(
      await screen.findByText(`Helper: ${NO_PROMPT_TEXT}`),
      'the page prefixes the refused agent\'s name (B2A-03, r7 line 1137)',
    ).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: /Helper/ })).toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Writer/ })).toBeChecked()
    expect(screen.getByRole('button', { name: 'Review' }), 'the step stays on Choose').toBeInTheDocument()
  })

  it('[guard*] a refusal without details.agent_id shows the plain text, not a prefix', async () => {
    await reviewWriterAndHelper(() => refusal(''))
    expect(await screen.findByText(NO_PROMPT_TEXT)).toBeInTheDocument()
    expect(screen.queryByText(`Helper: ${NO_PROMPT_TEXT}`), 'no name is prefixed without details.agent_id').toBeNull()
    expect(screen.queryByText(`Writer: ${NO_PROMPT_TEXT}`), 'the prefix names the refused agent, not any ticked one').toBeNull()
  })
})

describe('B2A-23 (Choose list): the changed screen meets the accessibility rules', () => {
  it('[RED] the agent list is one group labelled "Agents to export" holding the checkboxes', async () => {
    await openList()
    const group = screen.getByRole('group', { name: 'Agents to export' })
    const boxes = screen.getAllByRole('checkbox')
    for (const box of boxes) {
      expect(group.contains(box), `${accessibleName(box)} is inside the labelled group`).toBe(true)
    }
    expect(boxes.length, 'the group holds exactly the own-agent rows').toBe(3)
  })

  it('[guard] axe finds no violation on the Choose step with the list rendered (the same harness on the surface that exists today)', async () => {
    const { container } = renderPage()
    // The Review button is on the step both before and after the rewrite, so
    // the row runs on today's surface and on the checkbox list alike.
    await screen.findByRole('button', { name: 'Review' })
    expect(await axeViolations(container), 'axe violations on the Choose step').toEqual([])
  }, 30_000)

  it('[instrument] axe reports image-alt for an image without alternative text', async () => {
    const { container } = render(<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=" />)
    const violations = await axeViolations(container)
    expect(violations.filter((line) => line.startsWith('image-alt')), 'axe sees a missing alt text in this jsdom setup').toHaveLength(1)
  }, 30_000)
})

// Helpers below the tests so the case table reads first.

async function waitForPlanCall() {
  await waitFor(() => expect(mockPlanCreate).toHaveBeenCalled())
}

// An agent-state refusal of the shape the page receives: the code's mapped
// text plus, for the agent-specific form, details.agent_id naming the agent
// (B2A-03; the Go side pins the same detail: packages_b2_plan_test.go).
function refusal(agentID: string): ApiError {
  const details = agentID ? { agent_id: agentID } : {}
  return new ApiError(422, 'refused', {
    code: 'agent_prompt_missing',
    body: JSON.stringify({ code: 'agent_prompt_missing', error: 'agent refused', details }),
  })
}
