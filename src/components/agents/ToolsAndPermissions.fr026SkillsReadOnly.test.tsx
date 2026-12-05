// FR-026 — the Skills group of an agent's Tools tab stays read-only for the
// locked system agents, and an external worker keeps its notice.
//
// Specification oracle (docs/internal/specs/skills-tools-redesign-spec.md):
//   FR-026 (line 3121): "Judge and Plan Supervisor MUST stay read-only and
//   external workers MUST keep their notice, for skills as for tools."
//   US-3 AS6 (line 811): "Given Judge or Plan Supervisor, When their Tools tab
//   opens, Then it is read-only, as today."
//   S-23 (lines 1434-1441): "every badge, including the Skills group, is
//   disabled with today's read-only notice."
//   FR-024: the Skills group's permission controls are the per-skill
//   Allow / Ask / Deny choices (strictest-wins against the global value).
//
// Lane: #2051 follow-up (epic #1963) | Author model: GLM (glm-5.3-flash)
// | Independent check: Claude Sonnet, CHECK-REPORT-7bc61c09c.md (WARN).
// Strengthening round for that check's OPEN items (nothing weakened):
//   O1 — the no-write assertion is now made only after advancing past the
//        autosave debounce: clicks run under fake timers and the assertion
//        fires after advancing past the 500 ms debounce window
//        (src/hooks/useAutoSave.ts:192, default debounceMs = 500;
//        ToolsAndPermissions.tsx:273 passes no debounceMs of its own).
//        CORRECTED after re-check CHECK-REPORT-50d233908.md item 3: this
//        click probe does NOT prove a wired, debounced save would be caught
//        for a locked agent. What is shown: the badges these clicks reach
//        are disabled (the census passes; it accepts native disabled or
//        aria-disabled, so it alone does not say which); the component
//        passes disabled={!toolsEditable || isExternal || !isDraftReady} to
//        the Skills group (ToolsAndPermissions.tsx:596; the tools editor
//        likewise :582); the house subagent_3p test records that a disabled
//        native <button> does not dispatch its click handler
//        (ToolsAndPermissions.test.tsx:628-666 — the click attempt is the
//        second test, :646-666, with that note as its comment at :659); and
//        re-check mutant a1 (onChange guard removed only) SURVIVED, so no
//        click reached onChange. The read-only promise for locked agents is
//        pinned by the disabled-attribute census below, which is what
//        FR-026 / S-23 ask ("every badge ... disabled"). O1 stays OPEN:
//        pinning the click guard needs a test driving an aria-disabled
//        badge whose native disabled attribute is unset — the deep-research
//        Allow badge of the editable-Main instrument test below is exactly
//        that (asserted aria-disabled and not disabled there), so it is the
//        natural home; no locked-agent fixture here offers that path.
//   O2 — the external worker's notice assertion is pinned to the same
//        rendered root as the Skills group and to its source-order position
//        ahead of it (ToolsAndPermissions.tsx:510 renders the notice, :588
//        the group).
//   O4 — one test renders through the real parent (AgentProfile) that
//        derives `locked` via agentKindFlags (AgentProfile.tsx:1352,
//        src/lib/agentKind.ts:66 — agent.locked === true, the backend-seeded
//        field the gateway locks for the named system roles), so the
//        read-only Skills group is reached through the real wiring, not a
//        hand-passed prop.
//
// Oracle independence: every "read-only" expectation below is derived from
// those spec lines, NOT from running the component. A skill permission
// control is read-only exactly when it cannot change a permission — natively
// disabled, or aria-disabled (the locked-badge shape the kit uses when a
// stricter global value floors the choice, FR-023) — and clicking it changes
// nothing: no badge's active state moves, and the no-write assertion after
// the debounce observes no save. For every badge this file clicks, the
// badge is disabled (the census passes; it accepts native disabled or
// aria-disabled, so it alone does not say which), and re-check mutant a1
// (onChange guard removed only) SURVIVED (CHECK-REPORT-50d233908.md item 3)
// — no click reached onChange — so the read-only promise for locked agents
// is pinned by the disabled-attribute census, not proven by the click
// probe.
//
// Presence-only disclosure: the spec pins no exact notice text ("today's
// read-only notice", S-23 line 1441; US-3 AS6 "as today"). The notice
// assertions therefore assert the notice element's presence and position —
// not its wording, which would be a characterization of whatever the
// component says today, not a spec check.
//
// The editable-Main test is an instrument control, clearly labelled: it
// renders the same census on an EDITABLE agent and requires the badges to be
// enabled. It pins the editable path (characterization — the spec does not
// describe it) so the census above is proven able to fail.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, within, act, waitFor, fireEvent } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'

