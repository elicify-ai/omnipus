import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { AgentToolsCfg, RegistryTool } from '@/lib/api'
import * as api from '@/lib/api'
import { useSkillPermissionNetwork } from '../../../tests/helpers/skill-permission-network'
import { approvalReachNotice } from './approvalFacts'
import { ToolsAndPermissions } from './ToolsAndPermissions'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchRegistryTools: vi.fn(),
  fetchBuiltinTools: vi.fn(),
  fetchAgentTools: vi.fn(),
  fetchMcpServersForAgent: vi.fn(),
  updateAgentTools: vi.fn(),
  fetchProviders: vi.fn(),
  fetchSkills: vi.fn(),
}))

vi.mock('./MCPServerPicker', () => ({ MCPServerPicker: () => null }))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  useNavigate: () => vi.fn(),
  useParams: () => ({}),
}))

const ONE_REQUEST = 'This approval applies to this one request.'
const TASK_LOGIN = 'If you approve, this task may use this website login now and in later runs of this task.'
const USERNAME = { selector: '#username', saved_login: 'username' }
const PASSWORD = { selector: '#password', saved_login: 'password' }
const UNTYPED = { selector: '#caption', text: 'Display name' }

// The panel and dialog both use this wording rule. Existing screen tests
// verify the notice renders on each surface; these cases exercise its inputs.
describe('How far a form approval reaches', () => {
  it.each([[USERNAME, UNTYPED], [PASSWORD, UNTYPED], [USERNAME, PASSWORD]])(
    'describes later task runs for a located saved-login form (%#)',
    (first, second) => {
      expect(approvalReachNotice({
        toolName: 'browser_type', args: { fields: [first, second] }, offeredActions: ['allow_once', 'deny'],
      })).toEqual({ kind: 'task-login', text: TASK_LOGIN })
    },
  )

  it.each([
    { fields: { ...PASSWORD } },
    { fields: [null, 4, ['password']] },
    { fields: [{ saved_login: 'password' }] },
    { fields: [{ ...PASSWORD, text: 'Plain text' }] },
    { fields: [{ ...PASSWORD, index: 0.5 }] },
    { fields: [UNTYPED, { selector: '#other', saved_login: 'unknown' }] },
  ])('keeps one-request wording for non-login or malformed fields (%#)', (args) => {
    expect(approvalReachNotice({ toolName: 'browser_type', args, offeredActions: ['allow_once', 'deny'] })).toEqual({ kind: 'one-request', text: ONE_REQUEST })
  })

  it('lets the timed choice speak for itself', () => {
    expect(approvalReachNotice({
      toolName: 'browser_type', args: { fields: [USERNAME, PASSWORD] }, offeredActions: ['allow_once', 'deny', 'allow_for'],
    })).toBeNull()
  })
})

const URL = '/api/v1/gateway/god-mode'
const WARNING = 'God Mode status could not be loaded. It’s unclear whether these rules apply right now.'
const WARN_ID = 'agent-god-mode-read-error'
const NOTE_ID = 'agent-god-mode-note'
const CFG: AgentToolsCfg = { builtin: { policies: { send_email: 'ask' } } }
const TOOL: RegistryTool = {
  name: 'send_email', description: 'Send an email.', scope: 'general', category: 'communication', source: 'builtin',
  visibility: 'full', visibility_locked: false, permission_fixed: false,
}
const permissions = useSkillPermissionNetwork(() => ({
  policies: { send_email: 'ask' }, skill_policies: { pdf: 'ask' }, visibility: {}, skill_visibility: {}, skill_trust: 'ask',
}))

function status(enabled: boolean) {
  return Response.json({ enabled, persisted: enabled, available: true, supported: true })
}

function failedRead() {
  return Response.json({ error: 'The status service is unavailable.' }, { status: 503 })
}

function controlledRead() {
  let reply!: (value: Response) => void
  const response = new Promise<Response>((resolve) => { reply = resolve })
  return { response, reply }
}

function renderPermissions(readStatus: () => Response | Promise<Response>, type: 'Main' | 'subagent_3p' = 'Main') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const seen: string[] = []
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    const path = new globalThis.URL(input instanceof Request ? input.url : String(input), 'http://localhost').pathname
    const method = init?.method ?? (input instanceof Request ? input.method : 'GET')
    seen.push(`${method} ${path}`)
    return path === URL && method === 'GET' ? Promise.resolve(readStatus()) : permissions().fetch(input, init)
  })
  render(<QueryClientProvider client={client}>
    <ToolsAndPermissions agentId="agent-mia" agentType={type} tools={CFG} onChange={() => {}} />
  </QueryClientProvider>)
  return { client, seen }
}

async function storedRows() {
  const user = userEvent.setup()
  await screen.findByTestId('category-pill-communication')
  await user.click(screen.getByRole('button', { name: /communication/i }))
  const tool = await screen.findByTestId('tool-row-send_email')
  const skill = await screen.findByTestId('agent-skill-row-pdf')
  expect(tool).toBeVisible()
  expect(skill).toBeVisible()
  return [tool, skill]
}

