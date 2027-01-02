// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package task is the single source of truth for the unified Task entity
// (Sprint 2, Tier 2). It replaces the two legacy stores — pkg/boardtask (GTD
// board) and pkg/taskstore (workflow queue) — with one per-entity JSON store
// under ~/.omnipus/tasks/<id>.json.
//
// There is no back-compat (remediation Detail #7): one entity, one 6-state
// status vocabulary (ADR-051 D5 removed `planning`), one create/update path.
// The store carries over from
// pkg/boardtask: the blocked_by DAG cycle validator (self-edge / 2-node /
// N-node cycle rejection, max depth 50, orphan-edge drop on boot via
// DropOrphanEdges) and the auto-advance behavior (blocked → next when every
// dependency reaches done).
//
// Concurrency: per-entity read-modify-write paths are serialized by the
// process-wide 64-shard StripedLock (lock.go) keyed by task ID, with an
// advisory flock on the file itself for cross-process safety on Linux/macOS.
package task

import (
	"encoding/json"
	"time"
)

// Status is the unified 6-state task lifecycle (remediation Detail #1;
// ADR-051 D5 removed the redundant `planning` status now that Plans are
// first-class — existing `planning` tasks are backfilled to `next`, see
// MigratePlanningStatusToNext in migrate_planning_status.go).
//
//	inbox → next → in_progress → done   (+ failed)
//
// with blocked an auto side-state (set when a dependency is unmet, cleared to
// next when every blocked_by dep reaches done).
type Status string

// The six canonical task statuses. These are the ONLY valid Status values.
const (
	StatusInbox      Status = "inbox"       // captured / untriaged
	StatusNext       Status = "next"        // triaged & ready to start
	StatusInProgress Status = "in_progress" // worked by a human OR agent
	StatusBlocked    Status = "blocked"     // auto side-state: unmet dependency
	// StatusDone is terminal success — of the RUN that just finished. For a
	// task with a repeating trigger (Trigger.IsRepeating: recurring) the
	// SERIES continues past this status: the scheduler re-arms the next
	// occurrence regardless (pkg/agent/task_trigger.go OnTaskUpserted), and
	// only trigger removal or RRULE exhaustion (COUNT/UNTIL) actually retires
	// it. "Terminal" here describes the current/last run's outcome, not that
	// no further run will happen.
	StatusDone Status = "done"
	// StatusFailed is terminal failure — of the RUN that just finished. Same
	// series-survives-terminal-status caveat as StatusDone applies for a
	// repeating trigger.
	StatusFailed Status = "failed"
)

// validStatuses is the set of allowed Status values.
var validStatuses = map[Status]bool{
	StatusInbox:      true,
	StatusNext:       true,
	StatusInProgress: true,
	StatusBlocked:    true,
	StatusDone:       true,
	StatusFailed:     true,
}

// IsValidStatus reports whether s is one of the six canonical statuses.
func IsValidStatus(s Status) bool { return validStatuses[s] }

// IsTerminal reports whether s is a terminal status (done or failed).
func IsTerminal(s Status) bool { return s == StatusDone || s == StatusFailed }

// CancelReason discriminates why a Status=failed task was cancelled (ADR-052
// FR-028, mirrors plan.Plan.FailedReason — pkg/plan/plan.go:148). It is set
// only when Status == StatusFailed; empty for every other failure path (e.g.
// attempt-limit exhaustion leaves it empty) and for every non-failed status.
// A restart/re-run clears it (ADR-052 FR-028: "a re-run task is no longer
// 'stopped by user'"; mirrors FR-016's Plan.FailedReason clear on restart).
type CancelReason string

// CancelReasonStoppedByUser is the only cancel reason today: a user-initiated
// Stop (handleTaskStop, pkg/gateway/rest_tasks.go). The type mirrors
// plan.FailedReason's shape so future genuine task-level failure reasons
// (were one ever needed) slot in the same way.
const CancelReasonStoppedByUser CancelReason = "stopped_by_user"

// validCancelReasons is the set of allowed non-empty CancelReason values.
var validCancelReasons = map[CancelReason]bool{
	CancelReasonStoppedByUser: true,
}