// Stub the browser pieces jsdom lacks; the AgentProfile harness needs them
// (same stubs as AgentProfile.toolIterationLimitWiring.test.tsx).
class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  vi.stubGlobal('ResizeObserver', ResizeObserverStub)
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = function () {}
}
if (typeof Element !== 'undefined' && !Element.prototype.hasPointerCapture) {
  Element.prototype.hasPointerCapture = () => false
}

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => vi.fn(),
    useParams: () => ({}),
    Link: ({ children, to, ...rest }: { children?: React.ReactNode; to?: string } & Record<string, unknown>) => (
      <a href={typeof to === 'string' ? to : '#'} {...(rest as Record<string, unknown>)}>
        {children}
      </a>
    ),
  }
})

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchGodMode: vi.fn(),
  // AgentProfile's own reads/writes (the O4 parent-path test).
  fetchAgent: vi.fn(),
  fetchWorkspace: vi.fn(),
  updateAgent: vi.fn(),
  deleteAgent: vi.fn(),
  fetchSkills: vi.fn(),
  fetchProviders: vi.fn(),
  testAgentRunner: vi.fn(),
  fetchExecutorPreview: vi.fn(),
  fetchPerformanceSettings: vi.fn(),
}))

// Controllable re-auth gate (house pattern): a pass-through spy, so a write
// that fires is observable through updateAgentTools instead of a dialog.
const mockRunGated = vi.fn(async (fn: (token: string) => unknown) => fn(''))
vi.mock('@/components/settings/useReAuthGate', () => ({
  useReAuthGate: () => ({ runGated: mockRunGated, dialog: null, open: false }),
  isReAuthCancelled: vi.fn(() => false),
}))

import * as api from '@/lib/api'
import type { Agent } from '@/lib/api'
import type { AgentSkillEntry } from '@/lib/api/generated/openapi-types'
import type { ToolPolicy } from '@/components/shared/PolicyBadge'
import { ToolsAndPermissions } from './ToolsAndPermissions'
import { AgentProfile } from './AgentProfile'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// The global value (Skills & Tools, GET /security/permissions) that floors the
// badges. Empty policies = global Allow everywhere, so any lock the tests see
// comes from the agent being locked, not from the global ceiling.
const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))

vi.mock('./MCPServerPicker', () => ({ MCPServerPicker: () => null }))
vi.mock('@/components/ui/AutoSaveIndicator', () => ({ AutoSaveIndicator: () => null }))
vi.mock('@/store/ui', () => ({
  // Slices used by ToolsAndPermissions (addToast) and AgentProfile
  // (editAgentId, closeEditAgentSlideOver, editAgentWorkspaceId).
  useUiStore: (selector: (s: Record<string, unknown>) => unknown) =>
    selector({
      addToast: vi.fn(),
      toasts: [],
      editAgentId: null,
      closeEditAgentSlideOver: vi.fn(),
      editAgentWorkspaceId: null,
    }),
}))

const REGISTRY_TOOL = {
  name: 'read_file', scope: 'general', category: 'filesystem', description: 'Read file contents',
  source: 'builtin', visibility: 'full', visibility_locked: false, permission_fixed: false,
} as const

