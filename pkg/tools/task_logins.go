// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// task_logins.go — what the REST surface and the agent's task tools share
// about the website logins a person approved for a task: which of them still
// hold, and the audit entries when one is added or removed.

import (
	"context"
	"log/slog"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// CurrentLoginReferences returns the references of the logins t's agent may
// use now in t's workspace. An approval whose reference is missing here does
// not hold. When the encrypted store can't be read, no approval holds until
// it can be read again; the approvals themselves stay with the task.
func CurrentLoginReferences(open func() (*credentials.Store, bool, error), t task.Task) map[string]bool {
	if len(t.ApprovedLogins) == 0 {
		return nil
	}
	store, exists, err := open()
	var logins []credentials.CardInventoryEntry
	if err == nil && exists {
		logins, err = store.CurrentWebsiteLogins(t.WorkspaceID, t.AgentID)
	}
	if err != nil {
		slog.Error("task: the encrypted store can't be read; the task's approved website logins do not hold until it can",
			"task_id", t.ID, "error", err)
		return nil
	}
	current := make(map[string]bool, len(logins))
	for _, login := range logins {
		current[login.Reference] = true
	}
	return current
}

// AuditLoginApprovals writes one entry for each website login that was
// approved for a task or whose approval was removed by a save. user is the
// person who saved it; actorAgentID is the agent when a tool did. A failed
// write never stops the save; it is logged and counted by the audit log.
func AuditLoginApprovals(lg *audit.Logger, user, actorAgentID, taskID string, prior, now []task.ApprovedLogin) {
	if lg == nil {
		return
	}
	record := func(event string, from, without []task.ApprovedLogin) {
		known := make(map[string]bool, len(without))
		for _, login := range without {
			known[login.Reference] = true
		}
		for _, login := range from {
			if known[login.Reference] {
				continue
			}
			audit.EmitEntry(lg, &audit.Entry{
				Event:    event,
				Decision: audit.DecisionAllow,
				User:     user,
				AgentID:  actorAgentID,
				Details: map[string]any{
					"task_id":   taskID,
					"reference": login.Reference,
					"site":      login.Site,
					"label":     login.Label,
				},
			})
		}
	}
	record(audit.EventTaskLoginRemoved, prior, now)
	record(audit.EventTaskLoginApproved, now, prior)
}

// LoginUse says whether a run may type a stored website login, and if not, why.
type LoginUse int

const (
	// LoginNotApproved: nobody is there in this run, and no person approved
	// this login for its task. It is the zero value, so an answer nobody set
	// refuses. The run of a task may ask for the approval then.
	LoginNotApproved LoginUse = iota
	// LoginUsable: a person is there, or approved this login for the task.
	LoginUsable
	// LoginNotForHelper: a helper in a run nobody watches. An approval is
	// given to the task's own agent, whether or not there is one.
	LoginNotForHelper
	// LoginNotChecked: the session or the task could not be read, so nobody
	// knows whether there is an approval.
	LoginNotChecked
)

// LoginApprovalAsk is a login that a run may not type yet because no person
// approved it for its task.
type LoginApprovalAsk struct {
	Tool      string         // the tool that wants to type it
	Args      map[string]any // the arguments of that call
	Reference string         // the stored version
	Site      string
	Label     string
}

// LoginUseForRun decides whether the call in ctx may use the stored login
// named reference. While a person is there, no approval is needed. A run
// nobody watches needs the approval given for exactly this version to its
// task. The task is read anew on every call, so taking the tick away also
// counts while the task runs. taskOf names the task a session runs, "" for
// none: it is read from the session, because a turn that goes on after a
// helper reported carries no running-task id. What can't be read refuses too.
//
// The caller answers first for a task whose Auto is on and for God Mode
// (agentLoopBrowserResolver.LoginUse); this function decides for all others.
// It relies on ToolScheduledRun meaning "nobody is there in this run"; a
// change to when that is set has to be reflected here. It does not ask:
// whether the run waits for an approval is up to the caller.
func LoginUseForRun(
	ctx context.Context, tasks *task.Store, taskOf func(sessionID string) (string, error), reference string,
) LoginUse {
	if !ToolScheduledRun(ctx) {
		return LoginUsable
	}
	sessionID := ToolTranscriptSessionID(ctx)
	if tasks == nil || taskOf == nil || sessionID == "" {
		slog.Error("task: an approved website login could not be checked; it counts as not approved",
			"session_id", sessionID, "reason", "the task store or the session is not available")
		return LoginNotApproved
	}
	taskID, err := taskOf(sessionID)
	if err != nil {
		slog.Error("task: the session could not be read to check an approved website login; nothing is typed",
			"session_id", sessionID, "error", err)
		return LoginNotChecked
	}
	if taskID == "" {
		// A task's own session names its task, also when it was started from
		// another chat; a helper's never does.
		if ToolDelegateSessionID(ctx) != "" {
			return LoginNotForHelper
		}
		return LoginNotApproved
	}
	t, err := tasks.Get(taskID)
	if err != nil {
		slog.Error("task: could not be read to check an approved website login; nothing is typed",
			"task_id", taskID, "error", err)
		return LoginNotChecked
	}
	if slices.ContainsFunc(t.ApprovedLogins, func(login task.ApprovedLogin) bool { return login.Reference == reference }) {
		return LoginUsable
	}
	return LoginNotApproved
}
