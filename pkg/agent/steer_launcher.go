// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// The real steer.SessionLauncher body — I-1/I-2's
// generalised launcher. Reuses the
// shape of task_executor.go::createTaskSessionSync +
// mintTaskLifecycleRecord, generalised with the steered-by edge (I-1).
//
// Dispatch admits a session and starts its first turn by constructing a
// turnState directly (newTurnState + registerTurnIfAbsent + al.runTurn in a
// goroutine). All delegate and task call sites use this launcher; the former
// in-chat subturn execution path has been deleted.
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// maxLaunchAncestorWalk bounds Launch's root-verification walk — mirrors
// steer_classify.go's maxChainWalk (I-1: "RootSessionID ... verified by
// walking the chain at launch"). A separate constant (not shared with the
// classifier) because the two walks run in different files with different
// call shapes; both use a visited-id set as the real cycle detector and
// this only as a defensive backstop.
const maxLaunchAncestorWalk = 4096

// SteerLauncher implements steer.SessionLauncher (I-2).
type SteerLauncher struct {
	al *AgentLoop
}

var _ steer.SessionLauncher = (*SteerLauncher)(nil)

// NewSteerLauncher returns the real SessionLauncher, wired to al's shared
// stores and registry.
func NewSteerLauncher(al *AgentLoop) *SteerLauncher {
	return &SteerLauncher{al: al}
}

// launchSessionType maps a LaunchRequest's Origin.Kind onto the session
// type its minted session carries — the two front doors this launcher
// serves (delegate, create_task) map onto session.SessionTypeDelegate and
// session.SessionTypeTask respectively (I-2 "Reuse": "Both fronts call the
// one function").
func launchSessionType(kind steer.OriginKind) session.UnifiedSessionType {
	switch kind {
	case steer.OriginKindTask:
		return session.SessionTypeTask
	case steer.OriginKindChat:
		return session.SessionTypeChat
	case steer.OriginKindChannel:
		return session.SessionTypeChannel
	case steer.OriginKindMain:
		return session.SessionTypeMain
	case steer.OriginKindScheduled:
		return session.SessionTypeScheduled
	case steer.OriginKindHeartbeat:
		return session.SessionTypeHeartbeat
	case steer.OriginKindVerifier:
		return session.SessionTypeVerifier
	default:
		// steer.OriginKindDelegate, steer.OriginKindPlan, steer.OriginKindHuman,
		// and anything unrecognised: a steered child not covered by a more
		// specific UnifiedSessionType is a delegate-shaped session (I-1's
		// SessionTypeDelegate doc comment: "a subordinate session minted for
		// a delegated child sub-turn").
		return session.SessionTypeDelegate
	}
}

// Launch implements steer.SessionLauncher (I-2). Atomic for the mandatory
// writes: identity, owner, workspace, title, edge, and — when the steering
// session has no record of its own — that session's own ordinary_root
// record, published under the parent's record lock (I-1). A failure at any
// step leaves no session and no lifecycle record; the caller receives an
// error naming the failed write via errors.Is against the returned
// steer.Err* sentinel.
func (l *SteerLauncher) Launch(ctx context.Context, req steer.LaunchRequest) (steer.LaunchResult, error) {
	if req.Label == "" && req.Task == "" {
		return steer.LaunchResult{}, steer.ErrTitleRequired
	}
	// A task-origin session needs its task id to survive Dispatch, which
	// routes it into task orchestration (dispatchLaunchedTask). Refuse an
	// empty TaskID here — at launch, before any write — rather than letting
	// it fail later at dispatch (the "dispatched task session has no task
	// origin" error). No other Origin.Kind has this requirement: delegate's
	// CallID is only the I-4 span key, and the span-emission path
	// (publishSteeredLaunch, steer_frames.go) skips a missing CallID, so an
	// empty CallID is not a later failure.
	if req.Origin.Kind == steer.OriginKindTask && req.Origin.TaskID == "" {
		return steer.LaunchResult{}, steer.ErrTaskIDRequired
	}
	if req.Goal != nil {
		// A goal always has both acceptance criteria and a definition of
		// done (founder decision, ADR-091 wp-tooldesc) — checked here too,
		// not just at the delegate/create_task tool boundaries, so the rule
		// holds however Launch is reached: a Goal missing either half is
		// refused here, before createLaunchGoal ever calls goal.New, rather
		// than failing deep inside pkg/goal.Goal.Validate's own "dod must
		// contain at least one item" check.
		//
		// Mirrors create_task's own refusal text exactly (US-1/AS-5:
		// "a LaunchRequest.Goal that create_task would reject is rejected
		// with an identical message" — pkg/tools/task.go::validateRequest).
		if len(req.Goal.Criteria) == 0 {
			return steer.LaunchResult{}, errors.New(
				"Add at least one acceptance criterion: say what must be true for this task to be done.")
		}
		if len(req.Goal.DoD) == 0 {
			return steer.LaunchResult{}, errors.New(
				"Add at least one Definition of Done item, distinct from the acceptance criteria.")
		}
	}
	if l.al == nil {
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: no AgentLoop wired", steer.ErrStoreWrite)
	}
	targetAgent, ok := l.al.GetRegistry().GetAgent(req.TargetAgentID)
	if !ok {
		return steer.LaunchResult{}, steer.ErrAgentUnknown
	}
	// Resolve the target's execution kind ONCE, through the shared gate, and
	// carry that outcome through this whole launch: it decides the
	// message_parent exemption below, it is stamped onto the child's
	// LifecycleRecord.Is3P (the field every 3P refusal in pkg/tools reads —
	// executeSteer/message_parent/delegate_redirect/…, see
	// session.LifecycleRecord.Is3P), and it is the same resolution the runtime
	// body dispatch performs (steer_turn_body.go::runSteeredTurnBody). One
	// resolution, three consumers — never a second, report-only guess, and
	// never a silent native fallback: an unresolvable kind (reserved
	// remote-a2a, or anything unknown) refuses the launch here, before any
	// write, exactly as the pre-ADR-091 spawnSubTurn failed such a dispatch
	// cleanly.
	targetDispatchKind, targetDispatchErr := runner.ResolveDispatch(executorConfigOf(targetAgent))
	if targetDispatchErr != nil {
		return steer.LaunchResult{}, fmt.Errorf(
			"steer: launch: agent %q has an unusable executor configuration: %w",
			req.TargetAgentID, targetDispatchErr)
	}
	targetIs3P := targetDispatchKind == runner.DispatchKindExternalCLI
	// ARCHITECT-RULING-R4 D1 (founder Q-R4-1): a helper on an external CLI
	// cannot take a goal — it is never told the goal, has no goal_claim, and
	// cannot be woken to continue once its run ends — so a goal-bearing launch
	// to one is refused here, through this one kind resolution, before any
	// write. pkg/tools/delegate_run.go maps the sentinel to its refusal.
	if req.Goal != nil && targetIs3P {
		return steer.LaunchResult{}, fmt.Errorf(
			"steer: launch: %w: agent %q", tools.ErrDelegateGoalUnsupported, req.TargetAgentID)
	}
	// ADR-072 D9/FR-050/FR-053/FR-054: requested_skill is "a hard request,
	// not a hint" (pkg/tools/delegate.go::Parameters). Resolved here, on the
	// real launch path, BEFORE any write below (launchOrdinaryRoot/
	// launchSteered both mint and persist the child) — a denial or an
	// unresolvable slug refuses the launch outright, so no child session is
	// ever created for it. Gated against targetAgent's OWN ContextBuilder,
	// never the steering session's — the receiver's own grant is the only
	// thing consulted (resolveRequestedSkillForChild's doc comment,
	// subturn_identity.go). pkg/tools' sentinels are reused (not re-minted)
	// so pkg/tools/delegate_run.go's errors.Is discrimination — and its
	// existing, spec-worded result helpers — need no package-local
	// duplicate on this side of the boundary.
	var requestedResolved *skills.ResolvedSkill
	if requestedSkill := strings.TrimSpace(req.RequestedSkill); requestedSkill != "" {
		resolved, outcome := resolveRequestedSkillFull(targetAgent.ContextBuilder, requestedSkill)
		if outcome != requestedSkillGranted {
			sentinel := tools.ErrRequestedSkillNotFound
			if outcome == requestedSkillDenied {
				sentinel = tools.ErrRequestedSkillDenied
			}
			return steer.LaunchResult{}, fmt.Errorf(
				"steer: launch: %w: skill %q requested for agent %q",
				sentinel, requestedSkill, req.TargetAgentID)
		}
		requestedResolved = &resolved
	}
	// #948: a delegated worker whose message_parent is denied can finish its
	// work and then has no way to report it — a silent hang. Refuse at launch,
	// before any session is written, using the SAME policy resolution the
	// runtime tool filter applies (no new layer; Hard Constraint #6). Only the
	// delegate front door is checked: other origins (task runs, chat, ...)
	// report through other surfaces. External-CLI targets deliver through the
	// drained CLI stream, not the message_parent tool, so they are exempt.
	if req.Origin.Kind == steer.OriginKindDelegate && !targetIs3P {
		// Resolve through the same global x agent resolution the runtime tool
		// filter uses (exact and wildcard entries, strictest wins). Only a
		// RESOLVED deny refuses: a nil snapshot, or one with no coverage for
		// message_parent on either layer, has nothing to resolve — coverage is
		// the boot-time Reconcile's job (Hard Constraint #6) and the runtime
		// filter stays the authority — so this pre-flight never invents a deny
		// from missing data (ResolveEffectivePolicy itself would fail closed to
		// deny and log an Error for an uncovered tool).
		if verdict, covered := tools.ResolveEffectivePolicyIfCovered(
			targetAgent.LoadToolPolicy(), "message_parent"); covered &&
			verdict == string(config.ToolPolicyDeny) {
			return steer.LaunchResult{}, fmt.Errorf(
				"steer: launch: %w: agent %q", tools.ErrDelegateTargetCannotReport, req.TargetAgentID)
		}
	}
	// r17 §3.6 steps 2, 3 and 5 (scenario 9.13): a delegation to an external
	// CLI worker whose Settings program is missing or fails its check is
	// refused here, before any session is written, and the parent gets the
	// NoPath / CheckFailed text as the tool error. The spawn re-checks the
	// program (resolveRunProgram), so the file that runs is still the file
	// checked at that moment.
	if req.Origin.Kind == steer.OriginKindDelegate && targetIs3P {
		if executor := executorConfigOf(targetAgent); executor != nil {
			if _, refusal := l.al.runProgramFor(executor.CLI); refusal != "" {
				return steer.LaunchResult{}, &tools.DelegateProgramRefusalError{Text: refusal}
			}
		}
	}
	// C-11 E5: the delegation loads the requested skill FOR the child, so
	// the child's one outcome decides, after every other refusal above (a
	// card is raised only for a launch nothing else refuses) and before any
	// write (skill_delegation_load.go).
	var skillPreload *requestedSkillPreload
	if requestedResolved != nil {
		preload, err := l.requestedSkillGate(ctx, req, targetAgent, *requestedResolved)
		if err != nil {
			return steer.LaunchResult{}, err
		}
		skillPreload = preload
	}
	lifecycle := l.al.GetSessionLifecycleStore()
	sessions := l.al.GetSessionStore()
	if lifecycle == nil || sessions == nil {
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: session stores not wired", steer.ErrStoreWrite)
	}

	title := req.Label
	if title == "" {
		title = req.Task
	}
	sessionType := launchSessionType(req.Origin.Kind)

	if req.SteeringSessionID == "" {
		if req.Isolation != nil {
			return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: isolation needs a steering session", steer.ErrInvalidEdge)
		}
		return l.launchOrdinaryRoot(sessions, lifecycle, req, title, sessionType, targetIs3P, skillPreload)
	}
	// #891: the launching tool's ctx carries AutoDenyAsk when the parent's
	// approvals are refused at once; a task run that waits for a person carries
	// none. The child's turn is rebuilt later from its lifecycle record on a
	// detached context, so the posture is persisted ON that record, in the
	// launch's own write (reconstructSteeredTurn reads it).
	result, err := l.launchSteered(ctx, sessions, lifecycle, req, title, sessionType, tools.ToolAutoDenyAsk(ctx), targetIs3P, skillPreload)
	if err == nil {
		l.inheritDelegatePermissions(lifecycle, req.SteeringSessionID, result.SessionID)
		l.publishSteeredLaunch(req, result)
	}
	return result, err
}