// Two skills, chosen so both read-only shapes the kit renders are exercised
// (S-23: "every badge, including the Skills group, is disabled"):
//   - deep-research: global Ask, no own override → its Allow badge is floored
//     by the stricter global value (aria-disabled shape, FR-023) and Ask/Deny
//     ride the read-only disable.
//   - web-scraper: global Allow with the agent's own stricter Deny → an active
//     own value whose badges must still not be usable.
function skill(key: string, displayName: string, configured: ToolPolicy | null, globalPolicy: ToolPolicy): AgentSkillEntry {
  const rank: Record<ToolPolicy, number> = { allow: 0, ask: 1, deny: 2 }
  const effective = configured && rank[configured] > rank[globalPolicy] ? configured : globalPolicy
  return {
    key, name: key, display_name: displayName, granted: true, project_workspace: null,
    configured_policy: configured, global_policy: globalPolicy, effective_policy: effective,
    unverified: false,
  }
}

const SKILLS: AgentSkillEntry[] = [
  skill('deep-research', 'Deep Research', null, 'ask'),
  skill('web-scraper', 'Web Scraper', 'deny', 'allow'),
]

function agentToolsResponse(skills: AgentSkillEntry[]) {
  return {
    revision: '2'.repeat(64),
    override_names: [],
    config: { builtin: { policies: {} } },
    tools: [],
    skill_entries: skills,
  }
}

// A Judge-shaped Agent as the backend seeds it (the gateway locks the named
// system roles AND keeps tool_policy_changes non-editable for them — see
// pkg/gateway/locked_system_agent_skill_policy_test.go at this head and the
// field matrix). Shape mirrors AgentProfile.toolIterationLimitWiring.test.tsx's
// baseAgent; the client derives `locked` from this field via agentKindFlags
// (AgentProfile.tsx:1352, src/lib/agentKind.ts:66). Note the component's
// documented contract: a tool_policy_changes descriptor OVERRIDES the
// blanket lock UI (ToolsAndPermissions.tsx:56-57, :112) — the two inputs are
// both server-owned and agree for these roles, which is what the server-side
// FR-026 test pins.
const JUDGE_AGENT: Agent = {
  revision: '3'.repeat(64),
  editable_fields: [],
  id: 'judge',
  name: 'Judge',
  type: 'system',
  locked: true,
  needs_model: false,
  status: 'active',
  model: 'claude-sonnet-4-6',
  description: 'Adjudicates delegation answers',
  soul: '',
  max_tool_iterations: 200,
  max_tool_iterations_source: 'global',
  max_tool_iterations_override_ignored: false,
  memory_enabled: true,
  figure: 'Omnipus',
  role: 'general',
}

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } },
  })
}

function renderSkillsTab(props: { agentId: string; agentType: 'Main' | 'system' | 'subagent_3p'; isLocked?: boolean; skills: AgentSkillEntry[] }) {
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([REGISTRY_TOOL])
  vi.mocked(api.fetchAgentTools).mockResolvedValue(agentToolsResponse(props.skills))
  vi.mocked(api.fetchGodMode).mockResolvedValue({ enabled: false, persisted: false, available: true, supported: true })
  vi.mocked(api.updateAgentTools).mockResolvedValue(agentToolsResponse(props.skills))
  const qc = makeQueryClient()
  return render(
    <QueryClientProvider client={qc}>
      <ToolsAndPermissions
        agentId={props.agentId}
        agentType={props.agentType}
        isLocked={props.isLocked}
        tools={{ builtin: { policies: {} } }}
        onChange={() => {}}
      />
    </QueryClientProvider>,
  )
}

