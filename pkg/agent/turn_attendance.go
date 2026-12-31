// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"errors"
	"fmt"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// attendanceMaxHops bounds the ParentSessionID walk (#1263 R1: the same
// 16-hop, cycle-guarded walk the gateway's approval workspace derivation
// uses). Real chains are a handful of levels deep; the bound only guarantees
// termination over corrupt or cyclic on-disk meta.
const attendanceMaxHops = 16

// originUnresolved marks a chain whose root could not be read: unreadable
// meta, a missing lifecycle record with no task evidence, a cycle or the hop
// bound. It is classified unattended (#1263 R1, "fail toward the visible
// refusal") and gets the task/plan refusal wording.
const originUnresolved session.OriginKind = ""

// turnAttendance is the #1263 classification of one turn's session chain.
type turnAttendance struct {
	// Unattended is true when nobody is on the other end of the chain: an
	// Ask-policy call that Auto, an operator rule or a standing grant does
	// not settle is refused at once, never raised as an approval.
	Unattended bool
	// RootKind is the origin kind that decided the class (originUnresolved
	// when the walk failed). Only meaningful when Unattended is true.
	RootKind session.OriginKind
	// Cause explains an unresolved walk: the ancestor that failed and why
	// (gate round 1, SF-05). Empty for every resolved class.
	Cause string
	// ApprovalSessionID is set only for an ATTENDED task root (#2181 B4):
	// the session whose chat shows the approval — the run's own session
	// when a person started the root (case (a)), or the person chat the
	// task or plan was created from when an agent started it (case (b)).
	// Empty for every other class: an ordinary chat asks in the calling
	// turn's own session, exactly as before.
	ApprovalSessionID string
	// RootSessionID names the attended ordinary root (a chat a person
	// reads) the walk ended at (#2181 B4, FR-020 carry-forward). Empty for
	// every other class.
	RootSessionID string
	// OrdinaryChat is the same-session root decision, using the existing
	// lifecycle and metadata reads (not the attendance of a helper's root).
	OrdinaryChat bool
	// RootFinished is set with ApprovalSessionID when the attended task
	// root's task has already ended (#2181 B4, CA U3 13:58Z): a person's
	// re-entry still asks there, a system re-entry is refused (case (c)).
	RootFinished bool
	// RootStoppedByPerson is set with RootFinished when that task ended by
	// a person's Stop (CancelReason stopped_by_user): the finished-task
	// secret line is not sent then (#2181 F3, CA ruling 21 Dec 2026 16:51Z;
	// founder 21 Dec 2026 16:16Z).
	RootStoppedByPerson bool
}

// unattendedOrigin reports whether an origin kind starts an unattended chain
// (#1263 R1 table): task, plan, scheduled, heartbeat and verifier (Judge)
// sessions never have a person answering approvals.
func unattendedOrigin(kind session.OriginKind) bool {
	switch kind {
	case session.OriginKindTask, session.OriginKindPlan, session.OriginKindScheduled,
		session.OriginKindHeartbeat, session.OriginKindVerifier:
		return true
	}
	return false
}