// inheritDelegatePermissions reconnects ADR-092's per-chat permission
// hand-over (FR-005/FR-058: "the session modifier inherits to a delegate via
// ApprovalGrantStore.InheritFrom; delegate resolves the tightest of (parent
// modifier, own override)") to the launch path that replaced the deleted
// subturn.go. Before this delivery, AgentLoop.inheritSessionPermissions
// existed and was tested in isolation (inherit_session_permissions_test.go)
// but had ZERO production callers — loop.go's own approvalGrants doc comment
// names the gap: "a delegated child may no longer inherit the parent's
// tool-approval grants, including ADR-092 Auto-approve/shell-permission
// state." The consequence named there: global Auto ON + a parent chat that
// turned Auto OFF for itself produced a delegate that still auto-approved
// workspace-safe calls, looser than the human's own per-chat choice.
//
// Called once per steered launch, immediately after launchSteered commits
// the child's lifecycle record and before Dispatch can ever reconstruct a
// turn for it (dispatchSteeredSessionWithReservation, below) — so the
// child's very first tool-policy resolution already sees the parent's
// per-chat Auto-approve modifier and standing grants. This is the ONLY
// production path both of Launch's callers funnel through when a steering
// session is set: pkg/tools/delegate_run.go's launchAndDispatch (the
// `delegate` tool, always steered — SteeringSessionID is always the calling
// turn's own transcript session) and
// pkg/agent/task_executor.go::startTaskNowViaLauncher (the `run_task` tool
// and the "Run now"/"Start Task" REST click, steered only when the task
// carries a live OriginSessionID). A task-origin launch with no steering
// session (launchOrdinaryRoot's branch, above) has no parent chat to inherit
// from and is unaffected.
//
// Reads the child's own record rather than threading a second value through
// LaunchResult: ParentAgentID is exactly the value launchSteered resolved
// and persisted under the parent's own record lock (steererMeta.AgentID, the
// immutable owner, at launch time), so this reads the committed truth instead
// of re-resolving a possibly-stale copy. Best-effort, matching
// publishSteeredLaunch's own lifecycle.Load immediately below it: a read
// failure here leaves the child on the global Auto default
// rather than failing an already-committed launch.
func (l *SteerLauncher) inheritDelegatePermissions(lifecycle *session.LifecycleStore, parentSessionID, childSessionID string) {
	if l == nil || l.al == nil || lifecycle == nil || parentSessionID == "" || childSessionID == "" {
		return
	}
	rec, err := lifecycle.Load(childSessionID)
	if err != nil {
		logger.WarnCF("agent", "steer: launch: could not load child record for ADR-092 permission inheritance",
			map[string]any{
				"parent_session_id": parentSessionID,
				"child_session_id":  childSessionID,
				"error":             err.Error(),
			})
		return
	}
	if rec.Origin != nil && rec.Origin.Kind == session.OriginKindTask {
		// A task run follows its task, not the Auto-approve button of the chat
		// it hangs from; that chat's approvals still carry over.
		l.al.ApprovalGrants().InheritFrom(parentSessionID, rec.ParentAgentID, childSessionID, rec.AgentID)
		return
	}
	l.al.inheritSessionPermissions(parentSessionID, rec.ParentAgentID, childSessionID, rec.AgentID)
	// A parent switched off after the child's first write reaches the child
	// only here: store it too, or a restart would forget it.
	if autoApprove, chosen := l.al.SessionModes().Get(childSessionID); chosen && !autoApprove {
		if err := l.al.SetSessionAutoApprove(childSessionID, &autoApprove); err != nil {
			logger.ErrorCF("agent", "steer: launch: the helper asks before steps that need approval, but that could not be saved for a restart",
				map[string]any{"parent_session_id": parentSessionID, "child_session_id": childSessionID, "error": err.Error()})
		}
	}
}

// MaxSubagentTaskLabelUnits is the SubagentStartFrame wire cap for task_label
// (contracts/components/schemas/SubagentStartFrame.yaml, maxLength: 100). The
// two validators that read that cap count it differently — the browser's
// generated Zod schema counts UTF-16 code units (z.string().max(100) reads
// .length), the server's JSON Schema counts runes — so a conforming label
// must satisfy BOTH: at most 100 UTF-16 units, which is at most 100 runes.
// An over-cap frame fails validation twice: src/lib/ws.ts drops it
// client-side, and history replay refuses it server-side, where ONE invalid
// frame fails the WHOLE page (#2094).
const MaxSubagentTaskLabelUnits = 100

// ClampSubagentTaskLabel cuts a task label to the wire cap so the result
// fits both length counts the validators use: at most
// MaxSubagentTaskLabelUnits UTF-16 code units — the binding count, a
// supplementary rune costs two — and therefore at most 100 runes. It cuts on
// a rune boundary and never splits a surrogate pair (never bytes — slicing
// mid-rune on a multi-byte character would corrupt the frame). It is the one
// shared clamp for every subagent_start label writer and every wire
// projection of a stored frame: the launcher's frame
// (subagentSpanTaskLabel), replay's reconstruction
// (pkg/gateway/replay.go::resolveTaskLabel), and pkg/gateway's read-side
// self-heal over records the pre-#2094 writers stored verbatim — the replay
// frames (replay.go::dispatchPersistedSubagentStart), the page span context
// (history_page_carriers.go::historyWirePageInfo) and the message projection
// (history_page_prepare.go::historyWireMessage).
func ClampSubagentTaskLabel(label string) string {
	units := 0
	for offset, r := range label {
		width := 1
		if r > 0xFFFF {
			width = 2 // a supplementary rune encodes as a surrogate pair in UTF-16
		}
		if units+width > MaxSubagentTaskLabelUnits {
			return label[:offset]
		}
		units += width
	}
	return label
}

