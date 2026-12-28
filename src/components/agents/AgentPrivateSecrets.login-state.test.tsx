// The "Website logins" rows: a login in use and a replaced one can be told
// apart at a glance, not only by reading the small word (#2306).
import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { SecretNameEntry } from '@/lib/api/generated/openapi-types'
import { AgentPrivateSecrets } from './AgentPrivateSecrets'

const api = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  listSecrets: api.list,
}))

function login(version: number, state: SecretNameEntry['state']): SecretNameEntry {
  return {
    reference: `shop_login.v${version}`, kind: 'website_login', version, state,
    recipient: { kind: 'website_login', lines: ['https://shop.example', 'Sales · Mia', 'Main account'] },
    owner: { workspace_id: 'ws-sales', agent_id: 'mia' },
    username: 'mia@example.com', consumers: [], site: 'https://shop.example', label: 'Main account',
  }
}

describe('AgentPrivateSecrets — state of a website login', () => {
  it('shows a replaced login differently from the same login in use', async () => {
    api.list.mockResolvedValue([login(1, 'superseded'), login(2, 'selected')])
    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <AgentPrivateSecrets agentId="mia" />
      </QueryClientProvider>,
    )
    const inUse = within(await screen.findByTestId('private-secret-shop_login.v2'))
    const replaced = within(screen.getByTestId('private-secret-shop_login.v1'))
    expect(inUse.getByText('In use').className).not.toBe(replaced.getByText('Replaced').className)
    expect(inUse.getByText('https://shop.example').className).not.toBe(replaced.getByText('https://shop.example').className)
  })
})
