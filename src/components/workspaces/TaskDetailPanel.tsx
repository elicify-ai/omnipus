import { useState, useEffect, useRef } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import {
  fetchAgents,
  buildTaskAssigneeItems,
  fetchSubtasks,
  fetchTasks,
  fetchPlans,
  fetchTaskEvidence,
  fetchTaskVerdicts,
  updateTask,
  deleteTask,
  setTaskDependencies,
  stopTaskGoalLoop,
  runTaskNow,
  isApiError,
  getErrorMessage,
  tasksQueryKeys,
  plansQueryKeys,
  taskEvidenceQueryKeys,
  taskVerdictsQueryKeys,
} from '@/lib/api'
import type { Task, TaskUpdateRequest, AcceptanceCriterion } from '@/lib/api'
import { TagInput } from '@/components/workspaces/TagInput'
import { AskBeforeStepsField } from '@/components/workspaces/AskBeforeStepsField'
import { TaskWebsiteLogins } from '@/components/workspaces/TaskWebsiteLogins'
import {
  TASK_SAVE_KEY, showSavedTask, touchesWebsiteLogins, useTaskLoginsBeingSaved, useTaskWebsiteLogins, type TaskSave,
} from '@/components/workspaces/useTaskWebsiteLogins'
import { JoinMemberCheckbox, WriteSetField } from '@/components/workspaces/PlanMemberFields'
import { AcceptanceCriteriaEditor } from '@/components/workspaces/AcceptanceCriteriaEditor'
import { DefinitionOfDoneEditor } from '@/components/workspaces/DefinitionOfDoneEditor'
import { CriteriaVerdictList } from '@/components/workspaces/CriteriaVerdictList'
import { useAuthStore } from '@/store/auth'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { SmartSelect } from '@/components/ui/smart-select'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { DateTimePicker } from '@/components/ui/date-time-picker'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Badge } from '@/components/ui/badge'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Checkbox } from '@/components/ui/checkbox'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { AutoSaveIndicator } from '@/components/ui/AutoSaveIndicator'
import type { AutoSaveStatus } from '@/hooks/useAutoSave'
import { canDropTransition } from '@/components/workspaces/BoardView'
import { useUiStore } from '@/store/ui'
import { useWorkspaceTeamIds } from '@/hooks/useWorkspaceTeamIds'
import { TaskChecklistField } from '@/components/workspaces/TaskChecklistField'
import { TaskResultField } from '@/components/workspaces/TaskResultField'
import { OpenInChatButton } from '@/components/workspaces/OpenInChatButton'
import { TaskRunsList } from '@/components/workspaces/TaskRunsList'
import { TaskActivityChip } from '@/components/workspaces/TaskActivityChip'
import { StatusBadge } from '@/components/workspaces/StatusBadge'
import { STATUS_OPTIONS } from '@/components/workspaces/taskStatusConfig'
import { isTaskCancelled, taskDisplayLabel } from '@/lib/statusColors'
import { formatDateTime } from '@/lib/dateFormat'
import {
  Play,
  Stop,
  Copy,
  PencilSimple,
  Check,
  Robot,
  X,
  ArrowCounterClockwise,
  Trash,
  CaretDown,
  CalendarBlank,
} from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import {
  datetimeLocalToIso,
  datetimeLocalToDate,
  dateToDatetimeLocal,
  isScheduledTrigger,
  scheduledTriggerSummary,
} from '@/components/workspaces/taskFormFields'
import { activeWorkspacesQueryOptions } from '@/lib/workspaceQueries'

// ── Status config ──────────────────────────────────────────────────────────────
// STATUS_OPTIONS lives in taskStatusConfig.ts — single source of truth shared
// with TaskRunStatusField (the calendar's read-only status badge). See that
// file for details. `statusOptionTextClass` below stays local to THIS file
// (rather than living in taskStatusConfig.ts alongside STATUS_OPTIONS): the
// design-system static scanners (`scripts/design-system-locks/{typography,
// spacing,ts-colors}.mjs`) cannot resolve a class-returning function across a
// module boundary, only a literal `switch` in the same file as its JSX call
// site (`items={STATUS_OPTIONS.filter(...).map(...)}` below) — same
// literal-per-branch shape as `PriorityBadge.tsx` and `StatusBadge.tsx`.
function statusOptionTextClass(status: Task['status']): string {
  const fallback = 'text-[color:var(--status-inbox-foreground)]'
  if (status === 'inbox') return fallback
  if (status === 'next') return 'text-[color:var(--status-next-foreground)]'
  if (status === 'in_progress') return 'text-[color:var(--status-in-progress-foreground)]'
  if (status === 'blocked') return 'text-[color:var(--status-blocked-foreground)]'
  if (status === 'done') return 'text-[color:var(--status-done-foreground)]'
  if (status === 'failed') return 'text-[color:var(--status-failed-foreground)]'
  return fallback
}

const PRIORITY_CONFIG: Record<number, { label: string; color: string }> = {
  1: { label: 'P1 — Critical',  color: 'text-[color:var(--color-error)]' },
  2: { label: 'P2 — High',      color: 'text-[color:var(--color-warning)]' },
  3: { label: 'P3 — Medium',    color: 'text-[color:var(--color-warning)]' },
  4: { label: 'P4 — Low',       color: 'text-[color:var(--color-accent)]' },
  5: { label: 'P5 — Minimal',   color: 'text-[var(--color-muted)]' },
}

// ── Props ──────────────────────────────────────────────────────────────────────

interface TaskDetailPanelProps {
  task: Task | null
  onClose: () => void
  onTaskSelect?: (task: Task) => void
  /** @deprecated Kept for callers that used the old two-mode API; ignored — all tasks use the unified type now. */
  taskMode?: string
}

// ── Component ──────────────────────────────────────────────────────────────────