// subagentSpanTaskLabel resolves the live subagent_start frame's task_label
// exactly the way pkg/gateway/replay.go::resolveTaskLabel reconstructs it
// from the persisted transcript on replay: an explicit label is clamped to
// the wire cap (MaxSubagentTaskLabelUnits, #2094 — it used to be used as-is
// and the over-cap record failed every later history read); the task-text
// fallback (also the follow-up title, via ensureFollowUpSpanStart) is
// truncated to 60 RUNES and then clamped to the same wire cap.
//
// Fix for the "no row appears until reload" defect (reviewer finding,
// 2026-09-24): the deleted subturn.go used to truncate this fallback; the
// ADR-091 rewrite of the launch path dropped the truncation while replay.go
// kept it, so live and replay silently disagreed. contracts/components/
// schemas/SubagentStartFrame.yaml caps task_label at maxLength 100 and
// src/lib/ws.ts drops (does not just warn on) any frame that fails
// safeParse — so an untruncated task fallback past 100 chars, the common
// case for a real task description, silently discarded the LIVE
// subagent_start frame client-side: the parent's side panel showed no row
// at all for the whole run, self-healing only on reload because
// resolveTaskLabel's own 60-rune truncation applies there. This is the
// single source-of-truth fix: only the frame's label is truncated here —
// the session's own Title/meta (launchOrdinaryRoot/launchSteered's `title`
// above) is untouched and keeps the full text.
func subagentSpanTaskLabel(label, task string) string {
	if label != "" {
		return ClampSubagentTaskLabel(label)
	}
	runes := []rune(task)
	if len(runes) > 60 {
		runes = runes[:60]
	}
	// The fallback keeps its 60-rune display policy, then meets the same wire
	// cap as the explicit label: 60 supplementary characters are 120 UTF-16
	// units and the browser's z.string().max(100) drops the live frame above
	// 100 units (#2094 round 2). Covers the no-label launch AND the follow-up
	// span (ensureFollowUpSpanStart resolves its label through this fallback
	// with the child's full stored title).
	return ClampSubagentTaskLabel(string(runes))
}

// publishSteeredLaunch preserves the subagent span event while the old
// in-chat child executor is removed. The event is parent-scoped: its routing
// session is the steering session, while task_label identifies the child —
// resolved by subagentSpanTaskLabel directly from req.Label/req.Task (not
// from Launch's own `title` local, which is untruncated and feeds the
// session's own Title/meta instead) so the frame the SPA validates matches
// SubagentStartFrame.yaml's 100-char cap the same way replay reconstructs
// it.
func (l *SteerLauncher) publishSteeredLaunch(req steer.LaunchRequest, result steer.LaunchResult) {
	if l == nil || l.al == nil || req.SteeringSessionID == "" || req.Origin.CallID == "" || result.SessionID == "" {
		return
	}
	if lifecycle := l.al.GetSessionLifecycleStore(); lifecycle != nil {
		if rec, err := lifecycle.Load(result.SessionID); err == nil {
			l.al.deliverSubagentStart(req.SteeringSessionID, rec, subagentSpanTaskLabel(req.Label, req.Task))
			l.al.deliverSubagentState(req.SteeringSessionID, rec, string(session.LifecycleQueued), nil)
		}
	}
}

// launchOrdinaryRoot is Launch's no-steering-session path (US-1/AS-3: a
// creator with no workspace yields a child with none — never invented).
// No parent record to publish under, so this is a plain sequential mint —
// each store call individually lock-safe, no cross-record atomicity to
// provide.
func (l *SteerLauncher) launchOrdinaryRoot(
	sessions *session.UnifiedStore,
	lifecycle *session.LifecycleStore,
	req steer.LaunchRequest,
	title string,
	sessionType session.UnifiedSessionType,
	is3P bool,
	skillPreload *requestedSkillPreload,
) (steer.LaunchResult, error) {
	meta, identityErr := sessions.NewSession(sessionType, "", req.TargetAgentID)
	if identityErr != nil {
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: identity: %w", steer.ErrStoreWrite, identityErr)
	}
	childID := meta.ID
	rollback := func() { _ = sessions.DeleteSession(childID) }

	if err := l.writeChildMetaAndHistory(sessions, childID, title, req.WorkspaceID, req.Owner, "", withSkillPreload(req, skillPreload)); err != nil {
		rollback()
		return steer.LaunchResult{}, err
	}
	skillPreload.recordLoaded(l.al, childID)
	goalID, goalErr := l.createLaunchGoal(req, childID, title, req.TargetAgentID)
	if goalErr != nil {
		rollback()
		return steer.LaunchResult{}, goalErr
	}
	rollbackGoal := func() {
		if goalID != "" {
			_ = resolveGoalRecordStore().Delete(goalID)
		}
	}

	origin := req.Origin
	ownerKind := session.OwnerScopeHuman
	ownerID := ""
	if req.PlanID != "" {
		ownerKind = session.OwnerScopePlan
		ownerID = req.PlanID
	}
	rec := &session.LifecycleRecord{
		SessionID:      childID,
		Generation:     1,
		State:          session.LifecycleQueued,
		OwnerScopeKind: ownerKind,
		OwnerScopeID:   ownerID,
		Title:          title,
		GoalRef:        goalID,
		WorkspaceID:    req.WorkspaceID,
		AgentID:        req.TargetAgentID,
		Origin:         &origin,
		// FR-050: mode written once at creation. This launch has no turn
		// provenance in scope: a task root is stamped from its task record
		// (S-77); any other lineage root stores none (unresolved, fail
		// closed); a standing conversation stores none by design.
		ProvenanceMode: session.ClassifyProvenanceMode(session.ProvenanceModeEvidence{Origin: origin.Kind}),
		Provenance:     taskLaunchProvenance(req),
		InitiatedBy:    cloneInitiatedBy(req.Initiator),
		// Stamped from the target's resolved executor kind, not a
		// report-only re-check: this record IS the session's identity for
		// every later 3P refusal and lifecycle projection.
		Is3P: is3P,
	}
	if persistErr := lifecycle.Persist(rec); persistErr != nil {
		rollbackGoal()
		rollback()
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: edge: %w", steer.ErrStoreWrite, persistErr)
	}
	return steer.LaunchResult{SessionID: childID, Generation: 1, Is3P: is3P}, nil
}

