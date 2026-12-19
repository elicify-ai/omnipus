// AgentProfile.crossAgentSkillOverride.test.tsx — RED for UAT-2 finding F2
// (tester REPORT-2.md F2, validator REPORT-2.md STEP 2 CONFIRMED; PM+CA
// decision 2026-12-05-night-2051-sort-fix-before-landing.md, CA addition).
//
// Oracle (spec, never the implementation):
// - C-21 (per-agent skill permission row): `PUT /agents/{id}/tools` carries
//   `skills.policies` as the complete set of overrides of THAT agent; a
//   request that omits `skills` keeps the stored ones.
// - C-23: a per-agent writer's skill set is the agent's own; an installed
//   key may be set "granted or not" — nothing licenses carrying another
//   agent's skill policy in the request.
// - FR-061 rider (#1411): reopening an agent's editor does not reload the
//   page — the sheet stays mounted across agents in one browser session,
//   which is exactly the state this defect lives in.
//
// Hands-on evidence being pinned (tester browser-out/):
//   ST19-put-mia-tools-edit-skill-deny-request.json  — Mia's own change.
//   XAGENT-put-jim-tools-get_usage-ask-request.json  — Jim's PUT carried
//     config.skills.policies["notes-helper"]="deny" although Jim's GET
//     (XAGENT-get-jim-tools-before-change.json) contained zero notes-helper
//     occurrences and Jim is not granted it. A page reload before opening
//     the next sheet avoids it.
//
// Harness: the real AgentProfile sheet (the app hosts one editor and swaps
// agentId) + real ToolsAndPermissions + real useAutoSave; doubles only at
// the @/lib/api edges, the re-auth gate and the router. Fixtures model the
// real wire: GET /agents/{id} carries NO tools_cfg (no gateway read path
// populates it — pkg/gateway/rest_tools_test.go::
// TestUpdateAgentTools_PolicyOnlyUpdatePreservesMCPBindings, chain link 1),
// so the editor's parent state is the only place a previous agent's echoed
// save can survive into the next agent's request.
//
// RED on d01796612: Jim's request body carries the leaked
// skills.policies["notes-helper"]="deny" (the stale parent state is spread
// into the outgoing cfg), and Jim's stored rules change on A's save path.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor, fireEvent, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Agent, AgentToolsResponse, RegistryTool, Skill } from '@/lib/api'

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
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})

// The API edges only. Everything between them — the sheet, the tools editor,
// the skill rows and the auto-save — is the code under test.
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchAgent: vi.fn(),
  fetchWorkspace: vi.fn(),
  updateAgent: vi.fn(),
  fetchSkills: vi.fn(),
  fetchProviders: vi.fn(),
  fetchActivity: vi.fn(),
  testAgentRunner: vi.fn(),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchGodMode: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  fetchPermissionSettings: vi.fn(),
}))

vi.mock('@/components/settings/useReAuthGate', () => ({
  useReAuthGate: () => ({ runGated: (fn: (token: string) => unknown) => fn(''), dialog: null, open: false }),
  isReAuthCancelled: vi.fn(() => false),
}))

import * as api from '@/lib/api'
import { AgentProfile } from './AgentProfile'
import { mockCoreAgent, COMMON_EDITABLE_FIELDS } from './agentProfileTestFixtures'

// ── Fixtures (the real wire, per the receipts named above) ────────────────────

const REVISION_MIA = 'a'.repeat(64)
const REVISION_JIM = 'b'.repeat(64)

// The global ceiling (GET /security/permissions): notes-helper sits at Ask
// globally, exactly as in the tester's session.
const CEILING = { read_file: 'allow', ToolSearch: 'allow', get_usage: 'ask', bash: 'ask' } as const

const MIA_POLICIES = { read_file: 'allow', ToolSearch: 'allow', get_usage: 'deny', bash: 'ask' }
const JIM_POLICIES = { read_file: 'allow', ToolSearch: 'allow', get_usage: 'deny', bash: 'deny' }
// Own overrides differ from the ceiling: Mia tightens get_usage; Jim
// tightens get_usage and bash (the tester's XAGENT GET shape).
const MIA_OVERRIDES = ['get_usage']
const JIM_OVERRIDES = ['bash', 'get_usage']