// IsValidCancelReason reports whether r is a known, explicit cancel reason.
func IsValidCancelReason(r CancelReason) bool { return validCancelReasons[r] }

// Action is the kind of work a task performs (remediation D4). Tier 2 ships
// `llm` only; the type reserves room for future action types (human/tool/notify/sub_workflow).
type Action string

// ActionLLM is the only Tier-2 action: run an agent.
const ActionLLM Action = "llm"

// IsValidAction reports whether a is a known (Tier-2) action.
func IsValidAction(a Action) bool { return a == ActionLLM }

// Surface marks which UI surface owns a task (remediation Detail #5).
type Surface string

// Surface values. `user` shows on all general views; `heartbeat` is hidden
// from general views and rendered only by its owning feature (agent profile).
const (
	SurfaceUser      Surface = "user"
	SurfaceHeartbeat Surface = "heartbeat"
)

// IsValidSurface reports whether s is a known surface.
func IsValidSurface(s Surface) bool { return s == SurfaceUser || s == SurfaceHeartbeat }

// TriggerType is the discriminator for a TaskTrigger (remediation Detail #3).
// Tier 2 ships time-only kinds; future growth adds event kinds additively (design intent — do not build in this release).
type TriggerType string

// Trigger kinds (Tier 2, time-only).
const (
	TriggerManual    TriggerType = "manual"    // no auto trigger; starts on drag-to-in_progress / Run
	TriggerOnce      TriggerType = "once"      // fire exactly once at config.at_ms
	TriggerRecurring TriggerType = "recurring" // fire on config.rrule
)

// IsValidTriggerType reports whether t is a known (Tier-2) trigger kind.
func IsValidTriggerType(t TriggerType) bool {
	switch t {
	case TriggerManual, TriggerOnce, TriggerRecurring:
		return true
	default:
		return false
	}
}

// TriggerConfig holds the kind-specific parameters of a TaskTrigger. The
// relevant subset depends on the trigger Type. This is the open growth surface
// for future event kinds — they add their own keys here without changing the
// outer shape.
type TriggerConfig struct {
	// AtMs is the Unix epoch-milliseconds instant for a `once` fire.
	AtMs *int64 `json:"at_ms,omitempty"`
	// Rrule is the RFC 5545 RRULE body for a `recurring` fire (Calendar
	// Recurrence Redesign). Requires DtstartMs and Tz.
	Rrule *string `json:"rrule,omitempty"`
	// DtstartMs is the anchor instant (Unix epoch milliseconds) for Rrule —
	// the first occurrence's wall-clock moment. Required sibling of Rrule.
	DtstartMs *int64 `json:"dtstart_ms,omitempty"`
	// Tz is the IANA timezone name Rrule's wall-clock times are interpreted
	// in. Required sibling of Rrule.
	Tz *string `json:"tz,omitempty"`
}

// Trigger is when (and how) a task fires (remediation Detail #3). Modeled as
// an extensible {type, config} shape so the future multi-trigger growth path grows
// additively, but Tier-2-restricted to time-only kinds.
type Trigger struct {
	Type   TriggerType   `json:"type"`
	Config TriggerConfig `json:"config"`
}

// IsRepeating reports whether tr's series survives a per-run terminal status
// (done/failed) — a `recurring` (rrule) trigger keeps firing after any single run's outcome; only trigger
// removal/change-to-manual or RRULE exhaustion (COUNT/UNTIL) actually ends
// the series. `once` (and manual/nil) is deliberately excluded: its single
// occurrence IS its whole series. nil-safe: a nil trigger is not repeating.
//
// Single source of truth for this predicate — pkg/agent/task_trigger.go's
// OnTaskUpserted and pkg/gateway/rest_tasks.go's occurrence-selection filter
// both call this instead of each re-deriving the same type check.
func (tr *Trigger) IsRepeating() bool {
	return tr != nil && tr.Type == TriggerRecurring
}

// TodoStatus is the tri-state status of a checklist Todo.
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

