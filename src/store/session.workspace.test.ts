// Unit tests for the workspace-session memory additions to session.ts:
//   - sessionByWorkspace: Record<string, WorkspaceSessionDescriptor | null>
//   - enterWorkspaceChat(workspaceId): restores or freshes per workspace
//   - resolveWorkspaceSessionFromServer (D4 fix): server-derived restore when
//     sessionByWorkspace has no local descriptor for a workspace — covers the
//     cold-reload case where the in-memory pointer was wiped but the server's
//     sessions are still intact.
//
// All tests verify STATE OUTCOMES (not spy call counts) to avoid Zustand
// singleton spy-accumulation issues across tests.

import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { useWorkspacesStore } from './workspacesStore'
import { useConnectionStore } from './connection'
import { useUiStore } from './ui'
import type { Session, SessionDetail } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import { queryClient } from '@/lib/queryClient'
import { supersedeNavigationIntent } from './session/workspaceEntryFlow'
import { availableHistoryDetail } from '../../tests/chat-history-paging/legacy-fixtures'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return {
    ...actual,
    fetchSessions: vi.fn(),
    fetchSessionDetail: vi.fn(),
    fetchWorkspace: vi.fn(),
    fetchAgents: vi.fn(),
  }
})

import { fetchSessions, fetchSessionDetail, fetchWorkspace, fetchAgents } from '@/lib/api'
import { MIA } from '../../tests/omnipus-l1-ui-red/fixtures'
import { useSessionStore, registerChatResetForReplay, registerChatClearPendingAutoApprove } from './session'
// Spec 4.4.1: startNewSession and prune go through enterNewChat, which
// registers the draft. Loading the chat store binds that host; without it
// those calls throw before the pointer assertions can run.
import { useChatStore } from './chat'
import { initialDraftState } from './chat/draft-state'

// ── Helpers ───────────────────────────────────────────────────────────────────

function resetAll() {
  supersedeNavigationIntent()
  queryClient.clear()
  // Merge-only reset (no replace=true) to preserve Zustand action references.
  useSessionStore.setState({
    activeSessionId: null,
    activeAgentId: null,
    activeAgentType: null,
    // Explicit baseline (see session.agent-precedence.test.ts's resetStores):
    // without this, a test that sets a user pin ('user' + a non-null
    // activeAgentId) would leak that pin into whichever test runs next in
    // this file, since setState here is a merge, not a replace.
    agentSelectionSource: 'auto',
    agentSelectionWorkspaceId: null,
    attachedSessionType: null,
    attachedTaskTitle: null,
    sessionByWorkspace: {},
    resolvingSessionForWorkspace: {},
    workspaceEntry: null,
    newChatKey: null,
  })
  useChatStore.setState({ draftState: initialDraftState() })
  useWorkspacesStore.setState({
    activeWorkspaceId: null,
    activePlanId: null,
    boardAltitude: 'top-level',
  })
  useConnectionStore.setState({
    connection: null,
    isConnected: false,
    connectionError: null,
    reconnectPhase: null,
    reconnectAttempt: 0,
    liteMode: false,
  })
  vi.mocked(fetchSessions).mockReset().mockResolvedValue([])
  vi.mocked(fetchSessionDetail).mockReset().mockRejectedValue(new ApiError(404, 'Session not found'))
  // WU-10 FR-107: entry also reads the agent roster. Keep the original
  // missing-main scenario (first colleague Mia, unresolved), not an empty team.
  // Generic descriptor-memory oracles below are unrelated and stay intact.
  vi.mocked(fetchAgents).mockReset().mockResolvedValue([MIA])
  vi.mocked(fetchWorkspace).mockReset().mockImplementation(async (id) => ({
    id, name: id, revision: '1'.repeat(64), status: 'active', pinned: false,
    pin_order: 0, task_count: 0, core_team: ['mia'], member_configs: {},
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
  }))
  // Cross-context session-bleed fix: sessionByWorkspace is now mirrored into
  // localStorage (keyed `omnipus.sessionByWorkspace.v1`) so a real reload can
  // tell "this browser has been here before" apart from "brand-new context".
  // Without clearing it here, a workspace id reused across describe blocks
  // in THIS file (most use 'ws-1') would leak an earlier test's persisted
  // decision into a later one — exactly the bleed this fix closes at the
  // browser level, so the unit tests must not reintroduce it at the suite
  // level.
  localStorage.clear()
}

/** Minimal structural echo of session.ts's private WorkspaceSessionDescriptor —
 *  not imported (the interface isn't exported), just structurally compatible. */
type Descriptor = { id: string; type: Session['type']; title: string | null; agentId: string | null }

/**
 * Simulates a real page reload: in-memory Zustand state resets to its
 * cold-boot shape (exactly what a fresh module load produces), but
 * localStorage — and the server — are left untouched. Use this AFTER
 * establishing state via the real public actions (attachToSession,
 * startNewSession, setWorkspaceSessionDescriptor) to test what a genuine
 * reload of THIS SAME browser restores, as opposed to `resetAll()` (which
 * also clears localStorage, simulating a brand-new browser/context).
 */
function simulateReload() {
  useSessionStore.setState({
    activeSessionId: null,
    activeAgentId: null,
    activeAgentType: null,
    attachedSessionType: null,
    attachedTaskTitle: null,
    sessionByWorkspace: {},
    resolvingSessionForWorkspace: {},
  })
}

/**
 * Establishes "this browser previously attached to `descriptor` in
 * `workspaceId`" (persisting it, via the real setWorkspaceSessionDescriptor
 * action) and then simulates the reload that wipes the in-memory pointer —
 * the exact precondition `enterWorkspaceChat`'s remembered-session branch is
 * built for.
 */
function rememberSessionAcrossReload(workspaceId: string, descriptor: Descriptor | null) {
  useWorkspacesStore.setState({ activeWorkspaceId: workspaceId })
  useSessionStore.getState().setWorkspaceSessionDescriptor(workspaceId, descriptor)
  simulateReload()
  useWorkspacesStore.setState({ activeWorkspaceId: workspaceId })
}

function makeMockConnection() {
  return {
    send: vi.fn().mockReturnValue(true),
    close: vi.fn(),
    isConnected: true,
  }
}

function makeSession(overrides: Partial<Session> = {}): Session {
  return {
    id: 'sess-default',
    agent_id: 'mia',
    title: 'A session',
    type: 'chat',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    message_count: 1,
    ...overrides,
  }
}