// Renders the REAL parent (AgentProfile) for an agent fixture and opens its
// Tools tab — the path that derives `locked` from the agent object and hands
// it to ToolsAndPermissions (AgentProfile.tsx:1352, :1703-1708).
function renderJudgeProfile(agent: Agent) {
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([REGISTRY_TOOL])
  vi.mocked(api.fetchAgentTools).mockResolvedValue(agentToolsResponse(SKILLS))
  vi.mocked(api.fetchGodMode).mockResolvedValue({ enabled: false, persisted: false, available: true, supported: true })
  vi.mocked(api.updateAgentTools).mockResolvedValue(agentToolsResponse(SKILLS))
  vi.mocked(api.fetchAgent).mockResolvedValue(agent)
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchPerformanceSettings).mockResolvedValue({ max_tool_iterations: 200 } as never)
  vi.mocked(api.fetchExecutorPreview).mockReturnValue(new Promise(() => {}))
  vi.mocked(api.updateAgent).mockResolvedValue(agent)
  const qc = makeQueryClient()
  return render(
    <QueryClientProvider client={qc}>
      <AgentProfile agentId={agent.id} />
    </QueryClientProvider>,
  )
}

// Both reads answered and one settle tick: the agent-tools GET has landed
// (isDraftReady hydration effect ran) and the global value is in. After this,
// "disabled" can no longer mean "still loading" — it can only mean locked or
// external, which is exactly the state FR-026 pins.
async function readsSettled() {
  await screen.findByTestId('skills-group')
  await waitFor(() => expect(permissions().seen.some(({ method }) => method === 'GET')).toBe(true))
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
}

// The three FR-024 permission controls of one skill row (typed as buttons so
// the census can read the native `disabled` property).
function rowBadges(row: HTMLElement): HTMLButtonElement[] {
  return within(row).getAllByRole('button', { name: /^(Allow|Ask|Deny)$/ }) as HTMLButtonElement[]
}

// Census (S-23): every badge, in every skill row of the Skills group, is
// unusable — natively disabled, or aria-disabled when a stricter global value
// floors the choice. Each badge carries its own message so a failure names the
// exact skill and policy that went enabled.
function expectEveryBadgeReadonly(group: HTMLElement): HTMLButtonElement[] {
  const rows = within(group).getAllByTestId(/^agent-skill-row-/)
  expect(rows.length).toBeGreaterThan(0)
  for (const row of rows) {
    const skillName = row.querySelector('span')?.textContent ?? rowSkillName(row)
    const badges = rowBadges(row)
    expect(badges.length, `${skillName}: Allow/Ask/Deny controls`).toBe(3)
    for (const badge of badges) {
      const label = badge.textContent ?? ''
      const usable = !badge.disabled && badge.getAttribute('aria-disabled') !== 'true'
      expect(usable, `${skillName} / ${label} must not be enabled for this agent (FR-026, S-23)`).toBe(false)
    }
  }
  return rows.flatMap((row) => rowBadges(row))
}

function rowSkillName(row: HTMLElement): string {
  return row.getAttribute('data-testid') ?? ''
}

