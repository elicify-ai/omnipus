// ToolPolicyEditor.locks.test.tsx — Skills & Tools redesign (#1963, epic
// #1519, page F), order 22 (S-19, S-22, S-24; FR-023, FR-024; Dataset D1
// screen rows).
//
// Oracle: skills-tools-redesign-spec.md FR-023 ("In an agent's Tools tab,
// badges looser than the global value MUST be disabled, with the tooltip
// 'The global setting is Ask. Set it to Allow on Skills & Tools first.'
// (or 'The global setting is Deny. Change it on Skills & Tools first.')")
// and the D1 screen rows (agent looser than global → disabled with the
// reason; the stored looser value is kept, never widened silently).
// FR-024: the agent Tools tab's Skills group lists the granted skills with
// Allow / Ask / Deny, or reads "No skills granted. Grant skills on this
// agent's Skills tab." S-22's screen half: Omnipus's `write-skill` row has
// its Ask badge disabled with the visible reason "Omnipus takes no per-agent
// Ask; set Ask globally or use Deny.", linked with aria-describedby — and a
// disabled control is never clickable (the 422 API half is order 14).
//
// CHECK round 1 F4 strengthening: the category is expanded through its
// disclosure the way a person does, every badge query is scoped with
// `within` to its own tool row, badge names are exact (anchored — no
// "Always Allow" or other containing text matches), and a disabled badge's
// no-op is OBSERVED through the onChange spy, not inferred from its
// disabled state.
//
// RED today: the editor takes globalPolicies but does not disable or
// explain looser agent values, so every guard below fails; the Skills group
// does not exist yet, so the S-22/S-24 cases fail at their named BLOCKED
// guard (FR-024's Skills group is required by spec line 90 / FR-024).

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { RegistryTool, AgentToolsCfg } from '@/lib/api'
import type { AgentSkillEntry } from '@/lib/api/generated/openapi-types'
import { ToolPolicyEditor } from './ToolPolicyEditor'

const tools: RegistryTool[] = [
  {
    name: 'write_file',
    description: 'Write a file.',
    scope: 'core',
    category: 'file',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  },
]

function mountEditor(
  value: { policies: Record<string, 'allow' | 'ask' | 'deny'> },
  globalPolicies: { policies: Record<string, 'allow' | 'ask' | 'deny'> },
  onChange: (next: { policies: Record<string, 'allow' | 'ask' | 'deny'> }) => void = () => {},
) {
  return render(
    <ToolPolicyEditor
      tools={tools}
      value={value}
      globalPolicies={globalPolicies}
      onChange={onChange}
    />,
  )
}

// The category groups start collapsed (ToolPolicyEditor's per-category
// DisclosureRow); expand the Files group the way a person does — through its
// disclosure control (CHECK round 1 F4; the editor's category label for
// 'file' is "Files").
async function expandFilesCategory() {
  const user = userEvent.setup()
  const trigger = screen
    .getAllByRole('button', { name: /^files/i })
    .find((b) => b.getAttribute('aria-expanded') !== undefined)
  if (trigger && trigger.getAttribute('aria-expanded') === 'false') {
    await user.click(trigger)
  }
}

// The write_file row, scoped with `within` so no other control can satisfy
// the query (CHECK round 1 F4).
function fileRow() {
  return within(screen.getByTestId('tool-row-write_file'))
}

// CA V-4 (decisions/2026-12-04-ca-2051-v4-locked-badge.md) on spec line 1031
// (cited as 1029 in the R8 list — same sentence): a locked badge is
// `aria-disabled`, stays focusable, and activation (click, Enter, Space)
// changes nothing. At unit scope the observable of "no policy change, no
// request" is `onChange` never being called; requests do not exist in the
// editor's unit harness (fetch is mocked at the network edge). Clicking the
// badge opens its reason tooltip — that is not a policy change and is judged
// separately by the tooltip assertions that follow each call.
async function expectLockedFocusable(
  user: ReturnType<typeof userEvent.setup>,
  control: HTMLElement,
  onChange: ReturnType<typeof vi.fn>,
  when: string,
) {
  expect(control, `${when}: the locked control carries aria-disabled="true" (spec line 1031, CA V-4)`)
    .toHaveAttribute('aria-disabled', 'true')
  expect(control).not.toBeDisabled()
  control.focus()
  expect(document.activeElement, `${when}: the locked control can take focus (spec line 1031, CA V-4)`)
    .toBe(control)
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.click(control)
  expect(onChange, `${when}: a click on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control, 'a locked permission still receives real focus').toHaveFocus()
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, `${when}: Enter on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, `${when}: Space on the locked control changes nothing (CA V-4)`).not.toHaveBeenCalled()
  expect(control).toHaveAttribute('aria-pressed', 'false')
}

