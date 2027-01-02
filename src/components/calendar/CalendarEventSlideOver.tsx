/**
 * CalendarEventSlideOver — the calendar-specific create/edit Sheet for
 * recurring tasks and calendar-created one-time tasks (US-1, US-2).
 *
 * Spec: docs/internal/specs/calendar-recurrence-redesign-spec.md
 *   User Story 1 (create without cron), User Story 2 (edit a recurring
 *   series); FR-001/005/006/012/019/020/021/022/024; Timezone Semantics §1.
 *   Session-core FR-017: the one scheduling control beside the schedule is the
 *   "Run isolated" checkbox (wire field `run_isolated`); there is no
 *   session-mode chooser.
 *
 * Open/routing contract (owned by CalendarScreen, see that file):
 *   - `task === null` → CREATE mode, pre-filled from `initialDate`.
 *   - `task !== null` → EDIT mode (series edit). Reachable only from a
 *     recurring occurrence/aggregated chip (`task-occurrence` /
 *     `task-occurrence-agg`) — due chips and `once` fire chips keep opening the existing
 *     TaskDetailSlideOver, unchanged (US-2 Acceptance Scenario 6).
 *
 * FR-024 anchor semantics (edit mode, already-RRULE trigger):
 *   - No change to Repeat or Date & time → omit the trigger from the update.
 *   - The Date & time changes → the rule re-anchors at the selected date/time.
 *   - Only Repeat changes → the rule
 *     re-anchors at "now" (DTSTART = save instant), which — once expanded
 *     server-side — lands on the new rule's next occurrence ≥ now without
 *     this component computing any RRULE occurrence math itself (Explicit
 *     Non-Behaviors: the server is the sole occurrence authority).
 *   - Either touch restarts COUNT (a fresh DTSTART restarts RRULE's
 *     occurrence-position counting) and is announced inline before saving
 *     (`data-testid="reanchor-notice"`).
 *   No cron string is ever rendered anywhere in this component.
 *
 * FR-020 (optional, implemented): a small "Upcoming" preview list for an
 * already-RRULE series, sourced from the SAME `useOccurrences` endpoint the
 * calendar grid uses (never client-computed) over a short forward window.
 */

import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetFooter,
} from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { FormError } from '@/components/ui/FormError'
import { SmartSelect } from '@/components/ui/smart-select'
import { DateTimePicker } from '@/components/ui/date-time-picker'
import {
  createTask,
  updateTask,
  fetchAgents,
  fetchTaskRuns,
  buildTaskAssigneeItems,
  tasksQueryKeys,
  getErrorMessage,
} from '@/lib/api'
import type { Task, TaskTrigger, TaskCreateRequest, TaskRun, Todo, AcceptanceCriterion } from '@/lib/api'
import { useUiStore } from '@/store/ui'
import { useAuthStore } from '@/store/auth'
import { useWorkspaceTeamIds } from '@/hooks/useWorkspaceTeamIds'
import { AskBeforeStepsField } from '@/components/workspaces/AskBeforeStepsField'
import { TaskWebsiteLogins } from '@/components/workspaces/TaskWebsiteLogins'
import {
  TASK_SAVE_KEY, showSavedTask, touchesWebsiteLogins, useTaskLoginsBeingSaved, useTaskWebsiteLogins, type TaskSave,
} from '@/components/workspaces/useTaskWebsiteLogins'
import { AcceptanceCriteriaEditor } from '@/components/workspaces/AcceptanceCriteriaEditor'
import { DefinitionOfDoneEditor } from '@/components/workspaces/DefinitionOfDoneEditor'
import {
  RecurrenceEditor,
  compileRecurrence,
  parseRruleString,
  validateRecurrenceState,
  type RecurrenceValue,
} from '@/components/calendar/RecurrenceEditor'
import { useOccurrences } from '@/lib/calendar/useOccurrences'
import type { TaskOccurrenceSet, TaskUpdateRequest } from '@/lib/api/generated/openapi-types'
import { sameRecurrence } from '@/lib/calendar/recurrence'
import { resolveRunForOccurrence } from '@/lib/calendar/eventMapping'
import { formatDateTime } from '@/lib/dateFormat'
import type { TaskRunOccurrenceContext } from '@/lib/taskRuns'
import { TaskRunStatusField } from '@/components/workspaces/TaskRunStatusField'
import { TaskChecklistField } from '@/components/workspaces/TaskChecklistField'
import { TaskResultField } from '@/components/workspaces/TaskResultField'
import { OpenInChatButton } from '@/components/workspaces/OpenInChatButton'
import { TaskRunsList } from '@/components/workspaces/TaskRunsList'

