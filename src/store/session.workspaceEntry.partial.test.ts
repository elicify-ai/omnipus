/**
 * A saved chat is checked directly: a match restores it, a 404 permits
 * welcome discovery, and other failures leave the saved choice intact.
 * Discovery also runs with no saved chat and can open the team's welcome
 * chat even if it is missing from an incomplete session list (FR-004,
 * FR-091 and FR-107). Only the network and diagnostic edges are mocked.
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Session, Workspace, WorkspaceMemberConfig } from '@/lib/api'
import { fetchSessionDetail, fetchSessions, fetchWorkspace, fetchAgents } from '@/lib/api'
import { MIA } from '../../tests/omnipus-l1-ui-red/fixtures'
import { availableHistoryDetail } from '../../tests/chat-history-paging/legacy-fixtures'
import { ApiError } from '@/lib/api-error'
import { logDiagnostic } from '@/lib/telemetry'
import { useConnectionStore } from './connection'
import { useSessionStore } from './session'
import { useUiStore } from './ui'
import { useWorkspacesStore } from './workspacesStore'
import { queryClient } from '@/lib/queryClient'

const TARGET_WS = 'target-workspace'
const TARGET = 'target-chat'
const OTHER = 'other-chat'
const WELCOME = 'welcome-chat'
const SOURCE_WS = 'source-workspace'
const SOURCE = 'source-chat'

vi.mock('@/lib/api', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/api')>(),
  fetchSessions: vi.fn(),
  fetchSessionDetail: vi.fn(),
  fetchWorkspace: vi.fn(),
  fetchAgents: vi.fn(),
}))
vi.mock('@/lib/telemetry', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/lib/telemetry')>(),
  logDiagnostic: vi.fn(),
}))

function targetSession(): Session {
  return {
    id: TARGET, agent_id: 'mia', workspace_id: TARGET_WS,
    title: 'Target conversation', type: 'chat', message_count: 1,
    created_at: '2026-10-08T12:00:00Z', updated_at: '2026-10-08T12:00:00Z',
  }
}

function otherSession(): Session {
  return { ...targetSession(), id: OTHER, title: 'A listed conversation' }
}

function targetWorkspace(member: WorkspaceMemberConfig = {}): Workspace {
  return {
    id: TARGET_WS, name: 'Target', revision: '1'.repeat(64), status: 'active',
    pinned: false, pin_order: 0, task_count: 0,
    created_at: '2026-10-08T12:00:00Z', updated_at: '2026-10-08T12:00:00Z',
    core_team: ['mia'], member_configs: { mia: member },
  }
}

/** A list that fetchSessions would really return when an agent failed to enumerate. */
function partialList(sessions: Session[]): Session[] {
  return Object.assign(sessions, { partialErrors: ['agent-store-failed'], incomplete: true })
}

function rememberTargetPointer() {
  useSessionStore.getState().setWorkspaceSessionDescriptor(TARGET_WS, {
    id: TARGET, type: 'chat', title: 'Target conversation', agentId: 'mia',
  })
}

beforeEach(() => {
  queryClient.clear()
  localStorage.clear()
  vi.clearAllMocks()
  vi.mocked(fetchAgents).mockResolvedValue([MIA])
  useSessionStore.setState(useSessionStore.getInitialState(), true)
  useConnectionStore.setState(useConnectionStore.getInitialState(), true)
  useUiStore.setState({ toasts: [] })
  useWorkspacesStore.setState({ activeWorkspaceId: TARGET_WS })
  const member: WorkspaceMemberConfig = { main_session_id: WELCOME }
  vi.mocked(fetchWorkspace).mockResolvedValue(targetWorkspace(member))
})

afterEach(() => {
  queryClient.clear()
  vi.restoreAllMocks()
  for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
})

