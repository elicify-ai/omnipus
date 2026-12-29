// Test-owned HTTP barriers. Expectations come from FR-004, FR-107 and the
// individual-chat loading requirement, not from the entry implementation.
import { afterEach, beforeEach, vi } from 'vitest'
import { act, cleanup } from '@testing-library/react'
import { QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import type { Agent, Workspace, Session as WireSession } from '@/lib/api/generated/openapi-types'
import type { Session } from '@/lib/api/sessions'
import { queryClient } from '@/lib/queryClient'
import { useAuthStore } from '@/store/auth'
import { useChatStore } from '@/store/chat'
import { useConnectionStore } from '@/store/connection'
import { useSessionStore } from '@/store/session'
import { useUiStore } from '@/store/ui'
import { useWorkspacesStore } from '@/store/workspacesStore'
import { runWorkspaceEntry, supersedeNavigationIntent } from '@/store/session/workspaceEntryFlow'
import { availableDetail, page, session as wireSession } from '../../tests/chat-history-paging/fixtures'

export const WS = 'loading-workspace'
export const EXACT = 'saved-conversation'
export const FIRST_MAIN = 'first-main'
export const SECOND_MAIN = 'second-main'
export const STAMP = '2026-01-01T00:00:00Z'

export function agent(id = 'first'): Agent {
  return {
    id, name: id, revision: '1'.repeat(64), type: 'Main', locked: false,
    figure: 'Robot', role: 'general', status: 'idle', soul: '', needs_model: false, memory_enabled: true,
    max_tool_iterations: 50, max_tool_iterations_source: 'global', max_tool_iterations_override_ignored: false,
  }
}

export function workspace(): Workspace {
  return {
    id: WS, name: 'Workspace', revision: '1'.repeat(64), status: 'active',
    pinned: false, pin_order: 0, task_count: 0, created_at: STAMP, updated_at: STAMP,
    core_team: ['first', 'second'], member_configs: {
      first: { main_session_id: FIRST_MAIN }, second: { main_session_id: SECOND_MAIN },
    },
  }
}

export function session(id = EXACT): Session {
  return {
    id, workspace_id: WS, agent_id: 'first', active_agent_id: 'second',
    title: 'Saved conversation', type: 'main', message_count: 0, created_at: STAMP, updated_at: STAMP,
  }
}

export function wire(id = EXACT) {
  return { ...wireSession(id), workspace_id: WS, agent_id: 'first', type: 'main' as const, title: 'Saved conversation', needs_attention: true }
}

export function detail(identity: WireSession = wire()) {
  return availableDetail(page([], { sessionId: identity.id }), identity)
}

export function json(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } })
}

// not-wire-format: the test's process-edge transport controls, never serialized.
export const http = {
  paths: [] as string[],
  replies: new Map<string, (url: URL) => Response | Promise<Response>>(),
  jobs: [] as Promise<void>[],
  releases: [] as (() => void)[],
  send: vi.fn<(frame: unknown) => boolean>(),
}

export function held<T>(cleanupValue: T) {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  http.releases.push(() => resolve(cleanupValue))
  return { promise, resolve, reject }
}

export function enter(linked?: string, workspaceId = WS) {
  const job = runWorkspaceEntry(workspaceId, linked)
  http.jobs.push(job)
  return job
}

export function remember(id = EXACT) {
  useSessionStore.getState().setWorkspaceSessionDescriptor(WS, {
    id, type: 'chat', title: 'Stale title', agentId: 'second',
  })
}

export function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

/** Drain ready work only; never release a held server answer. */
export async function settle() {
  await act(async () => {
    await vi.dynamicImportSettled()
    await new Promise<void>(resolve => setTimeout(resolve, 0))
  })
}

export function installEntryLoadingHooks() {
  const original = queryClient.getDefaultOptions()
  beforeEach(() => {
    http.paths = []
    http.replies.clear()
    http.jobs = []
    http.releases = []
    http.send.mockReset().mockReturnValue(true)
    queryClient.clear()
    queryClient.setDefaultOptions({ ...original, queries: { ...original.queries, retry: false } })
    localStorage.clear()
    useAuthStore.getState().setUsername('loading-reader')
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
    useConnectionStore.setState(useConnectionStore.getInitialState(), true)
    useWorkspacesStore.setState({ activeWorkspaceId: WS })
    useUiStore.setState({ toasts: [], activePanel: null })
    useConnectionStore.setState({ connection: { send: http.send, isConnected: true } as never, isConnected: true })
    http.replies.set('/api/v1/sessions', () => json({ sessions: [wire(FIRST_MAIN), wire(SECOND_MAIN)] }))
    http.replies.set(`/api/v1/sessions/${EXACT}`, () => json(detail()))
    http.replies.set(`/api/v1/workspaces/${WS}`, () => json(workspace()))
    http.replies.set('/api/v1/agents', () => json([agent(), agent('second')]))
    vi.stubGlobal('fetch', vi.fn<typeof fetch>(async (input) => {
      const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, 'http://localhost')
      http.paths.push(url.pathname + url.search)
      const answer = http.replies.get(url.pathname)
      if (!answer) throw new Error(`Unexpected fixture request: ${url.pathname}`)
      return answer(url)
    }))
  })
  afterEach(async () => {
    cleanup()
    supersedeNavigationIntent()
    for (const release of http.releases) release()
    await Promise.allSettled(http.jobs)
    await settle()
    queryClient.clear()
    queryClient.setDefaultOptions(original)
    for (const toast of useUiStore.getState().toasts) useUiStore.getState().removeToast(toast.id)
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })
}