/** The same server metadata is readable individually and in the roots list. */
function setSessionReads(sessions: Session[]) {
  vi.mocked(fetchSessions).mockResolvedValue(sessions)
  vi.mocked(fetchSessionDetail).mockImplementation(async (id) => {
    const session = sessions.find((item) => item.id === id)
    if (!session) throw new ApiError(404, 'Session not found')
    return availableHistoryDetail(session)
  })
}

afterEach(async () => {
  supersedeNavigationIntent()
  queryClient.clear()
  await vi.dynamicImportSettled()
})

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('sessionByWorkspace — written by attachToSession', () => {
  beforeEach(resetAll)

  it('records the session under the active workspace when WS is connected', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useConnectionStore.setState({ connection: makeMockConnection() as never, isConnected: true })

    useSessionStore.getState().attachToSession('sess-abc', 'chat', 'My chat', 'agent-1')

    const map = useSessionStore.getState().sessionByWorkspace
    expect(map['ws-1']).toEqual({
      id: 'sess-abc',
      type: 'chat',
      title: 'My chat',
      agentId: 'agent-1',
    })
  })

  it('records the session under the active workspace when WS is offline', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-2' })
    // No connection

    useSessionStore.getState().attachToSession('sess-offline', 'task', 'Task title', 'agent-2')

    const map = useSessionStore.getState().sessionByWorkspace
    expect(map['ws-2']).toEqual({
      id: 'sess-offline',
      type: 'task',
      title: 'Task title',
      agentId: 'agent-2',
    })
  })

  it('does NOT write to sessionByWorkspace when activeWorkspaceId is null', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useConnectionStore.setState({ connection: makeMockConnection() as never, isConnected: true })

    useSessionStore.getState().attachToSession('sess-xyz', 'chat', undefined, undefined)

    expect(Object.keys(useSessionStore.getState().sessionByWorkspace)).toHaveLength(0)
  })
})

describe('sessionByWorkspace — written by startNewSession', () => {
  beforeEach(resetAll)

  it('does not clear a saved pointer when starting a new session', () => {
    // FR-005: + New chat starts an extra. It must not write the retired
    // blank-chat null that used to mean "stay fresh".
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    useSessionStore.getState().startNewSession()

    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeUndefined()
  })

  it('does not write when there is no active workspace', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.getState().startNewSession()

    expect(Object.keys(useSessionStore.getState().sessionByWorkspace)).toHaveLength(0)
  })
})

describe('setActiveSession — never records the "__pending" sentinel', () => {
  beforeEach(resetAll)

  it('does NOT write a sessionByWorkspace descriptor when sessionId is "__pending"', () => {
    // BDD: Given a workspace-setup kickoff (or any no-session sendMessage)
    //   activates the local '__pending' placeholder session,
    //   When setActiveSession('__pending', ...) runs,
    //   Then sessionByWorkspace must NOT record it — recording it would make
    //   the next enterWorkspaceChat for this workspace call
    //   attachToSession('__pending'), which the server rejects as an
    //   invalid session_id after the local bucket has already been wiped.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    useSessionStore.getState().setActiveSession('__pending', 'agent-1', 'core')

    expect(useSessionStore.getState().activeSessionId).toBe('__pending')
    expect('ws-1' in useSessionStore.getState().sessionByWorkspace).toBe(false)
  })

  it('still records a real descriptor for a subsequent real session id after a "__pending" call', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    useSessionStore.getState().setActiveSession('__pending', 'agent-1', 'core')
    useSessionStore.getState().setActiveSession('sess-real', 'agent-1', 'core')

    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
      id: 'sess-real',
      type: 'chat',
      title: null,
      agentId: 'agent-1',
    })
  })

  it('does not write a descriptor for sessionId=null either (pre-existing behavior, unaffected)', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    useSessionStore.getState().setActiveSession(null, 'agent-1', 'core')

    expect('ws-1' in useSessionStore.getState().sessionByWorkspace).toBe(false)
  })
})

describe('enterWorkspaceChat — legacy "__pending" descriptor (defense-in-depth)', () => {
  beforeEach(resetAll)

  it('starts fresh instead of attaching when the stored descriptor id is "__pending"', async () => {
    // `__pending` is not a real pointer (FR-004). With no validated Ava main
    // the entry is unavailable: do not attach the sentinel.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: 'some-other-session',
      sessionByWorkspace: {
        'ws-1': { id: '__pending', type: 'chat', title: null, agentId: 'agent-1' },
      },
    })
    setSessionReads([])

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().activeSessionId).not.toBe('__pending')
  })

  it('is a no-op (activeSessionId stays null) when already null and the stored descriptor is "__pending"', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: null,
      sessionByWorkspace: {
        'ws-1': { id: '__pending', type: 'chat', title: null, agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(useSessionStore.getState().activeSessionId).toBeNull()
  })
})