const NOTES_HELPER_ENTRY = {
  key: 'notes-helper',
  name: 'notes-helper',
  display_name: 'Notes Helper',
  granted: true,
  project_workspace: null,
  configured_policy: null,
  global_policy: 'ask',
  effective_policy: 'ask',
  unverified: true,
} as const

const GET_USAGE_TOOL: RegistryTool = {
  name: 'get_usage',
  scope: 'core',
  category: 'platform',
  description: 'Report token usage',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}
const REGISTRY: RegistryTool[] = [
  GET_USAGE_TOOL,
  {
    name: 'read_file',
    scope: 'general',
    category: 'filesystem',
    description: 'Read file contents',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
  },
]

// The stored rules the server holds for each agent BEFORE anything is saved.
// GET /agents/{id}/tools reads exactly this; no tools_cfg on the agent GET.
const stored: Record<string, { config: Record<string, unknown>; skillEntries: unknown[]; overrides: string[] }> = {}

function seedStore() {
  stored.mia = {
    config: { builtin: { policies: { ...MIA_POLICIES } }, mcp: { servers: [] } },
    skillEntries: [NOTES_HELPER_ENTRY],
    overrides: [...MIA_OVERRIDES],
  }
  stored.jim = {
    config: { builtin: { policies: { ...JIM_POLICIES } }, mcp: { servers: [] } },
    skillEntries: [],
    overrides: [...JIM_OVERRIDES],
  }
}

function agentFixture(id: string, name: string, skills: string[]): Agent {
  // Faithful: no tools_cfg — the gateway read path never populates it.
  return {
    ...mockCoreAgent,
    revision: id === 'mia' ? REVISION_MIA : REVISION_JIM,
    id,
    name,
    type: 'core',
    locked: false,
    editable_fields: COMMON_EDITABLE_FIELDS,
    skills,
  } as Agent
}

function skillsFixture(): Skill[] {
  return [{ id: 'notes-helper', name: 'notes-helper' } as Skill]
}

// The double's write applies the real preservation semantics of
// PUT /agents/{id}/tools (C-21): the submitted builtin map replaces, mcp and
// skills are kept when the request omits them. The response echoes the STORED
// config, as the server does.
function applyToolsWrite(id: string, cfg: Record<string, unknown>): Record<string, unknown> {
  const prev = stored[id].config
  const next: Record<string, unknown> = { builtin: cfg.builtin ?? prev.builtin }
  if (cfg.mcp !== undefined) next.mcp = cfg.mcp
  else if (prev.mcp !== undefined) next.mcp = prev.mcp
  if (cfg.skills !== undefined) next.skills = cfg.skills
  else if (prev.skills !== undefined) next.skills = prev.skills
  stored[id].config = next
  return next
}

function toolsResponse(id: string, config: Record<string, unknown>): AgentToolsResponse {
  return {
    revision: id === 'mia' ? REVISION_MIA : REVISION_JIM,
    override_names: [...stored[id].overrides],
    config,
    tools: [],
    skill_entries: stored[id].skillEntries,
  } as unknown as AgentToolsResponse
}