// Behaviour, not just attributes (CHECK O1): clicking every badge changes
// nothing — no badge's active state (aria-pressed) moves — and the no-write
// assertion observes no PUT and no PATCH after the autosave debounce.
// Scope, corrected after CHECK-REPORT-50d233908.md item 3: every badge this
// helper is called on is disabled (the census passes; it accepts native
// disabled or aria-disabled, so it alone does not say which). The component
// passes disabled={!toolsEditable || isExternal || !isDraftReady} to the
// Skills group (ToolsAndPermissions.tsx:596; the tools editor likewise
// :582), and the house subagent_3p test records that a disabled native
// <button> does not dispatch its click handler
// (ToolsAndPermissions.test.tsx:628-666 — the click attempt is the second
// test, :646-666, with that note as its comment at :659) — consistent with
// re-check mutant a1 (onChange guard removed only) SURVIVING this file: no
// click reached onChange. This probe therefore does not prove a wired or
// debounced save would be caught; the read-only promise for these agents is
// pinned by the disabled-attribute census (FR-026 / S-23, "every badge ...
// disabled"). The probe is kept as an observation: fireEvent drives the
// handler layer directly (see the house subagent_3p pattern cited above)
// and would catch a regression that both enables badges AND wires a write.
// The clicks run under fake timers
// and the no-write assertion fires only after advancing past the 500 ms
// debounce window (src/hooks/useAutoSave.ts:192, default debounceMs = 500;
// the Tools tab passes no debounceMs of its own —
// ToolsAndPermissions.tsx:273). The tools PUT and the global-permissions
// PATCH are the only write edges the tab has; both are observed. O1 stays
// OPEN: pinning the click guard needs a test driving an aria-disabled badge
// whose native disabled attribute is unset — the deep-research Allow badge
// of the editable-Main instrument test below (asserted aria-disabled and
// not disabled there) is the natural home.
async function expectClicksChangeNothingPastSaveWindow(badges: HTMLButtonElement[]) {
  const before = badges.map((b) => b.getAttribute('aria-pressed'))
  vi.useFakeTimers()
  try {
    for (const badge of badges) {
      fireEvent.click(badge)
    }
    // Past the debounce (500 ms, useAutoSave.ts:192) and past any immediate
    // follow-up window; scope note above applies — for disabled badges this
    // observes no save, it does not prove a wired save would be caught
    // (re-check mutant a1 survived).
    await act(async () => { vi.advanceTimersByTime(500) })
    await act(async () => { vi.advanceTimersByTime(1000) })
    await act(async () => {})
    expect(api.updateAgentTools).not.toHaveBeenCalled()
    expect(permissions().patches()).toEqual([])
  } finally {
    vi.useRealTimers()
  }
  expect(badges.map((b) => b.getAttribute('aria-pressed'))).toEqual(before)
}