// classifySessionChain walks sessionID's chain upward and classifies it by
// its root origin (#1263 R1). A helper (delegate origin) is a link, never a
// root: the walk continues to its parent, so a helper of a chat asks and a
// helper of a task does not (R3). The first non-delegate session decides —
// which also makes a task run started as a child of its assignee's main
// session (MAIN mode) a task root, not an interactive one (R5). A peer, room
// or channel message is not a child of its sender: the receiver's own main
// session is its root, so it stays interactive (R2).
//
// Persisted task evidence (meta TaskID) on any session of the chain makes it
// a task root even when its lifecycle record is gone. Every read failure,
// cycle or hop-bound overrun is unattended (R1 last row).
//
// declared is the turn's own declared origin (processOptions.OriginKind).
// Plan owner/supervision sessions and the external-CLI Judge session are
// minted without a lifecycle record. The direct dispatch (processTaskDirect,
// native and external-CLI) declares an unattended origin for them (#1765);
// other entries (notifier, async results, completions) declare none and are
// covered by the plan-record witness below. When the turn's OWN session has no
// record and the declared origin is unattended, that declared origin decides, with no
// unresolved-ancestry error. It never covers an ancestor, an unreadable
// record, or a declared origin that is not unattended: those stay unresolved
// and refuse.
//
// The same missing-own-record case is also resolved for a session the plan
// engine itself minted and persisted on a plan (owner or supervision session),
// whichever entry wakes it: the notifier route (processSystemMessage), an
// async tool result or a child's completion declare no origin at all. The plan
// record is the durable witness; a session that is on no plan stays unresolved.
func (al *AgentLoop) classifySessionChain(sessionID string, declared session.OriginKind) turnAttendance {
	sessions := al.GetSessionStore()
	lifecycle := al.GetSessionLifecycleStore()
	if sessionID == "" || sessions == nil || lifecycle == nil {
		// No persisted session (a direct, store-less turn): nothing to
		// classify, the caller's own AutoDenyAsk stands.
		return turnAttendance{}
	}
	// unresolved fails toward the visible refusal (R1 last row) and keeps the
	// cause: it is logged at error level and carried into the refusal's audit
	// context, so an operator can tell a damaged ancestry from an intended
	// task restriction (gate round 1, SF-05).
	unresolved := func(ancestorID, reason string, err error) turnAttendance {
		cause := fmt.Sprintf("ancestor %s: %s", ancestorID, reason)
		if err != nil {
			cause += ": " + err.Error()
		}
		logger.ErrorCF("agent", "approval ancestry unresolved; the turn is refused like a task run",
			map[string]any{"session_id": sessionID, "ancestor_session_id": ancestorID, "reason": reason, "cause": cause})
		return turnAttendance{Unattended: true, RootKind: originUnresolved, Cause: cause}
	}
	seen := make(map[string]struct{}, 4)
	sid := sessionID
	for hop := 0; hop < attendanceMaxHops; hop++ {
		if _, dup := seen[sid]; dup {
			return unresolved(sid, "parent chain has a cycle", nil)
		}
		seen[sid] = struct{}{}
		meta, err := sessions.GetMeta(sid)
		if err != nil || meta == nil {
			return unresolved(sid, "session meta unreadable", err)
		}
		rec, err := lifecycle.Load(sid)
		if meta.TaskID != "" {
			// #2181 B4: a task run's own session (lifecycle origin task)
			// is decided from what is stored on the run and the task —
			// who started it. Any other session carrying task evidence
			// (a verifier/Judge session, a record that is gone) keeps the
			// #1263 R1 refusal.
			if err == nil && rec != nil && rec.Origin != nil && rec.Origin.Kind == session.OriginKindTask {
				return al.taskRootAttendance(sid, meta.TaskID, rec)
			}
			return turnAttendance{Unattended: true, RootKind: session.OriginKindTask}
		}
		if hop == 0 && errors.Is(err, session.ErrLifecycleNotFound) && unattendedOrigin(declared) {
			return turnAttendance{Unattended: true, RootKind: declared}
		}
		if hop == 0 && errors.Is(err, session.ErrLifecycleNotFound) && al.planEngineOwnsSession(sid) {
			return turnAttendance{Unattended: true, RootKind: session.OriginKindPlan}
		}
		if err != nil || rec == nil {
			return unresolved(sid, "lifecycle record unreadable or missing", err)
		}
		if rec.Origin == nil {
			return unresolved(sid, "lifecycle record has no origin", nil)
		}
		kind := rec.Origin.Kind
		if kind == session.OriginKindDelegate {
			if meta.ParentSessionID == "" {
				return unresolved(sid, "helper lifecycle record has no parent session", nil)
			}
			sid = meta.ParentSessionID
			continue
		}
		if unattendedOrigin(kind) {
			return turnAttendance{Unattended: true, RootKind: kind}
		}
		return turnAttendance{
			RootSessionID: sid,
			OrdinaryChat: hop == 0 && kind == session.OriginKindChat && rec.SteeredBy == nil &&
				meta.Type == session.SessionTypeChat && meta.ParentSessionID == "",
		}
	}
	return unresolved(sid, fmt.Sprintf("parent chain longer than %d hops", attendanceMaxHops), nil)
}