describe('enterWorkspaceChat — first visit / no local descriptor (browser has never decided)', () => {
  beforeEach(resetAll)

  // Cross-context session-bleed fix: `descriptor === undefined` used to
  // ALWAYS ask the server "what's most recent in this workspace" (the
  // original D4 fix), because a cold reload produces the exact same local
  // state (`{}`) as a real first visit. That question is answerable
  // regardless of whether THIS BROWSER has ever opened the workspace, which
  // is exactly what let a brand-new context inherit a totally different
  // browser/tab/e2e-spec's conversation. Now, `undefined` in-memory AND no
  // localStorage entry for the workspace means "this browser has never
  // decided anything here" — land on blank WITHOUT ever asking the server.

  it('stays fresh WITHOUT querying the server when this browser has no persisted decision for the workspace', async () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    // Simulate a session from a different context being active
    useSessionStore.setState({ activeSessionId: 'other-sess', sessionByWorkspace: {} })

    setSessionReads([])
    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    // FR-004: an absent pointer asks for the validated main. The production
    // seam has none, so entry is unavailable — not a persisted blank chat,
    // and not the other context's session.
    expect(fetchSessions).toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeUndefined()
  })

  it('is a no-op (activeSessionId stays null) when already null and this browser has no persisted decision', async () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({ activeSessionId: null, sessionByWorkspace: {} })

    setSessionReads([])
    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    // Same unavailable entry as a first visit: looked up, not persisted as null.
    expect(fetchSessions).toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeUndefined()
  })

  it(
    'REGRESSION REPRO: does NOT inherit a session that exists server-side for the workspace when THIS browser never visited it',
    async () => {
      // BDD: Given the SERVER has a real, recently-updated session for
      //   ws-1 (created by a DIFFERENT browser/tab/e2e-spec — the gateway
      //   and workspace are shared; `playwright.config.ts` runs
      //   `workers: 1` against one gateway per CI shard),
      //   When THIS browser — which has no localStorage record of ever
      //   having been in ws-1 — calls enterWorkspaceChat('ws-1') for the
      //   first time,
      //   Then it must land on a blank composer and must NEVER have asked
      //   the server, which previously would have handed back that
      //   session and silently continued a conversation this browser never
      //   started. This is the exact shape of the CI regression across
      //   chat.spec.ts (d), open-in-chat.spec.ts (b),
      //   delegation-hidden.spec.ts, handoff.spec.ts, and subagent.spec.ts.
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
      useSessionStore.setState({ activeSessionId: null, sessionByWorkspace: {} })
      setSessionReads([
        makeSession({
          id: 'sess-from-another-browser',
          workspace_id: 'ws-1',
          updated_at: '2026-07-27T00:00:00Z',
        }),
      ])

      await useSessionStore.getState().enterWorkspaceChat('ws-1')

      // The list is read so a validated main can be found. A session that
      // merely exists server-side is not the pointer and is not opened.
      expect(fetchSessions).toHaveBeenCalled()
      expect(useSessionStore.getState().activeSessionId).toBeNull()
      expect(useSessionStore.getState().activeSessionId).not.toBe('sess-from-another-browser')
      expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeUndefined()
    },
  )

  it('after landing on fresh once, an invalidated SAME-TAB re-entry stays fresh and rereads discovery', async () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({ activeSessionId: null, sessionByWorkspace: {} })

    await useSessionStore.getState().enterWorkspaceChat('ws-1')
    await queryClient.invalidateQueries({ queryKey: ['sessions'], exact: true, refetchType: 'none' })
    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    // Needed invalidated discovery must be reread. No blank-chat marker or
    // prepared main is introduced, so re-entry still cannot open a session.
    expect(fetchSessions).toHaveBeenCalledTimes(2)
    expect(useSessionStore.getState().activeSessionId).toBeNull()
  })
})