function expectRowsBelowWarning(warning: HTMLElement, rows: HTMLElement[]) {
  for (const row of rows) {
    expect(row).toBeVisible()
    expect(warning.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
    expect(within(row).getByRole('button', { name: /^Ask$/i })).toHaveAttribute('aria-pressed', 'true')
  }
}

describe('God Mode status read failure', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.fetchRegistryTools).mockResolvedValue([TOOL])
    vi.mocked(api.fetchBuiltinTools).mockResolvedValue([TOOL])
    vi.mocked(api.fetchAgentTools).mockResolvedValue({
      revision: '0'.repeat(64), override_names: ['send_email'], config: CFG, tools: [],
      skill_entries: [{
        key: 'pdf', name: 'pdf', display_name: 'PDF', granted: true, project_workspace: null,
        configured_policy: 'ask', global_policy: 'ask', effective_policy: 'ask', unverified: false,
      }],
    })
    vi.mocked(api.fetchMcpServersForAgent).mockResolvedValue([])
    vi.mocked(api.fetchProviders).mockResolvedValue([])
    vi.mocked(api.fetchSkills).mockResolvedValue([])
  })

  it('shows uncertainty after the first failure without hiding either stored row', async () => {
    renderPermissions(failedRead)
    const warning = await screen.findByTestId(WARN_ID)
    expect(within(warning).getByText(WARNING)).toBeVisible()
    expectRowsBelowWarning(warning, await storedRows())
    expect(screen.queryByTestId(NOTE_ID)).not.toBeInTheDocument()
  })

  it.each([true, false])('after a failed refresh, retries only status and recovers when enabled=%s', async (enabled) => {
    const pending = controlledRead()
    const readStatus = vi.fn<() => Response | Promise<Response>>()
      .mockImplementationOnce(() => status(true))
      .mockImplementationOnce(failedRead)
      .mockReturnValueOnce(pending.response)
      .mockImplementationOnce(() => status(enabled))
    const { client, seen } = renderPermissions(readStatus)
    expect(await screen.findByTestId(NOTE_ID)).toBeVisible()
    const rows = await storedRows()
    await act(async () => { await client.invalidateQueries({ queryKey: ['god-mode'] }) })
    const warning = await screen.findByTestId(WARN_ID)
    expect(within(warning).getByText(WARNING)).toBeVisible()
    expectRowsBelowWarning(warning, rows)
    expect(screen.queryByTestId(NOTE_ID)).not.toBeInTheDocument()

    const user = userEvent.setup()
    const retry = () => within(screen.getByTestId(WARN_ID)).getByRole('button', { name: /retry/i })
    const otherApi = [vi.mocked(api.fetchAgentTools), vi.mocked(api.fetchRegistryTools), vi.mocked(api.fetchBuiltinTools),
      vi.mocked(api.fetchMcpServersForAgent), vi.mocked(api.fetchProviders), vi.mocked(api.fetchSkills), vi.mocked(api.updateAgentTools)]
    const initialCalls = otherApi.map((fn) => fn.mock.calls.length)
    const initialTraffic = seen.length
    try {
      await user.click(retry())
      await waitFor(() => expect(retry()).toBeDisabled())
      expect(seen.slice(initialTraffic)).toEqual([`GET ${URL}`])
      await user.click(retry())
      expect(readStatus).toHaveBeenCalledTimes(3)
      await act(async () => { pending.reply(failedRead()) })
      await waitFor(() => expect(retry()).toBeEnabled())
      expect(within(screen.getByTestId(WARN_ID)).getByText(WARNING)).toBeVisible()
      expectRowsBelowWarning(screen.getByTestId(WARN_ID), rows)
      await user.click(retry())
      await waitFor(() => expect(screen.queryByTestId(WARN_ID)).not.toBeInTheDocument())
      expect(seen.slice(initialTraffic)).toEqual([`GET ${URL}`, `GET ${URL}`])
      expect(otherApi.map((fn) => fn.mock.calls.length)).toEqual(initialCalls)
      if (enabled) expect(screen.getByTestId(NOTE_ID)).toBeVisible()
      else expect(screen.queryByTestId(NOTE_ID)).not.toBeInTheDocument()
    } finally {
      pending.reply(failedRead())
    }
  })

  it('does not warn while the first read is pending', async () => {
    const pending = controlledRead()
    const { seen } = renderPermissions(() => pending.response)
    try {
      await storedRows()
      expect(seen).toContain(`GET ${URL}`)
      expect(screen.queryByTestId(WARN_ID)).not.toBeInTheDocument()
    } finally {
      await act(async () => { pending.reply(status(false)) })
    }
  })

  it('does not show the warning to an external agent even when the status read fails', async () => {
    const { client } = renderPermissions(failedRead, 'subagent_3p')
    expect(await screen.findByTestId('external-cli-tools-notice')).toBeVisible()
    await waitFor(() => expect(client.getQueryState(['god-mode'])?.status).toBe('error'))
    expect(screen.queryByTestId(WARN_ID)).not.toBeInTheDocument()
  })
})