// applyTurnAttendance stamps the chain's class onto a turn's options before
// the turn is built (#1263 R1, R5). It only ever tightens: an engine
// dispatcher's AutoDenyAsk (schedule fire, queued drain, plan member, Judge)
// is never cleared, and a persisted root origin makes every re-entry —
// system wake, a person's message into a task session, revival after a
// restart — unattended whatever the entry point stamped. It also picks the
// refusal wording (R4): task and plan chains, and chains whose root could
// not be read, get the task/plan reason; scheduled, heartbeat and Judge
// (verifier) runs, and a dispatcher-stamped run with no persisted unattended
// root, keep the headless scheduled wording.
func (al *AgentLoop) applyTurnAttendance(opts *processOptions) {
	if opts == nil {
		return
	}
	att := al.classifySessionChain(attendanceSessionID(opts), opts.OriginKind)
	opts.ordinaryChatAudience = att.OrdinaryChat && att.RootSessionID == opts.TranscriptSessionID
	if opts.systemWake && att.ApprovalSessionID != "" && att.RootFinished {
		// #2181 B4 (CA U3 13:58Z, spec L27 rule (c)): a system wake into a
		// finished task or plan root has nobody driving it — the person who
		// started the root is not on this turn. Refused at once, no prompt.
		att = turnAttendance{Unattended: true, RootKind: session.OriginKindTask}
		opts.rootFinishedRefusal = true
	}
	if att.Unattended {
		opts.AutoDenyAsk = true
	} else if att.ApprovalSessionID != "" {
		// #2181 B4 (founder B4 answer A, 10 Dec 2026, superseding #1263 R5
		// for person-started runs): a task root a person started, or an
		// agent started from a person chat, is attended — "who started the
		// root decides". The task executor's entry points still stamp every
		// run unattended; the stored facts read here override that stamp
		// for these roots only. Scheduled runs and agent starts with no
		// person chat stay refused (classified Unattended above).
		opts.AutoDenyAsk = false
	}
	if !opts.AutoDenyAsk {
		return
	}
	switch {
	case !att.Unattended, att.RootKind == session.OriginKindScheduled,
		att.RootKind == session.OriginKindHeartbeat, att.RootKind == session.OriginKindVerifier:
		opts.askRefusalReason = autoDenyHeadlessReason
	default:
		opts.askRefusalReason = autoDenyTaskPlanReason
	}
	opts.askRefusalCause = att.Cause
}

// attendanceSessionID is the concrete session a turn's chain is classified
// from: its transcript session, or — for a turn built without one, such as
// the ordinary worker's post-turn steering drain (AgentLoop.Continue) — the
// session named by its session-scoped key "agent:<agent>:session:<id>".
// Without this, a person's late instruction into a task conversation ran its
// continuation attended (gate round 1, code-reviewer F01). A chat-scoped key
// (a channel conversation with no session yet) names no session and is left
// to the caller's own AutoDenyAsk.
func attendanceSessionID(opts *processOptions) string {
	if opts.TranscriptSessionID != "" {
		return opts.TranscriptSessionID
	}
	return sessionIDFromScopeKey(opts.SessionKey)
}

// planEngineOwnsSession reports whether sessionID is the owner or supervision
// session of a persisted plan: the two kinds PlanEngine.mintPlanSession creates
// without a lifecycle record (#1765). It reads the plan store and is reached
// only when a turn's own lifecycle record is already missing.
func (al *AgentLoop) planEngineOwnsSession(sessionID string) bool {
	_, owned := al.planOwningSession(sessionID)
	return owned
}