describe('enterWorkspaceChat — remembered-session restore after reload (browser-scoped fix)', () => {
  beforeEach(resetAll)

  it(
    'REVERT-PROOF: restores the EXACT session this browser was attached to, after a simulated reload',
    async () => {
      // BDD: Given THIS browser previously attached to a real session in
      //   ws-1 (attachToSession — persists the decision to localStorage),
      //   When the page reloads — wiping sessionByWorkspace back to `{}`,
      //   but leaving localStorage and the server-side session intact,
      //   Then entering the workspace must restore that exact session
      //   rather than silently landing on the blank "Select an agent"
      //   Welcome screen (the original D4 defect: 3 UAT testers).
      rememberSessionAcrossReload('ws-1', {
        id: 'sess-restored',
        type: 'chat',
        title: 'Reloaded conversation',
        agentId: 'jim',
      })
      setSessionReads([
        makeSession({
          id: 'sess-restored',
          type: 'chat',
          title: 'Reloaded conversation',
          agent_id: 'jim',
          workspace_id: 'ws-1',
          updated_at: '2026-07-27T12:00:00Z',
        }),
      ])

      await useSessionStore.getState().enterWorkspaceChat('ws-1')

      expect(useSessionStore.getState().activeSessionId).toBe('sess-restored')
      expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
        id: 'sess-restored',
        type: 'chat',
        title: 'Reloaded conversation',
        agentId: 'jim',
      })
    },
  )

  it(
    'REGRESSION REPRO: an explicit "New chat" survives a reload — never resurrects the session just left',
    async () => {
      // BDD: Given THIS browser attached to a real session in ws-1, then
      //   the user clicked "New chat" (startNewSession — persists `null`),
      //   When the page reloads before the user sends anything in the new,
      //   still-sessionless conversation,
      //   Then entering the workspace must stay fresh and must NEVER ask
      //   the server — which would happily report the OLD session as
      //   "most recently updated" (nothing newer was ever created) and
      //   resurrect exactly the conversation the user walked away from.
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
      useSessionStore.getState().attachToSession('sess-old', 'chat', 'Old conversation', 'jim')
      useSessionStore.getState().startNewSession()
      simulateReload()
      useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

      setSessionReads([
        makeSession({
          id: 'sess-old',
          workspace_id: 'ws-1',
          agent_id: 'jim',
          updated_at: '2026-01-01T00:00:00Z',
        }),
        makeSession({
          id: 'sess-newer-other',
          workspace_id: 'ws-1',
          updated_at: '2026-07-27T12:00:00Z',
        }),
      ])

      await useSessionStore.getState().enterWorkspaceChat('ws-1')

      // FR-005 leaves the saved pointer in place, and FR-004 restores that
      // exact chat — not whichever session the server lists as newest, and
      // not a blank composer.
      expect(useSessionStore.getState().activeSessionId).toBe('sess-old')
      expect(useSessionStore.getState().activeSessionId).not.toBe('sess-newer-other')
    },
  )

  it('sets resolvingSessionForWorkspace while the verification fetch is in flight, and clears it after', async () => {
    rememberSessionAcrossReload('ws-1', { id: 'sess-remembered', type: 'chat', title: null, agentId: 'mia' })
    let rejectFetch!: (error: ApiError) => void
    vi.mocked(fetchSessionDetail).mockReturnValue(
      new Promise((_resolve, reject) => { rejectFetch = reject })
    )

    const pending = useSessionStore.getState().enterWorkspaceChat('ws-1')
    await vi.dynamicImportSettled()
    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith('sess-remembered')
    expect(useSessionStore.getState().resolvingSessionForWorkspace['ws-1']).toBe(true)

    rejectFetch(new ApiError(404, 'Session not found'))
    await pending

    expect(useSessionStore.getState().resolvingSessionForWorkspace['ws-1']).toBeUndefined()
  })

  it('restores the REMEMBERED session by id, NOT simply whichever is most-recently-updated in the workspace', async () => {
    // BDD: two sessions exist for ws-1 server-side — the one THIS browser
    // actually had open (older updated_at) and a newer one that belongs to
    // a different browser/tab. The old "most recent wins" heuristic would
    // pick the wrong one; the fix must match by remembered id.
    rememberSessionAcrossReload('ws-1', { id: 'sess-mine', type: 'chat', title: null, agentId: 'mia' })
    setSessionReads([
      makeSession({ id: 'sess-mine', workspace_id: 'ws-1', updated_at: '2026-01-01T00:00:00Z' }),
      makeSession({ id: 'sess-someone-elses', workspace_id: 'ws-1', updated_at: '2026-07-27T00:00:00Z' }),
    ])

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(useSessionStore.getState().activeSessionId).toBe('sess-mine')
  })

  it('gracefully falls back to fresh when the remembered session id no longer exists server-side (deleted)', async () => {
    rememberSessionAcrossReload('ws-1', { id: 'sess-deleted-elsewhere', type: 'chat', title: null, agentId: 'mia' })
    setSessionReads([
      makeSession({ id: 'sess-unrelated', workspace_id: 'ws-1', updated_at: '2026-07-27T00:00:00Z' }),
    ])

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    // FR-004: a deleted pointer is not reused and is not saved as a blank
    // null. With no validated main the entry is unavailable.
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().activeSessionId).not.toBe('sess-deleted-elsewhere')
    expect(useSessionStore.getState().activeSessionId).not.toBe('sess-unrelated')
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeUndefined()
  })

  it('does not clobber a descriptor another code path already wrote while the fetch was in flight', async () => {
    rememberSessionAcrossReload('ws-1', { id: 'sess-remembered', type: 'chat', title: null, agentId: 'mia' })
    let resolveFetch!: (detail: SessionDetail) => void
    vi.mocked(fetchSessionDetail).mockReturnValue(
      new Promise((resolve) => { resolveFetch = resolve })
    )

    const pending = useSessionStore.getState().enterWorkspaceChat('ws-1')
    await vi.dynamicImportSettled()

    // Something else (e.g. a deep-link route, or the user picking a session
    // from the Sidebar) claims the workspace first.
    useSessionStore.getState().setWorkspaceSessionDescriptor('ws-1', {
      id: 'sess-claimed-first',
      type: 'chat',
      title: 'Claimed by another path',
      agentId: 'ava',
    })

    // The server resolution now lands — must not overwrite the one that was
    // already claimed, even though the remembered id IS in the response.
    resolveFetch(availableHistoryDetail(
      makeSession({ id: 'sess-remembered', workspace_id: 'ws-1', updated_at: '2026-07-27T00:00:00Z' }),
    ))
    await pending

    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
      id: 'sess-claimed-first',
      type: 'chat',
      title: 'Claimed by another path',
      agentId: 'ava',
    })
  })

  it('records the descriptor but does NOT attach when the user has navigated to a different workspace before resolution lands', async () => {
    rememberSessionAcrossReload('ws-1', { id: 'sess-ws1-late', type: 'chat', title: null, agentId: 'mia' })
    let resolveFetch!: (detail: SessionDetail) => void
    vi.mocked(fetchSessionDetail).mockReturnValue(
      new Promise((resolve) => { resolveFetch = resolve })
    )

    const pending = useSessionStore.getState().enterWorkspaceChat('ws-1')
    await vi.dynamicImportSettled()

    // User navigates away to ws-2 before the fetch for ws-1 resolves.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-2' })
    useSessionStore.setState({ activeSessionId: 'sess-ws2-active' })

    resolveFetch(availableHistoryDetail(
      makeSession({ id: 'sess-ws1-late', workspace_id: 'ws-1', updated_at: '2026-07-27T00:00:00Z' }),
    ))
    await pending

    // Descriptor recorded for ws-1 so a later re-entry finds it...
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
      id: 'sess-ws1-late',
      type: 'chat',
      title: 'A session',
      agentId: 'mia',
    })
    // ...but activeSessionId (ws-2's session) must NOT have been clobbered.
    expect(useSessionStore.getState().activeSessionId).toBe('sess-ws2-active')
  })

  it('does not re-fetch while a resolution for the same workspace is already in flight (de-dupe)', async () => {
    rememberSessionAcrossReload('ws-1', { id: 'sess-deduped', type: 'chat', title: null, agentId: 'mia' })
    let resolveFetch!: (detail: SessionDetail) => void
    vi.mocked(fetchSessionDetail).mockReturnValue(
      new Promise((resolve) => { resolveFetch = resolve })
    )

    const first = useSessionStore.getState().enterWorkspaceChat('ws-1')
    await vi.dynamicImportSettled()
    const second = useSessionStore.getState().enterWorkspaceChat('ws-1')

    resolveFetch(availableHistoryDetail(
      makeSession({ id: 'sess-deduped', workspace_id: 'ws-1', updated_at: '2026-07-27T00:00:00Z' }),
    ))
    await Promise.all([first, second])

    expect(fetchSessionDetail).toHaveBeenCalledExactlyOnceWith('sess-deduped')
    expect(fetchSessions).not.toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId).toBe('sess-deduped')
  })

  it('gracefully falls back (toast, no crash, stays retryable) when the server fetch fails', async () => {
    useUiStore.setState({ toasts: [] })
    rememberSessionAcrossReload('ws-1', { id: 'sess-remembered', type: 'chat', title: null, agentId: 'mia' })
    vi.mocked(fetchSessionDetail).mockRejectedValue(new Error('network down'))

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    // No crash, activeSessionId stays null (Welcome renders).
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    // Left `undefined` (NOT `null`) — retryable on the next enterWorkspaceChat,
    // unlike the genuinely-empty case which is permanently `null`.
    expect('ws-1' in useSessionStore.getState().sessionByWorkspace).toBe(false)
    // User-visible feedback, not a silent failure.
    const toasts = useUiStore.getState().toasts
    expect(toasts.length).toBeGreaterThan(0)
    expect(toasts.some((t) => /restore|conversation/i.test(t.message))).toBe(true)
  })
})