// validTodoStatuses is the set of allowed TodoStatus values.
var validTodoStatuses = map[TodoStatus]bool{
	TodoPending:    true,
	TodoInProgress: true,
	TodoCompleted:  true,
}

// IsValidTodoStatus reports whether s is one of the three canonical todo statuses.
func IsValidTodoStatus(s TodoStatus) bool { return validTodoStatuses[s] }

// Todo is a lightweight {text, status} checklist item embedded on a task.
// A todo is NOT a task: no agent, no trigger, no ID.
type Todo struct {
	Text       string     `json:"text"`
	Status     TodoStatus `json:"status"`
	ActiveForm string     `json:"active_form,omitempty"`
}

// ScratchpadText preserves the item label and includes optional in-progress phrasing.
// Board labels continue to use Text directly.
func (td Todo) ScratchpadText() string {
	if td.ActiveForm == "" {
		return td.Text
	}
	return td.Text + " (active_form: " + td.ActiveForm + ")"
}

// UnmarshalJSON implements json.Unmarshaler for Todo.
// It tolerates legacy on-disk JSON written before the tri-state migration
// that has `"done": true|false` and no `"status"` field, upgrading those
// records to the new Status vocabulary on read.
func (td *Todo) UnmarshalJSON(data []byte) error {
	// tolerant: accept legacy {"done":bool} and new {"status":"..."}.
	var raw struct {
		Text       string `json:"text"`
		Status     string `json:"status"`
		ActiveForm string `json:"active_form"`
		Done       *bool  `json:"done"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	td.Text = raw.Text
	td.ActiveForm = raw.ActiveForm
	switch {
	case raw.Status != "":
		if s := TodoStatus(raw.Status); IsValidTodoStatus(s) {
			td.Status = s
		} else {
			td.Status = TodoPending
		}
	case raw.Done != nil && *raw.Done:
		td.Status = TodoCompleted
	case raw.Done != nil:
		td.Status = TodoPending
	default:
		td.Status = TodoPending // empty -> pending
	}
	return nil
}

// Task is the unified on-disk task entity stored at ~/.omnipus/tasks/<id>.json.
// It merges the legacy boardtask.Task and taskstore.TaskEntity into one record.
//
// not-wire-format: internal disk struct; mapped to gen.Task at the REST layer.
type Task struct { //nolint:revive // exported name matches package purpose
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// Prompt is the agent execution instruction for an `llm` action (max 10000).
	Prompt string `json:"prompt,omitempty"`
	// Scratchpad marks a task created exclusively by the set_todos facade. It is a
	// DISK-ONLY discriminator: the REST mapper (toWireTask) does NOT copy it to the
	// wire type, so it is invisible to the SPA. It lets set_todos distinguish its
	// own ephemeral tracking cards from real create_task tasks even when they share
	// the same Title, preventing the hijack bug where set_todos overwrites a real
	// user task's checklist.
	Scratchpad bool `json:"scratchpad,omitempty"`
	// OriginSessionID is the transcript session the set_todos call that created
	// this scratchpad card ran in. The facade's lookup, archival and the agent
	// loop's scratchpad note all scope to it, so one agent's concurrent sessions
	// never share, overwrite or archive each other's checklists (UAT B-1 runs 3
	// and 5: buildScratchpadNote(agentID) used to inject the agent's most recent
	// open checklist from ANY session, which the model treated as conversation
	// context). DISK-ONLY, mirroring Scratchpad: the REST mapper (toWireTask)
	// does NOT copy it to the wire type, and it MUST NOT be added to any schema
	// in contracts/. Empty on every card created before this field existed —
	// a session-scoped caller simply does not match those legacy cards.
	OriginSessionID string `json:"origin_session_id,omitempty"`
	// OriginCallID is the creating tool call. It is disk-only launch metadata
	// and is deliberately absent from the REST contract.
	OriginCallID string `json:"origin_call_id,omitempty"`
	Action       Action `json:"action"`
	Status       Status `json:"status"`
	// CancelReason is set on a Status=failed task cancelled via a user Stop
	// (ADR-052 FR-028); empty for a genuine failure (e.g. attempt-limit
	// exhaustion) and for every non-failed status. Cleared on restart/re-run.
	CancelReason CancelReason `json:"cancel_reason,omitempty"`
	// AgentID is the assigned agent. Empty for human-only tasks.
	AgentID string `json:"agent_id,omitempty"`
	// Priority is 1 (highest) – 5 (lowest); 0 = unset (treated as 3 on read).
	Priority int `json:"priority,omitempty"`
	// RunIsolated forces every run of this task into a fresh independent chat,
	// for either role (session-core FR-017). Default false: the run mode is
	// derived from the assignee (an eligible main runs as a child of that main).
	RunIsolated bool `json:"run_isolated,omitempty"`
	// AskBeforeApprovalSteps makes every run of this task, and the helpers it
	// starts, wait for a person before each step set to Ask, like a chat with
	// Auto-approve off. People see it the other way round, as the task's switch
	// "Auto": true is Auto off. False (the default, and what an older stored task
	// reads as) runs the task by itself. A change counts from the next run.
	AskBeforeApprovalSteps bool `json:"ask_before_approval_steps,omitempty"`
	// BlockedBy is the ordered DAG dependency set. A write-time cycle validator
	// rejects self-edges and cycles; orphan edges are dropped on load; max
	// depth 50.
	BlockedBy []string `json:"blocked_by,omitempty"`
	// Todos is the lightweight embedded checklist (Tier 1).
	Todos []Todo `json:"todos,omitempty"`
	// ParentTaskID links a subtask to its parent (delegation / decomposition).
	ParentTaskID string `json:"parent_task_id,omitempty"`
	// WorkspaceID is required-scoped — every task belongs to a workspace.
	WorkspaceID string `json:"workspace_id"`
	// Tags are workspace-scoped, normalized (lowercase+trim, deduped) free-form
	// labels (ADR-049 D1, ≤16 tags, each ≤64 runes). Replaces the removed
	// MilestoneID grouping; the milestone migration seeds a `milestone:<name>`
	// tag onto member tasks (migrate_milestones.go).
	Tags []string `json:"tags,omitempty"`
	// PlanID is the optional Plan (pkg/plan) this task belongs to (ADR-049
	// D1/D4). Same-workspace FK — validated at the tool/gateway layer, not the
	// store (the store accepts and persists whatever value it is given).
	PlanID string `json:"plan_id,omitempty"`
	// Provenance is where the work this task carries came from
	// (connected-programs I-2, FR-041): the origins ("web", "independent",
	// "connector:<id>") of the writer that created it, joined with every
	// agent turn that later changed its instructions. Empty is unresolved,
	// so its runs get no connected-program tokens (fail closed). A person's
	// later edit leaves it unchanged. Server-set only; not on the wire.
	Provenance []string `json:"provenance,omitempty"`
	// WriteSet is the set of concrete paths this PLAN MEMBER task creates or
	// edits (ADR-053 §Contract Surface, US-11/G-16/FR-156). plan-lint
	// (pkg/plan.Lint) reads this at approve to reject overlapping parallel
	// streams. Empty for an exploratory member whose write footprint is
	// unknowable up front (D10) — it is exempt from the overlap check and
	// instead runs in its own isolated checkout at runtime (Phase 2, out of
	// pkg/plan's scope). Meaningful only when PlanID is set; ignored on a
	// standalone task.
	WriteSet []string `json:"write_set,omitempty"`
	// Stream is the parallel-group id this plan member belongs to (ADR-053
	// §Contract Surface, US-11/g4). Informational/UI grouping only —
	// pkg/plan.Lint's actual disjointness/join check is topological
	// (BlockedBy ordering), not keyed off this field. Absent for a member
	// not part of a parallel decomposition.
	Stream string `json:"stream,omitempty"`
	// IsJoin marks this plan member as an authored join/assemble member
	// with its own acceptance criteria, converging one or more parallel
	// streams into a single artifact (ADR-053 §Contract Surface, FR-159, g5
	// shard+assemble topology). plan-lint (pkg/plan.Lint) rejects a
	// convergence point (a member depending on >=2 mutually-parallel
	// predecessors) whose IsJoin is false, or true but with zero Criteria.
	IsJoin bool `json:"is_join,omitempty"`
	// Criteria are the task's acceptance criteria / Definition of Done
	// (ADR-049 D2/D5, FR-3). Agent-created and REST-created tasks require at
	// least one (enforced at the tool/gateway layer, GOAL-FR-021/D-C); a
	// legacy task created before that rule may carry none (GOAL-FR-023).
	//
	// ADR-086 D5/GOAL-FR-029: going forward, a task's Definition of Done is
	// AUTHORED onto its own paired goal record (pkg/goal, keyed by
	// OwnerKind=task/OwnerID=this task's ID via goal.Store.GetByOwner) — the
	// goal record is now the intended authoritative store, and the SEPARATE,
	// new `dod` list (GOAL-FR-048) lives there EXCLUSIVELY; there is no
	// Task.Dod field. This Criteria field, however, is DELIBERATELY KEPT as
	// a real, disk-persisted, dual-written field rather than removed
	// (contrary to FR-029's literal "become a reference" text) — see the
	// wave E5 report for the two independent, load-bearing reasons:
	//
	//  1. pkg/goal imports pkg/task (for this very AcceptanceCriterion type),
	//     so pkg/task cannot import pkg/goal back — a true in-memory
	//     "hydrate Criteria from the goal record on every Store.Get/List"
	//     reference is a Go import-cycle impossibility, not a design choice.
	//     The reference therefore has to live ABOVE this package, at the
	//     tool/REST callers that already hold both stores.
	//  2. Three real consumers still read this field directly as a plain Go
	//     struct access — pkg/agent/task_executor.go, pkg/agent/plan_engine.go
	//     (both scheduled for repointing by a LATER wave, E12/E14, not this
	//     round) and pkg/tools/plan.go's execute_plan handler (asserted
	//     nowhere in any wave's write-set — an apparent gap in the delivery
	//     plan). Deleting this field in this round would not compile those
	//     three files, breaking the tree for every wave running after this
	//     one — "a wave must leave the tree green" (standing rule 15)
	//     forbids that outright.
	//
	// The tool/REST create and update paths in this wave's write-set write
	// this field AND the paired goal record's Criteria in the same call
	// (dual-write) so both stay consistent until a future wave can finish
	// the removal FR-029 describes.
	Criteria []AcceptanceCriterion `json:"criteria,omitempty"`
	// AttemptCount is the current run's attempt index within its goal loop
	// (ADR-049 D7/R4/C17). Read-only, server-set by the runtime engine — never
	// a client-writable field (no Patch.AttemptCount).
	AttemptCount int `json:"attempt_count,omitempty"`
	// MaxAttempts is a per-task override of the attempt ceiling before the goal
	// loop wakes the owner (ADR-049 D7/R4/C18). nil inherits the global
	// PlanningConfig.TaskMaxAttempts default.
	MaxAttempts *int `json:"max_attempts,omitempty"`
	// ResumeFromCommit is the gitevidence boundary-commit hash a Play-resumed
	// plan member should continue from (ADR-053 D13/G-12, FR-144). Set by the
	// plan engine's recordMemberResumePoint when Play re-dispatches a
	// failed/cancelled member: the last boundary commit for this member, or ""
	// for a fresh attempt (no commit / nested-repo degrade / no resolver
	// wired). The worker turn and the plan Judge read it as the resume
	// baseline — the next attempt's diff is measured from this hash, so prior
	// committed progress counts as the starting point rather than attempt 0.
	// Server-set only (the runtime engine writes it during Play); never
	// accepted from the REST/PATCH wire surface.
	ResumeFromCommit string `json:"resume_from_commit,omitempty"`
	// ApprovedLogins are the website logins a person approved for this task's
	// unattended runs. Set only from a signed-in person's request; a change of
	// AgentID clears them (applyAgentAndLogins).
	ApprovedLogins []ApprovedLogin `json:"approved_logins,omitempty"`
	// Trigger is the task's time trigger (nil = manual).
	Trigger *Trigger `json:"trigger,omitempty"`
	// LastDeliveredAtMs is the scheduler-delivery marker (tool-parity spec r17
	// §7.2 TK-22/TK-30): the scheduled instant of the last occurrence the
	// trigger scheduler's fire path delivered, written under the task's
	// coordination lock after it validated the fresh persisted trigger. It is
	// cleared by the same write that changes the trigger (an identical re-save
	// keeps it) and releases a once trigger only while it equals at_ms
	// (OnceDelivered). Internal engine field: on no wire schema, never read or
	// written by REST or a tool.
	LastDeliveredAtMs *int64 `json:"last_delivered_at_ms,omitempty"`
	// Due is an optional RFC 3339 UTC deadline (separate from Trigger).
	Due     string  `json:"due,omitempty"`
	Surface Surface `json:"surface,omitempty"`
	// SourceChannel/SourceChatID route a delegated-task result back to chat.
	SourceChannel string `json:"source_channel,omitempty"`
	SourceChatID  string `json:"source_chat_id,omitempty"`
	// SessionID links the run session created when the task executes.
	SessionID string   `json:"session_id,omitempty"`
	Result    string   `json:"result,omitempty"`
	Artifacts []string `json:"artifacts,omitempty"`
	// Owner / CreatedBy are server-set attribution (read-only on the wire).
	//
	// NAMESPACE WARNING: both are MIXED-NAMESPACE and MUST NEVER be used as an
	// ownership or authorization predicate. The REST path writes a human
	// username into both (pkg/gateway/rest_tasks.go, `c.Username`) while the
	// agent/tool paths write an agent id (pkg/tools/task.go `callerID`,
	// pkg/tools/todos.go `agentID`). A human whose username collides with a
	// public agent id would otherwise have their task titles silently
	// attributed to — and disclosed to — that agent. Use CreatedByAgentID (or
	// AgentID) instead.
	Owner     string `json:"owner,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
	// CreatedByAgentID is the agent id of the agent that created this task
	// (list-jobs spec FR-037). It is the only attribution field on this struct
	// that is safe to use as the "this agent dispatched it" predicate.
	//
	// THE CLASS RULE (list-jobs spec, R2-CRIT-005) —
	//
	//	Only agent-id-namespaced fields may be authorization predicates, and an
	//	empty value never matches.
	//
	// It is stated here as a rule about the CLASS of field, not as a fix to one
	// predicate, because an earlier spec revision fixed exactly this hazard for
	// plans and then re-imported it for tasks one requirement later. The
	// agent-id-namespaced fields are Task.AgentID, Task.CreatedByAgentID,
	// plan.Plan.OwnerAgentID and session.LifecycleRecord.ParentAgentID.
	// Task.Owner, Task.CreatedBy, plan.Plan.Owner and plan.Plan.CreatedBy are
	// NOT — see the warning above.
	//
	// Written ONLY by the agent creation path (Store.CreateByAgent, sourced
	// from tools.ToolAgentID) and left empty by every REST/human path — a
	// username must never reach this field. It is creation-time attribution:
	// there is deliberately no Patch field for it, so it cannot be reassigned
	// after the fact.
	//
	// Greenfield (list-jobs A0): no migration, no backfill. Records written
	// before this field existed carry "" and are therefore attributed to
	// nobody, which is the fail-closed direction. Compare with
	// Task.CreatedByAgent, which rejects an empty value on BOTH sides rather
	// than treating "" as a wildcard.
	//
	// DISK-ONLY, mirroring Scratchpad / DelegationDepth:
	// the REST mapper (toWireTask) does NOT copy it to the wire type, and it
	// MUST NOT be added to any schema in contracts/.
	CreatedByAgentID string `json:"created_by_agent_id,omitempty"`
	// Timestamps are RFC 3339 UTC strings.
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
	// DelegationDepth is the task-mode delegation generation counter. A task
	// created from a normal (root) chat/agent turn has depth 0; a task created
	// from *within* a running task carries its spawning run's depth + 1. The
	// task executor seeds the run's root turnState depth from this value so the
	// per-workspace delegation-graph edge's depth gate (and the global subturn
	// ceiling) bounds onward delegation, and task_create rejects a create that
	// would exceed its resolved delegation-depth bound (ADR-091 D9). This is an
	// internal recursion-bound counter —
	// it is NOT part of the gen.Task wire contract and never crosses the
	// gateway/SPA boundary (the REST task mapper does not copy it).
	DelegationDepth int `json:"delegation_depth,omitempty"`
	// Initiator is the agent that created or assigned this task by its own
	// action (create_task, an agent's reassignment), with the onward budget that
	// agent had inherited. Every AUTOMATIC start of the task (queue, dependency
	// unblock, retry) re-authorizes it against the current delegation graph and
	// carries the budget; a run a person or the scheduler starts directly
	// consults nothing. Nil means a person or the scheduler created it.
	// DISK-ONLY, like DelegationDepth: the REST mappers do not copy it and it
	// must not be added to any contracts/ schema.
	Initiator *Initiator `json:"initiator,omitempty"`
}

// Initiator is the agent whose own action (run_task, execute_plan) started a
// run. A nil *Initiator everywhere means a person or the scheduler started it,
// which is not delegation. It is DISK-ONLY and never on the wire, like
// Task.DelegationDepth: the REST mappers do not copy it and it must not be
// added to any contracts/ schema.
type Initiator struct {
	// AgentID is the initiating agent, taken from the tool wiring (never from
	// ctx, which a task run re-stamps with the assignee).
	AgentID string `json:"agent_id"`
	// SessionID is the acting turn's transcript session, when known; the
	// authorizer reads that session's record for an inherited onward budget.
	SessionID string `json:"session_id,omitempty"`
	// Depth is the acting turn's delegation-chain depth.
	Depth int `json:"depth"`
	// Inherited is the onward delegation budget the acting session itself had
	// inherited when it started or created this work (nil = unrestricted). It
	// is kept on the work item so a later automatic start, which has no acting
	// session, still cannot exceed it.
	Inherited *int `json:"inherited,omitempty"`
	// Direct marks authority carried over from a run an agent started directly
	// (run_task, execute_plan) onto the task for its automatic retry. Unlike
	// an initiator that merely created or assigned the task, a Direct one gets
	// no self-edge exemption: the first run needed the edge, so the retry does.
	Direct bool `json:"direct,omitempty"`
}

// CreatedByAgent reports whether this task was created by the agent agentID.
// It is THE comparison to use for the "dispatched" authorization predicate
// (list-jobs FR-037/FR-010) — never a bare `t.CreatedByAgentID == agentID`,
// and never anything derived from CreatedBy or Owner.
//
// It fails closed on BOTH sides: an empty agentID (an unauthenticated or
// unresolved caller) matches nothing, and a task with an empty
// CreatedByAgentID (every REST/human-created and every pre-FR-037 task) is
// matched by nobody. "" is never a wildcard here, in either direction.
func (t *Task) CreatedByAgent(agentID string) bool {
	if agentID == "" || t.CreatedByAgentID == "" {
		return false
	}
	return t.CreatedByAgentID == agentID
}

// SeriesRetired reports whether t's task series is genuinely over: a
// terminal status (done/failed) that is NOT masked by a repeating trigger
// surviving past a single run's outcome (see StatusDone/StatusFailed's doc
// comments and Trigger.IsRepeating). A non-terminal task is never retired
// regardless of trigger shape.
func (t *Task) SeriesRetired() bool {
	return IsTerminal(t.Status) && !t.Trigger.IsRepeating()
}

// EffectivePriority returns the task priority, defaulting an unset (0) value
// to 3.
func (t *Task) EffectivePriority() int {
	if t.Priority == 0 {
		return 3
	}
	return t.Priority
}

// EffectiveSurface returns the task surface, defaulting an empty value to
// SurfaceUser.
func (t *Task) EffectiveSurface() Surface {
	if t.Surface == "" {
		return SurfaceUser
	}
	return t.Surface
}

// CreatedTime parses CreatedAt as RFC 3339, falling back to the zero time on a
// parse error.
func (t *Task) CreatedTime() time.Time {
	ts, err := time.Parse(time.RFC3339, t.CreatedAt)
	if err != nil {
		return time.Time{}
	}
	return ts
}
