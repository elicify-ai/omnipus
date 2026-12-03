// notificationTargets.ts — the screen-side vocabulary shared by the
// notification centre, the pop-up host and the preferences screens
// (notifications spec §6, §7.6, §10.1, §1.6 O-6).
//
// Wire types come only from the generated contract (Hard Constraint #8).

import type { useNavigate } from '@tanstack/react-router'

import type { NotificationKind } from '@/lib/api/generated/openapi-types'
import type { Notification, NotificationTarget } from '@/lib/api/generated/asyncapi-types'
import { fetchAgent, fetchSessionDetail } from '@/lib/api'
import { isApiError } from '@/lib/api-error'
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
} as const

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
  check().then(
    () => go(),
    (err: unknown) => {
      if (isApiError(err) && err.status === 404) {
        useUiStore.getState().addToast({ message: gone, variant: 'error' })
        return
      }
      go()
    },
  )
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
    case 'task':
    case 'plan': {
      const workspaceId = target.workspace_id
      const objectId = target.screen === 'task' ? target.task_id : target.plan_id
      if (!workspaceId || !objectId) return false
      // §7.6 lines 692-693: the destination checks the task or plan and says
      // "This task/plan no longer exists." (useNotificationTaskFocus).
      useUiStore.getState().setNotificationTaskFocus(
        target.screen === 'task' ? { workspaceId, taskId: objectId } : { workspaceId, planId: objectId },
      )
      leaveOverlaySidebar()
      void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId }, search: { panel: 'tasks' } })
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
      if (!workspaceId || !path) return false
      leaveOverlaySidebar()
      void navigate({ to: '/workspaces/$workspaceId/chat', params: { workspaceId } })
      // Loaded on demand: the Library opener pulls in the panel registry,
      // which the centre and the pop-up host do not otherwise need.
      void import('@/components/library/openLibraryAt').then(({ openLibraryAt }) => {
        openLibraryAt({ workspaceId, path })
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
