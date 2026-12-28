// SkillsToolsPage.startingLine.test.tsx — the #2338 page line through the
// imported page, with the network edge doubled (the style of
// SkillsToolsPage.external.test.tsx). Every expected value comes from
// spec.md (#2338) and the generated contract, never from the implementation:
//   1. While the request for a service Omnipus starts itself (it has a command,
//      no url) runs, the page shows for this service: "Starting. The first
//      download can take up to 2 minutes."
//   2. For a service with a url the line does not appear (its limit stays 10 s).
//   3. The line is visible with the group open and with the group closed.
//   4. It is read out once by a screen reader (role "status") and goes as soon
//      as the answer is there: success, failure, and a request that fails.
//   5. Only the service that is being tested shows it. data-testid:
//      service-starting-<server id>.
//
// Every case holds the Test request open (the promise is not answered until the
// test releases it), sees the line while it is held, then releases the answer
// and sees the line gone.
//
// tests-2 additions (independent check gaps):
//   - two services tested at the same time: both lines, each answer clears only
//     its own line and the other Test button stays locked;
//   - Retry on a service that cannot connect (group open);
//   - the per-service role="status" element exists empty before the click and
//     is the same node carrying the sentence while the request runs.
// The "url AND command" row is left out: contracts/components/schemas/
// McpServerCreate.yaml says exactly one of command or url must be supplied
// (command must be omitted for sse/http, url must be omitted for stdio), so the
// generated contract does not allow such a service.
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AppState, McpServer, RegistryTool } from '@/lib/api'
import type { ComponentType } from 'react'

const pageModules = import.meta.glob<Record<string, unknown>>(['/src/components/skills/SkillsToolsPage.tsx'])
async function requireSkillsToolsPage(): Promise<ComponentType> {
  expect(
    Object.keys(pageModules),
    'BLOCKED: SkillsToolsPage is not implemented — required by #2338 page line',
  ).toContain('/src/components/skills/SkillsToolsPage.tsx')
  const mod = (await pageModules['/src/components/skills/SkillsToolsPage.tsx']()) as Record<string, unknown>
  expect(typeof mod.SkillsToolsPage, 'BLOCKED: SkillsToolsPage public export').toBe('function')
  return mod.SkillsToolsPage as ComponentType
}

let SkillsToolsPage: ComponentType
beforeEach(async () => {
  SkillsToolsPage = await requireSkillsToolsPage()
})

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSkills: vi.fn(),
    fetchRegistryTools: vi.fn(),
    fetchBuiltinTools: vi.fn(),
    fetchProviders: vi.fn(),
    fetchSkillMarketplaceStatus: vi.fn(),
    searchSkills: vi.fn(),
    fetchAppState: vi.fn(),
    fetchMcpServers: vi.fn(),
    addMcpServer: vi.fn(),
    updateMcpServer: vi.fn(),
    deleteMcpServer: vi.fn(),
    testMcpServer: vi.fn(),
  }
})
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => vi.fn(), useParams: () => ({}) }
})

import * as api from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'

const permissions = useSkillPermissionNetwork(() => ({
  policies: { send_email: 'ask' },
  skill_policies: {},
  visibility: { send_email: 'full' },
  skill_visibility: {},
  skill_trust: 'ask',
}))

// Spec point 1, exact sentence.
const STARTING = 'Starting. The first download can take up to 2 minutes.'

function makeTool(name: string, overrides: Partial<RegistryTool> = {}): RegistryTool {
  return {
    name,
    description: `${name} description`,
    scope: 'general',
    category: 'communication',
    source: 'builtin',
    visibility: 'full',
    visibility_locked: false,
    permission_fixed: false,
    ...overrides,
  }
}
function mcpTool(server: string, name: string): RegistryTool {
  return makeTool(`mcp_${server}_${name}`, { category: 'search', source: 'mcp', server_id: server })
}
// Spec point 1: "a service that Omnipus starts itself (it has a command, no url)".
function selfStartedService(id: string): McpServer {
  return {
    id, name: id, transport: 'stdio', status: 'connected', enabled: true,
    tool_count: 1, tools: ['ping'],
    command: 'uvx', args: ['mcp-server-time'],
  }
}
// Spec point 2: "a service with a url".
function urlService(id: string): McpServer {
  return {
    id, name: id, transport: 'http', status: 'connected', enabled: true,
    tool_count: 1, tools: ['ping'],
    url: 'https://mcp.example.com/mcp',
  }
}
// A self-started service that cannot connect: its group notice carries Retry.
function errorService(id: string): McpServer {
  return {
    id, name: id, transport: 'stdio', status: 'error', enabled: true,
    status_reason: `${id} cannot connect.`,
    tool_count: 0,
    command: 'uvx', args: ['mcp-server-time'],
  }
}

