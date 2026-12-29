// A workspace that is created or renamed shows under its name everywhere at
// once, and every open list is read once for it. The sidebar, the settings tab,
// the new-workspace form and the names in the chat are real; only fetch and the
// router are replaced.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api'
import { queryClient } from '@/lib/queryClient'
import { useSidebarStore } from '@/store/sidebar'
import { useUiStore } from '@/store/ui'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useLocation: () => ({ pathname: '/' }),
  useNavigate: () => vi.fn(),
  useRouter: () => ({ navigate: vi.fn() }),
  Link: ({ children }: { children?: ReactNode }) => <a href="/">{children}</a>,
}))

import { Sidebar } from '@/components/layout/Sidebar'
import { useParticipantLabelParts } from '@/components/chat/ParticipantLabels'
import { NewWorkspaceSlideOver } from './NewWorkspaceSlideOver'
import { WorkspaceSettingsTab } from './WorkspaceSettingsTab'

const ACTIVE = '/api/v1/workspaces?status=active'
let onServer: Workspace[]
let activeReads: number

function workspace(id: string, name: string): Workspace {
  return {
    id, name, description: '', revision: '1'.repeat(64), status: 'active', pinned: false, pin_order: 0,
    core_team: [], task_count: 0, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })

function NamesInTheChat() {
  const { workspaces } = useParticipantLabelParts()
  return <output aria-label="Names in the chat">{workspaces.map((entry) => entry.name).join(', ')}</output>
}

async function open(screenUnderTest: ReactNode) {
  render(
    <QueryClientProvider client={queryClient}>
      <div data-testid="sidebar-area"><Sidebar /></div>
      <NamesInTheChat />
      {screenUnderTest}
    </QueryClientProvider>,
  )
  await shows('Harbour')
  activeReads = 0
}

async function shows(name: string) {
  await waitFor(() => {
    expect(within(screen.getByTestId('sidebar-area')).getAllByText(name).length).toBeGreaterThan(0)
    expect(screen.getByLabelText('Names in the chat')).toHaveTextContent(name)
  }, { timeout: 3_000 })
}

beforeEach(() => {
  document.cookie = 'csrf=test; path=/'
  queryClient.clear()
  onServer = [workspace('ws-1', 'Harbour')]
  activeReads = 0
  useSidebarStore.setState({ isOpen: true, isPinned: true })
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: true, media: query, addEventListener: () => {}, removeEventListener: () => {} }))
  vi.stubGlobal('fetch', vi.fn(async (input: string | URL, init?: RequestInit) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    if (method === 'GET' && url === ACTIVE) { activeReads += 1; return json(onServer) }
    if (method === 'PUT' && url === '/api/v1/workspaces/ws-1') {
      onServer = [{ ...onServer[0], ...JSON.parse(String(init?.body)), revision: '2'.repeat(64) }]
      return json({ ...onServer[0], persistence_status: 'complete', activation_status: 'active', changed_fields: ['name'] })
    }
    if (method === 'POST' && url === '/api/v1/workspaces') {
      const created = workspace('ws-2', (JSON.parse(String(init?.body)) as { name: string }).name)
      onServer = [...onServer, created]
      return json({ ...created, persistence_status: 'complete', activation_status: 'active', changed_fields: ['name'] })
    }
    if (url.startsWith('/api/v1/sessions')) return json({ sessions: [] })
    if (url === '/api/v1/agents') return json([])
    if (url === '/api/v1/state') return json({ onboarding_complete: true, dev_mode_bypass: false, identity: { mode: 'local', edition: 'core', signed_in: true } })
    if (url === '/api/v1/gateway/god-mode') return json({ enabled: false, available: false, supported: true, persisted: false })
    if (url === '/api/v1/workspaces/ws-1/instructions') return json({ content: '', revision: '1'.repeat(64) })
    return new Response(JSON.stringify({ error: 'not part of this test' }), { status: 404, headers: { 'Content-Type': 'application/json' } })
  }))
})

afterEach(() => {
  cleanup()
  document.cookie = 'csrf=; max-age=0; path=/'
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
  queryClient.clear()
  useSidebarStore.setState(useSidebarStore.getInitialState(), true)
  vi.unstubAllGlobals()
})

describe('a workspace name after a change', () => {
  it('a renamed workspace shows its new name in the sidebar and in the chat, with one read of the list', async () => {
    await open(<WorkspaceSettingsTab workspace={onServer[0]} />)
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'Lighthouse' } })
    await shows('Lighthouse')
    expect(activeReads).toBe(1)
  })

  it('a created workspace shows in the sidebar and in the chat, with one read of the list', async () => {
    await open(<NewWorkspaceSlideOver open onOpenChange={() => {}} />)
    fireEvent.change(screen.getByRole('textbox', { name: /^name/i }), { target: { value: 'Lighthouse' } })
    fireEvent.click(screen.getByRole('button', { name: /create workspace/i }))
    await shows('Lighthouse')
    expect(activeReads).toBe(1)
  })
})