export interface CalendarEventSlideOverProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  workspaceId: string
  /** null = create mode; non-null = series-edit mode. */
  task: Task | null
  /** Create-mode only: pre-fills the Date & time field (e.g. from a day-cell click). */
  initialDate?: Date
  /**
   * The occurrence instant the operator clicked to open this slide-over
   * (ADR-050 RD8 / task-run-history-spec §4.3) — e.g. from an individual
   * `task-occurrence` calendar chip. Re-points the Run status / Result /
   * Open-in-Chat sections at THAT SPECIFIC occurrence's run instead of the
   * task-level aggregate. `null`/omitted for a series-config edit or a
   * normal (non-recurring) task — those keep the existing task-level
   * behaviour.
   */
  selectedOccurrenceMs?: number | null
  /**
   * The day-window `[startMs, endMs)` of a clicked aggregated bucket chip
   * (`task-occurrence-agg`), when this slide-over was opened from a bucket
   * instead of an individual occurrence (H2 fix, task-run-history-spec
   * §4.3 — "a bucket click opens a mini-list of that day's runs"). When
   * set, the task-level status/result/chat sections are SUPPRESSED — left
   * alone they would silently fall back to task.status/task.result/
   * task.session_id, i.e. the most recent fire OVERALL, which may be from a
   * different day than the bucket clicked — and a day-scoped run list
   * (`TaskRunsList`'s `dayRange`) renders in their place. `null`/omitted
   * for the individual-occurrence and series-config-edit cases, which keep
   * their existing behaviour. Mutually exclusive with `selectedOccurrenceMs`
   * in practice (a click resolves to one or the other); if both were
   * somehow set, the bucket view takes precedence.
   */
  selectedBucketDayRange?: { startMs: number; endMs: number } | null
}

// Stable empty scope for the Agent picker's items list while the
// workspace-team query is still loading — see the `SmartSelect items=` usage
// below for why this must not be the full unscoped roster.
const EMPTY_TEAM_SCOPE: Set<string> = new Set()

// ── Trigger classification (local — no client cron/RRULE math) ─────────────

function isRruleTrigger(trigger?: TaskTrigger | null): trigger is TaskTrigger & {
  config: { rrule: string; dtstart_ms: number }
} {
  return (
    trigger?.type === 'recurring' &&
    typeof trigger.config?.rrule === 'string' &&
    typeof trigger.config?.dtstart_ms === 'number'
  )
}

function calendarEventOpeningValues(task: Task) {
  const trigger = isRruleTrigger(task.trigger) ? task.trigger : undefined
  const anchor = trigger ? new Date(trigger.config.dtstart_ms) : new Date()
  const parsed = trigger ? parseRruleString(trigger.config.rrule, anchor.getTime()) : null
  const recurrence: RecurrenceValue = parsed ? { kind: 'rrule', state: parsed } : { kind: 'none' }
  return {
    title: task.title,
    agentId: task.agent_id ?? '',
    prompt: task.prompt ?? '',
    criteria: task.criteria ?? [],
    dod: task.dod ?? [],
    runIsolated: task.run_isolated === true,
    askBeforeSteps: task.ask_before_approval_steps === true,
    recurrence,
    anchor,
    isRrule: !!trigger,
    timeZone: typeof trigger?.config.tz === 'string' ? trigger.config.tz : undefined,
  }
}

// ── Occurrence preview helpers (server-sourced only, FR-020) ───────────────

function setInstants(set: TaskOccurrenceSet): number[] {
  return [...set.occurrences_ms, ...set.day_buckets.map((b) => b.first_ms)]
}

function upcomingInstants(set: TaskOccurrenceSet, limit: number): number[] {
  return setInstants(set).sort((a, b) => a - b).slice(0, limit)
}

const PREVIEW_WINDOW_MS = 30 * 24 * 60 * 60 * 1000 // 30 days — short enough to stay well within useOccurrences' own caps

/** Save button label — a small named helper instead of a nested ternary (F6). */
function saveButtonLabel(isPending: boolean, isEdit: boolean): string {
  if (isPending) return 'Saving…'
  return isEdit ? 'Save' : 'Create'
}