// launchSteered is Launch's steered path (I-1): the child's record is
// published under the steering session's own record lock via
// PublishChildUnderParentLock (pkg/session/lifecycle.go) — the primitive
// that closes the atomicity gap between reading a parent's Stop status and
// a child coming to exist. The depth decision,
// Stop-marker stamp, and mandatory child writes run inside that callback, so
// a concurrent Stop cascade against the same steering session cannot land
// between "read the parent's Stop status" and "the child exists." Ancestor
// records are loaded before the callback because lifecycle shard locks are
// not re-entrant; the callback revalidates the direct edge before publishing.
func (l *SteerLauncher) launchSteered(
	ctx context.Context,
	sessions *session.UnifiedStore,
	lifecycle *session.LifecycleStore,
	req steer.LaunchRequest,
	title string,
	sessionType session.UnifiedSessionType,
	unattended bool,
	is3P bool,
	skillPreload *requestedSkillPreload,
) (steer.LaunchResult, error) {
	if req.WorkspaceID != "" || req.Owner != "" {
		return steer.LaunchResult{}, fmt.Errorf(
			"steer: launch: %w: WorkspaceID/Owner must be empty for a steered launch (inherited from the steering session)",
			steer.ErrInvalidEdge)
	}

	childID, idErr := session.NewSessionID()
	if idErr != nil {
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: mint session id: %w", steer.ErrStoreWrite, idErr)
	}

	// #1979 FR-004: the isolation checks run before any record exists, with
	// the branch name this child would use. The workspace is re-checked
	// under the parent lock below.
	isolationWorkspaceID := ""
	if req.Isolation != nil {
		steererMeta, metaErr := sessions.GetMeta(req.SteeringSessionID)
		if metaErr != nil {
			return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: resolve steering session %q: %w",
				steer.ErrInvalidEdge, req.SteeringSessionID, metaErr)
		}
		isolationWorkspaceID = steererMeta.WorkspaceID
		if checkErr := l.checkIsolationPreLaunch(req, childID, isolationWorkspaceID, is3P); checkErr != nil {
			return steer.LaunchResult{}, checkErr
		}
	}

	// Resolve the ancestor chain before taking the direct parent's shard
	// lock. LifecycleStore uses striped, non-reentrant mutexes, so loading an
	// ancestor from inside PublishChildUnderParentLock can self-deadlock when
	// two distinct IDs share a shard. The callback below revalidates the
	// direct edge before publishing, closing the race between this snapshot
	// and lock acquisition without taking another shard lock.
	preParent, preParentErr := lifecycle.Load(req.SteeringSessionID)
	preParentExisted := preParentErr == nil
	if preParentErr != nil && !errors.Is(preParentErr, session.ErrLifecycleNotFound) {
		return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: resolve steering lifecycle: %w",
			steer.ErrInvalidEdge, preParentErr)
	}
	rootID := req.SteeringSessionID
	parentDepth := 0
	if preParentExisted {
		var walkErr error
		rootID, parentDepth, walkErr = l.walkVerifiedRoot(req.SteeringSessionID, preParent)
		if walkErr != nil {
			return steer.LaunchResult{}, fmt.Errorf("steer: launch: %w: %w", steer.ErrInvalidEdge, walkErr)
		}
	}

	var resultGen int
	var goalID string
	pubErr := lifecycle.PublishChildUnderParentLock(req.SteeringSessionID,
		func(parentRec *session.LifecycleRecord, existed bool) (*session.LifecycleRecord, error) {
			if existed != preParentExisted || (existed && !sameSteeringEdge(parentRec, preParent)) {
				return nil, fmt.Errorf("steering edge changed while launch was acquiring the parent lock")
			}
			// ADR-093 D2: a launch whose steering conversation is not active
			// is refused outright, under the parent lock, before anything is
			// created — no child lifecycle record, no unified session, no
			// goal record. The sentinel is steer.ErrSteeringStopped (never a
			// store invariant text); the tool layer maps it to D5's plain
			// sentence telling the model a new message resumes the
			// conversation.
			if (parentRec.Terminal() || parentRec.Stopped()) && !isMainTaskChildLaunch(req) {
				// Gate SFH#6: a session whose most recent revive attempt itself
				// failed is a different refusal state from a session that is
				// merely stopped. The standard D5 sentence tells the user to
				// send a new message to resume — the exact action that just
				// failed — so return the typed revival-failed sentinel wrapped
				// around the revive cause (double %w keeps BOTH the sentinel
				// and the underlying cause identifiable with errors.Is) and
				// let the tool layer map it to the truthful variant sentence.
				// Still before any write, so D2's other invariants hold.
				if rf, ok := l.al.lastRevivalFailure(req.SteeringSessionID); ok {
					return nil, fmt.Errorf("%w: last resume attempt failed: %w",
						steer.ErrSteeringRevivalFailed, rf.cause)
				}
				return nil, steer.ErrSteeringStopped
			}
			steererMeta, metaErr := sessions.GetMeta(req.SteeringSessionID)
			if metaErr != nil {
				return nil, fmt.Errorf("steer: launch: %w: resolve steering session %q: %w",
					steer.ErrInvalidEdge, req.SteeringSessionID, metaErr)
			}
			// The delegating agent is the steering session's IMMUTABLE owner,
			// AgentID — not ActiveAgentID. session-core U1 / DEL-11 deleted the
			// mutable handover owner from session creation (see
			// createSessionLocked's DEL-11 note), so ActiveAgentID is empty on
			// any session that was never switched and this read made the edge
			// look like it had no delegating agent.
			parentAgentID := strings.TrimSpace(steererMeta.AgentID)
			// Founder ruling 2026-10-10: the delegation policy always applies.
			// A launch with no identified delegating agent cannot be matched
			// against any caller->target edge, so it is refused here, before
			// anything is created. No configuration value changes this.
			if parentAgentID == "" {
				return nil, fmt.Errorf("steer: launch: %w: delegating agent identity is empty", steer.ErrInvalidEdge)
			}
			workspaceID := steererMeta.WorkspaceID
			if req.Isolation != nil && workspaceID != isolationWorkspaceID {
				return nil, fmt.Errorf("steering session workspace changed while launch was acquiring the parent lock")
			}
			reportingChannel, reportingChatID := reportingTargetFor(steererMeta, req.SteeringSessionID)

			if !existed {
				// I-1 round 9: this is the steering session's first
				// delegation — mint its own ordinary_root record now, in
				// the SAME critical section as the child's publication.
				initializeOrdinaryRootRecord(parentRec, steererMeta)
			}

			remainingDepth, depthErr := l.startingRemainingDepth(ctx, parentRec, req.TargetAgentID, parentDepth, req.Origin.Kind)
			if depthErr != nil {
				return nil, depthErr
			}
			if remainingDepth <= 0 {
				return nil, steer.ErrDepthExceeded
			}
			childRemaining := remainingDepth - 1
			if req.Initiator != nil && req.Initiator.Authorization.RemainingDepth < childRemaining {
				// An agent-initiated task run keeps the tighter onward budget the
				// delegation edge left it (authorizeInitiatedRun), even though a
				// creating chat is its steering parent.
				childRemaining = req.Initiator.Authorization.RemainingDepth
			}

			steeredBy := &session.SteeredBy{
				SteeringSessionID: req.SteeringSessionID,
				RootSessionID:     rootID,
				ReportingTarget: session.ReportingTarget{
					SessionID: req.SteeringSessionID,
					Channel:   reportingChannel,
					ChatID:    reportingChatID,
				},
				Authorization: session.Authorization{
					Mode:           launchAuthorizationMode(req.Origin.Kind),
					RemainingDepth: childRemaining,
				},
				ToolExclusions: req.ToolExclusions,
			}
			if _, err := sessions.CreateSessionWithID(childID, req.SteeringSessionID, sessionType, "", req.TargetAgentID); err != nil {
				return nil, fmt.Errorf("steer: launch: %w: identity: %w", steer.ErrStoreWrite, err)
			}
			if err := l.writeChildMetaAndHistory(sessions, childID, title, workspaceID, "", req.SteeringSessionID, withSkillPreload(req, skillPreload)); err != nil {
				_ = sessions.DeleteSession(childID)
				return nil, err
			}
			skillPreload.recordLoaded(l.al, childID)
			var goalErr error
			goalID, goalErr = l.createLaunchGoal(req, childID, title, parentAgentID)
			if goalErr != nil {
				_ = sessions.DeleteSession(childID)
				return nil, goalErr
			}

			origin := req.Origin
			resultGen = 1
			return &session.LifecycleRecord{
				SessionID:      childID,
				Generation:     1,
				State:          session.LifecycleQueued,
				OwnerScopeKind: session.OwnerScopeParentSession,
				OwnerScopeID:   req.SteeringSessionID,
				Title:          title,
				GoalRef:        goalID,
				WorkspaceID:    workspaceID,
				AgentID:        req.TargetAgentID,
				ParentAgentID:  parentAgentID,
				Origin:         &origin,
				// I-2: a steered child is lineage, stamped from the launching
				// turn (unresolved when the launch carries no turn origin); a
				// task run is stamped from its task record instead (S-77).
				ProvenanceMode: session.ProvenanceModeLineage,
				Provenance:     steeredLaunchProvenance(ctx, req),
				SteeredBy:      steeredBy,
				Unattended:     unattended,
				InitiatedBy:    cloneInitiatedBy(req.Initiator),
				// Stamped from the target's resolved executor kind — the
				// durable identity every 3P refusal and lifecycle projection
				// reads, fixed for this child across reload, queued
				// admission, Stop/revival and resume.
				Is3P: is3P,
				// #1979: the repo is stored at launch; admission re-checks
				// it at the actual start (FR-009, FR-037).
				Isolation: launchIsolationCopy(req),
			}, nil
		},
	)
	if pubErr != nil {
		// The lifecycle transaction compensates its own parent/child JSONL
		// writes. The unified session was staged inside the callback, so it has
		// a separate compensating delete on every publication failure.
		_ = sessions.DeleteSession(childID)
		if goalID != "" {
			_ = resolveGoalRecordStore().Delete(goalID)
		}
		return steer.LaunchResult{}, pubErr
	}
	return steer.LaunchResult{SessionID: childID, Generation: resultGen, Is3P: is3P}, nil
}

// launchIsolationCopy is the copy request a steered launch records (#1979):
// only the repo; admission resolves and binds the rest.
func launchIsolationCopy(req steer.LaunchRequest) *session.IsolationCopy {
	if req.Isolation == nil {
		return nil
	}
	return &session.IsolationCopy{Repo: req.Isolation.Repo}
}

// steerReportingSelfChannel is the fallback Channel a steered session's
// ReportingTarget carries when the steering session itself has no real
// externally-routable address (ADR-091 fix lane 1, finding A). It mirrors
// the exact convention pkg/agent/testutil/delegation_tree.go's fixture
// already hardcodes for every node of a synthetic delegation tree, and the
// one gateway/websocket_cancel.go::sendExternalCancelPartialNotice already
// treats as "no external notice to send" (alongside "web"), so this never
// causes a synthetic destination to be dereferenced as an outbound
// notification. It only has to be non-empty: async_notifier.go's
// WakeParentAlways refuses any wake whose Channel/ChatID pair is empty, and
// steer_audience.go::Deliver never routes a steered wake through a real
// external transport — routing runs on AsyncTranscriptSessionID plus the
// steer_message_id metadata pair (loop_inbound.go::processSystemMessage).
const steerReportingSelfChannel = "webchat"