// planOwningSession returns the persisted plan whose owner or supervision
// session is sessionID (see planEngineOwnsSession), read fresh from the plan
// store; false when no plan owns it or the store cannot be read.
func (al *AgentLoop) planOwningSession(sessionID string) (*plan.Plan, bool) {
	if sessionID == "" {
		return nil, false
	}
	pe := GetPlanEngine(al)
	if pe == nil || pe.planStore == nil {
		return nil, false
	}
	plans, err := pe.planStore.List(plan.Filter{})
	if err != nil {
		return nil, false
	}
	for i := range plans {
		p := &plans[i]
		if p.OwnerSessionID == sessionID || (p.Supervision != nil && p.Supervision.SessionID == sessionID) {
			return p, true
		}
	}
	return nil, false
}

// taskRootAttendance decides a task run's attendance from stored facts
// (#2181 B4, spec §4 US-4 attendance table; Chief Architect spec check
// 19:53Z 10 Dec 2026): never from a nil initiator alone.
//
//	T1 run kind scheduled                                    → (c) refuse
//	T2 run kind manual, no agent initiator on the run record → (a) its own run chat
//	T3 run kind manual, agent initiator, task has a person-chat
//	   OriginSessionID                                        → (b) that chat
//	T4 run kind manual, agent initiator, no person chat       → (c) refuse
//	P* a plan member: the plan's InitiatedBy decides (planMemberAttendance)
//
// Every fact that cannot be read refuses (#1263 R1: fail toward the visible
// refusal). runSessionID is the task run's own session; rec its lifecycle
// record (origin task).
func (al *AgentLoop) taskRootAttendance(runSessionID, taskID string, rec *session.LifecycleRecord) turnAttendance {
	refuse := turnAttendance{Unattended: true, RootKind: session.OriginKindTask}
	store := GetTaskStore(al)
	if store == nil {
		return refuse
	}
	t, err := store.Get(taskID)
	if err != nil || t == nil {
		return refuse
	}
	finished := task.IsTerminal(t.Status)
	stoppedByPerson := finished && t.CancelReason == task.CancelReasonStoppedByUser
	if t.PlanID != "" {
		att := al.planMemberAttendance(runSessionID, t.PlanID)
		att.RootFinished = att.ApprovalSessionID != "" && finished
		att.RootStoppedByPerson = att.RootFinished && stoppedByPerson
		return att
	}
	run, ok := taskRunForSession(store, taskID, runSessionID)
	if !ok || run.Kind != task.RunKindManual {
		return refuse
	}
	if rec.InitiatedBy == nil {
		return turnAttendance{ApprovalSessionID: runSessionID, RootFinished: finished, RootStoppedByPerson: stoppedByPerson}
	}
	if origin := strings.TrimSpace(t.OriginSessionID); origin != "" && al.isPersonChatSession(origin) {
		return turnAttendance{ApprovalSessionID: origin, RootFinished: finished, RootStoppedByPerson: stoppedByPerson}
	}
	// T3 (spec L199, rule (b)): an agent's run_task from a person's chat
	// turn — the initiating turn's session, or the person chat its helper
	// chain hangs from — is the chat that started the run.
	if origin := al.initiatorPersonChat(rec.InitiatedBy.SessionID); origin != "" {
		return turnAttendance{ApprovalSessionID: origin, RootFinished: finished, RootStoppedByPerson: stoppedByPerson}
	}
	return refuse
}