describe('FR-026 — the agent Tools tab Skills group (skills as for tools)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockRunGated.mockImplementation(async (fn: (token: string) => unknown) => fn(''))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('Judge: every skill permission control is read-only and the read-only notice is present', async () => {
    // agentId 'judge' and agentType 'system' are the seeded Locked System
    // Agent's identity (src/lib/omnipus.ts JUDGE_AGENT_ID); the parent-path
    // rendering of the same agent is pinned by the AgentProfile test below.
    const { container } = renderSkillsTab({ agentId: 'judge', agentType: 'system', isLocked: true, skills: SKILLS })
    await readsSettled()
    const group = screen.getByTestId('skills-group')
    const badges = expectEveryBadgeReadonly(group)
    expect(badges.length).toBe(SKILLS.length * 3)
    await expectClicksChangeNothingPastSaveWindow(badges)
    // Presence-only: the spec pins "today's read-only notice" (S-23) with no
    // exact text, so this asserts the notice element is there, not its wording.
    expect(within(container).getByTestId('locked-agent-readonly-notice')).toBeInTheDocument()
  })

  it('Plan Supervisor: every skill permission control is read-only and the read-only notice is present', async () => {
    const { container } = renderSkillsTab({ agentId: 'plansupervisor', agentType: 'system', isLocked: true, skills: SKILLS })
    await readsSettled()
    const group = screen.getByTestId('skills-group')
    const badges = expectEveryBadgeReadonly(group)
    expect(badges.length).toBe(SKILLS.length * 3)
    await expectClicksChangeNothingPastSaveWindow(badges)
    // Presence-only, as above: the spec pins no exact notice text.
    expect(within(container).getByTestId('locked-agent-readonly-notice')).toBeInTheDocument()
  })

  it('external worker (subagent_3p): the Skills group keeps the external notice, not the locked-agent one', async () => {
    const { container } = renderSkillsTab({ agentId: 'worker-1', agentType: 'subagent_3p', skills: SKILLS })
    await readsSettled()
    // FR-026: "external workers MUST keep their notice … for skills as for
    // tools." The spec quotes no exact text, so: the notice element is
    // present in the SAME rendered root as the Skills group (CHECK O2) and
    // ahead of it in source order (ToolsAndPermissions.tsx:510 notice,
    // :588 group) — and it is the external worker's own, not the
    // locked-agent notice substituted for it.
    const notice = within(container).getByTestId('external-cli-tools-notice')
    const group = screen.getByTestId('skills-group')
    expect(notice.compareDocumentPosition(group) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0)
    expect(within(container).queryByTestId('locked-agent-readonly-notice')).not.toBeInTheDocument()
    // "For skills as for tools": the notice exists because per-agent skill (as
    // tool) policy does not govern an external runner, so the group must offer
    // no working permission control either — inferred from the notice's own
    // meaning and the field matrix, asserted here as part of FR-026's pin.
    const badges = expectEveryBadgeReadonly(group)
    await expectClicksChangeNothingPastSaveWindow(badges)
  })

  it('Judge through the real parent (AgentProfile): the backend-seeded locked system agent renders a read-only Skills group (CHECK O4)', async () => {
    // The parent derives `locked` with agentKindFlags (AgentProfile.tsx:1352;
    // src/lib/agentKind.ts:66 — agent.locked === true, the field the gateway
    // seeds for the named system roles) and hands it to ToolsAndPermissions
    // (AgentProfile.tsx:1703-1708). This test walks that whole path: agent
    // object → flags → Tools tab → Skills group census, no hand-passed prop.
    // Its census is the same one proven able to fail by the component-level
    // mutants (probe2: through this parent path too, the disabled mutation
    // is caught).
    renderJudgeProfile(JUDGE_AGENT)
    await screen.findByText('Judge')
    const trigger = screen.getByTestId('tab-tools')
    trigger.focus()
    fireEvent.keyDown(trigger, { key: 'Enter' })
    fireEvent.click(trigger)
    await readsSettled()
    const group = screen.getByTestId('skills-group')
    const badges = expectEveryBadgeReadonly(group)
    expect(badges.length).toBe(SKILLS.length * 3)
    await expectClicksChangeNothingPastSaveWindow(badges)
    // AgentProfile renders the profile (and its Tools tab) through a Radix
    // portal, so the notice is asserted at document level; the Skills group
    // the census just read came from that same portal content.
    expect(screen.getByTestId('locked-agent-readonly-notice')).toBeInTheDocument()
  })

  it('instrument control — an editable Main agent has enabled skill badges and no notice (the census can fail)', async () => {
    // Characterization of the editable path, kept so the read-only census
    // above is proven able to distinguish enabled from disabled: same census,
    // opposite requirement, per elicify-test-writing's "test the instrument".
    // Per-skill expectations (FR-023 strictest-wins, not FR-026): with a
    // global Allow, web-scraper's three badges are all genuinely enabled;
    // deep-research's Allow stays aria-disabled because the global Ask floors
    // it — proving the census sees the aria-disabled shape as locked, too.
    renderSkillsTab({ agentId: 'agent-1', agentType: 'Main', skills: SKILLS })
    const group = await screen.findByTestId('skills-group')
    await waitFor(() => {
      const rows = within(group).getAllByTestId(/^agent-skill-row-/)
      expect(rows.length).toBe(SKILLS.length)
      const bySkill = (key: string) => rows.find((r) => r.getAttribute('data-testid') === `agent-skill-row-${key}`)!
      for (const badge of rowBadges(bySkill('web-scraper'))) {
        expect(badge, `web-scraper / ${badge.textContent}`).toBeEnabled()
      }
      const deepAllow = rowBadges(bySkill('deep-research')).find((b) => b.textContent === 'Allow')!
      // Floored by the stricter global Ask (FR-023): not natively disabled —
      // it stays focusable — but aria-disabled, the shape the census reads.
      expect(deepAllow.getAttribute('aria-disabled'), 'deep-research / Allow (global Ask floor, FR-023)').toBe('true')
      expect(deepAllow.disabled, 'deep-research / Allow is focusable, not natively disabled').toBe(false)
    })
    expect(screen.queryByTestId('locked-agent-readonly-notice')).not.toBeInTheDocument()
    expect(screen.queryByTestId('external-cli-tools-notice')).not.toBeInTheDocument()
  })
})