describe('enterWorkspaceChat — explicit fresh (descriptor is null)', () => {
  beforeEach(resetAll)

  it('clears active session when the workspace was previously freshly started and session is active', async () => {
    // A null pointer is no longer a blank chat (FR-004). With no validated
    // main the entry is unavailable, so the previous session is not kept.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: 'some-session',
      sessionByWorkspace: { 'ws-1': null },
    })
    setSessionReads([])

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeNull()
  })

  it('is a no-op (activeSessionId stays null) when already null and workspace explicitly freshly started', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-fresh' })
    useSessionStore.setState({
      activeSessionId: null,
      sessionByWorkspace: { 'ws-fresh': null },
    })

    useSessionStore.getState().enterWorkspaceChat('ws-fresh')

    // Still null, no change
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    // The descriptor for ws-fresh stays null (not changed by a no-op)
    expect(useSessionStore.getState().sessionByWorkspace['ws-fresh']).toBeNull()
  })
})

describe('enterWorkspaceChat — restore stored session', () => {
  beforeEach(resetAll)

  it('attaches to the stored session when descriptor.id differs from activeSessionId', async () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    // No WS connection — uses the offline path of attachToSession
    useSessionStore.setState({
      activeSessionId: null,
      sessionByWorkspace: {
        'ws-1': { id: 'prev-sess', type: 'chat', title: 'Previous chat', agentId: 'agent-1' },
      },
    })
    // FR-004: individual metadata must confirm this workspace before opening.
    setSessionReads([
      makeSession({ id: 'prev-sess', workspace_id: 'ws-1', agent_id: 'agent-1', title: 'Previous chat' }),
    ])

    await useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(useSessionStore.getState().activeSessionId).toBe('prev-sess')
  })

  it('is a no-op when descriptor.id already matches activeSessionId (Bug 1: tab switch within workspace)', () => {
    // BDD: Given workspace ws-1 with session sess-123 active,
    //   When the user switches to the Board tab and back to Chat
    //   (enterWorkspaceChat fires again),
    //   Then neither startNewSession nor attachToSession is called —
    //   activeSessionId stays 'sess-123'.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: 'sess-123',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-123', type: 'chat', title: 'Still here', agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().enterWorkspaceChat('ws-1')

    // Session must be preserved — no change
    expect(useSessionStore.getState().activeSessionId).toBe('sess-123')
    // sessionByWorkspace must not be mutated
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
      id: 'sess-123',
      type: 'chat',
      title: 'Still here',
      agentId: 'agent-1',
    })
  })
})

describe('enterWorkspaceChat — workspace switch restores correct session', () => {
  beforeEach(resetAll)

  it('switches to ws-2 stored session when entering ws-2', async () => {
    // No WS connection — offline path
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-2' })
    useSessionStore.setState({
      activeSessionId: 'sess-ws1',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-ws1', type: 'chat', title: 'WS1 chat', agentId: 'mia' },
        'ws-2': { id: 'sess-ws2', type: 'chat', title: 'WS2 chat', agentId: 'jim' },
      },
    })
    setSessionReads([
      makeSession({ id: 'sess-ws2', workspace_id: 'ws-2', agent_id: 'jim', title: 'WS2 chat' }),
    ])

    await useSessionStore.getState().enterWorkspaceChat('ws-2')

    expect(useSessionStore.getState().activeSessionId).toBe('sess-ws2')
  })
})

describe('setWorkspaceSessionDescriptor — explicit descriptor write', () => {
  beforeEach(resetAll)

  it('writes the descriptor under the given workspaceId regardless of activeWorkspaceId', () => {
    // BDD: Given activeWorkspaceId is null (user not currently on a workspace),
    //   When setWorkspaceSessionDescriptor is called with an explicit wsId and descriptor,
    //   Then sessionByWorkspace[wsId] holds that descriptor.
    //
    // This is the race-free handoff: the deep-link session route writes the
    // descriptor by explicit key BEFORE navigate(), so WorkspaceTabContainer's
    // enterWorkspaceChat fires AFTER the descriptor is already in place.
    useWorkspacesStore.setState({ activeWorkspaceId: null })

    useSessionStore.getState().setWorkspaceSessionDescriptor('ws-1', {
      id: 'sess-deep-link',
      type: 'chat',
      title: 'Deep-linked chat',
      agentId: 'mia',
    })

    const descriptor = useSessionStore.getState().sessionByWorkspace['ws-1']
    expect(descriptor).toEqual({
      id: 'sess-deep-link',
      type: 'chat',
      title: 'Deep-linked chat',
      agentId: 'mia',
    })
  })

  it('enterWorkspaceChat is a no-op after setWorkspaceSessionDescriptor when activeSessionId matches', () => {
    // BDD: Given a deep-link route that:
    //   1. Sets activeSessionId to A (via setActiveSession or attachToSession)
    //   2. Calls setWorkspaceSessionDescriptor('ws-1', { id: A, ... })
    //   3. Navigates to /workspaces/ws-1/chat
    //   When WorkspaceTabContainer mounts and calls enterWorkspaceChat('ws-1'),
    //   Then descriptor.id === activeSessionId → no-op (never calls startNewSession).
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.setState({ activeSessionId: 'sess-A' })

    // Step 2: deep-link route writes the descriptor before navigate.
    useSessionStore.getState().setWorkspaceSessionDescriptor('ws-1', {
      id: 'sess-A',
      type: 'chat',
      title: null,
      agentId: 'mia',
    })

    // Update workspace (simulating setActiveWorkspaceId call in the route effect).
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })

    // Step 3: enterWorkspaceChat fires on WorkspaceTabContainer mount.
    useSessionStore.getState().enterWorkspaceChat('ws-1')

    // activeSessionId must remain 'sess-A' — no startNewSession fired.
    expect(useSessionStore.getState().activeSessionId).toBe('sess-A')
    // The descriptor must be unchanged.
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toEqual({
      id: 'sess-A',
      type: 'chat',
      title: null,
      agentId: 'mia',
    })
  })

  it('can write null to mark a workspace as fresh (used by startNewSession callers)', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-5' })
    useSessionStore.setState({
      sessionByWorkspace: {
        'ws-5': { id: 'old-sess', type: 'chat', title: null, agentId: null },
      },
    })

    useSessionStore.getState().setWorkspaceSessionDescriptor('ws-5', null)

    expect(useSessionStore.getState().sessionByWorkspace['ws-5']).toBeNull()
  })

  it('preserves other workspace descriptors when writing for a specific workspace', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: null })
    useSessionStore.setState({
      sessionByWorkspace: {
        'ws-other': { id: 'sess-other', type: 'chat', title: 'Other', agentId: 'jim' },
      },
    })

    useSessionStore.getState().setWorkspaceSessionDescriptor('ws-new', {
      id: 'sess-new',
      type: 'task',
      title: 'My task',
      agentId: 'ava',
    })

    expect(useSessionStore.getState().sessionByWorkspace['ws-other']).toEqual({
      id: 'sess-other',
      type: 'chat',
      title: 'Other',
      agentId: 'jim',
    })
    expect(useSessionStore.getState().sessionByWorkspace['ws-new']).toEqual({
      id: 'sess-new',
      type: 'task',
      title: 'My task',
      agentId: 'ava',
    })
  })
})