export function TaskDetailPanel({ task, onClose, onTaskSelect }: TaskDetailPanelProps) {
  const { addToast } = useUiStore()
  const username = useAuthStore((s) => s.username)
  const queryClient = useQueryClient()

  const [editingPrompt, setEditingPrompt] = useState(false)
  const [promptDraft, setPromptDraft] = useState('')
  // GOAL-FR-058 — the title becomes editable in the panel, following the
  // same click-to-edit/autosave pattern the Prompt field already uses.
  const [editingTitle, setEditingTitle] = useState(false)
  const [titleDraft, setTitleDraft] = useState('')
  const [titleError, setTitleError] = useState('')
  // D-C — the uniform edit gate: an edit that would leave the task with no
  // acceptance criteria, or no definition-of-done item, is refused here
  // (blocked autosave + a stated reason), matching FR-047's HTTP 400 on the
  // update path. There is no Save button on this panel, so the refusal is
  // simply "the autosave never fires."
  const [criteriaError, setCriteriaError] = useState('')
  const [dodError, setDodError] = useState('')
  const [confirmDelete, setConfirmDelete] = useState(false)
  // Inline field errors — surfaced instead of silently discarding invalid input.
  // (No inline trigger-time error here: operator ruling 2026-08-07 made
  // `once` schedule editing calendar-only, same as every/recurring — the
  // panel no longer owns a trigger-time input that could fail to parse. The
  // calendar editor (CalendarEventSlideOver) owns that validation now.)
  const [dueError, setDueError] = useState('')
  const [statusError, setStatusError] = useState('')
  // E-10 (live UAT): a rejected dependency PUT (most often the
  // blocked_by-cycle guard) used to only toast — the checkbox visually
  // never applied (blockedBy renders from `task.blocked_by`, the server's
  // own value, not an optimistic draft — see handleToggleDep below) and
  // there was no reason on screen for why. This is the inline echo of that
  // rejection, next to the "Depends on" field it belongs to.
  const [depError, setDepError] = useState('')
  // DateTimePicker is fully controlled (value/onChange) — day, hour, and minute
  // picks each fire a separate onChange that must compose on top of the prior
  // pick, so this holds the in-progress edit and is re-synced from the task
  // whenever the server value changes (e.g. after a successful autosave PATCH).
  const [dueDraft, setDueDraft] = useState<Date | null>(datetimeLocalToDate(task?.due))
  // Autosave indicator — every field change fires an immediate mutation; this
  // mirrors the AgentProfile / Gateway pattern so the user sees Saving…/Saved.
  const [saveStatus, setSaveStatus] = useState<AutoSaveStatus>('idle')
  const [saveError, setSaveError] = useState<string | undefined>(undefined)

  // Resync everything EXCEPT the due draft when the task's identity
  // (id/prompt/workspace_id) actually changes — i.e. a different task was
  // selected, or the prompt was saved elsewhere. Deliberately NOT keyed on
  // task?.due: a due autosave PATCH invalidates the tasks query, which hands
  // this component a new `task` object with the SAME id/prompt/workspace_id —
  // if this effect also fired on that resync, it would wipe an in-progress,
  // unsaved prompt edit out from under the user (data loss). See the sibling
  // effect below for due.
  useEffect(() => {
    setPromptDraft(task?.prompt ?? '')
    setEditingPrompt(false)
    // Title resyncs on the same identity/self-write schedule as Prompt (see
    // above) — a title autosave PATCH invalidates the tasks query and hands
    // this component a new `task` object with the SAME id but the NEW
    // title, which re-fires this effect and safely closes the in-progress
    // editor exactly like a successful Prompt save does.
    setTitleDraft(task?.title ?? '')
    setEditingTitle(false)
    setTitleError('')
    setDueError('')
    setStatusError('')
    setCriteriaError('')
    setDodError('')
    setSaveStatus('idle')
    setSaveError(undefined)
    setConfirmDelete(false)
  }, [task?.id, task?.prompt, task?.title, task?.workspace_id])

  // Resync ONLY the due draft when the task's due date changes — including
  // the same-identity resync described above (a due PATCH's own success
  // should still reflect the saved value once the query refetches). Split
  // out from the effect above so this resync can never touch
  // promptDraft/editingPrompt/errors (todos are now TaskChecklistField's own
  // state, keyed on task.id).
  useEffect(() => {
    setDueDraft(datetimeLocalToDate(task?.due))
  }, [task?.id, task?.due])

  const { data: agents = [] } = useQuery({ queryKey: ['agents'], queryFn: fetchAgents })

  // Fix B: the assignee picker is scoped to this task's workspace TEAM
  // (core_team ∪ delegation edges), mirroring the backend's
  // validateTaskAgentID gate — see buildTaskAssigneeItems / useWorkspaceTeamIds
  // for the fallback rules. `task.agent_id` is always passed through as
  // `currentAssigneeId` so an already-assigned agent that has since fallen off
  // the team (legacy data) still renders instead of vanishing from its own picker.
  // F1: `teamError` surfaces a failed team-set fetch as an inline hint next to
  // the picker (the hook itself logs the failure — see useWorkspaceTeamIds).
  const { teamIds, isLoading: teamLoading, isError: teamError } = useWorkspaceTeamIds(task?.workspace_id)

  const { data: workspaces = [] } = useQuery({
    ...activeWorkspacesQueryOptions,
    staleTime: 30_000,
  })

  // Plans in this task's workspace (ADR-051 plans-as-filter) — the "Move to
  // plan…" picker below is the explicit cross-plan reassignment path: the
  // Board doesn't change a task's plan via drag; use this dropdown to move it.
  const { data: plans = [] } = useQuery({
    queryKey: plansQueryKeys.list(task?.workspace_id ?? ''),
    queryFn: () => fetchPlans(task!.workspace_id),
    enabled: task != null && !!task.workspace_id,
    staleTime: 10_000,
  })

  // Acceptance-criteria evidence + judge verdicts (ADR-049 FR-088/089) — only
  // meaningful once the task has criteria; the query is cheap to skip otherwise.
  const hasCriteria = (task?.criteria?.length ?? 0) > 0
  const { data: taskEvidence = [] } = useQuery({
    queryKey: taskEvidenceQueryKeys.list(task?.id ?? ''),
    queryFn: () => fetchTaskEvidence(task!.id),
    enabled: task != null && hasCriteria,
    staleTime: 10_000,
  })
  const { data: taskVerdicts = [] } = useQuery({
    queryKey: taskVerdictsQueryKeys.list(task?.id ?? ''),
    queryFn: () => fetchTaskVerdicts(task!.id),
    enabled: task != null && hasCriteria,
    staleTime: 10_000,
  })

  const { data: subtasks = [] } = useQuery({
    queryKey: tasksQueryKeys.subtasks(task?.id ?? ''),
    queryFn: () => fetchSubtasks(task!.id),
    enabled: task != null && !task.parent_task_id,
  })

  // Sibling tasks in the same workspace — candidate dependencies (exclude self).
  const { data: wsTasks = [] } = useQuery({
    queryKey: tasksQueryKeys.list({ workspace_id: task?.workspace_id ?? '', surface: 'user' }),
    queryFn: () => fetchTasks({ workspace_id: task!.workspace_id, surface: 'user' }),
    enabled: task != null && !!task.workspace_id,
    staleTime: 10_000,
  })
  // Candidate dependencies are same-plan, top-level siblings (exclude self).
  // A `blocked_by` edge must stay inside one plan's DAG — cross-plan deps
  // aren't meaningful. Existing cross-plan deps (pre-enforcement / agent-set)
  // still render and stay removable because the chip list below resolves
  // titles from the full `wsTasks`, not this filtered candidate set.
  const depCandidates: Task[] = wsTasks.filter(
    (t) =>
      t.id !== task?.id &&
      !t.parent_task_id &&
      (t.plan_id || null) === (task?.plan_id || null),
  )

  // Reset the "Saved" indicator back to idle after a short fade so it does not
  // linger between unrelated edits.
  const savedFadeRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => { if (savedFadeRef.current) clearTimeout(savedFadeRef.current) }, [])

  // Debounce the due-date DateTimePicker autosave: day, hour, and minute are
  // three separate onChange firings for a single logical edit, so PATCHing on
  // every one of them sends 3 sequential requests with intermediate
  // (partially-composed) values — chatty, and a race if they resolve out of
  // order. Coalesce into ONE PATCH ~500ms after the user stops picking
  // (cancel-in-flight: each new pick within the window replaces the pending
  // commit). Kept keyed-by-field (rather than a single bare timer) since this
  // used to also debounce the inline trigger-time picker before operator
  // ruling 2026-08-07 moved `once` schedule editing to the calendar-only
  // gate below — 'due' is the only field left, but the shape stays generic
  // in case a future inline date field needs it.
  const dateCommitTimers = useRef<Partial<Record<'due', ReturnType<typeof setTimeout>>>>({})
  useEffect(() => () => {
    Object.values(dateCommitTimers.current).forEach((t) => { if (t) clearTimeout(t) })
  }, [])

  function scheduleDateCommit(field: 'due', commit: () => void) {
    const timers = dateCommitTimers.current
    const pending = timers[field]
    if (pending) clearTimeout(pending)
    timers[field] = setTimeout(() => {
      delete timers[field]
      commit()
    }, 500)
  }

  // ── Plan-member fields: locally-held, optimistic ────────────────────────────
  //
  // `doUpdate` (below) is NOT optimistic — it only sets the save indicator in
  // `onMutate`, and the new value reaches this component solely through the
  // `invalidateQueries` in `onSuccess`. Driving the two plan-member controls
  // straight off the server-round-tripped `task` therefore loses edits, and
  // hides the ones it does not lose:
  //
  //   - write_set (DATA LOSS): type path A → Add → PATCH in flight → type
  //     path B → Add. The second commit still sees the PRE-PATCH array, so it
  //     PATCHes [B] alone — and `TaskUpdateRequest.yaml` makes `write_set` a
  //     full REPLACEMENT, so path A is deleted while the indicator says
  //     "Saved". A write set is a multi-entry list; adding two paths in a row
  //     is the normal motion, not an edge case.
  //   - is_join: a fully-controlled Radix checkbox keeps no internal state, so
  //     on a slow link the box does not move when clicked. The operator clicks
  //     again, firing a second PATCH that flips it straight back.
  //
  // So both are held here, seeded from the task and re-seeded whenever the
  // SERVER value actually changes, with a refused PATCH rolled back to the
  // server's own value alongside the stated reason.
  const [writeSetDraft, setWriteSetDraft] = useState<string[]>(task?.write_set ?? [])
  const [isJoinDraft, setIsJoinDraft] = useState<boolean>(task?.is_join ?? false)
  // How many of OUR OWN plan-member PATCHes are still in flight. While any is,
  // a refetch that has not yet observed them must not overwrite the draft with
  // the pre-PATCH value it still holds.
  const planMemberInFlight = useRef(0)
  const planMemberTaskIdRef = useRef<string | null>(task?.id ?? null)
  // The server's own current values, for the rollback path.
  const planMemberServerRef = useRef<{ writeSet: string[]; isJoin: boolean }>({
    writeSet: task?.write_set ?? [],
    isJoin: task?.is_join ?? false,
  })

  /**
   * Is this PATCH body one of the two plan-member controls'?
   *
   * The bookkeeping this gates lives on the MUTATION-level callbacks rather
   * than `mutate()`'s per-call ones, and that is not a style choice:
   * `MutationObserver.mutate` detaches the observer from the previous mutation
   * before starting the next one, so a superseded call's per-call
   * `onError`/`onSettled` NEVER FIRE. Two plan-member edits in a row is
   * exactly the case this code exists for, so a per-call `onSettled` would
   * leave the in-flight count stuck above zero and the panel would stop
   * adopting server-side changes for the rest of the task's life.
   */
  function isPlanMemberPatch(data: TaskUpdateRequest): boolean {
    return 'write_set' in data || 'is_join' in data
  }

  // One signature covering identity AND both server-side values, so the effect
  // below depends on a primitive that changes only when something really
  // changed — `task.write_set` is a fresh array on every refetch, identical
  // contents or not.
  const planMemberServerState = JSON.stringify({
    id: task?.id ?? null,
    write_set: task?.write_set ?? [],
    is_join: task?.is_join ?? false,
  })
  useEffect(() => {
    const server = JSON.parse(planMemberServerState) as {
      id: string | null
      write_set: string[]
      is_join: boolean
    }
    planMemberServerRef.current = { writeSet: server.write_set, isJoin: server.is_join }
    if (server.id !== planMemberTaskIdRef.current) {
      // A different task: adopt its values unconditionally and drop any
      // in-flight bookkeeping, which belonged to the task we just left.
      planMemberTaskIdRef.current = server.id
      planMemberInFlight.current = 0
    } else if (planMemberInFlight.current > 0) {
      return
    }
    setWriteSetDraft(server.write_set)
    setIsJoinDraft(server.is_join)
  }, [planMemberServerState])

  // Website logins this task may use unattended (browser-agent-parity FR-051).
  // Held optimistically for the same reasons as the plan-member fields above:
  // two quick ticks must both be in the second PATCH.
  // A newly chosen agent's logins show at once; they can be ticked as soon as
  // the change has arrived, because until then the server would refuse them.
  const [agentOnItsWay, setAgentOnItsWay] = useState<string | null>(null)
  useEffect(() => { setAgentOnItsWay(null) }, [task?.id, task?.agent_id])
  const websiteLogins = useTaskWebsiteLogins({
    agentId: agentOnItsWay ?? task?.agent_id ?? '',
    savedAgentId: task?.agent_id ?? '',
    workspaceId: task?.workspace_id ?? '',
    approved: task?.approved_logins,
    enabled: task != null && task.surface !== 'heartbeat',
  })
  const loginSavesInFlight = useRef(0)
  // Every tick sends the complete list, so a second save next to the first could
  // be overwritten by it. The boxes are locked until the running save is through.
  // That save may also come from before this panel was opened.
  const [loginsLocked, setLoginsLocked] = useState(false)
  const loginsBeingSaved = useTaskLoginsBeingSaved(task?.id)
  useEffect(() => { websiteLogins.reset() }, [task?.id])
  // The server's own approvals take over once they change and none of our
  // saves is still on its way.
  const approvedOnServer = JSON.stringify([task?.id, task?.agent_id, task?.approved_logins ?? []])
  useEffect(() => {
    if (loginSavesInFlight.current === 0) websiteLogins.adoptSaved()
  }, [approvedOnServer])

  // The switch "Auto" shows the new value at once and is locked while it is
  // saved. After a refused save it shows the stored value again. The draft
  // and the switch hold opposite readings: the draft stores the wire field
  // `ask_before_approval_steps` (true = ask), the switch shows Auto
  // (on = runs by itself). Null: nothing of ours, show what the task holds.
  const [askDraft, setAskDraft] = useState<boolean | null>(null)
  const [askSaving, setAskSaving] = useState(false)
  useEffect(() => { setAskSaving(false) }, [task?.id])
  useEffect(() => { setAskDraft(null) }, [task?.id, task?.ask_before_approval_steps])
  function handleAskBeforeStepsChange(next: boolean) {
    setAskDraft(next)
    doUpdate({ ask_before_approval_steps: next })
  }

  const doUpdate = (data: TaskUpdateRequest) => saveTask({ id: task?.id ?? '', data })
  const { mutate: saveTask } = useMutation({
    mutationKey: TASK_SAVE_KEY,
    mutationFn: ({ id, data }: TaskSave) => {
      if (!id) return Promise.reject(new Error('No task selected'))
      return updateTask(id, data)
    },
    onMutate: ({ data: variables }) => {
      if (savedFadeRef.current) clearTimeout(savedFadeRef.current)
      setSaveError(undefined)
      setSaveStatus('saving')
      if (isPlanMemberPatch(variables)) planMemberInFlight.current += 1
      if ('ask_before_approval_steps' in variables) setAskSaving(true)
      if (touchesWebsiteLogins(variables)) {
        loginSavesInFlight.current += 1
        setLoginsLocked(true)
      }
    },
    onSuccess: (saved, { data }) => {
      if (touchesWebsiteLogins(data)) showSavedTask(queryClient, saved)
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      setSaveStatus('saved')
      savedFadeRef.current = setTimeout(() => setSaveStatus((s) => (s === 'saved' ? 'idle' : s)), 2000)
    },
    onError: (err: unknown, { data: variables }) => {
      const msg = isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to update task'
      setSaveStatus('error')
      setSaveError(msg)
      addToast({ message: msg, variant: 'error' })
      // A refused plan-member edit rolls its control back to what the server
      // actually holds — the PATCH failed, so `task` is still the truth — and
      // the reason is already on screen (indicator + toast). Rolling back
      // WITHOUT a stated reason is what makes a control read as broken rather
      // than refused, so the two always travel together.
      if (isPlanMemberPatch(variables)) {
        setWriteSetDraft(planMemberServerRef.current.writeSet)
        setIsJoinDraft(planMemberServerRef.current.isJoin)
      }
      if ('ask_before_approval_steps' in variables) setAskDraft(null)
      if (touchesWebsiteLogins(variables)) websiteLogins.reset()
      if ('agent_id' in variables) setAgentOnItsWay(null)
      if (variables.approved_login_references) void websiteLogins.reload()
    },
    onSettled: (_saved, _err, { data: variables }) => {
      if ('ask_before_approval_steps' in variables) setAskSaving(false)
      if (isPlanMemberPatch(variables)) {
        planMemberInFlight.current = Math.max(0, planMemberInFlight.current - 1)
      }
      if (touchesWebsiteLogins(variables)) {
        loginSavesInFlight.current = Math.max(0, loginSavesInFlight.current - 1)
        setLoginsLocked(loginSavesInFlight.current > 0)
      }
    },
  })

  // The two plan-member controls: move the draft NOW, PATCH the whole
  // replacement value computed from that same draft. Rollback and in-flight
  // bookkeeping live in the mutation's own callbacks above.
  function handleWriteSetChange(next: string[]) {
    setWriteSetDraft(next)
    doUpdate({ write_set: next })
  }

  function handleIsJoinChange(next: boolean) {
    setIsJoinDraft(next)
    doUpdate({ is_join: next })
  }

  // Todos checklist — see TaskChecklistField (shared with the calendar's
  // recurring-task edit slide-over) for the setTaskTodos mutation + handlers.

  // Dependencies — replace atomically via PUT /tasks/{id}/dependencies.
  // E-10: the server's own rejection (most often the blocked_by-cycle
  // guard — pkg/task's cycle check, never reimplemented client-side) must
  // reach the user, not just the console. This editor has only one target
  // to route to, so unlike CreateTaskSlideOver it doesn't need
  // `fieldFromValidationError`'s classification — but it uses the same
  // `getErrorMessage` extraction (see taskValidationError.ts's header for
  // why the two call sites share one recognizer, not a copy per component).
  const { mutate: doSetDeps } = useMutation({
    mutationFn: (blockedBy: string[]) => {
      if (!task) return Promise.reject(new Error('No task selected'))
      return setTaskDependencies(task.id, blockedBy)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      setDepError('')
    },
    onError: (err: unknown) => {
      const msg = getErrorMessage(err, 'Failed to update dependencies')
      setDepError(msg)
      addToast({ message: msg, variant: 'error' })
    },
  })

  // "Start" = PATCH status to in_progress (no /start endpoint in unified model)
  const { mutate: doStart, isPending: isStarting } = useMutation({
    mutationFn: () => {
      if (!task) return Promise.reject(new Error('No task selected'))
      return updateTask(task.id, { status: 'in_progress' })
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      addToast({ message: 'Task started.', variant: 'success' })
    },
    onError: (err: unknown) =>
      addToast({ message: isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to start task', variant: 'error' }),
  })

  // Retry = re-run a failed task via a FRESH run (ADR-050 RD7 / spec §3.4,
  // §4.4). POST /tasks/{id}/runs with occurrence_ms omitted opens a new run
  // and dispatches it — the prior failed run's status/result/session stay
  // exactly as they are, now visible in the Runs section below. This
  // replaces the old `updateTask(status:'next')` PATCH, which was the
  // pre-ADR-050 "fresh-run reset" that overwrote the failed attempt instead
  // of preserving it (the defect ADR-050 exists to fix — see Acceptance
  // Scenario 3). The visible label stays "Retry" (least surprising for a
  // failed task); only the wiring changed.
  const { mutate: doRetry, isPending: isRetrying } = useMutation({
    mutationFn: () => {
      if (!task) return Promise.reject(new Error('No task selected'))
      return runTaskNow(task.id)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      if (task) queryClient.invalidateQueries({ queryKey: tasksQueryKeys.runs(task.id) })
      addToast({ message: 'Task re-run started.', variant: 'success' })
    },
    onError: (err: unknown) =>
      addToast({ message: isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to re-run task', variant: 'error' }),
  })

  // Stop/Clear (D8) — halts this task's own goal loop (ADR-049).
  const [confirmStopLoop, setConfirmStopLoop] = useState(false)
  const { mutate: doStopLoop, isPending: isStoppingLoop } = useMutation({
    mutationFn: () => {
      if (!task) return Promise.reject(new Error('No task selected'))
      return stopTaskGoalLoop(task.id)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      addToast({ message: 'Goal loop stopped.', variant: 'success' })
      setConfirmStopLoop(false)
    },
    onError: (err: unknown) =>
      addToast({ message: isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to stop the goal loop', variant: 'error' }),
  })

  // Delete task
  const { mutate: doDelete, isPending: isDeleting } = useMutation({
    mutationFn: () => {
      if (!task) return Promise.reject(new Error('No task selected'))
      return deleteTask(task.id)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
      queryClient.invalidateQueries({ queryKey: ['workspaces'] })
      addToast({ message: 'Task deleted.', variant: 'success' })
      setConfirmDelete(false)
      onClose()
    },
    onError: (err: unknown) =>
      addToast({ message: isApiError(err) ? err.userMessage : err instanceof Error ? err.message : 'Failed to delete task', variant: 'error' }),
  })

  function handleSavePrompt() {
    const trimmed = promptDraft.trim()
    if (trimmed !== (task?.prompt ?? '').trim()) {
      doUpdate({ prompt: trimmed || undefined })
    }
    setEditingPrompt(false)
  }

  // GOAL-FR-058 — title is required (a task cannot be renamed to blank);
  // mirrors handleSavePrompt's no-op-if-unchanged guard.
  function handleSaveTitle() {
    const trimmed = titleDraft.trim()
    if (!trimmed) {
      setTitleError('Title is required')
      return
    }
    setTitleError('')
    if (trimmed !== (task?.title ?? '')) {
      doUpdate({ title: trimmed })
    }
    setEditingTitle(false)
  }

  // D-C uniform edit gate — refuse an edit that would leave the task with
  // zero acceptance criteria: block the autosave, state why, and leave the
  // editor showing the still-non-empty list (task.criteria is unchanged
  // because doUpdate never fires, so AcceptanceCriteriaEditor's controlled
  // `criteria` prop reverts the attempted removal on the next render).
  function handleCriteriaChange(next: AcceptanceCriterion[]) {
    if (next.length === 0) {
      setCriteriaError('A task must keep at least one acceptance criterion. Add one before removing the last.')
      return
    }
    setCriteriaError('')
    doUpdate({ criteria: next })
  }

  // Same gate, for the definition-of-done list (GOAL-FR-048/FR-054).
  function handleDodChange(next: AcceptanceCriterion[]) {
    if (next.length === 0) {
      setDodError('A task must keep at least one definition-of-done item. Add one before removing the last.')
      return
    }
    setDodError('')
    doUpdate({ dod: next })
  }

  function handleToggleDep(id: string) {
    if (!task) return
    const current = task.blocked_by ?? []
    const next = current.includes(id)
      ? current.filter((x) => x !== id)
      : [...current, id]
    doSetDeps(next)
  }

  function handleDueChange(value: string) {
    if (!value) {
      // Clearing the due date — the backend exposes an unambiguous `clear_due`
      // flag (an empty `due` string is not a valid date-time and is rejected).
      setDueError('')
      doUpdate({ clear_due: true })
      return
    }
    const iso = datetimeLocalToIso(value)
    if (!iso) {
      setDueError('Pick a valid date and time.')
      return
    }
    setDueError('')
    doUpdate({ due: iso })
  }

  // Done-terminal guard — mirror the board DnD `canDropTransition` so the panel
  // and the kanban agree on which status transitions the backend will accept.
  // (Can't leave `done` or `blocked`; can't enter `blocked`.)
  function isStatusDisabled(target: Task['status']): boolean {
    if (!task) return false
    if (target === task.status) return false
    return !canDropTransition(task.status, target).ok
  }

  function handleStatusChange(target: Task['status']) {
    if (!task) return
    if (target === task.status) return
    const verdict = canDropTransition(task.status, target)
    if (!verdict.ok) {
      setStatusError(verdict.reason ?? 'That status change is not allowed.')
      return
    }
    setStatusError('')
    doUpdate({ status: target })
  }

  async function handleCopyPath(path: string) {
    try {
      await navigator.clipboard.writeText(path)
      addToast({ message: 'Path copied.', variant: 'success' })
    } catch {
      addToast({ message: 'Failed to copy path.', variant: 'error' })
    }
  }

  if (!task) return null

  // F3: a persisted task can predate the `workspace_id is required` guard
  // (pkg/task/store.go::normalize) — normalize() only runs on Create/Update,
  // never on load (pkg/task/store.go::load is a raw JSON unmarshal with no
  // validation), so a legacy/hand-edited task.json with an empty
  // workspace_id loads and renders fine here. validateTaskAgentID
  // (pkg/gateway/rest_tasks.go) unconditionally 400s ANY agent_id PATCH for
  // such a task ("task has no workspace_id to validate team membership
  // against"). Disable the picker instead of offering guaranteed-400 choices.
  const noWorkspaceForAssignment = !task.workspace_id

  const isStartable = task.status === 'inbox' || task.status === 'next'
  const isFailed = task.status === 'failed'
  const isRunning = task.status === 'in_progress'
  const blockedBy = task.blocked_by ?? []

  return (
    <div className="space-y-[var(--space-3)]">
      {/* Autosave indicator — every field change saves immediately. */}
      <div className="flex justify-end min-h-[14px]" data-testid="task-detail-autosave">
        <AutoSaveIndicator status={saveStatus} error={saveError} />
      </div>

      {/* Title (GOAL-FR-058 — now editable, same click-to-edit/autosave
          pattern as the Goal field below). */}
      <Field label="Title">
        {editingTitle ? (
          <div className="space-y-[var(--space-1)]">
            <Input
              value={titleDraft}
              onChange={(e) => { setTitleDraft(e.target.value); setTitleError('') }}
              className="text-[length:var(--type-body-compact-size)] font-medium h-8"
              autoFocus
              maxLength={200}
              aria-label="Title"
              aria-invalid={!!titleError}
              aria-describedby={titleError ? 'task-title-error' : undefined}
              onKeyDown={(e) => {
                if (e.key === 'Enter') { e.preventDefault(); handleSaveTitle() }
                if (e.key === 'Escape') { e.preventDefault(); setTitleDraft(task.title); setTitleError(''); setEditingTitle(false) }
              }}
            />
            {titleError && (
              <p id="task-title-error" className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{titleError}</p>
            )}
            <div className="flex gap-[var(--space-1)]">
              <Button size="sm" className="h-6 px-[var(--space-2)] text-[length:var(--type-caption-size)] gap-[var(--space-1)]" onClick={handleSaveTitle}>
                <Check size={10} weight="bold" /> Save
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="h-6 px-[var(--space-2)] text-[length:var(--type-caption-size)] gap-[var(--space-1)]"
                onClick={() => { setTitleDraft(task.title); setTitleError(''); setEditingTitle(false) }}
              >
                <X size={10} /> Cancel
              </Button>
            </div>
          </div>
        ) : (
          <div className="relative group">
            <p className="text-[length:var(--type-body-compact-size)] font-medium text-[var(--color-secondary)] pr-[var(--space-4)]">{task.title}</p>
            <IconButton
              onClick={() => { setTitleDraft(task.title); setEditingTitle(true) }}
              variant="ghost"
              size="sm"
              className="absolute top-0 right-0 h-auto w-auto p-[var(--space-1)] opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100 text-[var(--color-muted)] hover:bg-[var(--color-surface-1)] hover:text-[var(--color-secondary)]"
              aria-label="Edit title"
            >
              <PencilSimple size={12} />
            </IconButton>
          </div>
        )}
      </Field>

      {/* Goal (GOAL-FR-056 — was "Prompt / Instructions"; this becomes the
          goal record once the task starts its own session). */}
      <Field label="Goal">
        {editingPrompt ? (
          <div className="space-y-[var(--space-1)]">
            <Textarea
              value={promptDraft}
              onChange={(e) => setPromptDraft(e.target.value)}
              className="text-[length:var(--type-utility-xs-size)] min-h-[80px] font-mono"
              autoFocus
              maxLength={10000}
            />
            <div className="flex gap-[var(--space-1)]">
              <Button size="sm" className="h-6 px-[var(--space-2)] text-[length:var(--type-caption-size)] gap-[var(--space-1)]" onClick={handleSavePrompt}>
                <Check size={10} weight="bold" /> Save
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="h-6 px-[var(--space-2)] text-[length:var(--type-caption-size)] gap-[var(--space-1)]"
                onClick={() => { setPromptDraft(task.prompt ?? ''); setEditingPrompt(false) }}
              >
                <X size={10} /> Cancel
              </Button>
            </div>
          </div>
        ) : (
          <div className="relative group">
            <pre className="text-[length:var(--type-utility-xs-size)] font-mono text-[var(--color-secondary)] bg-[var(--color-surface-2)] rounded-md p-[var(--space-2-5)] whitespace-pre-wrap break-words leading-relaxed">
              {task.prompt || <span className="text-[var(--color-muted)]">No prompt set.</span>}
            </pre>
            <IconButton
              onClick={() => setEditingPrompt(true)}
              variant="ghost"
              size="sm"
              className="absolute top-2 right-2 h-auto w-auto p-[var(--space-1)] opacity-0 transition-opacity group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100 text-[var(--color-muted)] hover:bg-[var(--color-surface-1)] hover:text-[var(--color-secondary)]"
              aria-label="Edit prompt"
            >
              <PencilSimple size={12} />
            </IconButton>
          </div>
        )}
      </Field>

      {/* Priority */}
      <Field label="Priority">
        <SmartSelect
          value={String(task.priority ?? 3)}
          onValueChange={(val) => doUpdate({ priority: parseInt(val, 10) })}
          triggerClassName="h-8 text-xs"
          ariaLabel="Priority"
          items={[1, 2, 3, 4, 5].map((p) => ({
            value: String(p),
            label: PRIORITY_CONFIG[p]?.label ?? `P${p}`,
            className: cn('text-[length:var(--type-utility-xs-size)]', PRIORITY_CONFIG[p]?.color),
          }))}
        />
      </Field>

      {/* Status */}
      <Field label="Status">
        {isRunning ? (
          <div className="flex flex-wrap items-center gap-[var(--space-2)]">
            <StatusBadge status="in_progress" className="h-8 text-[length:var(--type-utility-xs-size)] border-transparent rounded-md px-[var(--space-2)] inline-flex items-center">
              In Progress
            </StatusBadge>
            {/* "Last activity 5 s ago" (founder decision 2026-09-14). */}
            <TaskActivityChip task={task} variant="panel" />
          </div>
        ) : task.status === 'blocked' ? (
          // blocked is backend-derived (unmet dependency) — show read-only, not selectable
          <StatusBadge status="blocked" className="h-8 text-[length:var(--type-utility-xs-size)] border-transparent rounded-md px-[var(--space-2)] inline-flex items-center">
            Blocked (dependency unmet)
          </StatusBadge>
        ) : task.status === 'done' ? (
          // Done is terminal — mirror canDropTransition (board DnD forbids
          // leaving done). Show a read-only badge instead of a dropdown that
          // offers transitions the backend rejects.
          <Badge
            data-testid="status-done-terminal"
            className="h-8 text-[length:var(--type-utility-xs-size)] bg-[var(--color-success)]/10 text-[color:var(--color-success)] border-transparent rounded-md px-[var(--space-2)] inline-flex items-center"
          >
            Done (final)
          </Badge>
        ) : (
          <SmartSelect
            value={task.status}
            onValueChange={(val) => handleStatusChange(val as Task['status'])}
            triggerClassName="h-8 text-xs"
            ariaLabel="Status"
            // Done is terminal and blocked is backend-derived — exclude both as
            // selectable targets (mirrors canDropTransition's "can't enter
            // blocked / can't leave done"). The current status stays selectable.
            items={STATUS_OPTIONS.filter(
              (o) => o.value === task.status || !isStatusDisabled(o.value),
            ).map((o) => ({
              value: o.value,
              // #2181 (founder 21 Dec 2026 16:16Z): the current status of a
              // task the person stopped reads with the existing "Cancelled"
              // label (taskDisplayLabel), as on the board card, not "Failed".
              label: o.value === task.status && isTaskCancelled(task) ? taskDisplayLabel(task) : o.label,
              className: cn('text-[length:var(--type-utility-xs-size)]', statusOptionTextClass(o.value)),
            }))}
          />
        )}
        {statusError && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] mt-[var(--space-1)]">{statusError}</p>
        )}
      </Field>

      {/* Workspace */}
      <Field label="Workspace">
        <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
          {task.workspace_id
            ? (workspaces.find((p) => p.id === task.workspace_id)?.name ?? task.workspace_id)
            : '—'}
        </p>
      </Field>

      {/* Plan (ADR-051 plans-as-filter) — "Move to plan…", the explicit
          cross-plan reassignment path: the Board doesn't change a task's plan
          via drag; use this dropdown to move it. */}
      <Field label="Plan">
        <SmartSelect
          value={task.plan_id ?? '__none__'}
          onValueChange={(val) => doUpdate({ plan_id: val === '__none__' ? '' : val })}
          placeholder={noWorkspaceForAssignment ? 'Unavailable' : 'No plan'}
          disabled={noWorkspaceForAssignment}
          triggerClassName="h-8 text-xs"
          ariaLabel="Plan"
          items={[
            { value: '__none__', label: 'No plan', className: 'text-xs' },
            ...plans.map((p) => ({ value: p.id, label: p.title, className: 'text-xs' })),
          ]}
        />
        {noWorkspaceForAssignment && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-1)]">
            Task has no workspace — plan assignment unavailable
          </p>
        )}
      </Field>

      {/* Plan-member fields (ADR-053 §Contract Surface, US-11/G-16) — the
          `write_set` and `is_join` inputs `pkg/plan/lint.go` reads when it
          refuses a plan for overlapping parallel writes or a join-less
          convergence point. Shown only on a task that belongs to a plan:
          both are explicitly ignored on a standalone task (Task.yaml), so
          offering them there would be a control with no effect. Each saves
          on change through the same `doUpdate` PATCH every other field on
          this panel uses, so the autosave indicator covers them too — but
          through an OPTIMISTIC draft, because that PATCH is not optimistic
          itself; see the plan-member draft block above for what breaks
          without it. Both fields are rendered by the shared components in
          PlanMemberFields, never re-assembled from the copy constants. */}
      {task.plan_id && (
        <>
          <WriteSetField
            id="td-write-set"
            labelStyle="section"
            paths={writeSetDraft}
            onChange={handleWriteSetChange}
          />

          <Field label="Parallel work">
            <JoinMemberCheckbox
              id="td-is-join"
              checked={isJoinDraft}
              onCheckedChange={handleIsJoinChange}
            />
          </Field>
        </>
      )}

      {/* Tags (ADR-049 — replaces the milestone dropdown). Migrated
          `milestone:<name>` tags render as ordinary chips here. */}
      <Field label="Tags">
        <TagInput
          ariaLabel="Add tag"
          tags={task.tags ?? []}
          onChange={(tags) => doUpdate({ tags })}
        />
      </Field>

      {/* Acceptance criteria + per-attempt verdicts (ADR-049 FR-087/088).
          GOAL-FR-053: required — the D5 soft-tier empty hint is retired,
          with no replacement text needed on the panel (C-63/C-80: only the
          `emptyHint` ATTRIBUTE at this call site is removed, never the
          prop itself, which survives on AcceptanceCriteriaEditor for its
          other callers). D-C: removing the last criterion is refused —
          see handleCriteriaChange. */}
      <Field label={<>Acceptance criteria <span className="text-[var(--color-error)]">*</span></>}>
        <AcceptanceCriteriaEditor
          criteria={task.criteria ?? []}
          onChange={handleCriteriaChange}
          currentAuthor={{ kind: 'user', id: username ?? 'operator' }}
        />
        {criteriaError && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{criteriaError}</p>
        )}
        <div className="mt-[var(--space-2)]">
          {/* GOAL-FR-054/FR-055 (C-81/C-42): `dod` is now passed to the
              EXISTING CriteriaVerdictList, which already accepts the prop
              and already renders a distinctly-labelled "Definition of
              Done" verdict group below the acceptance-criteria verdicts —
              zero new rendering code added here or inside that component. */}
          <CriteriaVerdictList
            criteria={task.criteria ?? []}
            dod={task.dod ?? []}
            verdicts={taskVerdicts}
            evidence={taskEvidence}
            attemptCount={task.attempt_count}
            maxAttempts={task.effective_max_attempts ?? task.max_attempts}
            isRunning={isRunning}
          />
        </div>
      </Field>

      {/* Definition of Done (GOAL-FR-003/FR-048/FR-054, D-C's uniform edit
          gate; joint delivery plan C-81) — the EDIT half, mirroring the
          Acceptance criteria field above. `DefinitionOfDoneEditor` (U1) is
          a thin wrapper supplying its own label/asterisk/helper text. */}
      <Field label="Definition of Done">
        <DefinitionOfDoneEditor
          dod={task.dod ?? []}
          onChange={handleDodChange}
          currentAuthor={{ kind: 'user', id: username ?? 'operator' }}
        />
        {dodError && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{dodError}</p>
        )}
      </Field>

      {/* Clear/Stop — a task actively running its own goal loop (US-11 AS-5) */}
      {isRunning && typeof task.attempt_count === 'number' && task.attempt_count > 0 && (
        <Button
          variant="outline"
          className="w-full gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] h-8 border-[var(--color-error)]/30 text-[color:var(--color-error)] hover:bg-[var(--color-error)]/10"
          onClick={() => setConfirmStopLoop(true)}
          disabled={isStoppingLoop}
        >
          <Stop size={13} weight="fill" />
          {isStoppingLoop ? 'Stopping…' : 'Stop/Clear goal loop'}
        </Button>
      )}

      <ConfirmDialog
        open={confirmStopLoop}
        onOpenChange={setConfirmStopLoop}
        title="Stop this task's goal loop?"
        description={
          <>
            This winds down the attempt loop for &ldquo;{task.title}&rdquo;. In-flight work finishes gracefully; it will not restart automatically.
          </>
        }
        confirmLabel={isStoppingLoop ? 'Stopping…' : 'Stop/Clear'}
        destructive
        pending={isStoppingLoop}
        onConfirm={() => doStopLoop()}
      />

      {/* Agent */}
      <Field label="Agent">
        <SmartSelect
          value={task.agent_id ?? '__none__'}
          onValueChange={(val) => {
            const next = val === '__none__' ? '' : val
            const changed = next !== (task.agent_id ?? '')
            if (changed) websiteLogins.agentChanged()
            setAgentOnItsWay(changed ? next : null)
            doUpdate({ agent_id: next })
          }}
          placeholder={noWorkspaceForAssignment ? 'Unavailable' : teamLoading ? 'Loading team…' : 'Unassigned'}
          disabled={noWorkspaceForAssignment || teamLoading}
          triggerClassName="h-8 text-xs"
          ariaLabel="Agent"
          items={[
            { value: '__none__', label: 'Unassigned', className: 'text-xs' },
            ...buildTaskAssigneeItems(agents, {
              teamScope: teamIds ? { kind: 'scoped', ids: teamIds } : { kind: 'unscoped' },
              currentAssigneeId: task.agent_id,
            }),
          ]}
        />
        {/* F3: a workspace-less task would otherwise offer choices the
            backend guarantees will 400 — disable + explain instead. */}
        {noWorkspaceForAssignment ? (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-1)]">
            Task has no workspace — assignment unavailable
          </p>
        ) : teamError ? (
          // F1: a failed team-set fetch degrades to the unscoped roster —
          // surface that degrade instead of leaving it indistinguishable
          // from a healthy, unrestricted workspace.
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)] mt-[var(--space-1)]">
            Team list unavailable — showing all agents
          </p>
        ) : null}
        {/* Founder decision 2026-09-15: Task.assignee_warning is routed to this
            field (field: "agent_id") — the agent cannot finish this task as
            configured, and the server's text names the fix. */}
        {task.assignee_warning?.field === 'agent_id' && (
          <p
            data-testid="task-assignee-warning"
            role="status"
            className="text-[length:var(--type-utility-xs-size)] text-[color:var(--color-warning)] mt-[var(--space-1)]"
          >
            {task.assignee_warning.message}
          </p>
        )}
      </Field>

      {/* A heartbeat has no such field, so it uses no login. */}
      {task.surface !== 'heartbeat' && (
        <TaskWebsiteLogins
          logins={websiteLogins}
          onToggle={(reference, tick) => doUpdate({ approved_login_references: websiteLogins.toggle(reference, tick) })}
          disabled={agentOnItsWay !== null}
          locked={loginsLocked || loginsBeingSaved}
          labelStyle="section"
        />
      )}

      {/* A heartbeat never waits for a person, so the switch has no meaning there. */}
      {task.surface !== 'heartbeat' && (
        <AskBeforeStepsField
          id="td-ask-before-steps"
          checked={!(askDraft ?? task.ask_before_approval_steps === true)}
          onCheckedChange={(auto) => handleAskBeforeStepsChange(!auto)}
          disabled={askSaving}
        />
      )}

      {/* Trigger — GOAL-FR-060: the manual-kind CONTROL (the SmartSelect
          offering "None (manual)" / "Once (at a time)") is REMOVED outright.
          A normal task has no timer — it starts by a human pressing Start,
          an agent starting it, or a plan reaching it, none of which is a
          schedule; time-based starts are the calendar's own job now
          (CalendarEventSlideOver). Scope limit: only the CONTROL is gone —
          the `trigger` model field, wire type, isScheduledTrigger/
          scheduledTriggerSummary helpers and the calendar's own editor all
          stay. The READ-ONLY branch below MUST also stay: Board/List
          already exclude every schedule-bearing task, so this panel should
          rarely receive one in practice — reachable via a dependency chip,
          subtask row, search result, stale cache, or a race — and when it
          does, it needs a plain-English summary + a link to the workspace
          calendar, never a raw cron/rule string and never trigger-time
          editing here. */}
      {isScheduledTrigger(task.trigger) && (
        <Field label="Trigger">
          <div className="space-y-[var(--space-1)]">
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)]">
              {scheduledTriggerSummary(task.trigger)}
            </p>
            {task.workspace_id && (
              <Link
                to="/workspaces/$workspaceId/calendar"
                params={{ workspaceId: task.workspace_id }}
                tabIndex={0}
                className="inline-flex items-center gap-[var(--space-1)] text-[length:var(--type-utility-xs-size)] text-[color:var(--color-accent)] hover:underline"
              >
                <CalendarBlank size={12} />
                Edit in workspace calendar
              </Link>
            )}
          </div>
        </Field>
      )}

      {/* Depends on (blocked_by, editable) */}
      <Field label="Depends on">
        <Popover>
          <PopoverTrigger asChild>
            <Button
              type="button"
              variant="outline"
              className="justify-between h-8 text-[length:var(--type-utility-xs-size)] bg-[var(--color-surface-2)] border-[var(--color-border)] text-[var(--color-secondary)] font-[var(--font-weight-regular)] w-full"
              disabled={depCandidates.length === 0}
            >
              <span className="truncate">
                {depCandidates.length === 0
                  ? 'No other tasks'
                  : blockedBy.length === 0
                    ? 'No dependencies'
                    : `${blockedBy.length} task${blockedBy.length === 1 ? '' : 's'} selected`}
              </span>
              <CaretDown size={12} className="shrink-0 opacity-70" />
            </Button>
          </PopoverTrigger>
          <PopoverContent className="w-[var(--radix-popover-trigger-width)] max-h-64 overflow-y-auto p-[var(--space-1)]" align="start">
            {depCandidates.map((t) => {
              const checked = blockedBy.includes(t.id)
              return (
                <Button
                  key={t.id}
                  variant="ghost"
                  onClick={() => handleToggleDep(t.id)}
                  aria-pressed={checked}
                  className="h-auto w-full justify-start gap-[var(--space-2)] rounded px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)] text-left hover:bg-[var(--color-surface-1)]"
                >
                  {/* The row button carries the checked state via aria-pressed
                      — this Checkbox is a decorative visual echo, not a
                      second control (button-in-button was a nested-interactive
                      violation with a duplicate, no-op tab stop). */}
                  <Checkbox
                    checked={checked}
                    tabIndex={-1}
                    aria-hidden="true"
                    className="pointer-events-none"
                  />
                  <span className="flex-1 truncate text-[var(--color-secondary)]">{t.title}</span>
                </Button>
              )
            })}
          </PopoverContent>
        </Popover>
        {blockedBy.length > 0 && (
          <div className="flex flex-wrap gap-[var(--space-1)] mt-[var(--space-1)]">
            {blockedBy.map((id) => {
              const dep = depCandidates.find((x) => x.id === id) ?? wsTasks.find((x) => x.id === id)
              return (
                <span
                  key={id}
                  className="inline-flex items-center gap-[var(--space-1)] rounded-full bg-[var(--color-surface-2)] border border-[var(--color-border)] px-[var(--space-2)] py-[var(--space-0-5)] text-[length:var(--type-caption-size)] text-[var(--color-secondary)]"
                >
                  <span className="max-w-[120px] truncate">{dep?.title ?? id}</span>
                  <IconButton
                    onClick={() => handleToggleDep(id)}
                    aria-label={`Remove dependency ${dep?.title ?? id}`}
                    variant="ghost"
                    size="sm"
                    className="h-auto w-auto p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)] pointer-coarse:min-h-[44px] pointer-coarse:min-w-[44px]"
                  >
                    <X size={9} />
                  </IconButton>
                </span>
              )
            })}
          </div>
        )}
        {depError && (
          <p role="alert" className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] mt-[var(--space-1)]">{depError}</p>
        )}
      </Field>

      {/* Due date (editable) */}
      <Field label="Due date">
        <DateTimePicker
          aria-label="Due date"
          value={dueDraft}
          onChange={(d) => {
            setDueDraft(d)
            scheduleDateCommit('due', () => handleDueChange(dateToDatetimeLocal(d)))
          }}
        />
        {dueError && (
          <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)] mt-[var(--space-1)]">{dueError}</p>
        )}
      </Field>

      {/* Todos checklist (editable: add / toggle / remove) — shared with the
          calendar's recurring-task edit slide-over (TaskChecklistField). */}
      <TaskChecklistField task={task} />

      {/* Start button — inbox / next tasks */}
      {isStartable && (
        <Button
          className="w-full gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] h-8"
          onClick={() => doStart()}
          disabled={isStarting}
        >
          <Play size={13} weight="fill" />
          {isStarting ? 'Starting…' : 'Start Task'}
        </Button>
      )}

      {/* Retry button — failed tasks */}
      {isFailed && (
        <Button
          variant="outline"
          className="w-full gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] h-8 border-[var(--color-error)]/30 text-[color:var(--color-error)] hover:bg-[var(--color-error)]/10"
          onClick={() => doRetry()}
          disabled={isRetrying}
        >
          <ArrowCounterClockwise size={13} />
          {isRetrying ? 'Retrying…' : 'Retry'}
        </Button>
      )}

      {/* Open in Chat — when session_id is set — shared with the calendar's
          recurring-task edit slide-over (OpenInChatButton). */}
      <OpenInChatButton task={task} onNavigate={onClose} />

      {/* Result section — done or failed — shared with the calendar's
          recurring-task edit slide-over (TaskResultField). */}
      <TaskResultField task={task} />

      {/* Runs — per-execution run history (ADR-050 / task-run-history-spec
          §4.4). Shared TaskRunsList component (also embedded by the
          calendar occurrence slide-over) — do not fork/duplicate its
          rendering here. Recurring tasks are excluded from Board/List
          (ADR-049 D3), so every task reaching this panel is normal/once/
          manual — this section's value is exactly the re-run-after-failure
          history (Retry above opens a fresh run via runTaskNow; the prior
          attempt stays listed here, each with Open-in-Chat). */}
      <TaskRunsList
        taskId={task.id}
        onNavigate={onClose}
        className="pt-[var(--space-2)] border-t border-[var(--color-border)]"
      />

      {/* Artifacts */}
      {(task.artifacts?.length ?? 0) > 0 && (
        <Field label="Artifacts">
          <div className="space-y-[var(--space-1)]">
            {task.artifacts!.map((path) => (
              <div key={path} className="flex items-center gap-[var(--space-2)] px-[var(--space-2)] py-[var(--space-1)] rounded-md bg-[var(--color-surface-2)] text-[length:var(--type-utility-xs-size)]">
                <span className="flex-1 font-mono text-[var(--color-secondary)] truncate">{path}</span>
                <IconButton
                  onClick={() => handleCopyPath(path)}
                  variant="ghost"
                  size="sm"
                  className="h-auto w-auto shrink-0 p-0 text-[var(--color-muted)] hover:bg-transparent hover:text-[var(--color-secondary)]"
                  aria-label={`Copy path: ${path}`}
                >
                  <Copy size={11} />
                </IconButton>
              </div>
            ))}
          </div>
        </Field>
      )}

      {/* Sub-tasks (children via parent_task_id) */}
      {subtasks.length > 0 && (
        <Field label={`Sub-tasks (${subtasks.length})`}>
          <div className="space-y-[var(--space-1)]">
            {subtasks.map((sub) => (
              <Button
                key={sub.id}
                variant="ghost"
                onClick={() => onTaskSelect?.(sub)}
                className="h-auto w-full justify-start gap-[var(--space-2)] rounded-md bg-[var(--color-surface-2)] px-[var(--space-2)] py-[var(--space-1)] text-[length:var(--type-utility-xs-size)] font-[var(--font-weight-regular)] text-left hover:bg-[var(--color-surface-1)]"
              >
                <StatusBadge
                  status={sub.status}
                  className="text-[length:var(--type-caption-size)] px-[var(--space-1)] py-0 shrink-0 border-0"
                >
                  {sub.status}
                </StatusBadge>
                <span className="flex-1 text-[var(--color-secondary)] truncate">{sub.title}</span>
                {sub.agent_name && (
                  <span className="shrink-0 text-[var(--color-muted)] flex items-center gap-[var(--space-0-5)]">
                    <Robot size={10} /> {sub.agent_name}
                  </span>
                )}
              </Button>
            ))}
          </div>
        </Field>
      )}

      {/* Metadata */}
      <div className="pt-[var(--space-2)] border-t border-[var(--color-border)] space-y-[var(--space-1)]">
        {task.created_by && <MetaRow label="Created by" value={task.created_by} />}
        <MetaRow label="Created" value={formatDateTime(task.created_at)} />
        <MetaRow label="Updated" value={formatDateTime(task.updated_at)} />
        <MetaRow label="Started" value={formatDateTime(task.started_at)} />
        <MetaRow label="Completed" value={formatDateTime(task.completed_at)} />
      </div>

      {/* Delete button (danger zone) — confirmed via AlertDialog (was firing
          with zero confirmation, a one-click irreversible data-loss trap). */}
      <div className="pt-[var(--space-2)] border-t border-[var(--color-border)]">
        <Button
          variant="ghost"
          size="sm"
          className="w-full gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)] h-8 text-[color:var(--color-error)] hover:bg-[var(--color-error)]/10 hover:text-[color:var(--color-error)]"
          onClick={() => setConfirmDelete(true)}
          disabled={isDeleting}
        >
          <Trash size={13} />
          {isDeleting ? 'Deleting…' : 'Delete task'}
        </Button>
      </div>

      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title="Delete this task?"
        description={
          <>
            This permanently deletes &ldquo;{task.title}&rdquo;. This cannot be undone.
          </>
        }
        confirmLabel={isDeleting ? 'Deleting…' : 'Delete'}
        destructive
        pending={isDeleting}
        onConfirm={() => doDelete()}
      />
    </div>
  )
}