export function CalendarEventSlideOver({
  open,
  onOpenChange,
  workspaceId,
  task,
  initialDate,
  selectedOccurrenceMs,
  selectedBucketDayRange,
}: CalendarEventSlideOverProps) {
  const queryClient = useQueryClient()
  const addToast = useUiStore((s) => s.addToast)
  const username = useAuthStore((s) => s.username)

  const isEdit = task != null
  const createInitialDate = isEdit ? undefined : initialDate
  const [opening, setOpening] = useState<ReturnType<typeof calendarEventOpeningValues> | null>(null)
  // H2 fix — see the prop doc comment. Bucket takes precedence if somehow
  // both were set.
  const hasBucketContext = isEdit && selectedBucketDayRange != null

  const [title, setTitle] = useState('')
  const [agentId, setAgentId] = useState('')
  const [prompt, setPrompt] = useState('')
  const [anchorDate, setAnchorDate] = useState<Date | null>(null)
  const [recurrence, setRecurrence] = useState<RecurrenceValue>({ kind: 'none' })
  const [recurrenceValid, setRecurrenceValid] = useState(true)
  const [loginDraftEdited, setLoginDraftEdited] = useState(false)
  // session-core FR-017: forces every run into a fresh independent chat.
  const [runIsolated, setRunIsolated] = useState(false)
  // Every step set to Ask waits for a person in the runs of this task.
  const [askBeforeSteps, setAskBeforeSteps] = useState(false)
  const [titleError, setTitleError] = useState('')
  const [saveError, setSaveError] = useState<string | null>(null)
  // GOAL-FR-047/FR-053/D-C (R-26) — the calendar slide-over gets the same
  // two mandatory editors CreateTaskSlideOver has, on BOTH its create and
  // edit paths: a normal task and a scheduled task are judged identically.
  const [criteria, setCriteria] = useState<AcceptanceCriterion[]>([])
  const [dod, setDod] = useState<AcceptanceCriterion[]>([])
  const [criteriaError, setCriteriaError] = useState('')
  const [dodError, setDodError] = useState('')
  // Buffered checklist for CREATE mode (no task exists yet, so items can't be
  // persisted per-edit like the EDIT slide-over does). Folded into the create
  // request on Save. Unused in EDIT mode, where TaskChecklistField is task-bound.
  const [draftTodos, setDraftTodos] = useState<Todo[]>([])
  // browser-agent-parity FR-051: the logins this task may use unattended.
  const websiteLogins = useTaskWebsiteLogins({
    agentId,
    savedAgentId: task?.agent_id ?? '',
    workspaceId,
    approved: task?.approved_logins,
    enabled: open,
  })

  // The date/time picker displays minutes, not seconds. Going back to the
  // displayed time should not round or re-anchor the stored schedule.
  const anchorChanged = opening != null && (anchorDate == null ||
    Math.floor(anchorDate.getTime() / 60_000) !== Math.floor(opening.anchor.getTime() / 60_000))
  const scheduleChanged = opening != null && (anchorChanged || !sameRecurrence(opening.recurrence, recurrence))

  // Load a new draft on open or target change, not on a refresh of the same task.
  useEffect(() => {
    if (!open) return
    const values = task ? calendarEventOpeningValues(task) : null
    setOpening(values)
    setTitle(values?.title ?? '')
    setAgentId(values?.agentId ?? '')
    setPrompt(values?.prompt ?? '')
    setCriteria(values?.criteria ?? [])
    setDod(values?.dod ?? [])
    setRunIsolated(values?.runIsolated ?? false)
    setAskBeforeSteps(values?.askBeforeSteps ?? false)
    setAnchorDate(values?.anchor ?? createInitialDate ?? new Date())
    setRecurrence(values?.recurrence ?? { kind: 'none' })
    setTitleError('')
    setSaveError(null)
    setCriteriaError('')
    setDodError('')
    setLoginDraftEdited(false)
    websiteLogins.reset()
    setDraftTodos([])
  }, [open, task?.id, createInitialDate])

  // ── Agent roster (mirrors CreateTaskSlideOver / TaskDetailPanel) ───────────
  const { data: agents = [] } = useQuery({
    queryKey: ['agents'],
    queryFn: fetchAgents,
    staleTime: 60_000,
  })
  const { teamIds, isLoading: teamLoading, isError: teamError } = useWorkspaceTeamIds(workspaceId)

  // ── FR-020 upcoming-runs preview — server-sourced, short window ────────────
  const previewRange = useMemo(() => {
    const from = Date.now()
    return { from, to: from + PREVIEW_WINDOW_MS }
  }, [open, task?.id])
  const previewQuery = useOccurrences({
    workspaceId,
    activeStart: new Date(previewRange.from),
    activeEnd: new Date(previewRange.to),
    enabled: open && isEdit && !!workspaceId,
  })
  const { isError: previewError } = previewQuery
  const previewSet = useMemo(
    () => previewQuery.data?.find((s) => s.task_id === task?.id) ?? null,
    [previewQuery.data, task?.id],
  )
  const upcomingPreview = previewSet ? upcomingInstants(previewSet, 3) : []

  // ── ADR-050 RD8 / spec §4.3 — resolve the clicked occurrence's own run ─────
  // A calendar occurrence chip carries selectedOccurrenceMs; re-point the
  // Run status / Result / Open-in-Chat sections at THAT occurrence's run
  // instead of the task-level mirror (which only ever reflects the LATEST
  // fire). Absent selectedOccurrenceMs → those sections keep their existing
  // task-level behaviour untouched.
  const hasOccurrenceContext = isEdit && selectedOccurrenceMs != null
  const runsForOccurrenceQuery = useQuery({
    queryKey: tasksQueryKeys.runs(task?.id ?? ''),
    // Guarded by `enabled` below — task is non-null whenever hasOccurrenceContext.
    queryFn: () => fetchTaskRuns(task!.id),
    enabled: open && hasOccurrenceContext,
  })
  // Resolution itself (newest-run tie-break, server-matching) lives in
  // `resolveRunForOccurrence` (eventMapping.ts) — imported, not
  // reimplemented, so the slide-over can never drift from the calendar
  // chip's own occurrence→run join logic.
  const resolvedRun = useMemo<TaskRun | undefined>(() => {
    if (!hasOccurrenceContext || !runsForOccurrenceQuery.data || selectedOccurrenceMs == null) return undefined
    return resolveRunForOccurrence(runsForOccurrenceQuery.data, selectedOccurrenceMs)
  }, [hasOccurrenceContext, runsForOccurrenceQuery.data, selectedOccurrenceMs])
  // A resolved-run section is shown only when there's no occurrence context
  // (task-level fallback) OR a run was actually found — a future occurrence
  // with no run yet shows ONLY TaskRunStatusField's "Run now" (spec §4.3).
  const showResultAndChat = !hasOccurrenceContext || !!resolvedRun
  // M7 fix — fold the occurrence instant + its resolved run into ONE object,
  // built here once and passed identically to TaskRunStatusField/
  // TaskResultField/OpenInChatButton so the three siblings can never
  // disagree about which occurrence a `run` belongs to.
  const occurrenceContext = useMemo<TaskRunOccurrenceContext | undefined>(
    () => (hasOccurrenceContext && selectedOccurrenceMs != null ? { ms: selectedOccurrenceMs, run: resolvedRun } : undefined),
    [hasOccurrenceContext, selectedOccurrenceMs, resolvedRun],
  )

  // ── Trigger construction (FR-024) ───────────────────────────────────────────
  function buildTriggerForSave(): TaskTrigger {
    if (recurrence.kind === 'none') {
      return { type: 'once', config: { at_ms: (anchorDate ?? new Date()).getTime() } }
    }
    // Fresh compile — anchors in the browser zone for a create (Timezone
    // Semantics §1); an existing RRULE series being
    // re-anchored keeps its OWN stored zone instead (FR-024) — re-anchoring
    // dtstart must not silently change the series' timezone too.
    const anchor = opening?.isRrule && !anchorChanged
      ? new Date()
      : (anchorDate ?? new Date())
    return { type: 'recurring', config: { ...compileRecurrence(recurrence.state, anchor, opening?.timeZone) } }
  }

  function invalidateCalendarQueries() {
    queryClient.invalidateQueries({ queryKey: tasksQueryKeys.list() })
    queryClient.invalidateQueries({ queryKey: ['tasks', 'occurrences'] })
  }

  const createMutation = useMutation({
    mutationFn: (body: TaskCreateRequest) => createTask(body),
    onSuccess: () => {
      invalidateCalendarQueries()
      addToast({ message: 'Event created', variant: 'success' })
      onOpenChange(false)
    },
    onError: (err, body) => {
      setSaveError(getErrorMessage(err, 'Failed to create event'))
      if (body.approved_login_references) void websiteLogins.reload()
    },
  })

  const updateMutation = useMutation({
    mutationKey: TASK_SAVE_KEY,
    mutationFn: ({ id, data }: TaskSave) => updateTask(id, data),
    onSuccess: (saved, { data }) => {
      if (touchesWebsiteLogins(data)) showSavedTask(queryClient, saved)
      invalidateCalendarQueries()
      addToast({ message: 'Event updated', variant: 'success' })
      onOpenChange(false)
    },
    onError: (err, { data }) => {
      setSaveError(getErrorMessage(err, 'Failed to update event'))
      if (data.approved_login_references) void websiteLogins.reload()
    },
  })

  const isPending = createMutation.isPending || updateMutation.isPending
  // A save of the same task that the task panel started.
  const loginsBeingSaved = useTaskLoginsBeingSaved(task?.id)

  function handleAgentChange(next: string) {
    if (next === agentId) return
    websiteLogins.agentChanged()
    setLoginDraftEdited(true)
    setAgentId(next)
  }

  function handleAnchorChange(d: Date | null) {
    setAnchorDate(d)
    setSaveError(null)
  }

  function handleRecurrenceChange(v: RecurrenceValue) {
    setRecurrence(v)
    setSaveError(null)
  }

  // A scheduled task's agent is its only executor and its prompt is its only
  // instruction (Task.Prompt — pkg/agent/task_executor.go:462) — a fired
  // task with neither gets nothing to do and no one to do it. Both are
  // therefore hard-required, gating Save reactively (like `recurrenceValid`)
  // rather than only on click — a fresh panel cannot be saved until both are
  // set. Title stays click-validated (existing behavior, unchanged).
  const agentSelected = agentId.trim().length > 0
  const trimmedPrompt = prompt.trim()
  const promptEmpty = trimmedPrompt.length === 0

  function buildEditPatch(current: Task, baseline: NonNullable<typeof opening>, trimmed: string): TaskUpdateRequest {
    const data: TaskUpdateRequest = {}
    if (trimmed !== baseline.title.trim()) data.title = trimmed
    const agentChanged = agentId !== baseline.agentId
    if (agentChanged) data.agent_id = agentId
    if (trimmedPrompt !== baseline.prompt.trim()) data.prompt = trimmedPrompt
    if (runIsolated !== baseline.runIsolated) data.run_isolated = runIsolated
    if (askBeforeSteps !== baseline.askBeforeSteps) data.ask_before_approval_steps = askBeforeSteps

    const criteriaChanged = JSON.stringify(criteria) !== JSON.stringify(baseline.criteria)
    const dodChanged = JSON.stringify(dod) !== JSON.stringify(baseline.dod)
    if (criteriaChanged || dodChanged) {
      // A paired goal is exposed through DoD and its try limit. Bootstrapping
      // a missing goal requires both lists in the same request.
      const needsGoal = current.goal_max_rounds === undefined && !current.dod?.length
      if (criteriaChanged) data.criteria = criteria
      else if (needsGoal) data.criteria = current.criteria ?? []
      if (dodChanged) data.dod = dod
      else if (needsGoal) data.dod = current.dod ?? []
    }

    const references = websiteLogins.changedReferences
    // A refresh alone can change the login list for the saved agent. A real
    // reassignment clears the old approvals on the server; send only new ticks.
    if (loginDraftEdited && references !== undefined &&
      (references.length > 0 || (!agentChanged && agentId === current.agent_id))) {
      data.approved_login_references = references
    }
    return data
  }

  function handleSave() {
    if (isPending || (task && !opening)) return
    const trimmed = title.trim()
    const data = task && opening ? buildEditPatch(task, opening, trimmed) : undefined
    if (data && !scheduleChanged && !websiteLogins.mustChooseAgain && Object.keys(data).length === 0) {
      onOpenChange(false)
      return
    }
    // F4 defense-in-depth: the Save button is already disabled while the
    // Repeat section reports an invalid state, but don't rely on that alone
    // — re-check here too.
    if (recurrence.kind === 'rrule' && !validateRecurrenceState(recurrence.state).valid) {
      return
    }
    if (!trimmed) {
      setTitleError('Title is required')
      return
    }
    setTitleError('')
    // Defense-in-depth (mirrors the recurrence check above): Save is already
    // disabled while these are unset, but don't rely on that alone.
    if (!agentSelected || promptEmpty) {
      setSaveError('Select an agent and add instructions before saving.')
      return
    }
    // GOAL-FR-047/D-C — mandatory on this surface too, at both create and
    // edit: refuse a save that would leave the task with no acceptance
    // criteria or no definition-of-done item, matching FR-047's HTTP 400
    // on the update path. Checked independently so the refusal says which
    // is missing, rather than stopping at the first failure.
    let blockedByCriteria = false
    if ((data?.criteria ?? criteria).length === 0) {
      setCriteriaError('Add at least one acceptance criterion.')
      blockedByCriteria = true
    } else {
      setCriteriaError('')
    }
    if ((data?.dod ?? dod).length === 0) {
      setDodError('Add at least one definition-of-done item.')
      blockedByCriteria = true
    } else {
      setDodError('')
    }
    if (blockedByCriteria) return
    if (!anchorDate) {
      setSaveError('Pick a date and time for this event.')
      return
    }
    if (websiteLogins.mustChooseAgain) {
      setSaveError('A website login you ticked was replaced or deleted. Tick the new one, or remove it from the list.')
      return
    }
    setSaveError(null)

    // F-SFH6: buildTriggerForSave reaches the rrule lib's optionsToString —
    // an exception there must not fire uncaught inside this click handler
    // (which would leave the button silently dead with no feedback).
    let trigger: TaskTrigger | undefined
    try {
      if (!task || scheduleChanged) trigger = buildTriggerForSave()
    } catch (err) {
      setSaveError(getErrorMessage(err, 'Failed to build the schedule for this event'))
      return
    }

    if (task && data) {
      if (trigger) data.trigger = trigger
      updateMutation.mutate({ id: task.id, data })
    } else if (trigger) {
      const approvedLogins = websiteLogins.changedReferences
        ? { approved_login_references: websiteLogins.changedReferences }
        : {}
      createMutation.mutate({
        title: trimmed,
        action: 'llm',
        workspace_id: workspaceId,
        surface: 'user',
        priority: 3,
        agent_id: agentId,
        prompt: trimmedPrompt,
        criteria,
        dod,
        trigger,
        run_isolated: runIsolated,
        ...(askBeforeSteps ? { ask_before_approval_steps: true } : {}),
        ...approvedLogins,
        // Fold the buffered create-mode checklist into the new task; omit when
        // empty to keep the request minimal.
        ...(draftTodos.length > 0 ? { todos: draftTodos } : {}),
      })
    }
  }

  const saveDisabled = isPending || !recurrenceValid || !agentSelected || promptEmpty

  return (
    <Sheet open={open} onOpenChange={(next) => { if (!next) onOpenChange(false) }}>
      <SheetContent side="right" className="w-full sm:max-w-md flex flex-col p-0">
        <SheetHeader className="px-[var(--space-4)] pr-[var(--space-7)]">
          <SheetTitle>{isEdit ? 'Edit event' : 'New event'}</SheetTitle>
        </SheetHeader>

        <div className="flex flex-col flex-1 gap-[var(--space-3)] px-[var(--space-4)] py-[var(--space-3)] overflow-y-auto">
          {/* Title */}
          <div className="flex flex-col gap-[var(--space-2)]">
            <Label htmlFor="ces-title">
              Title <span className="text-[var(--color-error)]">*</span>
            </Label>
            <Input
              id="ces-title"
              value={title}
              onChange={(e) => { setTitle(e.target.value); setTitleError('') }}
              placeholder="Event title"
              autoFocus
              maxLength={200}
              aria-invalid={!!titleError}
              aria-describedby={titleError ? 'ces-title-error' : undefined}
            />
            <FormError id="ces-title-error" error={titleError || null} />
          </div>

          {/* Agent — required: a scheduled task's only executor. */}
          <div className="flex flex-col gap-[var(--space-2)]">
            <Label>
              Agent <span className="text-[var(--color-error)]">*</span>
            </Label>
            <SmartSelect
              value={agentId}
              onValueChange={handleAgentChange}
              placeholder={teamLoading ? 'Loading team…' : 'Select an agent'}
              disabled={teamLoading}
              triggerClassName="h-9 text-sm"
              ariaLabel="Agent"
              items={
                // While the team-set query is in flight, don't feed the full
                // unscoped global roster into the picker — SmartSelect swaps
                // its underlying implementation (and thus its accessible
                // role: implicit "button" vs. explicit "combobox") based on
                // item COUNT (SEARCHABLE_THRESHOLD=5 in smart-select.tsx). A
                // real install's global agent roster is commonly >5 while a
                // workspace's own team is commonly <=5, so feeding the
                // unscoped roster in here made the control's accessible
                // identity flip the instant the query resolved — breaking
                // role-based automation/assistive-tech interaction with a
                // control that was ALREADY disabled and offering nothing
                // selectable. Scoping to an empty team set (falling through
                // to just the current assignee, if any, via
                // `currentAssigneeId`) keeps the item count — and therefore
                // the rendered branch — stable across the loading→resolved
                // transition for the common (<=5-member team) case, while
                // still showing an edited task's already-assigned agent by
                // name instead of a blank placeholder.
                teamLoading
                  ? buildTaskAssigneeItems(agents, {
                      teamScope: { kind: 'scoped', ids: EMPTY_TEAM_SCOPE },
                      currentAssigneeId: task?.agent_id,
                    })
                  : buildTaskAssigneeItems(agents, {
                      teamScope: teamIds ? { kind: 'scoped', ids: teamIds } : { kind: 'unscoped' },
                      currentAssigneeId: task?.agent_id,
                    })
              }
            />
            {teamError && (
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                Team list unavailable — showing all agents
              </p>
            )}
            <FormError
              id="ces-agent-error"
              error={agentSelected ? null : 'Select an agent to run this task.'}
            />
          </div>

          <TaskWebsiteLogins
            logins={websiteLogins}
            onToggle={(reference, tick) => {
              websiteLogins.toggle(reference, tick)
              setLoginDraftEdited(true)
            }}
            disabled={isPending}
            locked={loginsBeingSaved}
          />

          {/* Instruction (prompt) — required: the agent's only execution
              instruction each time this task fires (Task.Prompt,
              pkg/agent/task_executor.go:462). Empty prompt → the agent gets
              only "# Task: <title>" and nothing to actually do. */}
          <div className="flex flex-col gap-[var(--space-2)]">
            <Label htmlFor="ces-prompt">
              Instruction <span className="text-[var(--color-error)]">*</span>
            </Label>
            <Textarea
              id="ces-prompt"
              value={prompt}
              onChange={(e) => setPrompt(e.target.value)}
              placeholder="Describe what the agent should do each time this runs…"
              rows={4}
              maxLength={10000}
              className="text-[length:var(--type-utility-xs-size)] font-mono resize-none"
              aria-invalid={promptEmpty}
              aria-describedby={promptEmpty ? 'ces-prompt-error' : undefined}
            />
            <FormError
              id="ces-prompt-error"
              error={promptEmpty ? 'Instructions are required.' : null}
            />
          </div>

          {/* Acceptance criteria (GOAL-FR-047/FR-053, D-C/R-26) — the same
              mandatory editor CreateTaskSlideOver has, on both this
              surface's create AND edit paths. */}
          <div className="flex flex-col gap-[var(--space-2)]">
            <Label>
              Acceptance criteria <span className="text-[var(--color-error)]">*</span>
            </Label>
            <AcceptanceCriteriaEditor
              criteria={criteria}
              onChange={(next) => { setCriteria(next); setCriteriaError('') }}
              currentAuthor={{ kind: 'user', id: username ?? 'operator' }}
            />
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">Add at least one.</p>
            {criteriaError && (
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{criteriaError}</p>
            )}
          </div>

          {/* Definition of Done (GOAL-FR-003/FR-048/FR-053, D-C/R-26) —
              same mandatory second list, same rule, on this surface too.
              `DefinitionOfDoneEditor` (U1) supplies its own label/asterisk/
              helper text. */}
          <div className="flex flex-col gap-[var(--space-1)]">
            <DefinitionOfDoneEditor
              dod={dod}
              onChange={(next) => { setDod(next); setDodError('') }}
              currentAuthor={{ kind: 'user', id: username ?? 'operator' }}
            />
            {dodError && (
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-error)]">{dodError}</p>
            )}
          </div>

          {/* Date & time (the recurrence anchor) */}
          <div className="flex flex-col gap-[var(--space-2)]">
            <Label htmlFor="ces-anchor">
              Date &amp; time
            </Label>
            <DateTimePicker
              id="ces-anchor"
              aria-label="Date and time"
              value={anchorDate}
              onChange={handleAnchorChange}
            />
          </div>

          {/* Repeat section */}
          <div className="flex flex-col gap-[var(--space-1)]">
            <RecurrenceEditor
              value={recurrence}
              onChange={handleRecurrenceChange}
              anchor={anchorDate ?? new Date()}
              tz={opening?.timeZone}
              disabled={isPending}
              onValidityChange={setRecurrenceValid}
            />
            {opening?.isRrule && scheduleChanged && (
              <p data-testid="reanchor-notice" className="text-[length:var(--type-utility-xs-size)] text-[color:var(--color-warning)]">
                Changing the schedule restarts the occurrence count, starting from now.
              </p>
            )}
          </div>

          {/* session-core FR-017: the only run-mode control. Unchecked, the run
              mode is derived from who owns the work (a main assignee runs as a
              fresh child of its main; a worker runs isolated once or continues
              its own chat when recurring). */}
          <div className="flex items-start gap-[var(--space-2)]">
            <Checkbox
              id="ces-run-isolated"
              checked={runIsolated}
              onCheckedChange={(next) => setRunIsolated(next === true)}
              disabled={isPending}
            />
            <div className="flex flex-col gap-[var(--space-0-5)]">
              <Label htmlFor="ces-run-isolated">Run isolated</Label>
              <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]">
                Every run starts in a fresh, independent chat.
              </p>
            </div>
          </div>

          <AskBeforeStepsField
            id="ces-ask-before-steps"
            checked={!askBeforeSteps}
            onCheckedChange={(auto) => setAskBeforeSteps(!auto)}
            disabled={isPending}
          />

          {/* FR-020: upcoming fires preview, server-sourced (edit mode, active RRULE only) */}
          {opening?.isRrule && previewError && (
            <p className="text-[length:var(--type-utility-xs-size)] text-[var(--color-muted)]" data-testid="upcoming-preview-error">
              Couldn't load upcoming run times.
            </p>
          )}
          {opening?.isRrule && !previewError && upcomingPreview.length > 0 && (
            <div className="flex flex-col gap-[var(--space-1)]" data-testid="upcoming-occurrences-preview">
              <span className="text-[length:var(--type-caption-size)] font-semibold uppercase tracking-wider text-[var(--color-muted)]">
                Upcoming
              </span>
              <ul className="text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] space-y-[var(--space-0-5)]">
                {upcomingPreview.map((ms) => (
                  <li key={ms}>{formatDateTime(ms)}</li>
                ))}
              </ul>
            </div>
          )}

          {/* Task-lifecycle sections. Recurring tasks are excluded from
              Board/List (US-3), so this slide-over is a recurring task's ONLY
              surface — without these, its checklist, run status, result, and
              chat link would be reachable nowhere. Reused verbatim from
              TaskDetailPanel (single source of truth); in EDIT they run their
              OWN mutations, independent of the Save button (which governs only
              title/agent/instruction/recurrence). Run status / result / chat
              link require an executed task, so they are EDIT-only; the
              checklist is offered in CREATE too (buffered, persisted on Save). */}
          {isEdit && task ? (
            <div className="flex flex-col gap-[var(--space-3)] pt-[var(--space-3)] border-t border-[var(--color-border)]">
              {hasBucketContext ? (
                <>
                  {/* H2 fix — a bucket click shows THAT DAY's runs, never the
                      task-level status/result/chat mirror (which reflects the
                      most recent fire OVERALL and may be from a different
                      day). TaskChecklistField stays — it's task-scoped, not
                      occurrence/day-scoped. */}
                  <TaskChecklistField task={task} />
                  <TaskRunsList
                    taskId={task.id}
                    dayRange={selectedBucketDayRange!}
                    onNavigate={() => onOpenChange(false)}
                  />
                </>
              ) : (
                <>
                  {hasOccurrenceContext && runsForOccurrenceQuery.isError && (
                    <p
                      className="text-[length:var(--type-utility-xs-size)] text-[color:var(--color-error)]"
                      data-testid="occurrence-run-resolve-error"
                    >
                      Couldn't load this occurrence's run status.
                    </p>
                  )}
                  <TaskRunStatusField task={task} occurrence={occurrenceContext} />
                  <TaskChecklistField task={task} />
                  {showResultAndChat && <TaskResultField task={task} occurrence={occurrenceContext} />}
                  {showResultAndChat && (
                    <OpenInChatButton task={task} occurrence={occurrenceContext} onNavigate={() => onOpenChange(false)} />
                  )}
                  {/* RD8 — always embed run history so it survives a schedule
                      edit, independent of whether the current trigger can
                      still project a given run's occurrence_ms (spec
                      §4.3/§3.6). */}
                  <TaskRunsList taskId={task.id} onNavigate={() => onOpenChange(false)} />
                </>
              )}
            </div>
          ) : (
            <div className="flex flex-col gap-[var(--space-3)] pt-[var(--space-3)] border-t border-[var(--color-border)]">
              <TaskChecklistField value={draftTodos} onChange={setDraftTodos} />
            </div>
          )}
        </div>

        {/* Directly above the buttons, so that it can't be scrolled out of view. */}
        <FormError id="ces-save-error" error={saveError} className="mt-0 flex-shrink-0 px-[var(--space-4)] pt-[var(--space-2-5)]" />
        <SheetFooter className="flex-row gap-[var(--space-2)] px-[var(--space-4)] py-[var(--space-3)] flex-shrink-0">
          <Button
            type="button"
            variant="ghost"
            onClick={() => onOpenChange(false)}
            disabled={isPending}
            className="flex-1"
          >
            Cancel
          </Button>
          <Button
            type="button"
            onClick={handleSave}
            disabled={saveDisabled}
            className="flex-1 bg-[var(--color-accent)] text-[var(--color-primary)] hover:bg-[var(--color-accent)]/90"
          >
            {saveButtonLabel(isPending, isEdit)}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
