/**
 * AgentTools.test.tsx
 *
 * Tests for:
 *   - B-2 (#332 / US-D5): locked agent renders read-only editor, no write fires
 *   - US-1 (#357): system.* tools (category==='system') appear in the flat
 *     category grid, with no separate system disclosure
 *
 * These tests use ToolsAndPermissions with mocked API. (The D1 CreateAgentModal
 * preset test was removed with the modal — omnipus-system-agent FR-108 retires
 * the manual create form; WU-11.)
 */

import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { RegistryTool, AgentToolsCfg } from '@/lib/api'

// ── Mocks ──────────────────────────────────────────────────────────────────────

// The agent-tools edge of the API module is doubled. The global value is not:
// the real client reads it from GET /security/permissions through the fetch
// double below (C-22 row 6 retires GET /security/tool-policies, this tab's
// last reader).
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchGodMode: vi.fn(),
  fetchProviders: vi.fn(),
  fetchSkills: vi.fn().mockResolvedValue([]),
  createAgent: vi.fn(),
  isApiError: vi.fn(() => false),
}))

vi.mock('@/hooks/useAutoSave', () => ({
  useAutoSave: vi.fn(() => ({ status: 'idle', error: undefined, lastSavedAt: undefined, saveNow: vi.fn() })),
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

vi.mock('@/store/ui', () => ({
  // WU-11 (omnipus-system-agent FR-108): the create-modal store keys are
  // gone with the manual create form — the mock carries only the toast edge
  // ToolsAndPermissions reads.
  useUiStore: () => ({
    addToast: vi.fn(),
  }),
}))

import * as api from '@/lib/api'
import { ToolsAndPermissions } from './ToolsAndPermissions'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

// The empty global value this file's earlier global-policies double returned.
// Only the fetch edge is doubled.
useSkillPermissionNetwork(() => ({
  policies: {},
  skill_policies: {}, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))

// ── Fixtures ───────────────────────────────────────────────────────────────────

const SYSTEM_TOOL: RegistryTool = {
  name: 'system.config.set',
  scope: 'core',         // scope is 'core', NOT 'system' — B-1: must filter by category
  category: 'system',   // category==='system' → goes in Advanced disclosure
  description: 'Set system config',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}

const FILESYSTEM_TOOL: RegistryTool = {
  name: 'read_file',
  scope: 'general',
  category: 'filesystem',
  description: 'Read file contents',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}

const MCP_TOOL: RegistryTool = {
  name: 'mcp_github_search',
  scope: 'general',
  category: 'web' as string,
  description: 'Search GitHub via MCP',
  source: 'mcp',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
}

const DEFAULT_TOOLS_CFG: AgentToolsCfg = {
  builtin: { policies: { 'system.config.set': 'allow', read_file: 'allow', mcp_github_search: 'allow' } },
}

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: 0 },
      mutations: { retry: false },
    },
  })
}

function wrapper({ children }: { children: React.ReactNode }) {
  return (
    <QueryClientProvider client={makeQueryClient()}>
      {children}
    </QueryClientProvider>
  )
}

// ── Setup ──────────────────────────────────────────────────────────────────────

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([SYSTEM_TOOL, FILESYSTEM_TOOL, MCP_TOOL])
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([SYSTEM_TOOL, FILESYSTEM_TOOL, MCP_TOOL])
  vi.mocked(api.fetchAgentTools).mockResolvedValue({
    revision: '0'.repeat(64),
    override_names: [],
    config: DEFAULT_TOOLS_CFG,
    tools: [],
    skill_entries: [],
  })
  vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([])
  vi.mocked(api.fetchGodMode).mockResolvedValue({ enabled: false, persisted: false, available: true, supported: true })
  vi.mocked(api.fetchProviders).mockResolvedValue([])
})

// ── US-1 / AC5 / FR-103: system.* tools appear in the flat category grid ──────
// (The old system-disclosure-wrapper §3 is removed per Issue #357.)