beforeEach(() => {
  vi.clearAllMocks()
  seedStore()
  vi.mocked(api.fetchAgent).mockImplementation(async (id: string) => agentFixture(id, id === 'mia' ? 'Mia' : 'Jim', id === 'mia' ? ['notes-helper'] : []))
  vi.mocked(api.fetchSkills).mockResolvedValue(skillsFixture())
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchActivity).mockResolvedValue({ events: [] } as never)
  vi.mocked(api.fetchWorkspace).mockResolvedValue(undefined as never)
  vi.mocked(api.updateAgent).mockImplementation(async (id: string) => agentFixture(id, id === 'mia' ? 'Mia' : 'Jim', []))
  vi.mocked(api.testAgentRunner).mockResolvedValue({} as never)
  vi.mocked(api.fetchRegistryTools).mockResolvedValue(REGISTRY)
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchAgentTools).mockImplementation(async (id: string) => toolsResponse(id, stored[id].config))
  vi.mocked(api.updateAgentTools).mockImplementation(async (id: string, cfg) => {
    const config = applyToolsWrite(id, cfg.config as Record<string, unknown>)
    stored[id].overrides = [...cfg.override_names]
    return { ...toolsResponse(id, config), override_names: cfg.override_names }
  })
  vi.mocked(api.fetchGodMode).mockResolvedValue({ enabled: false, persisted: false, available: true, supported: true })
  vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([])
  vi.mocked(api.fetchPermissionSettings).mockResolvedValue({
    policies: CEILING,
    skill_policies: { 'notes-helper': 'ask' },
    visibility: {},
    skill_visibility: {},
    skill_trust: 'ask',
  } as never)
})

function mountSheet(agentId: string, qc: QueryClient) {
  return render(
    <QueryClientProvider client={qc}>
      <AgentProfile agentId={agentId} />
    </QueryClientProvider>,
  )
}

async function openToolsTab(agentName: string) {
  // The sheet renders its tabs only after the agent query resolves; wait for
  // the sheet itself first (the pattern of AgentProfile.staleSkillGrants).
  await screen.findByText(agentName)
  const trigger = await screen.findByTestId('tab-tools')
  trigger.focus()
  fireEvent.keyDown(trigger, { key: 'Enter' })
  fireEvent.click(trigger)
  const panel = await screen.findByRole('tabpanel')
  return panel
}

