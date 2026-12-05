import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen, waitFor, act, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createElement, type ComponentType } from 'react'
import type { ToolsAndPermissionsSlotProps } from '@/lib/editionSlots'

const mockRunGated = vi.fn(async (fn: (token: string) => unknown) => fn(''))

// slot.mode picks what the Tools & Permissions slot is in each test:
// "real" is this repository's slot (no edition modules), "none" mounts
// nothing in its place (the screen as it was before the slot), "marker"
// mounts a stand-in that records the props it receives, and "throwing" is
// the real slot with one edition component that throws.
const slot = vi.hoisted(() => ({
  mode: 'real' as 'real' | 'none' | 'marker' | 'throwing',
  received: undefined as ToolsAndPermissionsSlotProps | undefined,
  throws: 0,
}))

vi.mock('@/lib/editionSlots', async (importOriginal) => {
  const real = await importOriginal<typeof import('@/lib/editionSlots')>()
  const throwing = real.createEditionSlots({
    '/src/editions/throws/slots.tsx': {
      toolsAndPermissions: () => {
        slot.throws += 1
        throw new Error('edition component failed')
      },
    },
  })
  const ToolsAndPermissionsSlot: ComponentType<ToolsAndPermissionsSlotProps> = (props) => {
    if (slot.mode === 'none') return null
    if (slot.mode === 'marker') {
      slot.received = props
      return <p data-testid="edition-slot-marker">slot</p>
    }
    if (slot.mode === 'throwing') return createElement(throwing.ToolsAndPermissionsSlot, props)
    return createElement(real.ToolsAndPermissionsSlot, props)
  }
  return { ...real, ToolsAndPermissionsSlot }
})

// The real module, with its network calls replaced. The global tool policies
// come from fetchGlobalToolPolicies in older hosts and from
// fetchPermissionSettings and fetchGodMode in newer ones; both are answered,
// so this file runs against either.
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchGlobalToolPolicies: vi.fn().mockResolvedValue({ policies: { read_file: 'allow' } }),
  fetchGodMode: vi.fn().mockResolvedValue({ enabled: false, persisted: false, available: true, supported: true }),
  reAuth: vi.fn(),
  isApiError: vi.fn(() => false),
}))

vi.mock('@/components/settings/useReAuthGate', () => ({
  useReAuthGate: () => ({ runGated: mockRunGated, dialog: null, open: false }),
  isReAuthCancelled: vi.fn(() => false),
}))

vi.mock('@/components/ui/AutoSaveIndicator', () => ({
  AutoSaveIndicator: () => null,
}))

vi.mock('@/store/ui', () => ({
  useUiStore: (selector: (s: { addToast: () => void }) => unknown) => selector({ addToast: vi.fn() }),
}))

import * as api from '@/lib/api'
import type { AgentToolsCfg, McpServer, RegistryTool } from '@/lib/api'
import { ToolsAndPermissions } from './ToolsAndPermissions'

// Fixtures are typed by assertion so this file typechecks against older and
// newer API types alike; newer types add the visibility and skill_entries fields.
const READ_FILE = {
  name: 'read_file',
  scope: 'general',
  category: 'filesystem',
  description: 'Read file contents',
  source: 'builtin',
  visibility: 'full',
  visibility_locked: false,
  permission_fixed: false,
} as RegistryTool
const REVISION = '3'.repeat(64)
const SERVER: McpServer = { id: 'docs', name: 'Docs', enabled: true } as McpServer

function toolsResponse(config: AgentToolsCfg, overrideNames: string[]) {
  return { revision: REVISION, override_names: overrideNames, config, tools: [], skill_entries: [] } as Awaited<
    ReturnType<typeof api.fetchAgentTools>
  >
}

function renderTools() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <ToolsAndPermissions
        agentId="mia"
        agentType="core"
        isEditable
        isMcpEditable
        tools={{ builtin: { policies: {} } } as AgentToolsCfg}
        onChange={() => {}}
      />
    </QueryClientProvider>,
  )
}

async function hydratedSection() {
  const section = await screen.findByTestId('mcp-assignment-section')
  await waitFor(() => expect(screen.getByLabelText('Assign Docs')).toBeEnabled())
  return section
}