// What the connected services currently report, as the server would answer.
const world: { servers: McpServer[]; tools: RegistryTool[] } = { servers: [], tools: [] }
const APP_STATE: AppState = {
  onboarding_complete: true,
  dev_mode_bypass: false,
  identity: { mode: 'local', edition: 'core', signed_in: false },
}

function pageWrapper({ children }: { children: React.ReactNode }) {
  return (
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {children}
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.testMcpServer).mockReset()
  useUiStore.setState({ toasts: [] })
  world.servers = []
  world.tools = []
  permissions()
  vi.mocked(api.fetchSkills).mockResolvedValue([])
  vi.mocked(api.fetchRegistryTools).mockImplementation(async () => structuredClone(world.tools))
  vi.mocked(api.fetchBuiltinTools).mockResolvedValue([])
  vi.mocked(api.fetchProviders).mockResolvedValue([])
  vi.mocked(api.fetchSkillMarketplaceStatus).mockResolvedValue({} as never)
  vi.mocked(api.searchSkills).mockResolvedValue([])
  vi.mocked(api.fetchAppState).mockResolvedValue(APP_STATE)
  vi.mocked(api.fetchMcpServers).mockImplementation(async () => structuredClone(world.servers))
})

type TestAnswer = Awaited<ReturnType<typeof api.testMcpServer>>
function holdTest() {
  let resolve!: (value: TestAnswer) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<TestAnswer>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

async function openTab(name: RegExp) {
  await userEvent.setup().click(await screen.findByRole('tab', { name }))
}

async function openGroup(label: RegExp) {
  const trigger = await waitFor(
    () => {
      const found = screen.getAllByRole('button', { name: label }).find((button) => button.hasAttribute('aria-expanded'))
      expect(found, `the group disclosure named ${label} is present`).toBeDefined()
      return found as HTMLElement
    },
    { timeout: 3000 },
  )
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  await userEvent.setup().click(trigger)
  await waitFor(() => expect(trigger).toHaveAttribute('aria-expanded', 'true'))
}

// Renders the page on the External tools tab with the given services and opens
// `openId`'s group when one is named (the closed variant leaves every group shut).
async function showServices(servers: McpServer[], openId: string | null) {
  world.servers = servers
  world.tools = servers.flatMap((server) => (server.tools ?? []).map((name) => mcpTool(server.id, name)))
  render(<SkillsToolsPage />, { wrapper: pageWrapper })
  await openTab(/external tools/i)
  if (openId) await openGroup(new RegExp(`^${openId}\\b`, 'i'))
}

async function testButtonFor(serverId: string): Promise<HTMLElement> {
  const button = await screen.findByRole('button', { name: `Test ${serverId}` }, { timeout: 3000 })
  await waitFor(() => expect(button).toBeEnabled(), { timeout: 3000 })
  return button
}

function startingReadouts(): HTMLElement[] {
  return screen.getAllByRole('status').filter((node) => (node.textContent ?? '').includes(STARTING))
}

// Spec points 1, 4 and 5 while the Test request is held open.
async function expectStartingLine(serverId: string): Promise<HTMLElement> {
  const line = await screen.findByTestId(`service-starting-${serverId}`, {}, { timeout: 3000 })
  expect(line, `point 1: the starting line is shown for ${serverId}`).toBeVisible()
  expect(line.textContent?.trim(), 'point 1: the exact starting sentence').toBe(STARTING)
  const readouts = startingReadouts()
  expect(readouts, 'point 4: the sentence is read out once (role "status")').toHaveLength(1)
  expect(
    readouts[0] === line || readouts[0].contains(line) || line.contains(readouts[0]),
    'point 4: the role="status" read-out is the starting line itself',
  ).toBe(true)
  return line
}

const SUCCESS: TestAnswer = {
  success: true,
  message: 'connected successfully; 1 tool(s) available',
  tool_count: 1,
  tools: ['ping'],
}
const FAILURE: TestAnswer = {
  success: false,
  message: 'connection failed: the server did not start or did not answer',
}

describe.each(['closed', 'open'] as const)('SkillsToolsPage — #2338 starting line, group %s', (groupState) => {
  const openIdFor = (serverId: string) => (groupState === 'open' ? serverId : null)

  it('points 1, 3, 4 (success) and 5: seen while Test is held, gone when the answer is success', async () => {
    await showServices([selfStartedService('local-a')], openIdFor('local-a'))
    const button = await testButtonFor('local-a')
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(button)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-a'))
    expect(button, 'instrument: the Test request is in flight').toBeDisabled()

    await expectStartingLine('local-a')

    await act(async () => {
      held.resolve(SUCCESS)
      await held.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())
    expect(startingReadouts(), 'point 4: the line goes when the success answer arrives').toHaveLength(0)
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    expect(useUiStore.getState().toasts[0]).toMatchObject({ variant: 'success' })
  })

  it('points 1, 3, 4 (failure) and 5: seen while Test is held, gone when the answer is success false', async () => {
    await showServices([selfStartedService('local-a')], openIdFor('local-a'))
    const button = await testButtonFor('local-a')
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(button)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-a'))
    expect(button, 'instrument: the Test request is in flight').toBeDisabled()

    await expectStartingLine('local-a')

    await act(async () => {
      held.resolve(FAILURE)
      await held.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())
    expect(startingReadouts(), 'point 4: the line goes when the failure answer arrives').toHaveLength(0)
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    expect(useUiStore.getState().toasts[0]).toMatchObject({ variant: 'error' })
  })

  it('points 1, 3, 4 (failing request) and 5: seen while Test is held, gone when the request itself fails', async () => {
    await showServices([selfStartedService('local-a')], openIdFor('local-a'))
    const button = await testButtonFor('local-a')
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(button)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-a'))
    expect(button, 'instrument: the Test request is in flight').toBeDisabled()

    await expectStartingLine('local-a')

    await act(async () => {
      held.reject(new Error('network down'))
      await Promise.resolve()
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())
    expect(startingReadouts(), 'point 4: the line goes when the request rejects').toHaveLength(0)
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    expect(useUiStore.getState().toasts[0]).toMatchObject({ variant: 'error' })
  })

  it('point 5: only the service that is being tested shows the line', async () => {
    await showServices(
      [selfStartedService('local-a'), selfStartedService('local-b')],
      openIdFor('local-a'),
    )

    const first = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(first.promise)
    await userEvent.setup().click(await testButtonFor('local-a'))
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-a'))
    await expectStartingLine('local-a')
    expect(screen.queryByTestId('service-starting-local-b'), 'point 5: the untested service shows no line').toBeNull()
    expect(screen.getAllByTestId(/^service-starting-/), 'point 5: one starting line in the page').toHaveLength(1)
    await act(async () => {
      first.resolve(SUCCESS)
      await first.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())

    const second = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(second.promise)
    await userEvent.setup().click(await testButtonFor('local-b'))
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledTimes(2))
    expect(vi.mocked(api.testMcpServer).mock.calls[1]).toEqual(['local-b'])
    await expectStartingLine('local-b')
    expect(screen.queryByTestId('service-starting-local-a'), 'point 5: the other service shows no line').toBeNull()
    expect(screen.getAllByTestId(/^service-starting-/), 'point 5: one starting line in the page').toHaveLength(1)
    await act(async () => {
      second.resolve(SUCCESS)
      await second.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-b')).not.toBeInTheDocument())
  })

  it('point 2 counter-check: a service with a url shows no line while its request is held back', async () => {
    await showServices([urlService('remote-a')], openIdFor('remote-a'))
    const button = await testButtonFor('remote-a')
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(button)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('remote-a'))
    expect(button, 'instrument: the Test request is in flight').toBeDisabled()

    expect(screen.queryByTestId('service-starting-remote-a'), 'point 2: a url service shows no starting line').toBeNull()
    expect(startingReadouts(), 'point 2: no status is read out for the url service').toHaveLength(0)

    await act(async () => {
      held.resolve(SUCCESS)
      await held.promise
    })
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(1))
    expect(screen.queryByTestId('service-starting-remote-a')).toBeNull()
    expect(startingReadouts(), 'point 2: still no starting line after the answer').toHaveLength(0)
  })
})

describe('SkillsToolsPage — #2338 starting line, check-gap rows', () => {
  it('row 1: two services tested at the same time show both lines and each answer clears only its own', async () => {
    await showServices([selfStartedService('local-a'), selfStartedService('local-b')], null)
    const heldA = holdTest()
    const heldB = holdTest()
    vi.mocked(api.testMcpServer).mockImplementation((id) =>
      id === 'local-a' ? heldA.promise : id === 'local-b' ? heldB.promise : Promise.reject(new Error(`unexpected Test of ${id}`)),
    )

    await userEvent.setup().click(await testButtonFor('local-a'))
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledTimes(1))
    expect(vi.mocked(api.testMcpServer).mock.calls[0]).toEqual(['local-a'])
    await expectStartingLine('local-a')

    await userEvent.setup().click(await testButtonFor('local-b'))
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledTimes(2))
    expect(vi.mocked(api.testMcpServer).mock.calls[1]).toEqual(['local-b'])

    const lineB = await screen.findByTestId('service-starting-local-b', {}, { timeout: 3000 })
    expect(lineB, 'row 1: the second service shows its own line').toBeVisible()
    expect(lineB.textContent?.trim(), 'row 1: the exact starting sentence on the second line').toBe(STARTING)
    expect(screen.getByTestId('service-starting-local-a'), 'row 1: the first line is still shown').toBeInTheDocument()
    expect(startingReadouts(), 'row 1: both lines are read out, one each').toHaveLength(2)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Test local-a' }), 'row 1: the first Test is locked while it runs').toBeDisabled()
      expect(screen.getByRole('button', { name: 'Test local-b' }), 'row 1: the second Test is locked while it runs').toBeDisabled()
    })

    await act(async () => {
      heldA.resolve(SUCCESS)
      await heldA.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())
    const remaining = screen.getByTestId('service-starting-local-b')
    expect(remaining, 'row 1: the second line stays until its own answer').toBeVisible()
    expect(remaining.textContent?.trim()).toBe(STARTING)
    expect(startingReadouts(), 'row 1: only the second line is still read out').toHaveLength(1)
    expect(screen.getByRole('button', { name: 'Test local-a' }), 'row 1: the first Test button unlocks on its answer').toBeEnabled()
    expect(screen.getByRole('button', { name: 'Test local-b' }), 'row 1: the second Test button stays locked until its own answer').toBeDisabled()

    await act(async () => {
      heldB.resolve(FAILURE)
      await heldB.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-b')).not.toBeInTheDocument())
    expect(startingReadouts(), 'row 1: the second line goes when its answer arrives').toHaveLength(0)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Test local-b' })).toBeEnabled())
  })

  it('row 3: Retry on a service that cannot connect shows the line while the request runs and it goes afterwards', async () => {
    await showServices([errorService('local-broken')], 'local-broken')
    const retry = await screen.findByRole('button', { name: 'Retry' }, { timeout: 3000 })
    await waitFor(() => expect(retry).toBeEnabled(), { timeout: 3000 })
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(retry)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-broken'))
    expect(screen.getByRole('button', { name: 'Retry' }), 'instrument: the Retry request is in flight').toBeDisabled()

    await expectStartingLine('local-broken')

    await act(async () => {
      held.resolve(FAILURE)
      await held.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-broken')).not.toBeInTheDocument())
    expect(startingReadouts(), 'row 3: the line goes when the Retry answer arrives').toHaveLength(0)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled())
  })

  it('row 4: the per-service role "status" element exists empty before the click and is the same node with the sentence', async () => {
    await showServices([selfStartedService('local-a')], null)
    const group = document.querySelector<HTMLElement>('[data-group-id="mcp:local-a"]')
    expect(group, 'instrument: the service group is rendered').not.toBeNull()
    const serviceGroup = group as HTMLElement
    const before = within(serviceGroup).getByRole('status')
    expect(within(serviceGroup).getAllByRole('status'), 'row 4: one status element for the service').toHaveLength(1)
    expect(before.textContent?.trim(), 'row 4: the status element exists and is empty before the click').toBe('')

    const button = await testButtonFor('local-a')
    const held = holdTest()
    vi.mocked(api.testMcpServer).mockReturnValueOnce(held.promise)
    await userEvent.setup().click(button)
    await waitFor(() => expect(api.testMcpServer).toHaveBeenCalledExactlyOnceWith('local-a'))

    await expectStartingLine('local-a')
    const after = within(serviceGroup).getByRole('status')
    expect(after, 'row 4: after the click it is THE SAME element, so a screen reader reads the sentence once').toBe(before)
    expect(after.textContent?.trim()).toBe(STARTING)

    await act(async () => {
      held.resolve(SUCCESS)
      await held.promise
    })
    await waitFor(() => expect(screen.queryByTestId('service-starting-local-a')).not.toBeInTheDocument())
    expect(startingReadouts(), 'row 4: the sentence goes when the answer arrives').toHaveLength(0)
  })
})