describe('US-1: system.* tools appear in the flat category grid, not a separate disclosure (#357)', () => {
  it('renders system.* tool inside the category grid (no separate system-disclosure-wrapper)', async () => {
    render(
      <ToolsAndPermissions
        agentId="agent-1"
        agentType="Main"
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      // The system-disclosure-wrapper must NOT be present (removed in #357).
      expect(document.querySelector('[data-testid="system-disclosure-wrapper"]')).not.toBeInTheDocument()
      // The category grid must be present with the system category pill.
      expect(document.querySelector('[data-testid="category-grid"]')).toBeInTheDocument()
      expect(document.querySelector('[data-testid="category-pill-system"]')).toBeInTheDocument()
    })
  })

  it('a payload with both system.* and regular tools: both appear in the category grid', async () => {
    vi.mocked(api.fetchRegistryTools).mockResolvedValue([
      SYSTEM_TOOL,
      FILESYSTEM_TOOL,
      { name: 'system.exec.run', scope: 'core', category: 'system', description: 'Run exec', source: 'builtin' as const, visibility: 'full', visibility_locked: false, permission_fixed: false },
    ])
    vi.mocked(api.fetchAgentTools).mockResolvedValue({ revision: '0'.repeat(64), override_names: [], config: DEFAULT_TOOLS_CFG, tools: [], skill_entries: [] })

    render(
      <ToolsAndPermissions
        agentId="agent-1"
        agentType="Main"
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      // No separate system disclosure (removed in #357).
      expect(document.querySelector('[data-testid="system-disclosure-wrapper"]')).not.toBeInTheDocument()
      // The category grid must include both the system category and the filesystem category.
      const categoryGrid = document.querySelector('[data-testid="category-grid"]')
      expect(categoryGrid).toBeInTheDocument()
      expect(document.querySelector('[data-testid="category-pill-system"]')).toBeInTheDocument()
      expect(document.querySelector('[data-testid="category-pill-filesystem"]')).toBeInTheDocument()
    })
  })

  it('MCP tool with unset category goes to the MCP section, not the category grid', async () => {
    // An MCP tool with no category must go to the MCP section.
    const mcpToolNoCategory: RegistryTool = {
      name: 'mcp_server_action',
      scope: 'general',
      category: undefined as unknown as string, // unset category — real-world edge case
      description: 'Some MCP action',
      source: 'mcp',
      visibility: 'full',
      visibility_locked: false,
      permission_fixed: false,
    }
    vi.mocked(api.fetchRegistryTools).mockResolvedValue([mcpToolNoCategory])

    render(
      <ToolsAndPermissions
        agentId="agent-1"
        agentType="Main"
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      // No system-disclosure-wrapper (removed in #357).
      expect(document.querySelector('[data-testid="system-disclosure-wrapper"]')).not.toBeInTheDocument()
      // MCP tools section should be present.
      expect(document.querySelector('[data-testid="mcp-tools-section"]')).toBeInTheDocument()
    })
  })
})

// ── B-2 (#332 / US-D5): locked agent → read-only, no write ────────────────────

describe('B-2: locked agent renders read-only, no write fires (#332)', () => {
  it('shows read-only notice when isLocked=true', async () => {
    render(
      <ToolsAndPermissions
        agentId="mia"
        agentType="core"
        isLocked={true}
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      expect(screen.getByTestId('locked-agent-readonly-notice')).toBeInTheDocument()
    })
  })

  it('does NOT show read-only notice when isLocked=false', async () => {
    render(
      <ToolsAndPermissions
        agentId="agent-1"
        agentType="Main"
        isLocked={false}
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      expect(screen.queryByTestId('locked-agent-readonly-notice')).not.toBeInTheDocument()
    })
  })

  it('saves are blocked for locked agents — no updateAgentTools on open (replaces old autoSave disabled:true test)', async () => {
    // ToolsAndPermissions no longer uses useAutoSave — it uses a re-auth-gated
    // useMutation instead. The equivalent guard is: for a locked agent,
    // handleEditorChange early-returns (isLocked check) so updateAgentTools
    // is NEVER called regardless of how the editor state changes.
    render(
      <ToolsAndPermissions
        agentId="mia"
        agentType="core"
        isLocked={true}
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    await waitFor(() => {
      expect(document.querySelector('[data-testid="tool-policy-editor"]')).toBeInTheDocument()
    })

    // No save on open — locked agents never trigger updateAgentTools
    expect(api.updateAgentTools).not.toHaveBeenCalled()
  })

  it('does NOT call updateAgentTools for a locked agent', async () => {
    render(
      <ToolsAndPermissions
        agentId="mia"
        agentType="core"
        isLocked={true}
        tools={DEFAULT_TOOLS_CFG}
        onChange={() => {}}
      />,
      { wrapper },
    )

    // Wait for render to settle
    await waitFor(() => {
      expect(document.querySelector('[data-testid="tool-policy-editor"]')).toBeInTheDocument()
    })

    // No update should have been called
    expect(api.updateAgentTools).not.toHaveBeenCalled()
  })
})

// D1 (#334, closed): a Tools editor test for the wizard's deferred Advanced
// step belongs with that feature when it lands (see CreateAgentWizard.tsx
// header) — placeholder .skip stubs were removed deliberately (they only added
// skip-noise to every run). The role presets this note once named are retired
// (US-3 AS1, T-Q6 A); no preset test is to be written.