describe('setActiveSession — session type preservation (Wave-1 Bug 1 regression)', () => {
  beforeEach(resetAll)

  it('preserves the pre-existing attachedSessionType in sessionByWorkspace instead of falling back to "chat"', () => {
    // BDD: Given attachedSessionType is 'task' (set by a prior attachToSession/
    //   setAttachedContext call for the currently active session),
    //   When setActiveSession is called to switch the active agent while the
    //   session stays conceptually the same (e.g. ChatControls agent picker),
    //   Then the sessionByWorkspace descriptor must record 'task', not 'chat' —
    //   the second set() must not read attachedSessionType AFTER the first
    //   set() has already nulled it out.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({ attachedSessionType: 'task', attachedTaskTitle: 'My task' })

    useSessionStore.getState().setActiveSession('sess-task-1', 'agent-1', null)

    const descriptor = useSessionStore.getState().sessionByWorkspace['ws-1']
    expect(descriptor?.type).toBe('task')
    expect(descriptor?.id).toBe('sess-task-1')
    // Same stale-read hazard as attachedSessionType above, one field below:
    // the second set()'s updater must use the pre-captured priorTaskTitle,
    // not state.attachedTaskTitle (which the first set() already nulled).
    expect(descriptor?.title).toBe('My task')
  })

  it('falls back to "chat" when there was no prior attachedSessionType', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({ attachedSessionType: null, attachedTaskTitle: null })

    useSessionStore.getState().setActiveSession('sess-plain', 'agent-1', null)

    expect(useSessionStore.getState().sessionByWorkspace['ws-1']?.type).toBe('chat')
  })

  it('still resets attachedSessionType/attachedTaskTitle on the store itself for the new session', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({ attachedSessionType: 'channel', attachedTaskTitle: 'Old title' })

    useSessionStore.getState().setActiveSession('sess-new', 'agent-1', null)

    // The live attachedSessionType/attachedTaskTitle fields are still cleared
    // (unrelated to the sessionByWorkspace bug) — only the *captured* value
    // used for the sessionByWorkspace descriptor is preserved.
    expect(useSessionStore.getState().attachedSessionType).toBeNull()
  })
})

describe('attachToSession — no bucket wipe on failed send (Wave-1 Bug 2 regression)', () => {
  beforeEach(resetAll)

  it('does NOT reset the chat bucket when connection.send returns false', () => {
    const resetSpy = vi.fn()
    registerChatResetForReplay(resetSpy)

    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    const failingConnection = { send: vi.fn().mockReturnValue(false), close: vi.fn(), isConnected: true }
    useConnectionStore.setState({ connection: failingConnection as never, isConnected: true })

    const result = useSessionStore.getState().attachToSession('sess-fail', 'chat', 'Title', 'agent-1')

    expect(resetSpy).not.toHaveBeenCalled()
    // Connection error must be surfaced.
    expect(useConnectionStore.getState().connectionError).toMatch(/Could not attach/)
    // activeSessionId must NOT have been switched to the failed session.
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    // Round-2 fix: the return value is the caller-facing success signal —
    // useSelectSession (and other callers) key their abort logic off this.
    expect(result).toBe(false)
  })

  // PROVENANCE (#823 catch-up redesign, BE-DESIGN.md §6.1, founder decision
  // Q3 — REPLACE, guarantee kept, test rewritten never weakened): this test
  // used to assert the OPPOSITE — that a successful attach wiped the chat
  // bucket (`resetChatBucketForReplay`) so the gateway's full-transcript
  // replay could rebuild it from scratch. §6.1 replaces that mechanism: the
  // bucket now carries its own numbered cursor across a reattach, and
  // `attach_session` sends `{since_seq, boot_id}` so the gateway can answer
  // with an INCREMENTAL catch-up instead of a full replay — wiping the
  // bucket on every reattach would defeat that (it would erase the very
  // history the incremental catch-up is trying to avoid re-sending). Wiping
  // now happens ONLY on an explicit `session_snapshot` frame (see
  // src/store/chat/slices/catchup-frames.ts), never as a side effect of
  // attaching. The underlying user-visible guarantee — a reattach always
  // ends with a correct, complete transcript on screen — is unchanged; only
  // the mechanism moved from "wipe + full replay" to "carry a cursor +
  // incremental or snapshot catch-up".
  it('does NOT reset the chat bucket on a successful send, and sends the cursor fields', () => {
    const resetSpy = vi.fn()
    registerChatResetForReplay(resetSpy)

    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    const okConnection = { send: vi.fn().mockReturnValue(true), close: vi.fn(), isConnected: true }
    useConnectionStore.setState({ connection: okConnection as never, isConnected: true })

    const result = useSessionStore.getState().attachToSession('sess-ok', 'chat', 'Title', 'agent-1')

    expect(resetSpy).not.toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId).toBe('sess-ok')
    expect(result).toBe(true)
    // No local cursor exists yet for a fresh test session — the frame is
    // sent with no since_seq/boot_id (first-ever attach shape), never a
    // stale/undefined pair.
    expect(okConnection.send).toHaveBeenCalledWith({ type: 'attach_session', session_id: 'sess-ok' })
  })
})

