// #2305 specification: the God Mode line on the agent page. Expected words
// and states come from the specification, not from the implementation.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AppState, RegistryTool, AgentToolsCfg } from '@/lib/api'
import type { AgentSkillEntry } from '@/lib/api/generated/openapi-types'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchProviders: vi.fn(),
  fetchSkills: vi.fn(),
  fetchGodMode: vi.fn(),
  fetchAgents: vi.fn(),
  fetchMcpServers: vi.fn(),
  fetchAppState: vi.fn(),
  fetchSkillMarketplaceStatus: vi.fn(),
  searchSkills: vi.fn(),
  addMcpServer: vi.fn(),
  updateMcpServer: vi.fn(),
  deleteMcpServer: vi.fn(),
  testMcpServer: vi.fn(),
  isApiError: vi.fn(() => false),
}))

vi.mock('@/components/ui/AutoSaveIndicator', () => ({
  AutoSaveIndicator: () => null,
}))

vi.mock('./MCPServerPicker', () => ({
  MCPServerPicker: () => null,
}))

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})

import * as api from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'
import { ToolsAndPermissions } from './ToolsAndPermissions'
import { SkillsToolsPage } from '@/components/skills/SkillsToolsPage'

const permissions = useSkillPermissionNetwork(() => ({
  policies: {}, skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))

const GOD_MODE_NOTE =
  "God Mode runs everything without asking, except: send_email. A Deny on the agent still counts. Other choices are saved and count again when it's off."

const SEND_EMAIL: RegistryTool = {
  name: 'send_email',
  scope: 'general',
  category: 'communication',
  description: 'Send an email.',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
  asks_in_god_mode: true,
}

const SEND_MESSAGE: RegistryTool = {
  ...SEND_EMAIL,
  name: 'send_message',
  description: 'Send a chat message.',
  asks_in_god_mode: false,
}

const cfg = (policies: Record<string, 'allow' | 'ask' | 'deny'>): AgentToolsCfg => ({
  builtin: { policies },
})

const PDF_SKILL: AgentSkillEntry = {
  key: 'pdf',
  name: 'pdf',
  display_name: 'PDF',
  granted: true,
  project_workspace: null,
  configured_policy: null,
  global_policy: 'ask',
  effective_policy: 'ask',
  unverified: false,
}

const revision = '0'.repeat(64)

const APP_STATE: AppState = {
  onboarding_complete: true,
  dev_mode_bypass: false,
  identity: { mode: 'local', edition: 'core', signed_in: false },
}

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } },
  })
}

function wrapperFor(client: QueryClient) {
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
}

function renderAgent(client: QueryClient, agentType: 'Main' | 'subagent_3p' = 'Main') {
  return render(
    <ToolsAndPermissions
      agentId="agent-mia"
      agentType={agentType}
      tools={cfg({ send_email: 'allow' })}
      onChange={() => {}}
    />,
    { wrapper: wrapperFor(client) },
  )
}

function pressedPolicy(row: HTMLElement): string | null {
  for (const name of ['allow', 'ask', 'deny']) {
    const badge = within(row).getByRole('button', { name: new RegExp(`^${name}$`, 'i') })
    if (badge.getAttribute('aria-pressed') === 'true') return name
  }
  return null
}

async function openSection(nameMarker: RegExp) {
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: nameMarker }))
}

function queryStatus(client: QueryClient) {
  return client.getQueryState(['god-mode'])?.status
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([SEND_EMAIL, SEND_MESSAGE])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([SEND_EMAIL, SEND_MESSAGE])
  vi.mocked(api.fetchAgentTools).mockResolvedValue({
    revision,
    override_names: [],
    config: cfg({ send_email: 'allow' }),
    tools: [],
    skill_entries: [],
  })
  vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchAgents).mockResolvedValue([])
  vi.mocked(api.fetchMcpServers).mockResolvedValue([])
  vi.mocked(api.fetchAppState).mockResolvedValue(APP_STATE)
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({} as never)
  vi.mocked(api.searchSkills).mockResolvedValue([])
  vi.mocked(api.fetchGodMode).mockResolvedValue({
    enabled: true, persisted: true, available: true, supported: true,
  })
})

