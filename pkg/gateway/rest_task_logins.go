// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// rest_task_logins.go — website logins a person approves for a task's
// unattended runs: the field approved_login_references of POST and PATCH
// /tasks.

// refusedLoginApproval answers 403 and reports true when a request carries
// approved_login_references but does not come from a signed-in person. A
// request without the field is never refused here.
func refusedLoginApproval(w http.ResponseWriter, r *http.Request, references *[]string) bool {
	return references != nil && !middleware.AdmitPersonSession(w, r)
}

// taskCredentialStore opens the encrypted store for the task handlers.
func (a *restAPI) taskCredentialStore() (*credentials.Store, bool, error) {
	if a.credStore == nil {
		return nil, false, errors.New("no credential store is wired")
	}
	return a.credStore, true, nil
}

// approvedLogins is checkedLogins for a request that ticks logins. When they
// can't be approved it writes the refusal and reports false: nothing may be
// saved.
func (a *restAPI) approvedLogins(
	w http.ResponseWriter, references []string, agentID, workspaceID string,
) ([]task.ApprovedLogin, bool) {
	logins, err := a.checkedLogins(references, agentID, workspaceID)
	switch {
	case err == nil:
		return logins, true
	case errors.Is(err, task.ErrTooManyLogins), errors.Is(err, task.ErrLoginNotUsable):
		jsonErr(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error("rest: the encrypted store can't be read; the task's website logins were not saved", "error", err)
		jsonErr(w, http.StatusServiceUnavailable, "the secret store could not be read. Nothing was saved.")
	}
	return nil, false
}

// checkedLogins turns the references a person approved into approvals dated
// now. There can be task.MaxApprovedLogins of them (task.ErrTooManyLogins), and
// every reference must be a current login of agentID in workspaceID
// (task.ErrLoginNotUsable). Any other error means that the encrypted store
// can't be read.
func (a *restAPI) checkedLogins(references []string, agentID, workspaceID string) ([]task.ApprovedLogin, error) {
	if len(references) == 0 {
		return nil, nil
	}
	if len(references) > task.MaxApprovedLogins {
		return nil, task.ErrTooManyLogins
	}
	store, _, err := a.taskCredentialStore()
	var current []credentials.CardInventoryEntry
	if err == nil {
		current, err = store.CurrentWebsiteLogins(workspaceID, agentID)
	}
	if err != nil {
		return nil, err
	}
	usable := make(map[string]credentials.CardRecipient, len(current))
	for _, login := range current {
		usable[login.Reference] = login.Secret.Recipient
	}
	approvedAt := time.Now().UTC().Truncate(time.Second)
	logins := make([]task.ApprovedLogin, 0, len(references))
	for i, reference := range references {
		if slices.Contains(references[:i], reference) {
			continue // named twice: one approval
		}
		login, ok := usable[reference]
		if !ok {
			return nil, task.ErrLoginNotUsable
		}
		logins = append(logins, task.ApprovedLogin{
			Reference: reference, Site: login.Site, Label: login.Label, ApprovedAt: approvedAt,
		})
	}
	return logins, nil
}

// buildLoginApprovals checks the request's logins against the agent the task
// has after this save, and adds them to the patch.
func (tp *taskPatch) buildLoginApprovals() bool {
	if tp.req.ApprovedLoginReferences == nil {
		return false
	}
	existing, err := tp.a.taskStore.Get(tp.id)
	if err != nil {
		if errors.Is(err, task.ErrNotFound) {
			jsonErr(tp.w, http.StatusNotFound, "task not found")
			return true
		}
		slog.Error("rest: task patch: could not read the task to check its website logins",
			"task_id", tp.id, "error", err)
		jsonErr(tp.w, http.StatusInternalServerError, "could not read task")
		return true
	}
	agentID := existing.AgentID
	if tp.patch.AgentID != nil {
		agentID = *tp.patch.AgentID
	}
	logins, ok := tp.a.approvedLogins(tp.w, *tp.req.ApprovedLoginReferences, agentID, existing.WorkspaceID)
	if !ok {
		return true
	}
	tp.patch.ApprovedLogins = &task.LoginApprovals{AgentID: agentID, Logins: logins}
	return false
}

// auditLoginApprovals records which logins this save approved or removed.
func (a *restAPI) auditLoginApprovals(r *http.Request, prior, saved *task.Task) {
	var before []task.ApprovedLogin
	if prior != nil {
		before = prior.ApprovedLogins
	}
	tools.AuditLoginApprovals(a.auditor, requestUsername(r), "", saved.ID, before, saved.ApprovedLogins)
}