describe('ToolPolicyEditor — global locks (order 22)', () => {
  it('S-19/D1#3: an agent Allow under a global Ask is disabled with the Ask tooltip', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await expectLockedFocusable(user, allow, onChange, 'S-19/D1#3: the locked Allow under a global Ask')
    expect(allow).toHaveAccessibleDescription(/the global setting is ask/i)
  })

  it('S-19/D1#4: an agent Allow under a global Deny is disabled with the Deny tooltip', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'deny' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await expectLockedFocusable(user, allow, onChange, 'S-19/D1#4: the locked Allow under a global Deny')
    expect(allow).toHaveAccessibleDescription(/the global setting is deny/i)
  })

  it('S-22 screen half (D1 row 8): a disabled looser control is observed to never change the value', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await user.click(allow)
    // The no-op is OBSERVED, not inferred: the click fires no change and the
    // stored looser value is kept, never widened silently through the lock.
    expect(onChange).not.toHaveBeenCalled()
    await expectLockedFocusable(user, fileRow().getByRole('button', { name: /^allow$/i }), onChange, 'S-22: after the click the looser control is still locked')
  })

  it('FR-023: the tooltip names where to change it', async () => {
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } })
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    expect(allow).toHaveAccessibleDescription(/skills & tools/i)
  })
})

// ── S-22 and S-24: the Skills group on the real agent Tools tab ────────────
//
// FR-024 puts the Skills group on the agent's Tools tab (spec line 90:
// ToolPolicyEditor gains it, hosted by ToolsAndPermissions). The tests drive
// the real tab so the data path is the real one — fetchAgentTools already
// carries the generated AgentSkillEntry[] (contract-first #8, C-4 landed);
// only the rendering is missing. Every mock is at the network edge.
import { ToolsAndPermissions } from '../agents/ToolsAndPermissions'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchProviders: vi.fn(),
  fetchSkills: vi.fn().mockResolvedValue([]),
  fetchGodMode: vi.fn(),
  isApiError: vi.fn(() => false),
}))
vi.mock('@/hooks/useAutoSave', () => ({
  useAutoSave: vi.fn(() => ({ status: 'idle', error: undefined, lastSavedAt: undefined, saveNow: vi.fn() })),
}))
vi.mock('@/components/ui/AutoSaveIndicator', () => ({
  AutoSaveIndicator: () => null,
}))
vi.mock('../agents/MCPServerPicker', () => ({
  MCPServerPicker: () => null,
}))
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})
vi.mock('@/store/ui', () => ({
  useUiStore: () => ({ addToast: vi.fn() }),
}))

import * as api from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: { 'write-skill': 'ask' }, visibility: {},
  skill_visibility: { 'write-skill': 'name_and_description' }, skill_trust: 'ask',
}))

// S-22's Given: Omnipus's Tools tab, its `write-skill` row (Omnipus's own
// skill, granted; global Ask; no per-agent value — per-agent Ask is refused
// for Omnipus).
const WRITE_SKILL: AgentSkillEntry = {
  key: 'write-skill',
  name: 'write-skill',
  display_name: 'Write Skill',
  granted: true,
  project_workspace: null,
  configured_policy: null,
  global_policy: 'ask',
  effective_policy: 'ask',
  unverified: false,
}

const OMNIPUS_TOOLS: AgentToolsCfg = { builtin: { policies: {} } }
const revision = '0'.repeat(64)

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } },
  })
}

function tabWrapper({ children }: { children: React.ReactNode }) {
  return <QueryClientProvider client={makeQueryClient()}>{children}</QueryClientProvider>
}

// The Skills group renders inside the editor. A person sees it as a group of
// the agent's granted skills; the pack's BLOCKED convention names the
// missing element loudly instead of failing on a bare locator.
async function skillsGroup(): Promise<HTMLElement> {
  // Wait for the real agent-tools and permission queries, not a synchronous
  // post-render lookup that rejects a correct asynchronously hydrated group.
  return await waitFor(() => {
    const group = screen.queryByTestId('skills-group')
    if (!group) {
      throw new Error(
        'BLOCKED: the agent Tools tab Skills group (FR-024; spec C-table line 90: ToolPolicyEditor gains the Skills group) is not implemented',
      )
    }
    return group
  })
}