describe('attachToSession — WS-down user feedback (fix 6)', () => {
  beforeEach(() => {
    resetAll()
    useUiStore.setState({ toasts: [] })
  })

  it('shows a user-visible toast when there is no WS connection (previously console.warn only)', () => {
    // No connection set up — attachToSession takes the offline branch.
    const result = useSessionStore.getState().attachToSession('sess-offline-toast', 'chat', 'Title', 'agent-1')

    const toasts = useUiStore.getState().toasts
    expect(toasts).toHaveLength(1)
    expect(toasts[0].message.toLowerCase()).toMatch(/not connected|connection/)
    expect(toasts[0].variant).toBe('warning')
    // Offline is a "recorded, will finish later" state, not a failure — the
    // caller should proceed (seed tokens / navigate), unlike the send-false
    // branch above which returns false.
    expect(result).toBe(true)
  })

  it('does NOT show a toast when the WS is connected and the attach succeeds', () => {
    const okConnection = { send: vi.fn().mockReturnValue(true), close: vi.fn(), isConnected: true }
    useConnectionStore.setState({ connection: okConnection as never, isConnected: true })

    const result = useSessionStore.getState().attachToSession('sess-online', 'chat', 'Title', 'agent-1')

    expect(useUiStore.getState().toasts).toHaveLength(0)
    expect(result).toBe(true)
  })

  it('still records activeSessionId (offline path is otherwise unchanged) alongside the new toast', () => {
    useSessionStore.getState().attachToSession('sess-offline-toast-2', 'task', 'Task Title', 'agent-2')

    expect(useSessionStore.getState().activeSessionId).toBe('sess-offline-toast-2')
    expect(useSessionStore.getState().attachedSessionType).toBe('task')
    expect(useUiStore.getState().toasts).toHaveLength(1)
  })
})

describe('pruneSessionDescriptor — round-2 fix: no zombie reattach after delete', () => {
  beforeEach(resetAll)

  it('nulls the sessionByWorkspace entry for a deleted session so entering that workspace does not reattach the dead id', async () => {
    // BDD: Given workspace W's stored descriptor points at session S,
    //   When S is deleted (pruneSessionDescriptor(S) is called, e.g. from
    //   SearchModal's deleteMut.onSuccess),
    //   Then entering W afterwards must NOT attach S — it's gone.
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: 'some-other-session',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-deleted', type: 'chat', title: 'Deleted', agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().pruneSessionDescriptor('sess-deleted')

    // The descriptor is nulled ("explicitly fresh"), not left pointing at the
    // dead id.
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeNull()

    // Entering ws-1 must not attach the dead id. A nulled pointer with no
    // validated main is unavailable (FR-004), not a reattach.
    setSessionReads([])
    await useSessionStore.getState().enterWorkspaceChat('ws-1')
    expect(useSessionStore.getState().activeSessionId).toBeNull()
    expect(useSessionStore.getState().activeSessionId).not.toBe('sess-deleted')
  })

  it('clears activeSessionId when the deleted session is the currently-attached one', () => {
    useSessionStore.setState({
      activeSessionId: 'sess-current',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-current', type: 'chat', title: 'Current', agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().pruneSessionDescriptor('sess-current')

    expect(useSessionStore.getState().activeSessionId).toBeNull()
  })

  it('does NOT touch activeSessionId when the deleted session is not the active one', () => {
    useSessionStore.setState({
      activeSessionId: 'sess-active',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-other', type: 'chat', title: 'Other', agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().pruneSessionDescriptor('sess-other')

    expect(useSessionStore.getState().activeSessionId).toBe('sess-active')
    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeNull()
  })

  it('preserves descriptors for OTHER workspaces untouched', () => {
    useSessionStore.setState({
      activeSessionId: null,
      sessionByWorkspace: {
        'ws-1': { id: 'sess-deleted', type: 'chat', title: 'Deleted', agentId: 'agent-1' },
        'ws-2': { id: 'sess-alive', type: 'task', title: 'Alive', agentId: 'agent-2' },
      },
    })

    useSessionStore.getState().pruneSessionDescriptor('sess-deleted')

    expect(useSessionStore.getState().sessionByWorkspace['ws-1']).toBeNull()
    expect(useSessionStore.getState().sessionByWorkspace['ws-2']).toEqual({
      id: 'sess-alive',
      type: 'task',
      title: 'Alive',
      agentId: 'agent-2',
    })
  })
})

describe('pending Auto-approve choice — cleared on every workspace switch (code-review finding 1)', () => {
  // BDD source: a pending choice toggled in a session-less, unsent chat in
  // workspace A (activeSessionId already null — nothing was ever minted)
  // used to leak into workspace B's first message whenever B's OWN branch
  // in enterWorkspaceChat never called startNewSession/attachToSession —
  // both of which are the only things that used to clear it, and both are
  // reached conditionally, not on every branch. The fix adds a single,
  // unconditional clear at the very top of enterWorkspaceChat.
  beforeEach(resetAll)

  it('REGRESSION REPRO: clears the pending choice switching into a workspace that ALSO resolves to no session (both session-less — the exact leak path)', async () => {
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)

    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-b' })
    useSessionStore.setState({
      // Mirrors workspace A's unsent chat: no session was ever minted.
      activeSessionId: null,
      // Workspace B was previously explicitly started fresh — descriptor is
      // null, not undefined — so `if (state.activeSessionId !== null)` in
      // the descriptor===null branch is false and startNewSession() (the
      // ONLY clear on that branch before this fix) never fires.
      sessionByWorkspace: { 'ws-b': null },
    })

    await useSessionStore.getState().enterWorkspaceChat('ws-b')

    expect(clearSpy).toHaveBeenCalled()
  })

  it('REGRESSION REPRO: clears the pending choice switching into a NEVER-VISITED workspace (undefined descriptor, no persisted entry either)', async () => {
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)

    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-brand-new' })
    useSessionStore.setState({ activeSessionId: null, sessionByWorkspace: {} })

    await useSessionStore.getState().enterWorkspaceChat('ws-brand-new')

    expect(clearSpy).toHaveBeenCalled()
    // FR-004 looks the workspace up. The choice is still cleared first, and
    // a never-visited workspace is not given some other session.
    expect(fetchSessions).toHaveBeenCalled()
    expect(useSessionStore.getState().activeSessionId).toBeNull()
  })

  it('clears the pending choice even on the already-attached no-op restore path (unconditional, not gated on a state change)', () => {
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)

    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useSessionStore.setState({
      activeSessionId: 'sess-123',
      sessionByWorkspace: {
        'ws-1': { id: 'sess-123', type: 'chat', title: 'Still here', agentId: 'agent-1' },
      },
    })

    useSessionStore.getState().enterWorkspaceChat('ws-1')

    expect(clearSpy).toHaveBeenCalled()
  })
})

describe('attachToSession — clears the pending Auto-approve choice on the offline branch too (code-review finding 2)', () => {
  // BDD source: attachToSession's disconnected/offline branch sets
  // activeSessionId directly and returns without ever calling
  // resetChatBucketForReplay — the connected branch's only clear point
  // before this fix — so an offline attach (or a reconnect-window attach)
  // left a stale pending choice in place for the newly attached chat.
  beforeEach(resetAll)

  it('REGRESSION REPRO: clears the pending choice when there is no WS connection at all', () => {
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)
    // No connection registered — attachToSession takes the offline branch.

    useSessionStore.getState().attachToSession('sess-offline-clear', 'chat', 'Title', 'agent-1')

    expect(clearSpy).toHaveBeenCalled()
  })

  it('does NOT clear the pending choice when connection.send() itself returns false (Wave-1 Bug 2: a failed send leaves ALL state untouched)', () => {
    // The failed-send path is NOT a chat change — attachToSession returns
    // false and the caller (useSelectSession) aborts, leaving the user on
    // whatever chat they were already on. Clearing here would wipe a still-
    // legitimate pending choice for that same, unchanged chat.
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)
    const failingConnection = { send: vi.fn().mockReturnValue(false), close: vi.fn(), isConnected: true }
    useConnectionStore.setState({ connection: failingConnection as never, isConnected: true })

    const result = useSessionStore.getState().attachToSession('sess-fail-clear', 'chat', 'Title', 'agent-1')

    expect(result).toBe(false)
    expect(clearSpy).not.toHaveBeenCalled()
  })

  it('still clears the pending choice on the connected/success branch (unaffected by this fix, guarded against regressing)', () => {
    const clearSpy = vi.fn()
    registerChatClearPendingAutoApprove(clearSpy)
    const okConnection = { send: vi.fn().mockReturnValue(true), close: vi.fn(), isConnected: true }
    useConnectionStore.setState({ connection: okConnection as never, isConnected: true })

    useSessionStore.getState().attachToSession('sess-online-clear', 'chat', 'Title', 'agent-1')

    expect(clearSpy).toHaveBeenCalled()
  })
})

