// The workspace settings tab mounts the Quick Export button (B6W-21; FE1,
// epic #1094 landing 1, step 5): the Manage card shows "Export <name>" for
// every workspace in the local edition, the default workspace included (it
// cannot be archived or deleted, but it can be exported).
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { Workspace } from '@/lib/api'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/store/ui', () => ({
  useUiStore: vi.fn((selector?: (s: { addToast: () => void }) => unknown) => {
    const state = { addToast: () => {} }
    return selector ? selector(state) : state
  }),
}))

vi.mock('@/lib/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  fetchWorkspaceInstructions: vi.fn(() => new Promise(() => {})),
  updateWorkspaceInstructions: vi.fn(),
  updateWorkspace: vi.fn(),
}))

import { WorkspaceSettingsTab } from './WorkspaceSettingsTab'
import { rememberIdentityMode } from '@/lib/api/identityMode'

const workspace: Workspace = {
  revision: '0'.repeat(64),
  id: 'ws-7',
  name: 'Marketing',
  description: '',
  status: 'active',
  pinned: false,
  pin_order: 0,
  task_count: 0,
  is_default: false,
  core_team: [],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

function renderTab(ws: Workspace) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <WorkspaceSettingsTab workspace={ws} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  rememberIdentityMode('local')
})

describe('workspace settings tab mounts Quick Export (B6W-21)', () => {
  it('a workspace: Export Marketing in the Manage card', () => {
    renderTab(workspace)
    expect(screen.getByRole('button', { name: 'Export Marketing' })).toBeInTheDocument()
  })

  it('the default workspace can be exported too', () => {
    renderTab({ ...workspace, name: 'My Workspace', is_default: true })
    expect(screen.getByRole('button', { name: 'Export My Workspace' })).toBeInTheDocument()
  })
})