describe('#2305 God Mode line', () => {
  it('shows the exact God Mode text only while God Mode is in force', async () => {
    const client = makeQueryClient()
    const { unmount } = renderAgent(client)
    const note = await screen.findByTestId('agent-god-mode-note')
    expect(note.textContent).toBe(GOD_MODE_NOTE)
    expect(note).toBeVisible()
    unmount()

    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: false, available: true, supported: true,
    })
    const offClient = makeQueryClient()
    renderAgent(offClient)
    await waitFor(() => expect(queryStatus(offClient)).toBe('success'))
    expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument()
    expect(screen.queryByText(GOD_MODE_NOTE)).not.toBeInTheDocument()
  })

  it('places the God Mode line before the first choice in the page order', async () => {
    const client = makeQueryClient()
    renderAgent(client)
    const note = await screen.findByTestId('agent-god-mode-note')
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_email')
    const firstChoice = within(row).getByRole('button', { name: /^allow$/i })
    expect(note.compareDocumentPosition(firstChoice) & Node.DOCUMENT_POSITION_FOLLOWING)
      .toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('locks no choice under the God Mode line', async () => {
    const client = makeQueryClient()
    renderAgent(client)
    const note = await screen.findByTestId('agent-god-mode-note')
    expect(note).toBeVisible()
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_email')
    for (const name of ['allow', 'ask', 'deny']) {
      const button = within(row).getByRole('button', { name: new RegExp(`^${name}$`, 'i') })
      expect(
        button.hasAttribute('disabled'),
        `tool-row-send_email ${name} button must not be locked under the God Mode line`,
      ).toBe(false)
      expect(button).toBeEnabled()
      expect(button).not.toHaveAttribute('aria-disabled', 'true')
    }
  })

  it('shows no God Mode line when God Mode is off but allowed', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: false, available: true, supported: true,
    })
    const client = makeQueryClient()
    renderAgent(client)
    await waitFor(() => expect(queryStatus(client)).toBe('success'))
    expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument()
    expect(screen.queryByText(GOD_MODE_NOTE)).not.toBeInTheDocument()
  })

  it('shows no God Mode line while waiting for a restart', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: true, available: true, supported: true,
    })
    const client = makeQueryClient()
    renderAgent(client)
    await waitFor(() => expect(queryStatus(client)).toBe('success'))
    expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument()
    expect(screen.queryByText(GOD_MODE_NOTE)).not.toBeInTheDocument()
  })

})

describe('#2305 God Mode line on state changes', () => {
  it('shows no God Mode line while the state is still loading', async () => {
    let resolveGodMode!: (value: { enabled: boolean; persisted: boolean; available: boolean; supported: boolean }) => void
    const pending = new Promise<{ enabled: boolean; persisted: boolean; available: boolean; supported: boolean }>((resolve) => {
      resolveGodMode = resolve
    })
    vi.mocked(api.fetchGodMode).mockReturnValue(pending)
    const client = makeQueryClient()
    try {
      renderAgent(client)
      await screen.findByTestId('tool-policy-editor')
      expect(queryStatus(client)).toBe('pending')
      expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument()
      expect(screen.queryByText(GOD_MODE_NOTE)).not.toBeInTheDocument()
    } finally {
      resolveGodMode({ enabled: false, persisted: false, available: true, supported: true })
    }
  })

  it('removes the God Mode line and shows stored choices again after a failed refresh of an earlier on', async () => {
    permissions().stored.policies = { send_message: 'ask' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_message: 'allow' }),
      tools: [],
      skill_entries: [],
    })
    vi.mocked(api.fetchGodMode)
      .mockResolvedValueOnce({ enabled: true, persisted: true, available: true, supported: true })
      .mockRejectedValueOnce(new Error('god mode read failed'))
    const client = makeQueryClient()
    renderAgent(client)
    await screen.findByTestId('agent-god-mode-note')
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_message')
    expect(pressedPolicy(row)).toBe('allow')

    await client.invalidateQueries({ queryKey: ['god-mode'] })
    await waitFor(() => expect(api.fetchGodMode).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument())
    await waitFor(() => expect(pressedPolicy(row)).toBe('ask'))
  })

  it('shows no God Mode line for an agent on an external program', async () => {
    const client = makeQueryClient()
    renderAgent(client, 'subagent_3p')
    await screen.findByTestId('external-cli-tools-notice')
    await waitFor(() => expect(queryStatus(client)).toBe('success'))
    expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument()
    expect(screen.queryByText(GOD_MODE_NOTE)).not.toBeInTheDocument()
  })

  it('shows and hides the God Mode line without a reload when the God Mode state is refreshed', async () => {
    const client = makeQueryClient()
    renderAgent(client)
    expect(await screen.findByTestId('agent-god-mode-note')).toBeVisible()

    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: true, available: true, supported: true,
    })
    await client.invalidateQueries({ queryKey: ['god-mode'] })
    await waitFor(() => expect(screen.queryByTestId('agent-god-mode-note')).not.toBeInTheDocument())

    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: true, persisted: true, available: true, supported: true,
    })
    await client.invalidateQueries({ queryKey: ['god-mode'] })
    await waitFor(() => expect(screen.getByTestId('agent-god-mode-note')).toBeVisible())
  })

  it('does not show the God Mode line on Skills & Tools', async () => {
    const client = makeQueryClient()
    client.setQueryData(['god-mode'], { enabled: true, persisted: true, available: true, supported: true })
    render(<SkillsToolsPage />, { wrapper: wrapperFor(client) })
    await screen.findByRole('heading', { name: 'Skills & Tools' })
    await screen.findByRole('tab', { name: /^Skills/ })
    const line = screen.queryByTestId('agent-god-mode-note')
    expect(
      line,
      'Skills & Tools page must not show the agent-god-mode-note line',
    ).toBeNull()
    const text = screen.queryByText(GOD_MODE_NOTE)
    expect(
      text,
      'Skills & Tools page must not show the God Mode line text',
    ).toBeNull()
  })

})