// ── Workflow Task Detail Panel (legacy wrapper) ────────────────────────────────
// This export is kept for backward-compat with WorkflowTaskDetailPanel callers
// in the sessions route. Both old "workflow" and "gtd" modes now use the unified
// Task type — the mode distinction is gone.

export function WorkflowTaskDetailPanel({
  task,
  onClose,
  onTaskSelect,
}: {
  task: Task | null
  onClose: () => void
  onTaskSelect?: (task: Task) => void
}) {
  return (
    <Sheet open={task != null} onOpenChange={(open) => { if (!open) onClose() }}>
      <SheetContent side="right" className="w-full sm:w-[380px] md:w-[460px] overflow-y-auto p-0">
        <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
          <SheetTitle>{task?.title ?? ''}</SheetTitle>
        </SheetHeader>

        {task && (
          <div className="px-[var(--space-4)] py-[var(--space-3)]">
            <TaskDetailPanel task={task} onClose={onClose} onTaskSelect={onTaskSelect} />
          </div>
        )}
      </SheetContent>
    </Sheet>
  )
}

// ── Field ──────────────────────────────────────────────────────────────────────

function Field({ label, children }: { label: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="space-y-[var(--space-1)]">
      <p className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider text-[var(--color-muted)]">{label}</p>
      {children}
    </div>
  )
}

// ── MetaRow ────────────────────────────────────────────────────────────────────

function MetaRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center gap-[var(--space-2)] text-[length:var(--type-utility-xs-size)]">
      <span className="text-[var(--color-muted)] w-[80px] shrink-0">{label}</span>
      <span className="text-[var(--color-secondary)]">{value}</span>
    </div>
  )
}