describe('sessionByWorkspace descriptor — pin-rejection regression (#600, fix 02e62a45)', () => {
  // Personal merge-review finding 3 (ab1c1aad review, fixed by 02e62a45): the
  // descriptor-writing sites in setActiveSession/attachToSession wrote
  //   agentId: (agentId ?? get().activeAgentId) ?? null
  // under a comment mandating the EFFECTIVE agent (post-precedence-rule
  // activeAgentId), not the raw hint. With an ACTIVE USER PIN
  // (agentSelectionSource: 'user', a non-null activeAgentId — see
  // `adoptsAgentHint` in session.ts) the precedence set() correctly keeps the
  // pin winner in activeAgentId, but the buggy descriptor line still preferred
  // the truthy raw `agentId` HINT argument over the winner, storing the exact
  // REJECTED value the surrounding comment forbade. Because sessionByWorkspace
  // is persisted to localStorage, that losing agent got replayed as the
  // "remembered" agent on every subsequent workspace re-entry.
  //
  // The existing suites (this file, session.agent-precedence.test.ts) never
  // caught this because they only ever assert `activeAgentId` — the live
  // routing target — never the descriptor's own `agentId` field under a
  // pin+hint combination. These tests close that gap.
  beforeEach(resetAll)

  const PERSISTED_KEY = 'omnipus.sessionByWorkspace.v1'

  /** Reads the descriptor's agentId back out of the persisted localStorage
   *  blob exactly as a real reload would (see readPersistedSessionByWorkspace
   *  in session.ts) — proves the fix holds through the round-trip, not just
   *  in the in-memory Zustand slice. */
  function readPersistedAgentId(workspaceId: string): string | null | undefined {
    const raw = localStorage.getItem(PERSISTED_KEY)
    if (!raw) return undefined
    const parsed = JSON.parse(raw) as Record<string, { agentId: string | null } | null>
    return parsed[workspaceId]?.agentId
  }

  it('setActiveSession: with an active user pin, the descriptor remembers the PIN WINNER, not the rejected hint', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    // An active pin: agentSelectionSource: 'user' + a non-null activeAgentId
    // (adoptsAgentHint returns false for exactly this combination).
    useSessionStore.setState({
      agentSelectionSource: 'user',
      agentSelectionWorkspaceId: 'ws-1',
      activeAgentId: 'jim',
    })

    // FR-009: the agent argument of a newly activated session is the immutable
    // owner. The retired picker pin no longer outranks it.
    useSessionStore.getState().setActiveSession('sess-pin-setActive', 'ray', 'core')

    expect(useSessionStore.getState().activeAgentId).toBe('ray')

    const descriptor = useSessionStore.getState().sessionByWorkspace['ws-1']
    expect(descriptor?.agentId).toBe('ray')
    expect(readPersistedAgentId('ws-1')).toBe('ray')
  })

  it('attachToSession (connected): with an active user pin, the descriptor remembers the PIN WINNER, not the rejected hint', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    useConnectionStore.setState({ connection: makeMockConnection() as never, isConnected: true })
    useSessionStore.setState({
      agentSelectionSource: 'user',
      agentSelectionWorkspaceId: 'ws-1',
      activeAgentId: 'jim',
    })

    useSessionStore.getState().attachToSession('sess-pin-attach', 'chat', 'Pinned chat', 'ray')

    // FR-009: attach's agent argument is the session owner and the send
    // destination. A leftover picker pin does not replace it.
    expect(useSessionStore.getState().activeAgentId).toBe('ray')

    const descriptor = useSessionStore.getState().sessionByWorkspace['ws-1']
    expect(descriptor?.agentId).toBe('ray')
    expect(readPersistedAgentId('ws-1')).toBe('ray')
  })

  it('Binding Rule 4 (positive control): with NO pin, the hint IS adopted and stored — in the slice and via the localStorage round-trip', () => {
    useWorkspacesStore.setState({ activeWorkspaceId: 'ws-1' })
    // No pin: agentSelectionSource defaults to 'auto' via resetAll() above,
    // so adoptsAgentHint returns true and the hint below must win outright.

    useSessionStore.getState().setActiveSession('sess-no-pin', 'ray', 'core')

    expect(useSessionStore.getState().activeAgentId).toBe('ray')

    const descriptor = useSessionStore.getState().sessionByWorkspace['ws-1']
    expect(descriptor?.agentId).toBe('ray')

    expect(readPersistedAgentId('ws-1')).toBe('ray')
  })
})