// initiatorPersonChat names the person chat an agent's run_task was called
// from (#2181 B4 rule (b), spec §4 US-4 row T3): the initiating session
// itself when it is a person chat, or the person chat its helper (delegate)
// chain hangs from. A task, plan, scheduled or unreadable session on the way
// names no person chat: "" (case (c)). Every hop needs a readable lifecycle
// record (fail closed, unlike isPersonChatSession), and a session the plan
// engine owns is never a person chat. The walk follows delegate hops only,
// so it never re-enters another task root's classification.
func (al *AgentLoop) initiatorPersonChat(sessionID string) string {
	sessions := al.GetSessionStore()
	lifecycle := al.GetSessionLifecycleStore()
	sid := strings.TrimSpace(sessionID)
	if sid == "" || sessions == nil || lifecycle == nil {
		return ""
	}
	// refused logs why the walk could not read its way to a person chat, so
	// an operator can tell damaged ancestry from a plain "no person chat"
	// (session ids and the reason only, never session content).
	refused := func(at, reason string, err error) string {
		fields := map[string]any{"initiator_session_id": sessionID, "session_id": at, "reason": reason}
		if err != nil {
			fields["error"] = err.Error()
		}
		logger.InfoCF("agent", "run_task chat origin not found; the run is refused (no person chat proven)", fields)
		return ""
	}
	seen := make(map[string]struct{}, 4)
	for hop := 0; hop < attendanceMaxHops; hop++ {
		if _, dup := seen[sid]; dup {
			return refused(sid, "helper chain has a cycle", nil)
		}
		seen[sid] = struct{}{}
		meta, err := sessions.GetMeta(sid)
		if err != nil || meta == nil {
			return refused(sid, "session meta unreadable", err)
		}
		if meta.TaskID != "" {
			return ""
		}
		rec, err := lifecycle.Load(sid)
		if err != nil || rec == nil || rec.Origin == nil {
			// Fail closed: a missing or unreadable record proves no person
			// chat (plan owner, plan supervision and Judge sessions have
			// none), so the run is refused, never asked in a session nobody
			// watches.
			if errors.Is(err, session.ErrLifecycleNotFound) {
				return refused(sid, "session has no lifecycle record", nil)
			}
			return refused(sid, "lifecycle record unreadable or has no origin", err)
		}
		if rec.Origin.Kind == session.OriginKindDelegate {
			if meta.ParentSessionID == "" {
				return ""
			}
			sid = meta.ParentSessionID
			continue
		}
		if unattendedOrigin(rec.Origin.Kind) || al.planEngineOwnsSession(sid) {
			return ""
		}
		return sid
	}
	return refused(sid, fmt.Sprintf("helper chain longer than %d hops", attendanceMaxHops), nil)
}

// planMemberAttendance is taskRootAttendance for a plan member's run: the
// plan's InitiatedBy decides. Nil means a person approved or played the plan
// (pkg/plan/plan.go, Plan.InitiatedBy) → (a) the member run's own chat. An
// agent initiator → (b) when the plan's chat origin (Plan.OriginSessionID,
// or a web-chat SourceChatID that is itself a session) names a person chat
// session, else (c).
func (al *AgentLoop) planMemberAttendance(runSessionID, planID string) turnAttendance {
	refuse := turnAttendance{Unattended: true, RootKind: session.OriginKindPlan}
	store := al.GetPlanStore()
	if store == nil {
		return refuse
	}
	p, err := store.Get(planID)
	if err != nil || p == nil {
		return refuse
	}
	if p.InitiatedBy == nil {
		return turnAttendance{ApprovalSessionID: runSessionID}
	}
	// P2: the plan's stored origin session (set at creation, carried forward
	// for a helper or task run). A web chat's SourceChatID is its connection
	// id, never a session, so it alone could not name the chat (hands-on
	// H-3b on c744c5451: every member was refused).
	if origin := strings.TrimSpace(p.OriginSessionID); origin != "" && al.isPersonChatSession(origin) {
		return turnAttendance{ApprovalSessionID: origin}
	}
	if p.SourceChannel == "webchat" {
		if origin := strings.TrimSpace(p.SourceChatID); origin != "" && al.isPersonChatSession(origin) {
			return turnAttendance{ApprovalSessionID: origin}
		}
	}
	return refuse
}

// taskRunForSession returns the run of taskID bound to sessionID: the open
// one when there is one, else the most recently started.
func taskRunForSession(store *task.Store, taskID, sessionID string) (task.TaskRun, bool) {
	runs, err := store.ListRuns(taskID)
	if err != nil {
		return task.TaskRun{}, false
	}
	var best task.TaskRun
	found := false
	for _, r := range runs {
		if r.SessionID != sessionID {
			continue
		}
		switch {
		case !found:
			best, found = r, true
		case r.IsOpen() && !best.IsOpen():
			best = r
		case r.IsOpen() == best.IsOpen() && r.StartedAt > best.StartedAt:
			best = r
		}
	}
	return best, found
}

