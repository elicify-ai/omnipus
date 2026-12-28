// AgentPrivateSecrets.website-logins.test.tsx — the "Website logins" group on
// the agent's settings page (spec browser-agent-parity #2306, Screens:
// "'Private secrets' on the agent's settings page', new group 'Website
// logins', below the variables, by workspace"; FR-023).
//
// Oracle: the spec's state table —
//
//	With entries: one row each: site, name, user name, "In use" or
//	"Replaced". No switch for channel conversations.
//	None: "No website logins".
//	Loading, error with Retry, out of date after a failed refresh: as in
//	the group above it.
//	Below the group: "To add or replace one, ask the agent in its chat.
//	To remove one, ask Omnipus."
//	One request serves both groups.
//
// Boundary: listSecrets doubled; the component and the query cache real.
// The fixtures use the contract's site/label/username fields (contract
// commit 311f219f4).
import { describe, it, expect, beforeEach, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ApiError } from '@/lib/api-error'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { AgentPrivateSecrets } from './AgentPrivateSecrets'

const api = vi.hoisted(() => ({ list: vi.fn(), patch: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  listSecrets: api.list,
  updateSecretOptions: api.patch,
}))

// A stored private variable of this agent (the group above).
function variableRow(over: Partial<SecretNameEntry> = {}): SecretNameEntry {
  return {
    reference: 'priv_sales_mia_WEATHER_TOKEN.v1', kind: 'agent_private', version: 1,
    recipient: { kind: 'agent_private', lines: ['Sales · Mia · WEATHER_TOKEN'] },
    owner: { workspace_id: 'ws-sales', agent_id: 'mia' }, consumers: [], state: 'selected',
    available_in_channel_turns: false, ...over,
  }
}

// A stored website login of this agent (contract 311f219f4's site/label).
function loginRow(over: Partial<SecretNameEntry> = {}): SecretNameEntry {
  return {
    reference: 'shop_login_3f9a1c2b7d10.v1', kind: 'website_login', version: 1,
    recipient: { kind: 'website_login', lines: ['https://shop.example', 'Sales · Mia', 'Main account'] },
    owner: { workspace_id: 'ws-sales', agent_id: 'mia' },
    username: 'mia@example.com',
    consumers: [], state: 'selected',
    site: 'https://shop.example', label: 'Main account',
    ...over,
  }
}

function mount(agentId = 'mia') {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={client}><AgentPrivateSecrets agentId={agentId} /></QueryClientProvider>)
}

describe('AgentPrivateSecrets — Website logins group (FR-023)', () => {
  beforeEach(() => { api.list.mockReset(); api.patch.mockReset() })

  it('shows the group below the variables, one row per login with site, name and user name', async () => {
    api.list.mockResolvedValue([
      variableRow(),
      loginRow({}),
      loginRow({
        reference: 'shop_login_3f9a1c2b7d10.v2', version: 2, state: 'superseded',
        label: 'Invoice account', username: 'billing@example.com',
      }),
    ])
    mount()
    const group = await screen.findByText('Website logins')
    // Below the variables group: a variables row precedes the login group
    // heading in the DOM order.
    const variablesRow = screen.getByTestId('private-secret-priv_sales_mia_WEATHER_TOKEN.v1')
    expect(variablesRow.compareDocumentPosition(group) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    const current = screen.getByTestId('private-secret-shop_login_3f9a1c2b7d10.v1')
    expect(current).toHaveTextContent('https://shop.example')
    expect(current).toHaveTextContent('Main account')
    expect(current).toHaveTextContent('mia@example.com')
    expect(current).toHaveTextContent('In use')
    const replaced = screen.getByTestId('private-secret-shop_login_3f9a1c2b7d10.v2')
    expect(replaced).toHaveTextContent('Invoice account')
    expect(replaced).toHaveTextContent('Replaced')
  })

  it('a login row carries no channel-conversations switch', async () => {
    api.list.mockResolvedValue([loginRow({})])
    mount()
    await screen.findByText('Website logins')
    const row = screen.getByTestId('private-secret-shop_login_3f9a1c2b7d10.v1')
    expect(within(row).queryByRole('checkbox')).not.toBeInTheDocument()
    expect(within(row).queryByText('Available in channel conversations')).not.toBeInTheDocument()
  })

  it('says "No website logins" when the agent has none', async () => {
    api.list.mockResolvedValue([variableRow()])
    mount()
    expect(await screen.findByText('No website logins')).toBeInTheDocument()
  })

  it('explains, below the group, how a login is added or removed', async () => {
    api.list.mockResolvedValue([loginRow({})])
    mount()
    await screen.findByText('Website logins')
    expect(screen.getByText(/To add or replace one, ask the agent in its chat\. To remove one, ask Omnipus\./)).toBeInTheDocument()
  })

  it('one listSecrets request serves both groups (no second fetch for the logins)', async () => {
    api.list.mockResolvedValue([variableRow(), loginRow({})])
    mount()
    await screen.findByText('Website logins')
    await screen.findByTestId('private-secret-priv_sales_mia_WEATHER_TOKEN.v1')
    expect(api.list).toHaveBeenCalledTimes(1)
  })

  it('a loading failure shows the one error with Retry for the whole section', async () => {
    api.list.mockRejectedValue(new ApiError(500))
    mount()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(/Could not load/)
    // One error state for both groups: no second "Website logins" heading is
    // rendered next to it.
    expect(screen.queryByText('Website logins')).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Retry' }).length).toBe(1)
  })
})