describe('workspace entry checks the saved chat directly', () => {
  it('restores a confirmed saved chat without reading the session list or switching to the main chat', async () => {
    useConnectionStore.setState({ connection: { send: vi.fn().mockReturnValue(true) } as never, isConnected: true })
    vi.mocked(fetchSessionDetail).mockResolvedValue(availableHistoryDetail(targetSession()))
    rememberTargetPointer()

    await useSessionStore.getState().enterWorkspaceChat(TARGET_WS)

    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(TARGET)
    expect(fetchSessions).not.toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId, 'the remembered chat is restored').toBe(TARGET)
    expect(useSessionStore.getState().workspaceEntry).toEqual({ status: 'exact', acknowledged: false })
    expect(useSessionStore.getState().sessionByWorkspace[TARGET_WS]?.id, 'the saved pointer is kept').toBe(TARGET)
    expect(useUiStore.getState().toasts).toEqual([])
  })

  it('a failed direct check keeps the committed chat and the saved pointer, and asks Retry — it never falls back', async () => {
    useWorkspacesStore.setState({ activeWorkspaceId: SOURCE_WS })
    useSessionStore.getState().setActiveSession(SOURCE, 'jim')
    useWorkspacesStore.setState({ activeWorkspaceId: TARGET_WS })
    rememberTargetPointer()
    const send = vi.fn().mockReturnValue(true)
    useConnectionStore.setState({ connection: { send } as never, isConnected: true })
    vi.mocked(fetchSessionDetail).mockRejectedValue(new ApiError(0, 'Network unavailable. Check your connection.'))

    await useSessionStore.getState().enterWorkspaceChat(TARGET_WS)

    expect(useSessionStore.getState().activeSessionId, 'the committed chat is kept').toBe(SOURCE)
    expect(useSessionStore.getState().workspaceEntry).toEqual({
      status: 'failed-attempt',
      committed: { sessionId: SOURCE, agentId: 'jim' },
      attempted: { sessionId: TARGET, sendEnabled: false },
      acknowledged: false,
      retry: true,
      fellBack: false,
    })
    expect(useSessionStore.getState().sessionByWorkspace[TARGET_WS]?.id, 'the saved pointer is not overwritten').toBe(TARGET)
    expect(send).not.toHaveBeenCalled()
    const toast = useUiStore.getState().toasts[0]
    expect(toast?.message).toBe('Could not restore your last conversation. Retry to try again.')
    expect(toast?.action?.label).toBe('Retry')
    expect(logDiagnostic).toHaveBeenCalledWith('sessionWorkspaceEntryPointerCheckFailed', expect.objectContaining({
      workspaceId: TARGET_WS,
    }))
    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(TARGET)
    expect(fetchSessions).not.toHaveBeenCalled()
  })
})

describe('workspace entry reads an incomplete session list during discovery', () => {
  it.each(['no saved chat', 'saved chat confirmed deleted'] as const)('%s: opens the first member’s main chat even when it is missing from the list', async (pointer) => {
    const send = vi.fn().mockReturnValue(true)
    useConnectionStore.setState({ connection: { send } as never, isConnected: true })
    vi.mocked(fetchSessions).mockResolvedValue(partialList([otherSession()]))
    if (pointer === 'saved chat confirmed deleted') {
      vi.mocked(fetchSessionDetail).mockRejectedValue(new ApiError(404, 'Session not found'))
      rememberTargetPointer()
    }

    await useSessionStore.getState().enterWorkspaceChat(TARGET_WS)

    expect(fetchSessions).toHaveBeenCalledExactlyOnceWith(undefined, undefined, { signal: expect.any(AbortSignal), limit: 200 })
    if (pointer === 'saved chat confirmed deleted') expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith(TARGET)
    else expect(fetchSessionDetail).not.toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId, 'an incomplete list must not block the configured welcome chat').toBe(WELCOME)
    expect(useSessionStore.getState().workspaceEntry?.status).toBe('welcome')
    expect(useSessionStore.getState().sessionByWorkspace[TARGET_WS]?.id).toBe(WELCOME)
    expect(send.mock.calls).toEqual([[{ type: 'attach_session', session_id: WELCOME }]])
    expect(useUiStore.getState().toasts).toEqual([])
  })
})
