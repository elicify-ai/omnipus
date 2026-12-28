// useTaskWebsiteLogins — which website logins a task may use when it runs by
// itself: the list of the agent's current
// logins, the person's ticks, and what a save has to send.
//
// The list and the task are read at different moments. The loaded list decides:
// an approved login it no longer shows as current has ended. The task's own
// "not valid" doesn't prove that, because it also stands there while the
// encrypted store can't be read. A login that has ended is never sent, because
// the server would refuse the whole save.
import { useState } from 'react'
import { useIsMutating, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import type { TaskApprovedLogin } from '@/lib/api/generated/openapi-types'
import { listSecrets, secretsQueryKeys, type Task, type TaskUpdateRequest } from '@/lib/api'
import { useQueryRefreshFailed } from '@/hooks/useQueryRefreshFailed'

const NO_APPROVALS: TaskApprovedLogin[] = []

/** The contract's limit for approved_login_references. */
export const MAX_TASK_LOGINS = 20

/** What a task screen hands to a save, under one key: the task can be closed and
    opened again, also on another screen, while the save still runs. */
export interface TaskSave { // not-wire-format: a running save on the screen; data alone is sent
  id: string
  data: TaskUpdateRequest
}
export const TASK_SAVE_KEY = ['task-save'] as const

/** Every save of the logins sends the complete list, and a new agent ends it. */
export function touchesWebsiteLogins(data: TaskUpdateRequest): boolean {
  return 'approved_login_references' in data || 'agent_id' in data
}

/** True while a save that touches this task's logins runs, whoever started it. */
export function useTaskLoginsBeingSaved(taskId: string | undefined): boolean {
  return useIsMutating({
    mutationKey: TASK_SAVE_KEY,
    predicate: ({ state }) => {
      const save = state.variables as TaskSave | undefined
      return save !== undefined && save.id === taskId && touchesWebsiteLogins(save.data)
    },
  }) > 0
}

/** Puts the saved task into the loaded lists, so that no screen starts from the old one. */
export function showSavedTask(client: QueryClient, saved: Task): void {
  client.setQueriesData<Task[]>(
    // The lists only: a task's runs and sub-tasks have its ID in second place.
    { queryKey: ['tasks'], predicate: ({ queryKey }) => queryKey.length === 2 && typeof queryKey[1] === 'object' },
    (list) => list?.map((task) => (task.id === saved.id ? saved : task)),
  )
}

export interface TaskWebsiteLoginsSource {
  /** The agent chosen now; empty when none is. */
  agentId: string
  /** The agent the task is saved with; approvals belong to it. */
  savedAgentId: string
  workspaceId: string
  approved?: TaskApprovedLogin[]
  /** False while the screen that shows the field is closed. */
  enabled: boolean
}

export interface TaskWebsiteLoginRow {
  reference: string
  site: string
  label: string
  username?: string
  /** ended: replaced or deleted since it was approved; lost: since it was ticked here. */
  state: 'current' | 'ended' | 'lost'
  ticked: boolean
}

type Choice = Pick<TaskWebsiteLoginRow, 'reference' | 'site' | 'label' | 'username'>

export function useTaskWebsiteLogins({ agentId, savedAgentId, workspaceId, approved = NO_APPROVALS, enabled }: TaskWebsiteLoginsSource) {
  const queryClient = useQueryClient()
  // Opening the field always asks again: a login may have been replaced since.
  const query = useQuery({
    queryKey: secretsQueryKeys.list(),
    queryFn: listSecrets,
    staleTime: 0,
    enabled: enabled && agentId !== '',
  })
  const refreshFailed = useQueryRefreshFailed(secretsQueryKeys.list())
  // null: the person has changed nothing, the task's own approvals show.
  const [draft, setDraft] = useState<Choice[] | null>(null)
  const [ticksLost, setTicksLost] = useState(false)

  const loaded = query.data?.filter((entry) => entry.kind === 'website_login')
  const currentReferences = loaded && new Set(loaded.filter((entry) => entry.state === 'selected').map((entry) => entry.reference))
  const hasEnded = (login: TaskApprovedLogin) =>
    currentReferences === undefined ? !login.valid : !currentReferences.has(login.reference)

  const ended = approved.filter(hasEnded)
  const endedReferences = new Set(ended.map((login) => login.reference))
  const savedTicks: Choice[] = approved.filter((login) => !hasEnded(login))
  const isUsable = (reference: string) =>
    !endedReferences.has(reference) && (currentReferences === undefined || currentReferences.has(reference))
  const ticked = (draft ?? (agentId === savedAgentId ? savedTicks : [])).filter((login) => isUsable(login.reference))
  const tickedReferences = ticked.map((login) => login.reference)
  // Ticked here, then replaced or deleted before it was saved.
  const lost = (draft ?? []).filter((login) => !isUsable(login.reference) && !endedReferences.has(login.reference))

  const endedRows: TaskWebsiteLoginRow[] = (agentId === savedAgentId ? ended : []).map((login) => ({
    reference: login.reference,
    site: login.site,
    label: login.label,
    username: loaded?.find((entry) => entry.reference === login.reference)?.username,
    state: 'ended',
    ticked: false,
  }))
  const lostRows: TaskWebsiteLoginRow[] = lost.map((login) => ({ ...login, state: 'lost', ticked: false }))
  const currentRows: TaskWebsiteLoginRow[] = (loaded ?? [])
    .filter((entry) =>
      entry.state === 'selected' && entry.owner?.agent_id === agentId && entry.owner.workspace_id === workspaceId
      && !endedReferences.has(entry.reference))
    .map((entry) => ({
      reference: entry.reference,
      site: entry.site ?? '',
      label: entry.label ?? '',
      username: entry.username,
      state: 'current',
      ticked: tickedReferences.includes(entry.reference),
    }))

  const sameAsSaved = ticked.length === savedTicks.length
    && savedTicks.every((login) => tickedReferences.includes(login.reference))

  return {
    agentChosen: agentId !== '',
    isLoading: query.isPending,
    loadFailed: query.isError && query.data === undefined,
    refreshFailed,
    rows: [...endedRows, ...lostRows, ...currentRows],
    ticksLost,
    /** A ticked login is gone: the person has to choose again before a save. */
    mustChooseAgain: lost.length > 0,
    limitReached: ticked.length >= MAX_TASK_LOGINS,
    /** The list a save has to send; undefined when nothing changed. */
    changedReferences: sameAsSaved ? undefined : tickedReferences,
    /** Ticks or unticks one login and returns the complete new list. */
    toggle: (reference: string, tick: boolean): string[] => {
      const row = currentRows.find((other) => other.reference === reference)
      const next = tick && row ? [...ticked, row] : ticked.filter((other) => other.reference !== reference)
      // The new version of a lost login takes its place.
      const stillLost = lost.filter((other) => !tick || other.site !== row?.site || other.label !== row.label)
      setDraft([...stillLost, ...next])
      if (tick) setTicksLost(false)
      return next.map((other) => other.reference)
    },
    /** Takes a lost login off the list. */
    removeLost: (reference: string) => setDraft((now) => now?.filter((other) => other.reference !== reference) ?? null),
    /** Approvals belong to the agent: another one starts without any. */
    agentChanged: () => {
      if (ticked.length > 0) setTicksLost(true)
      setDraft([])
    },
    /** The task's saved approvals show again; the "choose again" line stays. */
    adoptSaved: () => setDraft(null),
    /** Back to what the task is saved with. */
    reset: () => {
      setDraft(null)
      setTicksLost(false)
    },
    reload: () => queryClient.invalidateQueries({ queryKey: secretsQueryKeys.list() }),
  }
}

export type TaskWebsiteLoginsState = ReturnType<typeof useTaskWebsiteLogins>