beforeEach(() => {
  vi.clearAllMocks()
  slot.mode = 'real'
  slot.received = undefined
  slot.throws = 0
  mockRunGated.mockImplementation(async (fn: (token: string) => unknown) => fn(''))
  vi.mocked(api.fetchRegistryTools).mockResolvedValue([READ_FILE])
  vi.mocked(api.fetchAgentTools).mockResolvedValue(toolsResponse({ builtin: { policies: {} }, mcp: { servers: [] } }, []))
  vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([SERVER])
  vi.mocked(api.updateAgentTools).mockImplementation(async (_id, cfg) =>
    toolsResponse(cfg.config ?? { builtin: { policies: {} } }, cfg.override_names),
  )
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ToolsAndPermissions — edition mount slot', () => {
  it('renders the connectors section exactly as before when no edition module is present', async () => {
    slot.mode = 'none'
    const before = renderTools()
    const withoutSlot = (await hydratedSection()).innerHTML
    before.unmount()

    slot.mode = 'real'
    renderTools()
    const withSlot = (await hydratedSection()).innerHTML
    expect(withSlot).toBe(withoutSlot)
  })

  it('mounts the slot in the connectors section, after the server picker, with the picker inputs', async () => {
    slot.mode = 'marker'
    renderTools()
    const section = await hydratedSection()
    const marker = within(section).getByTestId('edition-slot-marker')
    const picker = within(section).getByLabelText('Assign Docs')
    expect(picker.compareDocumentPosition(marker) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    await waitFor(() => expect(slot.received?.disabled).toBe(false))
    expect(slot.received?.agentId).toBe('mia')
    expect(slot.received?.mcpConfig).toEqual({ servers: [] })
  })

  it('passes disabled until the agent\'s tools have loaded', async () => {
    slot.mode = 'marker'
    vi.mocked(api.fetchAgentTools).mockReturnValue(new Promise(() => {}))
    renderTools()
    await screen.findByTestId('edition-slot-marker')
    expect(slot.received?.disabled).toBe(true)
  })

  it('saves an MCP binding changed through the slot as the picker would', async () => {
    slot.mode = 'marker'
    renderTools()
    await hydratedSection()
    await waitFor(() => expect(slot.received?.disabled).toBe(false))
    act(() => {
      slot.received?.onMcpChange({ servers: [{ id: 'docs' }] })
    })
    await waitFor(() => {
      expect(api.updateAgentTools).toHaveBeenCalledWith(
        'mia',
        expect.objectContaining({ config: expect.objectContaining({ mcp: { servers: [{ id: 'docs' }] } }) }),
        '',
      )
    })
  })

  it('keeps the connectors section rendered when an edition component throws', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    slot.mode = 'throwing'
    renderTools()
    const section = await hydratedSection()
    expect(within(section).getByLabelText('Assign Docs')).toBeInTheDocument()
    expect(slot.throws).toBeGreaterThan(0)
  })

  it('is not mounted without an agent', async () => {
    slot.mode = 'marker'
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <ToolsAndPermissions
          agentId={null}
          agentType="core"
          isEditable
          isMcpEditable
          tools={{ builtin: { policies: {} } } as AgentToolsCfg}
          onChange={() => {}}
        />
      </QueryClientProvider>,
    )
    expect(await screen.findByTestId('mcp-assignment-section')).toBeInTheDocument()
    expect(screen.queryByTestId('edition-slot-marker')).toBeNull()
    expect(slot.received).toBeUndefined()
  })

  it('is not mounted when the agent has no connectors section', async () => {
    slot.mode = 'marker'
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 0 }, mutations: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <ToolsAndPermissions
          agentId="mia"
          agentType="core"
          isEditable
          tools={{ builtin: { policies: {} } } as AgentToolsCfg}
          onChange={() => {}}
        />
      </QueryClientProvider>,
    )
    await waitFor(() => expect(api.fetchAgentTools).toHaveBeenCalled())
    expect(screen.queryByTestId('mcp-assignment-section')).toBeNull()
    expect(screen.queryByTestId('edition-slot-marker')).toBeNull()
    expect(slot.received).toBeUndefined()
  })
})