// reportingTargetFor resolves the Channel/ChatID half of a new steered
// child's SteeredBy.ReportingTarget (I-1: "the steering session's own
// address; where completion wakes it").
//
// Finding A (ADR-091 fix lane 1, the release-blocking defect): steererMeta
// is the STEERING session's own UnifiedMeta. For a root chat session that
// has ever connected over a real channel, Channel/PeerID are real and are
// used as-is — depth one always worked for exactly this reason. But a
// steered session's OWN UnifiedMeta is minted with an empty Channel and is
// never given a PeerID at all (CreateSessionWithID below, and
// pkg/session/unified.go::createSessionLocked leaves PeerID unset for
// every caller except NewChannelSession) — so a delegation nested two or
// more levels deep produced a genuinely EMPTY ReportingTarget for the
// grandchild's wake. async_notifier.go::WakeParentAlways refuses an empty
// destination outright, so the parent was never re-entered and its
// completion never reached the root; steer_completion.go's now-deleted
// completeWaitingAncestors papered over the symptom by reusing the
// parent's OWN stale last answer instead of the real result.
//
// The fix: fall back to a synthetic, always-present, self-referential
// destination — steerReportingSelfChannel plus the steering session's own
// id — whenever the steering session has no real one. This is evaluated
// fresh at every launch (never inherited through a chain), so it self-heals
// at every depth regardless of how many ancestors above it are themselves
// steered.
func reportingTargetFor(steererMeta *session.UnifiedMeta, steeringSessionID string) (channel, chatID string) {
	// #1931 FR-004: only a session with an outside reply address reports
	// outside; nil metadata has none (the method is nil-safe).
	if place, peer, _, ok := steererMeta.OutsideReplyAddress(); ok {
		return place, peer
	}
	return steerReportingSelfChannel, steeringSessionID
}

// cloneInitiatedBy copies an initiator so a stored record never aliases the
// request's value.
func cloneInitiatedBy(ib *session.InitiatedBy) *session.InitiatedBy {
	if ib == nil {
		return nil
	}
	c := *ib
	return &c
}

func launchAuthorizationMode(kind steer.OriginKind) session.AuthorizationMode {
	if kind == steer.OriginKindTask {
		return session.AuthorizationModeTask
	}
	return session.AuthorizationModeDirect
}

func (l *SteerLauncher) createLaunchGoal(
	req steer.LaunchRequest,
	childID string,
	title string,
	authorAgentID string,
) (string, error) {
	if req.Goal == nil {
		return "", nil
	}
	if authorAgentID == "" {
		return "", fmt.Errorf("steer: launch: %w: goal author agent is empty", steer.ErrStoreWrite)
	}
	criteria := launchGoalCriteria(req.Goal.Criteria, authorAgentID)
	dod := launchGoalCriteria(req.Goal.DoD, authorAgentID)
	source := generated.GoalSourceChatCompiled
	if req.Origin.Kind == steer.OriginKindTask {
		source = generated.GoalSourceTaskExplicit
	}
	now := time.Now().UTC()
	g, err := goal.New(
		generated.GoalOwnerKindSession,
		childID,
		source,
		title,
		"",
		criteria,
		dod,
		goalTryLimit(l.al),
		now,
	)
	if err != nil {
		return "", fmt.Errorf("steer: launch: %w: goal: %w", steer.ErrStoreWrite, err)
	}
	store := resolveGoalRecordStore()
	if err := store.Create(g); err != nil {
		return "", fmt.Errorf("steer: launch: %w: create goal: %w", steer.ErrStoreWrite, err)
	}
	if _, err := store.Update(g.GoalID, goal.Write{Mutate: func(current *goal.Goal) error {
		return current.Activate(childID, now)
	}}); err != nil {
		_ = store.Delete(g.GoalID)
		return "", fmt.Errorf("steer: launch: %w: activate goal: %w", steer.ErrStoreWrite, err)
	}
	return g.GoalID, nil
}

func launchGoalCriteria(in []steer.Criterion, authorAgentID string) []task.AcceptanceCriterion {
	out := make([]task.AcceptanceCriterion, 0, len(in))
	for _, criterion := range in {
		mapped := task.AcceptanceCriterion{
			Kind:       task.CriterionKind(criterion.Kind),
			Judgment:   task.JudgmentKind(criterion.Judgment),
			Provenance: task.CriterionProvenance(criterion.Provenance),
			Text:       criterion.Text,
			Author: task.CriterionAuthor{
				Kind: task.AuthorKindAgent,
				ID:   authorAgentID,
			},
		}
		if criterion.Check != nil {
			mapped.Check = &task.CriterionCheck{
				Command:          criterion.Check.Command,
				ExpectedExitCode: criterion.Check.ExpectedExitCode,
			}
		}
		out = append(out, mapped)
	}
	return out
}

// sameSteeringEdge compares only the immutable hierarchy identity that was
// resolved before the parent lock. Mutable lifecycle fields (state, Stop,
// generation) are intentionally read fresh inside the locked callback.
func sameSteeringEdge(current, snapshot *session.LifecycleRecord) bool {
	if current == nil || snapshot == nil {
		return current == nil && snapshot == nil
	}
	if current.SteeredBy == nil || snapshot.SteeredBy == nil {
		return current.SteeredBy == nil && snapshot.SteeredBy == nil
	}
	return current.SteeredBy.SteeringSessionID == snapshot.SteeredBy.SteeringSessionID &&
		current.SteeredBy.RootSessionID == snapshot.SteeredBy.RootSessionID
}

// writeChildMetaAndHistory applies the child's meta patch (title,
// workspace, owner, parent edge) and seeds its first message into both the
// model-visible history and the durable transcript (US-2: "one memory" —
// reconstruction, I-3, builds the child's first turn from real, persisted
// history, not a special first-run field).
func (l *SteerLauncher) writeChildMetaAndHistory(
	sessions *session.UnifiedStore,
	childID, title, workspaceID, owner, steeringSessionID string,
	req steer.LaunchRequest,
) error {
	patch := session.MetaPatch{Title: &title}
	if req.Origin.TaskID != "" {
		taskID := req.Origin.TaskID
		patch.TaskID = &taskID
	}
	if workspaceID != "" {
		patch.WorkspaceID = &workspaceID
	}
	if owner != "" {
		patch.Owner = &owner
	}
	if steeringSessionID != "" {
		patch.ParentSessionID = &steeringSessionID
	}
	asks, err := l.childAsksBeforeApproval(steeringSessionID, req.Origin)
	if err != nil {
		return fmt.Errorf("steer: launch: %w: %w", steer.ErrStoreWrite, err)
	}
	if asks {
		patch.AutoApproveOff = &asks
	}
	if setErr := sessions.SetMeta(childID, patch); setErr != nil {
		if asks {
			return fmt.Errorf("steer: launch: %w: the new chat must ask before steps that need approval, "+
				"and this could not be saved: %w", steer.ErrStoreWrite, setErr)
		}
		return fmt.Errorf("steer: launch: %w: owner/workspace/title: %w", steer.ErrStoreWrite, setErr)
	}
	if asks {
		l.al.SessionModes().Set(childID, false)
	}

	if req.Task != "" {
		firstMessage := firstMessageWithSnapshot(req)
		// #1178 (amendment §4.2): the mandatory first message must reach the
		// model history or the launch is refused — a child whose first
		// instruction is missing must never start.
		if addErr := sessions.AddMessage(childID, "user", firstMessage); addErr != nil {
			return fmt.Errorf("steer: launch: %w: task history: %w", steer.ErrStoreWrite, addErr)
		}
		taskEntry := session.TranscriptEntry{
			ID:        childID + "-task",
			Role:      "user",
			AgentID:   req.TargetAgentID,
			Content:   firstMessage,
			Timestamp: time.Now().UTC(),
		}
		if appendErr := sessions.AppendTranscriptStrict(childID, taskEntry); appendErr != nil {
			return fmt.Errorf("steer: launch: %w: task transcript: %w", steer.ErrStoreWrite, appendErr)
		}
	}
	return nil
}

// childAsksBeforeApproval reports whether a chat about to be launched starts
// with a stored per-chat Auto-approve OFF: the chat of a task run when its task
// asks before steps that need approval, whatever the parent chat has set, and
// a helper when its parent chat has Auto-approve off.
func (l *SteerLauncher) childAsksBeforeApproval(steeringSessionID string, origin steer.Origin) (bool, error) {
	if origin.Kind == steer.OriginKindTask {
		return l.al.taskAsksBeforeApproval(origin.TaskID)
	}
	autoApprove, chosen := l.al.SessionModes().Get(steeringSessionID)
	return chosen && !autoApprove, nil
}

// withSkillPreload returns req with the requested skill's instructions
// after the task, for the child's first message only (the span label and
// the title keep the task as given).
func withSkillPreload(req steer.LaunchRequest, p *requestedSkillPreload) steer.LaunchRequest {
	if p != nil {
		req.Task = p.firstMessage(req.Task)
	}
	return req
}