describe('F2 — one editor session: a skill override saved for agent A never reaches agent B', () => {
  it('carries only agent B’s own change in B’s request and leaves B’s stored rules byte-identical until B saves', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } })
    const { rerender, unmount } = mountSheet('mia', qc)
    await openToolsTab('Mia')

    // Mia's sheet: her granted notes-helper row, then her own change — Deny.
    const row = await screen.findByTestId('agent-skill-row-notes-helper')
    const deny = within(row).getByRole('button', { name: 'Deny' })
    await waitFor(() => expect(deny).toBeEnabled())
    fireEvent.click(deny)

    // Instrument control (the check can see the failure): Mia's own save
    // carries her intended skill override.
    await waitFor(() => expect(api.updateAgentTools).toHaveBeenCalledWith('mia', expect.anything(), ''), { timeout: 4000 })
    expect(vi.mocked(api.updateAgentTools).mock.calls[0][1].config).toMatchObject({
      skills: { policies: { 'notes-helper': 'deny' } },
    })

    // Pin (b): the save on A leaves Jim's stored rules byte-identical — no
    // skill policy for a skill Jim is not granted.
    const jimBefore = JSON.stringify(stored.jim.config)
    expect(jimBefore).not.toContain('notes-helper')
    expect(JSON.parse(jimBefore)).toEqual({ builtin: { policies: JIM_POLICIES }, mcp: { servers: [] } })

    // Same mounted sheet, no reload (FR-061): switch to Jim.
    rerender(
      <QueryClientProvider client={qc}>
        <AgentProfile agentId="jim" />
      </QueryClientProvider>,
    )

    // Jim's sheet: same editor, no reload (FR-061). Re-select the Tools tab
    // in case the sheet resets its active tab when the agentId changes.
    await openToolsTab('Jim')
    // Jim's data hydrates: he is granted nothing, and his own map is his own.
    await screen.findByText("No skills granted. Grant skills on this agent's Skills tab.")
    // The editor's categories start collapsed (CategorySection opens on its
    // trigger); expand Platform, where get_usage lives, then make Jim's own
    // change: get_usage Deny → Ask. findBy: the panel content hydrates after
    // the tabpanel itself appears.
    fireEvent.click((await screen.findByTestId('category-pill-platform')).closest('button')!)
    const jimRow = await screen.findByTestId('tool-row-get_usage')
    const ask = within(jimRow).getByRole('button', { name: 'Ask' })
    await waitFor(() => expect(ask).toBeEnabled())
    fireEvent.click(ask)

    // Pin (a): Jim's request contains ONLY Jim's own change — no skills key,
    // no notes-helper anywhere, builtin delta exactly get_usage, and any mcp
    // it carries is Jim's own stored value.
    await waitFor(() => expect(api.updateAgentTools).toHaveBeenCalledWith('jim', expect.anything(), ''), { timeout: 4000 })
    const jimCalls = vi.mocked(api.updateAgentTools).mock.calls.filter(([id]) => id === 'jim')
    expect(jimCalls).toHaveLength(1)
    const body = jimCalls[0][1] as { config: Record<string, unknown> }
    expect(
      body.config,
      'C-21/C-23: agent B’s PUT carries only B’s own change — the leaked skills block is the defect',
    ).not.toHaveProperty('skills')
    expect(JSON.stringify(body), 'no skill policy from agent A may reach agent B’s request').not.toContain('notes-helper')
    expect(body.config.builtin).toEqual({ policies: { ...JIM_POLICIES, get_usage: 'ask' } })
    // Any mcp Jim's PUT carries must be Jim's own stored value (empty).
    const jimMcp = (body.config.mcp ?? { servers: [] }) as { servers: unknown[] }
    expect(jimMcp).toEqual({ servers: [] })

    // Read-back after the whole flow: only B's own change landed.
    expect(stored.jim.config).toEqual({ builtin: { policies: { ...JIM_POLICIES, get_usage: 'ask' } }, mcp: { servers: [] } })
    expect(JSON.stringify(stored.jim.config)).not.toContain('notes-helper')
    const storedInterleaved = JSON.stringify(stored.jim.config)
    const bodyInterleaved = JSON.stringify(body)

    // CA addition (Team B lead 20:08Z, on the CA F2 addition): byte-identity
    // against B's OWN EDIT ALONE. The pins above compare against spec-derived
    // fixtures; this pin compares the two EXECUTIONS: rerun only Jim's edit
    // in a fresh editor session — fresh store, fresh query client, direct
    // mount on Jim, no Mia save first — and require Jim's PUT body and his
    // stored rules to be byte-identical (same serialized string, not merely
    // a deep-equal object) to the interleaved run.
    unmount()
    vi.mocked(api.updateAgentTools).mockClear()
    seedStore()
    const qcAlone = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } })
    const alone = render(
      <QueryClientProvider client={qcAlone}>
        <AgentProfile agentId="jim" />
      </QueryClientProvider>,
    )
    await openToolsTab('Jim')
    fireEvent.click((await screen.findByTestId('category-pill-platform')).closest('button')!)
    const jimRowAlone = await screen.findByTestId('tool-row-get_usage')
    const askAlone = within(jimRowAlone).getByRole('button', { name: 'Ask' })
    await waitFor(() => expect(askAlone).toBeEnabled())
    fireEvent.click(askAlone)
    await waitFor(() => expect(api.updateAgentTools).toHaveBeenCalledWith('jim', expect.anything(), ''), { timeout: 4000 })
    const aloneCalls = vi.mocked(api.updateAgentTools).mock.calls.filter(([id]) => id === 'jim')
    expect(aloneCalls).toHaveLength(1)
    const aloneBody = aloneCalls[0][1] as { config: Record<string, unknown> }
    const bodyAlone = JSON.stringify(aloneBody)
    const storedAlone = JSON.stringify(stored.jim.config)
    alone.unmount()

    // Baseline control (the check can see a leak): the alone run itself must
    // carry no skill key from A — otherwise byte-identity could pass with
    // both runs leaking the same way.
    expect(aloneBody.config).not.toHaveProperty('skills')
    expect(bodyAlone).not.toContain('notes-helper')

    expect(
      bodyInterleaved,
      'CA addition 20:08Z: agent B’s saved request body must be byte-identical to B’s own edit alone',
    ).toBe(bodyAlone)
    expect(
      storedInterleaved,
      'CA addition 20:08Z: agent B’s stored rules must be byte-identical to B’s own edit alone',
    ).toBe(storedAlone)
  })
})