describe('#2305 God Mode per-agent skill permissions', () => {
  it('shows the agent own Ask skill as Allow under God Mode', async () => {
    permissions().stored.skill_policies = { pdf: 'ask' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: {
        builtin: { policies: { send_email: 'allow' } },
        skills: { policies: { pdf: 'ask' } },
      },
      tools: [],
      skill_entries: [{
        ...PDF_SKILL,
        configured_policy: 'ask',
        global_policy: 'allow',
        effective_policy: 'allow',
      }],
    })
    const client = makeQueryClient()
    renderAgent(client)
    const row = await screen.findByTestId('agent-skill-row-pdf')
    expect(
      pressedPolicy(row),
      'agent-skill-row-pdf must show the agent own Ask as Allow under God Mode',
    ).toBe('allow')
  })

  it('keeps the agent own Deny skill as Deny under God Mode', async () => {
    permissions().stored.skill_policies = { pdf: 'deny' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: {
        builtin: { policies: { send_email: 'allow' } },
        skills: { policies: { pdf: 'deny' } },
      },
      tools: [],
      skill_entries: [{
        ...PDF_SKILL,
        configured_policy: 'deny',
        global_policy: 'allow',
        effective_policy: 'deny',
      }],
    })
    const client = makeQueryClient()
    renderAgent(client)
    const row = await screen.findByTestId('agent-skill-row-pdf')
    expect(
      pressedPolicy(row),
      'agent-skill-row-pdf must keep the agent own Deny as Deny under God Mode',
    ).toBe('deny')
  })

})

describe('#2305 God Mode global permissions', () => {
  it('shows a tool row as Allow when God Mode is on and a global Deny has no own setting', async () => {
    permissions().stored.policies = { send_message: 'deny' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_message: 'deny' }),
      tools: [],
      skill_entries: [],
    })
    const client = makeQueryClient()
    renderAgent(client)
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_message')
    expect(
      pressedPolicy(row),
      'tool-row-send_message must show Allow under God Mode when a global Deny has no own setting',
    ).toBe('allow')
  })

  it('shows a skill row as Allow when God Mode is on and a global Deny has no own setting', async () => {
    permissions().stored.skill_policies = { pdf: 'deny' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_email: 'allow' }),
      tools: [],
      skill_entries: [{
        ...PDF_SKILL,
        configured_policy: null,
        global_policy: 'deny',
        effective_policy: 'allow',
      }],
    })
    const client = makeQueryClient()
    renderAgent(client)
    const row = await screen.findByTestId('agent-skill-row-pdf')
    expect(
      pressedPolicy(row),
      'agent-skill-row-pdf must show Allow under God Mode when a global Deny has no own setting',
    ).toBe('allow')
  })

  it('shows a tool row as Deny when God Mode is off and a global Deny has no own setting', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: false, available: true, supported: true,
    })
    permissions().stored.policies = { send_message: 'deny' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_message: 'deny' }),
      tools: [],
      skill_entries: [],
    })
    const client = makeQueryClient()
    renderAgent(client)
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_message')
    expect(
      pressedPolicy(row),
      'tool-row-send_message must show Deny when God Mode is off and a global Deny has no own setting',
    ).toBe('deny')
  })

  it('shows a skill row as Deny when God Mode is off and a global Deny has no own setting', async () => {
    vi.mocked(api.fetchGodMode).mockResolvedValue({
      enabled: false, persisted: false, available: true, supported: true,
    })
    permissions().stored.skill_policies = { pdf: 'deny' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_email: 'allow' }),
      tools: [],
      skill_entries: [{
        ...PDF_SKILL,
        configured_policy: null,
        global_policy: 'deny',
        effective_policy: 'deny',
      }],
    })
    const client = makeQueryClient()
    renderAgent(client)
    const row = await screen.findByTestId('agent-skill-row-pdf')
    expect(
      pressedPolicy(row),
      'agent-skill-row-pdf must show Deny when God Mode is off and a global Deny has no own setting',
    ).toBe('deny')
  })
})

describe('#2305 God Mode listed tools', () => {
  it('shows a listed tool row its stored setting under God Mode', async () => {
    permissions().stored.policies = { send_email: 'ask' }
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision,
      override_names: [],
      config: cfg({ send_email: 'ask' }),
      tools: [],
      skill_entries: [],
    })
    const client = makeQueryClient()
    renderAgent(client)
    await screen.findByTestId('category-pill-communication')
    await openSection(/communication/i)
    const row = await screen.findByTestId('tool-row-send_email')
    expect(
      pressedPolicy(row),
      'tool-row-send_email is on the God Mode list and must show its stored Ask',
    ).toBe('ask')
  })
})