// firstMessageWithSnapshot is the child's first user message: the task text,
// followed — only when the parent passed a delegate snapshot — by a labelled
// "Curated context" section carrying its notes and references (issue #1212:
// the snapshot was validated and then dropped, so the child never saw it).
func firstMessageWithSnapshot(req steer.LaunchRequest) string {
	notes := strings.TrimSpace(req.ContextNotes)
	if notes == "" && len(req.ContextReferences) == 0 {
		return req.Task
	}
	var b strings.Builder
	b.WriteString(req.Task)
	b.WriteString("\n\n## Curated context from the parent\n")
	if notes != "" {
		b.WriteString("\nNotes:\n")
		b.WriteString(notes)
		b.WriteString("\n")
	}
	if len(req.ContextReferences) > 0 {
		b.WriteString("\nReferences:\n")
		for _, ref := range req.ContextReferences {
			b.WriteString("- ")
			b.WriteString(ref)
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// walkVerifiedRoot resolves the cascade root for a new child steered by
// steeringSessionID (I-1: "RootSessionID ... verified by walking the chain
// at launch"). When the steering session is itself a root (SteeredBy ==
// nil), it IS the root. Otherwise walks its own ancestor chain — bounded by
// a visited-id set (the real cycle detector) plus maxLaunchAncestorWalk (a
// backstop) — refusing a cycle or an ancestor whose record cannot be read.
func (l *SteerLauncher) walkVerifiedRoot(steeringSessionID string, steererRec *session.LifecycleRecord) (string, int, error) {
	if steererRec.SteeredBy == nil {
		return steeringSessionID, 0, nil
	}
	lifecycle := l.al.GetSessionLifecycleStore()
	visited := map[string]bool{steeringSessionID: true}
	cur := steererRec.SteeredBy.SteeringSessionID
	for depth := 1; depth <= maxLaunchAncestorWalk; depth++ {
		if cur == "" || visited[cur] {
			return "", 0, fmt.Errorf("cycle or invalid ancestor at %q", cur)
		}
		visited[cur] = true
		ancestorRec, err := lifecycle.Load(cur)
		if err != nil {
			return "", 0, fmt.Errorf("unknown ancestor %q: %w", cur, err)
		}
		if ancestorRec.SteeredBy == nil {
			return cur, depth, nil
		}
		cur = ancestorRec.SteeredBy.SteeringSessionID
	}
	return "", 0, fmt.Errorf("ancestor chain exceeded the walk bound (%d)", maxLaunchAncestorWalk)
}

// startingRemainingDepth resolves the budget available at the steering
// session before minting its child. The new edge and the performance ceiling
// use the shared precedence function (delegationBudget); an inherited onward
// budget (the steering record's OnwardBudget: its steering edge's and its
// initiator's RemainingDepth) can only tighten that result. parentDepth is
// verified by the ancestor walk before the parent record lock is taken.
//
// Only a DELEGATE-origin launch is graph-gated here. The graph is the same one
// the delegation gate resolved for this turn — resolveEffectiveWorkspaceID
// (loop_delegation.go), which falls back to the is_default workspace when the
// turn is unbound — never a skip, and never the steering session's own
// recorded workspace. The budget must never be WIDENED between the gate and
// the launch, so every failure to locate and verify the caller→target edge
// FAILS CLOSED (the launch is refused with steer.ErrInvalidEdge): the
// governing workspace cannot be resolved, its delegation graph is unreadable,
// or no caller→target edge exists. There is no self-target exemption: a
// delegate to oneself needs the ordinary self-edge.
//
// A TASK-origin launch is not authorized here. An agent-initiated task run
// (run_task, execute_plan) was authorized by AgentLoop.authorizeInitiatedRun
// inside the task executor, with the live graph, before the launch, and its
// restricted onward budget travels on LaunchRequest.Initiator; a run a person
// or the scheduler started is not delegation and takes the global budget.
func (l *SteerLauncher) startingRemainingDepth(
	ctx context.Context,
	steererRec *session.LifecycleRecord,
	targetAgentID string,
	parentDepth int,
	originKind steer.OriginKind,
) (int, error) {
	globalMaxDepth := 0
	if cfg := l.al.GetConfig(); cfg != nil {
		configured, depthOK := configuredDelegationDepth(cfg.Performance, "launch depth budget")
		if !depthOK {
			// No delegation budget on an invalid limit, matching the gate's
			// denial (and the Depth <= 0 edge case below).
			return 0, nil
		}
		globalMaxDepth = configured
	}
	var edgeDepth *int

	if originKind == steer.OriginKindDelegate {
		wsID, denial := resolveEffectiveWorkspaceID(ctx, targetAgentID)
		if denial != nil {
			// FAIL CLOSED: no governing workspace to read is a closed graph.
			return 0, fmt.Errorf("steer: launch: %w: %s", steer.ErrInvalidEdge, denial.Reason)
		}
		edges, err := workspace.ReadDelegation(omnipusHome(), wsID)
		if err != nil {
			// FAIL CLOSED: an unreadable graph is a closed graph.
			return 0, fmt.Errorf("steer: launch: %w: workspace %q delegation graph unreadable: %w",
				steer.ErrInvalidEdge, wsID, err)
		}
		matched := false
		for i := range edges {
			edge := &edges[i]
			if edge.FromAgent != steererRec.AgentID || edge.ToAgent != targetAgentID {
				continue
			}
			matched = true
			if edge.Depth != nil && *edge.Depth <= 0 {
				return 0, nil
			}
			edgeDepth = edge.Depth
			break
		}
		// A Delegate launch reached the launcher only because the gate found a
		// caller→target edge; a missing edge here means the graph changed
		// between the gate and this read. Fail closed rather than widen to the
		// global cap.
		if !matched {
			return 0, fmt.Errorf("steer: launch: %w: no delegation edge %s→%s in workspace %q",
				steer.ErrInvalidEdge, steererRec.AgentID, targetAgentID, wsID)
		}
	}

	var inherited *int
	if b, ok := steererRec.OnwardBudget(); ok {
		inherited = &b
	}
	return delegationBudget(edgeDepth, globalMaxDepth, parentDepth, inherited), nil
}

// Dispatch implements steer.SessionLauncher (I-2/I-3): a thin delegate onto
// AgentLoop.dispatchSteeredSession, which owns the real body (so the
// turn-end drain — triggered from turn_exit.go, which has no *SteerLauncher
// to call — can call the identical admission path).
func (l *SteerLauncher) Dispatch(ctx context.Context, sessionID string, gen int) (steer.DispatchResult, error) {
	if l.al == nil {
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: no AgentLoop wired", steer.ErrStoreWrite)
	}
	return l.al.dispatchSteeredSession(ctx, sessionID, gen)
}

func (al *AgentLoop) dispatchSteeredSession(ctx context.Context, sessionID string, gen int) (steer.DispatchResult, error) {
	// A fresh admission: mint its run identity here. (The explicit
	// RESUME/redirect replacement that must adopt an ACCEPTED D4 ledger
	// control_id instead is a later unit on the W2a typed store API.)
	return al.dispatchSteeredSessionWithReservation(ctx, sessionID, gen, false, freshRunID(), al.bootEpochFor())
}

// dispatchSteeredSessionReserved resumes the FIFO head whose slot was already
// reserved by steerAdmission.release. It deliberately skips tryAdmit; running
// the promoted entry through ordinary admission would see its own reservation
// at the cap and requeue forever. runID is the PROMOTED ADMISSION'S OWN
// identity, copied unchanged out of its queue entry — a promotion is the
// same admission starting, not a new one (execution_identity.go).
func (al *AgentLoop) dispatchSteeredSessionReserved(ctx context.Context, sessionID string, gen int, runID string, bootSeq uint64) (steer.DispatchResult, error) {
	return al.dispatchSteeredSessionWithReservation(ctx, sessionID, gen, true, runID, bootSeq)
}

// dispatchRefusalError maps reserveDispatch's reason string back onto the
// typed refusal callers match with errors.Is (I-6's three outcomes).
func dispatchRefusalError(reason string) error {
	switch reason {
	case steer.ErrDispatchCancelled.Error():
		return steer.ErrDispatchCancelled
	case steer.ErrStaleGeneration.Error():
		return steer.ErrStaleGeneration
	case steer.ErrTerminal.Error():
		return steer.ErrTerminal
	}
	return fmt.Errorf("steer: dispatch: refused: %s", reason)
}

// dispatchStateWriteTestHook is a test-only synchronization seam, fired from
// both entry paths immediately before their running-state write: Dispatch
// (below) and the wake (loop_inbound.go::processSteeredSystemWake). Always
// nil in production; never set outside a _test.go file. It lets
// steer_dispatch_race_test.go and steer_wake_admission_test.go land a
// concurrent Stop or Revive inside the window between the record snapshot and
// the state write deterministically, instead of relying on scheduling luck.
var dispatchStateWriteTestHook func(sessionID string, gen int)

// turnRegisteredTestHook is a test-only synchronization seam, fired from both
// entry paths immediately after registerTurnIfAbsent admits a turn: Dispatch
// (below) and the wake (loop_inbound.go::processSteeredSystemWake). Always
// nil in production; never set outside a _test.go file. Where
// dispatchStateWriteTestHook pins the state-write window, this one pins the
// registration instant itself and hands over the turnState: a promoted turn
// can run to completion and deregister within one poll interval, so a test
// that samples getActiveTurnState afterwards can miss it entirely.
var turnRegisteredTestHook func(sessionID string, ts *turnState)

// dispatchSteeredSession is I-2/I-3's authoritative admission decision.
// Reserves via I-6's live reserveDispatch guard,
// then decides running/queued atomically against the turn-counting
// admission gate (steerAdmission), then registers the turn via
// registerTurnIfAbsent — in that order — so two concurrent dispatches for
// one session resolve to exactly one `running`. At the effective cap it
// queues instead of blocking or refusing.
//
// Two independent guarantees, carried by two different mechanisms — this
// function holds no lifecycle record lock of its own at any point:
//
//   - "two concurrent launches that both see one free slot cannot both be
//     told running" is enforced by steerAdmission.tryAdmit's mutex-guarded
//     counter and registerTurnIfAbsent's sync.Map.LoadOrStore
//     compare-and-set, both independently atomic.
//   - "a cancel cascade cannot land between the read of the record and the
//     start of the turn" is enforced by commitSteeredExecutionState: every
//     state write below re-runs reserveDispatch against the live tail
//     inside LifecycleStore.Mutate's own atomic read-modify-write, and
//     refuses rather than writing a stale snapshot back over a Stop marker
//     or a revival.
//
// Neither may be turned into a manual Lock(id) held across the body:
// LifecycleStore.Lock(id) is the exact *sync.Mutex Load, Persist and Mutate
// all take internally, so holding it across any of them for the SAME id
// deadlocks (sync.Mutex is not reentrant) — an earlier version of this
// function did exactly that and hung a test for its full 10-minute timeout.
// Mutate is the supported way to get atomicity here: it takes the lock once
// and hands the caller the record.
func (al *AgentLoop) dispatchSteeredSessionWithReservation(ctx context.Context, sessionID string, gen int, reserved bool, runID string, bootSeq uint64) (steer.DispatchResult, error) {
	cardRevival, _ := ctx.Value(secretCardRevivalKey{}).(secretCardRevival)
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: no lifecycle store wired", steer.ErrStoreWrite)
	}
	gate := al.steerAdmission()
	claim := executionClaim{SessionID: sessionID, Generation: gen, RunID: runID, BootSeq: bootSeq}
	gate.entryMu.Lock()
	entryLocked := true
	defer func() {
		if entryLocked {
			gate.entryMu.Unlock()
		}
	}()
	if reserved && !gate.hasExecutionReservation(claim) {
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: promoted reservation is stale", steer.ErrStaleGeneration)
	}
	rollbackReservation := func() {
		if reserved {
			al.drainSteerQueue(claim)
		}
	}

	rec, err := lifecycle.Load(sessionID)
	if err != nil {
		rollbackReservation()
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: %w", steer.ErrStoreWrite, err)
	}
	if ok, reason := reserveDispatch(rec, gen); !ok {
		rollbackReservation()
		return steer.DispatchResult{}, dispatchRefusalError(reason)
	}
	if runID == "" || bootSeq == 0 || bootSeq != al.bootEpochFor() {
		rollbackReservation()
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: admission requires its genuine current boot epoch and run_id", steer.ErrStoreWrite)
	}
	if reserved {
		// Queue-to-active promotion carries the ORIGINAL full identity. A
		// stale promotion can never replace the resumed record's owner.
		if !claim.matches(rec) {
			rollbackReservation()
			return steer.DispatchResult{}, steer.ErrStaleGeneration
		}
	} else {
		if duplicateErr := al.checkNewAdmission(rec); duplicateErr != nil {
			return steer.DispatchResult{}, duplicateErr
		}
		// Durable owner BEFORE queue insertion or registration. entryMu
		// keeps a duplicate from racing this stamp then losing registration.
		if stampErr := stampAdmissionExecution(lifecycle, sessionID, gen, runID, bootSeq, rec.ExecutionID); stampErr != nil {
			return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: %w", steer.ErrStoreWrite, stampErr)
		}
	}

	if !reserved {
		admitted, position, concurrencyLimit, memoryLimited, configuredLimit := gate.tryAdmitRunDetail(steerQueueEntry{
			sessionID: sessionID, generation: gen, runID: runID, bootSeq: bootSeq, cardRevival: cardRevival,
		})
		if !admitted {
			if _, commitErr := commitSteeredExecutionState(lifecycle, claim, session.LifecycleQueued, ""); commitErr != nil {
				gate.removeQueuedExecution(claim)
				return steer.DispatchResult{}, commitErr
			}
			return steer.DispatchResult{State: steer.DispatchQueued, ConcurrencyLimit: concurrencyLimit, QueuePosition: position, Generation: gen, MemoryLimited: memoryLimited, ConfiguredLimit: configuredLimit}, nil
		}
	}

	if rec.Origin != nil && rec.Origin.Kind == session.OriginKindTask && al.taskExecutor != nil {
		running, commitErr := commitSteeredExecutionState(lifecycle, claim, session.LifecycleRunning, "")
		if commitErr != nil {
			al.drainSteerQueue(claim)
			return steer.DispatchResult{}, commitErr
		}
		// The task run owns this reservation's execution disposition, like the
		// delegate front below: a person's Stop finds the barrier, and the
		// run's release finishes it (retiring the slot and landing the Stop).
		execution, attachErr := al.attachSteeredExecution(claim)
		if attachErr != nil {
			al.drainSteerQueue(claim)
			return steer.DispatchResult{}, attachErr
		}
		gate.entryMu.Unlock()
		entryLocked = false
		finishRun := al.taskExecutor.finishTaskRun(execution, rec.Origin.TaskID, nil)
		if dispatchErr := al.taskExecutor.dispatchLaunchedTask(running, execution, finishRun); dispatchErr != nil {
			return steer.DispatchResult{}, errors.Join(dispatchErr, al.finishExecutionDisposition(execution))
		}
		if al.steering != nil {
			al.steering.reopenScopeForGeneration(sessionID, gen)
		}
		if running.SteeredBy != nil {
			al.deliverSubagentState(running.SteeringSessionID(), running, string(session.LifecycleRunning), nil)
		}
		return steer.DispatchResult{State: steer.DispatchRunning, Generation: gen}, nil
	}

	secretInputs := al.queuedSecretWakeItems(claim)
	hasOrdinaryInput := len(rec.PendingUserMessages) > 0
	ts, buildErr := al.reconstructSteeredTurnWithRevival(rec, nil, cardRevival)
	if buildErr != nil {
		al.drainSteerQueue(claim)
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: reconstruct: %w", steer.ErrStoreWrite, buildErr)
	}
	// The turn carries THIS admission's identity unchanged — the same run_id
	// already stamped on the record and (had this admission queued) in its
	// queue entry — so its completion claims the identity that started it.
	if identityErr := ts.setExecutionIdentity(runID, bootSeq); identityErr != nil {
		al.drainSteerQueue(claim)
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: %w", steer.ErrStoreWrite, identityErr)
	}
	if !al.registerTurnIfAbsent(ts) {
		// Another dispatch already won the race for this sessionKey; ours
		// takes no turn and releases the admission slot it just claimed.
		al.drainSteerQueue(claim)
		return steer.DispatchResult{}, fmt.Errorf("steer: dispatch: %w: concurrent dispatch already registered a turn", steer.ErrStaleGeneration)
	}

	if attachErr := al.attachSteeredDisposition(ts, claim); attachErr != nil {
		al.activeTurnStates.CompareAndDelete(sessionID, ts)
		al.drainSteerQueue(claim)
		return steer.DispatchResult{}, attachErr
	}
	gate.entryMu.Unlock()
	entryLocked = false
	if turnRegisteredTestHook != nil {
		turnRegisteredTestHook(sessionID, ts)
	}

	// #1979 FR-009: an isolated child's copy is settled after the slot is
	// won and the run registered, outside the admission lock (git can take
	// seconds), and before the running write; never at queue time.
	if rec.Isolation != nil {
		if isoErr := al.admitIsolationAfterRegistration(rec, claim, ts); isoErr != nil {
			return steer.DispatchResult{}, isoErr
		}
	}

	if dispatchStateWriteTestHook != nil {
		dispatchStateWriteTestHook(sessionID, gen)
	}

	// The snapshot above is stale by everything reconstruction just did: the
	// `running` write re-checks the live record and refuses if a Stop or a
	// revival landed meanwhile (I-2/I-6). A refusal takes the turn back out
	// of the registry, so a stopped session never runs one.
	rec, err = commitSteeredExecutionState(lifecycle, claim, session.LifecycleRunning, "")
	if err != nil {
		al.activeTurnStates.CompareAndDelete(sessionID, ts)
		return steer.DispatchResult{}, errors.Join(err, al.finishExecutionDisposition(ts.opts.executionDisposition))
	}
	if al.steering != nil {
		al.steering.reopenScopeForGeneration(sessionID, gen)
	}
	if consumeErr := al.consumePromotedSecretWakes(ts, claim, secretInputs, hasOrdinaryInput); consumeErr != nil {
		al.activeTurnStates.CompareAndDelete(sessionID, ts)
		return steer.DispatchResult{}, errors.Join(consumeErr, al.finishExecutionDisposition(ts.opts.executionDisposition))
	}
	if rec.SteeredBy != nil {
		al.deliverSubagentState(rec.SteeringSessionID(), rec, string(session.LifecycleRunning), nil)
	}

	// Fire-and-forget (I-2 "Return timing", founder decision round 9): the
	// delegate tool returns as soon as Launch+Dispatch have returned; there
	// is no ordering hook between the parent's tool result and the child's
	// start.
	// Detached, but JOINABLE: goSteeredTurn (admission.go) registers it with
	// the gate's WaitGroup so AgentLoop.Close drains it before the stores it
	// writes through are torn down.
	al.goSteeredTurn(func() { al.runDispatchedSteeredTurn(rec, ts, gen) })

	return steer.DispatchResult{State: steer.DispatchRunning, Generation: gen}, nil
}

// runDispatchedSteeredTurn runs an admitted steered session's turn and
// disposes of its outcome. It owns the admission slot
// dispatchSteeredSessionWithReservation claimed for this turn and releases it
// explicitly on the way out — the same shape the task front uses (the release
// callback handed to task_executor.go::dispatchLaunchedTask, fired from
// runTask's deferred closure), and NOT turnState.al / turn_exit.go::Finish,
// which has no back-reference to release through for a steered turn.
//
// The disposition is deferred FIRST so it runs LAST. Normal completion writes
// its outcome before release; selected Stop retires its actual execution slot
// after the full tail, then lands stopped before promoting further work.
func (al *AgentLoop) runDispatchedSteeredTurn(rec *session.LifecycleRecord, ts *turnState, gen int) {
	sessionID := rec.SessionID
	defer al.finishExecutionDisposition(ts.opts.executionDisposition)

	// No deadline: a steered session runs until it finishes or is explicitly
	// stopped (issue #1306). Stop/cancel reach the turn through its own
	// registered cancel, never through this context.
	runCtx := context.Background()
	// The body is chosen by the target's own dispatch kind (steer_turn_body.go):
	// a native delegate runs al.runTurn, an external-CLI delegate drives the
	// shared CLI runner instead of silently running the native loop.
	result, runErr := al.runSteeredTurnBody(runCtx, rec, ts)
	finalAudience := al.audienceFor(runCtx, steer.BoundaryFinalReply, sessionID)
	ts, result, runErr = al.drainSteeredTurn(runCtx, rec, ts, result, runErr)
	if runErr == nil && result.finalContent != "" && finalAudience == steer.AudienceUser {
		if publishErr := al.bus.PublishOutbound(runCtx, bus.OutboundMessage{
			Channel: ts.channel, ChatID: ts.chatID, Content: result.finalContent, SessionID: sessionID,
		}); publishErr != nil {
			logger.WarnCF("agent", "steer: publish dispatched final reply failed",
				map[string]any{"session_id": sessionID, "generation": gen, "error": publishErr.Error()})
		}
	}
	al.disposeSteeredTurnResult(ts, rec, gen, result, runErr)
}

// disposeSteeredTurnResult applies the SAME post-turn disposition to a
// steered session's real turn result on EVERY exit path — first
// run/dispatch (runDispatchedSteeredTurn, above) and a later wake/re-entry
// (loop_inbound.go::processSteeredSystemWake).
//
// Finding B (ADR-091 fix lane 1, CRITICAL, latent): before this extraction,
// only the dispatch goroutine ever reached completeSteeredTurn/
// finishSteeredGoalTurn — the wake path ran the turn and returned, so a
// successfully woken session ended its turn still marked `running` no
// matter what it produced. I-3 said "every entry path calls
// reconstruction"; the symmetric rule this closes is "every EXIT path calls
// completion".
//
// Round-4 finishing-window protocol (issue #1020): the loop is bounded by
// the SAME continueDrainMaxRetries the session_worker uses
// (session_worker.go). When the budget is exhausted the queued items are
// abandoned loudly via abandonSteeredQueuedSteering (each item reported to
// the parent transcript) — never silently dropped. Real-world deliverers
// fail zero or once; the budget exists to bound the artificial-deliverer
// pathological shape without ever throwing away a caller's accepted
// instruction.
func (al *AgentLoop) disposeSteeredTurnResult(ts *turnState, rec *session.LifecycleRecord, gen int, result turnResult, runErr error) {
	// N6: the whole steered episode is over once this exit path runs (the turn
	// has exited AND drainSteeredTurn has emptied the steering scope), so release
	// the retained external-CLI driver — and its RunOptions snapshot — here. A
	// pending continuation keeps it (releaseExternalRunIfIdle re-checks the
	// scope), and a follow-up after release refuses visibly (N5/N7).
	// NEW-6: first retire the revival hold bound to THIS turn's execution — a
	// turn that failed before reaching the holder never consumed it — then
	// release (retire re-runs the idle release). Another revival's hold (a later
	// generation or another run id) keeps the driver.
	defer func() {
		claim := al.tsExecutionClaim(ts, rec.SessionID)
		if claim.Generation == 0 {
			claim.Generation = gen
		}
		al.retireExternalReservations(rec.SessionID, claim)
	}()
	// Stop ends the turn, not the session or its goal. In particular, do not
	// spend the durable marker or write a "session ended" goal outcome here.
	if ts.stopRequested.Load() || executionStopPending(ts.opts.executionDisposition) {
		return
	}
	sessionID := rec.SessionID
	if rec.GoalRef != "" {
		al.finishSteeredGoalTurn(ts, rec, &result, runErr)
		return
	}
	for attempt := 0; attempt < continueDrainMaxRetries; attempt++ {
		// The turn completes as ITS OWN admission — the immutable execution
		// handle set when this turn was registered — never as whatever the
		// registry happens to hold now (a replacement may already be
		// registered while this dispose unwinds).
		finishErr := al.completeSteeredTurnForExecution(context.Background(), rec, result, runErr, al.tsExecutionClaim(ts, sessionID))
		if !errors.Is(finishErr, errCompleteSteeringPending) {
			if finishErr != nil {
				logger.WarnCF("agent", "steer: complete turn failed",
					map[string]any{"session_id": sessionID, "generation": gen, "error": finishErr.Error()})
			}
			return
		}
		// drainSteeredTurn already calls abandonSteeredQueuedSteering when
		// its OWN internal retry budget (retrySteeringContinuation) is
		// exhausted, so by the time we get here the queue has either been
		// drained or loudly abandoned with each item reported to the
		// transcript. Continue the outer loop: the next completeSteeredTurn
		// call may now see an empty queue and produce a terminal commit
		// without errCompleteSteeringPending, in which case we exit above.
		ts, result, runErr = al.drainSteeredTurn(context.Background(), rec, ts, result, runErr)
		if runErr != nil && !errors.Is(runErr, errContinuePostDequeueFailure) {
			// abandonSteeredQueuedSteering already fired — every queued
			// item is now reported to the transcript. Returning here
			// matches the session_worker's same-loop exit posture.
			logger.WarnCF("agent", "steer: complete: drain-loop abandoned waiting items — reported to the child transcript",
				map[string]any{"session_id": sessionID, "generation": gen, "error": runErr.Error()})
			return
		}
		if runErr != nil {
			// errContinuePostDequeueFailure — drainSteeredTurn's own
			// restore-on-failure branch already restored the queue. Try
			// one more outer-loop iteration in case it can land
			// terminally.
			runErr = nil
		}
	}
	if al.pendingSteeringCountForScope(sessionID) > 0 {
		al.abandonSteeredQueuedSteering(ts, sessionID,
			fmt.Errorf("steer: complete: bounded drain retry exhausted after %d attempts", continueDrainMaxRetries),
			continueDrainMaxRetries)
		return
	}
	logger.WarnCF("agent", "steer: complete: bounded drain retry exhausted — no queued items remain",
		map[string]any{"session_id": sessionID, "generation": gen, "attempts": continueDrainMaxRetries})
}

// isMainTaskChildLaunch is the FR-018 stopped-main exemption: a task-origin
// launch whose steering session is the TARGET agent's own computed main may be
// admitted under that main even while it is stopped. The exemption only lets the
// child be published; it does not revive the main, write its state or dispatch
// it (zero main-model wake), and the general stopped-parent guard stays for
// every other launch — delegate helpers, extra-chat helpers, and tasks whose
// parent is not the target's own main.
func isMainTaskChildLaunch(req steer.LaunchRequest) bool {
	_, agent, ok := session.SplitMainSessionID(req.SteeringSessionID)
	return ok && req.Origin.Kind == steer.OriginKindTask && agent == req.TargetAgentID
}

// taskLaunchProvenance is the stored provenance a task-origin launch carries
// from its task record (FR-041, S-77); nil (unresolved) for any other launch.
func taskLaunchProvenance(req steer.LaunchRequest) []string {
	if req.Origin.Kind != steer.OriginKindTask || len(req.Provenance) == 0 {
		return nil
	}
	return append([]string(nil), req.Provenance...)
}

// steeredLaunchProvenance is a steered child's starting lineage: its task
// record's provenance for a task run, otherwise the launching turn's.
func steeredLaunchProvenance(ctx context.Context, req steer.LaunchRequest) []string {
	if req.Origin.Kind == steer.OriginKindTask {
		return taskLaunchProvenance(req)
	}
	return provenanceOrigins(tools.ToolTurnProvenance(ctx))
}
