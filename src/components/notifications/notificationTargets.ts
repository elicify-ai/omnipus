// notificationTargets.ts — the screen-side vocabulary shared by the
// notification centre, the pop-up host and the preferences screens
// (notifications spec §6, §7.6, §10.1, §1.6 O-6).
//
// Wire types come only from the generated contract (Hard Constraint #8).

import type { useNavigate } from '@tanstack/react-router'

import type { NotificationKind } from '@/lib/api/generated/openapi-types'
import type { Notification, NotificationTarget } from '@/lib/api/generated/asyncapi-types'
import { fetchAgent, fetchKnowledgeBaseInfo, fetchSessionDetail, fetchTaskRuns } from '@/lib/api'
import { isApiError } from '@/lib/api-error'
import { getAccountEpoch } from '@/lib/accountEpoch'
import { useUiStore } from '@/store/ui'
import { isSidebarOverlayOpen, useSidebarStore } from '@/store/sidebar'

export type NotificationCategory = Notification['category']

/** §6 "Event (centre label)" column, one label per kind. */
export const KIND_LABEL: Record<NotificationKind, string> = {
  approval_requested: 'Agent needs your approval',
  question_asked: 'Agent asked a question and is waiting',
  goal_paused: 'Goal paused — waiting for you or blocked',
  task_started: 'Task or plan started',
  task_finished: 'Task or plan finished (not scheduled)',
  task_failed: 'Task or plan failed',
  schedule_finished: 'Scheduled task finished',
  schedule_failed: 'Scheduled task failed',
  goal_reached: 'Goal reached',
  goal_given_up: 'Goal given up',
  provider_unreachable: 'Provider unreachable (network failure)',
  provider_error: 'Provider returned an error (API failure)',
  provider_quota_exhausted: 'Provider balance or quota exhausted',
  provider_rate_limited: 'Provider rate limit hit',
  provider_connections_failing: 'Connections to AI providers are failing',
  connection_restored: 'Provider connection restored',
  resources_low: 'System resources low (memory, disk)',
  concurrency_reduced: 'Concurrency limit reduced because resources are low',
  knowledge_drift: 'Knowledge base search index rebuilt after drift',
  // Kept until landing 2 (D68, spec §1.6 Out). It has no preference row, so
  // this label is never shown in Settings; the centre shows the entry's own title.
  stop_notice: 'Stop did not fully take effect',
}

/** §8.6 filter order and names. */
export const CATEGORY_ORDER: NotificationCategory[] = ['needs_you', 'tasks_plans', 'system_wide']

export const CATEGORY_LABEL: Record<NotificationCategory, string> = {
  needs_you: 'Needs you',
  tasks_plans: 'Tasks & plans',
  system_wide: 'System-wide',
}

type Navigate = ReturnType<typeof useNavigate>

/** §10.1 Action: the one main action a pop-up offers for its target. */
export function targetActionLabel(target: NotificationTarget, severity: Notification['severity']): string {
  if (target.screen === 'providers_settings' || target.screen === 'performance_settings') return 'Open settings'
  if (target.screen === 'chat' && severity === 'needs_you') return 'Review'
  return 'Open'
}

/** §7.6 "When the target is gone" texts for the targets checked before moving. */
export const GONE_TEXT = {
  chat: 'This chat no longer exists.',
  agent: 'This agent no longer exists.',
  knowledge_base: 'This knowledge base is no longer available here.',
} as const

/** Thrown by a target check when the object is there but is not the one the
 * entry named (a different collection at the same path, §7.6 line 697). */
class TargetGoneError extends Error {
  constructor() {
    super('notification target is gone')
    this.name = 'TargetGoneError'
  }
}

function isGone(err: unknown): boolean {
  return err instanceof TargetGoneError || (isApiError(err) && err.status === 404)
}

/**
 * Visual check rerun M4: on a narrow screen the sidebar is an overlay; leaving
 * for a target closes it, as the sidebar's own links do. A docked sidebar on a
 * wide screen stays.
 */
function leaveOverlaySidebar(): void {
  if (isSidebarOverlayOpen()) useSidebarStore.getState().close()
}

/**
 * §7.6 line 691 / 694: a chat or agent target is loaded first, through the
 * normal authenticated call. A 404 says "This … no longer exists." and stays
 * on the current screen; any other outcome moves on, and the destination
 * shows its own load error if the call fails there too.
 */
function openAfterCheck(check: () => Promise<unknown>, gone: string, go: () => void): void {
  // #1604 S1: a check that answers after its user signed out moves nobody.
  const account = getAccountEpoch()
  check().then(
    () => {
      if (getAccountEpoch() === account) go()
    },
    (err: unknown) => {
      if (getAccountEpoch() !== account) return
      if (isGone(err)) {
        useUiStore.getState().addToast({ message: gone, variant: 'error' })
        return
      }
      go()
    },
  )
}

/** The workspace Tasks panel with this task or plan opened (lines 692-693):
 * the destination checks it and says "This task/plan no longer exists." */
function openTaskOrPlan(focus: { workspaceId: string; taskId: string } | { workspaceId: string; planId: string }, navigate: Navigate): void {
  useUiStore.getState().setNotificationTaskFocus(focus)
  leaveOverlaySidebar()
  void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId: focus.workspaceId }, search: { panel: 'tasks' } })
}

/**
 * §7.6 line 692, review gate U7: a task target that names a run opens that
 * run (its chat, as the task's Run history "Open in Chat" does). The run is
 * looked up in the task's run history first; when the run or its chat is
 * gone, the task opens without the run. Any other failure of the lookup also
 * opens the task, whose screen shows its own load state.
 */