describe('ToolPolicyEditor — Skills group (order 22: S-22, S-24)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.fetchRegistryTools).mockResolvedValue([])
    vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
    vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([])
    vi.mocked(api.fetchProviders).mockResolvedValue([])
    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false,
      persisted: true,
      available: true,
      supported: true,
    })
  })

  it('S-22: Omnipus write-skill Ask badge is disabled with the Omnipus reason, and clicking it changes nothing', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: OMNIPUS_TOOLS,
      tools: [],
      skill_entries: [WRITE_SKILL],
    })
    vi.mocked(api.updateAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: OMNIPUS_TOOLS,
      tools: [],
      skill_entries: [WRITE_SKILL],
    })

    render(
      <ToolsAndPermissions
        agentId="omnipus"
        agentType="Main"
        tools={OMNIPUS_TOOLS}
        onChange={onChange}
      />,
      { wrapper: tabWrapper },
    )
    const group = await skillsGroup()

    const ask = within(group).getByRole('button', { name: /^ask$/i })
    expect(ask).toBeDisabled()
    // The visible reason is linked with aria-describedby (S-22's exact text).
    expect(ask).toHaveAccessibleDescription(
      'Omnipus takes no per-agent Ask; set Ask globally or use Deny.',
    )
    // No click path: the disabled badge fires no change and no write.
    await user.click(ask)
    expect(onChange).not.toHaveBeenCalled()
    expect(api.updateAgentTools).not.toHaveBeenCalled()
  })

  it('S-24: an agent with no granted skills reads the grant-here sentence', async () => {
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: OMNIPUS_TOOLS,
      tools: [],
      skill_entries: [],
    })

    render(
      <ToolsAndPermissions
        agentId="agent-custom"
        agentType="Main"
        tools={OMNIPUS_TOOLS}
        onChange={() => {}}
      />,
      { wrapper: tabWrapper },
    )
    const group = await skillsGroup()
    expect(
      within(group).getByText("No skills granted. Grant skills on this agent's Skills tab."),
    ).toBeInTheDocument()
  })
})

// Preserve e5's original pointer-first cases independently of the re-aim's explicit-focus path.
describe('e5 preserved pointer-first fixture and assertions', () => {
function mountEditor(
  value: { policies: Record<string, 'allow' | 'ask' | 'deny'> },
  globalPolicies: { policies: Record<string, 'allow' | 'ask' | 'deny'> },
  onChange: (next: { policies: Record<string, 'allow' | 'ask' | 'deny'> }) => void = () => {},
) {
  return render(
    <ToolPolicyEditor
      tools={tools}
      value={value}
      globalPolicies={globalPolicies}
      onChange={onChange}
    />,
  )
}

// The category groups start collapsed (ToolPolicyEditor's per-category
// DisclosureRow); expand the Files group the way a person does — through its
// disclosure control (CHECK round 1 F4; the editor's category label for
// 'file' is "Files").
async function expandFilesCategory() {
  const user = userEvent.setup()
  const trigger = screen
    .getAllByRole('button', { name: /^files/i })
    .find((b) => b.getAttribute('aria-expanded') !== undefined)
  if (trigger && trigger.getAttribute('aria-expanded') === 'false') {
    await user.click(trigger)
  }
}

// The write_file row, scoped with `within` so no other control can satisfy
// the query (CHECK round 1 F4).
function fileRow() {
  return within(screen.getByTestId('tool-row-write_file'))
}

// Spec line 1029: a locked badge is aria-disabled and stays focusable.
function expectLockedFocusable(badge: HTMLElement) {
  expect(badge).toHaveAttribute('aria-disabled', 'true')
  expect(badge).not.toBeDisabled()
}

// FR-023/S-19: preserve focusability AND observe inert pointer/keyboard input.
// Row 6 keeps its existing explicit click/no-write proof and body unchanged.
async function expectLockedFocusableAndInert(badge: HTMLElement, onChange: ReturnType<typeof vi.fn>) {
  expectLockedFocusable(badge)
  const user = userEvent.setup()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.click(badge)
  expect(onChange, 'a pointer click on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge, 'a locked permission still receives real focus').toHaveFocus()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard('{Enter}')
  expect(onChange, 'Enter on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
  await user.keyboard(' ')
  expect(onChange, 'Space on a locked permission must not write a value').not.toHaveBeenCalled()
  expect(badge).toHaveAttribute('aria-pressed', 'false')
}

describe('ToolPolicyEditor — global locks (order 22)', () => {
  it('S-19/D1#3: an agent Allow under a global Ask is disabled with the Ask tooltip', async () => {
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await expectLockedFocusableAndInert(allow, onChange)
    expect(allow).toHaveAccessibleDescription(/the global setting is ask/i)
  })

  it('S-19/D1#4: an agent Allow under a global Deny is disabled with the Deny tooltip', async () => {
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'deny' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await expectLockedFocusableAndInert(allow, onChange)
    expect(allow).toHaveAccessibleDescription(/the global setting is deny/i)
  })

  it('S-22 screen half (D1 row 8): a disabled looser control is observed to never change the value', async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } }, onChange)
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    await user.click(allow)
    // The no-op is OBSERVED, not inferred: the click fires no change and the
    // stored looser value is kept, never widened silently through the lock.
    expect(onChange).not.toHaveBeenCalled()
    expectLockedFocusable(fileRow().getByRole('button', { name: /^allow$/i }))
  })

  it('FR-023: the tooltip names where to change it', async () => {
    mountEditor({ policies: { write_file: 'allow' } }, { policies: { write_file: 'ask' } })
    await expandFilesCategory()
    const allow = fileRow().getByRole('button', { name: /^allow$/i })
    expect(allow).toHaveAccessibleDescription(/skills & tools/i)
  })
})


})