// isPersonChatSession reports whether sessionID is a chat a person reads:
// it exists, is not a task run (no task evidence), and is not a helper, a
// task, plan, scheduled, heartbeat or Judge session (CA-B4-4: an agent-made
// task or plan with no person chat is case (c)). A chat session that has no
// lifecycle record yet counts as a person chat.
func (al *AgentLoop) isPersonChatSession(sessionID string) bool {
	sessions := al.GetSessionStore()
	if sessions == nil {
		return false
	}
	meta, err := sessions.GetMeta(sessionID)
	if err != nil || meta == nil || meta.TaskID != "" {
		return false
	}
	lifecycle := al.GetSessionLifecycleStore()
	if lifecycle == nil {
		return false
	}
	rec, err := lifecycle.Load(sessionID)
	if errors.Is(err, session.ErrLifecycleNotFound) {
		return true
	}
	if err != nil || rec == nil || rec.Origin == nil {
		return false
	}
	kind := rec.Origin.Kind
	return kind != session.OriginKindDelegate && !unattendedOrigin(kind)
}

// askApprovalSessionFor is the session an attended task root's approval is
// raised in (#2181 B4): the run's own chat (a) or the person chat it came
// from (b). Empty means the calling turn's own session, as before.
func (al *AgentLoop) askApprovalSessionFor(ts *turnState) string {
	if ts == nil {
		return ""
	}
	att := al.classifySessionChain(attendanceSessionID(&ts.opts), ts.opts.OriginKind)
	if att.Unattended {
		return ""
	}
	return att.ApprovalSessionID
}

// chatOriginCarry is the person chat a helper's new task or plan records
// (#2181 B4, FR-020, CA-B4-1): the session, and that session's own stable
// reply address. All empty means "no person chat" (case (c)).
type chatOriginCarry struct {
	sessionID string
	channel   string
	chatID    string
}

// chatOriginCarryFor resolves, for a HELPER turn (lifecycle origin
// delegate), the person chat its new task or plan must name: the chat an
// attended task root asks in (a)/(b), or the ordinary chat at the root of the
// helper chain. An unattended root (scheduled, heartbeat, plan, agent start
// with no person chat) yields an empty carry, so the record names no chat.
// A task run's own turn carries the same answer for create_plan only (a
// scheduled run's plan names no person chat, CA-B4-4); its create_task keeps
// the run session as OriginSessionID, because that link also steers the new
// task's run under this one. ok is false for every other turn: those keep
// their own turn context, exactly as on release. The chain is read at
// creation, never at approval time.
func (al *AgentLoop) chatOriginCarryFor(sessionID, toolName string) (chatOriginCarry, bool) {
	lifecycle := al.GetSessionLifecycleStore()
	sessions := al.GetSessionStore()
	if sessionID == "" || lifecycle == nil || sessions == nil {
		return chatOriginCarry{}, false
	}
	rec, err := lifecycle.Load(sessionID)
	if err != nil || rec == nil || rec.Origin == nil {
		return chatOriginCarry{}, false
	}
	switch rec.Origin.Kind {
	case session.OriginKindDelegate:
	case session.OriginKindTask:
		if toolName != "create_plan" {
			return chatOriginCarry{}, false
		}
	default:
		return chatOriginCarry{}, false
	}
	att := al.classifySessionChain(sessionID, "")
	if att.Unattended {
		return chatOriginCarry{}, true
	}
	target := att.ApprovalSessionID
	if target == "" {
		target = att.RootSessionID
	}
	if target == "" {
		return chatOriginCarry{}, true
	}
	meta, err := sessions.GetMeta(target)
	if err != nil || meta == nil {
		return chatOriginCarry{}, true
	}
	channel, chatID := wakeStreamAddress(meta)
	return chatOriginCarry{sessionID: target, channel: channel, chatID: chatID}, true
}