function openTaskRun(workspaceId: string, taskId: string, runId: string, sessionId: string, navigate: Navigate): void {
  // #1604 S1: lookups that answer after their user signed out move nobody.
  const account = getAccountEpoch()
  const sameUser = () => getAccountEpoch() === account
  const openTask = () => {
    if (sameUser()) openTaskOrPlan({ workspaceId, taskId }, navigate)
  }
  const openRun = () => {
    if (!sameUser()) return
    leaveOverlaySidebar()
    void navigate({ to: '/sessions/$sessionId', params: { sessionId } })
  }
  // Round 9 N3: only a gone run (not in the task's run history, its chat
  // 404, or the task itself 404, where the Tasks panel then says "This task
  // no longer exists.") falls back to the task, as §7.6 line 692 allows. Any
  // other failure (a 500, the network) is not "gone": the run's chat opens
  // and its screen shows its own load error, as for a chat target (line 691,
  // openAfterCheck), so the failure stays visible.
  const onLookupFailed = (err: unknown) => (isGone(err) ? openTask() : openRun())
  fetchTaskRuns(taskId).then((runs) => {
    if (!runs.some((r) => r.run_id === runId)) return openTask()
    fetchSessionDetail(sessionId).then(openRun, onLookupFailed)
  }, onLookupFailed)
}

/**
 * Navigate to a notification's §7.6 target. Ids are taken only from the
 * generated target fields, never parsed from text. Returns false when the
 * target lacks an id its screen requires (§7.6 "Required ids"), in which case
 * nothing moves. A chat or agent target moves only after its check (above),
 * so the move itself happens later.
 */
export function openNotificationTarget(target: NotificationTarget, navigate: Navigate): boolean {
  switch (target.screen) {
    case 'chat': {
      const sessionId = target.session_id
      if (!sessionId) return false
      openAfterCheck(() => fetchSessionDetail(sessionId), GONE_TEXT.chat, () => {
        leaveOverlaySidebar()
        void navigate({ to: '/sessions/$sessionId', params: { sessionId } })
      })
      return true
    }
    case 'task': {
      const workspaceId = target.workspace_id
      const taskId = target.task_id
      if (!workspaceId || !taskId) return false
      if (target.run_id && target.session_id) {
        openTaskRun(workspaceId, taskId, target.run_id, target.session_id, navigate)
      } else {
        openTaskOrPlan({ workspaceId, taskId }, navigate)
      }
      return true
    }
    case 'plan': {
      const workspaceId = target.workspace_id
      const planId = target.plan_id
      if (!workspaceId || !planId) return false
      openTaskOrPlan({ workspaceId, planId }, navigate)
      return true
    }
    case 'agent': {
      const agentId = target.agent_id
      if (!agentId) return false
      openAfterCheck(() => fetchAgent(agentId), GONE_TEXT.agent, () => {
        leaveOverlaySidebar()
        useUiStore.getState().openEditAgentSlideOver(agentId)
      })
      return true
    }
    case 'providers_settings':
      leaveOverlaySidebar()
      void navigate({ to: '/settings', search: { tab: 'providers', provider: target.provider_id } })
      return true
    case 'performance_settings':
      leaveOverlaySidebar()
      void navigate({ to: '/settings', search: { tab: 'performance' } })
      return true
    case 'knowledge_base': {
      const workspaceId = target.workspace_id
      const path = target.root_path
      const collectionId = target.collection_id
      if (!workspaceId || !path || !collectionId) return false
      // §7.6 line 697, review gate U9: the knowledge base at that path must
      // still be the collection the entry named. A 404, an ordinary folder or
      // another collection says "This knowledge base is no longer available
      // here." and stays.
      const check = () =>
        fetchKnowledgeBaseInfo(workspaceId, path).then((info) => {
          if (!info.is_knowledge_base || info.collection_id !== collectionId) throw new TargetGoneError()
        })
      openAfterCheck(check, GONE_TEXT.knowledge_base, () => {
        leaveOverlaySidebar()
        void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId } })
        // Loaded on demand: the Library opener pulls in the panel registry,
        // which the centre and the pop-up host do not otherwise need.
        void import('@/components/library/openLibraryAt').then(({ openLibraryAt }) => {
          openLibraryAt({ workspaceId, path })
        })
      })
      return true
    }
  }
}

const SESSION_ROUTE = /^\/sessions\/([^/]+)\/?$/
const WORKSPACE_CHAT_ROUTE = /^\/workspaces\/[^/]+\/chat\/?$/

/**
 * §1.6 O-6 / D70 — "that chat is open and visible". The chat screen shows
 * `sessionId` (the open-session state, narrowed by the current route because
 * `activeSessionId` stays set on non-chat screens) and the document is
 * visible. `pathname` is undefined when no router is mounted; the open-session
 * state alone then decides.
 */
export function isChatOpenAndVisible(
  sessionId: string,
  activeSessionId: string | null | undefined,
  pathname: string | undefined,
  visibilityState: DocumentVisibilityState,
): boolean {
  if (visibilityState !== 'visible') return false
  if (activeSessionId !== sessionId) return false
  if (pathname === undefined) return true
  const sessionMatch = SESSION_ROUTE.exec(pathname)
  if (sessionMatch) return decodeURIComponent(sessionMatch[1]) === sessionId
  return WORKSPACE_CHAT_ROUTE.test(pathname)
}

/** Compact relative time for a row (§8.6 "relative time"). */
export function relativeTime(ms: number, now: number = Date.now()): string {
  const diff = now - ms
  const sec = Math.floor(diff / 1000)
  if (sec < 60) return 'just now'
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  const day = Math.floor(hr / 24)
  if (day < 7) return `${day}d ago`
  return new Date(ms).toLocaleDateString()
}
